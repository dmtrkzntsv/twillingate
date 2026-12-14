package notify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/shared/egress"
)

func TestClassify(t *testing.T) {
	timeoutErr := &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}
	for _, tc := range []struct {
		name string
		err  error
		want Failure
	}{
		{"nil", nil, Failure{}},
		{"invalid url", invalid("smtp", "host is missing"), Failure{Category: CategoryInvalid}},
		{"blocked", &egress.BlockedError{Host: "x.example"}, Failure{Category: CategoryBlocked}},
		{"blocked, wrapped", &url.Error{Op: "Post", URL: "http://x", Err: &egress.BlockedError{Host: "x"}}, Failure{Category: CategoryBlocked}},
		{"deadline", context.DeadlineExceeded, Failure{Category: CategoryTimeout}},
		{"net timeout", timeoutErr, Failure{Category: CategoryTimeout}},
		{"http 401", &StatusError{Service: "generic", Status: 401}, Failure{Category: CategoryAuthFailed, Code: 401}},
		{"http 403", &StatusError{Service: "slack", Status: 403}, Failure{Category: CategoryAuthFailed, Code: 403}},
		{"http 404", &StatusError{Service: "generic", Status: 404}, Failure{Category: CategoryRefused, Code: 404}},
		{"http 503", &StatusError{Service: "ntfy", Status: 503}, Failure{Category: CategoryRefused, Code: 503}},
		{"smtp 535", &StatusError{Service: "smtp", Status: 535}, Failure{Category: CategoryAuthFailed, Code: 535}},
		{"smtp 550", &StatusError{Service: "smtp", Status: 550}, Failure{Category: CategoryRefused, Code: 550}},
		{"smtp 421", &StatusError{Service: "smtp", Status: 421}, Failure{Category: CategoryRefused, Code: 421}},
		{"smtp auth without a code", smtpFailure(errAuth), Failure{Category: CategoryAuthFailed}},
		{"smtp no starttls", smtpFailure(errNoSTARTTLS), Failure{Category: CategoryRefused}},
		{"refused connection", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, Failure{Category: CategoryUnreachable}},
		{"anything else", errors.New("boom"), Failure{Category: CategoryUnreachable}},
	} {
		if got := Classify(tc.err); got != tc.want {
			t.Errorf("%s: Classify = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestClassifyNeverNeedsText(t *testing.T) {
	err := &url.Error{Op: "Post", URL: "https://hooks.example/secret-token", Err: errors.New("dial tcp: lookup hooks.example: no such host")}
	f := Classify(err)
	if f.Category != CategoryUnreachable {
		t.Errorf("Classify = %+v, want unreachable", f)
	}
	if s := fmt.Sprint(f); strings.Contains(s, "secret-token") || strings.Contains(s, "hooks.example") {
		t.Errorf("Classify renders %q", s)
	}
}

func TestFailureString(t *testing.T) {
	for f, want := range map[Failure]string{
		{}:                                     "",
		{Category: CategoryTimeout}:            "timeout",
		{Category: CategoryRefused, Code: 404}: "refused 404",
		{Category: CategoryAuthFailed, Code: 535}: "auth_failed 535",
	} {
		if got := f.String(); got != want {
			t.Errorf("%+v.String() = %q, want %q", f, got, want)
		}
	}
}

// A sender's error says the service and a category only: never the URL, the
// host or the underlying error's text, which can echo either.
func TestSendErrorsAreSafe(t *testing.T) {
	// A transport error carrying the URL.
	s, err := ParseWith("generic://hooks.example/secret-token?k=secret-token", &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("dial hooks.example secret-token")
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), Message{Title: "x"})
	if !errors.Is(err, ErrTemporary) || Classify(err).Category != CategoryUnreachable {
		t.Errorf("err = %v, want temporary unreachable", err)
	}
	if strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "hooks.example") {
		t.Errorf("error leaks: %v", err)
	}
	// A refusal: the status, not the host.
	srv, _ := newServer(t, http.StatusNotFound)
	err = mustParse(t, "generic://hooks.example/secret-token", srv).Send(context.Background(), Message{})
	var se *StatusError
	if !errors.As(err, &se) || se.Status != 404 || se.Service != "generic" || !errors.Is(err, ErrPermanent) {
		t.Errorf("err = %#v, want a permanent *StatusError 404", err)
	}
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("error leaks: %v", err)
	}
}

// A destination that redirects to a secret-bearing URL is not followed
// through the guard's client: the send is refused with the redirect's status
// and the target never hears of it.
func TestGuardedSendDoesNotFollowRedirects(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer target.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/secret-token", http.StatusFound)
	}))
	defer site.Close()
	g := &egress.Guard{Resolver: net.DefaultResolver, AllowLoopback: true}
	s, err := ParseWithOptions("generic+http://"+strings.TrimPrefix(site.URL, "http://")+"/x", Options{HTTPClient: g.HTTPClient(5 * time.Second), Dial: g.DialContext})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), Message{Title: "x"})
	if f := Classify(err); f != (Failure{Category: CategoryRefused, Code: 302}) || !errors.Is(err, ErrPermanent) {
		t.Errorf("err = %v (%+v), want permanent refused 302", err, f)
	}
	if strings.Contains(err.Error(), "secret-token") {
		t.Errorf("error leaks the redirect target: %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the redirect target got %d requests", n)
	}
}

// A blocked destination is a permanent failure, over HTTP and SMTP.
func TestBlockedSendIsPermanent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	g := egress.New()
	o := Options{HTTPClient: g.HTTPClient(5 * time.Second), Dial: g.DialContext}
	host := strings.TrimPrefix(srv.URL, "http://")
	for _, raw := range []string{"generic+http://" + host + "/x", "smtp://" + host + "/?from=a@b.test&to=c@d.test"} {
		s, err := ParseWithOptions(raw, o)
		if err != nil {
			t.Fatal(err)
		}
		err = s.Send(context.Background(), Message{Title: "x"})
		if !errors.Is(err, ErrPermanent) || errors.Is(err, ErrTemporary) || Classify(err).Category != CategoryBlocked {
			t.Errorf("%s: err = %v, want permanent blocked_destination", s.Service(), err)
		}
		if strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("%s: error names the address: %v", s.Service(), err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the server got %d requests", n)
	}
}

func TestSMTPUsesDial(t *testing.T) {
	var dialed []string
	dialErr := errors.New("dial tcp mail.example:587: secret-host")
	s, err := ParseWithOptions("smtp://mail.example/?from=a@b.test&to=c@d.test", Options{
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("the dial has no deadline")
			}
			dialed = append(dialed, network+" "+addr)
			return nil, dialErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), Message{Title: "x"})
	if len(dialed) != 1 || dialed[0] != "tcp mail.example:587" {
		t.Errorf("dialed %v, want [tcp mail.example:587]", dialed)
	}
	if !errors.Is(err, ErrTemporary) || Classify(err).Category != CategoryUnreachable {
		t.Errorf("err = %v, want temporary unreachable", err)
	}
	if strings.Contains(err.Error(), "secret-host") || strings.Contains(err.Error(), "mail.example") {
		t.Errorf("error leaks: %v", err)
	}
}

// An SMTP refusal keeps its code and kind, never the server's text.
func TestSMTPRefusalIsAStatus(t *testing.T) {
	for code, kind := range map[int]error{550: ErrPermanent, 451: ErrTemporary} {
		err := smtpFailure(&textproto.Error{Code: code, Msg: "user secret@example.test unknown"})
		var se *StatusError
		if !errors.As(err, &se) || se.Status != code || se.Service != "smtp" || !errors.Is(err, kind) {
			t.Errorf("%d: err = %#v", code, err)
		}
		if strings.Contains(err.Error(), "secret@") {
			t.Errorf("%d: error leaks: %v", code, err)
		}
	}
}

func TestParseWithOptionsDefaults(t *testing.T) {
	s, err := ParseWithOptions("generic://example.com/hook", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if g := s.(*generic); g.c == nil || g.c.Timeout != timeout {
		t.Errorf("default client %+v, want a %v timeout", g.c, timeout)
	}
	if _, err := ParseWithOptions("", Options{}); !errors.Is(err, ErrInvalidURL) {
		t.Errorf("empty: err = %v", err)
	}
}
