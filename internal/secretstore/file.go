package secretstore

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/usersecret"
	"gopkg.in/yaml.v3"
)

// FileCheckInterval is how often a file store checks its file's modification
// time and size.
const FileCheckInterval = 10 * time.Second

func init() { Register(KindFile, newFile) }

// File is the file kind: the credentials file (usersecret.LoadFlat). It loads
// the file again when its modification time or size changes, and keeps the last
// contents that loaded when a load fails.
type File struct {
	name     string
	path     string
	deps     Deps
	interval time.Duration // between checks; FileCheckInterval

	mu        sync.Mutex
	st        usersecret.Store
	loaded    time.Time // the modification time of the contents in st
	seen      fileStamp // the file as last checked, loaded or not
	lastCheck time.Time
	failErr   string // the failure last reported; "" when not failing

	// A report waits in queued until the goroutine in reporting delivers it
	// with mu released, so Deps.Report may call back into the store.
	queued    bool
	queuedErr error
	reporting bool
}

var _ Watcher = (*File)(nil)

// fileStamp is what a check compares: a change to either field means a reload.
type fileStamp struct {
	exists bool
	mod    time.Time
	size   int64
}

func newFile(c Config, d Deps) (Store, error) {
	f := &File{name: c.Name, path: c.FilePath(d.Getenv), deps: d, interval: FileCheckInterval}
	stamp, err := f.statFile()
	if err != nil {
		return nil, err
	}
	st, err := loadFlat(f.path)
	if err != nil {
		return nil, err
	}
	f.st, f.loaded, f.seen, f.lastCheck = st, stamp.mod, stamp, d.now()
	return f, nil
}

func (f *File) Name() string { return f.name }
func (f *File) Kind() string { return KindFile }

// Lookup resolves name from its credentials: entry's source. A command: source
// runs on each call. It checks the file first when FileCheckInterval has passed.
func (f *File) Lookup(ctx context.Context, name string) (Secret, bool, error) {
	if err := ctx.Err(); err != nil {
		return Secret{}, false, err
	}
	spec, updated, ok, err := f.plan(name)
	if err != nil || !ok {
		return Secret{}, false, err
	}
	vals, err := secret.Resolve(f.deps.runner(), nil, []secret.Spec{spec})
	if err != nil {
		return Secret{}, false, err
	}
	return Secret{Value: []byte(vals[name]), Updated: updated}, true, nil
}

// Plan returns how name resolves, without resolving it (a command: source
// does not run): ok false, and no error, when the file has no entry for name.
// Serve uses it to check at startup that the file has a name.
func (f *File) Plan(name string) (spec secret.Spec, ok bool, err error) {
	spec, _, ok, err = f.plan(name)
	return spec, ok, err
}

func (f *File) plan(name string) (secret.Spec, time.Time, bool, error) {
	f.mu.Lock()
	if !f.deps.now().Before(f.lastCheck.Add(f.interval)) {
		f.checkLocked()
	}
	st, updated := f.st, f.loaded
	f.unlockAndReport()

	var expand usersecret.MintExpander
	if f.deps.Mint != nil {
		expand = f.deps.Mint(st.Global)
	}
	specs, _, err := st.PlanFlat([]string{name}, expand)
	if err != nil {
		return secret.Spec{}, time.Time{}, false, err
	}
	if len(specs) == 0 {
		return secret.Spec{}, time.Time{}, false, nil
	}
	return specs[0], updated, true, nil
}

// Missing reports whether the file didn't exist when the store last checked
// it. A missing file is an empty store, not a failure: a later store of the
// Chain may supply its names, and nothing is reported.
func (f *File) Missing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.seen.exists
}

// Check stats the file now and loads it again when it changed.
func (f *File) Check() {
	f.mu.Lock()
	f.checkLocked()
	f.unlockAndReport()
}

// Watch checks the file every FileCheckInterval until ctx is done, so a load
// error is reported even while nothing looks a credential up.
func (f *File) Watch(ctx context.Context) {
	t := time.NewTicker(f.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f.Check()
		}
	}
}

func (f *File) checkLocked() {
	f.lastCheck = f.deps.now()
	stamp, err := f.statFile()
	if err != nil {
		f.failLocked(err)
		return
	}
	// While failing, try again at each check: a fix that leaves the stamp
	// alone (a chmod) must still clear the failure.
	if stamp == f.seen && f.failErr == "" {
		return
	}
	f.seen = stamp
	st, err := loadFlat(f.path)
	if err != nil {
		f.failLocked(err)
		return
	}
	f.st, f.loaded = st, stamp.mod
	if f.failErr != "" {
		f.failErr = ""
		f.queueLocked(nil)
	}
}

// failLocked keeps the last good contents and reports err unless it is the
// failure already reported.
func (f *File) failLocked(err error) {
	if err.Error() == f.failErr {
		return
	}
	f.failErr = err.Error()
	f.queueLocked(err)
}

// queueLocked queues a report; a later one replaces it, so only the latest
// state is delivered.
func (f *File) queueLocked(err error) {
	f.queued, f.queuedErr = true, err
}

// unlockAndReport releases mu, first delivering any queued report with mu
// released. A report queued meanwhile, even by the callback, is delivered by
// the same goroutine, so reports arrive in order.
func (f *File) unlockAndReport() {
	if f.reporting {
		f.mu.Unlock()
		return
	}
	f.reporting = true
	for f.queued {
		err := f.queuedErr
		f.queued, f.queuedErr = false, nil
		f.mu.Unlock()
		f.deps.report(f.name, err)
		f.mu.Lock()
	}
	f.reporting = false
	f.mu.Unlock()
}

func (f *File) statFile() (fileStamp, error) {
	fi, err := os.Stat(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileStamp{}, nil
	}
	if err != nil {
		return fileStamp{}, err
	}
	return fileStamp{exists: true, mod: fi.ModTime(), size: fi.Size()}, nil
}

// loadFlat is usersecret.LoadFlat with any file content its error quotes
// removed, so a report never carries a value.
func loadFlat(path string) (usersecret.Store, error) {
	st, err := usersecret.LoadFlat(path)
	if err != nil {
		return usersecret.Store{}, redactLoadError(err)
	}
	return st, nil
}

// redactLoadError removes the start of a value that a YAML decode error quotes
// as `...`. An error that quotes nothing is returned as is, keeping its chain.
func redactLoadError(err error) error {
	msg := err.Error()
	if !strings.Contains(msg, "`") {
		return err
	}
	var te *yaml.TypeError
	if errors.As(err, &te) && strings.HasSuffix(msg, te.Error()) {
		entries := make([]string, len(te.Errors))
		for i, e := range te.Errors {
			entries[i] = redactEntry(e)
		}
		prefix := strings.TrimSuffix(msg, te.Error())
		return errors.New(prefix + "yaml: unmarshal errors:\n  " + strings.Join(entries, "\n  "))
	}
	// Not a shape this knows: drop everything from the first quote on.
	return errors.New(msg[:strings.IndexByte(msg, '`')] + "<redacted>")
}

// redactEntry redacts one "line N: cannot unmarshal !!str `...` into T" entry.
// The value may hold backticks itself, so the span runs from the first
// backtick to the last "` into "; a type name has none.
func redactEntry(e string) string {
	i := strings.IndexByte(e, '`')
	if i < 0 {
		return e
	}
	out := e[:i] + "<redacted>"
	if j := strings.LastIndex(e, "` into "); j >= i {
		out += e[j+1:]
	}
	return out
}
