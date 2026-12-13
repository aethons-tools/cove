package secretstore

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// The kinds the serve config accepts. A kind is usable only once registered.
const (
	KindFile = "file"
	KindGCP  = "gcp"
)

// The bounds and default of a gcp store's refresh.
const (
	MinRefresh     = time.Minute
	MaxRefresh     = time.Hour
	DefaultRefresh = 5 * time.Minute
)

var (
	storeNameRE = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	prefixRE    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Config is one entry of the serve config's secret-stores: list.
type Config struct {
	Name     string `yaml:"name"`
	Kind     string `yaml:"kind"`
	Path     string `yaml:"path,omitempty"`     // file
	Project  string `yaml:"project,omitempty"`  // gcp
	Prefix   string `yaml:"prefix,omitempty"`   // gcp
	Cred     string `yaml:"cred,omitempty"`     // gcp
	Writable bool   `yaml:"writable,omitempty"` // gcp
	Refresh  string `yaml:"refresh,omitempty"`  // gcp: a Go duration
}

// Validate checks the entry's keys against its kind.
func (c Config) Validate() error {
	if c.Name == "" {
		return fmt.Errorf("secret store: name is required")
	}
	if !storeNameRE.MatchString(c.Name) {
		return fmt.Errorf("secret store %q: name must be 1 to 32 lowercase letters, digits and -", c.Name)
	}
	where := fmt.Sprintf("secret store %q", c.Name)
	switch c.Kind {
	case "":
		return fmt.Errorf("%s: kind is required", where)
	case KindFile:
		for _, k := range []struct {
			key string
			set bool
		}{
			{"project", c.Project != ""}, {"prefix", c.Prefix != ""}, {"cred", c.Cred != ""},
			{"writable", c.Writable}, {"refresh", c.Refresh != ""},
		} {
			if k.set {
				return fmt.Errorf("%s: %s applies only to a gcp store", where, k.key)
			}
		}
	case KindGCP:
		if c.Path != "" {
			return fmt.Errorf("%s: path applies only to a file store", where)
		}
		if c.Project == "" {
			return fmt.Errorf("%s: project is required", where)
		}
		if !prefixRE.MatchString(c.Prefix) {
			return fmt.Errorf("%s: prefix must be 1 to 64 letters, digits, - and _", where)
		}
		if _, err := c.RefreshInterval(); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	default:
		return fmt.Errorf("%s: unknown kind %q (want %s or %s)", where, c.Kind, KindFile, KindGCP)
	}
	return nil
}

// RefreshInterval is a gcp store's refresh, DefaultRefresh when unset.
func (c Config) RefreshInterval() (time.Duration, error) {
	if c.Refresh == "" {
		return DefaultRefresh, nil
	}
	d, err := time.ParseDuration(c.Refresh)
	if err != nil {
		return 0, fmt.Errorf("refresh %q: not a duration", c.Refresh)
	}
	if d < MinRefresh || d > MaxRefresh {
		return 0, fmt.Errorf("refresh %q: must be from %s to %s", c.Refresh, "1m", "1h")
	}
	return d, nil
}

// FilePath is a file store's path: Path, else
// ${XDG_CONFIG_HOME:-~/.config}/jam/credentials.yml. getenv nil means os.Getenv.
func (c Config) FilePath(getenv func(string) string) string {
	if c.Path != "" {
		return c.Path
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	home := getenv("XDG_CONFIG_HOME")
	if home == "" {
		home = filepath.Join(getenv("HOME"), ".config")
	}
	return filepath.Join(home, "jam", "credentials.yml")
}

// ValidateList checks each entry and that the names are unique.
func ValidateList(cs []Config) error {
	seen := make(map[string]bool, len(cs))
	for i, c := range cs {
		if err := c.Validate(); err != nil {
			return fmt.Errorf("secret-stores[%d]: %w", i, err)
		}
		if seen[c.Name] {
			return fmt.Errorf("secret-stores[%d]: secret store %q: name is used twice", i, c.Name)
		}
		seen[c.Name] = true
	}
	return nil
}
