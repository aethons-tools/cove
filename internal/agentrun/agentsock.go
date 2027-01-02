package agentrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// AgentSocketPath is where jam-studio-agent serves its agent socket: the local
// channel from its MCP server (a child of the agent CLI, which dies with each
// episode) to the long-lived Workload, for what only the Workload can do —
// the turn end's directives and kept processes. tmpfs, like the MCP config.
const AgentSocketPath = "/dev/shm/jam-agent.sock"

// defaultAgentSocket is where Run serves when Config.AgentSocket is empty:
// AgentSocketPath, except in tests (TestMain), whose workloads must never
// replace a live agent's socket.
var defaultAgentSocket = AgentSocketPath

// maxEndReason bounds turn_end's end reason (as Jam's /end does).
const maxEndReason = 2000

// maxResume bounds turn_end's resume note and compact instructions.
const maxResume = 8000

// Directives are an agent's turn_end call: how the current turn ends, beyond
// the defaults (the final text is thinking, what was shown is committed, wait,
// wake on a message). The last call in a turn wins; they apply at that
// turn's end only.
type Directives struct {
	// To is where the final text is posted (send's address grammar); "" =
	// nowhere.
	To string `json:"to,omitempty"`
	// NoReply says no message is needed: the final text stays thinking and
	// the turn isn't returned.
	NoReply bool `json:"no_reply,omitempty"`
	// Post false is the older spelling of NoReply.
	Post *bool `json:"post,omitempty"`
	// Commit false leaves the messages shown this turn pending (deny): they
	// come back with the next wake.
	Commit *bool `json:"commit,omitempty"`
	// Next is "" or "wait" (the default), "compact" (then wait, or with a
	// Resume, wake) or "end".
	Next   string `json:"next,omitempty"`
	Reason string `json:"reason,omitempty"` // Next "end": why
	// CompactInstructions follow /compact (Next "compact"): what the summary
	// must keep.
	CompactInstructions string `json:"compact_instructions,omitempty"`
	// Resume (Next "compact") is the agent's note to itself: once compacted,
	// the session is woken at once (reason "compacted") with it as the
	// prompt. "" = compact, then wait.
	Resume string `json:"resume,omitempty"`
	// WakeOnMessage false: a new message doesn't wake the session until it
	// next runs (alarms, the idle timeout and kept processes still do).
	WakeOnMessage *bool   `json:"wake_on_message,omitempty"`
	WakeAt        *WakeAt `json:"wake_at,omitempty"`
	// IdleTimeout overrides the idle timeout for this turn end ("off" or a
	// duration).
	IdleTimeout string `json:"idle_timeout,omitempty"`
}

// WakeAt is a one-shot alarm set at the turn end.
type WakeAt struct {
	Name string `json:"name,omitempty"` // "" = "turn-end"
	At   string `json:"at"`             // RFC 3339
	Note string `json:"note,omitempty"`
}

// noReply reports whether d says no message is needed (no_reply, or
// post: false).
func (d Directives) noReply() bool { return d.NoReply || (d.Post != nil && !*d.Post) }

// turnSent is what the current turn sent, as the MCP server reports it:
// whether it sent a message (send, ask, report) and where its last send went
// (send's address; "" = none yet).
type turnSent struct {
	message bool
	lastTo  string
}

// SentNote is a POST /turn/sent body: tool sent a message, to the address
// to (a send's, as resolved; "" for ask and report).
type SentNote struct {
	Tool string `json:"tool"`
	To   string `json:"to,omitempty"`
}

// TurnState is GET /turn's answer: whether the structured turn end is on,
// and the address the current turn's last send went to ("" = none yet).
type TurnState struct {
	Structured bool   `json:"structured"`
	LastTo     string `json:"last_to,omitempty"`
}

// Validate checks what the Workload can check before the turn ends; Jam
// validates the rest (the address, the alarm, the duration) when it is applied.
func (d Directives) Validate() error {
	switch d.Next {
	case "", "wait", "compact":
	case "end":
		if r := strings.TrimSpace(d.Reason); r == "" || len(r) > maxEndReason {
			return fmt.Errorf("next end needs a reason of at most %d bytes", maxEndReason)
		}
	default:
		return fmt.Errorf("next must be wait, compact or end")
	}
	if d.Next != "compact" && (d.Resume != "" || d.CompactInstructions != "") {
		return fmt.Errorf("resume and compact_instructions need next compact")
	}
	if len(d.Resume) > maxResume || len(d.CompactInstructions) > maxResume {
		return fmt.Errorf("resume and compact_instructions are at most %d bytes each", maxResume)
	}
	if d.WakeAt != nil {
		if _, err := time.Parse(time.RFC3339, d.WakeAt.At); err != nil {
			return fmt.Errorf("wake_at.at must be an RFC 3339 time")
		}
	}
	return nil
}

// agentSocketHandler is the socket's HTTP surface over w.
func (w *Workload) agentSocketHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /turn-end", func(rw http.ResponseWriter, r *http.Request) {
		var d Directives
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&d); err != nil {
			http.Error(rw, "invalid request", http.StatusBadRequest)
			return
		}
		if !w.structuredOn.Load() {
			http.Error(rw, "this session's Jam doesn't support turn_end yet: end your turn as usual and send your reply with send", http.StatusConflict)
			return
		}
		if err := d.Validate(); err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		w.dirMu.Lock()
		w.directives = &d
		w.dirMu.Unlock()
		rw.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /turn/sent", func(rw http.ResponseWriter, r *http.Request) {
		var n SentNote
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&n); err != nil {
			http.Error(rw, "invalid request", http.StatusBadRequest)
			return
		}
		w.dirMu.Lock()
		w.sent.message = true
		if n.Tool == "send" && n.To != "" {
			w.sent.lastTo = n.To
		}
		w.dirMu.Unlock()
		rw.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /turn", func(rw http.ResponseWriter, _ *http.Request) {
		w.dirMu.Lock()
		st := TurnState{Structured: w.structuredOn.Load(), LastTo: w.sent.lastTo}
		w.dirMu.Unlock()
		writeSockJSON(rw, http.StatusOK, st)
	})
	mux.HandleFunc("POST /keeps", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Command, Workdir string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
			http.Error(rw, "invalid request", http.StatusBadRequest)
			return
		}
		p, err := w.keep.Start(in.Name, in.Command, in.Workdir)
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		writeSockJSON(rw, http.StatusCreated, p)
	})
	mux.HandleFunc("DELETE /keeps/{name}", func(rw http.ResponseWriter, r *http.Request) {
		if err := w.keep.Stop(r.PathValue("name")); err != nil {
			http.Error(rw, err.Error(), http.StatusNotFound)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /keeps", func(rw http.ResponseWriter, _ *http.Request) {
		writeSockJSON(rw, http.StatusOK, w.keep.List())
	})
	return mux
}

// takeDirectives returns the turn's directives (zero = the defaults) and
// clears them.
func (w *Workload) takeDirectives() Directives {
	w.dirMu.Lock()
	defer w.dirMu.Unlock()
	d := w.directives
	w.directives = nil
	if d == nil {
		return Directives{}
	}
	return *d
}

// takeSent reports whether the turn sent a message, and clears what it
// sent.
func (w *Workload) takeSent() bool {
	w.dirMu.Lock()
	defer w.dirMu.Unlock()
	message := w.sent.message
	w.sent = turnSent{}
	return message
}

// ErrAgentSocketLive is serveAgentSocket refusing a path another agent is
// serving: replacing it would take the live session's turn_end and keep away
// (COV-530).
var ErrAgentSocketLive = errors.New("another agent is serving the agent socket")

// AgentSocketLive reports whether an agent answers on the socket at path: a
// dial succeeds. A missing or stale socket file is not live.
func AgentSocketLive(path string) bool {
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// serveAgentSocket listens on path (a stale socket file is replaced; a live
// one is refused with ErrAgentSocketLive), mode 0600, and serves h until
// stop. An error leaves the session without turn_end and keep (logged by the
// caller); the turn end still works.
func serveAgentSocket(path string, h http.Handler, log *slog.Logger) (stop func(), err error) {
	if AgentSocketLive(path) {
		return nil, fmt.Errorf("%w at %s", ErrAgentSocketLive, path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	// Close would unlink by name, even a successor's socket: unlink only our own.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ours, err := os.Stat(path)
	if err != nil {
		ln.Close()
		return nil, err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn("agentrun: agent socket stopped", "err", err.Error())
		}
	}()
	return func() {
		_ = srv.Close()
		if fi, err := os.Stat(path); err == nil && os.SameFile(fi, ours) {
			_ = os.Remove(path)
		}
	}, nil
}

// AgentClient is the MCP server's side of the agent socket.
type AgentClient struct{ hc *http.Client }

// ErrNoAgentSocket is a call on a studio whose agent serves no socket (an
// older jam-studio-agent, or the socket failed to start).
var ErrNoAgentSocket = errors.New("this studio's agent doesn't support it (upgrade the studio)")

// DialAgentSocket returns a client for the agent socket at path.
func DialAgentSocket(path string) *AgentClient {
	return &AgentClient{hc: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true, // each call dials: a restarted agent is found at once
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}}
}

// do sends one request; a 4xx surfaces the agent's reason.
func (c *AgentClient) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+path, body)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) {
			return ErrNoAgentSocket
		}
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		if msg := strings.TrimSpace(string(b)); msg != "" && resp.StatusCode/100 == 4 {
			return errors.New(msg)
		}
		return fmt.Errorf("agent socket: %s", resp.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func writeSockJSON(rw http.ResponseWriter, status int, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(v)
}

// KeepStart starts command as the kept process name (workdir "" = the
// agent's working directory).
func (c *AgentClient) KeepStart(ctx context.Context, name, command, workdir string) (KeptProcess, error) {
	var p KeptProcess
	err := c.do(ctx, http.MethodPost, "/keeps", struct{ Name, Command, Workdir string }{name, command, workdir}, &p)
	return p, err
}

// KeepStop stops the kept process name.
func (c *AgentClient) KeepStop(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/keeps/"+url.PathEscape(name), nil, nil)
}

// KeepList lists the kept processes.
func (c *AgentClient) KeepList(ctx context.Context) ([]KeptProcess, error) {
	var out []KeptProcess
	err := c.do(ctx, http.MethodGet, "/keeps", nil, &out)
	return out, err
}

// SetTurnEnd records the current turn's directives.
func (c *AgentClient) SetTurnEnd(ctx context.Context, d Directives) error {
	return c.do(ctx, http.MethodPut, "/turn-end", d, nil)
}

// NoteSent records that the current turn sent a message with tool (send,
// ask, report); to is a send's address.
func (c *AgentClient) NoteSent(ctx context.Context, tool, to string) error {
	return c.do(ctx, http.MethodPost, "/turn/sent", SentNote{Tool: tool, To: to}, nil)
}

// Turn returns the current turn's state: whether the structured turn end is
// on, and where its last send went.
func (c *AgentClient) Turn(ctx context.Context) (TurnState, error) {
	var st TurnState
	err := c.do(ctx, http.MethodGet, "/turn", nil, &st)
	return st, err
}
