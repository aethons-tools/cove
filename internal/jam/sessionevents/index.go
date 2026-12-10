package sessionevents

import "encoding/json"

type rawEnvelope struct {
	Type         string      `json:"type"`
	Subtype      string      `json:"subtype"`
	SessionID    string      `json:"session_id"`
	Message      *rawMessage `json:"message"`
	TotalCostUSD float64     `json:"total_cost_usd"`
	DurationMS   int64       `json:"duration_ms"`
	IsError      bool        `json:"is_error"`
	Usage        *rawUsage   `json:"usage"`
}

// rawAssistant is the rest of a Jam assistant event (IsAssistant), decoded
// only for one: other lines may use these keys with other shapes.
type rawAssistant struct {
	CostUSD float64 `json:"cost_usd"`
	MS      int64   `json:"ms"`
	Error   string  `json:"error"`
}

type rawMessage struct {
	// Content is a block array for assistant/tool messages but a plain string
	// for a user prompt — decode lazily so neither shape fails the envelope.
	Content json.RawMessage `json:"content"`
}

type rawBlock struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	IsError bool   `json:"is_error"`
}

type rawUsage struct {
	InputTokens   int64 `json:"input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	OutputTokens  int64 `json:"output_tokens"`
	// CacheSplit splits CacheCreation by cache lifetime.
	CacheSplit *struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

// DeriveIndex extracts the thin, queryable index from one stream-json line.
// It is best-effort: unknown or malformed input yields a zero/partial Index,
// never an error — the raw line is what is stored.
func DeriveIndex(raw []byte) Index {
	var env rawEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Index{}
	}
	ix := Index{Type: env.Type, Subtype: env.Subtype, ClaudeSessionID: env.SessionID}
	if env.Message != nil {
		var blocks []rawBlock
		if json.Unmarshal(env.Message.Content, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "tool_use" && ix.ToolName == "" {
					ix.ToolName = b.Name
				}
				if b.Type == "tool_result" && b.IsError {
					ix.IsError = true
				}
			}
		}
	}
	var as rawAssistant
	if ix.IsAssistant() && json.Unmarshal(raw, &as) == nil {
		ix.CostUSD, ix.DurationMS, ix.IsError = as.CostUSD, as.MS, as.Error != ""
		if u := env.Usage; u != nil {
			ix.InputTokens = u.InputTokens + u.CacheCreation + u.CacheRead
			ix.OutputTokens = u.OutputTokens
		}
	}
	if env.Type == "result" {
		ix.CostUSD, ix.DurationMS, ix.IsError = env.TotalCostUSD, env.DurationMS, env.IsError
		if u := env.Usage; u != nil {
			ix.InputTokens = u.InputTokens + u.CacheCreation + u.CacheRead
			ix.OutputTokens = u.OutputTokens
		}
	}
	return ix
}

// IsAssistant reports whether the event is a session assistant's call, which
// Jam records in the session's Jam stream: {"type":"cove","subtype":"assistant",
// "duty":…,"result":…,"usage":{…},"cost_usd":…,"ms":…[,"error":…]}. Its
// cost and tokens are in the Index as a result's are.
func (ix Index) IsAssistant() bool { return ix.Type == "cove" && ix.Subtype == "assistant" }

// Turn is a result's turn: its own cost (Totals.TurnCost) and the tokens
// its usage reports, the input split into uncached, cache reads, and cache
// writes by lifetime.
type Turn struct {
	CostUSD               float64 `json:"cost_usd"`
	InputTokens           int64   `json:"input_tokens"`
	OutputTokens          int64   `json:"output_tokens"`
	CacheReadTokens       int64   `json:"cache_read_tokens"`
	CacheCreation5mTokens int64   `json:"cache_creation_5m_tokens"`
	CacheCreation1hTokens int64   `json:"cache_creation_1h_tokens"`
}

// TurnUsage is the tokens of the result ev's usage, CostUSD left 0. Without
// usage.cache_creation every cache write is taken as 5-minute, the default.
func TurnUsage(ev Event) Turn {
	var env rawEnvelope
	if json.Unmarshal(ev.Raw, &env) != nil || env.Usage == nil {
		return Turn{}
	}
	u := env.Usage
	t := Turn{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheRead, CacheCreation5mTokens: u.CacheCreation}
	if c := u.CacheSplit; c != nil {
		t.CacheCreation5mTokens, t.CacheCreation1hTokens = c.Ephemeral5m, c.Ephemeral1h
	}
	return t
}

// contextLine is what a raw line says about the agent's context window: the
// size of the main thread's context after an assistant message, the window of
// each model in a result, or that the context was reset (a compaction, or a
// Clear/Compact press jam-studio-agent acted on).
type contextLine struct {
	Tokens  int64            // > 0: a main-thread assistant message's context size
	Input   int64            // with Tokens: that message's input, cache reads and writes included
	Model   string           // with Tokens: the model that answered
	Windows map[string]int64 // a result's context window per model
	Reset   bool
}

type rawContextEnvelope struct {
	Type            string  `json:"type"`
	Subtype         string  `json:"subtype"`
	ParentToolUseID *string `json:"parent_tool_use_id"`
	Command         string  `json:"command"`
	Ignored         string  `json:"ignored"`
	Message         *struct {
		Model string    `json:"model"`
		Usage *rawUsage `json:"usage"`
	} `json:"message"`
	ModelUsage map[string]struct {
		ContextWindow int64 `json:"contextWindow"`
	} `json:"modelUsage"`
}

// deriveContext reads a context update from an event, if it carries one.
func deriveContext(ev Event) (contextLine, bool) {
	switch ev.Index.Type {
	case "assistant", "result", "system", "cove":
	default:
		return contextLine{}, false
	}
	var env rawContextEnvelope
	if json.Unmarshal(ev.Raw, &env) != nil {
		return contextLine{}, false
	}
	switch {
	case env.Type == "assistant" && env.ParentToolUseID == nil && env.Message != nil && env.Message.Usage != nil:
		u := env.Message.Usage
		in := u.InputTokens + u.CacheCreation + u.CacheRead
		if n := in + u.OutputTokens; n > 0 {
			return contextLine{Tokens: n, Input: in, Model: env.Message.Model}, true
		}
	case env.Type == "result" && len(env.ModelUsage) > 0:
		w := map[string]int64{}
		for m, u := range env.ModelUsage {
			if u.ContextWindow > 0 {
				w[m] = u.ContextWindow
			}
		}
		return contextLine{Windows: w}, len(w) > 0
	case env.Type == "system" && env.Subtype == "compact_boundary",
		env.Type == "cove" && env.Subtype == "command" && env.Ignored == "" && (env.Command == "clear" || env.Command == "compact"):
		return contextLine{Reset: true}, true
	}
	return contextLine{}, false
}
