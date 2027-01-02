package adminui

import (
	"context"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

// Notes on the Health tab when it can't show or set silences.
const (
	amOffNote         = "Alertmanager isn't configured (metrics.alertmanager-url), so conditions can't be silenced."
	amUnreachableNote = "Alertmanager is unreachable, so silences aren't shown and conditions can't be silenced: "
)

// healthOf is the Health tab: t's open conditions, each with the silence
// covering it when Alertmanager at amURL holds one, and the resolved.
func healthOf(ctx context.Context, t *condition.Tracker, amURL string) Health {
	now := time.Now()
	h := Health{Open: []HealthRow{}, Resolved: []HealthRow{}, SilenceNote: amOffNote}
	var silences []amSilence
	if amURL != "" {
		h.Silences = amURL + "/#/silences"
		ss, err := alertmanager{amURL}.silences(ctx)
		if err != nil {
			h.SilenceNote = amUnreachableNote + err.Error()
		} else {
			silences, h.SilenceNote, h.CanSilence = ss, "", true
		}
	}
	for _, c := range t.Open() {
		row := healthRowOf(c, fmtDur(now.Sub(c.Since)), "")
		if s := silenceFor(silences, c.Key); s != nil {
			row.Silence = &HealthSilence{By: s.CreatedBy, Until: s.EndsAt.Local().Format("Jan 2 15:04"), Left: fmtDur(s.EndsAt.Sub(now)), Comment: s.Comment}
		}
		h.Open = append(h.Open, row)
	}
	for _, c := range t.Resolved() {
		h.Resolved = append(h.Resolved, healthRowOf(c, fmtDur(now.Sub(*c.ResolvedAt)), fmtDur(c.ResolvedAt.Sub(c.Since))))
	}
	return h
}

func healthRowOf(c condition.Condition, age, lasted string) HealthRow {
	return HealthRow{Key: c.Key, Severity: string(c.Severity), Summary: c.Summary, Fix: c.Fix, Detail: c.Detail, Age: age, Lasted: lasted}
}
