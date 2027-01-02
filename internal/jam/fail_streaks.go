package jam

import "sync"

// FailStreaks counts each subject's failures in a row: a producer records
// them (Fail, Reset) and a level check in RunConfigChecks raises a condition
// from them. Safe for concurrent use; a nil *FailStreaks records nothing. In
// memory only: a restart starts every streak again.
type FailStreaks struct {
	mu sync.Mutex
	n  map[string]int
}

// NewFailStreaks builds an empty FailStreaks.
func NewFailStreaks() *FailStreaks { return &FailStreaks{n: map[string]int{}} }

// Fail records one more failure of subject.
func (f *FailStreaks) Fail(subject string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.n[subject]++
	f.mu.Unlock()
}

// Reset ends subject's streak (it succeeded, or is gone).
func (f *FailStreaks) Reset(subject string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	delete(f.n, subject)
	f.mu.Unlock()
}

// Count is subject's failures in a row.
func (f *FailStreaks) Count(subject string) int {
	if f == nil {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n[subject]
}

// retain drops the streaks of subjects keep refuses and returns the rest.
func (f *FailStreaks) retain(keep func(subject string) bool) map[string]int {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]int, len(f.n))
	for s, n := range f.n {
		if !keep(s) {
			delete(f.n, s)
			continue
		}
		out[s] = n
	}
	return out
}
