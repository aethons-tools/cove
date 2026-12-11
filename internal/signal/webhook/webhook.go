// Package webhook checks a GitHub, Linear or GitLab webhook and reduces it
// to one signal (signal-format.md#from-a-webhook-to-a-signal). Jam's own tracker webhook
// route and the jam-hub receiver run the same code. Nothing here logs a
// secret or a payload.
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
)

// MaxBody caps a webhook's body: a larger one is refused unread.
const MaxBody = 5 << 20

var (
	// ErrTooLarge is a body over MaxBody (413).
	ErrTooLarge = errors.New("webhook: body over 5 MiB")
	// ErrSignature is a missing or bad signature, or GitLab token (401).
	ErrSignature = errors.New("webhook: bad or missing signature")
	// ErrSource is a source kind other than github, linear or gitlab.
	ErrSource = errors.New("webhook: unknown source")
	// ErrPayload is a verified body that isn't the webhook it says it is
	// (400).
	ErrPayload = errors.New("webhook: bad payload")
)

// Verify reads body, at most MaxBody, and checks its HMAC-SHA256 under
// secret, in constant time, against X-Hub-Signature-256 (github) or
// Linear-Signature (linear). GitLab signs nothing: for gitlab, it compares
// the X-Gitlab-Token header with secret in constant time. It returns the
// body once it is verified.
func Verify(kind signal.Source, secret []byte, h http.Header, body io.Reader) ([]byte, error) {
	var valid func(body []byte) bool
	if kind == signal.SourceGitLab {
		token := h.Get("X-Gitlab-Token")
		valid = func([]byte) bool { return validToken(secret, token) }
	} else {
		sig, err := signature(kind, h)
		if err != nil {
			return nil, err
		}
		valid = func(b []byte) bool { return len(secret) > 0 && validSignature(secret, b, sig) }
	}
	b, err := io.ReadAll(io.LimitReader(body, MaxBody+1))
	if err != nil {
		return nil, fmt.Errorf("webhook: read body: %w", err)
	}
	if len(b) > MaxBody {
		return nil, ErrTooLarge
	}
	if !valid(b) {
		return nil, ErrSignature
	}
	return b, nil
}

// validToken reports whether token is secret, compared in constant time
// (of their SHA-256 sums, so not even the length leaks). An empty secret or
// token is never valid.
func validToken(secret []byte, token string) bool {
	if len(secret) == 0 || token == "" {
		return false
	}
	want, got := sha256.Sum256(secret), sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

// signature is the hex HMAC-SHA256 the source of kind sent in h: Linear's
// Linear-Signature, or GitHub's X-Hub-Signature-256 less its "sha256="
// prefix.
func signature(kind signal.Source, h http.Header) (string, error) {
	switch kind {
	case signal.SourceLinear:
		if s := strings.TrimSpace(h.Get("Linear-Signature")); s != "" {
			return s, nil
		}
	case signal.SourceGitHub:
		s, ok := strings.CutPrefix(strings.TrimSpace(h.Get("X-Hub-Signature-256")), "sha256=")
		if ok && s != "" {
			return s, nil
		}
	default:
		return "", fmt.Errorf("%w %q", ErrSource, kind)
	}
	return "", ErrSignature
}

// validSignature reports whether sig (hex) is body's HMAC-SHA256 under
// secret, compared in constant time.
func validSignature(secret, body []byte, sig string) bool {
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}

// Reduce turns a verified webhook from connection into its signal: the
// headers name the delivery (the id) and, for GitHub and GitLab, the
// event; the body gives the block, and nothing else of it is kept. False
// when the webhook names nothing a block can hold, such as GitHub's ping:
// it publishes nothing. received is the signal's at when the payload gives no time.
func Reduce(kind signal.Source, connection string, h http.Header, body []byte, received time.Time) (signal.Signal, bool, error) {
	var (
		s   signal.Signal
		ok  bool
		err error
	)
	switch kind {
	case signal.SourceGitHub:
		s, ok, err = reduceGitHub(h, body)
	case signal.SourceLinear:
		s, ok, err = reduceLinear(h, body)
	case signal.SourceGitLab:
		s, ok, err = reduceGitLab(h, body)
	default:
		return signal.Signal{}, false, fmt.Errorf("%w %q", ErrSource, kind)
	}
	if err != nil || !ok {
		return signal.Signal{}, false, err
	}
	s.V, s.Source, s.Connection = signal.Version, kind, connection
	if s.At.IsZero() {
		s.At = received
	}
	s.At = s.At.UTC()
	return s, true, nil
}

// delivery is the signal id for a webhook: its source and delivery header.
func delivery(kind signal.Source, h http.Header, header string) (string, error) {
	d := strings.TrimSpace(h.Get(header))
	if d == "" {
		return "", fmt.Errorf("%w: no %s", ErrPayload, header)
	}
	return string(kind) + ":" + d, nil
}

// firstTime is the first of ts that parses as RFC 3339, or the zero time.
func firstTime(ts ...string) time.Time {
	for _, s := range ts {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
