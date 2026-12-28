package dispatcher

import (
	"context"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// briefLogEntries is how many of a unit's work log's entries its brief
// holds (requisitioner.md, "The brief").
const briefLogEntries = 50

// nativeBrief is the brief of a unit of Jam's own (requisitioner.md, "The
// brief"): its key, title, body, and labels; its parent's key and title,
// and its parent's spec's state when it has one; and its work log's last
// entries, oldest first, with their authors and times. A parent spec that
// can't be read is left out.
func (p unitsPass) nativeBrief(ctx context.Context, unit jam.UnitState, logs WorkLogs) string {
	var b strings.Builder
	b.WriteString("# " + unit.Key() + " — " + unit.Title + "\n\n")
	if len(unit.Labels) > 0 {
		b.WriteString("**Labels:** `" + strings.Join(unit.Labels, "`, `") + "`\n\n")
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
		entries = logs.Recent(unit, briefLogEntries)
	}
	if len(entries) > 0 {
		b.WriteString("\n## Work log\n\nIts last entries, oldest first:\n\n")
		for _, e := range entries {
			body := strings.ReplaceAll(strings.TrimSpace(e.Body), "\n", "\n  ")
			b.WriteString("- **" + e.Author + "** (" + e.At.UTC().Format(time.RFC3339) + "): " + body + "\n")
		}
	}
	return b.String()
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
