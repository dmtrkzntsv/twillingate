package monitor

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"net/http"

	"github.com/dmtrkzntsv/twillingate/internal/shared/egress"
)

// newClient is the client every check shares: the guard dials, so a monitor
// (or a redirect hop, or an RDAP server) can never make this machine reach
// its own network; no proxy (a proxy would dial for us, past the guard), no
// cookie jar, no keep-alives, verification on against roots (nil: the
// system's), and the guard's budget as the handshake and response-header
// limit. Check sets its own redirect policy on a copy.
func newClient(g *egress.Guard, roots *x509.CertPool) *http.Client {
	// The transport detaches its dial and handshake from the request's
	// deadline, so the guard's budget bounds them too: a host that accepts
	// and stays silent is closed after it, not left holding a socket.
	limit := cmp.Or(g.Budget, egress.DialBudget)
	return &http.Client{Transport: &http.Transport{
		DialContext:            g.DialContext,
		TLSClientConfig:        &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DisableKeepAlives:      true,
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    limit,
		ResponseHeaderTimeout:  limit,
		MaxResponseHeaderBytes: 64 << 10,
	}}
}
