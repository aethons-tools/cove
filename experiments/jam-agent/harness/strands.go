// Package harness sketches the agentrun.Harness a studio would use to run
// the Strands jam-agent in place of claude (COV-465 spike; not wired into
// anything). The agent speaks the claude stream-json subset the Claude
// harness already encodes and parses, so EncodeInput, EncodeInterrupt and
// ParseEvent are Claude's; only the pre-flight check and the argv differ.
package harness

import (
	"encoding/json"
	"errors"

	"github.com/aethons-tools/cove/internal/agentrun"
	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

// Strands runs experiments/jam-agent. Embedding Claude supplies the stdin
// encoding and the stdout event mapping.
type Strands struct {
	agentrun.Claude
	// Entry is the agent's entry point in the image.
	Entry string
	// Session is the key Jam holds the conversation under (the cove's
	// session id): the same key on every spawn is what makes a restart
	// carry on.
	Session string
}

var _ agentrun.Harness = Strands{}

// errPoolPrincipal is the pool refusal: Anthropic's terms allow a
// subscription OAuth token only in Claude Code and Claude.ai.
var errPoolPrincipal = errors.New("a Strands agent cannot use the subscription pool: bind an API-key, Vertex or Bedrock principal")

// Validate refuses the pool principal; there is no CLI version to check.
func (Strands) Validate(spec *modelspec.Spec, _ string) error {
	if spec != nil && spec.Principal.Credential == "pool" {
		return errPoolPrincipal
	}
	return nil
}

// Prepare writes nothing: the agent takes its policy and model from env.
func (Strands) Prepare(*modelspec.Spec, string) error { return nil }

// Command runs the agent under node. There is no --continue: the agent
// always restores Session from Jam.
func (s Strands) Command(ep agentrun.Episode) (string, []string, map[string]string) {
	// NODE_USE_ENV_PROXY: Node's fetch ignores http(s)_proxy without it, and
	// the studio reaches Jam only through its egress proxy.
	env := map[string]string{"JAM_AGENT_SESSION": s.Session, "NODE_USE_ENV_PROXY": "1"}
	if ep.ContextCore != "" {
		env["JAM_AGENT_CONTEXT_FILE"] = ep.ContextCore
	}
	if ep.Spec != nil {
		if ep.Spec.Model.ID != "" {
			env["JAM_AGENT_MODEL"] = ep.Spec.Model.ID
		}
		if p, err := json.Marshal(ep.Spec.Policy); err == nil {
			env["JAM_AGENT_POLICY"] = string(p)
		}
	}
	return "node", []string{"--import", "tsx", s.Entry}, env
}
