// Package notify sends one text message to one channel named by a URL.
// The URL formats are shoutrrr's: telegram, ntfy, slack, discord, generic
// (a JSON webhook) and smtp. A send's error names the service and a category
// (Classify) only: never the URL, the host or an underlying error's text,
// which can echo either. A refusal is a *StatusError with the HTTP status or
// the SMTP reply code.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Message is what a notification says. Title and Link may be empty.
type Message struct {
	Title, Body, Link string
}

// Text renders the message as one text for services that take no title:
// Title, Body and Link on their own lines, empty parts left out.
func (m Message) Text() string {
	var parts []string
	for _, p := range []string{m.Title, m.Body, m.Link} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "\n")
}

// Sender delivers a Message to one channel.
type Sender interface {
	Send(ctx context.Context, m Message) error
	// Service is the URL scheme name, for display ("telegram").
	Service() string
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

const timeout = 15 * time.Second

// Options are what a Sender connects with.
type Options struct {
	// HTTPClient sends for the HTTP-based services (nil: one with a 15s
	// timeout).
	HTTPClient *http.Client
	// Dial connects to the SMTP server (nil: a net.Dialer); it is given 15s.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Parse turns a notification URL into a Sender.
func Parse(raw string) (Sender, error) {
	return ParseWithOptions(raw, Options{})
}

// ParseWith is Parse with the HTTP client the HTTP-based senders use; a nil
// client means one with a 15s timeout.
func ParseWith(raw string, c *http.Client) (Sender, error) {
	return ParseWithOptions(raw, Options{HTTPClient: c})
}

// ParseWithOptions is Parse with the HTTP client and the SMTP dialer o names.
func ParseWithOptions(raw string, o Options) (Sender, error) {
	c := o.HTTPClient
	if c == nil {
		c = &http.Client{Timeout: timeout}
	}
	if strings.TrimSpace(raw) == "" {
		return nil, invalid("", "url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		// url.Error carries the raw URL; say nothing of it.
		return nil, invalid("", "url is malformed")
	}
	switch u.Scheme {
	case "telegram":
		return parseTelegram(u, c)
	case "ntfy":
		return parseNtfy(u, c)
	case "slack":
		return parseSlack(u, c)
	case "discord":
		return parseDiscord(u, c)
	case "generic", "generic+http":
		return parseGeneric(u, c)
	case "smtp":
		return parseSMTP(u, o.Dial)
	case "":
		return nil, invalid("", "scheme is missing")
	}
	return nil, invalid("", "unknown scheme "+quoteScheme(u.Scheme))
}

func quoteScheme(s string) string {
	if len(s) > 20 {
		s = s[:20]
	}
	return fmt.Sprintf("%q", s)
}

func invalid(service, problem string) error {
	if service == "" {
		return fmt.Errorf("%w: %s", ErrInvalidURL, problem)
	}
	return fmt.Errorf("%w: %s: %s", ErrInvalidURL, service, problem)
}

// post sends body to rawURL and classifies the outcome. The error names the
// service and the status or category only: paths and queries carry tokens.
func post(ctx context.Context, c *http.Client, service, rawURL string, header http.Header, user, pass string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %s: %w", ErrPermanent, service, errBadRequest)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := c.Do(req)
	if err != nil {
		return failed(service, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return &StatusError{Service: service, Status: resp.StatusCode}
}

func postJSON(ctx context.Context, c *http.Client, service, rawURL string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("%w: %s: %w", ErrPermanent, service, errBadRequest)
	}
	h := http.Header{"Content-Type": {"application/json"}}
	return post(ctx, c, service, rawURL, h, "", "", b)
}
