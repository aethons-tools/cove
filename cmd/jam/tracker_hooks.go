package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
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
// does (signal-format.md#from-a-webhook-to-a-signal). It nudges nothing
// itself: the PR watchers' subscriptions do. The payload is never logged or
// trusted: the PR watchers' reads are the one path that reads pull
// requests.
//
// 200: published, or nothing to publish. 404: an unknown connection, or one
// without a webhook-cred. 401: a bad or missing signature. 413: a body over
// webhook.MaxBody.
func trackerHooks(l *connSignals, lookupName func(string) (ident.ID, bool), bus signal.Bus, origin string, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, trackerHooksPrefix)
		var hook connHook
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

// connHook is a connection's webhook on Jam's own route: its kind (which
// signature header it sends, and the signal's source) and the
// webhook-cred's value, the signing secret.
type connHook struct {
	kind   signal.Source
	secret []byte
}

// connSignals is serve's view of its github and gitlab connections'
// signals (pr-watcher.md#webhooks): the webhook secrets Jam's own route
// checks (setWebhook), and each connection's signal health, which it keeps
// from the bus's github and gitlab signals (follow). A connection is healthy
// once a signal on it arrived within the last backstop, and its PR watcher
// then polls every backstop instead of its poll-interval.
type connSignals struct {
	health   *signal.Health // by connection name
	backstop time.Duration  // runtime.dispatch.backstop-interval
	// hub: a Google Cloud signal hub is set (runtime.signal-hub), so
	// webhooks can reach a connection without its webhook-cred.
	hub bool

	mu    sync.RWMutex
	hooks map[ident.ID]connHook // by connection: the ones with a webhook-cred
}

func newConnSignals() *connSignals {
	return &connSignals{health: signal.NewHealth(time.Now), hooks: map[ident.ID]connHook{}}
}

// setWebhook holds conn's webhook: its kind ("github" or "gitlab") and
// signing secret (GitLab's token). It refuses an empty secret: anyone could
// sign with it.
func (l *connSignals) setWebhook(conn ident.ID, kind string, secret []byte) error {
	if len(secret) == 0 {
		return errors.New("the signing secret is empty")
	}
	src := signal.Source(kind)
	if src != signal.SourceGitHub && src != signal.SourceGitLab {
		return fmt.Errorf("a %s connection takes no webhooks", kind)
	}
	l.mu.Lock()
	l.hooks[conn] = connHook{kind: src, secret: secret}
	l.mu.Unlock()
	return nil
}

// webhook is conn's webhook; false when serve holds none for it (an unknown
// connection, or one without a webhook-cred).
func (l *connSignals) webhook(conn ident.ID) (connHook, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	h, ok := l.hooks[conn]
	return h, ok
}

// webhooks is conn's webhook state: WebhooksHealthy with a signal on it
// within the last backstop; else WebhooksOff when nothing can deliver one
// (no webhook-cred and no Google Cloud hub), and WebhooksNotHeardFrom when
// something can.
func (l *connSignals) webhooks(conn jam.Connection) string {
	switch {
	case l.health.Healthy(conn.Name, l.backstop):
		return jam.WebhooksHealthy
	case conn.WebhookCred == "" && !l.hub:
		return jam.WebhooksOff
	}
	return jam.WebhooksNotHeardFrom
}

// codeHostSignals are the signals connSignals follows.
var codeHostSignals = signal.Filter{Sources: []signal.Source{signal.SourceGitHub, signal.SourceGitLab}}

// follow subscribes to bus's github and gitlab signals, and takes them until
// ctx ends: each records its connection's health.
func (l *connSignals) follow(ctx context.Context, bus signal.Bus) {
	ch, cancel := bus.Subscribe(codeHostSignals)
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case s, ok := <-ch:
				if !ok {
					return
				}
				l.health.Observe(s)
			}
		}
	}()
}
