package jam

// WakeReason is one cause of a Wake, carried down the Attach stream so the
// cove's resume prompt can say why the agent was woken.
type WakeReason struct {
	Kind   string `json:"kind"`             // one of the Wake* kinds
	Alarm  string `json:"alarm,omitempty"`  // alarm name (WakeAlarm, WakeGateFailed)
	Note   string `json:"note,omitempty"`   // the alarm's note
	Detail string `json:"detail,omitempty"` // gate stdout, failure cause, …
	// Signal names the signal that fired the alarm, by its source and
	// subject (SignalLabel); "" = its schedule fired it.
	Signal string `json:"signal,omitempty"`
}

// Wake reason kinds.
const (
	WakeSquawk         = "squawk"
	WakeAlarm          = "alarm"
	WakeGateFailed     = "gate-failed"
	WakeIdle           = "idle"
	WakeContextChanged = "context-changed"
	// The keep-warm schedule (prompt-cache.adoc#keeping-it-warm): a wake that
	// only refreshes the prompt cache, and the one that asks the session to
	// compact before keep-warm runs out.
	WakeKeepWarm   = "keep-warm"
	WakeCompactDue = "compact-due"
)
