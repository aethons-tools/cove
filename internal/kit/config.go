// Package kit holds the kit-facing types Jam shares across packages: a studio
// kit's secret demands (SecretConfig, IsReservedSecretName), its MCP servers
// (mcp.go), and a GitLab instance's URL (CheckGitLabURL, GitLabBaseURL,
// GitLabHost), which a project.yml requisitioner block's gitlab-url holds.
package kit

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// SecretConfig is a kit's *demand* for a secret (keyed by its env var name in a
// secrets map): a name plus a human description of its purpose. How the value is
// produced is a machine-side concern (see internal/usersecret) — a kit never
// carries a resolver command.
type SecretConfig struct {
	Description string `yaml:"description" json:"description"`
}

// DefaultGitLabURL is a GitLab instance's URL when a block sets none.
const DefaultGitLabURL = "https://gitlab.com"

// GitLabBaseURL is raw, a GitLab instance's URL, with the default applied.
func GitLabBaseURL(raw string) string {
	if u := strings.TrimSpace(raw); u != "" {
		return u
	}
	return DefaultGitLabURL
}

// GitLabHost is the host of raw, a GitLab instance's URL (default applied),
// lowercased, with its port unless it is the scheme's default (so
// https://gitlab.com:443 is gitlab.com); an IPv6 host keeps its brackets
// ([::1]:8443). "" when the URL does not parse.
func GitLabHost(raw string) string {
	u, err := url.Parse(GitLabBaseURL(raw))
	if err != nil {
		return ""
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" || u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return net.JoinHostPort(host, port)
}

// CheckGitLabURL validates a GitLab instance's URL (field names it in the
// refusal, which never echoes it): "" (gitlab.com), or an http or https URL
// with a host and no userinfo, query or fragment.
func CheckGitLabURL(field, raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an http or https URL", field)
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		// a userinfo token would sit in project.yml and be echoed back
		return fmt.Errorf("%s must not carry a user, password, query or fragment (the token is the connection's cred)", field)
	}
	return nil
}

// reservedSecretNames are well-known subsystem secret names a studio kit may
// not declare as a general secret demand (internal/studio rejects them).
var reservedSecretNames = map[string]bool{
	"GOOGLE_APPLICATION_CREDENTIALS_JSON": true,
}

// IsReservedSecretName reports whether n is a reserved subsystem secret name.
// Exported so other packages (internal/studio build-arg validation) can reject
// collisions without duplicating the set.
func IsReservedSecretName(n string) bool { return reservedSecretNames[n] }
