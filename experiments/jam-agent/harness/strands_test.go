package harness

import (
	"bufio"
	"os"
	"testing"

	"github.com/aethons-tools/cove/internal/agentrun"
	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

// TestTranscriptMapsToEvents feeds a recorded jam-agent stdout transcript
// (testdata/transcript.jsonl: six turns, one interrupted) through the
// harness's ParseEvent and checks the turn boundaries the idle tracker needs.
func TestTranscriptMapsToEvents(t *testing.T) {
	f, err := os.Open("testdata/transcript.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var starts, ends, failed, replies int
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		ev, err := Strands{}.ParseEvent(sc.Bytes())
		if err != nil {
			t.Fatalf("ParseEvent(%s): %v", sc.Text(), err)
		}
		switch ev.Kind {
		case agentrun.EventTurnStart:
			starts++
			if ev.Reply {
				replies++
			}
		case agentrun.EventTurnEnd:
			ends++
			if !ev.OK {
				failed++
			}
			if !ev.QueuedEmpty {
				t.Errorf("turn end with a queue: %s", sc.Text())
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if ends != 6 || failed != 1 {
		t.Errorf("turn ends = %d (failed %d), want 6 (1 interrupted)", ends, failed)
	}
	if starts == 0 || replies == 0 {
		t.Errorf("turn starts = %d, replies = %d; want both > 0", starts, replies)
	}
}

func TestValidateRefusesPool(t *testing.T) {
	if err := (Strands{}).Validate(&modelspec.Spec{Principal: modelspec.Principal{Credential: "pool"}}, ""); err == nil {
		t.Error("Validate accepted the pool principal")
	}
	if err := (Strands{}).Validate(&modelspec.Spec{Principal: modelspec.Principal{Credential: "anthropic-api-key"}}, ""); err != nil {
		t.Errorf("Validate refused an API-key principal: %v", err)
	}
}

func TestCommand(t *testing.T) {
	spec := &modelspec.Spec{Model: modelspec.Choice{ID: "claude-sonnet-5-5"}, Policy: modelspec.Policy{Deny: []string{"Bash(rm:*)"}}}
	bin, args, env := Strands{Entry: "/opt/jam-agent/src/agent.ts", Session: "ses_1"}.Command(agentrun.Episode{Spec: spec, Continued: true, ContextCore: "/dev/shm/ctx"})
	if bin != "node" || len(args) != 3 || args[2] != "/opt/jam-agent/src/agent.ts" {
		t.Errorf("argv = %s %v", bin, args)
	}
	want := map[string]string{
		"JAM_AGENT_SESSION":      "ses_1",
		"NODE_USE_ENV_PROXY":     "1",
		"JAM_AGENT_MODEL":        "claude-sonnet-5-5",
		"JAM_AGENT_POLICY":       `{"deny":["Bash(rm:*)"]}`,
		"JAM_AGENT_CONTEXT_FILE": "/dev/shm/ctx",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env[%s] = %q, want %q", k, env[k], v)
		}
	}
}
