package intercom

import (
	"strings"
	"unicode"
)

// BypassPrefix marks a message that goes straight to a session, past its
// assistant: a body that starts with it, after any leading whitespace.
const BypassPrefix = "!!"

// DeliveredBody is body as a session sees it: a leading BypassPrefix (after
// any leading whitespace) and one space after it are stripped; any other body
// is returned as is. The stored message keeps the prefix, so only deliveries
// to a session (a wake batch, read) apply this, whatever the content type.
func DeliveredBody(body string) string {
	rest := strings.TrimLeftFunc(body, unicode.IsSpace)
	if !strings.HasPrefix(rest, BypassPrefix) {
		return body
	}
	lead := body[:len(body)-len(rest)]
	return lead + strings.TrimPrefix(rest[len(BypassPrefix):], " ")
}
