package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"gocloud.dev/pubsub"

	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/webhook"
)

// publishTimeout bounds one publish, so a stuck topic answers 503 before
// the source gives up on the delivery.
const publishTimeout = 8 * time.Second

// source is one webhook source: the connection it stands for, by name.
type source struct {
	Kind   signal.Source
	Secret []byte
}

// config is the receiver's config, from the environment
// (usage/jam-hub/receiver.md).
type config struct {
	Topic   string
	Sources map[string]source
	// Skipped names each linear source, which is skipped: Jam reads no
	// tracker. The receiver warns of each at start.
	Skipped []string
}

// sourceName is a source's name: a Jam connection name.
var sourceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// secretVar is the variable that holds the named source's secret: the name
// upper-cased, with - as _.
func secretVar(name string) string {
	return "JAM_HUB_SECRET_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// loadConfig reads the config from the environment, skips a linear source
// (Skipped), and refuses a source with no secret or a kind other than
// github or gitlab. Its errors never hold a secret.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{Topic: strings.TrimSpace(getenv("JAM_HUB_TOPIC")), Sources: map[string]source{}}
	if cfg.Topic == "" {
		return config{}, errors.New("JAM_HUB_TOPIC is not set")
	}
	entries := strings.Fields(getenv("JAM_HUB_SOURCES"))
	if len(entries) == 0 {
		return config{}, errors.New("JAM_HUB_SOURCES names no source")
	}
	vars := map[string]string{}
	for _, e := range entries {
		name, kind, ok := strings.Cut(e, "=")
		if !ok || name == "" || kind == "" {
			return config{}, fmt.Errorf("JAM_HUB_SOURCES: %q is not <name>=<kind>", e)
		}
		if !sourceName.MatchString(name) {
			return config{}, fmt.Errorf("JAM_HUB_SOURCES: source name %q: use letters, digits, - and _", name)
		}
		k := signal.Source(kind)
		if kind == "linear" {
			cfg.Skipped = append(cfg.Skipped, name)
			continue
		}
		if k != signal.SourceGitHub && k != signal.SourceGitLab {
			return config{}, fmt.Errorf("JAM_HUB_SOURCES: source %q has unknown kind %q (want github or gitlab)", name, kind)
		}
		if _, dup := cfg.Sources[name]; dup {
			return config{}, fmt.Errorf("JAM_HUB_SOURCES: source %q is named twice", name)
		}
		v := secretVar(name)
		if other, dup := vars[v]; dup {
			return config{}, fmt.Errorf("JAM_HUB_SOURCES: sources %q and %q would share %s", other, name, v)
		}
		vars[v] = name
		secret := getenv(v)
		if secret == "" {
			return config{}, fmt.Errorf("source %q has no secret: set %s", name, v)
		}
		cfg.Sources[name] = source{Kind: k, Secret: []byte(secret)}
	}
	return cfg, nil
}

// hub is the receiver's HTTP side. It has no state beyond its config and
// the topic it publishes to.
type hub struct {
	cfg   config
	log   *slog.Logger
	topic atomic.Pointer[pubsub.Topic]
	now   func() time.Time
}

func newHub(cfg config, log *slog.Logger) *hub {
	return &hub{cfg: cfg, log: log, now: time.Now}
}

// ready sets the topic the hub publishes to; until then it is not healthy.
func (h *hub) ready(t *pubsub.Topic) { h.topic.Store(t) }

func (h *hub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /hooks/{source}", h.hook)
	mux.HandleFunc("GET /healthz", h.healthz)
	return mux
}

func (h *hub) healthz(w http.ResponseWriter, _ *http.Request) {
	if h.topic.Load() == nil {
		http.Error(w, "topic not open", http.StatusServiceUnavailable)
		return
	}
	_, _ = w.Write([]byte("ok\n"))
}

// hook checks, reduces, and publishes one webhook
// (signal-format.md#from-a-webhook-to-a-signal). It logs the source, the signal id, and
// the answer; never a secret or the payload.
func (h *hub) hook(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("source")
	src, ok := h.cfg.Sources[name]
	if !ok {
		h.answer(w, http.StatusNotFound, "unknown source")
		return
	}
	log := h.log.With("source", name)
	body, err := webhook.Verify(src.Kind, src.Secret, r.Header, r.Body)
	switch {
	case errors.Is(err, webhook.ErrTooLarge):
		h.answerLog(w, log, http.StatusRequestEntityTooLarge, "body over 5 MiB", "")
		return
	case errors.Is(err, webhook.ErrSignature):
		h.answerLog(w, log, http.StatusUnauthorized, "bad or missing signature", "")
		return
	case err != nil:
		h.answerLog(w, log, http.StatusBadRequest, "body not read", "")
		return
	}
	s, ok, err := webhook.Reduce(src.Kind, name, r.Header, body, h.now())
	if err != nil {
		// The error can quote the payload: don't log it.
		h.answerLog(w, log, http.StatusBadRequest, "bad payload", "")
		return
	}
	if !ok {
		h.answerLog(w, log, http.StatusOK, "nothing to publish", "")
		return
	}
	msg, err := signal.Encode(s)
	if err != nil {
		log.Warn("jam-hub: not published", "id", s.ID, "err", err)
		h.answer(w, http.StatusInternalServerError, "signal not encoded")
		return
	}
	topic := h.topic.Load()
	if topic == nil {
		h.answerLog(w, log, http.StatusServiceUnavailable, "topic not open", s.ID)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), publishTimeout)
	defer cancel()
	if err := topic.Send(ctx, &pubsub.Message{Body: msg, Metadata: s.Attributes()}); err != nil {
		log.Warn("jam-hub: publish failed", "id", s.ID, "err", err)
		h.answer(w, http.StatusServiceUnavailable, "publish failed")
		return
	}
	h.answerLog(w, log, http.StatusOK, "published", s.ID)
}

// answerLog logs the answer, then writes it.
func (h *hub) answerLog(w http.ResponseWriter, log *slog.Logger, code int, why, id string) {
	if id != "" {
		log = log.With("id", id)
	}
	log.Info("jam-hub: "+why, "status", code)
	h.answer(w, code, why)
}

func (h *hub) answer(w http.ResponseWriter, code int, why string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = fmt.Fprintln(w, why)
}
