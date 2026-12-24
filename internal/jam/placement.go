package jam

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Placement is where a raise may land: Managers, the managers named for it,
// tried in that order; with none named, the role's placement (Role, Strategy)
// ranks the candidates. Timeout is how long to look for one that accepts
// (0 = do not wait).
type Placement struct {
	Managers []string
	Timeout  time.Duration
	// Role is the role's ordered manager list (nil = every registered
	// manager, in registration order); a name not registered is skipped.
	// Strategy ranks it ("" = PlacementOrdered). Both are ignored when
	// Managers names any.
	Role     []string
	Strategy string
}

// ApplyRole narrows p to role's placement: a named manager the role's list
// leaves out is refused (400), and the role's list and strategy rank the
// candidates when none is named.
func (p *Placement) ApplyRole(role Role) error {
	if err := CheckPlacement(role, p.Managers); err != nil {
		return err
	}
	if len(p.Managers) > 0 {
		return nil
	}
	p.Role, p.Strategy = slices.Clone(role.Placement.Managers), role.Placement.StrategyName()
	return nil
}

// CheckPlacement refuses (400) a named manager that role's placement leaves
// out; a role with no list allows any.
func CheckPlacement(role Role, managers []string) error {
	for _, m := range managers {
		if !role.Placement.Lists(m) {
			return writeErr(http.StatusBadRequest, "manager %s is not in role %s's placement", m, role.Name)
		}
	}
	return nil
}

// Placed is the result of a successful raise on a manager.
type Placed struct {
	Manager  string
	Location string
}

// PlacingLauncher is optionally implemented by a Launcher that spreads raises across named managers (fleet.Router).
type PlacingLauncher interface {
	Launcher
	RaiseOn(ctx context.Context, spec RaiseSpec, creds LaunchCreds) (Placed, error)
	PrepareKitOn(ctx context.Context, manager string, def KitDefinition) (KitStatus, error)
	ImageTagOn(manager string, ref KitRef) string
	HasManager(name string) bool
}

// DockerChecker is optionally implemented by a PlacingLauncher that knows
// which managers have docker inside the sandbox (fleet.Router).
type DockerChecker interface {
	// LacksDocker reports whether manager is connected and has no docker;
	// false for one not registered or not connected.
	LacksDocker(manager string) bool
}

// ErrDockerNotEnabled is a manager's reason for not hosting a studio whose
// kit asks for docker: it has none.
var ErrDockerNotEnabled = errors.New("docker not enabled")

// KitNotReadyError: manager needs def prepared before it can raise. errors.Is(err, ErrKitNotReady) holds.
type KitNotReadyError struct {
	Manager string
}

// Error implements the error interface.
func (e *KitNotReadyError) Error() string {
	return "manager " + e.Manager + ": " + ErrKitNotReady.Error()
}

// Unwrap implements the error unwrapping interface to support errors.Is.
func (e *KitNotReadyError) Unwrap() error {
	return ErrKitNotReady
}

// NoManagerError: no manager accepted before the timeout.
type NoManagerError struct {
	Reasons []string
}

// Error implements the error interface.
func (e *NoManagerError) Error() string {
	return "no manager could host it: " + strings.Join(e.Reasons, "; ")
}

// Error variables for placement-related errors.
var (
	ErrManagerUnavailable = errors.New("manager unavailable")
	// ErrRaiseInterrupted: the manager connection dropped mid-raise, so whether
	// the studio started is unknown; the raise is not retried elsewhere.
	ErrRaiseInterrupted = errors.New("manager connection lost mid-raise; outcome unknown")
	ErrUnknownManager   = errors.New("unknown manager")
	ErrPinExcluded      = errors.New("standing session is pinned to a manager the request excludes")
)

// ParsePlacement builds a Placement from a request's managers and its
// placement_timeout, a Go duration string ("" = 0, do not wait). A timeout that
// does not parse or is negative is an error.
func ParsePlacement(managers []string, timeout string) (Placement, error) {
	p := Placement{Managers: managers}
	if timeout == "" {
		return p, nil
	}
	d, err := time.ParseDuration(timeout)
	if err != nil {
		return Placement{}, fmt.Errorf("placement_timeout: %w", err)
	}
	if d < 0 {
		return Placement{}, fmt.Errorf("placement_timeout: %q is negative", timeout)
	}
	p.Timeout = d
	return p, nil
}

// ManagerErrStatus maps a named-manager failure to its HTTP status for every
// admin route: 404 for ErrUnknownManager, 503 for ErrManagerUnavailable;
// ok=false for any other error.
func ManagerErrStatus(err error) (code int, ok bool) {
	switch {
	case errors.Is(err, ErrUnknownManager):
		return http.StatusNotFound, true
	case errors.Is(err, ErrManagerUnavailable):
		return http.StatusServiceUnavailable, true
	}
	return 0, false
}
