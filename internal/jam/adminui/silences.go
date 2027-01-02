package adminui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

// Alertmanager's silences, read and set over its v2 API: the Health tab shows
// which conditions an operator has silenced, and silences one for 4 or 24
// hours. Jam keeps no acknowledgement state of its own — a silence lives in
// Alertmanager, and a condition is silenced when an active silence's "key"
// matcher matches its key (the label jam-rules.yml gives each alert).

// amTimeout bounds each call to Alertmanager: the Health tab polls every 10 s.
const amTimeout = 3 * time.Second

// silenceHours are the silences the Health tab offers.
var silenceHours = map[int]bool{4: true, 24: true}

// amSilence is the part of Alertmanager's gettableSilence Jam reads.
type amSilence struct {
	Status struct {
		State string `json:"state"` // active, pending, expired
	} `json:"status"`
	Matchers  []amMatcher `json:"matchers"`
	EndsAt    time.Time   `json:"endsAt"`
	CreatedBy string      `json:"createdBy"`
	Comment   string      `json:"comment"`
}

type amMatcher struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	IsRegex bool   `json:"isRegex"`
	IsEqual *bool  `json:"isEqual,omitempty"` // nil: true (Alertmanager before 0.22 omits it)
}

// matchesKey reports whether m selects alerts whose key label is key. A
// negative matcher never does: it silences every key but one.
func (m amMatcher) matchesKey(key string) bool {
	if m.Name != "key" || (m.IsEqual != nil && !*m.IsEqual) {
		return false
	}
	if !m.IsRegex {
		return m.Value == key
	}
	re, err := regexp.Compile("^(?:" + m.Value + ")$")
	return err == nil && re.MatchString(key)
}

// silenceFor is the active silence covering key that lasts longest, or nil.
func silenceFor(ss []amSilence, key string) *amSilence {
	var best *amSilence
	for i, s := range ss {
		if s.Status.State != "active" {
			continue
		}
		for _, m := range s.Matchers {
			if m.matchesKey(key) && (best == nil || s.EndsAt.After(best.EndsAt)) {
				best = &ss[i]
			}
		}
	}
	return best
}

// alertmanager calls the Alertmanager at base ("" = not configured).
type alertmanager struct{ base string }

func (am alertmanager) do(ctx context.Context, method string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, amTimeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, am.base+"/api/v2/silences", rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s: %s %s", method, req.URL.Redacted(), resp.Status, bytes.TrimSpace(msg))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// silences lists every silence Alertmanager holds.
func (am alertmanager) silences(ctx context.Context) ([]amSilence, error) {
	var out []amSilence
	return out, am.do(ctx, http.MethodGet, nil, &out)
}

// silence silences key's alerts for d from now, as by.
func (am alertmanager) silence(ctx context.Context, key, by string, d time.Duration) error {
	now := time.Now()
	body := map[string]any{
		"matchers":  []amMatcher{{Name: "key", Value: key, IsEqual: new(true)}},
		"startsAt":  now.UTC().Format(time.RFC3339),
		"endsAt":    now.Add(d).UTC().Format(time.RFC3339),
		"createdBy": by,
		"comment":   fmt.Sprintf("Silenced for %s from Jam's Health tab", fmtDur(d)),
	}
	var out struct {
		SilenceID string `json:"silenceID"`
	}
	if err := am.do(ctx, http.MethodPost, body, &out); err != nil {
		return err
	}
	if out.SilenceID == "" {
		return errors.New("alertmanager answered without a silence id")
	}
	return nil
}
