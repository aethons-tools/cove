package main

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/webhook"
)

// trackerHooksPrefix is the tracker webhook route's path, before the
// connection's name: POST /hooks/tracker/<connection>
// (requisitioner.md#webhooks-and-the-backstop-poll).
const trackerHooksPrefix = "/hooks/tracker/"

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

// trackerHooks answers POST /hooks/tracker/<connection>: it checks the
// webhook with the connection's webhook-cred, reduces it to a signal, and
// publishes that to bus with this Jam's origin, as the signal hub's receiver
// does (signal-format.md#from-a-webhook-to-a-signal). It nudges nothing itself: the
// lookup's subscription does (trackerLookup.follow). The payload is never
// logged or trusted: the poll is the one path that reads and claims
// tickets.
//
// 200: published, or nothing to publish. 404: an unknown connection, or one
// without a webhook-cred. 401: a bad or missing signature. 413: a body over
// webhook.MaxBody.
func trackerHooks(l *trackerLookup, lookupName func(string) (ident.ID, bool), bus signal.Bus, origin string, log *slog.Logger) http.Handler {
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
		body, err := webhook.Verify(hook.kind, hook.secret, r.Header, r.Body)
		switch {
		case errors.Is(err, webhook.ErrTooLarge):
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		case errors.Is(err, webhook.ErrSignature):
			log.Info("tracker webhook: refused (bad or missing signature)", "connection", name)
			http.Error(w, "bad or missing signature", http.StatusUnauthorized)
			return
		case err != nil:
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		s, ok, err := webhook.Reduce(hook.kind, name, r.Header, body, time.Now())
		if err != nil {
			// The error can quote the payload: don't log it.
			log.Info("tracker webhook: refused (bad payload)", "connection", name)
			http.Error(w, "bad payload", http.StatusBadRequest)
			return
		}
		if ok {
			s.Origin = origin
			bus.Publish(s)
			log.Debug("tracker webhook: published", "connection", name, "id", s.ID)
		}
		w.WriteHeader(http.StatusOK)
	})
}
