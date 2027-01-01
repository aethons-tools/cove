package jam

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robfig/cron/v3"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/filter"
)

// Alarm limits (turn-end spec §1).
const (
	MaxAlarms     = 20
	maxAlarmNote  = 1000
	maxAlarmAhead = 366 * 24 * time.Hour
	maxGateBytes  = 4096
	// GateTimeout is how long jam-studio-agent lets a gate run; GateGrace is how
	// much longer Jam waits for its result before calling the gate failed.
	GateTimeout = 60 * time.Second
	GateGrace   = 30 * time.Second
)

// Alarm errors the /alarms handler maps to 400 and 404.
var (
	ErrAlarmLimit  = errors.New("alarm limit reached (20 per session)")
	ErrNoSuchAlarm = errors.New("no such alarm")
)

var alarmName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Alarm is one of a session's named wake conditions (the alarm_* tools): a
// one-shot RFC 3339 time or a cron schedule in the role's time zone. See
// the architecture book's alarms.md.
type Alarm struct {
	Name     string    `json:"name"`
	Schedule string    `json:"schedule"`
	Note     string    `json:"note,omitempty"`
	NextAt   time.Time `json:"next_at,omitzero"`  // zero once a one-shot has fired
	FiredAt  time.Time `json:"fired_at,omitzero"` // fired, awaiting the session's next run
	// Gate is an optional shell command jam-studio-agent runs when the alarm comes
	// due; only its verdict decides whether the alarm fires.
	Gate       string       `json:"gate,omitempty"`
	GateRun    *GateRun     `json:"gate_run,omitempty"`    // a gate run in flight
	LastGate   *GateOutcome `json:"last_gate,omitempty"`   // the latest gate result
	FireKind   string       `json:"fire_kind,omitempty"`   // WakeAlarm | WakeGateFailed, set with FiredAt
	FireDetail string       `json:"fire_detail,omitempty"` // the gate's output, or why it failed
	// On lists the signals that bring the alarm due at once
	// (alarms.md#alarm-signals-on), as the agent wrote them; nil = none.
	On []string `json:"on,omitempty"`
	// LastSignal names the latest signal that matched On, by its source and
	// subject; "" = none yet.
	LastSignal string `json:"last_signal,omitempty"`
	// SignalDue is when a matching signal brings the alarm due, besides
	// NextAt: now, or the end of SignalQuiet for a match within it; zero =
	// none pending.
	SignalDue time.Time `json:"signal_due,omitzero"`
	// SignalQuiet is a minute after the latest run a signal brought due:
	// a match before it waits until then.
	SignalQuiet time.Time `json:"signal_quiet,omitzero"`
	// FireSignal names the signal whose run fired the alarm (the wake names
	// it); "" = the schedule fired it.
	FireSignal string `json:"fire_signal,omitempty"`
}

// SignalQuiet is how long after a signal-brought run further matching
// signals wait (alarms.md#alarm-signals-on).
const SignalQuiet = time.Minute

// GateRun is a gate run in flight.
type GateRun struct {
	RunID     string    `json:"run_id"`
	StartedAt time.Time `json:"started_at"`
	// Signal names the signal the run answers (one that brought the alarm
	// due), by its source and subject; "" = none. Its quiet minute starts
	// when the run finishes.
	Signal string `json:"signal,omitempty"`
}

// ScheduleDue reports whether the alarm's schedule has come due by now.
func (a Alarm) ScheduleDue(now time.Time) bool {
	return !a.NextAt.IsZero() && !a.NextAt.After(now)
}

// SignalDueBy reports whether a matching signal has brought the alarm due by
// now.
func (a Alarm) SignalDueBy(now time.Time) bool {
	return !a.SignalDue.IsZero() && !a.SignalDue.After(now)
}

// Due reports whether the alarm is due by now, on its schedule or a signal.
func (a Alarm) Due(now time.Time) bool { return a.ScheduleDue(now) || a.SignalDueBy(now) }

// signalMatched brings the alarm due on a matching signal named label: now,
// or at the end of its quiet minute; a match while one is pending counts
// with it.
func (a *Alarm) signalMatched(label string, now time.Time) {
	a.LastSignal = label
	if !a.SignalDue.IsZero() {
		return
	}
	a.SignalDue = now
	if now.Before(a.SignalQuiet) {
		a.SignalDue = a.SignalQuiet
	}
}

// signalRan starts the quiet minute after a run (or a fire) that answered a
// signal, done when it finished: a match that came since waits until the
// minute ends.
func (a *Alarm) signalRan(done time.Time) {
	a.SignalQuiet = done.Add(SignalQuiet)
	if !a.SignalDue.IsZero() && a.SignalDue.Before(a.SignalQuiet) {
		a.SignalDue = a.SignalQuiet
	}
}

// SignalLabel names a signal by its source and subject, and its event, type
// or activity: what an alarm's wake and alarm_list show of it
// (github:aethons-tools/cove#812 pull_request_review.submitted). A GitLab
// pipeline adds its status (gitlab:acme/app!7 pipeline success); a unit is
// named by its issue's key, else its id (unit:COV-812 ci.changed).
func SignalLabel(s signal.Signal) string {
	what := func(name, action string) string {
		if action != "" {
			return name + "." + action
		}
		return name
	}
	var subject, w string
	switch g, gl, c, st, u := s.GitHub, s.GitLab, s.Intercom, s.Studio, s.Unit; {
	case g != nil:
		subject, w = g.Repo, what(g.Event, g.Action)
		switch {
		case g.Number != 0:
			subject += fmt.Sprintf("#%d", g.Number)
		case len(g.Numbers) == 1:
			subject += fmt.Sprintf("#%d", g.Numbers[0])
		case g.Ref != "":
			subject += "@" + g.Ref
		}
	case gl != nil:
		_, subject = s.Subject()
		w = what(gl.Event, gl.Action)
		if gl.MR == "" && gl.Ref != "" {
			subject += "@" + gl.Ref
		}
		if gl.Status != "" {
			w += " " + gl.Status
		}
	case c != nil:
		subject = c.Channel
	case st != nil:
		subject, w = st.Session, st.Activity
	case u != nil:
		subject, w = u.Unit, u.Kind
		if u.Key != "" {
			subject = u.Key
		}
	default:
		_, subject = s.Subject()
	}
	label := string(s.Source) + ":" + subject
	if w != "" {
		label += " " + w
	}
	return label
}

// GateOutcome is a gate run's result.
type GateOutcome struct {
	At       time.Time `json:"at"`
	Exit     int       `json:"exit"`
	TimedOut bool      `json:"timed_out,omitempty"`
	NoResult bool      `json:"no_result,omitempty"` // the cove never answered within GateTimeout+GateGrace
	Output   string    `json:"output,omitempty"`
}

// Gate verdicts (GateOutcome.Verdict).
const (
	GatePass   = "pass"    // exit 0: wake with the output
	GateFailed = "failed"  // couldn't answer: wake with the cause
	GateNotYet = "not-yet" // any other exit: keep sleeping
)

// Verdict classifies the outcome: exit 0 passes; a timeout, no result, a
// command the shell couldn't find (127) or run (126), or a kill by a signal
// (128+n) failed; anything else is not yet.
func (o GateOutcome) Verdict() string {
	switch {
	case o.TimedOut || o.NoResult || o.Exit == 126 || o.Exit == 127 || o.Exit > 128:
		return GateFailed
	case o.Exit == 0:
		return GatePass
	}
	return GateNotYet
}

// maxGateOutput caps a gate's output as Jam stores it (the cove caps it too;
// Jam does not trust that).
const maxGateOutput = 4096

// CleanGateOutput makes a cove-reported gate output safe to store: valid
// UTF-8 with no NUL (Postgres jsonb rejects it), capped on a rune boundary,
// marked when cut.
func CleanGateOutput(b []byte, truncated bool) string {
	const marker = "\n[output truncated]"
	s := strings.ReplaceAll(strings.ToValidUTF8(string(b), "\uFFFD"), "\x00", "\uFFFD")
	s, had := strings.CutSuffix(s, marker)
	truncated = truncated || had
	if len(s) > maxGateOutput {
		cut := maxGateOutput
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s, truncated = s[:cut], true
	}
	if truncated {
		s += marker
	}
	return s
}

// gateFailure says why a failed gate couldn't answer, with its output.
func gateFailure(o GateOutcome) string {
	var why string
	switch {
	case o.NoResult:
		why = fmt.Sprintf("no result from the cove within %s", GateTimeout+GateGrace)
	case o.TimedOut:
		why = fmt.Sprintf("timed out after %s", GateTimeout)
	case o.Exit == 127:
		why = "exit 127 (command not found)"
	case o.Exit > 128:
		why = fmt.Sprintf("killed by signal %d", o.Exit-128)
	default:
		why = "exit 126 (not executable)"
	}
	if o.Output != "" {
		why += ":\n" + o.Output
	}
	return why
}

// OneShot reports whether the schedule is a single RFC 3339 time.
func (a Alarm) OneShot() bool {
	_, err := time.Parse(time.RFC3339, a.Schedule)
	return err == nil
}

// ValidateAlarmName accepts lowercase letters, digits, '-' and '_' (≤ 64).
func ValidateAlarmName(name string) error {
	if !alarmName.MatchString(name) {
		return fmt.Errorf("alarm name must match %s", alarmName)
	}
	return nil
}

// ParseSchedule validates s and returns its first fire time after now: a
// one-shot RFC 3339 time (future, within 366 days) or a 5-field cron
// expression (or descriptor) evaluated in loc, at most once a minute.
func ParseSchedule(s string, loc *time.Location, now time.Time) (time.Time, error) {
	if at, err := time.Parse(time.RFC3339, s); err == nil {
		if !at.After(now) || at.Sub(now) > maxAlarmAhead {
			return time.Time{}, fmt.Errorf("an at time must be in the future and within 366 days")
		}
		return at, nil
	}
	sched, err := parseCron(s)
	if err != nil {
		return time.Time{}, err
	}
	first := sched.Next(now.In(loc))
	if sched.Next(first).Sub(first) < time.Minute {
		return time.Time{}, fmt.Errorf("a recurring alarm may fire at most once a minute")
	}
	return first, nil
}

// NextAfter is a cron alarm's next fire time after now (no catch-up); zero for
// a one-shot.
func NextAfter(a Alarm, loc *time.Location, now time.Time) time.Time {
	if a.OneShot() {
		return time.Time{}
	}
	sched, err := parseCron(a.Schedule)
	if err != nil {
		return time.Time{}
	}
	return sched.Next(now.In(loc))
}

func parseCron(s string) (cron.Schedule, error) {
	const want = "schedule must be an RFC 3339 time or a 5-field cron expression"
	if len(strings.Fields(s)) == 6 {
		return nil, errors.New(want)
	}
	sched, err := cron.ParseStandard(s)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", want, err)
	}
	return sched, nil
}

// alarmUnits looks up the units an alarm's unit entry names: UnitStore's
// lookups.
type alarmUnits interface {
	Unit(id ident.ID) (UnitState, bool)
	UnitByKey(projects []ident.ID, key string) (UnitState, bool)
}

// checkAlarmOn parses inst's alarm on list and checks it names only what the
// session may (alarms.md#alarm-signals-on): a github repo or a gitlab project
// on its project's connections (its pull-requests connection, or, until
// tracker blocks are refused, its GitHub or GitLab tracker's own repo or
// project), a channel it is a member of, a
// session of its own project, or a live unit of its own project (units nil:
// none). A linear entry, or a gitlab entry naming an issue, never parses:
// Jam reads no tracker.
// It returns the list to store: an intercom or studio entry's short id
// becomes the full id (ids.md#where-a-short-id-works), and a unit entry's
// key its unit's id (alarmOnUnitID), which signals carry.
func checkAlarmOn(store Store, units alarmUnits, inst Instance, on []string) ([]string, error) {
	entries, err := filter.ParseList(on)
	if err != nil {
		return nil, err
	}
	var req *ProjectRequisitioner
	if p, ok := store.GetProject(orDefaultProject(inst.Project)); ok {
		req = p.Requisitioner
	}
	out := slices.Clone(on)
	for i, e := range entries {
		if out[i], e.Subject, err = alarmOnFullID(store, on[i], e); err != nil {
			return nil, fmt.Errorf("on entry %q: %w", on[i], err)
		}
		var resolved bool
		if out[i], e.Subject, resolved = alarmOnUnitID(store, units, inst, out[i], e); resolved {
			continue // ownUnitByKey found a unit of inst's project: in scope
		}
		if err := alarmOnScope(store, units, inst, req, e); err != nil {
			return nil, fmt.Errorf("on entry %q: %w", on[i], err)
		}
	}
	return out, nil
}

// alarmOnFullID is entry s, parsed as e, and its subject, with an intercom
// entry's channel or a studio entry's session short id read as the full id.
// A short id no thing has stays as written, so alarmOnScope refuses it as it
// does a thing the session may not name.
func alarmOnFullID(store Store, s string, e filter.Entry) (string, string, error) {
	kind := map[signal.Source]ident.Kind{signal.SourceIntercom: ident.Channel, signal.SourceStudio: ident.Session}[e.Source]
	if k, _, err := ident.ParseShort(e.Subject); kind == "" || err != nil || k != kind {
		return s, e.Subject, nil
	}
	id, err := store.ResolveID(context.Background(), e.Subject)
	switch {
	case errors.Is(err, ErrNotFound):
		return s, e.Subject, nil
	case err != nil:
		return "", "", err
	}
	return withOnSubject(s, string(id)), string(id), nil
}

// alarmOnUnitID is entry s, parsed as e, and its subject, with a unit
// entry's key read as the id of the unit of inst's project it names
// (ownUnitByKey): a signal carries the unit's current key, not a key it
// held before a rename (an alias), but always its id. resolved reports
// whether it was read. Any other entry, or a key no unit of the project
// has, stays as written.
func alarmOnUnitID(store Store, units alarmUnits, inst Instance, s string, e filter.Entry) (out, subject string, resolved bool) {
	if e.Source != signal.SourceUnit || units == nil {
		return s, e.Subject, false
	}
	if id, err := ident.Parse(e.Subject); err == nil && id.Kind() == ident.WorkUnit {
		return s, e.Subject, false
	}
	p, ok := store.GetProject(orDefaultProject(inst.Project))
	if !ok {
		return s, e.Subject, false
	}
	u, ok := ownUnitByKey(units, p.ID, e.Subject)
	if !ok {
		return s, e.Subject, false
	}
	return withOnSubject(s, string(u.ID)), string(u.ID), true
}

// withOnSubject is on entry s with its subject replaced by subject, its
// source and whats kept.
func withOnSubject(s, subject string) string {
	head, whats, _ := strings.Cut(strings.TrimSpace(s), " ")
	src, _, _ := strings.Cut(head, ":")
	s = src + ":" + subject
	if whats != "" {
		s += " " + whats
	}
	return s
}

// resolveAlarmOnUnits is on with each unit entry's key read as its unit's id
// (alarmOnUnitID), and whether any changed: an alarm stored before Jam
// stored unit entries by id. unresolved lists the entries naming a key no
// unit of inst's project has, which stay as written, as does an entry that
// no longer parses.
func resolveAlarmOnUnits(store Store, units alarmUnits, inst Instance, on []string) (out []string, changed bool, unresolved []string) {
	for i, s := range on {
		e, err := filter.Parse(s)
		if err != nil || e.Source != signal.SourceUnit {
			continue
		}
		r, _, ok := alarmOnUnitID(store, units, inst, s, e)
		if !ok {
			if id, err := ident.Parse(e.Subject); err != nil || id.Kind() != ident.WorkUnit {
				unresolved = append(unresolved, s)
			}
			continue
		}
		if out == nil {
			out = slices.Clone(on)
		}
		out[i] = r
	}
	return out, out != nil, unresolved
}

// alarmsMatchUnit reports whether unit signal s matches a unit entry of one
// of alarms, before its scope is checked: whether SignalAlarms needs s's
// unit looked up.
func alarmsMatchUnit(alarms []Alarm, s signal.Signal) bool {
	for _, a := range alarms {
		for _, on := range a.On {
			if e, err := filter.Parse(on); err == nil && e.Source == signal.SourceUnit && filter.Match(e, s) {
				return true
			}
		}
	}
	return false
}

// alarmOnScope refuses an entry naming what inst may not. req is its
// project's Requisitioner (nil = none).
func alarmOnScope(store Store, units alarmUnits, inst Instance, req *ProjectRequisitioner, e filter.Entry) error {
	switch e.Source {
	case signal.SourceGitHub:
		// A pull-requests connection names no repos: any repo it delivers
		// webhooks for is on it. A GitHub tracker alone is on its own repo.
		switch {
		case req != nil && req.PullRequests != "":
		case req != nil && req.GitHub != nil && strings.EqualFold(req.GitHub.Repo, e.Subject):
		default:
			return errors.New("the repository is not on one of the project's connections (its pull-requests connection, or its GitHub tracker's repo)")
		}
	case signal.SourceGitLab:
		// Any project of a gitlab pull-requests connection, as a github
		// entry's repo may; a GitLab tracker alone is on its own project.
		switch {
		case req != nil && req.PullRequests != "" && connKind(store, req.PullRequests) == "gitlab":
		case req != nil && req.GitLab != nil && strings.EqualFold(req.GitLab.Project, e.Subject):
		default:
			return errors.New("the project is not on one of the project's connections (a gitlab pull-requests connection, or its GitLab tracker's project)")
		}
	case signal.SourceIntercom:
		self := ident.ID(inst.ActorID)
		member := slices.ContainsFunc(store.ChannelMembers(ident.ID(strings.ToLower(e.Subject))), func(m ChannelMember) bool {
			return m.ParticipantID == self && !m.Left
		})
		if !member {
			return errors.New("not a channel this session is a member of")
		}
	case signal.SourceStudio:
		other, ok := store.GetInstance(e.Subject)
		if !ok || other.Phase == PhaseGone || !SameProject(store, other.Project, inst.Project) {
			return errors.New("not a session in this session's project")
		}
	case signal.SourceUnit:
		if !ownProjectUnit(store, units, inst, req, e.Subject) {
			return errors.New("not a live unit in this session's project")
		}
	}
	return nil
}

// ownProjectUnit reports whether key, a unit's wrk_ id or the key of a unit
// of Jam's own (ownUnitByKey), names a live unit of inst's project.
func ownProjectUnit(store Store, units alarmUnits, inst Instance, req *ProjectRequisitioner, key string) bool {
	if units == nil {
		return false
	}
	p, live := store.GetProject(orDefaultProject(inst.Project))
	if !live {
		return false
	}
	if _, ok := ownUnitByKey(units, p.ID, key); ok {
		return true
	}
	if id, err := ident.Parse(key); err == nil && id.Kind() == ident.WorkUnit {
		u, ok := units.Unit(id)
		return ok && u.Project == p.ID
	}
	return false
}

// alarmSignalMatch reports whether signal s matches one of a's on entries
// that inst may still name: Jam checks the scope again when a signal
// matches (a channel the session has left no longer counts), and a github
// or gitlab signal counts only on one of the project's connections. A unit
// entry's scope is unitOK, whether s's unit is one of inst's project
// (ownProjectUnit), which the caller looks up beforehand. Each stored entry
// is parsed on its own: one that no longer parses (a linear entry set
// before trackers went) matches nothing, and the others still match.
func alarmSignalMatch(store Store, inst Instance, req *ProjectRequisitioner, a Alarm, s signal.Signal, unitOK bool) bool {
	for _, on := range a.On {
		e, err := filter.Parse(on)
		if err != nil || !filter.Match(e, s) || !onProjectConnection(store, req, s) {
			continue
		}
		if e.Source == signal.SourceUnit {
			if unitOK {
				return true
			}
			continue
		}
		if alarmOnScope(store, nil, inst, req, e) == nil {
			return true
		}
	}
	return false
}

// onProjectConnection reports whether a github or gitlab signal came on one
// of the project's connections (its pull-requests connection, or its
// tracker's), which a signal names by connection name; other sources carry
// no connection.
func onProjectConnection(store Store, req *ProjectRequisitioner, s signal.Signal) bool {
	if s.Source != signal.SourceGitHub && s.Source != signal.SourceGitLab {
		return true
	}
	if req == nil || s.Connection == "" {
		return false
	}
	for _, id := range []ident.ID{req.Connection, req.PullRequests} {
		if c, ok := store.GetConnection(id); ok && id != "" && c.Name == s.Connection {
			return true
		}
	}
	return false
}
