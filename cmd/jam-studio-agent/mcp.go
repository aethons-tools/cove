// The mcp subcommand ("jam-studio-agent mcp") runs a stdio Model Context Protocol
// server that gives the cove's claude agent tools — "read" and "send" brokered
// through Jam's /squawks endpoint on the cove's own ticket (or, via an
// optional "to" target, another authorized user/channel), "commit" brokered
// through Jam's POST /squawks/commit endpoint to advance the durable read
// cursor, and "list_targets" brokered through Jam's GET /squawks/targets
// endpoint.
//
// Security notes (see AGENTS.md / the Jam messaging MCP plan):
//   - The identity token is read from JAM_IDENTITY_TOKEN only — never
//     accepted as a flag/argv, and never logged.
//   - Requests to Jam go over TLS (https://<host>) through the default
//     transport, which honors ProxyFromEnvironment (the squid CONNECT proxy)
//     and the system trust store.
//   - Non-2xx responses from Jam are turned into a generic tool error that
//     never echoes the token or the raw response body.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/agentrun"
)

// maxJamResponseBytes bounds how much of a Jam response we ever read
// into memory, whether success or failure.
const maxJamResponseBytes = 1 << 20 // 1 MiB

// squawkOut mirrors one entry of Jam's GET /squawks response.
type squawkOut struct {
	ID     string `json:"id,omitempty"`
	Author string `json:"author,omitempty"`
	Body   string `json:"body,omitempty"`
	At     string `json:"at,omitempty"`
	// ContentType: text/markdown, or text/plain (the sender opted out of
	// markdown; read it literally).
	ContentType string `json:"content_type,omitempty"`
	// Channel is the conversation it's in (absent on one from before Jam's
	// channel cutover); From who sent it.
	Channel *partyOut `json:"channel,omitempty"`
	From    *partyOut `json:"from,omitempty"`
	// ReplyTo is the send `to` that replies in Channel.
	ReplyTo string `json:"reply_to,omitempty"`
	// Parts are typed parts beside the body: an ask event (see ask).
	Parts []partOut `json:"parts,omitempty"`
}

// partyOut mirrors a channel or participant in Jam's responses: an id, a kind
// (dm/group/room/work/session; session/user/account) and a label.
type partyOut struct {
	ID    string `json:"id,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Label string `json:"label,omitempty"`
}

// sendOut is the "send" tool's typed output: the squawk's id and the channel
// it went to (both empty from a Jam that predates them).
type sendOut struct {
	ID      string   `json:"id,omitempty"`
	Channel partyOut `json:"channel,omitempty"`
}

// sendIn is the "send" tool's typed input.
type sendIn struct {
	Text string `json:"text" jsonschema:"the message body to post"`
	To   string `json:"to,omitempty" jsonschema:"target: user:<name>, session:<name>, chat:user:<a>,session:<b>, channel:<room>, work:<key> (ticket:<key> too), or worker:<key>; omit to send where your last send this turn went (a turn's first send needs one)"`
	// ContentType opts out of the markdown default.
	Attach      []string `json:"attach,omitempty" jsonschema:"optional: paths of files in your studio to attach (a relative path is under your home; each up to Jam's size cap, at most 10); the text may be empty when attaching"`
	ContentType string   `json:"content_type,omitempty" jsonschema:"optional: text/markdown (the default; the body is rendered as markdown) or text/plain (shown literally — use it for text that would render badly as markdown, e.g. logs, ASCII art, or stray * and _)"`
	Mentions    []string `json:"mentions,omitempty" jsonschema:"optional: session:<name> targets to mention; in a room, only the sessions a message mentions (here or as @<name> in the text) wake, besides those set to wake for every message"`
}

// readIn is the "read" tool's typed input: optional seek parameters.
type readIn struct {
	Anchor  string `json:"anchor,omitempty" jsonschema:"where to read from: cursor (default; your commit position), start, end, or id"`
	Channel string `json:"channel,omitempty" jsonschema:"optional: your unit's work log (work:<key>, or its channel id) to read its history instead of your inbox, from the start by default; only its current worker may"`
	ID      string `json:"id,omitempty" jsonschema:"message id anchor, required when anchor=id"`
	Dir     string `json:"dir,omitempty" jsonschema:"direction from the anchor: forward (default, oldest-first) or backward"`
	Limit   int    `json:"limit,omitempty" jsonschema:"max messages to return (default 50)"`
}

// readOut is the "read" tool's typed output: the cove's inbox.
type readOut struct {
	Squawks         []squawkOut `json:"squawks"`
	CommittedCursor string      `json:"committed_cursor,omitempty"`
	PageFirst       string      `json:"page_first,omitempty"`
	PageLast        string      `json:"page_last,omitempty"`
}

// callInIn is the "call_in" tool's typed input.
type callInIn struct {
	Who     string `json:"who" jsonschema:"who to call in: user:<name> or session:<name>"`
	Channel string `json:"channel,omitempty" jsonschema:"optional channel id (chn_…) you are in, e.g. from a read entry's channel; omit for your ticket's log"`
}

// callInOut is the "call_in" tool's typed output: the channel and who is now in it.
type callInOut struct {
	Channel partyOut `json:"channel"`
	Member  partyOut `json:"member"`
}

// leaveIn is the "leave" tool's typed input.
type leaveIn struct {
	Channel string `json:"channel" jsonschema:"the channel id (chn_…) to leave; you can't leave your ticket's log or a room your role lists"`
}

// listTargetsIn is the "list_targets" tool's (empty) typed input.
type listTargetsIn struct{}

// commitIn is the "commit" tool's typed input.
type commitIn struct {
	UpTo string `json:"up_to" jsonschema:"the message id you have processed up to; advances your durable read cursor so these messages are not handed to you again"`
}

// commitOut is the "commit" tool's typed output.
type commitOut struct {
	CommittedCursor string `json:"committed_cursor,omitempty"`
}

// escalateIn is the "escalate" tool's typed input.
type escalateIn struct {
	Category string `json:"category" jsonschema:"the block category to route escalation by, e.g. infra / ticket-blocked / code-architecture (free-form; unknown falls back to the default tier chain)"`
}

// endIn is the "end" tool's typed input.
type endIn struct {
	Reason string `json:"reason" jsonschema:"why the session is ending (shown to its owner); the session is torn down after this turn ends and is never woken again"`
}

// missionIn is the "mission" tool's typed input.
type missionIn struct {
	Text string `json:"text" jsonschema:"one line: your end goal or standing order; empty clears it"`
}

// focusIn is the "focus" tool's typed input.
type focusIn struct {
	Text string `json:"text" jsonschema:"one line: what you are on right now; empty clears it"`
}

// idleTimeoutIn is the "idle_timeout" tool's typed input.
type idleTimeoutIn struct {
	Duration string `json:"duration" jsonschema:"how long after this turn ends to apply the role's on-idle action if nothing else wakes you, e.g. 45m or 2h; or off"`
	Scope    string `json:"scope" jsonschema:"next (only the next turn end) or always (until the session ends)"`
}

// reportIn is the "report" tool's typed input.
type reportIn struct {
	State   string `json:"state" jsonschema:"in-progress, in-review (needs pr), needs-input (put the question in summary), blocked, or done"`
	Summary string `json:"summary" jsonschema:"what changed, for the ticket's work log (mirrored to the ticket as a comment)"`
	PR      string `json:"pr,omitempty" jsonschema:"the pull request URL, when there is one"`
}

// alarmSetIn is the "alarm_set" tool's typed input.
type alarmSetIn struct {
	Name     string   `json:"name" jsonschema:"the alarm's name: lowercase letters, digits, - and _ (setting an existing name replaces it)"`
	Schedule string   `json:"schedule" jsonschema:"an RFC 3339 time (fires once, e.g. 2026-10-05T14:30:00Z) or a 5-field cron expression in the role's time zone (recurring, at most once a minute, e.g. */5 * * * *)"`
	Note     string   `json:"note,omitempty" jsonschema:"what the wake tells you to do when the alarm fires"`
	Gate     string   `json:"gate,omitempty" jsonschema:"optional shell command run in your workspace when the alarm comes due (60s limit): exit 0 wakes you with its output; any other exit keeps sleeping; a timeout or a missing command wakes you with the error"`
	On       []string `json:"on,omitempty" jsonschema:"optional signals that bring the alarm due at once, besides its schedule: up to 8 entries, each <source>:<subject>[ <what>,…] — github:<owner/repo>[#<n>|@<ref>], gitlab:<group/project>[!<iid>], unit:<key>, intercom:<channel>, studio:<session> — e.g. github:acme/app#812 pull_request_review.submitted"`
}

// alarmNameIn is the "alarm_clear" tool's typed input.
type alarmNameIn struct {
	Name string `json:"name" jsonschema:"the alarm to remove"`
}

// alarmListIn is the "alarm_list" tool's (empty) input.
type alarmListIn struct{}

// alarmItem mirrors one entry of Jam's GET /alarms response.
type alarmItem struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Note     string `json:"note,omitempty"`
	NextAt   string `json:"next_at,omitempty"`
	Fired    bool   `json:"fired,omitempty"`
	Gate     string `json:"gate,omitempty"`
	LastGate *struct {
		At      string `json:"at"`
		Verdict string `json:"verdict"`
		Exit    int    `json:"exit"`
		Output  string `json:"output,omitempty"`
	} `json:"last_gate,omitempty"`
	On         []string `json:"on,omitempty"`
	LastSignal string   `json:"last_signal,omitempty"`
}

// alarmsOut is the "alarm_list" tool's typed output.
type alarmsOut struct {
	Alarms []alarmItem `json:"alarms"`
}

// exposeIn is the "expose" tool's typed input.
type exposeIn struct {
	Port int    `json:"port" jsonschema:"the local port your server listens on (loopback is fine)"`
	Name string `json:"name" jsonschema:"the preview's name, a DNS label: lowercase letters, digits and - (exposing an existing name re-points it)"`
}

// unexposeIn is the "unexpose" tool's typed input.
type unexposeIn struct {
	Name string `json:"name" jsonschema:"the preview to remove"`
}

// exposuresIn is the "exposures" tool's (empty) input.
type exposuresIn struct{}

// exposureItem mirrors one preview in Jam's /exposures responses.
type exposureItem struct {
	Name string `json:"name"`
	Port int    `json:"port"`
	URL  string `json:"url"`
}

// targetItem mirrors one entry of Jam's GET /squawks/targets response.
type targetItem struct {
	Target string `json:"target"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
}

// targetsOut is the "list_targets" tool's typed output.
type targetsOut struct {
	Targets []targetItem `json:"targets"`
}

// messagingClient forwards read/send calls to Jam's /squawks endpoint.
type messagingClient struct {
	http    *http.Client
	baseURL string // e.g. "https://jam.example.com", no trailing slash
	token   string
	home    string // the agent's home: fetch's default directory is under it
	// turn is the agent socket: the turn's last send (send's default to) and
	// whether it sent a message.
	turn *agentrun.AgentClient
}

// jamBaseURL derives the https base URL Jam's /squawks endpoint is
// served from, given JAM_RUNTIME_ADDR.
//
// In production that variable is "host:443" (per jam-studio-agent's Attach dial
// config) — the port is stripped since :443 is implied by https. Tests may
// instead pass a full URL (e.g. an httptest server's http://127.0.0.1:PORT),
// which is used as-is: the scheme is only defaulted to https when the value
// doesn't already carry one.
func jamBaseURL(addr string) (string, error) {
	if addr == "" {
		return "", fmt.Errorf("JAM_RUNTIME_ADDR is required")
	}
	if strings.Contains(addr, "://") {
		u, err := url.Parse(addr)
		if err != nil {
			return "", fmt.Errorf("invalid JAM_RUNTIME_ADDR: %w", err)
		}
		return strings.TrimSuffix(u.String(), "/"), nil
	}
	host := addr
	if h, port, err := net.SplitHostPort(addr); err == nil {
		if port == "" || port == "443" {
			host = h
		} else {
			host = net.JoinHostPort(h, port)
		}
	}
	return "https://" + host, nil
}

// newMessagingClient builds a messagingClient from the environment. It never
// places the token on argv or in any error/log message.
func newMessagingClient(getenv func(string) string) (*messagingClient, error) {
	base, err := jamBaseURL(jamEnv(getenv, "RUNTIME_ADDR"))
	if err != nil {
		return nil, err
	}
	token := jamEnv(getenv, "IDENTITY_TOKEN")
	if token == "" {
		return nil, fmt.Errorf("JAM_IDENTITY_TOKEN is required")
	}
	return &messagingClient{
		// nil Transport falls back to http.DefaultTransport: system TLS trust
		// plus ProxyFromEnvironment, so the squid CONNECT proxy is honored.
		http:    &http.Client{Timeout: 30 * time.Second},
		baseURL: base,
		token:   token,
		home:    getenv("HOME"),
		turn:    agentrun.DialAgentSocket(agentSocket(getenv)),
	}, nil
}

// errFirstSendNeedsTo is a send with no `to` and no earlier send this turn.
var errFirstSendNeedsTo = errFirstNeedsTo("send")

// errFirstNeedsTo is tool's post with no `to` and no earlier send this turn.
func errFirstNeedsTo(tool string) error {
	return fmt.Errorf("%s needs a `to`: a turn's first send names its conversation (later ones default to it)", tool)
}

// sendTo is a send's address: to, or with none the address this turn's last
// send went to (the agent socket's record). With the structured turn end on
// and no send yet it is errFirstSendNeedsTo; with no socket, or the legacy
// turn end, "" (Jam decides).
func (c *messagingClient) sendTo(ctx context.Context, to string) (string, error) {
	return c.postTo(ctx, "send", to)
}

// postTo is tool's address (send, ask, board_create): to, or with none the
// address this turn's last send went to, as for a send (sendTo), so a post
// never lands where the latest message happened to arrive.
func (c *messagingClient) postTo(ctx context.Context, tool, to string) (string, error) {
	if to != "" {
		return to, nil
	}
	st, err := c.turn.Turn(ctx)
	switch {
	case err != nil || !st.Structured:
		return "", nil
	case st.LastTo == "":
		if tool == "send" {
			return "", errFirstSendNeedsTo
		}
		return "", errFirstNeedsTo(tool)
	}
	return st.LastTo, nil
}

// noteSent tells the agent socket this turn sent a message with tool (to:
// a send's address), so its turn end isn't returned. Best-effort: an older
// agent without the route just doesn't hear it.
func (c *messagingClient) noteSent(ctx context.Context, tool, to string) {
	_ = c.turn.NoteSent(ctx, tool, to)
}

// do issues an authenticated request to Jam at c.baseURL+pathSuffix and
// returns the response body (capped) on a 2xx status. A 4xx with a body is
// Jam's one-line reason (jamReason), so a refused call says why; a 5xx or an
// empty body is the generic status. An error never contains the bearer token.
func (c *messagingClient) do(ctx context.Context, method, pathSuffix string, body []byte) ([]byte, error) {
	respBody, status, err := c.doStatus(ctx, method, pathSuffix, body)
	if err != nil {
		return nil, err
	}
	switch status / 100 {
	case 2:
		return respBody, nil
	case 4:
		return nil, jamReason("Jam messages", respBody, status)
	}
	return nil, fmt.Errorf("Jam messages: unexpected status %d", status)
}

// doStatus performs the request and returns the (capped) body and status
// without judging it; do and callers that surface Jam's reason build on it.
func (c *messagingClient) doStatus(ctx context.Context, method, pathSuffix string, body []byte) ([]byte, int, error) {
	return c.doStatusCap(ctx, method, pathSuffix, body, maxJamResponseBytes)
}

// doStatusCap is doStatus reading at most limit bytes of the response.
func (c *messagingClient) doStatusCap(ctx context.Context, method, pathSuffix string, body []byte, limit int64) ([]byte, int, error) {
	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+pathSuffix, reqBody)
	if err != nil {
		return nil, 0, fmt.Errorf("building Jam messages request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("Jam messages request failed")
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	return respBody, resp.StatusCode, nil
}

// send posts a message via Jam to the authorized target in.To names; "" is
// Jam's default (a session on an older turn protocol: where it was last
// messaged).
func (c *messagingClient) send(ctx context.Context, in sendIn) (sendOut, error) {
	refs, err := c.uploadAll(ctx, in.Attach)
	if err != nil {
		return sendOut{}, err
	}
	payload, err := json.Marshal(struct {
		Body        string   `json:"body,omitempty"`
		To          string   `json:"to,omitempty"`
		ContentType string   `json:"content_type,omitempty"`
		Attachments []string `json:"attachments,omitempty"`
		Mentions    []string `json:"mentions,omitempty"`
	}{Body: in.Text, To: in.To, ContentType: in.ContentType, Attachments: refs, Mentions: in.Mentions})
	if err != nil {
		return sendOut{}, fmt.Errorf("encoding send payload: %w", err)
	}
	body, status, err := c.doStatus(ctx, http.MethodPost, "/squawks", payload)
	switch {
	case err != nil:
		return sendOut{}, err
	case status == http.StatusBadRequest && in.To == "" && bytes.Contains(body, []byte("needs a `to`")):
		return sendOut{}, errFirstSendNeedsTo
	case status/100 != 2:
		return sendOut{}, fmt.Errorf("Jam messages: unexpected status %d", status)
	}
	var out sendOut
	if len(body) > 0 { // an older Jam answers 204, no body
		if err := json.Unmarshal(body, &out); err != nil {
			return sendOut{}, fmt.Errorf("decoding send response: %w", err)
		}
	}
	return out, nil
}

// read fetches the cove's inbox via Jam, optionally seeking via in's
// anchor/channel/id/dir/limit (each forwarded as a query param only when non-empty).
func (c *messagingClient) read(ctx context.Context, in readIn) (readOut, error) {
	q := url.Values{}
	if in.Anchor != "" {
		q.Set("anchor", in.Anchor)
	}
	if in.Channel != "" {
		q.Set("channel", in.Channel)
	}
	if in.ID != "" {
		q.Set("id", in.ID)
	}
	if in.Dir != "" {
		q.Set("dir", in.Dir)
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	path := "/squawks"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	body, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return readOut{}, err
	}
	var out readOut
	if err := json.Unmarshal(body, &out); err != nil {
		return readOut{}, fmt.Errorf("decoding Jam messages response")
	}
	return out, nil
}

// commit advances the actor's durable read cursor via Jam, marking
// messages up to and including upTo as processed.
func (c *messagingClient) commit(ctx context.Context, upTo string) (commitOut, error) {
	payload, err := json.Marshal(struct {
		UpTo string `json:"up_to"`
	}{UpTo: upTo})
	if err != nil {
		return commitOut{}, err
	}
	body, err := c.do(ctx, http.MethodPost, "/squawks/commit", payload)
	if err != nil {
		return commitOut{}, err
	}
	var out commitOut
	if err := json.Unmarshal(body, &out); err != nil {
		return commitOut{}, fmt.Errorf("decoding Jam commit response")
	}
	return out, nil
}

// callIn calls who into a channel the cove is in (its own when channel is
// empty) via Jam's POST /squawks/call-in.
func (c *messagingClient) callIn(ctx context.Context, who, channel string) (callInOut, error) {
	payload, err := json.Marshal(struct {
		Who     string `json:"who"`
		Channel string `json:"channel,omitempty"`
	}{Who: who, Channel: channel})
	if err != nil {
		return callInOut{}, err
	}
	body, err := c.do(ctx, http.MethodPost, "/squawks/call-in", payload)
	if err != nil {
		return callInOut{}, err
	}
	var out callInOut
	if err := json.Unmarshal(body, &out); err != nil {
		return callInOut{}, fmt.Errorf("decoding Jam call-in response")
	}
	return out, nil
}

// leave takes the cove out of a channel via Jam's POST /squawks/leave.
func (c *messagingClient) leave(ctx context.Context, channel string) error {
	payload, err := json.Marshal(struct {
		Channel string `json:"channel"`
	}{Channel: channel})
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPost, "/squawks/leave", payload)
	return err
}

// listTargets fetches the actor's addressable send targets via Jam.
func (c *messagingClient) listTargets(ctx context.Context) (targetsOut, error) {
	body, err := c.do(ctx, http.MethodGet, "/squawks/targets", nil)
	if err != nil {
		return targetsOut{}, err
	}
	var out targetsOut
	if err := json.Unmarshal(body, &out); err != nil {
		return targetsOut{}, fmt.Errorf("decoding Jam targets response")
	}
	return out, nil
}

// escalate declares the cove's current block category via Jam's
// POST /escalate. This only categorizes the block for the escalation
// engine's tier routing — it does not itself trigger a page.
func (c *messagingClient) escalate(ctx context.Context, category string) error {
	payload, err := json.Marshal(struct {
		Category string `json:"category"`
	}{Category: category})
	if err != nil {
		return fmt.Errorf("encoding escalate payload: %w", err)
	}
	_, err = c.do(ctx, http.MethodPost, "/escalate", payload)
	return err
}

// end asks Jam (POST /end) to tear the cove down once this turn ends.
func (c *messagingClient) end(ctx context.Context, reason string) error {
	payload, err := json.Marshal(struct {
		Reason string `json:"reason"`
	}{Reason: reason})
	if err != nil {
		return fmt.Errorf("encoding end payload: %w", err)
	}
	_, err = c.do(ctx, http.MethodPost, "/end", payload)
	return err
}

// mission sets the cove's mission (end goal or standing order) via Jam's PUT /mission.
func (c *messagingClient) mission(ctx context.Context, text string) error {
	return c.putStatusLine(ctx, "/mission", text)
}

// focus sets what the cove is on right now via Jam's PUT /focus.
func (c *messagingClient) focus(ctx context.Context, text string) error {
	return c.putStatusLine(ctx, "/focus", text)
}

// putStatusLine PUTs one status line ({"text": text}) to path.
func (c *messagingClient) putStatusLine(ctx context.Context, path, text string) error {
	payload, err := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: text})
	if err != nil {
		return fmt.Errorf("encoding %s payload: %w", path, err)
	}
	_, err = c.do(ctx, http.MethodPut, path, payload)
	return err
}

// idleTimeout overrides the cove's idle timeout (PUT /idle).
func (c *messagingClient) idleTimeout(ctx context.Context, duration, scope string) error {
	payload, err := json.Marshal(struct {
		Duration string `json:"duration"`
		Scope    string `json:"scope"`
	}{Duration: duration, Scope: scope})
	if err != nil {
		return fmt.Errorf("encoding idle payload: %w", err)
	}
	_, err = c.do(ctx, http.MethodPut, "/idle", payload)
	return err
}

// report updates the cove's ticket (POST /report).
func (c *messagingClient) report(ctx context.Context, state, summary, pr string) error {
	payload, err := json.Marshal(struct {
		State   string `json:"state"`
		Summary string `json:"summary"`
		PR      string `json:"pr,omitempty"`
	}{State: state, Summary: summary, PR: pr})
	if err != nil {
		return fmt.Errorf("encoding report payload: %w", err)
	}
	_, err = c.do(ctx, http.MethodPost, "/report", payload)
	return err
}

// setAlarm sets (or replaces) a named alarm (PUT /alarms/{name}).
func (c *messagingClient) setAlarm(ctx context.Context, name, schedule, note, gate string, on []string) error {
	payload, err := json.Marshal(struct {
		Schedule string   `json:"schedule"`
		Note     string   `json:"note,omitempty"`
		Gate     string   `json:"gate,omitempty"`
		On       []string `json:"on,omitempty"`
	}{Schedule: schedule, Note: note, Gate: gate, On: on})
	if err != nil {
		return fmt.Errorf("encoding alarm payload: %w", err)
	}
	_, err = c.do(ctx, http.MethodPut, "/alarms/"+url.PathEscape(name), payload)
	return err
}

// clearAlarm removes a named alarm (DELETE /alarms/{name}).
func (c *messagingClient) clearAlarm(ctx context.Context, name string) error {
	_, err := c.do(ctx, http.MethodDelete, "/alarms/"+url.PathEscape(name), nil)
	return err
}

// listAlarms lists the cove's alarms (GET /alarms).
func (c *messagingClient) listAlarms(ctx context.Context) (alarmsOut, error) {
	body, err := c.do(ctx, http.MethodGet, "/alarms", nil)
	if err != nil {
		return alarmsOut{}, err
	}
	var out alarmsOut
	if err := json.Unmarshal(body, &out); err != nil {
		return alarmsOut{}, fmt.Errorf("decoding Jam alarms response")
	}
	return out, nil
}

// maxExposureReason caps jamReason's message, in runes.
const maxExposureReason = 200

// exposureReason is Jam's one-line refusal reason for a non-2xx /exposures
// reply (jamReason).
func exposureReason(body []byte, status int) error {
	return jamReason("Jam exposures", body, status)
}

// jamReason is Jam's one-line refusal reason for a non-2xx reply, after
// prefix: {"error":"..."} or a plain-text body, cut to its first line and at
// most maxExposureReason runes (a proxy's HTML error page stays short). An
// empty body is the generic status.
func jamReason(prefix string, body []byte, status int) error {
	var e struct {
		Error string `json:"error"`
	}
	msg := string(body)
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		msg = e.Error
	}
	msg, _, _ = strings.Cut(strings.TrimSpace(msg), "\n")
	msg = strings.TrimSpace(msg)
	if r := []rune(msg); len(r) > maxExposureReason {
		msg = string(r[:maxExposureReason]) + "…"
	}
	if msg == "" {
		return fmt.Errorf("%s: unexpected status %d", prefix, status)
	}
	return fmt.Errorf("%s: %s", prefix, msg)
}

// expose publishes a port as a named preview (PUT /exposures/{name}).
func (c *messagingClient) expose(ctx context.Context, name string, port int) (exposureItem, error) {
	payload, err := json.Marshal(struct {
		Port int `json:"port"`
	}{Port: port})
	if err != nil {
		return exposureItem{}, fmt.Errorf("encoding expose payload: %w", err)
	}
	body, status, err := c.doStatus(ctx, http.MethodPut, "/exposures/"+url.PathEscape(name), payload)
	if err != nil {
		return exposureItem{}, err
	}
	if status/100 != 2 {
		return exposureItem{}, exposureReason(body, status)
	}
	var out exposureItem
	if err := json.Unmarshal(body, &out); err != nil {
		return exposureItem{}, fmt.Errorf("decoding Jam expose response")
	}
	return out, nil
}

// unexpose removes a named preview (DELETE /exposures/{name}).
func (c *messagingClient) unexpose(ctx context.Context, name string) error {
	body, status, err := c.doStatus(ctx, http.MethodDelete, "/exposures/"+url.PathEscape(name), nil)
	if err != nil {
		return err
	}
	if status/100 != 2 {
		return exposureReason(body, status)
	}
	return nil
}

// listExposures lists the cove's previews (GET /exposures).
func (c *messagingClient) listExposures(ctx context.Context) ([]exposureItem, error) {
	body, status, err := c.doStatus(ctx, http.MethodGet, "/exposures", nil)
	if err != nil {
		return nil, err
	}
	if status/100 != 2 {
		return nil, exposureReason(body, status)
	}
	var out struct {
		Exposures []exposureItem `json:"exposures"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decoding Jam exposures response")
	}
	return out.Exposures, nil
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// newMessagingServer builds the "intercom" MCP server exposing read/send.
//
// Configuration errors (missing env vars, a malformed address) are captured
// once at construction time and surfaced by every tool call as a clear,
// token-free error — this keeps the constructor signature simple (mirrors
// the go-sdk's own examples of "*Server, no error") while still failing
// loudly the first time a tool is actually invoked. runMCP additionally
// validates the environment up front, before ever starting the transport, so
// a misconfigured cove fails fast with a readable stderr message rather than
// waiting for claude to attempt its first tool call.
func newMessagingServer(getenv func(string) string) *mcp.Server {
	client, cfgErr := newMessagingClient(getenv)

	s := mcp.NewServer(&mcp.Implementation{Name: "intercom", Version: "0.1.0"}, nil)
	addAskTools(s, client, cfgErr)
	addAttachTools(s, client, cfgErr)
	addBoardTools(s, client, cfgErr)
	addBookReadTools(s, client, cfgErr)
	addBookRequestTools(s, client, cfgErr)
	addMapEditTool(s, client, cfgErr)
	addBookPutTool(s, client, cfgErr)
	addWorkTools(s, client, cfgErr)
	addTurnTools(s, getenv)
	addKeepTools(s, getenv)
	if getenv("JAM_OBSERVE") == "1" {
		addObserveTools(s, client, cfgErr)
	}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "send",
		Description: "Post a message. Omit 'to' to send to the conversation you last sent to this turn; a turn's first send needs a 'to' (unless your context says send without to answers where you were last messaged). Set to=user:<name> to talk with a person (their reply reaches you), session:<name> for a DM with another session (session:<project>/<label> for a session of another project), chat:user:<a>,session:<b> for a group (user: and session: members), channel:<room> for a room, work:<key> for a unit of work's log (ticket:<key> is an alias), or worker:<key> for a DM with the session working on it now (refused with no-worker when none is). Returns the message id and the channel it went to. The body is markdown by default; set content_type=text/plain to have it shown literally. In a room, a message wakes only the sessions it mentions (mentions, or @<name> in the text) and those set to wake for every message. Sending (or ask, or report) is how a turn answers: final text is posted only where turn_end's to says.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sendIn) (*mcp.CallToolResult, sendOut, error) {
		if cfgErr != nil {
			return nil, sendOut{}, cfgErr
		}
		to, err := client.sendTo(ctx, in.To)
		if err != nil {
			return nil, sendOut{}, err
		}
		in.To = to
		out, err := client.send(ctx, in)
		if err != nil {
			return nil, sendOut{}, err
		}
		client.noteSent(ctx, "send", to)
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "read",
		Description: "Read your inbox as a queue: messages to you, each with the channel it's in and who sent it. Default: the next unprocessed messages after your commit cursor (oldest first). Use anchor/dir/limit to seek (start/end/id, forward/backward). As your unit's worker, set channel to work:<key> to page its work log's history from the start (earlier sessions' reports, people's comments), including entries from before you joined. Reading does NOT mark anything processed — call `commit` for that. If your context says new messages arrive in your prompt, use read only to page past them or catch up mid-turn: ending your turn marks the ones in your prompt handled.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, readOut, error) {
		if cfgErr != nil {
			return nil, readOut{}, cfgErr
		}
		out, err := client.read(ctx, in)
		if err != nil {
			return nil, readOut{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "commit",
		Description: "Confirm you've processed your inbox up to this message id; advances your durable read cursor so you won't be handed those messages again. Call it after you've durably handled them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in commitIn) (*mcp.CallToolResult, commitOut, error) {
		if cfgErr != nil {
			return nil, commitOut{}, cfgErr
		}
		out, err := client.commit(ctx, in.UpTo)
		if err != nil {
			return nil, commitOut{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_targets",
		Description: "List the targets this cove may send to (user:<name> / channel:<room> / session:<name> / work:<key> / worker:<key>).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ listTargetsIn) (*mcp.CallToolResult, targetsOut, error) {
		if cfgErr != nil {
			return nil, targetsOut{}, cfgErr
		}
		out, err := client.listTargets(ctx)
		if err != nil {
			return nil, targetsOut{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "call_in",
		Description: "Call someone into a channel you are in (default: your ticket's log), so they hear what follows there: who=user:<name> or session:<name>, within what you may address. DMs and group DMs can't take new members.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in callInIn) (*mcp.CallToolResult, callInOut, error) {
		if cfgErr != nil {
			return nil, callInOut{}, cfgErr
		}
		out, err := client.callIn(ctx, in.Who, in.Channel)
		if err != nil {
			return nil, callInOut{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "leave",
		Description: "Leave a channel you joined (by id, from a read entry's channel) so you stop hearing it. You can't leave your ticket's log or a room your role lists; you can leave one you were called into.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in leaveIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return nil, nil, client.leave(ctx, in.Channel)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "escalate",
		Description: "Ask for a person: declare your current block's category so Jam calls the right on-call people into your channel if you're still waiting after this turn (per the project's escalation policy). Call it before you end a turn needing input; it asks until you're next woken.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in escalateIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		if err := client.escalate(ctx, in.Category); err != nil {
			return nil, nil, err
		}
		return nil, nil, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "end",
		Description: "End this session for good once the current turn finishes: do any wrap-up first, then call this as your last action. Irrevocable; the session is never woken again.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in endIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return nil, nil, client.end(ctx, in.Reason)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "mission",
		Description: "Set your mission: your end goal or standing order — what you were started for, shown on your status card. Set it when you get a new task; empty text clears it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in missionIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return nil, nil, client.mission(ctx, in.Text)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "focus",
		Description: "Set your current focus: one line saying what you are on right now, shown on your status card. Set it whenever that changes; empty text clears it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in focusIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return nil, nil, client.focus(ctx, in.Text)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "idle_timeout",
		Description: "Change how long after this turn ends Jam waits before applying the role's on-idle action (wake you, or end the session) if nothing else wakes you. scope next = only the next turn end; always = until the session ends. duration off disables it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idleTimeoutIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return nil, nil, client.idleTimeout(ctx, in.Duration, in.Scope)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "report",
		Description: "Update your ticket's state (ticket sessions only): in-progress, in-review (with pr), needs-input (put the question in summary), blocked, or done. Jam moves the ticket and posts the summary to its work log, which the tracker mirrors as a comment. Call it as often as the state changes; it does not end the session — end does.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in reportIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		if err := client.report(ctx, in.State, in.Summary, in.PR); err != nil {
			return nil, nil, err
		}
		client.noteSent(ctx, "report", "")
		return nil, nil, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "alarm_set",
		Description: "Set (or replace) a named alarm that wakes you after your turn ends: schedule is an RFC 3339 time (once) or a 5-field cron expression in the role's time zone (recurring, at most once a minute); note is what the wake tells you to do; gate optionally decides whether a due alarm wakes you; on optionally lists signals (a pull request, a branch, a ticket, a channel, a session) that bring it due at once. Up to 20 alarms. Alarms due while you are working fire when your turn ends.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in alarmSetIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return nil, nil, client.setAlarm(ctx, in.Name, in.Schedule, in.Note, in.Gate, in.On)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "alarm_clear",
		Description: "Remove a named alarm.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in alarmNameIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return nil, nil, client.clearAlarm(ctx, in.Name)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "alarm_list",
		Description: "List your alarms with their next fire time.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ alarmListIn) (*mcp.CallToolResult, alarmsOut, error) {
		if cfgErr != nil {
			return nil, alarmsOut{}, cfgErr
		}
		out, err := client.listAlarms(ctx)
		if err != nil {
			return nil, alarmsOut{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "expose",
		Description: "Make a port you serve reachable by your collaborators at a URL (a studio preview). Post the returned link in your channel. Exposing an existing name re-points it. A studio restart clears previews: expose again.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in exposeIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		e, err := client.expose(ctx, in.Name, in.Port)
		if err != nil {
			return nil, nil, err
		}
		return textResult(fmt.Sprintf("exposed %s → %s (post the link in your channel)", e.Name, e.URL)), nil, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "unexpose",
		Description: "Remove a named preview.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in unexposeIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		if err := client.unexpose(ctx, in.Name); err != nil {
			return nil, nil, err
		}
		return textResult("unexposed " + in.Name), nil, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "exposures",
		Description: "List your exposed previews with their ports and URLs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ exposuresIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		list, err := client.listExposures(ctx)
		if err != nil {
			return nil, nil, err
		}
		if len(list) == 0 {
			return textResult("no exposures"), nil, nil
		}
		lines := make([]string, 0, len(list))
		for _, e := range list {
			lines = append(lines, fmt.Sprintf("%s → %s (port %d)", e.Name, e.URL, e.Port))
		}
		return textResult(strings.Join(lines, "\n")), nil, nil
	})

	return s
}

// runMCP runs the stdio MCP server until the client disconnects or ctx (here,
// process signals are not wired — the transport's own stdin EOF ends the
// run) completes. It validates the environment up front so a misconfigured
// cove fails fast with a clear, token-free message on stderr rather than
// waiting for claude's first tool call.
func runMCP(getenv func(string) string, stderr *os.File) int {
	if _, err := newMessagingClient(getenv); err != nil {
		fmt.Fprintln(stderr, "jam-studio-agent mcp:", err)
		return 2
	}
	s := newMessagingServer(getenv)
	if err := s.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(stderr, "jam-studio-agent mcp:", err)
		return 1
	}
	return 0
}
