package kit

import "testing"

func TestGitLabURLDefault(t *testing.T) {
	for _, c := range []struct{ url, base, host string }{
		{"", "https://gitlab.com", "gitlab.com"},
		{"https://GitLab.Example.com", "https://GitLab.Example.com", "gitlab.example.com"},
		{"http://gl.internal:8080/gitlab", "http://gl.internal:8080/gitlab", "gl.internal:8080"},
		{"https://gitlab.com:443", "https://gitlab.com:443", "gitlab.com"},
		{"http://gl.internal:80", "http://gl.internal:80", "gl.internal"},
		{"http://gl.internal:443", "http://gl.internal:443", "gl.internal:443"},
		{"https://[::1]:8443", "https://[::1]:8443", "[::1]:8443"},
		{"https://[::1]:443", "https://[::1]:443", "[::1]"},
		{"https://[FE80::1]", "https://[FE80::1]", "[fe80::1]"},
	} {
		if got := GitLabBaseURL(c.url); got != c.base {
			t.Errorf("BaseURL(%q) = %q; want %q", c.url, got, c.base)
		}
		if got := GitLabHost(c.url); got != c.host {
			t.Errorf("Host(%q) = %q; want %q", c.url, got, c.host)
		}
	}
}
