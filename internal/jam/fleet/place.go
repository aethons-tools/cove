package fleet

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// maxDeclineBackoff caps the per-manager delay after repeated declines.
const maxDeclineBackoff = 30 * time.Second

// declineState is one manager's backoff within a single RaiseOn.
type declineState struct {
	delay time.Duration // doubles on each further decline, starting at poll
	next  time.Time     // not tried again before this
	last  string        // the decline's error text
}

// SetStatuses gives the router its managers' load — capacity, studios and
// latest host report — for the spread and roomiest strategies; nil = none
// known (spread sees no studios, roomiest no memory report).
func (r *Router) SetStatuses(f func() []jam.ManagerStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statuses = f
}

// candidates is one round's managers to try, in order: the named managers as
// named; else the role's list (every registered manager, in registration
// order, when it has none) less the names not registered, ranked by the
// strategy. skipped explains each listed name left out.
func (r *Router) candidates(p jam.Placement) (names, skipped []string) {
	if len(p.Managers) > 0 {
		return p.Managers, nil
	}
	if len(p.Role) == 0 {
		return r.rank(r.Names(), p.Strategy), nil
	}
	for _, name := range p.Role {
		if r.HasManager(name) {
			names = append(names, name)
		} else {
			skipped = append(skipped, name+": not registered")
		}
	}
	return r.rank(names, p.Strategy), skipped
}

// rank orders names by strategy, ties keeping their order in names:
// ordered keeps names as they are; spread puts the lowest share of capacity in
// use first (a manager with no capacity set has none in use), then reorders the
// managers with no capacity set among their own places, fewest studios first:
// a manager with a capacity set and none in use keeps its place, and those with
// no capacity set can move past it; roomiest puts the most
// free memory first, a manager with no memory report after those with one.
// Load is the hub's last count of recorded studios, so raises placed at the
// same moment can all rank the same manager first; its capacity check then
// declines the surplus, which falls through to the next.
func (r *Router) rank(names []string, strategy string) []string {
	if strategy != jam.PlacementSpread && strategy != jam.PlacementRoomiest {
		return names
	}
	r.mu.RLock()
	f := r.statuses
	r.mu.RUnlock()
	byName := map[string]jam.ManagerStatus{}
	if f != nil {
		for _, st := range f() {
			byName[st.Name] = st
		}
	}
	out := slices.Clone(names)
	switch strategy {
	case jam.PlacementSpread:
		share := func(name string) float64 {
			st := byName[name]
			if st.Capacity <= 0 {
				return 0
			}
			return float64(st.Studios) / float64(st.Capacity)
		}
		slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(share(a), share(b)) })
		var slots []int // out's places holding a manager with no capacity set
		for i, name := range out {
			if byName[name].Capacity <= 0 {
				slots = append(slots, i)
			}
		}
		unlimited := make([]string, len(slots))
		for i, j := range slots {
			unlimited[i] = out[j]
		}
		slices.SortStableFunc(unlimited, func(a, b string) int {
			return cmp.Compare(byName[a].Studios, byName[b].Studios)
		})
		for i, j := range slots {
			out[j] = unlimited[i]
		}
	case jam.PlacementRoomiest:
		free := func(name string) (uint64, bool) {
			h := byName[name].Host
			if h == nil || h.MemTotal == 0 {
				return 0, false
			}
			return h.MemTotal - min(h.MemUsed, h.MemTotal), true
		}
		slices.SortStableFunc(out, func(a, b string) int {
			fa, oka := free(a)
			fb, okb := free(b)
			if oka != okb {
				if oka {
					return -1
				}
				return 1
			}
			return cmp.Compare(fb, fa)
		})
	}
	return out
}

var _ jam.ManagerRanker = (*Router)(nil)

// RankManagers orders names by strategy, as a raise's candidates are
// ranked (jam.ManagerRanker).
func (r *Router) RankManagers(names []string, strategy string) []string {
	return r.rank(names, strategy)
}

// RaiseOn places the raise on the first manager that accepts it, trying the
// candidates in order each round. A manager that is unavailable or declines is
// skipped (a decliner is retried after a doubling backoff, and a Kick makes it
// eligible at once); a raise interrupted mid-call fails at once with
// jam.ErrRaiseInterrupted, as its outcome is unknown, and one cut short by ctx
// returns ctx's error. If none accepts, it waits (until a Kick, the poll tick,
// the placement timeout or ctx) and tries again, ranking afresh. An
// unregistered named manager fails at once; an unregistered name in the role's
// list is skipped. A raise whose kit asks for docker skips each manager
// without it ("docker not enabled"). A manager needing its kit prepared fails with
// KitNotReadyError. Each manager is sent spec as raised there (RaiseSpec.On).
func (r *Router) RaiseOn(ctx context.Context, spec jam.RaiseSpec, creds jam.LaunchCreds) (jam.Placed, error) {
	for _, name := range spec.Placement.Managers {
		if !r.HasManager(name) {
			return jam.Placed{}, fmt.Errorf("%w: %s", jam.ErrUnknownManager, name)
		}
	}
	deadline := r.now().Add(spec.Placement.Timeout)
	backoff := map[string]*declineState{}
	for {
		wake := r.wakeChan() // taken before the round so a Kick during it is not lost
		names, reasons := r.candidates(spec.Placement)
		for _, name := range names {
			m, ok := r.get(name)
			if !ok { // removed since the check above
				reasons = append(reasons, name+": not registered")
				continue
			}
			if !m.Available() {
				reasons = append(reasons, name+": unavailable")
				continue
			}
			if spec.Docker && !hasDocker(m) {
				reasons = append(reasons, name+": "+jam.ErrDockerNotEnabled.Error())
				continue
			}
			if st := backoff[name]; st != nil && r.now().Before(st.next) {
				reasons = append(reasons, name+": "+st.last+" (backing off)")
				continue
			}
			loc, err := m.Raise(ctx, spec.On(name), creds)
			switch {
			case err == nil:
				return jam.Placed{Manager: name, Location: loc}, nil
			case errors.Is(err, jam.ErrKitNotReady):
				return jam.Placed{}, &jam.KitNotReadyError{Manager: name}
			case errors.Is(err, jam.ErrRaiseInterrupted):
				return jam.Placed{}, fmt.Errorf("manager %s: %w", name, err)
			case ctx.Err() != nil: // the caller gave up mid-call: not a decline
				return jam.Placed{}, ctx.Err()
			default:
				st := backoff[name]
				if st == nil {
					st = &declineState{delay: r.poll}
					backoff[name] = st
				} else {
					st.delay = min(st.delay*2, maxDeclineBackoff)
				}
				st.next = r.now().Add(st.delay)
				st.last = err.Error()
				reasons = append(reasons, name+": "+err.Error())
			}
		}
		remaining := deadline.Sub(r.now())
		if remaining <= 0 {
			return jam.Placed{}, &jam.NoManagerError{Reasons: reasons}
		}
		wait := min(r.poll, remaining)
		timer := time.NewTimer(wait)
		r.waiters.Add(1)
		select {
		case <-ctx.Done():
			r.waiters.Add(-1)
			timer.Stop()
			return jam.Placed{}, ctx.Err()
		case <-wake:
			for _, st := range backoff { // a Kick makes every manager eligible
				st.next = time.Time{}
			}
		case <-timer.C:
		}
		r.waiters.Add(-1)
		timer.Stop()
	}
}

// DockerReporter is optionally implemented by a Manager that can run docker
// inside the sandbox; a Manager that does not implement it has none.
type DockerReporter interface {
	Docker() bool // false while disconnected
}

// hasDocker reports whether m can run docker inside the sandbox now.
func hasDocker(m Manager) bool {
	d, ok := m.(DockerReporter)
	return ok && d.Docker()
}

// LacksDocker reports whether the named manager is connected without docker;
// false for one not registered or not connected.
func (r *Router) LacksDocker(name string) bool {
	m, ok := r.get(name)
	return ok && m.Available() && !hasDocker(m)
}

// PrepareKitOn prepares def on the named manager.
func (r *Router) PrepareKitOn(ctx context.Context, name string, def jam.KitDefinition) (jam.KitStatus, error) {
	m, ok := r.get(name)
	switch {
	case !ok:
		return jam.KitStatus{}, fmt.Errorf("%w: %s", jam.ErrUnknownManager, name)
	case !m.Available():
		return jam.KitStatus{}, fmt.Errorf("%w: %s", jam.ErrManagerUnavailable, name)
	}
	return m.PrepareKit(ctx, def)
}

// ImageTagOn names the image on the named manager; "" if it is not registered
// or cannot tag images.
func (r *Router) ImageTagOn(name string, ref jam.KitRef) string {
	m, ok := r.get(name)
	if !ok {
		return ""
	}
	if t, ok := m.(jam.ImageTagger); ok {
		return t.ImageTag(ref)
	}
	return ""
}
