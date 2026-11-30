package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/tracker"
)

// trackerHooksPrefix is the tracker webhook route's path, before the
// connection's name: POST /hooks/tracker/<connection>
// (requisitioner.adoc#webhooks).
const trackerHooksPrefix = "/hooks/tracker/"

// maxTrackerHookBody caps a webhook's body: a larger one is refused (413)
// unread, and nudges nothing.
const maxTrackerHookBody = 5 << 20

// withTrackerHooks serves the tracker webhook route ahead of next (the
// Admin API). The route needs no admin session: the tracker calls it, and
// the signature is its only check.
func withTrackerHooks(next http.Handler, hooks http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, trackerHooksPrefix) {
			hooks.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// trackerHooks answers POST /hooks/tracker/<connection>: it verifies the
// tracker's signature with the connection's webhook-cred and, once
// verified, nudges the lookup: every Requisitioner on the connection, and
// the tracker relay's comment feed, polls at once. The payload is never
// read beyond its signature, logged or trusted: the poll is the one path
// that reads and claims tickets.
//
// 404: an unknown connection, or one without a webhook-cred. 401: a bad or
// missing signature. 413: a body over maxTrackerHookBody.
func trackerHooks(l *trackerLookup, lookupName func(string) (ident.ID, bool), log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, trackerHooksPrefix)
		var hook trackerHook
		id, ok := lookupName(name)
		if ok {
			hook, ok = l.webhook(id)
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		sig, ok := hookSignature(hook.kind, r.Header)
		if !ok {
			log.Info("tracker webhook: refused (no signature)", "connection", name)
			http.Error(w, "missing signature", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTrackerHookBody))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if !validHookSignature(hook.secret, body, sig) {
			log.Info("tracker webhook: refused (bad signature)", "connection", name)
			http.Error(w, "bad signature", http.StatusUnauthorized)
			return
		}
		n := l.nudge(id)
		log.Debug("tracker webhook: nudge", "connection", name, "projects", n)
		w.WriteHeader(http.StatusOK)
	})
}

// hookSignature is the hex HMAC-SHA256 a tracker of kind sent in h:
// Linear's Linear-Signature, or GitHub's X-Hub-Signature-256 less its
// "sha256=" prefix. False when it is missing.
func hookSignature(kind string, h http.Header) (string, bool) {
	switch kind {
	case tracker.KindLinear:
		s := strings.TrimSpace(h.Get("Linear-Signature"))
		return s, s != ""
	case tracker.KindGitHub:
		s, ok := strings.CutPrefix(strings.TrimSpace(h.Get("X-Hub-Signature-256")), "sha256=")
		return s, ok && s != ""
	}
	return "", false
}

// validHookSignature reports whether sig (hex) is body's HMAC-SHA256 under
// secret, compared in constant time.
func validHookSignature(secret, body []byte, sig string) bool {
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}
