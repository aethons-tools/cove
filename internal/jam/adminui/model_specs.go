package adminui

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

// WithPoolConfigured says whether the serve-config enables a subscription
// pool, so the model-spec principal select offers jam.PoolPrincipal (and
// jam.ValidateModelSpec accepts it). Off by default.
func WithPoolConfigured(on bool) Option {
	return func(o *options) { o.poolConfigured = on }
}

// specForm is a model-spec's list/map fields in the edit form's input syntax.
type specForm struct {
	Allow, Deny, ProviderEnv, Plugins, Settings, Headers string
}

// specChoices are the select options of the model-spec form. Principals are
// credential NAMES (never values), plus jam.PoolPrincipal when a pool is on.
type specChoices struct {
	Types      []jam.HarnessType
	Principals []string
	Modes      []string
	Providers  []string
	Assistants []string // the assistant specs, plus the current one if it is gone
}

// specDetail is the model-spec page (and form) payload.
type specDetail struct {
	Title       string
	Spec        jam.ModelSpec
	Uses        []kitUse // roles that run this model-spec (Implicit: unbound, so the default)
	Provider    string   // Spec.Claude.Provider, "" when no body
	Form        specForm
	Choices     specChoices
	NotFound    bool
	NotFoundFor string
}

// specUI is what the model-spec pages need besides the store.
type specUI struct {
	store      jam.Store
	credExists func(string) bool
	credNames  func(context.Context) []string // the console's credential suggestions, a fresh slice each call
	pool       bool
	poolCred   string // the pool's cred-name ("" = no pool): never an assistant's principal
	subdomains bool   // the serve has a destinations domain (ConfigEnv.SubdomainsConfigured)
}

// choices builds the select options; current (the stored principal) is kept
// even if no longer configured, so an edit never silently switches it.
func (u specUI) choices(ctx context.Context, current, assistant string) specChoices {
	p := slices.Clone(u.credNames(ctx))
	if u.pool {
		p = append(p, jam.PoolPrincipal)
	}
	if current != "" && !slices.Contains(p, current) {
		p = append(p, current)
	}
	var a []string
	for _, s := range u.store.ListAssistantSpecs() {
		a = append(a, s.Name)
	}
	if assistant != "" && !slices.Contains(a, assistant) {
		a = append(a, assistant)
	}
	return specChoices{
		Types:      []jam.HarnessType{jam.HarnessClaude},
		Principals: p,
		Modes:      jam.ClaudePermissionModes(),
		Providers:  jam.ClaudeProviders(),
		Assistants: a,
	}
}

func (u specUI) detail(ctx context.Context, m jam.ModelSpec) specDetail {
	d := specDetail{Title: "Model-specs", Spec: m, Choices: u.choices(ctx, m.Principal.Credential, m.Assistant), Uses: specUses(u.store, m.Name)}
	d.Form.Allow = strings.Join(m.Policy.Allow, "\n")
	d.Form.Deny = strings.Join(m.Policy.Deny, "\n")
	d.Form.Headers = formatHeaderRules(m.Principal.Headers)
	if c := m.Claude; c != nil {
		d.Provider = c.Provider
		d.Form.Plugins = strings.Join(c.Plugins, "\n")
		var lines []string
		for _, k := range slices.Sorted(maps.Keys(c.ProviderEnv)) {
			lines = append(lines, k+"="+c.ProviderEnv[k])
		}
		d.Form.ProviderEnv = strings.Join(lines, "\n")
		if len(c.Settings) > 0 {
			if b, err := json.MarshalIndent(c.Settings, "", "  "); err == nil {
				d.Form.Settings = string(b)
			}
		}
	}
	return d
}

// specUses lists the roles that run model-spec name: those bound to it and,
// for the default spec, those bound to none.
func specUses(store jam.Store, name string) []kitUse {
	var out []kitUse
	for _, p := range store.ListProjects() {
		for _, r := range store.ListRoles(p) {
			if r.ModelSpecName() == name {
				out = append(out, kitUse{Project: p, Role: r.Name, Implicit: r.ModelSpec == ""})
			}
		}
	}
	return out
}

// specURL is the detail page path for a model-spec.
func specURL(name string) string { return "/app/admin/model-specs/" + url.PathEscape(name) }

// formLines reads a one-per-line textarea, trimming and skipping blank lines;
// nil when empty.
func formLines(s string) []string {
	var out []string
	for line := range strings.Lines(s) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// parseProviderEnv reads KEY=VALUE lines. Errors name the line number or key,
// never a value (provider-env is non-secret by rule, but a pasted secret must
// not be echoed back).
func parseProviderEnv(s string) (map[string]string, error) {
	var env map[string]string
	n := 0
	for line := range strings.Lines(s) {
		n++
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		// A key that is no env-var name is no KEY=VALUE line — likely a pasted
		// value with "=" in it: name the line, never the text.
		if !ok || k == "" || !modelspec.ValidEnvKey(k) {
			return nil, badRequest("provider-env line " + strconv.Itoa(n) + " is not KEY=VALUE")
		}
		if _, dup := env[k]; dup {
			return nil, badRequest("provider-env key " + k + " is set twice")
		}
		if env == nil {
			env = map[string]string{}
		}
		env[k] = strings.TrimSpace(v)
	}
	return env, nil
}

// formatHeaderRules renders principal header rules one per line:
// `NAME += ITEM` (ensure-list-item) or `NAME = VALUE` (set).
func formatHeaderRules(rules []jam.ModelHeaderRule) string {
	lines := make([]string, 0, len(rules))
	for _, r := range rules {
		if r.EnsureListItem != "" {
			lines = append(lines, r.Name+" += "+r.EnsureListItem)
		} else {
			lines = append(lines, r.Name+" = "+r.Set)
		}
	}
	return strings.Join(lines, "\n")
}

// parseHeaderRules reads formatHeaderRules' syntax, splitting at the first
// "=" (header names never contain one); a "+" right before it makes the rule
// ensure-list-item (validation refuses names ending in "+", so this is
// unambiguous). Whitespace around the operator is syntax; anything after the
// value up to the line end is kept, so validation refuses a padded value
// rather than the form silently trimming it. Errors name the line number,
// never a value.
func parseHeaderRules(s string) ([]jam.ModelHeaderRule, error) {
	var rules []jam.ModelHeaderRule
	n := 0
	for line := range strings.Lines(s) {
		n++
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, v, ok := strings.Cut(line, "=")
		name, ensure := strings.CutSuffix(strings.TrimSpace(name), "+")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return nil, badRequest("header rule line " + strconv.Itoa(n) + " is not NAME = VALUE or NAME += ITEM")
		}
		v = strings.TrimLeft(v, " \t")
		r := jam.ModelHeaderRule{Name: name}
		if ensure {
			r.EnsureListItem = v
		} else {
			r.Set = v
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// parseSettings reads the settings textarea: empty, or a JSON object.
func parseSettings(s string) (map[string]any, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(s)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return nil, badRequest("claude.settings is not a JSON object")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, badRequest("claude.settings is not a JSON object")
	}
	if len(obj) == 0 {
		return nil, nil
	}
	return obj, nil
}

// specFromFields reads every model-spec field but the name from its form
// fields (get reads one by its form name). It only parses;
// jam.ValidateModelSpec owns the rules.
func specFromFields(get func(string) string, name string) (jam.ModelSpec, error) {
	env, err := parseProviderEnv(get("provider-env"))
	if err != nil {
		return jam.ModelSpec{}, err
	}
	settings, err := parseSettings(get("settings"))
	if err != nil {
		return jam.ModelSpec{}, err
	}
	headers, err := parseHeaderRules(get("headers"))
	if err != nil {
		return jam.ModelSpec{}, err
	}
	m := jam.ModelSpec{
		Name:              name,
		Type:              jam.HarnessType(strings.TrimSpace(get("type"))),
		Version:           strings.TrimSpace(get("version")),
		VersionConstraint: strings.TrimSpace(get("version-constraint")),
		Principal:         jam.ModelPrincipal{Credential: strings.TrimSpace(get("principal")), Headers: headers},
		Model: jam.ModelChoice{
			ID:     strings.TrimSpace(get("model-id")),
			Effort: strings.TrimSpace(get("effort")),
		},
		Policy: jam.ModelPolicy{
			Mode:  strings.TrimSpace(get("mode")),
			Allow: formLines(get("allow")),
			Deny:  formLines(get("deny")),
		},
		Note:      strings.TrimSpace(get("note")),
		Assistant: strings.TrimSpace(get("assistant")),
	}
	if m.Type == jam.HarnessClaude {
		m.Claude = &jam.ClaudeSpec{
			Provider:    strings.TrimSpace(get("provider")),
			ProviderEnv: env,
			Settings:    settings,
			Plugins:     formLines(get("plugins")),
		}
	}
	return m, nil
}
