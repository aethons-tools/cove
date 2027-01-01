// Package secretstore supplies credential values by name from an ordered list
// of secret stores (the serve config's secret-stores:). A kind of store
// implements Store, and Writer too when it can be writable; it registers its
// constructor with Register. Chain asks the stores in order.
//
// Values stay in memory: this package never puts one in an error or a report.
// A store's error may still quote text from its source, such as Secret
// Manager's message, that this package can't vouch for. So that text goes to
// the log only: a refusal names the store that failed (StoreError) and says it
// failed, and never copies its error text.
package secretstore

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/usersecret"
)

// Secret is one credential value and the version it came from.
type Secret struct {
	Value   []byte
	Version string    // the store's version, such as a gcp version number
	Updated time.Time // when that version was made, or the file changed
}

// Store supplies credential values by name.
type Store interface {
	Name() string
	Kind() string
	// Lookup returns ok false, and no error, when the store doesn't have name.
	Lookup(ctx context.Context, name string) (s Secret, ok bool, err error)
}

// Writer is a Store the console may add versions to.
type Writer interface {
	Store
	// Put adds a version, creating the secret if it doesn't exist.
	Put(ctx context.Context, name string, value []byte) (version string, err error)
}

// Watcher is a Store that checks its source again in the background until ctx
// is done. Serve runs it for each store that implements it.
type Watcher interface {
	Store
	Watch(ctx context.Context)
}

// Prober is a Store that can say whether it has a name without reading or
// keeping its value. The config plan asks it instead of Lookup.
type Prober interface {
	Store
	// Exists returns false, and no error, when the store doesn't have name.
	Exists(ctx context.Context, name string) (bool, error)
}

// Deps are what a store needs from serve.
type Deps struct {
	// Runner runs a file store's command: sources. Nil means runner.OS{}.
	Runner runner.Runner
	// Mint returns the expander for a file's mint: sources, bound to that
	// file's global: library. Nil makes a mint: source fail.
	Mint func(globals map[string]usersecret.Source) usersecret.MintExpander
	// Report receives a store's load or read error, and nil once the store
	// loads or reads again, so serve can raise and clear secret-store:<store>.
	// The error is the store's own, as the package comment says. Nil drops
	// reports.
	Report func(store string, err error)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Getenv reads the environment for default paths. Nil means os.Getenv.
	Getenv func(string) string
}

func (d Deps) runner() runner.Runner {
	if d.Runner == nil {
		return runner.OS{}
	}
	return d.Runner
}

func (d Deps) now() time.Time {
	if d.Now == nil {
		return time.Now()
	}
	return d.Now()
}

func (d Deps) report(store string, err error) {
	if d.Report != nil {
		d.Report(store, err)
	}
}

// StoreError is a store's failure to answer for a credential. Error() is for
// the log only: it quotes the store's error text. User-facing text, such as a
// refusal, names only Store and never uses Error().
type StoreError struct {
	Store      string // the store's name
	Credential string
	Err        error
}

func (e *StoreError) Error() string {
	return fmt.Sprintf("secret store %q: credential %q: %v", e.Store, e.Credential, e.Err)
}

func (e *StoreError) Unwrap() error { return e.Err }

// Factory builds a store of one kind from a validated Config.
type Factory func(Config, Deps) (Store, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]Factory{}
)

// Register makes a kind of store available to New. Each kind registers itself
// once, from its own file's init; registering a kind twice, or a nil Factory,
// panics.
func Register(kind string, f Factory) {
	if f == nil {
		panic(fmt.Sprintf("secretstore: kind %q registered with a nil Factory", kind))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := registry[kind]; dup {
		panic(fmt.Sprintf("secretstore: kind %q registered twice", kind))
	}
	registry[kind] = f
}

// Kinds returns the registered kinds, sorted.
func Kinds() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	ks := make([]string, 0, len(registry))
	for k := range registry {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// New validates c and builds its store with the kind's Factory.
func New(c Config, d Deps) (Store, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	registryMu.RLock()
	f, ok := registry[c.Kind]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("secret store %q: kind %q is not available in this build", c.Name, c.Kind)
	}
	s, err := f(c, d)
	if err != nil {
		return nil, fmt.Errorf("secret store %q: %w", c.Name, err)
	}
	return s, nil
}

// Open validates the list and builds a Chain of its stores, in list order.
func Open(cs []Config, d Deps) (Chain, error) {
	if err := ValidateList(cs); err != nil {
		return nil, err
	}
	chain := make(Chain, 0, len(cs))
	for _, c := range cs {
		s, err := New(c, d)
		if err != nil {
			return nil, err
		}
		chain = append(chain, s)
	}
	return chain, nil
}
