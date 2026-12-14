// Package egress dials only public addresses, so an outbound request (an
// uptime check, a redirect hop, a notification) can never make this machine
// reach its own network: loopback, private, link-local, CGNAT, multicast,
// documentation and benchmark ranges, and those embedded in IPv6 forms.
// It imports only the standard library.
package egress

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// DialBudget is a dial's whole limit when its context sets none.
const DialBudget = 10 * time.Second

// Resolver is the slice of *net.Resolver the guard uses; tests answer names
// from a table.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// ErrBlocked marks a destination refused because it is not public; a
// *BlockedError matches it with errors.Is.
var ErrBlocked = errors.New("destination is not a public address")

// BlockedError is a dial or check refused because every address the name
// resolved to is private (or the address itself is).
type BlockedError struct{ Host string }

func (e *BlockedError) Error() string {
	return fmt.Sprintf("%s resolves to a private address", e.Host)
}

// Is makes errors.Is(err, ErrBlocked) true.
func (e *BlockedError) Is(target error) bool { return target == ErrBlocked }

// Guard dials only public addresses. The name is resolved here and the
// resolved address dialed, with the check repeated on the socket's address in
// Control, so a name that resolves differently on a second lookup (DNS
// rebinding) cannot get past it.
type Guard struct {
	// Resolver answers names (nil: net.DefaultResolver).
	Resolver Resolver
	// AllowLoopback admits 127.0.0.0/8 and ::1, nothing else; tests set it
	// to reach httptest servers.
	AllowLoopback bool
	// Budget is how long a dial whose context carries no deadline may take
	// over all its addresses (0: DialBudget).
	Budget time.Duration
	// Dial connects to one resolved address (nil: a net.Dialer whose Control
	// re-checks the socket's address). A test seam.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// New is a guard on the system resolver.
func New() *Guard { return &Guard{Resolver: net.DefaultResolver} }

// denied lists the special-purpose ranges (IANA's IPv4 and IPv6
// special-purpose registries) a site cannot legitimately be on. Loopback
// is judged apart, for the test seam.
var denied = prefixes(
	// IPv4
	"0.0.0.0/8",       // "this network", unspecified
	"10.0.0.0/8",      // private
	"100.64.0.0/10",   // CGNAT
	"169.254.0.0/16",  // link-local
	"172.16.0.0/12",   // private
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // TEST-NET-1
	"192.88.99.0/24",  // 6to4 relay anycast
	"192.168.0.0/16",  // private
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // TEST-NET-2
	"203.0.113.0/24",  // TEST-NET-3
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, broadcast included
	// IPv6
	"::/128",         // unspecified
	"64:ff9b:1::/48", // local-use NAT64: where the IPv4 sits is the operator's choice
	"2002::/16",      // 6to4 (deprecated): the address names a gateway, not the host behind it
	"100::/64",       // discard
	"2001::/23",      // IETF protocol assignments (Teredo included)
	"2001:db8::/32",  // documentation
	"3fff::/20",      // documentation
	"fc00::/7",       // unique local
	"fe80::/10",      // link-local
	"fec0::/10",      // site-local (deprecated)
	"ff00::/8",       // multicast
)

var (
	nat64    = netip.MustParsePrefix("64:ff9b::/96")
	v4compat = netip.MustParsePrefix("::/96")
)

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// embedded4 is the IPv4 address an IPv6 address carries by a fixed rule:
// well-known NAT64 (64:ff9b::/96) or IPv4-compatible (::/96).
func embedded4(a netip.Addr) (netip.Addr, bool) {
	if nat64.Contains(a) || v4compat.Contains(a) {
		b := a.As16()
		return netip.AddrFrom4([4]byte(b[12:16])), true
	}
	return netip.Addr{}, false
}

// Blocked reports whether a may not be dialed: loopback, or any range in
// denied, itself or as the IPv4 address an IPv6 form carries.
func Blocked(a netip.Addr) bool { return blocked(a, false) }

// blocked reports whether a may not be dialed: loopback (unless
// allowLoopback) or any range in denied. A zone is ignored (Prefix.Contains
// is false for any zoned address, so it would hide the address from the
// ranges), and an IPv4 address embedded in an IPv6 one (IPv4-mapped, NAT64,
// IPv4-compatible) is judged as itself.
func blocked(a netip.Addr, allowLoopback bool) bool {
	if !a.IsValid() {
		return true
	}
	a = a.WithZone("").Unmap()
	if a.IsLoopback() {
		return !allowLoopback
	}
	if a.Is6() {
		if v4, ok := embedded4(a); ok {
			return blocked(v4, false)
		}
	}
	for _, p := range denied {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// attemptDeadline is the deadline of one dial with left addresses still to
// try, the current one among them: an even share of the time remaining.
// There is no floor: at a short budget one that took the whole of it would
// leave nothing for the next address.
func attemptDeadline(now, deadline time.Time, left int) time.Time {
	remaining := deadline.Sub(now)
	if remaining <= 0 || left <= 1 {
		return deadline
	}
	return now.Add(remaining / time.Duration(left))
}

// lookup is host's addresses: the address itself when host is a literal.
func lookup(ctx context.Context, r Resolver, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if r == nil {
		r = net.DefaultResolver
	}
	res, err := r.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	for _, x := range res {
		if a, ok := netip.AddrFromSlice(x.IP); ok {
			ips = append(ips, a)
		}
	}
	return ips, nil
}

// DialContext resolves addr's host, drops every private address and dials
// the rest in turn, each with its share of the time. That time, the lookup's
// included, is ctx's deadline, or the budget when it has none: http.Transport
// detaches its dials from the request's deadline. When nothing public is left
// the error is a *BlockedError.
func (g *Guard) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cmp.Or(g.Budget, DialBudget))
		defer cancel() // the connection, once made, does not depend on ctx
	}
	deadline, _ := ctx.Deadline()
	ips, err := lookup(ctx, g.Resolver, host)
	if err != nil {
		return nil, err
	}
	var public []netip.Addr
	for _, a := range ips {
		if !blocked(a, g.AllowLoopback) {
			public = append(public, a.WithZone("").Unmap())
		}
	}
	if len(public) == 0 {
		if len(ips) == 0 {
			return nil, &net.DNSError{Err: "no addresses", Name: host, IsNotFound: true}
		}
		return nil, &BlockedError{Host: host}
	}
	connect := g.Dial
	if connect == nil {
		connect = (&net.Dialer{Control: g.control}).DialContext
	}
	var errs []error
	for i, a := range public {
		attempt, cancel := context.WithDeadline(ctx, attemptDeadline(time.Now(), deadline, len(public)-i))
		c, err := connect(attempt, network, net.JoinHostPort(a.String(), port))
		cancel()
		if err == nil {
			return c, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errors.Join(errs...)
}

// control refuses the socket's own address once more, right before the
// connect: the last word, whatever produced the address.
func (g *Guard) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if blocked(ap.Addr(), g.AllowLoopback) {
		return &BlockedError{Host: ap.Addr().String()}
	}
	return nil
}

// HTTPClient is a client whose every connection goes through the guard: no
// proxy (a proxy would dial for us, past the guard), no redirect followed
// (the client returns the redirect response itself), timeout as the whole
// request's limit and the TLS handshake's.
func (g *Guard) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            g.DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2:      true,
			TLSHandshakeTimeout:    timeout,
			MaxIdleConns:           4,
			IdleConnTimeout:        90 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// CheckHost reports whether host may be reached: a literal address, or every
// address the name resolves to (r nil: the system resolver), must pass
// Blocked. A refusal is a *BlockedError (errors.Is ErrBlocked); a name that
// does not resolve is the resolver's error.
func CheckHost(ctx context.Context, r *net.Resolver, host string) error {
	if r == nil {
		return checkHost(ctx, nil, host)
	}
	return checkHost(ctx, r, host)
}

func checkHost(ctx context.Context, r Resolver, host string) error {
	if len(host) > 2 && host[0] == '[' && host[len(host)-1] == ']' {
		host = host[1 : len(host)-1]
	}
	if host == "" {
		return &net.DNSError{Err: "empty host", Name: host, IsNotFound: true}
	}
	ips, err := lookup(ctx, r, host)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return &net.DNSError{Err: "no addresses", Name: host, IsNotFound: true}
	}
	for _, a := range ips {
		if Blocked(a) {
			return &BlockedError{Host: host}
		}
	}
	return nil
}
