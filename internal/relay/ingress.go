package relay

import (
	"context"
	"errors"

	"github.com/aethons-tools/cove/internal/intercom"
)

// ingressTick polls each project on this Service and appends new, routable
// foreign events to the Log with a deterministic id, idempotently.
func (e *Engine) ingressTick(ctx context.Context) {
	service := e.surf.Service()
	e.ingressShort = false
	for _, project := range e.dir.Projects(service) {
		evts, next, err := e.surf.Poll(ctx, project, e.cur.Ingress(service, project))
		if err != nil {
			e.log.Warn("relay: ingress poll failed", "service", service, "project", project, "error", err.Error())
			e.ingressShort = true
			continue // do NOT advance the cursor
		}
		failed := false
		var unrouted []string
		for _, ev := range evts {
			id := "in:" + service + ":" + ev.ForeignID
			if e.seen[id] {
				continue
			}
			r, ok := e.dir.Route(service, project, ev)
			if !ok {
				e.log.Warn("relay: unrouted ingress event", "service", service, "foreign", ev.ForeignID)
				unrouted = append(unrouted, id)
				continue
			}
			m := intercom.Squawk{ID: id, From: r.From, Body: ev.Body, At: ev.At, ReplyTo: r.ReplyTo, ContentType: ev.ContentType,
				Origin: r.Origin, OriginRef: r.OriginRef}
			if err := e.dir.Post(r, m); errors.Is(err, ErrPermanent) {
				// Skipped for good (never retried, never holding the cursor): the
				// same event would fail the same way on every poll.
				e.log.Warn("relay: ingress event dropped", "service", service, "foreign", ev.ForeignID, "error", err.Error())
				e.seen[id] = true
				continue
			} else if err != nil {
				e.log.Warn("relay: ingress append failed", "service", service, "foreign", ev.ForeignID, "error", err.Error())
				failed = true
				continue
			}
			e.seen[id] = true
		}
		if failed {
			e.ingressShort = true
			// A transient append failure must not advance the cursor: leave
			// it so the next tick re-Polls (over-reports) and retries the
			// failed append. Idempotency (via `seen`) makes the replay safe.
			continue
		}
		// The cursor moves on: an unrouted event is marked seen so a feed
		// whose since is inclusive (GitHub) handing it back next poll is
		// neither routed nor warned again. (A held cursor re-routes it.)
		for _, id := range unrouted {
			e.seen[id] = true
		}
		if err := e.cur.SetIngress(service, project, next); err != nil {
			e.log.Warn("relay: set ingress cursor failed", "service", service, "project", project, "error", err.Error())
		}
	}
}
