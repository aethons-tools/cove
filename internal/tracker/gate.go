package tracker

import (
	"net/http"
	"time"

	"github.com/aethons-tools/cove/internal/codehost"
)

// A connection's rate-limit gate is the code host's (codehost.Gate): the
// tracker clients on a connection share it with its PR watcher and the
// books' reads.
type (
	Priority = codehost.Priority
	Gate     = codehost.Gate
	Gates    = codehost.Gates
)

// The callers' priorities (codehost.Priority).
const (
	PriorityPush      = codehost.PriorityPush
	PriorityImport    = codehost.PriorityImport
	PriorityPRWatcher = codehost.PriorityPRWatcher
	PriorityRelay     = codehost.PriorityRelay
	PriorityBooks     = codehost.PriorityBooks
)

// NewGate returns an open gate.
func NewGate() *Gate { return codehost.NewGate() }

// GitHubRateLimit reads a GitHub rate-limit refusal (codehost.GitHubRateLimit).
func GitHubRateLimit(code int, h http.Header, body []byte, now time.Time) error {
	return codehost.GitHubRateLimit(code, h, body, now)
}
