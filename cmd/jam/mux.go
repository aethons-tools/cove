package main

import (
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc"

	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

// serveMux serves h (grpcMux's, perhaps behind destHostRouter) on one TLS
// listener. A single native http.Server terminates TLS and negotiates
// h2/http1 per connection. It blocks until lis closes.
func serveMux(lis net.Listener, tlsCfg *tls.Config, h http.Handler) error {
	srv := &http.Server{Handler: h, TLSConfig: tlsCfg}
	return srv.ServeTLS(lis, "", "")
}

// grpcMux serves both the broker (HTTP/1.1 and HTTP/2) and the Attach gRPC
// server: requests with content-type application/grpc are handed to the gRPC
// server (grpc-go's ServeHTTP path), everything else to httpHandler (the
// broker).
func grpcMux(gs *grpc.Server, httpHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			gs.ServeHTTP(w, r)
			return
		}
		httpHandler.ServeHTTP(w, r)
	})
}

// squawksMux routes the paths jam.CoveHandlerFor names to their handlers:
// "/squawks" and its subpaths (targets, commit, call-in, leave, and the ask
// routes) to squawksH, "/escalate" to escH, "/end", "/idle", "/mute" and
// "/kept" to turnEndH, "/alarms" and "/alarms/{name}" to alarmH, "/exposures"
// and "/exposures/{name}" to exposureH, "/report" to reportH, "/mission" to
// missionH, and "/focus" to focusH; every other path goes to broker
// unchanged. Used to mount Jam's brokered ticket-squawk endpoint (its
// target-discovery and commit-cursor subpaths included) and its brokered
// escalation-category endpoint on the same cove-facing handler as the broker,
// without disturbing the broker's own routing.
func squawksMux(squawksH, escH, turnEndH, alarmH, exposureH, reportH, missionH, focusH, broker http.Handler) http.Handler {
	byHandler := map[jam.CoveHandler]http.Handler{
		jam.CoveSquawks: squawksH, jam.CoveEscalate: escH, jam.CoveTurnEnd: turnEndH, jam.CoveAlarms: alarmH,
		jam.CoveExposures: exposureH, jam.CoveReport: reportH, jam.CoveMission: missionH, jam.CoveFocus: focusH,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := byHandler[jam.CoveHandlerFor(r.URL.Path)]; ok {
			h.ServeHTTP(w, r)
			return
		}
		broker.ServeHTTP(w, r)
	})
}

// coveHTTPHandler builds the cove-facing HTTP handler: the broker, plus the
// intercom endpoints (/squawks and its subpaths) and /escalate whenever Jam
// has an intercom log (with or without a Requisitioner — a personal session needs
// the intercom too) or a Requisitioner (whose coves have always had /escalate; with
// no log their sends fail with a clean 503). With neither, the broker alone —
// plus GET /connector, which is always mounted.
// messaging is the intercom a cove-facing handler serves: the posting rules,
// the channel log and the legacy log inboxes still reach.
type messaging struct {
	ic     *jam.Intercom
	log    intercom.Store
	legacy jam.LegacyInbox
	att    *jam.Attachments // nil: attachments off
	boards *jam.Boards      // nil: whiteboards off
	// events is the session-event store the observe routes read; nil: off.
	events sessionevents.Store
	// quiet marks the deliveries a session's assistant kept from waking it
	// (the wake-on engine); nil: none.
	quiet jam.QuietNotes
	// books serves /squawks/books/; nil: books off.
	books *jam.BooksRoutes
	// work serves /squawks/work, the unit tools; nil: off.
	work jam.SessionWork
}

func coveHTTPHandler(broker http.Handler, st jam.Store, sup *jam.Supervisor, msg *messaging, requisitioner bool, tickets jam.TicketReporter, previewURL func(actorID, name string) (string, error), log *slog.Logger) http.Handler {
	// GET /connector (the identity's client env) and GET /context (its session
	// context, recompiled live) are always served, ahead of the broker's
	// destination routes.
	connH := jam.NewConnectorHandler(st, time.Now, log)
	ctxH := jam.NewContextHandler(st, sup, time.Now, log)
	withCoveEndpoints := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch jam.CoveHandlerFor(r.URL.Path) {
			case jam.CoveConnector:
				connH.ServeHTTP(w, r)
				return
			case jam.CoveContext:
				ctxH.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	if msg == nil && !requisitioner {
		return withCoveEndpoints(broker)
	}
	squawksH := jam.NewSquawksHandler(st, nil, nil, nil, log) // with no log, sends and reads answer 503
	if msg != nil {
		squawksH = jam.NewSquawksHandler(st, msg.ic, msg.log, msg.legacy, log)
		squawksH.SetAttachments(msg.att)
		squawksH.SetBoards(msg.boards)
		if msg.quiet != nil {
			squawksH.SetQuietNotes(msg.quiet)
		}
		if msg.events != nil {
			squawksH.SetObserve(msg.events)
		}
		if msg.books != nil {
			squawksH.SetBooks(msg.books)
		}
		if msg.work != nil {
			squawksH.SetWork(msg.work)
		}
	}
	escH := jam.NewEscalateHandler(st, sup, log)
	log.Info("Jam messages: mounted", "path", "/squawks")
	turnEndH := jam.NewTurnEndHandler(st, sup, log)
	alarmH := jam.NewAlarmHandler(st, sup, log)
	exposureH := jam.NewExposureHandler(st, sup, previewURL, log)
	reportH := jam.NewReportHandler(st, tickets, sup, time.Now, log)
	if msg != nil {
		reportH.SetIntercom(msg.ic) // the summary goes to the unit's work log
	}
	missionH := jam.NewMissionHandler(st, sup, log)
	focusH := jam.NewFocusHandler(st, sup, log)
	log.Info("Jam mission: mounted", "path", "/mission")
	log.Info("Jam focus: mounted", "path", "/focus")
	log.Info("Jam escalate: mounted", "path", "/escalate")
	log.Info("Jam turn-end: mounted", "paths", "/end,/idle,/mute,/kept")
	log.Info("Jam alarms: mounted", "paths", "/alarms,/alarms/{name}")
	log.Info("Jam exposures: mounted", "paths", "/exposures,/exposures/{name}", "previews", previewURL != nil)
	log.Info("Jam report: mounted", "path", "/report")
	return withCoveEndpoints(squawksMux(squawksH, escH, turnEndH, alarmH, exposureH, reportH, missionH, focusH, broker))
}

// withMetrics serves exactly /metrics with metrics (when non-nil) ahead of next.
func withMetrics(next, metrics http.Handler) http.Handler {
	if metrics == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if jam.CoveHandlerFor(r.URL.Path) == jam.CoveMetrics {
			metrics.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
