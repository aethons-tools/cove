package jam

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/aethons-tools/cove/internal/jam/assistantspec"
)

// The assistant-spec types are defined in the leaf package assistantspec;
// these aliases keep Jam's names.
type (
	// AssistantSpec is a named description of a session assistant
	// (assistantspec.Spec). A model-spec names one by name
	// (ModelSpec.Assistant).
	AssistantSpec = assistantspec.Spec
	// AssistantPrincipal names the credential Jam calls the assistant's
	// model with.
	AssistantPrincipal = assistantspec.Principal
	// AssistantDuties says which of an assistant's duties are on.
	AssistantDuties = assistantspec.Duties
)

// ErrAssistantSpecInUse refuses deleting an assistant spec a model-spec names.
var ErrAssistantSpecInUse = errors.New("assistant spec is still referenced")

// ValidateAssistantSpec checks an assistant spec at write time with the one
// validator (assistantspec.Validate), giving the principal Jam's meaning:
// credExists checks a credential name against the secret stores (a name the
// config repo names is a demand by itself: credentials.md#demand-and-supply);
// neither PoolPrincipal nor poolCred (the pool's cred-name; "" = no pool, or
// unknown) is accepted, as the pool holds Claude Code subscriptions, not API
// keys. Refusals are 400 WriteErrors and never echo an env value.
func ValidateAssistantSpec(a AssistantSpec, credExists func(string) bool, poolCred string) error {
	bad := func(format string, args ...any) error { return writeErr(http.StatusBadRequest, format, args...) }
	err := assistantspec.Validate(a, func(p AssistantPrincipal) error {
		switch c := p.Credential; {
		case c == "":
			return bad("principal.credential is required (a credential name)")
		case c == PoolPrincipal || c == poolCred:
			return bad("principal.credential %q is the subscription pool, which holds Claude Code subscriptions, not API keys; name an API credential", c)
		case !credExists(c):
			return bad("principal.credential %q does not resolve to a configured credential", c)
		}
		return nil
	})
	var we *WriteError
	if err == nil || errors.As(err, &we) {
		return err
	}
	return bad("%s", err.Error())
}

// checkModelSpecAssistant refuses a model-spec whose assistant names no
// assistant spec (exists says whether one does); "" names none.
func checkModelSpecAssistant(m ModelSpec, exists func(string) bool) error {
	if m.Assistant == "" || exists(m.Assistant) {
		return nil
	}
	return writeErr(http.StatusBadRequest, "assistant %q is not an assistant spec", m.Assistant)
}

// storeHasAssistantSpec is checkModelSpecAssistant's exists over a store.
func storeHasAssistantSpec(store Store) func(string) bool {
	return func(n string) bool {
		_, ok := store.GetAssistantSpec(n)
		return ok
	}
}

// cloneAssistantSpec deep-copies a (ProviderEnv is a map) so a store never
// shares it with its callers.
func cloneAssistantSpec(a AssistantSpec) (AssistantSpec, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return AssistantSpec{}, fmt.Errorf("assistant spec %q: %w", a.Name, err)
	}
	var out AssistantSpec
	if err := json.Unmarshal(b, &out); err != nil {
		return AssistantSpec{}, fmt.Errorf("assistant spec %q: %w", a.Name, err)
	}
	return out, nil
}

// prepareAssistantSpec checks a PutAssistantSpec's key and returns the owned
// copy to persist and cache.
func prepareAssistantSpec(a AssistantSpec) (AssistantSpec, error) {
	if a.Name == "" {
		return AssistantSpec{}, fmt.Errorf("assistant spec name is required")
	}
	return cloneAssistantSpec(a)
}
