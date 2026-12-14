package notify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"

	"github.com/dmtrkzntsv/twillingate/internal/shared/egress"
)

// The categories of a failed send, safe to show, log and store.
const (
	CategoryAuthFailed  = "auth_failed"         // HTTP 401 or 403, SMTP 535 or an authentication the server refused
	CategoryRefused     = "refused"             // any other HTTP status or SMTP reply code, or no STARTTLS
	CategoryUnreachable = "unreachable"         // a network error: no such host, refused, reset
	CategoryTimeout     = "timeout"             // no answer in time
	CategoryBlocked     = "blocked_destination" // not a public address (egress)
	CategoryInvalid     = "invalid"             // a URL Parse cannot use
)

// Failure is what a failed send says of itself: a category and, for refused
// and auth_failed, the HTTP status or SMTP code (else 0). It never holds text
// from the destination.
type Failure struct {
	Category string
	Code     int
}

// String is the category, then the code when there is one: "refused 404".
func (f Failure) String() string {
	if f.Code == 0 {
		return f.Category
	}
	return f.Category + " " + strconv.Itoa(f.Code)
}

// StatusError is a destination's refusal: the HTTP status (Service is not
// "smtp") or the SMTP reply code. It is ErrTemporary for an HTTP 5xx, 408 or
// 429 and an SMTP 4xx, else ErrPermanent.
type StatusError struct {
	Service string
	Status  int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s: %s: answered %d", e.kind(), e.Service, e.Status)
}

// Is makes errors.Is(err, ErrPermanent) or errors.Is(err, ErrTemporary) true,
// never both.
func (e *StatusError) Is(target error) bool { return target == e.kind() }

func (e *StatusError) kind() error {
	if e.Service == "smtp" {
		if e.Status >= 400 && e.Status < 500 {
			return ErrTemporary
		}
		return ErrPermanent
	}
	if e.Status >= 500 || e.Status == http.StatusRequestTimeout || e.Status == http.StatusTooManyRequests {
		return ErrTemporary
	}
	return ErrPermanent
}

var (
	// ErrInvalidURL marks a URL Parse cannot use.
	ErrInvalidURL = errors.New("invalid notification url")
	// ErrPermanent marks a send that retrying will not fix: a 4xx other than
	// 408 and 429, an authentication failure, an SMTP 5xx.
	ErrPermanent = errors.New("permanent notification failure")
	// ErrTemporary marks a send worth retrying: a network error, a timeout, a
	// 5xx, 408, 429 or an SMTP 4xx.
	ErrTemporary = errors.New("temporary notification failure")
)

var (
	errNoSTARTTLS  = errors.New("the server does not offer STARTTLS (add starttls=no to allow plain text)")
	errAuth        = errors.New("authentication failed")
	errBadRequest  = errors.New("request could not be built")
	errTimeout     = errors.New("timeout")
	errUnreachable = errors.New("unreachable")
)

// failed is a send that got no response: permanent and blocked_destination
// when the guard refused the address, else temporary, a timeout or
// unreachable. err's text is dropped, it can name the URL or the host.
func failed(service string, err error) error {
	switch {
	case errors.Is(err, egress.ErrBlocked):
		return fmt.Errorf("%w: %s: %w", ErrPermanent, service, egress.ErrBlocked)
	case isTimeout(err):
		return fmt.Errorf("%w: %s: %w", ErrTemporary, service, errTimeout)
	}
	return fmt.Errorf("%w: %s: %w", ErrTemporary, service, errUnreachable)
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.Is(err, errTimeout) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// Classify is err's category, read from its type and wrapped sentinels,
// never its text; nil is the zero Failure. It takes a Sender's errors and raw
// ones alike (a *url.Error, a *net.OpError): anything it does not know is
// unreachable.
func Classify(err error) Failure {
	var se *StatusError
	switch {
	case err == nil:
		return Failure{}
	case errors.Is(err, egress.ErrBlocked):
		return Failure{Category: CategoryBlocked}
	case errors.Is(err, ErrInvalidURL), errors.Is(err, errBadRequest):
		return Failure{Category: CategoryInvalid}
	case errors.As(err, &se):
		auth := se.Status == http.StatusUnauthorized || se.Status == http.StatusForbidden
		if se.Service == "smtp" {
			auth = se.Status == 535
		}
		if auth {
			return Failure{Category: CategoryAuthFailed, Code: se.Status}
		}
		return Failure{Category: CategoryRefused, Code: se.Status}
	case errors.Is(err, errAuth):
		return Failure{Category: CategoryAuthFailed}
	case errors.Is(err, errNoSTARTTLS):
		return Failure{Category: CategoryRefused}
	case isTimeout(err):
		return Failure{Category: CategoryTimeout}
	}
	return Failure{Category: CategoryUnreachable}
}
