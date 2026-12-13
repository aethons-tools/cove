package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/secretstore"
)

// serveCredentials is the Credentials page's source
// (metafore/books/architecture/usage/jam/ui-credentials.md): serve's secret
// stores, and the credentials the serve config and the config repo demand.
// It never returns a value.
type serveCredentials struct {
	cfg    serveConfig
	st     jam.Store
	stores secretstore.Chain // asked in cfg.secretStores() order
}

var _ adminui.CredentialSource = serveCredentials{}

// newServeCredentials is the source over serve's config, store and stores.
func newServeCredentials(cfg serveConfig, st jam.Store, stores secretstore.Chain) serveCredentials {
	return serveCredentials{cfg: cfg, st: st, stores: stores}
}

// Stores is the configured stores, in the order serve asks them.
func (s serveCredentials) Stores() []adminui.SecretStore {
	var out []adminui.SecretStore
	for i, sc := range s.cfg.secretStores() {
		ss := adminui.SecretStore{Name: sc.Name, Kind: sc.Kind}
		switch sc.Kind {
		case secretstore.KindFile:
			ss.Kind, ss.Where = adminui.SecretStoreFile, sc.FilePath(nil)
			if i < len(s.stores) {
				if m, ok := storeAs[missingReporter](s.stores[i]); ok {
					ss.FileMissing = m.Missing()
				}
			}
		case secretstore.KindGCP:
			ss.Kind, ss.Where, ss.Prefix, ss.Writable = adminui.SecretStoreGCP, sc.Project+", "+sc.Prefix, sc.Prefix, sc.Writable
		}
		out = append(out, ss)
	}
	return out
}

// Credentials looks every demanded name, and each name of extra, up in the
// stores as a use does, except that a file store is only planned: a command:
// source doesn't run. Every lookup shares one StoreLookupTimeout, so a hung
// store holds a page load up for that long, not that long for each name.
func (s serveCredentials) Credentials(ctx context.Context, extra []string) []adminui.Credential {
	ctx, cancel := context.WithTimeout(ctx, jam.StoreLookupTimeout)
	defer cancel()
	uses, sinceStart := s.serveUses()
	for name, us := range configCredentialUses(s.st) {
		uses[name] = append(uses[name], us...)
	}
	names := map[string]bool{}
	for _, n := range s.cfg.demandedCredentials() {
		names[n] = true
	}
	for n := range uses {
		names[n] = true
	}
	for _, n := range extra {
		names[n] = true
	}
	out := make([]adminui.Credential, 0, len(names))
	for name := range names {
		if name == "" {
			continue
		}
		cr := s.lookup(ctx, name)
		cr.SinceStart = sinceStart[name]
		cr.Exchange = s.cfg.Credentials[name].Exchange
		cr.Required = s.cfg.demands(name)
		cr.UsedBy = uses[name]
		out = append(out, cr)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// lookup asks the stores for name in order: the first that has it supplies
// it, and one that fails ends the lookup (secret-stores.md#looking-a-credential-up).
func (s serveCredentials) lookup(ctx context.Context, name string) adminui.Credential {
	cr := adminui.Credential{Name: name}
	for _, st := range s.stores {
		var ok bool
		var err error
		var sec secretstore.Secret
		if p, isPlanner := plannerOf(st); isPlanner {
			_, ok, err = p.Plan(name)
		} else {
			sec, ok, err = st.Lookup(ctx, name)
		}
		switch {
		case err != nil:
			cr.Store, cr.Failed = st.Name(), true
			return cr
		case ok:
			cr.Store, cr.Version, cr.Updated = st.Name(), sec.Version, sec.Updated
			return cr
		}
	}
	return cr
}

// Put adds a version of name to the writable store named store.
func (s serveCredentials) Put(ctx context.Context, store, name string, value []byte) (string, error) {
	i := slices.IndexFunc(s.cfg.secretStores(), func(sc secretstore.Config) bool { return sc.Name == store })
	if i < 0 || i >= len(s.stores) || !s.cfg.secretStores()[i].Writable {
		return "", fmt.Errorf("store %q isn't writable", store)
	}
	st := s.stores[i]
	for {
		if w, ok := st.(secretstore.Writer); ok {
			return w.Put(ctx, name, value)
		}
		u, ok := st.(unwrapper)
		if !ok {
			return "", errors.New("the store can't be written")
		}
		st = u.Unwrap()
	}
}

// serveUses is the serve-config keys that name a credential, and the
// credentials serve reads once at startup (secret-stores.md#reading-again-without-a-restart).
func (s serveCredentials) serveUses() (map[string][]adminui.CredentialUse, map[string]bool) {
	c := s.cfg
	uses := map[string][]adminui.CredentialUse{}
	sinceStart := map[string]bool{}
	add := func(key, name string, startup bool) {
		if name == "" {
			return
		}
		uses[name] = append(uses[name], adminui.CredentialUse{Kind: adminui.UseServe, Name: key})
		sinceStart[name] = sinceStart[name] || startup
	}
	if c.StorePostgres != nil {
		add("store-postgres.password-cred", c.StorePostgres.PasswordCred, true)
	}
	if c.SSH != nil {
		add("ssh.ca-cred", c.SSH.CACred, true)
	}
	if c.Blobs != nil {
		add("blobs.access-key-cred", c.Blobs.AccessKeyCred, true)
		add("blobs.secret-key-cred", c.Blobs.SecretKeyCred, true)
	}
	if c.Metrics != nil {
		add("metrics.token-cred", c.Metrics.TokenCred, true)
	}
	if c.Runtime.Push != nil {
		add("runtime.push.vapid-private-key-cred", c.Runtime.Push.VAPIDPrivateKeyCred, true)
	}
	if c.Runtime.SignalHub != nil {
		add("runtime.signal-hub.cred", c.Runtime.SignalHub.Cred, true)
	}
	if d := c.Runtime.Discord; d != nil {
		add("runtime.discord.bot-token-cred", d.BotTokenCred, true)
		if d.Connection != "" {
			// Serve opens the Discord connection at startup: its credential
			// is the connection's, which the config repo names.
			for _, conn := range s.st.ListConnections() {
				if conn.Kind == "discord" && conn.Name == d.Connection && conn.CredName != "" {
					sinceStart[conn.CredName] = true
				}
			}
		}
	}
	if r := c.Runtime.Requisitioner; r != nil {
		// Serve opens the tracker at startup: it reads the tracker
		// connection's credential (the deprecated tracker-token-cred names
		// it) and webhook-cred once.
		add("runtime.requisitioner.tracker-token-cred", r.TrackerTokenCred, true)
		if conn, ok := s.trackerConnection(r); ok {
			for _, n := range []string{conn.CredName, conn.WebhookCred} {
				if n != "" {
					sinceStart[n] = true
				}
			}
		}
	}
	if c.Pool != nil {
		add("pool.cred-name", c.Pool.CredName, false)
	}
	if c.Kits != nil {
		for i, g := range c.Kits.Git {
			add(fmt.Sprintf("kits.git[%d].cred", i), g.Cred, false)
		}
	}
	if c.Config != nil {
		for key, h := range map[string]*configRepoHost{"config.github.cred": c.Config.GitHub, "config.gitlab.cred": c.Config.GitLab, "config.git.cred": c.Config.Git} {
			if h != nil {
				add(key, h.Cred, false)
			}
		}
	}
	for i, sc := range c.SecretStores {
		add(fmt.Sprintf("secret-stores[%d].cred", i), sc.Cred, false)
	}
	return uses, sinceStart
}

// trackerConnection is the connection runtime.requisitioner names, else the
// one of its tracker's kind serve takes (resolveServeConnection).
func (s serveCredentials) trackerConnection(r *requisitionerConfig) (jam.Connection, bool) {
	kind := r.trackerKind()
	if r.Connection == "" {
		return s.st.ConnectionOfKind(kind)
	}
	for _, conn := range s.st.ListConnections() {
		if conn.Kind == kind && conn.Name == r.Connection {
			return conn, true
		}
	}
	return jam.Connection{}, false
}

// configCredentialUses is what the config, as the config repo applied it,
// names each credential in: the demands jam.ConfigNamesCredential checks.
func configCredentialUses(st jam.Store) map[string][]adminui.CredentialUse {
	uses := map[string][]adminui.CredentialUse{}
	add := func(cred, kind, name string) {
		if cred != "" {
			uses[cred] = append(uses[cred], adminui.CredentialUse{Kind: kind, Name: name})
		}
	}
	for _, c := range st.ListConnections() {
		if c.Status == jam.StatusLive {
			add(c.CredName, adminui.UseConnection, c.Name)
			if c.WebhookCred != c.CredName {
				add(c.WebhookCred, adminui.UseConnection, c.Name)
			}
		}
	}
	for _, d := range st.ListDestinations() {
		add(d.CredName, adminui.UseDestination, d.Name)
	}
	for _, p := range st.ListProjects() {
		project := jam.ProjectName(st, p)
		for _, r := range st.ListRoles(p) {
			for _, c := range r.Scope.Credentials {
				add(c, adminui.UseRole, project+"/"+r.Name)
			}
		}
	}
	for _, m := range st.ListModelSpecs() {
		add(m.Principal.Credential, adminui.UseModelSpec, m.Name)
	}
	for _, a := range st.ListAssistantSpecs() {
		add(a.Principal.Credential, adminui.UseAssistantSpec, a.Name)
	}
	return uses
}
