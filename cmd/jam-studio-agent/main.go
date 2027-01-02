// Command jam-studio-agent is the in-cove primary process (first limb): it connects to
// Jam's Attach stream and supervises the cove's workload — now the real agent
// wrapper, running claude `-p` headless in stream-json episodes. jam-studio-agent becoming the
// image entrypoint in its own non-root account is a later slice. It reads its
// configuration from the environment (no SSH, no host orchestration):
//
//	JAM_RUNTIME_ADDR       Jam's cove-facing :443 address (host:443), dialed
//	                       over TLS through the cove's squid CONNECT proxy
//	JAM_IDENTITY_TOKEN     the cove's identity token
//	JAM_LAUNCH_SECRET      the per-instance launch secret
//
//	JAM_WORKDIR            the agent's cwd (default /home/agent/workspace)
//	JAM_AGENT_PROMPT_FILE  path to the file holding the agent's prompt (required)
//	JAM_RESIDENT           "1"/"true" keeps the agent resident between turns
//	                       (personal sessions): it waits for a Wake after every turn
//	JAM_BASE_URL           https://<jam host>; when set, the agent's connector is re-fetched
//	                       (GET /connector) before every spawn
//	JAM_CONNECTOR          the raise-time connector (JSON, no token): fallback + owned env keys
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/aethons-tools/cove/internal/agentrun"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/jam/snippet"
	"github.com/aethons-tools/cove/internal/pluginsync"
	"github.com/aethons-tools/cove/internal/studioagent"
)

// clientTransportCreds dials Jam over TLS, validating against the system trust
// store. Jam serves the Attach gRPC on its cove-facing :443 TLS listener; the
// cove reaches it through the squid CONNECT proxy (grpc-go's built-in dialer
// honors https_proxy). ServerName is filled from the dial target authority.
func clientTransportCreds() credentials.TransportCredentials {
	return credentials.NewTLS(&tls.Config{})
}

// jamEnv reads the JAM_<suffix> variable. Values are never logged.
func jamEnv(getenv func(string) string, suffix string) string {
	return getenv("JAM_" + suffix)
}

func buildConfig(getenv func(string) string, log *slog.Logger) (studioagent.Config, error) {
	addr := jamEnv(getenv, "RUNTIME_ADDR")
	token := jamEnv(getenv, "IDENTITY_TOKEN")
	secret := jamEnv(getenv, "LAUNCH_SECRET")
	switch {
	case addr == "":
		return studioagent.Config{}, fmt.Errorf("JAM_RUNTIME_ADDR is required")
	case token == "":
		return studioagent.Config{}, fmt.Errorf("JAM_IDENTITY_TOKEN is required")
	case secret == "":
		return studioagent.Config{}, fmt.Errorf("JAM_LAUNCH_SECRET is required")
	}
	return studioagent.Config{
		Addr: addr, Token: token, LaunchSecret: secret,
		DialOptions: []grpc.DialOption{grpc.WithTransportCredentials(clientTransportCreds())},
	}, nil
}

func buildAgentConfig(getenv func(string) string) (agentrun.Config, error) {
	workdir := getenv("JAM_WORKDIR")
	if workdir == "" {
		workdir = "/home/agent/workspace"
	}
	promptFile := getenv("JAM_AGENT_PROMPT_FILE")
	if promptFile == "" {
		return agentrun.Config{}, fmt.Errorf("JAM_AGENT_PROMPT_FILE is required")
	}
	prompt, err := os.ReadFile(promptFile)
	if err != nil {
		return agentrun.Config{}, fmt.Errorf("reading JAM_AGENT_PROMPT_FILE: %w", err)
	}
	resident := getenv("JAM_RESIDENT")
	cfg := agentrun.Config{WorkDir: workdir, Prompt: string(prompt), Resident: resident == "1" || resident == "true"}
	if base := getenv("JAM_BASE_URL"); base != "" {
		token := jamEnv(getenv, "IDENTITY_TOKEN")
		var initial snippet.Connector
		if raw := getenv("JAM_CONNECTOR"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &initial); err != nil {
				initial = snippet.Connector{} // the first successful fetch fills it
			}
		}
		cfg.Connector = &agentrun.ConnectorConfig{
			Source: agentrun.HTTPConnectorSource(base, token), BaseURL: base, Token: token, Initial: initial,
		}
	}
	if cf := getenv("JAM_AGENT_CONTEXT_FILE"); cf != "" {
		// Not fatal: a missing or bad bundle runs the agent without context.
		if raw, err := os.ReadFile(cf); err == nil {
			var b sessionctx.Bundle
			if json.Unmarshal(raw, &b) == nil {
				cfg.Context = &b
			}
		}
	}
	cfg.SessionKind = getenv("JAM_SESSION_KIND")
	// Live refresh (GET /context) needs a raise-time bundle to start from.
	// The structured turn end rides on it: it turns on only once the refreshed
	// context carries its guidance.
	if base := getenv("JAM_BASE_URL"); base != "" && cfg.Context != nil {
		cfg.ContextSource = agentrun.HTTPContextSource(base, jamEnv(getenv, "IDENTITY_TOKEN"))
		cfg.TurnIO = agentrun.HTTPTurnIO(base, jamEnv(getenv, "IDENTITY_TOKEN"))
	}
	return cfg, nil
}

func run(getenv func(string) string, stderr *os.File) int {
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := buildConfig(getenv, log)
	if err != nil {
		fmt.Fprintln(stderr, "jam-studio-agent:", err)
		return 2
	}
	agentCfg, err := buildAgentConfig(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "jam-studio-agent:", err)
		return 2
	}
	// A live agent already serves this studio: starting would take over its
	// socket and Jam stream (COV-530).
	if agentrun.AgentSocketLive(agentSocketPath) {
		fmt.Fprintf(stderr, "jam-studio-agent: another agent is live in this studio (%s answers); refusing to start\n", agentSocketPath)
		return 1
	}
	// Bring /agent-data's plugins in line with this image's before any claude
	// runs: a standing session upgraded in place keeps its volume (COV-745).
	// A failure costs only the new plugins, so it is logged, not fatal.
	if changed, err := pluginsync.Sync(pluginsync.SeedDir, pluginsync.DataDir); err != nil {
		log.Warn("plugin sync from the image failed", "err", err)
	} else if changed {
		log.Info("synced the image's plugins into /agent-data")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := studioagent.New(cfg, log).Run(ctx, agentrun.New(agentCfg, log)); err != nil {
		fmt.Fprintln(stderr, "jam-studio-agent:", err)
		return 1
	}
	return 0
}

// usage is what -h prints. jam-studio-agent takes no flags: it reads its
// configuration from the environment (see the package comment).
const usage = `usage: jam-studio-agent [mcp]

jam-studio-agent is a studio's primary process: it connects to Jam and runs
the session's agent. A studio starts it once; never run a second one inside a
studio, which would take over the live session's agent socket and Jam stream.

  (no argument)  run the studio agent (configured from JAM_* environment)
  mcp            serve the agent's MCP tools on stdin/stdout
  -h, --help     print this help
`

// agentSocketPath is the live agent's socket that run refuses to start
// beside; tests point it elsewhere.
var agentSocketPath = agentrun.AgentSocketPath

// dispatch runs the command args ask for and returns the exit code. Anything
// but no argument or mcp starts nothing (COV-530).
func dispatch(args []string, getenv func(string) string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		return run(getenv, stderr)
	}
	switch args[0] {
	case "mcp":
		return runMCP(getenv, stderr)
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "jam-studio-agent: unknown argument %q\n%s", args[0], usage)
		return 2
	}
}

func main() {
	os.Exit(dispatch(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
