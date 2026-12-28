package webhook

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/signal"
)

// linPayload is the part of a Linear webhook a signal can hold; the rest
// is never decoded.
type linPayload struct {
	Action           string `json:"action"`
	Type             string `json:"type"`
	CreatedAt        string `json:"createdAt"`
	WebhookTimestamp int64  `json:"webhookTimestamp"`
	Data             struct {
		Identifier string  `json:"identifier"`
		Team       *linKey `json:"team"`
		State      *struct {
			Name string `json:"name"`
		} `json:"state"`
		Issue *struct {
			Identifier string  `json:"identifier"`
			Team       *linKey `json:"team"`
		} `json:"issue"`
	} `json:"data"`
}

type linKey struct {
	Key string `json:"key"`
}

// reduceLinear reduces a Linear webhook to its linear block
// (signal-format.md#the-blocks).
func reduceLinear(h http.Header, body []byte) (signal.Signal, bool, error) {
	var p linPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return signal.Signal{}, false, fmt.Errorf("%w: %v", ErrPayload, err)
	}
	if p.Type == "" {
		return signal.Signal{}, false, nil
	}
	id, err := delivery(signal.SourceLinear, h, "Linear-Delivery")
	if err != nil {
		return signal.Signal{}, false, err
	}
	l := &signal.Linear{Type: p.Type, Action: p.Action}
	d := p.Data
	team := d.Team
	switch p.Type {
	case "Issue":
		l.Issue = d.Identifier
		if d.State != nil {
			l.State = d.State.Name
		}
	case "Comment":
		if i := d.Issue; i != nil {
			l.Issue = i.Identifier
			if team == nil {
				team = i.Team
			}
		}
	}
	switch {
	case team != nil && team.Key != "":
		l.Team = team.Key
	case l.Issue != "":
		// COV-470's team is COV.
		if k, _, ok := strings.Cut(l.Issue, "-"); ok {
			l.Team = k
		}
	}
	s := signal.Signal{ID: id, Linear: l, At: firstTime(p.CreatedAt)}
	if s.At.IsZero() && p.WebhookTimestamp > 0 {
		s.At = time.UnixMilli(p.WebhookTimestamp)
	}
	return s, true, nil
}
