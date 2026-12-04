package relay

import (
	"context"
	"io"
	"log/slog"
	"time"

	"github.com/aethons-tools/cove/internal/intercom"
)

const (
	defaultEgressPoll  = 2 * time.Second
	defaultIngressPoll = 15 * time.Second
)

// Engine bridges the message Log to one external Service (surf). It runs an
// egress loop (deliver outbound) and an ingress loop (append inbound) on
// independent tickers.
//
// seen is populated once by New (before Run is ever called) and thereafter
// mutated ONLY by the ingress loop, which runs on a single goroutine — so no
// other goroutine ever touches seen and no mutex guards it. Do not read or
// write seen from the egress loop or from any other caller.
type Engine struct {
	surf Surface
	lg   intercom.Store
	mk   Markers
	cur  Cursors
	dir  Directory
	cfg  Config
	log  *slog.Logger
	seen map[string]bool // inbound ids for surf.Service() already in the Log, dropped, or unrouted
	// waitLogged is the end of the last rate-limit wait egress logged
	// (egress loop only): one Warn per wait.
	waitLogged time.Time
	kick       chan struct{} // a pending Kick of ingress (buffered 1: kicks coalesce)
	// ingressShort: the last ingress read failed or appended short
	// (ingress loop only), so the next is at IngressPoll.
	ingressShort bool
	egressKick   chan struct{} // a pending KickEgress (buffered 1: kicks coalesce)
}

// New constructs an Engine for surf, rebuilding seen from the Log's existing
// "in:"+surf.Service()+":" prefixed ids so a restart never re-ingests events
// already recorded. Zero Config fields and a nil logger get defaults.
func New(surf Surface, lg intercom.Store, mk Markers, cur Cursors, dir Directory, cfg Config, log *slog.Logger) *Engine {
	if cfg.EgressPoll <= 0 {
		cfg.EgressPoll = defaultEgressPoll
	}
	if cfg.IngressPoll <= 0 {
		cfg.IngressPoll = defaultIngressPoll
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	e := &Engine{surf: surf, lg: lg, mk: mk, cur: cur, dir: dir, cfg: cfg, log: log, seen: map[string]bool{}, kick: make(chan struct{}, 1), egressKick: make(chan struct{}, 1)}
	prefix := "in:" + surf.Service() + ":"
	for _, id := range lg.SeenIDs(prefix) {
		e.seen[id] = true
	}
	return e
}

// Run drives both loops until ctx is cancelled (egress in a goroutine,
// ingress inline so Run blocks until ingress observes cancellation). The
// egress loop only starts when cfg.EgressEnabled; ingress always runs.
func (e *Engine) Run(ctx context.Context) {
	if e.cfg.EgressEnabled {
		go e.loop(ctx, func() time.Duration { return e.cfg.EgressPoll }, e.egressKick, e.egressTick)
	}
	e.loop(ctx, e.ingressInterval, e.kick, e.ingressTick)
}

// ingressInterval is the ingress poll's interval now: cfg.IngressInterval's,
// else cfg.IngressPoll. It is IngressPoll after a read that failed or
// appended short, and while the surface (a Backoff) waits out a rate limit,
// so a kick's read lost to either is retried soon, not a backstop later.
func (e *Engine) ingressInterval() time.Duration {
	if b, ok := e.surf.(Backoff); e.ingressShort || ok && time.Now().Before(b.Until()) {
		return e.cfg.IngressPoll
	}
	if e.cfg.IngressInterval != nil {
		if d := e.cfg.IngressInterval(); d > 0 {
			return d
		}
	}
	return e.cfg.IngressPoll
}

// Kick asks the ingress loop to read the Service now (a tracker webhook
// nudge); kicks while one is pending coalesce. It never blocks.
func (e *Engine) Kick() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// KickEgress asks the egress loop to read the Log now (an append's
// `intercom` signal); kicks while one is pending coalesce. It never blocks.
func (e *Engine) KickEgress() {
	select {
	case e.egressKick <- struct{}{}:
	default:
	}
}

// loop runs tick immediately, then again interval() after each run and on
// every receive from kick (nil: never), until ctx.Done() fires.
func (e *Engine) loop(ctx context.Context, interval func() time.Duration, kick <-chan struct{}, tick func(context.Context)) {
	tick(ctx)
	t := time.NewTimer(interval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick(ctx)
		case <-kick:
			tick(ctx)
			t.Stop()
		}
		t.Reset(interval())
	}
}
