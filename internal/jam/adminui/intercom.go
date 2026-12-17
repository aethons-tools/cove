package adminui

import (
	"context"
	"errors"
	"html/template"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/squawkrender"
)

// Logged is one squawk as the admin UI shows it, from the channel log or the
// frozen legacy log (Legacy: it has recipients instead of a channel).
type Logged struct {
	At           time.Time
	From         string // label
	FromID       string // participant id; for a legacy squawk its kind:ref
	FromShort    string // the author's short id ("" when it has none)
	FromName     string // what a bare Participant filter matches: a person's name, a session's label, live or ended, or an account's handle
	AgentID      string // the author's agent id when it is one (links its page), else ""
	Channel      string // the channel's label and kind ("" for a legacy squawk)
	ChannelID    string
	ChannelShort string // the channel's short id ("" when it has none)
	Project      string
	To           []toCell // a legacy squawk's recipients
	Body         string
	ContentType  string
	Legacy       bool

	// What nameRows names with short ids, once the rows to show are kept:
	// the author, and a dm's or group's members (Channel is set then).
	fromParty   jam.Party
	chatMembers []jam.Party
	chatSuffix  string // what follows the members in Channel
	unnamed     bool   // From, ChannelShort and a chat's Channel are still to fill
}

// SquawkReader is the admin UI's read-only view of the intercom: every squawk
// in a log, in append order. The UI never holds an append path.
type SquawkReader interface {
	Squawks(legacy bool) []Logged
}

// channelLog and legacyLog are the read sides the reader needs.
type (
	channelLog interface {
		ListSince(afterSeq int64, limit int) []intercom.Squawk
	}
	legacyLog interface {
		List(intercom.LegacyFilter) []intercom.LegacySquawk
	}
)

// logReader renders both logs for people: channel log entries with their
// author and channel resolved (ic), legacy ones as they were.
type logReader struct {
	store  jam.Store
	ic     *jam.Intercom
	log    channelLog // nil: none
	legacy legacyLog  // nil: none
}

// NewSquawkReader is the reader serve hands the UI: the channel log (and the
// intercom to name its participants and channels) and the legacy log. Either
// log may be nil.
func NewSquawkReader(store jam.Store, ic *jam.Intercom, log channelLog, legacy legacyLog) SquawkReader {
	return logReader{store: store, ic: ic, log: log, legacy: legacy}
}

func (r logReader) Squawks(legacy bool) []Logged {
	var out []Logged
	if legacy {
		if r.legacy == nil {
			return nil
		}
		for _, m := range r.legacy.List(intercom.LegacyFilter{}) {
			to := make([]toCell, 0, len(m.To))
			for _, t := range m.To {
				to = append(to, toCell{Target: t.String(), External: intercom.Classify(t) == intercom.External})
			}
			out = append(out, Logged{At: m.At, From: m.From.String(), FromID: m.From.String(), FromName: legacyName(m.From), AgentID: legacyAgentID(m.From), Project: m.Project, To: to,
				Body: m.Body, ContentType: m.ContentType, Legacy: true})
		}
		return out
	}
	if r.log == nil || r.ic == nil {
		return nil
	}
	projects := map[ident.ID]string{}
	agents := map[string]bool{} // actor and instance ids: the store's agents
	for _, a := range r.store.ListActors() {
		agents[a.ID] = true
	}
	// Short ids are looked up by nameRows, for the rows a page shows only.
	for _, m := range r.log.ListSince(0, 0) {
		ch := r.ic.ChannelParty(m.Channel)
		from := r.ic.PartyOf(m.From)
		l := Logged{At: m.At, From: from.Label, FromID: string(m.From), FromName: r.nameOf(from), Channel: ch.Label + " · " + ch.Kind,
			ChannelID: string(m.Channel), Body: m.Body, ContentType: m.ContentType, fromParty: from, unnamed: true}
		if _, live := r.store.GetInstance(string(m.From)); live || agents[string(m.From)] {
			l.AgentID = string(m.From)
		}
		if c, ok := r.store.GetChannel(m.Channel); ok {
			if c.Kind == jam.SourceDM || c.Kind == jam.SourceGroup {
				l.chatMembers, l.chatSuffix = chatMembers(r.ic, c), chatSuffix(c)+" · "+ch.Kind
			}
			if _, ok := projects[c.ProjectID]; !ok {
				if e, ok := r.store.Resolve(c.ProjectID); ok {
					projects[c.ProjectID] = e.Name
				}
			}
			l.Project = projects[c.ProjectID]
		}
		out = append(out, l)
	}
	return out
}

// nameOf is the name a bare Participant filter matches an author by: a
// person's name (without a removed user's suffix), a session's label, or an
// account's handle, as the From column shows it.
func (r logReader) nameOf(p jam.Party) string {
	if p.Kind == "user" {
		if e, ok := r.store.Resolve(p.ID); ok {
			return e.Name
		}
	}
	return p.Label
}

// legacyName is a legacy author's name: a person's, human:<name>; else "".
func legacyName(t intercom.Target) string {
	if t.Kind == "human" {
		return t.Ref
	}
	return ""
}

// legacyAgentID is the agent id of a legacy author actor:<id>, else "".
func legacyAgentID(t intercom.Target) string {
	if t.Kind == "actor" {
		return t.Ref
	}
	return ""
}

// dateLayout is the format of the since/until date inputs.
const dateLayout = "2006-01-02"

// toCell is one legacy recipient target rendered with its reach.
type toCell struct {
	Target   string // "kind:ref"
	External bool
}

// squawkRow is one message flattened for the template.
type squawkRow struct {
	At           string
	From         string
	FromID       string
	FromShort    string
	AgentID      string // the author's agent id when it is one
	Channel      string
	ChannelID    string
	ChannelShort string
	To           []toCell
	Project      string
	Body         template.HTML // rendered per the squawk's content type (squawkrender)
	Plain        bool          // text/plain: shown literally, badged
}

// squawkFilter selects log entries; a zero field matches everything. Until
// is exclusive.
type squawkFilter struct {
	Legacy        bool
	Project       string
	Participant   string
	ParticipantID string // Participant's full id, when it is a short id (resolveParticipant)
	Q             string
	Since, Until  time.Time
}

// squawkTable is what the squawk-table template renders.
type squawkTable struct {
	Legacy   bool
	Filtered bool
	Rows     []squawkRow
}

// nameRows fills in the short ids of rows (Logged.unnamed): the author's,
// the channel's and a dm's or group's members', looked up at once.
func nameRows(ctx context.Context, store jam.ShortIDStore, rows []Logged) {
	var want []string
	for _, m := range rows {
		if !m.unnamed {
			continue
		}
		want = append(want, m.ChannelID, m.FromID) // the author: FromShort, and shownParty
		for _, p := range m.chatMembers {
			want = append(want, partyShortSource(p))
		}
	}
	if len(want) == 0 {
		return
	}
	ids := newShortIDs(ctx, store)
	ids.prefetch(want)
	for i := range rows {
		m := &rows[i]
		if !m.unnamed {
			continue
		}
		m.From, m.FromShort, m.ChannelShort = shownParty(m.fromParty, ids), ids.of(m.FromID), ids.of(m.ChannelID)
		if m.chatMembers != nil {
			m.Channel = chatLabel(m.chatMembers, ids) + m.chatSuffix
		}
		m.unnamed = false
	}
}

// filterSquawks returns the log entries f selects, newest first, at most
// limit of them (0 = all), their short ids looked up on ctx (nameRows).
func filterSquawks(ctx context.Context, store jam.ShortIDStore, msgs SquawkReader, f squawkFilter, limit int) squawkTable {
	t := squawkTable{Legacy: f.Legacy, Filtered: f.Project != "" || f.Participant != "" || f.Q != "" || !f.Since.IsZero() || !f.Until.IsZero()}
	needle := strings.ToLower(f.Q)
	var kept []Logged
	for _, m := range msgs.Squawks(f.Legacy) {
		switch {
		case f.Project != "" && m.Project != f.Project,
			!f.Since.IsZero() && m.At.Before(f.Since),
			!f.Until.IsZero() && !m.At.Before(f.Until),
			f.Participant != "" && !matchesFilter(m, f),
			needle != "" && !strings.Contains(strings.ToLower(m.Body), needle):
			continue
		}
		kept = append(kept, m)
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].At.After(kept[j].At) })
	if limit > 0 && len(kept) > limit {
		kept = kept[:limit]
	}
	nameRows(ctx, store, kept)
	t.Rows = make([]squawkRow, 0, len(kept))
	for _, m := range kept {
		t.Rows = append(t.Rows, toRow(m))
	}
	return t
}

// squawksData is the Channel log page payload. The filter fields are echoed back
// into the form so a filtered view round-trips; RawQuery drives the Refresh
// link; the embedded table's Filtered distinguishes the two empty states and
// Legacy selects the frozen legacy log's tab.
type squawksData struct {
	Title      string
	Configured bool
	squawkTable
	Project     string
	Participant string
	Q           string
	Since       string
	Until       string
	RawQuery    string
	BadDate     bool // a non-empty since/until failed to parse (surfaced, treated as unbounded)
}

// parseSquawkQuery reads the channel log's filters from q into data (the
// fields echoed back; BadDate when a date doesn't parse) and returns the
// filter they select. data.Legacy is already set.
func parseSquawkQuery(q url.Values, data *squawksData) squawkFilter {
	data.Project = strings.TrimSpace(q.Get("project"))
	data.Participant = strings.TrimSpace(q.Get("participant"))
	data.Q = q.Get("q")
	data.Since = strings.TrimSpace(q.Get("since"))
	data.Until = strings.TrimSpace(q.Get("until"))

	// Date bounds are UTC day boundaries; an unparseable one is surfaced and
	// left unbounded.
	f := squawkFilter{Legacy: data.Legacy, Project: data.Project, Participant: data.Participant, Q: data.Q}
	if data.Since != "" {
		if t, err := time.Parse(dateLayout, data.Since); err == nil {
			f.Since = t
		} else {
			data.BadDate = true
		}
	}
	if data.Until != "" {
		if t, err := time.Parse(dateLayout, data.Until); err == nil {
			f.Until = t.AddDate(0, 0, 1) // inclusive day → exclusive next midnight
		} else {
			data.BadDate = true
		}
	}
	return f
}

// resolveParticipant fills f.ParticipantID when f.Participant is a short id
// of an agent, an account or a conversation (ids.md#where-a-short-id-works).
// One no thing has matches no squawk; a failed lookup is an error.
func resolveParticipant(ctx context.Context, store jam.ShortIDStore, f *squawkFilter) error {
	if !ident.IsShort(f.Participant) {
		return nil
	}
	id, err := store.ResolveID(ctx, f.Participant)
	switch {
	case errors.Is(err, jam.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	f.ParticipantID = string(id)
	return nil
}

// matchesFilter reports whether m is f's participant's: its id (a short
// id resolved), its kind:ref, or a bare name — a person's name or the label
// of any session, live or ended, that had it.
func matchesFilter(m Logged, f squawkFilter) bool {
	switch p := f.Participant; {
	case f.ParticipantID != "":
		return matchesParticipant(m, f.ParticipantID)
	case ident.IsShort(p):
		return false
	default:
		return matchesParticipant(m, p) || m.FromName != "" && strings.EqualFold(m.FromName, p)
	}
}

// matchesParticipant reports whether p is m's author or channel (a legacy
// squawk: its author or one of its recipients, as kind:ref). A legacy squawk
// names people human:<name>, so user:<name> matches that too.
func matchesParticipant(m Logged, p string) bool {
	if name, ok := strings.CutPrefix(p, "user:"); ok && matchesParticipant(m, "human:"+name) {
		return true
	}
	if m.FromID == p || m.ChannelID == p {
		return true
	}
	for _, t := range m.To {
		if t.Target == p {
			return true
		}
	}
	return false
}

func toRow(m Logged) squawkRow {
	return squawkRow{
		At:           m.At.Format("2006-01-02 15:04:05"),
		From:         m.From,
		FromID:       m.FromID,
		FromShort:    m.FromShort,
		AgentID:      m.AgentID,
		Channel:      m.Channel,
		ChannelID:    m.ChannelID,
		ChannelShort: m.ChannelShort,
		To:           m.To,
		Project:      m.Project,
		Body:         squawkrender.Body(m.ContentType, m.Body),
		Plain:        squawkrender.IsPlain(m.ContentType),
	}
}
