package dispatcher

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// briefLogEntries is how many of a unit's work log's entries its brief
// holds (requisitioner.md, "The brief").
const briefLogEntries = 50

// briefEntryRunes is how many characters of a work-log entry its brief
// holds; a longer entry is clipped, and points at the log for the rest.
const briefEntryRunes = 1000

// nativeBrief is the brief of a unit of Jam's own (requisitioner.md, "The
// brief"): its key, title, body, labels, and pages, each page by its title
// and id; its parent's key and title,
// and its parent's spec's state when it has one; and its work log's last
// entries, oldest first, with their authors and times, each fenced and
// clipped (briefLogEntry). A parent spec that
// can't be read is left out, and so is a work log (logged).
func (p unitsPass) nativeBrief(ctx context.Context, unit jam.UnitState, logs WorkLogs) string {
	var b strings.Builder
	b.WriteString("# " + unit.Key() + " — " + unit.Title + "\n\n")
	if len(unit.Labels) > 0 {
		b.WriteString("**Labels:** `" + strings.Join(unit.Labels, "`, `") + "`\n\n")
	}
	if len(unit.Pages) > 0 {
		b.WriteString("**Pages:** " + strings.Join(p.briefPages(ctx, unit), ", ") + "\n\n")
	}
	if parent, ok := p.units.Unit(unit.Parent); unit.Parent != "" && ok {
		b.WriteString("**Parent:** " + parent.Key() + " — " + parent.Title)
		if state := p.specState(ctx, parent); state != "" {
			b.WriteString(" (its spec is " + state + ")")
		}
		b.WriteString("\n\n")
	}
	b.WriteString("## Description\n\n")
	b.WriteString(strings.TrimSpace(unit.Body) + "\n")
	var entries []LogEntry
	if logs != nil {
		var err error
		if entries, err = logs.Recent(unit, briefLogEntries); err != nil {
			p.log.Warn("requisitioner: reading the unit's work log failed; the brief leaves it out", "unit", unit.Key(), "err", err.Error())
		}
	}
	if len(entries) > 0 {
		b.WriteString("\n## Work log\n\nIts last entries, oldest first:\n\n")
		for _, e := range entries {
			b.WriteString(briefLogEntry(unit.Key(), e))
		}
	}
	return b.String()
}

// briefLogEntry is e as a list item: its author and time, then its body in
// a fenced block, so text in it can't pass for the brief's own headings.
// A body longer than briefEntryRunes is clipped, and the item ends with a
// pointer to the rest in the work log of the unit keyed key.
func briefLogEntry(key string, e LogEntry) string {
	body := strings.TrimSpace(e.Body)
	clipped := false
	if r := []rune(body); len(r) > briefEntryRunes {
		body, clipped = string(r[:briefEntryRunes]), true
	}
	fence := strings.Repeat("`", max(3, longestRun(body, '`')+1))
	var b strings.Builder
	b.WriteString("- **" + e.Author + "** (" + e.At.UTC().Format(time.RFC3339) + "):\n\n")
	b.WriteString("  " + fence + "text\n")
	for line := range strings.SplitSeq(body, "\n") {
		b.WriteString(strings.TrimRight("  "+line, " ") + "\n")
	}
	b.WriteString("  " + fence + "\n")
	if clipped {
		b.WriteString("\n  (Clipped at " + strconv.Itoa(briefEntryRunes) + " characters: read the rest with the intercom `read` tool and `channel: work:" + key + "`.)\n")
	}
	b.WriteString("\n")
	return b.String()
}

// longestRun is the length of the longest run of c in s.
func longestRun(s string, c rune) int {
	longest, run := 0, 0
	for _, r := range s {
		if r == c {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

// briefPages are the pages unit names, each as its title and id, or only
// its id when no page has it or the books can't be read (logged).
func (p unitsPass) briefPages(ctx context.Context, unit jam.UnitState) []string {
	pages := make([]jam.UnitPage, len(unit.Pages))
	for i, id := range unit.Pages {
		pages[i].ID = id
	}
	if p.pages != nil {
		got, err := p.pages.UnitPages(ctx, string(unit.Project), unit.Pages)
		if err != nil {
			p.log.Warn("requisitioner: reading the unit's pages failed; the brief names them by id", "unit", unit.Key(), "err", err.Error())
		} else {
			pages = got
		}
	}
	out := make([]string, len(pages))
	for i, pg := range pages {
		out[i] = "`" + pg.ID + "`"
		if pg.Title != "" {
			out[i] = pg.Title + " (" + out[i] + ")"
		}
	}
	return out
}

// specState is u's spec's state, "" when it has none or it can't be read.
func (p unitsPass) specState(ctx context.Context, u jam.UnitState) string {
	if p.specs == nil {
		return ""
	}
	rq, ok, err := jam.UnitSpec(ctx, p.specs, u)
	if err != nil {
		p.log.Warn("requisitioner: reading the parent's spec failed; left out of the brief", "unit", u.Key(), "err", err.Error())
		return ""
	}
	if !ok {
		return ""
	}
	return string(rq.State)
}
