package main

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/aethons-tools/cove/internal/cli"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminclient"
	"gopkg.in/yaml.v3"
)

// cmdAssistantSpec reads assistant specs via the admin API: show prints one as
// YAML, list prints a one-line summary per spec. Assistant specs change only
// in git.
func cmdAssistantSpec(args []string, _ cli.Globals, stdout, stderr io.Writer) int {
	const usage = "jam assistant-spec: expected show <name> | list"
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	sub, rest := args[0], args[1:]
	if sub != "list" && sub != "show" {
		fmt.Fprintf(stderr, "jam assistant-spec: unknown subcommand %q (want list|show)\n", sub)
		return 2
	}
	fs := flag.NewFlagSet("assistant-spec "+sub, flag.ContinueOnError)
	app := fs.String("app", defaultApp, "settings/token profile")
	adminURLFlag := fs.String("admin-url", "", "Jam admin API URL (overrides the app's settings)")
	token := fs.String("token", adminTokenEnv(stderr), "operator token for an OIDC-gated admin API (env: JAM_ADMIN_TOKEN)")
	pos, code, ok := cli.ParseFlags(fs, rest, stdout, stderr)
	if !ok {
		return code
	}
	if err := validateApp(*app); err != nil {
		fmt.Fprintln(stderr, "jam assistant-spec:", err)
		return 2
	}
	adminURL := firstNonEmpty(*adminURLFlag, loadSettings(*app).AdminURL, defaultAdminURL)
	c := adminclient.New(adminURL, resolveToken(*app, *token, stderr))
	switch sub {
	case "list":
		if len(pos) != 0 {
			fmt.Fprintln(stderr, "jam assistant-spec list: takes no arguments")
			return 2
		}
		rows, err := c.ListAssistantSpecs()
		if err != nil {
			fmt.Fprintln(stderr, "jam:", err)
			return 1
		}
		for _, r := range rows {
			fmt.Fprintf(stdout, "%s\t%s\t%s\tduties=%s\tused-by=%s\n", r.Name, r.Model.ID, r.Provider,
				assistantDuties(r.Duties), cmpOrNone(strings.Join(r.UsedBy, ",")))
		}
	case "show":
		if len(pos) != 1 {
			fmt.Fprintln(stderr, "jam assistant-spec show: expected one assistant spec name")
			return 2
		}
		a, err := c.GetAssistantSpec(pos[0])
		if err != nil {
			fmt.Fprintln(stderr, "jam:", err)
			return 1
		}
		out, err := yaml.Marshal(a)
		if err != nil {
			fmt.Fprintln(stderr, "jam:", err)
			return 1
		}
		stdout.Write(out)
	}
	return 0
}

// assistantDuties is the duties that are on, comma-separated ("none" for none).
func assistantDuties(d jam.AssistantDuties) string {
	var on []string
	for _, x := range []struct {
		name string
		on   bool
	}{{"triage", d.Triage}, {"focus", d.Focus}, {"links", d.Links}} {
		if x.on {
			on = append(on, x.name)
		}
	}
	return cmpOrNone(strings.Join(on, ","))
}

func cmpOrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
