package jam

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/secretstore"
)

// CredResolver returns Jam's real downstream credential value by name,
// in-memory. Implementations must never log or persist the value.
type CredResolver interface {
	Resolve(name string) (string, error)
}

// SecretResolver resolves credentials via internal/secret specs (a resolver
// command or a literal per credential), run through a runner.Runner.
type SecretResolver struct {
	r     runner.Runner
	specs map[string]secret.Spec
}

// NewSecretResolver builds a resolver from credential name → secret.Spec.
func NewSecretResolver(r runner.Runner, specs map[string]secret.Spec) *SecretResolver {
	return &SecretResolver{r: r, specs: specs}
}

// Resolve runs the spec for name and returns its value. Fails closed.
func (s *SecretResolver) Resolve(name string) (string, error) {
	spec, ok := s.specs[name]
	if !ok {
		return "", fmt.Errorf("no credential configured for %q", name)
	}
	spec.Name = name
	vals, err := secret.Resolve(s.r, nil, []secret.Spec{spec})
	if err != nil {
		return "", err
	}
	return vals[name], nil
}

// StoreLookupTimeout bounds the store reads of one lookup through the secret
// stores: a gcp store's network calls stop at it. It doesn't stop a file
// store's command: source, which runs to its end, and Resolve starts it from
// context.Background(): cancelling the request that needs a credential
// doesn't cancel its lookup.
const StoreLookupTimeout = 30 * time.Second

// StoreResolver resolves credentials through the secret stores
// (metafore/books/architecture/usage/jam/secret-stores.md), reading the
// current value at each use, so a new or rotated credential reaches the next
// use without a restart.
type StoreResolver struct {
	chain secretstore.Chain
}

// NewStoreResolver builds a resolver that asks chain's stores in order.
func NewStoreResolver(chain secretstore.Chain) *StoreResolver {
	return &StoreResolver{chain: chain}
}

// Resolve returns the value the first store that has name supplies. Fails
// closed: no store has it, or a store failed. Errors never carry the value.
func (s *StoreResolver) Resolve(name string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), StoreLookupTimeout)
	defer cancel()
	sec, _, ok, err := s.chain.Lookup(ctx, name)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", NoStoreError{Name: name, Stores: s.chain.Names()}
	}
	return string(sec.Value), nil
}

// NoStoreError is a credential that none of the stores Jam asked has.
type NoStoreError struct {
	Name   string
	Stores []string // the stores asked, in order
}

func (e NoStoreError) Error() string {
	return fmt.Sprintf("credential %q: no secret store has it (asked %s)", e.Name, strings.Join(e.Stores, ", "))
}

// IdentityCredResolver is an optional CredResolver that resolves a credential
// scoped to the requesting identity. The broker prefers it when the resolver
// implements it (the subscription pool: the token depends on the identity's
// bound account). Implementations must never log or persist the value.
type IdentityCredResolver interface {
	ResolveFor(name, identityHash string) (string, error)
}

// PoolCredResolver is an optional CredResolver that says which credential
// name it resolves from the subscription pool. The broker uses it to ensure
// the subscription-OAuth beta on every request carrying a pool token
// (subscriptionOAuthBeta).
type PoolCredResolver interface {
	PoolCredential(name string) bool
}

// ChainResolver routes one configured pool credential name to a Pool (by
// identity) and delegates every other name to a base CredResolver. It satisfies
// both CredResolver and IdentityCredResolver.
type ChainResolver struct {
	base     CredResolver
	pool     *Pool
	poolCred string
}

// NewChainResolver builds a resolver that sends poolCred to pool (identity-scoped)
// and everything else to base.
func NewChainResolver(base CredResolver, pool *Pool, poolCred string) *ChainResolver {
	return &ChainResolver{base: base, pool: pool, poolCred: poolCred}
}

// Resolve serves non-pool credentials. The pool credential requires an identity,
// so a bare Resolve of it fails closed.
func (c *ChainResolver) Resolve(name string) (string, error) {
	if name == c.poolCred {
		return "", fmt.Errorf("credential %q is identity-scoped (pool); no identity presented", name)
	}
	return c.base.Resolve(name)
}

// PoolCredential reports whether name is the pool's credential.
func (c *ChainResolver) PoolCredential(name string) bool { return name == c.poolCred }

// ResolveFor serves the pool credential from the identity's bound account, and
// delegates every other name to the base (identity ignored).
func (c *ChainResolver) ResolveFor(name, identityHash string) (string, error) {
	if name == c.poolCred {
		return c.pool.TokenFor(identityHash)
	}
	return c.base.Resolve(name)
}
