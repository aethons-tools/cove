package secretstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/usersecret"
)

// FileCheckInterval is how often a file store checks its file's modification
// time and size.
const FileCheckInterval = 10 * time.Second

func init() { Register(KindFile, newFile) }

// File is the file kind: the credentials file (usersecret.LoadFlat). It loads
// the file again when its modification time or size changes, and keeps the last
// contents that loaded when a load fails.
type File struct {
	name string
	path string
	deps Deps

	mu        sync.Mutex
	st        usersecret.Store
	stamp     fileStamp // the file as last checked
	lastCheck time.Time
	failing   bool // the last load failed; reported to deps.Report
}

// fileStamp is what a check compares: a change to either field means a reload.
type fileStamp struct {
	exists bool
	mod    time.Time
	size   int64
}

func newFile(c Config, d Deps) (Store, error) {
	f := &File{name: c.Name, path: c.FilePath(d.Getenv), deps: d}
	stamp, err := f.statFile()
	if err != nil {
		return nil, err
	}
	st, err := loadFlat(f.path)
	if err != nil {
		return nil, err
	}
	f.st, f.stamp, f.lastCheck = st, stamp, d.now()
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
	f.mu.Lock()
	if !f.deps.now().Before(f.lastCheck.Add(FileCheckInterval)) {
		f.checkLocked()
	}
	st, updated := f.st, f.stamp.mod
	f.mu.Unlock()

	var expand usersecret.MintExpander
	if f.deps.Mint != nil {
		expand = f.deps.Mint(st.Global)
	}
	specs, _, err := st.PlanFlat([]string{name}, expand)
	if err != nil {
		return Secret{}, false, err
	}
	if len(specs) == 0 {
		return Secret{}, false, nil
	}
	vals, err := secret.Resolve(f.deps.runner(), nil, specs)
	if err != nil {
		return Secret{}, false, err
	}
	return Secret{Value: []byte(vals[name]), Updated: updated}, true, nil
}

// Check stats the file now and loads it again when it changed.
func (f *File) Check() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkLocked()
}

// Watch checks the file every FileCheckInterval until ctx is done, so a load
// error is reported even while nothing looks a credential up.
func (f *File) Watch(ctx context.Context) {
	t := time.NewTicker(FileCheckInterval)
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
		f.fail(err)
		return
	}
	// While failing, try again at each check: a fix that leaves the stamp
	// alone (a chmod) must still clear the failure.
	if stamp == f.stamp && !f.failing {
		return
	}
	f.stamp = stamp
	st, err := loadFlat(f.path)
	if err != nil {
		f.fail(err)
		return
	}
	f.st = st
	if f.failing {
		f.failing = false
		f.deps.report(f.name, nil)
	}
}

// fail keeps the last good contents and reports err when the store starts
// failing; later failures before a good load aren't reported again.
func (f *File) fail(err error) {
	if f.failing {
		return
	}
	f.failing = true
	f.deps.report(f.name, err)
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

// yamlQuoted matches the `...` span in which a YAML decode error quotes the
// node it couldn't decode, which may be part of a value.
var yamlQuoted = regexp.MustCompile("`[^`]*`")

// loadFlat is usersecret.LoadFlat with any quoted file content removed from
// its error, so a report never carries a value.
func loadFlat(path string) (usersecret.Store, error) {
	st, err := usersecret.LoadFlat(path)
	if err != nil {
		return usersecret.Store{}, fmt.Errorf("%s", yamlQuoted.ReplaceAllString(err.Error(), "`<redacted>`"))
	}
	return st, nil
}
