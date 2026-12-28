package jam

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// ConfigFileVersion is the `version:` every config file carries.
const ConfigFileVersion = 1

// The config object kinds: the `kind:` of each file, and the kind of an
// ownership mark.
const (
	ConfigKindDestination   = "destination"
	ConfigKindModelSpec     = "model-spec"
	ConfigKindAssistantSpec = "assistant-spec"
	ConfigKindUser          = "user"
	ConfigKindConnection    = "connection"
	ConfigKindKit           = "kit"
	ConfigKindProject       = "project"
	ConfigKindRole          = "role"
	ConfigKindJamContext    = "jam-context"
	ConfigKindJamNotes      = "jam-notes" // jam.yml's operator-notes
)

// ConfigKey names one config object.
type ConfigKey struct {
	Kind string `json:"kind"`
	Name string `json:"name"` // a role is "<project>/<role>"; the Jam context is "jam"
}

// String is "destination anthropic", "role app/ic".
func (k ConfigKey) String() string { return k.Kind + " " + k.Name }

// Path is the object's repo file (a project: its project.yml).
func (k ConfigKey) Path() string {
	switch k.Kind {
	case ConfigKindDestination:
		return "destinations/" + k.Name + ".yml"
	case ConfigKindModelSpec:
		return "model-specs/" + k.Name + ".yml"
	case ConfigKindAssistantSpec:
		return "assistant-specs/" + k.Name + ".yml"
	case ConfigKindUser:
		return "users/" + k.Name + ".yml"
	case ConfigKindConnection:
		return "connections/" + k.Name + ".yml"
	case ConfigKindKit:
		return "kits/" + k.Name + "/kit.yml"
	case ConfigKindProject:
		return "projects/" + k.Name + "/project.yml"
	case ConfigKindRole:
		p, r, _ := strings.Cut(k.Name, "/")
		return "projects/" + p + "/roles/" + r + ".yml"
	case ConfigKindJamContext:
		return "context.md"
	case ConfigKindJamNotes:
		return "jam.yml"
	}
	return k.Name
}

var (
	unknownFieldRE = regexp.MustCompile(`^line \d+: field (\S+) not found in type`)
	typeLineRE     = regexp.MustCompile(`^line (\d+):`)
)

// decodeStrict decodes one YAML document into out with unknown fields
// refused. Its errors are path-prefixed and never carry a value from the file
// (only an unknown key's name, clipped).
func decodeStrict(path string, data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err := dec.Decode(out)
	switch {
	case errors.Is(err, io.EOF):
		return fmt.Errorf("%s: empty file", path)
	case err == nil:
		return nil
	}
	var te *yaml.TypeError
	if errors.As(err, &te) && len(te.Errors) > 0 {
		if m := unknownFieldRE.FindStringSubmatch(te.Errors[0]); m != nil {
			return fmt.Errorf("%s: unknown field %q", path, clipName(m[1]))
		}
		if m := typeLineRE.FindStringSubmatch(te.Errors[0]); m != nil {
			return fmt.Errorf("%s: line %s: a value has the wrong type", path, m[1])
		}
		return fmt.Errorf("%s: a value has the wrong type", path)
	}
	return fmt.Errorf("%s: %s", path, strings.TrimPrefix(err.Error(), "yaml: ")) // syntax errors carry no content
}

func clipName(s string) string {
	if len(s) > 64 {
		return s[:64] + "…"
	}
	return s
}

// checkHeader enforces kind:, version: and name: (defaulting an empty name to the file's).
func checkHeader(path, wantKind, kind string, version int, wantName string, name *string) error {
	if kind != wantKind {
		return fmt.Errorf("%s: kind must be %s", path, wantKind)
	}
	if version != ConfigFileVersion {
		return fmt.Errorf("%s: version must be %d", path, ConfigFileVersion)
	}
	if *name == "" {
		*name = wantName
	} else if *name != wantName {
		return fmt.Errorf("%s: name %q does not match the file name %q", path, clipName(*name), wantName)
	}
	return nil
}

// renderYAML is the one renderer config write, digests and the diff use:
// yaml.v3, 2-space indent (maps sorted by yaml.v3). A string yaml.v3 would
// not read back as written (a leading newline, a multi-line value opening
// with a tab) is written double-quoted (yamlNode), so render∘parse is the
// identity and encoding cannot fail for the file types.
func renderYAML(v any) []byte {
	n, ok := v.(*yaml.Node)
	if !ok {
		n = yamlNode(v)
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		panic("config: render: " + err.Error()) // unreachable for the file types (tested per type)
	}
	if err := enc.Close(); err != nil {
		panic("config: render: " + err.Error())
	}
	return b.Bytes()
}

// yamlNode is v as a yaml.Node, its strings that yaml.v3's own style would
// not round-trip set double-quoted. yaml.v3 builds a Node by emitting and
// re-parsing, which loses (or fails on) exactly those strings, so they are
// swapped for placeholders first and put back in the node.
func yamlNode(v any) *yaml.Node {
	subs := map[string]string{}
	c := yamlSafeCopy(reflect.ValueOf(v), subs)
	n := new(yaml.Node)
	if err := n.Encode(c.Interface()); err != nil {
		panic("config: render: " + err.Error()) // unreachable for the file types (tested per type)
	}
	if len(subs) > 0 {
		restoreYAMLStrings(n, subs)
	}
	return n
}

// yamlPlaceholder is the plain scalar standing in for the i'th string
// yamlSafeCopy swaps out.
func yamlPlaceholder(i int) string { return fmt.Sprintf("%s%d\ue000", yamlPlaceholderPrefix, i) }

const yamlPlaceholderPrefix = "\ue000cfg"

// yamlSafeCopy is a copy of v with every string value (not map key) that
// fails yamlStringRoundTrips replaced by a placeholder, recorded in subs. A
// yaml.Marshaler is copied as what it marshals to.
func yamlSafeCopy(v reflect.Value, subs map[string]string) reflect.Value {
	if !v.IsValid() {
		return v
	}
	if nilable := v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface; (!nilable || !v.IsNil()) && v.CanInterface() {
		if m, ok := v.Interface().(yaml.Marshaler); ok {
			out, err := m.MarshalYAML()
			if err != nil || out == nil {
				return v // yaml.v3 reports the error itself
			}
			return yamlSafeCopy(reflect.ValueOf(out), subs)
		}
	}
	t := v.Type()
	switch v.Kind() {
	case reflect.String:
		s := v.String()
		if yamlStringRoundTrips(s) && !strings.HasPrefix(s, yamlPlaceholderPrefix) {
			return v // a string that looks like a placeholder is swapped too, so none collides
		}
		ph := yamlPlaceholder(len(subs))
		subs[ph] = s
		nv := reflect.New(t).Elem()
		nv.SetString(ph)
		return nv
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		nv := reflect.New(t.Elem())
		nv.Elem().Set(yamlSafeCopy(v.Elem(), subs))
		return nv
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		return yamlSafeCopy(v.Elem(), subs)
	case reflect.Struct:
		nv := reflect.New(t).Elem()
		nv.Set(v)
		for i := range t.NumField() {
			if t.Field(i).IsExported() {
				nv.Field(i).Set(yamlSafeCopy(v.Field(i), subs))
			}
		}
		return nv
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		nv := reflect.MakeSlice(t, v.Len(), v.Len())
		for i := range v.Len() {
			nv.Index(i).Set(yamlSafeCopy(v.Index(i), subs))
		}
		return nv
	case reflect.Array:
		nv := reflect.New(t).Elem()
		for i := range v.Len() {
			nv.Index(i).Set(yamlSafeCopy(v.Index(i), subs))
		}
		return nv
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		nv := reflect.MakeMapWithSize(t, v.Len())
		for it := v.MapRange(); it.Next(); {
			nv.SetMapIndex(it.Key(), yamlSafeCopy(it.Value(), subs))
		}
		return nv
	}
	return v
}

// restoreYAMLStrings puts the strings yamlSafeCopy swapped out back into n,
// double-quoted.
func restoreYAMLStrings(n *yaml.Node, subs map[string]string) {
	if n.Kind == yaml.ScalarNode {
		if s, ok := subs[n.Value]; ok {
			n.Value, n.Tag, n.Style = s, "!!str", yaml.DoubleQuotedStyle
		}
	}
	for _, c := range n.Content {
		restoreYAMLStrings(c, subs)
	}
}

// yamlStringRoundTrips reports whether s, rendered in yaml.v3's own style,
// reads back as s. A multi-line string opening with a space, tab or line
// break never does in every context (its literal block's indentation
// indicator is mis-written when nested); others are tried at both the
// encoder's indents, nested. Only strings with a line break, tab or edge
// space are tried: yaml.v3 quotes every other string that needs it.
func yamlStringRoundTrips(s string) bool {
	if !strings.ContainsAny(s, "\n\r\t") && strings.TrimSpace(s) == s {
		return true
	}
	if strings.ContainsAny(s, "\n\r") && strings.ContainsAny(s[:1], " \t\n\r") {
		return false
	}
	doc := []map[string][]map[string]string{{"k": {{"k": s}}}}
	for _, indent := range []int{2, 4} {
		var b bytes.Buffer
		enc := yaml.NewEncoder(&b)
		enc.SetIndent(indent)
		if enc.Encode(doc) != nil || enc.Close() != nil {
			return false
		}
		var back []map[string][]map[string]string
		if yaml.Unmarshal(b.Bytes(), &back) != nil || len(back) != 1 || len(back[0]["k"]) != 1 || back[0]["k"][0]["k"] != s {
			return false
		}
	}
	return true
}

// canonFiles is an object's canonical bytes: its files in path order, each
// introduced by its path.
func canonFiles(files map[string][]byte) []byte {
	var b bytes.Buffer
	for _, p := range slices.Sorted(maps.Keys(files)) {
		b.WriteString("# " + p + "\n")
		b.Write(files[p])
	}
	return b.Bytes()
}

func formatConfigDuration(d time.Duration) string {
	if d == 0 {
		return ""
	}
	s := d.String() // "1h30m0s", "5m0s", "30s", "1h0m5s"
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2] // "1h30m", "5m", "1h0m"
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2] // "1h"
	}
	return s
}

// parseConfigDuration reads a file duration ("" = 0); field names the key for errors.
func parseConfigDuration(field, s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s is not a duration (e.g. 90s, 30m, 4h)", field)
	}
	return d, nil
}

// configFile is any non-kit object in file form.
type configFile interface {
	configKey() ConfigKey
	configFiles() map[string][]byte // repo path → rendered content
}

// configObject is one object in canonical form; Canon is canonFiles(Files),
// except a kit's, which is its tree listing (kitCanon).
type configObject struct {
	Key      ConfigKey
	Files    map[string][]byte
	KitFiles []ConfigKitFile // a kit written as a directory (kits/<n>/)
	Canon    []byte
}

func newConfigObject(f configFile) configObject {
	files := f.configFiles()
	return configObject{Key: f.configKey(), Files: files, Canon: canonFiles(files)}
}

// Digest is the hex sha256 of the canonical bytes.
func (o configObject) Digest() string {
	sum := sha256.Sum256(o.Canon)
	return hex.EncodeToString(sum[:])
}

// ---- destination ----

// DestinationFile is destinations/<name>.yml: the destination in either of
// its forms (destwire.go) — the flat single-route form or an endpoints: list.
type DestinationFile struct {
	Kind        string `yaml:"kind"`
	Version     int    `yaml:"version"`
	Destination `yaml:",inline"`
}

// destinationFileFlat / destinationFileList / destinationFileIn are the
// file's wire forms.
type destinationFileFlat struct {
	Kind    string          `yaml:"kind"`
	Version int             `yaml:"version"`
	Dest    destinationFlat `yaml:",inline"`
}

type destinationFileList struct {
	Kind    string          `yaml:"kind"`
	Version int             `yaml:"version"`
	Dest    destinationList `yaml:",inline"`
}

type destinationFileIn struct {
	Kind            string `yaml:"kind"`
	Version         int    `yaml:"version"`
	destinationWire `yaml:",inline"`
}

func (f DestinationFile) configKey() ConfigKey {
	return ConfigKey{ConfigKindDestination, f.Destination.Name}
}

func (f DestinationFile) configFiles() map[string][]byte {
	n := yamlNode(f)
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "name" { // the file name carries it
			n.Content = slices.Delete(n.Content, i, i+2)
			break
		}
	}
	return map[string][]byte{f.configKey().Path(): renderYAML(n)}
}

// MarshalYAML renders the destination in the form it encodes as.
func (f DestinationFile) MarshalYAML() (any, error) {
	switch w := f.Destination.wire().(type) {
	case destinationFlat:
		return destinationFileFlat{Kind: f.Kind, Version: f.Version, Dest: w}, nil
	default:
		return destinationFileList{Kind: f.Kind, Version: f.Version, Dest: w.(destinationList)}, nil
	}
}

// ParseDestinationFile parses destinations/<name>.yml.
func ParseDestinationFile(path, name string, data []byte) (DestinationFile, error) {
	var in destinationFileIn
	if err := decodeStrict(path, data, &in); err != nil {
		return DestinationFile{}, err
	}
	d, err := in.destination()
	if err != nil {
		return DestinationFile{}, fmt.Errorf("%s: %w", path, err)
	}
	f := DestinationFile{Kind: in.Kind, Version: in.Version, Destination: d}
	err = checkHeader(path, ConfigKindDestination, f.Kind, f.Version, name, &f.Destination.Name)
	f.Destination.normalize()
	return f, err
}

// ---- model spec ----

// ModelSpecFile is model-specs/<name>.yml. The spec's own version (the
// harness release) is written as harness-version, since version: is the
// file's.
type ModelSpecFile struct {
	Kind              string         `yaml:"kind"`
	Version           int            `yaml:"version"`
	Name              string         `yaml:"name,omitempty"`
	Type              HarnessType    `yaml:"type"`
	HarnessVersion    string         `yaml:"harness-version,omitempty"`
	VersionConstraint string         `yaml:"version-constraint,omitempty"`
	Principal         ModelPrincipal `yaml:"principal,omitempty"`
	Model             ModelChoice    `yaml:"model,omitempty"`
	Policy            ModelPolicy    `yaml:"policy,omitempty"`
	Note              string         `yaml:"note,omitempty"`
	Claude            *ClaudeSpec    `yaml:"claude,omitempty"`
	Assistant         string         `yaml:"assistant,omitempty"`
	OperatorNotes     string         `yaml:"operator-notes,omitempty"`
}

func (f ModelSpecFile) configKey() ConfigKey { return ConfigKey{ConfigKindModelSpec, f.Name} }

func (f ModelSpecFile) configFiles() map[string][]byte {
	out := f
	out.Name = ""
	return map[string][]byte{f.configKey().Path(): renderYAML(out)}
}

func (f ModelSpecFile) spec() ModelSpec {
	return ModelSpec{
		Name: f.Name, Type: f.Type, Version: f.HarnessVersion, VersionConstraint: f.VersionConstraint,
		Principal: f.Principal, Model: f.Model, Policy: f.Policy, Note: f.Note, Claude: f.Claude,
		Assistant: f.Assistant, OperatorNotes: f.OperatorNotes,
	}
}

func modelSpecFileOf(ms ModelSpec) ModelSpecFile {
	return ModelSpecFile{
		Kind: ConfigKindModelSpec, Version: ConfigFileVersion, Name: ms.Name, Type: ms.Type,
		HarnessVersion: ms.Version, VersionConstraint: ms.VersionConstraint,
		Principal: ms.Principal, Model: ms.Model, Policy: ms.Policy, Note: ms.Note, Claude: ms.Claude,
		Assistant: ms.Assistant, OperatorNotes: ms.OperatorNotes,
	}
}

// ParseModelSpecFile parses model-specs/<name>.yml.
func ParseModelSpecFile(path, name string, data []byte) (ModelSpecFile, error) {
	var f ModelSpecFile
	if err := decodeStrict(path, data, &f); err != nil {
		return f, err
	}
	err := checkHeader(path, ConfigKindModelSpec, f.Kind, f.Version, name, &f.Name)
	return f, err
}

// ---- assistant spec ----

// AssistantSpecFile is assistant-specs/<name>.yml: the spec's schema with
// the file header on top; the file name is its name.
type AssistantSpecFile struct {
	Kind          string                 `yaml:"kind"`
	Version       int                    `yaml:"version"`
	Name          string                 `yaml:"name,omitempty"`
	Model         assistantspec.Model    `yaml:"model"`
	Principal     AssistantPrincipal     `yaml:"principal"`
	Provider      string                 `yaml:"provider"`
	ProviderEnv   map[string]string      `yaml:"provider-env,omitempty"`
	Duties        assistantspec.Duties   `yaml:"duties"`
	Timeouts      assistantspec.Timeouts `yaml:"timeouts,omitempty"`
	Note          string                 `yaml:"note,omitempty"`
	OperatorNotes string                 `yaml:"operator-notes,omitempty"`
}

func (f AssistantSpecFile) configKey() ConfigKey { return ConfigKey{ConfigKindAssistantSpec, f.Name} }

func (f AssistantSpecFile) configFiles() map[string][]byte {
	out := f
	out.Name = ""
	return map[string][]byte{f.configKey().Path(): renderYAML(out)}
}

func (f AssistantSpecFile) spec() AssistantSpec {
	return AssistantSpec{
		Name: f.Name, Model: f.Model, Principal: f.Principal, Provider: f.Provider, ProviderEnv: maps.Clone(f.ProviderEnv),
		Duties: f.Duties, Timeouts: f.Timeouts, Note: f.Note, OperatorNotes: f.OperatorNotes,
	}
}

func assistantSpecFileOf(a AssistantSpec) AssistantSpecFile {
	return AssistantSpecFile{
		Kind: ConfigKindAssistantSpec, Version: ConfigFileVersion, Name: a.Name,
		Model: a.Model, Principal: a.Principal, Provider: a.Provider, ProviderEnv: maps.Clone(a.ProviderEnv),
		Duties: a.Duties, Timeouts: a.Timeouts, Note: a.Note, OperatorNotes: a.OperatorNotes,
	}
}

// ParseAssistantSpecFile parses assistant-specs/<name>.yml, strictly: an
// unknown key is refused.
func ParseAssistantSpecFile(path, name string, data []byte) (AssistantSpecFile, error) {
	var f AssistantSpecFile
	if err := decodeStrict(path, data, &f); err != nil {
		return f, err
	}
	err := checkHeader(path, ConfigKindAssistantSpec, f.Kind, f.Version, name, &f.Name)
	return f, err
}

// ---- user ----

// UserFile is users/<name>.yml: a user and the logins that resolve to it.
type UserFile struct {
	Kind    string   `yaml:"kind"`
	Version int      `yaml:"version"`
	Name    string   `yaml:"name,omitempty"`
	Logins  []string `yaml:"logins,omitempty"`
	// OperatorNotes is free markdown for operators only (as on every kind).
	OperatorNotes string `yaml:"operator-notes,omitempty"`
}

func (f UserFile) configKey() ConfigKey { return ConfigKey{ConfigKindUser, f.Name} }

func (f UserFile) configFiles() map[string][]byte {
	out := f
	out.Name = ""
	return map[string][]byte{f.configKey().Path(): renderYAML(out)}
}

// ParseUserFile parses users/<name>.yml.
func ParseUserFile(path, name string, data []byte) (UserFile, error) {
	var f UserFile
	if err := decodeStrict(path, data, &f); err != nil {
		return f, err
	}
	err := checkHeader(path, ConfigKindUser, f.Kind, f.Version, name, &f.Name)
	return f, err
}

// ---- connection ----

// ConnectionFile is connections/<name>.yml. The connection's service kind is
// service: (kind: is the file's); cred: and webhook-cred: (the tracker
// webhooks' signing secret) name credentials, never their values.
type ConnectionFile struct {
	Kind          string `yaml:"kind"`
	Version       int    `yaml:"version"`
	Name          string `yaml:"name,omitempty"`
	Service       string `yaml:"service"`
	Cred          string `yaml:"cred,omitempty"`
	WebhookCred   string `yaml:"webhook-cred,omitempty"`
	OperatorNotes string `yaml:"operator-notes,omitempty"`
}

func (f ConnectionFile) configKey() ConfigKey { return ConfigKey{ConfigKindConnection, f.Name} }

func (f ConnectionFile) configFiles() map[string][]byte {
	out := f
	out.Name = ""
	return map[string][]byte{f.configKey().Path(): renderYAML(out)}
}

// ParseConnectionFile parses connections/<name>.yml.
func ParseConnectionFile(path, name string, data []byte) (ConnectionFile, error) {
	var f ConnectionFile
	if err := decodeStrict(path, data, &f); err != nil {
		return f, err
	}
	err := checkHeader(path, ConfigKindConnection, f.Kind, f.Version, name, &f.Name)
	return f, err
}

// ---- project ----

// EscalationTierFile is one escalation tier.
type EscalationTierFile struct {
	Targets []string `yaml:"targets"`
	Timeout string   `yaml:"timeout,omitempty"`
}

// DeliveryFile is one delivery address of a member.
type DeliveryFile struct {
	Service string `yaml:"service"`
	Address string `yaml:"address"`
}

// MemberFile is a project member, by user name.
type MemberFile struct {
	User     string         `yaml:"user"`
	Delivery []DeliveryFile `yaml:"delivery,omitempty"`
}

// RoomBindingFile binds a room to a connection's external ref.
type RoomBindingFile struct {
	Connection string `yaml:"connection"`
	Ref        string `yaml:"ref"`
	Mode       string `yaml:"mode,omitempty"` // "" = both
}

// RoomFile is a project room.
type RoomFile struct {
	Key      string            `yaml:"key"`
	Label    string            `yaml:"label,omitempty"` // "" = the key
	Bindings []RoomBindingFile `yaml:"bindings,omitempty"`
}

// ProjectFile is projects/<name>/project.yml; Context is that project's
// context.md, loaded alongside it.
type ProjectFile struct {
	Kind                 string                          `yaml:"kind"`
	Version              int                             `yaml:"version"`
	Name                 string                          `yaml:"name,omitempty"`
	ChatService          string                          `yaml:"chat-service,omitempty"`
	AcceptSessionsFrom   []string                        `yaml:"accept-sessions-from,omitempty"`
	Escalation           []EscalationTierFile            `yaml:"escalation,omitempty"`
	EscalationByCategory map[string][]EscalationTierFile `yaml:"escalation-by-category,omitempty"`
	Resources            []sessionctx.Resource           `yaml:"resources,omitempty"`
	Members              []MemberFile                    `yaml:"members,omitempty"`
	Rooms                []RoomFile                      `yaml:"rooms,omitempty"`
	Requisitioner        *RequisitionerFile              `yaml:"requisitioner,omitempty"`
	Repos                []RepoFile                      `yaml:"repos,omitempty"`
	DocsSite             string                          `yaml:"docs-site,omitempty"`
	// TeamSite is the retired team-site key: Jam ignores it, and the plan
	// warns about it.
	TeamSite ignoredKey `yaml:"team-site,omitempty"`
	Books    *BooksFile `yaml:"books,omitempty"`
	Work     *WorkFile  `yaml:"work,omitempty"`
	// BooksImporters and BooksCopies say the file has the retired
	// books.importers and books.copies, kept apart from Books so a block
	// holding only them is no block.
	BooksImporters ignoredKey       `yaml:"-"`
	BooksCopies    ignoredKey       `yaml:"-"`
	OperatorNotes  string           `yaml:"operator-notes,omitempty"`
	Context        sessionctx.Layer `yaml:"-"`
}

// ignoredKey is a retired key, whatever its value holds: Present says the
// file has it (with a value other than null).
type ignoredKey struct{ Present bool }

func (k *ignoredKey) UnmarshalYAML(*yaml.Node) error {
	k.Present = true
	return nil
}

// IsZero omits the key on export.
func (ignoredKey) IsZero() bool { return true }

// hasTopKey reports whether data's top-level mapping has key, whatever its
// value.
func hasTopKey(data []byte, key string) bool {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return true
		}
	}
	return false
}

// hasNestedKey reports whether data's top-level mapping has a mapping at
// top with key, whatever its value.
func hasNestedKey(data []byte, top, key string) bool {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != top || m.Content[i+1].Kind != yaml.MappingNode {
			continue
		}
		v := m.Content[i+1]
		for j := 0; j+1 < len(v.Content); j += 2 {
			if v.Content[j].Value == key {
				return true
			}
		}
	}
	return false
}

// RepoFile is one of project.yml's repos: a GitHub repository, owner/name,
// its github connection by name, and optionally the github connection that
// publishes the public books' exports to the books-export branch (publish:).
type RepoFile struct {
	Repo       string `yaml:"repo"`
	Connection string `yaml:"connection"`
	Publish    string `yaml:"publish,omitempty"`
}

// normalizeRepos checks repos: each repo owner/name (trimmed) and listed
// once, each with a connection. The connection's kind is the plan's check.
func normalizeRepos(repos []RepoFile) error {
	seen := map[string]bool{}
	for i := range repos {
		r := &repos[i]
		r.Repo, r.Connection, r.Publish = strings.TrimSpace(r.Repo), strings.TrimSpace(r.Connection), strings.TrimSpace(r.Publish)
		if err := ticketkey.ValidRepo(r.Repo); err != nil {
			return fmt.Errorf("repos[%d].repo: %w", i, err)
		}
		if r.Connection == "" {
			return fmt.Errorf("repos[%d].connection is required", i)
		}
		k := strings.ToLower(r.Repo)
		if seen[k] {
			return fmt.Errorf("repos lists %s twice", r.Repo)
		}
		seen[k] = true
	}
	return nil
}

// WorkFile is project.yml's work (ProjectWork). That no other project's
// units have keys with its prefix is the plan's check (checkWork).
type WorkFile struct {
	KeyPrefix string `yaml:"key-prefix,omitempty"`
}

// BooksFile is project.yml's books (ProjectBooks): roles and users by
// name. That each names a role and a member of the project is the plan's
// check (checkBooks). Importers and Copies are retired keys: Jam ignores
// them, and the plan warns about them.
type BooksFile struct {
	Importers ignoredKey `yaml:"importers,omitempty"`
	Writers   []string   `yaml:"writers,omitempty"`
	Reviewer  string     `yaml:"reviewer,omitempty"`
	Approvers []string   `yaml:"approvers,omitempty"`
	Copies    ignoredKey `yaml:"copies,omitempty"`
}

// normalize checks b's syntax and returns it trimmed (normalizeBooks's
// rules); nil when it sets nothing, so a block with nothing is no block. The
// retired keys are ParseProjectFile's to report.
func (b *BooksFile) normalize() (*BooksFile, error) {
	var fe sessionctx.FieldErrors
	out := BooksFile{
		Writers:   normalizeBookNames("writers", b.Writers, &fe),
		Reviewer:  strings.TrimSpace(b.Reviewer),
		Approvers: normalizeBookNames("approvers", b.Approvers, &fe),
	}
	if err := BooksError(fe); err != nil {
		return nil, err
	}
	if out.Writers == nil && out.Reviewer == "" && out.Approvers == nil {
		return nil, nil
	}
	return &out, nil
}

// checkDocsSite refuses a docs-site that is not an http(s) base URL
// (isBaseURL).
func checkDocsSite(s string) error {
	if s != "" && !isBaseURL(s, "https", "http") {
		return errors.New("docs-site must be an http(s) base URL, such as https://docs.example.com/")
	}
	return nil
}

// isBaseURL reports whether s is an absolute URL of one of schemes with a
// host, a port (if any) in 1-65535, a path written escaped, and no user
// info, query (not even a bare "?") or fragment: one that fetches as written.
func isBaseURL(s string, schemes ...string) bool {
	u, err := url.Parse(s)
	if err != nil || !slices.Contains(schemes, u.Scheme) || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	// The path as written: everything after the authority.
	_, written, _ := strings.Cut(s, "://")
	if i := strings.IndexByte(written, '/'); i >= 0 {
		written = written[i:]
	} else {
		written = ""
	}
	return u.EscapedPath() == written
}

// RequisitionerFile is project.yml's requisitioner block
// (requisitioner-config.md): the project's Requisitioner, its connections
// by name. At most one of Linear, GitHub and GitLab is set: a block that
// sets none names no tracker (no Connection either), and is a project's
// whose units are Jam's own, which only a project with a work.key-prefix
// has (work-cutover.md). GitLabURL is a gitlab PullRequests connection's
// instance, on a block that names no tracker.
type RequisitionerFile struct {
	Role          string             `yaml:"role"`
	MaxConcurrent int                `yaml:"max-concurrent"`
	PollInterval  string             `yaml:"poll-interval,omitempty"`
	Connection    string             `yaml:"connection,omitempty"`
	PullRequests  string             `yaml:"pull-requests,omitempty"`
	GitLabURL     string             `yaml:"gitlab-url,omitempty"`
	Linear        *kit.LinearTracker `yaml:"linear,omitempty"`
	GitHub        *kit.GitHubTracker `yaml:"github,omitempty"`
	GitLab        *kit.GitLabTracker `yaml:"gitlab,omitempty"`
}

// NamesTracker reports whether the block names a tracker: a connection, or
// a linear, github or gitlab block.
func (r RequisitionerFile) NamesTracker() bool {
	return r.Connection != "" || r.Linear != nil || r.GitHub != nil || r.GitLab != nil
}

// normalize checks the block's own rules (the cross-object ones are the
// config plan's) and puts it in canonical form: the poll interval
// canonical, a GitHub repo and a GitLab project and url trimmed.
func (r *RequisitionerFile) normalize() error {
	if r.Role == "" {
		return errors.New("requisitioner.role is required")
	}
	if r.MaxConcurrent <= 0 {
		return errors.New("requisitioner.max-concurrent must be > 0")
	}
	if r.PollInterval != "" {
		d, err := parseConfigDuration("requisitioner.poll-interval", r.PollInterval)
		if err != nil {
			return err
		}
		if d <= 0 {
			return errors.New("requisitioner.poll-interval must be > 0")
		}
		r.PollInterval = formatConfigDuration(d)
	}
	r.GitLabURL = strings.TrimSpace(r.GitLabURL)
	switch n := btoi(r.Linear != nil) + btoi(r.GitHub != nil) + btoi(r.GitLab != nil); {
	case n > 1:
		return errors.New("requisitioner: set exactly one of linear, github or gitlab")
	case n == 0 && r.Connection != "":
		return errors.New("requisitioner.connection is a tracker's connection: set its linear, github or gitlab block, or remove it")
	case n == 0:
		return kit.CheckGitLabURL("requisitioner.gitlab-url", r.GitLabURL)
	case r.Connection == "":
		return errors.New("requisitioner.connection is required")
	case r.GitLabURL != "":
		return errors.New("requisitioner.gitlab-url is for a block that names no tracker; a GitLab tracker sets gitlab.url")
	}
	if l := r.Linear; l != nil {
		l.Team = strings.TrimSpace(l.Team)
		if l.Team == "" {
			return errors.New("requisitioner.linear.team is required")
		}
		if l.PollInterval != "" {
			return errors.New("requisitioner.linear.poll-interval is not read; set requisitioner.poll-interval")
		}
		if l.Secrets != nil {
			return errors.New("requisitioner.linear.secrets is not read; remove it (the token is the connection's cred)")
		}
	}
	if g := r.GitHub; g != nil {
		g.Repo = strings.TrimSpace(g.Repo)
		if err := ticketkey.ValidRepo(g.Repo); err != nil {
			return fmt.Errorf("requisitioner.github.repo: %w", err)
		}
		for _, s := range []struct{ name, label string }{
			{"ready", g.States.Ready}, {"in-progress", g.States.InProgress}, {"in-review", g.States.InReview},
			{"needs-input", g.States.NeedsInput}, {"blocked", g.States.Blocked},
		} { // done = the issue is closed: no label
			if strings.TrimSpace(s.label) == "" {
				return fmt.Errorf("requisitioner.github.states.%s is required", s.name)
			}
		}
		if g.PollInterval != "" {
			return errors.New("requisitioner.github.poll-interval is not read; set requisitioner.poll-interval")
		}
		if g.Secrets != nil {
			return errors.New("requisitioner.github.secrets is not read; remove it (the token is the connection's cred)")
		}
	}
	if g := r.GitLab; g != nil {
		g.URL, g.Project = strings.TrimSpace(g.URL), strings.TrimSpace(g.Project)
		if err := g.Check("requisitioner.gitlab"); err != nil {
			return err
		}
	}
	return nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (f ProjectFile) configKey() ConfigKey { return ConfigKey{ConfigKindProject, f.Name} }

func (f ProjectFile) configFiles() map[string][]byte {
	out := f
	out.Name = ""
	files := map[string][]byte{f.configKey().Path(): renderYAML(out)}
	if !f.Context.Empty() {
		files["projects/"+f.Name+"/context.md"] = RenderContextMarkdown(f.Context)
	}
	return files
}

func normalizeTiers(field string, tiers []EscalationTierFile) error {
	for i := range tiers {
		d, err := parseConfigDuration(fmt.Sprintf("%s[%d].timeout", field, i), tiers[i].Timeout)
		if err != nil {
			return err
		}
		tiers[i].Timeout = formatConfigDuration(d)
	}
	return nil
}

// normalize puts the file in canonical form: members, rooms and each room's
// bindings sorted, a room label equal to its key and a binding mode of both
// dropped, durations canonical.
func (f *ProjectFile) normalize() error {
	slices.SortStableFunc(f.Members, func(a, b MemberFile) int { return strings.Compare(a.User, b.User) })
	slices.SortStableFunc(f.Rooms, func(a, b RoomFile) int { return strings.Compare(a.Key, b.Key) })
	for i := range f.Rooms {
		slices.SortStableFunc(f.Rooms[i].Bindings, func(a, b RoomBindingFile) int {
			return cmp.Or(strings.Compare(a.Connection, b.Connection), strings.Compare(a.Ref, b.Ref))
		})
		if f.Rooms[i].Label == f.Rooms[i].Key {
			f.Rooms[i].Label = ""
		}
		for j := range f.Rooms[i].Bindings {
			if f.Rooms[i].Bindings[j].Mode == "both" {
				f.Rooms[i].Bindings[j].Mode = ""
			}
		}
	}
	if err := normalizeTiers("escalation", f.Escalation); err != nil {
		return err
	}
	for _, c := range slices.Sorted(maps.Keys(f.EscalationByCategory)) {
		if err := normalizeTiers("escalation-by-category."+c, f.EscalationByCategory[c]); err != nil {
			return err
		}
	}
	if err := normalizeRepos(f.Repos); err != nil {
		return err
	}
	from, err := normalizeAcceptSessionsFrom(f.AcceptSessionsFrom)
	if err != nil {
		return err
	}
	f.AcceptSessionsFrom = from
	f.DocsSite = strings.TrimSpace(f.DocsSite)
	if err := checkDocsSite(f.DocsSite); err != nil {
		return err
	}
	if f.Books != nil {
		b, err := f.Books.normalize()
		if err != nil {
			return err
		}
		f.Books = b
	}
	if f.Work != nil {
		prefix, err := normalizeKeyPrefix(f.Work.KeyPrefix)
		if err != nil {
			return err
		}
		f.Work = nil // a block with no prefix is no block
		if prefix != "" {
			f.Work = &WorkFile{KeyPrefix: prefix}
		}
	}
	if f.Requisitioner != nil {
		if err := f.Requisitioner.normalize(); err != nil {
			return err
		}
		if !f.Requisitioner.NamesTracker() && f.Work == nil {
			return errors.New("requisitioner: set one of linear, github or gitlab; a block that names no tracker is a project's whose units are Jam's own, which needs work.key-prefix (work-cutover.md)")
		}
	}
	return nil
}

// ParseProjectFile parses projects/<name>/project.yml (normalized). Its
// context.md is the loader's to attach.
func ParseProjectFile(path, name string, data []byte) (ProjectFile, error) {
	var f ProjectFile
	if err := decodeStrict(path, data, &f); err != nil {
		return f, err
	}
	if err := checkHeader(path, ConfigKindProject, f.Kind, f.Version, name, &f.Name); err != nil {
		return f, err
	}
	// yaml.v3 doesn't call UnmarshalYAML for a null value (team-site:, null,
	// ~), so the key's presence is read from the document itself.
	if !f.TeamSite.Present && hasTopKey(data, "team-site") {
		f.TeamSite.Present = true
	}
	// The same for books' retired keys.
	if f.Books != nil {
		f.BooksImporters.Present = f.Books.Importers.Present || hasNestedKey(data, "books", "importers")
		f.BooksCopies.Present = f.Books.Copies.Present || hasNestedKey(data, "books", "copies")
	}
	if err := f.normalize(); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// ---- role ----

// RoleScopeFile is a role's scope.
type RoleScopeFile struct {
	Destinations []string          `yaml:"destinations,omitempty"`
	Credentials  map[string]string `yaml:"credentials,omitempty"`
	Addressing   []string          `yaml:"addressing,omitempty"`
	TTL          string            `yaml:"ttl,omitempty"`
	Egress       *[]string         `yaml:"egress,omitempty"` // nil = the kit's default list
	Rooms        []RoleRoomFile    `yaml:"rooms,omitempty"`
	Observe      string            `yaml:"observe,omitempty"` // "" = none; else all
}

// RoleRoomFile is one room of a role's scope.rooms.
type RoleRoomFile struct {
	Name string `yaml:"name"`
	Wake string `yaml:"wake,omitempty"` // "" = named
}

// StandingFile is one standing session.
type StandingFile struct {
	Name   string `yaml:"name"`
	Prompt string `yaml:"prompt,omitempty"`
}

// AllocationFile is a role's allocation policy.
type AllocationFile struct {
	MaxEphemeral        int            `yaml:"max-ephemeral,omitempty"`
	MaxPersonal         int            `yaml:"max-personal,omitempty"`
	MaxPersonalPerOwner int            `yaml:"max-personal-per-owner,omitempty"`
	IdleAfter           string         `yaml:"idle-after,omitempty"`
	NagEvery            string         `yaml:"nag-every,omitempty"`
	ReclaimAfter        string         `yaml:"reclaim-after,omitempty"`
	Standing            []StandingFile `yaml:"standing,omitempty"`
}

// TurnEndFile is a role's turn-end policy.
type TurnEndFile struct {
	IdleTimeout string `yaml:"idle-timeout,omitempty"`
	OnIdle      string `yaml:"on-idle,omitempty"`
	TimeZone    string `yaml:"time-zone,omitempty"`
}

// CollaborateFile is a role's collaboration policy.
type CollaborateFile struct {
	Preview string `yaml:"preview,omitempty"`
	SSH     string `yaml:"ssh,omitempty"`
}

// PlacementFile is a role's placement (PlacementPolicy).
type PlacementFile struct {
	Strategy string   `yaml:"strategy,omitempty"`
	Managers []string `yaml:"managers,omitempty"`
}

// CacheFile is a role's prompt-cache profile (CachePolicy).
type CacheFile struct {
	TTL       string `yaml:"ttl,omitempty"`
	KeepWarm  string `yaml:"keep-warm,omitempty"`
	Threshold Tokens `yaml:"threshold,omitempty"`
}

// Tokens is a token count in a config file: a whole number, never a
// fraction (which plain int decoding would truncate).
type Tokens int

// UnmarshalYAML refuses anything but a YAML integer.
func (t *Tokens) UnmarshalYAML(n *yaml.Node) error {
	var v int
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" || n.Decode(&v) != nil {
		return errors.New("cache.threshold must be a whole number of tokens")
	}
	*t = Tokens(v)
	return nil
}

// ContextFile is a role's inline session-context layer.
type ContextFile struct {
	Core   string            `yaml:"core,omitempty"`
	Leaves []sessionctx.Leaf `yaml:"leaves,omitempty"`
}

// RoleFile is projects/<project>/roles/<name>.yml. Project is the directory's,
// not a file key.
type RoleFile struct {
	Kind        string          `yaml:"kind"`
	Version     int             `yaml:"version"`
	Name        string          `yaml:"name,omitempty"`
	Project     string          `yaml:"-"`
	Scope       RoleScopeFile   `yaml:"scope,omitempty"`
	Kit         string          `yaml:"kit,omitempty"`
	ModelSpec   string          `yaml:"model-spec,omitempty"`
	Allocation  AllocationFile  `yaml:"allocation,omitempty"`
	TurnEnd     TurnEndFile     `yaml:"turn-end,omitempty"`
	Collaborate CollaborateFile `yaml:"collaborate,omitempty"`
	Cache       CacheFile       `yaml:"cache,omitempty"`
	Placement   PlacementFile   `yaml:"placement,omitempty"`
	Context     *ContextFile    `yaml:"context,omitempty"`
	// OperatorNotes is for operators only; context: is what sessions read.
	OperatorNotes string `yaml:"operator-notes,omitempty"`
}

func (f RoleFile) configKey() ConfigKey {
	return ConfigKey{ConfigKindRole, f.Project + "/" + f.Name}
}

func (f RoleFile) configFiles() map[string][]byte {
	out := f
	out.Name = ""
	return map[string][]byte{f.configKey().Path(): renderYAML(out)}
}

func negCheck(field string, n int) error {
	if n < 0 {
		return fmt.Errorf("allocation.%s must be >= 0", field)
	}
	return nil
}

// role converts the file to a Role: durations parsed, negatives refused,
// egress normalized. Its errors carry no path.
func (f RoleFile) role() (Role, error) {
	r := Role{Name: f.Name, Kit: f.Kit, ModelSpec: f.ModelSpec, OperatorNotes: f.OperatorNotes}
	r.Scope = Scope{
		Destinations: slices.Clone(f.Scope.Destinations), Credentials: maps.Clone(f.Scope.Credentials),
		Addressing: slices.Clone(f.Scope.Addressing),
	}
	if o := f.Scope.Observe; o != "" && o != ObserveAll {
		return r, fmt.Errorf("scope.observe: must be %s, not %q", ObserveAll, o)
	}
	r.Scope.Observe = f.Scope.Observe
	var err error
	if r.Scope.TTL, err = parseConfigDuration("scope.ttl", f.Scope.TTL); err != nil {
		return r, err
	}
	if f.Scope.Egress != nil {
		d, err := NormalizeEgress(*f.Scope.Egress)
		if err != nil {
			return r, fmt.Errorf("scope.egress: %w", err)
		}
		r.Scope.Egress = &EgressPolicy{Domains: d}
	}
	if r.Scope.Rooms, err = roleRooms(f.Scope.Rooms); err != nil {
		return r, fmt.Errorf("scope.rooms: %w", err)
	}
	a := f.Allocation
	for _, c := range []struct {
		k string
		n int
	}{{"max-ephemeral", a.MaxEphemeral}, {"max-personal", a.MaxPersonal}, {"max-personal-per-owner", a.MaxPersonalPerOwner}} {
		if err := negCheck(c.k, c.n); err != nil {
			return r, err
		}
	}
	r.Allocation = RoleAllocation{MaxEphemeral: a.MaxEphemeral, MaxPersonal: a.MaxPersonal, MaxPersonalPerOwner: a.MaxPersonalPerOwner}
	if r.Allocation.IdleAfter, err = parseConfigDuration("allocation.idle-after", a.IdleAfter); err != nil {
		return r, err
	}
	if r.Allocation.NagEvery, err = parseConfigDuration("allocation.nag-every", a.NagEvery); err != nil {
		return r, err
	}
	if r.Allocation.ReclaimAfter, err = parseConfigDuration("allocation.reclaim-after", a.ReclaimAfter); err != nil {
		return r, err
	}
	for _, s := range a.Standing {
		r.Allocation.Standing = append(r.Allocation.Standing, StandingSession{Name: s.Name, Prompt: s.Prompt})
	}
	t := TurnEndPolicy{OnIdle: f.TurnEnd.OnIdle, TimeZone: f.TurnEnd.TimeZone}
	if t.IdleTimeout, err = parseConfigDuration("turn-end.idle-timeout", f.TurnEnd.IdleTimeout); err != nil {
		return r, err
	}
	r.TurnEnd = t
	r.Collaborate = CollaboratePolicy{Preview: f.Collaborate.Preview, SSH: f.Collaborate.SSH}
	if r.Cache.TTL, err = parseConfigDuration("cache.ttl", f.Cache.TTL); err != nil {
		return r, err
	}
	if r.Cache.KeepWarm, err = parseConfigDuration("cache.keep-warm", f.Cache.KeepWarm); err != nil {
		return r, err
	}
	r.Cache.Threshold = int(f.Cache.Threshold)
	// Names are trimmed, as the admin UI's placement edit trims them.
	r.Placement = PlacementPolicy{Strategy: f.Placement.Strategy}
	for _, m := range f.Placement.Managers {
		r.Placement.Managers = append(r.Placement.Managers, strings.TrimSpace(m))
	}
	r.Placement = r.Placement.Canonical()
	if err := r.Placement.Validate(); err != nil {
		return r, err
	}
	if f.Context != nil {
		r.Context = sessionctx.Layer{Core: f.Context.Core, Leaves: slices.Clone(f.Context.Leaves)}
	}
	return r, nil
}

// roleRooms reads scope.rooms: each room named once, wake named (the
// default) or all. That each is a room of the project is the planner's check.
func roleRooms(files []RoleRoomFile) ([]RoomMembership, error) {
	var out []RoomMembership
	for _, rf := range files {
		if rf.Name == "" {
			return nil, errors.New("a room needs a name")
		}
		if slices.ContainsFunc(out, func(m RoomMembership) bool { return m.Name == rf.Name }) {
			return nil, fmt.Errorf("%s is listed twice", rf.Name)
		}
		w := WakeMode(cmp.Or(rf.Wake, string(WakeNamed)))
		if w != WakeNamed && w != WakeAll {
			return nil, fmt.Errorf("%s: wake must be named or all, not %q", rf.Name, rf.Wake)
		}
		out = append(out, RoomMembership{Name: rf.Name, Wake: w})
	}
	return out, nil
}

// roleFileOf is a role in canonical file form. userName resolves a user id in
// an addressing entry to the user's name; unresolved entries stay verbatim.
func roleFileOf(project, name string, r Role, userName func(ident.ID) (string, bool)) RoleFile {
	f := RoleFile{
		Kind: ConfigKindRole, Version: ConfigFileVersion, Name: name, Project: project, Kit: r.Kit, ModelSpec: r.ModelSpec,
		OperatorNotes: r.OperatorNotes,
	}
	f.Scope = RoleScopeFile{
		Destinations: slices.Clone(r.Scope.Destinations), Credentials: maps.Clone(r.Scope.Credentials),
		TTL: formatConfigDuration(r.Scope.TTL), Observe: r.Scope.Observe,
	}
	for _, a := range r.Scope.Addressing {
		if rest, ok := strings.CutPrefix(a, "user:"); ok {
			if id, err := ident.Parse(rest); err == nil && id.Kind() == ident.User {
				if n, ok := userName(id); ok {
					a = "user:" + n
				}
			}
		}
		f.Scope.Addressing = append(f.Scope.Addressing, a)
	}
	if r.Scope.Egress != nil {
		d := slices.Clone(r.Scope.Egress.Domains)
		if d == nil {
			d = []string{}
		}
		f.Scope.Egress = &d
	}
	for _, m := range r.Scope.Rooms {
		rf := RoleRoomFile{Name: m.Name}
		if m.Wake != WakeNamed {
			rf.Wake = string(m.Wake)
		}
		f.Scope.Rooms = append(f.Scope.Rooms, rf)
	}
	a := r.Allocation
	f.Allocation = AllocationFile{
		MaxEphemeral: a.MaxEphemeral, MaxPersonal: a.MaxPersonal, MaxPersonalPerOwner: a.MaxPersonalPerOwner,
		IdleAfter: formatConfigDuration(a.IdleAfter), NagEvery: formatConfigDuration(a.NagEvery),
		ReclaimAfter: formatConfigDuration(a.ReclaimAfter),
	}
	for _, s := range a.Standing {
		f.Allocation.Standing = append(f.Allocation.Standing, StandingFile{Name: s.Name, Prompt: s.Prompt})
	}
	f.TurnEnd = TurnEndFile{IdleTimeout: formatConfigDuration(r.TurnEnd.IdleTimeout), OnIdle: r.TurnEnd.OnIdle, TimeZone: r.TurnEnd.TimeZone}
	f.Collaborate = CollaborateFile{Preview: r.Collaborate.Preview, SSH: r.Collaborate.SSH}
	f.Cache = CacheFile{TTL: formatConfigDuration(r.Cache.TTL), KeepWarm: formatConfigDuration(r.Cache.KeepWarm), Threshold: Tokens(r.Cache.Threshold)}
	p := r.Placement.Canonical()
	f.Placement = PlacementFile{Strategy: p.Strategy, Managers: p.Managers}
	if !r.Context.Empty() {
		f.Context = &ContextFile{Core: r.Context.Core, Leaves: slices.Clone(r.Context.Leaves)}
	}
	return f
}

var rolePathRE = regexp.MustCompile(`(?:^|/)projects/([^/]+)/roles/[^/]+$`)

// ParseRoleFile parses projects/<project>/roles/<name>.yml (normalized). The
// project is read from the path.
func ParseRoleFile(path, name string, data []byte) (RoleFile, error) {
	var f RoleFile
	if err := decodeStrict(path, data, &f); err != nil {
		return f, err
	}
	if err := checkHeader(path, ConfigKindRole, f.Kind, f.Version, name, &f.Name); err != nil {
		return f, err
	}
	if m := rolePathRE.FindStringSubmatch(path); m != nil {
		f.Project = m[1]
	}
	r, err := f.role()
	if err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	return roleFileOf(f.Project, name, r, func(ident.ID) (string, bool) { return "", false }), nil
}

// ---- Jam context and context.md ----

// JamContextFile is the Jam-wide context.md.
type JamContextFile struct{ Layer sessionctx.Layer }

func (f JamContextFile) configKey() ConfigKey { return ConfigKey{ConfigKindJamContext, "jam"} }

func (f JamContextFile) configFiles() map[string][]byte {
	if f.Layer.Empty() {
		return map[string][]byte{}
	}
	return map[string][]byte{"context.md": RenderContextMarkdown(f.Layer)}
}

// jamNotesKey is the operator-notes key of jam.yml: the Jam's own notes,
// applied like any config object (ConfigKindJamNotes), never a serve setting.
const jamNotesKey = "operator-notes"

// jamNotesObject is the Jam's operator notes as a config object. It has no
// files of its own: jam.yml is the serve config's (ExportConfigTree writes the
// notes into it).
func jamNotesObject(notes string) configObject {
	return configObject{Key: ConfigKey{ConfigKindJamNotes, "jam"}, Canon: renderYAML(map[string]string{jamNotesKey: notes})}
}

type contextFront struct {
	Leaves []sessionctx.Leaf `yaml:"leaves"`
}

// ParseContextMarkdown reads a context.md: optional YAML front matter holding
// the leaves, then the core as the body.
func ParseContextMarkdown(path string, data []byte) (sessionctx.Layer, error) {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	var l sessionctx.Layer
	body := s
	if rest, ok := strings.CutPrefix(s, "---\n"); ok {
		var fm string
		switch {
		case strings.HasPrefix(rest, "---\n"):
			body = rest[4:]
		case rest == "---":
			body = ""
		default:
			i := strings.Index(rest, "\n---\n")
			switch {
			case i >= 0:
				fm, body = rest[:i+1], rest[i+5:]
			case strings.HasSuffix(rest, "\n---"):
				fm, body = rest[:len(rest)-3], ""
			default:
				return l, fmt.Errorf("%s: front matter is not closed with ---", path)
			}
		}
		if strings.TrimSpace(fm) != "" {
			var front contextFront
			if err := decodeStrict(path, []byte(fm), &front); err != nil {
				return l, err
			}
			l.Leaves = front.Leaves
		}
	}
	l.Core = strings.TrimRight(body, "\n")
	return l, nil
}

// RenderContextMarkdown is ParseContextMarkdown's inverse.
// A core that opens with --- and has no leaves gets empty front matter, so
// it is not read back as front matter.
func RenderContextMarkdown(l sessionctx.Layer) []byte {
	var b bytes.Buffer
	core := strings.TrimRight(strings.ReplaceAll(l.Core, "\r\n", "\n"), "\n") // CRLF folds as ParseContextMarkdown folds it
	switch {
	case len(l.Leaves) > 0:
		b.WriteString("---\n")
		b.Write(renderYAML(contextFront{Leaves: l.Leaves}))
		b.WriteString("---\n")
	case strings.HasPrefix(core, "---"):
		b.WriteString("---\n---\n")
	}
	if strings.TrimSpace(core) != "" {
		b.WriteString(core + "\n")
	}
	return b.Bytes()
}

// ConfigKindKitSource is the file kind of kits/<name>.source.yml; the object
// it names is a kit (ConfigKindKit).
const ConfigKindKitSource = "kit-source"

// KitSourceFile is kits/<name>.source.yml: a kit kept in its own git repo,
// fetched and tracked by the config apply.
type KitSourceFile struct {
	Kind    string `yaml:"kind"`
	Version int    `yaml:"version"`
	Name    string `yaml:"name,omitempty"`
	Git     string `yaml:"git"`
}

// ParseKitSourceFile parses kits/<name>.source.yml and its git: source. A
// bad source is refused with gitsource.Parse's fixed text, never the value.
func ParseKitSourceFile(path, name string, data []byte) (KitSourceFile, gitsource.Source, error) {
	var f KitSourceFile
	if err := decodeStrict(path, data, &f); err != nil {
		return f, gitsource.Source{}, err
	}
	if err := checkHeader(path, ConfigKindKitSource, f.Kind, f.Version, name, &f.Name); err != nil {
		return f, gitsource.Source{}, err
	}
	if f.Git == "" {
		return f, gitsource.Source{}, fmt.Errorf("%s: git is required (<repo>[//<dir>]@<ref>)", path)
	}
	src, err := gitsource.Parse(f.Git)
	if err != nil {
		return f, gitsource.Source{}, fmt.Errorf("%s: git: %s", path, err)
	}
	return f, src, nil
}

// sourceKitPath is the repo file of a kit kept by reference.
func sourceKitPath(name string) string { return "kits/" + name + ".source.yml" }

// renderKitSourceFile renders a tracked kit's reference (its commit is Jam's,
// not the repo's).
func renderKitSourceFile(src KitSource) []byte {
	return renderYAML(KitSourceFile{Kind: ConfigKindKitSource, Version: ConfigFileVersion,
		Git: gitsource.Source{Repo: src.Repo, Dir: src.Dir, Ref: src.Ref}.String()})
}
