package jam

// ConfigNamesCredential reports whether the Jam's config, as the config repo
// applied it, names credential name: a live connection's cred or
// webhook-cred, a destination's cred_name, a role's scope.credentials, or a
// model or assistant spec's principal. Each is a demand by itself
// (credentials.md#demand-and-supply). Names only; it never reads a value.
func ConfigNamesCredential(st Store, name string) bool {
	if name == "" {
		return false
	}
	for _, c := range st.ListConnections() {
		if c.Status == StatusLive && (c.CredName == name || c.WebhookCred == name) {
			return true
		}
	}
	for _, d := range st.ListDestinations() {
		if d.CredName == name {
			return true
		}
	}
	for _, p := range st.ListProjects() {
		for _, r := range st.ListRoles(p) {
			for _, c := range r.Scope.Credentials {
				if c == name {
					return true
				}
			}
		}
	}
	for _, m := range st.ListModelSpecs() {
		if m.Principal.Credential == name {
			return true
		}
	}
	for _, a := range st.ListAssistantSpecs() {
		if a.Principal.Credential == name {
			return true
		}
	}
	return false
}
