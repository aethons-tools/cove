package assistantspec

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

// MaxNote bounds Spec.Note (an operator hint), as a model-spec's.
const MaxNote = modelspec.MaxNote

// Providers lists the accepted provider values (a copy): a model-spec's
// claude providers.
func Providers() []string { return modelspec.ClaudeProviders() }

// Validate is THE assistant-spec validator. checkPrincipal decides what a
// principal means (Jam resolves the credential name and refuses the pool);
// its error is returned as is. Every other refusal is a plain error that
// names the field and never echoes a provider-env value.
func Validate(s Spec, checkPrincipal func(Principal) error) error {
	if s.Name == "" {
		return errors.New("name is required")
	}
	if strings.TrimSpace(s.Model.ID) == "" {
		return errors.New("model.id is required")
	}
	if checkPrincipal != nil {
		if err := checkPrincipal(s.Principal); err != nil {
			return err
		}
	}
	providers := Providers()
	switch {
	case s.Provider == "":
		return fmt.Errorf("provider is required (want one of %s)", strings.Join(providers, ", "))
	case !slices.Contains(providers, s.Provider):
		return fmt.Errorf("provider %q is not supported (want one of %s)", s.Provider, strings.Join(providers, ", "))
	}
	for _, k := range slices.Sorted(maps.Keys(s.ProviderEnv)) {
		if err := modelspec.CheckEnvKey("provider-env", k); err != nil {
			return err
		}
	}
	if !s.Duties.Any() {
		return errors.New("duties: at least one of triage, focus or links must be true")
	}
	for _, t := range []struct{ duty, value string }{
		{DutyTriage, s.Timeouts.Triage}, {DutyFocus, s.Timeouts.Focus}, {DutyLinks, s.Timeouts.Links},
	} {
		if err := checkTimeout(t.duty, t.value); err != nil {
			return err
		}
	}
	if len(s.Note) > MaxNote {
		return fmt.Errorf("note is %d bytes; at most %d", len(s.Note), MaxNote)
	}
	return nil
}

// checkTimeout refuses a set timeout that is not a duration from MinTimeout
// to MaxTimeout.
func checkTimeout(duty, v string) error {
	if v == "" {
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < MinTimeout || d > MaxTimeout {
		return fmt.Errorf("timeouts.%s %q is not a duration from %s to %s", duty, v, MinTimeout, MaxTimeout)
	}
	return nil
}
