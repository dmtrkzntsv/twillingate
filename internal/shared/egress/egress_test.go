package egress

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

// fakeResolver answers every name from a fixed table; a missing name is a
// not-found DNS error.
type fakeResolver map[string][]string

func (f fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []net.IPAddr
	for _, s := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	return out, nil
}

// resolverFunc answers lookups with a function.
type resolverFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

func (f resolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

func mustAddr(t *testing.T, s string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestBlockedRanges(t *testing.T) {
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "10.1.2.3": true, "172.16.0.1": true, "192.168.1.1": true,
		"169.254.169.254": true, "100.64.0.1": true, "::1": true, "fe80::1": true, "fc00::1": true,
		"::ffff:10.0.0.1": true, "64:ff9b::a00:1": true,
		"1.1.1.1": false, "2606:4700::1111": false,
	} {
		if got := Blocked(mustAddr(t, ip)); got != want {
			t.Errorf("Blocked(%s) = %v, want %v", ip, got, want)
		}
	}
}

func TestSpecialPurposeAddresses(t *testing.T) {
	for _, tc := range []struct {
		ip      string
		blocked bool
	}{
		{"0.1.2.3", true}, {"10.0.0.1", true}, {"100.64.0.1", true}, {"100.127.255.254", true},
		{"127.0.0.1", true}, {"169.254.169.254", true}, {"172.16.0.1", true}, {"172.31.255.1", true},
		{"192.0.0.8", true}, {"192.0.2.1", true}, {"192.88.99.1", true}, {"192.168.1.1", true},
		{"198.18.0.1", true}, {"198.19.255.1", true}, {"198.51.100.7", true}, {"203.0.113.9", true},
		{"224.0.0.1", true}, {"239.255.255.250", true}, {"240.0.0.1", true}, {"255.255.255.255", true},
		{"::", true}, {"::1", true}, {"::ffff:10.0.0.1", true}, {"::ffff:127.0.0.1", true},
		{"::10.0.0.1", true}, {"::127.0.0.1", true},
		{"64:ff9b::a00:1", true}, {"64:ff9b::7f00:1", true}, {"64:ff9b:1::a00:1", true}, {"64:ff9b:1::5db8:d822", true},
		{"100::1", true}, {"2001::1", true}, {"2001:1ff::1", true}, {"2001:db8::1", true}, {"3fff::1", true},
		// 6to4 is deprecated: blocked whatever the embedded gateway, since the
		// host behind it (the low bits here) is not what is judged.
		{"2002:a00:1::1", true}, {"2002:c0a8:101::1", true}, {"2002:808:808::1", true}, {"2002:808:808::a00:1", true},
		// A zone hides nothing: Prefix.Contains is false for any zoned address.
		{"fd00::1%x", true}, {"fe80::1%eth0", true}, {"::1%lo", true}, {"ff02::1%eth0", true},
		{"fc00::1", true}, {"fd12:3456::1", true}, {"fe80::1", true}, {"fec0::1", true}, {"ff02::1", true},
		// public
		{"93.184.216.34", false}, {"8.8.8.8", false}, {"100.128.0.1", false}, {"172.32.0.1", false},
		{"192.0.1.1", false}, {"198.20.0.1", false}, {"223.255.255.1", false},
		{"2606:2800:220:1::1", false}, {"2001:4860:4860::8888", false}, {"2a00:1450::1", false},
		{"::ffff:8.8.8.8", false}, {"64:ff9b::808:808", false}, {"::8.8.8.8", false},
	} {
		if got := blocked(mustAddr(t, tc.ip), false); got != tc.blocked {
			t.Errorf("%s: blocked %v, want %v", tc.ip, got, tc.blocked)
		}
	}
	if !Blocked(netip.Addr{}) {
		t.Error("the zero address passed")
	}
}

func TestPublicAddressPassesGuard(t *testing.T) {
	if blocked(mustAddr(t, "127.0.0.1"), true) {
		t.Error("loopback blocked with AllowLoopback")
	}
	if !blocked(mustAddr(t, "10.0.0.1"), true) {
		t.Error("private allowed with AllowLoopback")
	}
	if !Blocked(mustAddr(t, "127.0.0.1")) {
		t.Error("Blocked admits loopback")
	}
}

func TestControlRefusesPrivate(t *testing.T) {
	g := &Guard{}
	if err := g.control("tcp4", "10.0.0.1:80", nil); !errors.Is(err, ErrBlocked) {
		t.Errorf("10.0.0.1 passed control: %v", err)
	}
	if err := g.control("tcp4", "93.184.216.34:443", nil); err != nil {
		t.Errorf("public address refused: %v", err)
	}
	if err := g.control("tcp4", "garbage", nil); err == nil {
		t.Error("unparsable address passed control")
	}
}

func TestAttemptDeadline(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		remaining time.Duration
		left      int
		want      time.Duration
	}{
		{10 * time.Second, 1, 10 * time.Second}, // the last address takes what is left
		{10 * time.Second, 2, 5 * time.Second},
		{9 * time.Second, 3, 3 * time.Second},
		{10 * time.Second, 10, time.Second}, // an even share, however many
		{2 * time.Second, 2, time.Second},   // a short budget is not eaten by the first address
		{-time.Second, 2, -time.Second},     // already past: nothing to share
	} {
		if got := attemptDeadline(now, now.Add(tc.remaining), tc.left); !got.Equal(now.Add(tc.want)) {
			t.Errorf("%v over %d: %v, want %v", tc.remaining, tc.left, got.Sub(now), tc.want)
		}
	}
}

// A name whose every address is private is refused with a *BlockedError
// naming it; one with some public addresses dials only those.
func TestDialRefusesPrivateAndSkipsIt(t *testing.T) {
	var dialed []string
	g := &Guard{
		Resolver: fakeResolver{"private.example": {"10.0.0.1"}, "mixed.example": {"10.0.0.1", "93.184.216.34"}},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			return nil, errors.New("refused")
		},
	}
	_, err := g.DialContext(context.Background(), "tcp", "private.example:443")
	var be *BlockedError
	if !errors.As(err, &be) || !errors.Is(err, ErrBlocked) || be.Error() != "private.example resolves to a private address" {
		t.Errorf("private: err = %v, want a *BlockedError", err)
	}
	if _, err := g.DialContext(context.Background(), "tcp", "10.0.0.1:443"); !errors.Is(err, ErrBlocked) {
		t.Errorf("literal: err = %v, want ErrBlocked", err)
	}
	if _, err := g.DialContext(context.Background(), "tcp", "mixed.example:443"); err == nil || errors.Is(err, ErrBlocked) {
		t.Errorf("mixed: err = %v, want the dial's own", err)
	}
	if len(dialed) != 1 || dialed[0] != "93.184.216.34:443" {
		t.Errorf("dialed %v, want only the public address", dialed)
	}
	if _, err := (&Guard{Resolver: fakeResolver{"empty.example": nil}}).DialContext(context.Background(), "tcp", "empty.example:443"); err == nil || errors.Is(err, ErrBlocked) {
		t.Errorf("no addresses: err = %v, want a DNS error", err)
	}
	if _, err := g.DialContext(context.Background(), "tcp", "no-port"); err == nil {
		t.Error("an address without a port dialed")
	}
}

// http.Transport hands its dial a context with no deadline, so a lookup must
// get the budget too: a slow one must not outlive the check, holding a worker.
func TestDialBudgetBoundsTheLookup(t *testing.T) {
	var deadlined bool
	g := &Guard{Budget: 50 * time.Millisecond, Resolver: resolverFunc(func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		_, deadlined = ctx.Deadline()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			return nil, errors.New("the lookup was not cut short")
		}
	})}
	start := time.Now()
	_, err := g.DialContext(context.Background(), "tcp", "site.example:443")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the budget's deadline", err)
	}
	if !deadlined {
		t.Error("the lookup's context had no deadline")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v, want about the 50 ms budget", d)
	}
}

// The lookup and the connections share one deadline: what the lookup took is
// not given back to them.
func TestDialLookupSharesTheDeadlineWithTheConnections(t *testing.T) {
	var lookup, attempt time.Time
	g := &Guard{
		Budget: time.Minute,
		Resolver: resolverFunc(func(ctx context.Context, _ string) ([]net.IPAddr, error) {
			lookup, _ = ctx.Deadline()
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}),
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			attempt, _ = ctx.Deadline()
			return nil, errors.New("refused")
		},
	}
	if _, err := g.DialContext(context.Background(), "tcp", "site.example:443"); err == nil {
		t.Fatal("dialed")
	}
	if lookup.IsZero() || !attempt.Equal(lookup) {
		t.Errorf("lookup's deadline %v, the only attempt's %v: want one and the same", lookup, attempt)
	}
}

// A context's own deadline stands: the budget does not extend or replace it.
func TestDialKeepsTheContextsDeadline(t *testing.T) {
	want := time.Now().Add(time.Hour)
	ctx, cancel := context.WithDeadline(context.Background(), want)
	defer cancel()
	var got time.Time
	g := &Guard{Budget: time.Millisecond, Resolver: resolverFunc(func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		got, _ = ctx.Deadline()
		return nil, errors.New("no")
	})}
	if _, err := g.DialContext(ctx, "tcp", "site.example:443"); err == nil {
		t.Fatal("dialed")
	}
	if !got.Equal(want) {
		t.Errorf("lookup's deadline %v, want %v", got, want)
	}
}

func TestNewUsesTheSystemResolver(t *testing.T) {
	g := New()
	if g.Resolver != net.DefaultResolver || g.AllowLoopback {
		t.Errorf("New() = %+v, want the system resolver and no loopback", g)
	}
	// A guard with no resolver uses the system's; a literal needs none.
	if _, err := (&Guard{}).DialContext(context.Background(), "tcp", "127.0.0.1:1"); !errors.Is(err, ErrBlocked) {
		t.Errorf("zero guard, loopback literal: err = %v, want ErrBlocked", err)
	}
}

func TestCheckHostMixedResolution(t *testing.T) {
	ctx := context.Background()
	r := fakeResolver{"mixed.example": {"1.1.1.1", "10.0.0.1"}, "public.example": {"1.1.1.1", "2606:4700::1111"}}
	if err := checkHost(ctx, r, "mixed.example"); !errors.Is(err, ErrBlocked) {
		t.Errorf("mixed: err = %v, want ErrBlocked", err)
	}
	if err := checkHost(ctx, r, "public.example"); err != nil {
		t.Errorf("public: err = %v", err)
	}
	for _, literal := range []string{"10.0.0.1", "::1", "[::1]", "169.254.169.254"} {
		if err := checkHost(ctx, r, literal); !errors.Is(err, ErrBlocked) {
			t.Errorf("literal %s: err = %v, want ErrBlocked", literal, err)
		}
	}
	if err := checkHost(ctx, r, "1.1.1.1"); err != nil {
		t.Errorf("public literal: err = %v", err)
	}
	if err := checkHost(ctx, r, "missing.example"); err == nil || errors.Is(err, ErrBlocked) {
		t.Errorf("unknown name: err = %v, want a DNS error", err)
	}
	if err := checkHost(ctx, fakeResolver{"empty.example": nil}, "empty.example"); err == nil || errors.Is(err, ErrBlocked) {
		t.Errorf("no addresses: err = %v, want a DNS error", err)
	}
	// The exported form takes the system resolver; a literal needs no lookup.
	if err := CheckHost(ctx, nil, "10.0.0.1"); !errors.Is(err, ErrBlocked) {
		t.Errorf("CheckHost literal: err = %v, want ErrBlocked", err)
	}
	if err := CheckHost(ctx, net.DefaultResolver, ""); err == nil {
		t.Error("an empty host passed")
	}
}

func TestHTTPClientNoRedirect(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetHits.Add(1) }))
	defer target.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/secret-token", http.StatusFound)
	}))
	defer site.Close()
	g := &Guard{Resolver: net.DefaultResolver, AllowLoopback: true}
	c := g.HTTPClient(5 * time.Second)
	resp, err := c.Get(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("status %d, want the 302 itself", resp.StatusCode)
	}
	if n := targetHits.Load(); n != 0 {
		t.Errorf("the redirect target got %d requests", n)
	}
	tr := c.Transport.(*http.Transport)
	if tr.Proxy != nil || c.Timeout != 5*time.Second {
		t.Errorf("proxy set or timeout %v", c.Timeout)
	}
	// Without loopback the same client refuses the httptest server.
	if _, err := New().HTTPClient(5 * time.Second).Get(site.URL); !errors.Is(err, ErrBlocked) {
		t.Errorf("public-only guard: err = %v, want ErrBlocked", err)
	}
}
