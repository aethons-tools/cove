package main

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminclient"
)

// dryRunCommands are the commands the global --dry-run applies to (manual:
// commands/jam/command-syntax.adoc, "Global flags"). Any other command refuses
// it rather than doing for real what was meant as a dry run.
var dryRunCommands = map[string]bool{
	"update": true, "config sync": true, "studio teardown": true, "cove teardown": true, "revoke": true,
}

// dryRunPath is the command path the global --dry-run is checked against: the
// command, with the subcommand for a command group.
func dryRunPath(name string, args []string) string {
	if _, ok := commandGroups[name]; ok && len(args) > 0 {
		return name + " " + args[0]
	}
	return name
}

// revokeDryRun prints what `jam revoke --id <id>` would remove, reading the
// identity but changing nothing. An identity the Jam doesn't have fails, as
// the revoke would.
func revokeDryRun(c *adminclient.Client, id string, stdout, stderr io.Writer) int {
	actors, err := c.Actors()
	if err != nil {
		fmt.Fprintln(stderr, "jam:", err)
		return 1
	}
	for _, a := range actors {
		if a.ID != id {
			continue
		}
		grants := make([]string, 0, len(a.Grants))
		for _, g := range a.Grants {
			grants = append(grants, g.Project+"/"+g.Role)
		}
		fmt.Fprintf(stdout, "would revoke %s (grants: %s)\n", id, cmp.Or(strings.Join(grants, ", "), "none"))
		return 0
	}
	fmt.Fprintf(stderr, "jam revoke: no identity %q\n", id)
	return 1
}

// teardownDryRun prints what `jam studio teardown <studio>` would tear down,
// reading the studios but changing nothing. It matches the studio as Jam does
// (jam.ResolveSession): by id, else by the label of a live session that isn't
// standing.
func teardownDryRun(c *adminclient.Client, ref string, stdout, stderr io.Writer) int {
	coves, err := c.ListCoves()
	if err != nil {
		fmt.Fprintln(stderr, "jam:", err)
		return 1
	}
	match := func(cv jam.CoveSummary) bool { return cv.ID == ref }
	if !slices.ContainsFunc(coves, match) {
		match = func(cv jam.CoveSummary) bool {
			return cv.Name == ref && cv.Phase != string(jam.PhaseGone) && cv.Kind != jam.SessionKindStanding
		}
	}
	for _, cv := range coves {
		if match(cv) {
			fmt.Fprintf(stdout, "would tear down %s (name=%s role=%s phase=%s)\n", cv.ID, cv.Name, cv.Role, cv.Phase)
			return 0
		}
	}
	fmt.Fprintf(stdout, "would tear down %s (Jam lists no such studio)\n", ref)
	return 0
}
