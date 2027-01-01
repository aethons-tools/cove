package jam

import (
	"fmt"
	"strings"
	"time"
)

// ParseOIDCSpec parses `issuer:subject`. The issuer is commonly a URL that
// itself contains colons, so the split is on the final colon. Both must be
// non-empty.
func ParseOIDCSpec(s string) (OIDCIdentity, error) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return OIDCIdentity{}, fmt.Errorf("want issuer:subject")
	}
	id := OIDCIdentity{Issuer: s[:i], Subject: s[i+1:]}
	if err := ValidateIdentity([]OIDCIdentity{id}); err != nil {
		return OIDCIdentity{}, err
	}
	return id, nil
}

// FormatOIDCSpec renders id back into ParseOIDCSpec syntax.
func FormatOIDCSpec(id OIDCIdentity) string { return id.Issuer + ":" + id.Subject }

// ParseEscalationTierSpec parses one tier, `target,target@timeout` (the CLI's
// --tier and one line of the UI's chain editor): at least one target and a
// positive Go duration.
func ParseEscalationTierSpec(s string) (EscalationTier, error) {
	at := strings.LastIndex(s, "@")
	if at < 0 {
		return EscalationTier{}, fmt.Errorf("tier %q missing '@timeout'", s)
	}
	d, err := time.ParseDuration(strings.TrimSpace(s[at+1:]))
	if err != nil {
		return EscalationTier{}, fmt.Errorf("tier %q: bad timeout: %w", s, err)
	}
	if d <= 0 {
		return EscalationTier{}, fmt.Errorf("tier %q: timeout must be positive", s)
	}
	var targets []string
	for t := range strings.SplitSeq(s[:at], ",") {
		if t = strings.TrimSpace(t); t != "" {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return EscalationTier{}, fmt.Errorf("tier %q has no targets", s)
	}
	return EscalationTier{Targets: targets, Timeout: d}, nil
}

// FormatEscalationTierSpec renders t back into ParseEscalationTierSpec syntax.
func FormatEscalationTierSpec(t EscalationTier) string {
	return strings.Join(t.Targets, ",") + "@" + FormatDuration(t.Timeout)
}

// FormatDuration renders d without trailing zero units: "1h", "1h30m", "45s".
func FormatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
