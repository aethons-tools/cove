package assistant

import (
	"regexp"
	"strings"
)

// price is a model's list price in dollars per million tokens; cache writes
// cost 1.25× input (the 5-minute cache a call's cache_control asks for).
type price struct{ input, output, cacheRead float64 }

// prices are the Claude API's list prices of the models an assistant is
// likely to run, by model id without a provider's prefix, version or date.
// Vertex and Bedrock bill at their own rates; this is the estimate Jam counts.
var prices = map[string]price{
	"claude-fable-5-1":  {10, 50, 0.25},
	"claude-fable-5":    {10, 50, 1},
	"claude-opus-5-5":   {4, 20, 0.20},
	"claude-opus-5":     {5, 25, 0.50},
	"claude-opus-4-8":   {5, 25, 0.50},
	"claude-opus-4-7":   {5, 25, 0.50},
	"claude-opus-4-6":   {5, 25, 0.50},
	"claude-sonnet-5-5": {2, 10, 0.20},
	"claude-sonnet-5":   {2, 10, 0.20},
	"claude-sonnet-4-6": {3, 15, 0.30},
	"claude-haiku-4-5":  {1, 5, 0.10},
}

// versionSuffix is a dated snapshot or a Bedrock version: "-20251001",
// "@20251001", "-v1:0", "-v1".
var versionSuffix = regexp.MustCompile(`([-@]\d{8})?(-v\d+(:\d+)?)?$`)

// Cost is u's cost in dollars on model, at prices; 0 for a model it doesn't
// know.
func Cost(model string, u Usage) float64 {
	if i := strings.LastIndex(model, "anthropic."); i >= 0 { // Bedrock: "global.anthropic.claude-…"
		model = model[i+len("anthropic."):]
	}
	p, ok := prices[versionSuffix.ReplaceAllString(model, "")]
	if !ok {
		return 0
	}
	return (float64(u.InputTokens)*p.input + float64(u.CacheCreation)*p.input*1.25 +
		float64(u.CacheRead)*p.cacheRead + float64(u.OutputTokens)*p.output) / 1e6
}
