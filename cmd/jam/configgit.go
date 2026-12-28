package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/cli"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminclient"
	"github.com/aethons-tools/cove/internal/jam/configtar"
	"github.com/aethons-tools/cove/internal/jam/linediff"
	"github.com/aethons-tools/cove/internal/textesc"
)

// configStdin is the apply prompt's input (tests swap it).
var configStdin io.Reader = os.Stdin

// cmdConfig keeps a Jam's configuration in git: `config write <dir> [--all]`,
// `config diff [--dir <path> | --git <src>]` (neither: the followed repo, planned
// only), `config sync`, `config status`.
func cmdConfig(args []string, g cli.Globals, stdout, stderr io.Writer) int {
	const usage = "jam config: expected write <dir> [--all] [--force] | diff [--dir <path> | --git <src>] | sync [--yes] | status"
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "write", "diff", "sync", "status":
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet("config "+sub, flag.ContinueOnError)
	client := clientFlags(fs, stderr)
	none := ""
	no := false
	all, yes, force := &no, &no, &no
	dir, git := &none, &none
	switch sub {
	case "write":
		all = fs.Bool("all", false, "write every live object, not only the managed ones")
		force = fs.Bool("force", false, "allow a directory outside a git working tree")
	case "diff":
		dir = fs.String("dir", "", "the config checkout to plan against the Jam")
		git = fs.String("git", "", "a config source <repo>[//<dir>]@<ref> to plan (default: the followed repo)")
	case "sync":
		yes = fs.Bool("yes", false, "apply without the confirmation prompt")
	}
	pos, code, ok := cli.ParseFlags(fs, rest, stdout, stderr)
	if !ok {
		return code
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "jam config %s: %v\n", sub, err)
		return 1
	}
	if sub == "write" {
		if len(pos) != 1 {
			fmt.Fprintln(stderr, "jam config write: expected one <dir>")
			return 2
		}
		c, err := client()
		if err != nil {
			return fail(err)
		}
		target := pos[0]
		abs, err := filepath.Abs(target)
		if err != nil {
			return fail(err)
		}
		if !*force && !insideGitWorkTree(abs) {
			return fail(fmt.Errorf("%s is not inside a git working tree (use --force to write anyway)", target))
		}
		exp, err := c.ConfigExportTree(*all)
		if err != nil {
			return fail(err)
		}
		if err := jam.WriteConfigTree(target, exp); err != nil {
			return fail(err)
		}
		n := len(exp.Files)
		for _, files := range exp.Kits {
			n += len(files)
		}
		fmt.Fprintf(stdout, "wrote %d files to %s (removed %d); review with git diff\n", n, target, len(exp.Remove))
		return 0
	}
	if len(pos) != 0 {
		fmt.Fprintf(stderr, "jam config %s: unexpected argument %q\n", sub, pos[0])
		return 2
	}
	if *dir != "" && *git != "" {
		fmt.Fprintf(stderr, "jam config %s: --dir and --git are mutually exclusive\n", sub)
		return 2
	}
	c, err := client()
	if err != nil {
		return fail(err)
	}
	if sub == "status" {
		s, err := c.ConfigFollow()
		if err != nil {
			return fail(err)
		}
		printConfigFollow(stdout, s)
		return 0
	}
	t := configTarget{source: *git}
	if *dir != "" {
		if t.tree, err = configtar.Pack(*dir); err != nil {
			return fail(err)
		}
	}
	res, err := t.diff(c)
	if err != nil {
		return fail(err)
	}
	printConfigSource(stdout, res)
	printConfigPlan(stdout, res.Plan)
	if len(res.Plan.Refusals) > 0 {
		return 1
	}
	if sub == "diff" {
		return 0
	}
	n := jam.ConfigChanges(res.Plan)
	word := "changes"
	if n == 1 {
		word = "change"
	}
	if g.DryRun {
		fmt.Fprintf(stdout, "dry run: would apply %d %s\n", n, word)
		return 0
	}
	// A plan with nothing to change still applies, without a prompt: the
	// server's metadata-only write refreshes stale marks (after a config
	// write, say) and, from git, the tracked commits.
	if n > 0 && !*yes {
		fmt.Fprintf(stdout, "Apply %d %s? [y/N] ", n, word)
		line, _ := bufio.NewReader(configStdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stderr, "aborted")
			return 1
		}
	}
	applied, err := c.ConfigSync(res.Plan.Digest)
	if err != nil {
		return fail(err)
	}
	if !applied.Applied || n == 0 {
		fmt.Fprintln(stdout, "nothing to apply")
		return 0
	}
	k := applied.Counts
	fmt.Fprintf(stdout, "applied: %d created, %d updated, %d deleted, %d adopted, %d forgotten\n",
		k[jam.ConfigCreate], k[jam.ConfigUpdate], k[jam.ConfigDelete], k[jam.ConfigAdopt], k[jam.ConfigForget])
	for _, c := range applied.Cutovers {
		fmt.Fprintln(stdout, jam.CutoverLine(c))
	}
	return 0
}

// configTarget is what a diff plans: a packed --dir tree, a --git source, or
// (neither) the followed repo. Sync plans the followed repo, then applies it.
type configTarget struct {
	tree   []byte
	source string
}

func (t configTarget) diff(c *adminclient.Client) (jam.ConfigApplyResult, error) {
	if t.tree != nil {
		return c.ConfigDiff(t.tree)
	}
	return c.ConfigDiffSource(t.source)
}

// printConfigFollow prints the follower's status, one field a line.
func printConfigFollow(w io.Writer, s jam.ConfigFollowStatus) {
	fmt.Fprintf(w, "state: %s\n", s.State)
	if s.Source != "" {
		fmt.Fprintf(w, "source: %s\n", s.Source)
	}
	if s.Head != "" {
		fmt.Fprintf(w, "head: %s\n", jam.ShortConfigCommit(s.Head))
	}
	if s.Applied != "" {
		fmt.Fprintf(w, "applied: %s\n", jam.ShortConfigCommit(s.Applied))
	}
	if !s.CheckedAt.IsZero() {
		fmt.Fprintf(w, "checked: %s\n", s.CheckedAt.Local().Format(time.DateTime))
	}
	if s.Error != "" {
		fmt.Fprintf(w, "error: %s\n", s.Error)
	}
}

// printConfigSource names the git source and commit a run planned.
func printConfigSource(w io.Writer, res jam.ConfigApplyResult) {
	if res.Commit != "" {
		fmt.Fprintf(w, "config %s @ %s\n", res.Source, jam.ShortConfigCommit(res.Commit))
	}
}

// printLineDiff prints Jam's canonical form against the repo's as a compact
// line diff, or both in full when too large to diff.
func printLineDiff(w io.Writer, before, after string, indent func(string) string) {
	lines, tooLarge := linediff.Diff(before, after)
	if tooLarge {
		fmt.Fprintf(w, "  jam:\n%s\n  repo:\n%s\n", indent(before), indent(after))
		return
	}
	fmt.Fprintf(w, "  --- jam\n  +++ repo\n")
	for _, l := range lines {
		if l.Op == "…" {
			fmt.Fprintf(w, "  … %s\n", l.Text)
		} else {
			fmt.Fprintf(w, "  %s%s\n", l.Op, l.Text)
		}
	}
}

// insideGitWorkTree reports whether dir or an ancestor holds a .git.
func insideGitWorkTree(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// printConfigPlan renders a plan: one line per changed object, under it
// what the apply overwrites (an update's Jam → repo line diff, a kit's
// version diff) or deletes (Jam's side), then the unchanged count, unmanaged
// objects, the serve-config state, refusals.
func printConfigPlan(w io.Writer, p jam.ConfigPlan) {
	for _, ks := range p.KitSources {
		fmt.Fprintf(w, "kit-source  %s  %s @ %s\n", ks.Path, ks.Source, jam.ShortConfigCommit(ks.Commit))
	}
	unchanged := 0
	indent := func(s string) string {
		s = strings.TrimRight(s, "\n")
		return "    " + strings.ReplaceAll(s, "\n", "\n    ")
	}
	for _, op := range p.Ops {
		if op.Action == jam.ConfigUnchanged {
			unchanged++
			continue
		}
		if op.Summary != "" {
			fmt.Fprintf(w, "%s  %s %s  (%s)\n", op.Action, op.Kind, op.Name, op.Summary)
		} else {
			fmt.Fprintf(w, "%s  %s %s\n", op.Action, op.Kind, op.Name)
		}
		switch {
		case op.Kind == jam.ConfigKindKit && op.Diff != "":
			fmt.Fprintln(w, indent(textesc.Escape(op.Diff, true))) // kit.yml's line diff, then the files
		case op.Before == "": // a create: nothing in Jam to overwrite
		case op.After == "": // a delete: what Jam loses
			fmt.Fprintf(w, "  jam:\n%s\n  repo:\n    (not in the repo)\n", indent(op.Before))
		default: // an update: what it overwrites
			printLineDiff(w, op.Before, op.After, indent)
		}
	}
	for _, k := range p.Forget {
		fmt.Fprintf(w, "forget  %s %s  (mark only)\n", k.Kind, k.Name)
	}
	fmt.Fprintf(w, "%d unchanged\n", unchanged)
	if len(p.Unmanaged) > 0 {
		names := make([]string, 0, len(p.Unmanaged))
		for _, k := range p.Unmanaged {
			names = append(names, k.Kind+" "+k.Name)
		}
		sort.Strings(names)
		fmt.Fprintf(w, "unmanaged: %s\n", strings.Join(names, ", "))
	}
	sc := p.ServeConfig
	switch sc.State {
	case "differs":
		fmt.Fprintf(w, "serve-config: differs (restart to apply): %s\n", strings.Join(sc.Keys, ", "))
	case "":
	default:
		fmt.Fprintf(w, "serve-config: %s\n", sc.State)
	}
	if len(p.Warnings) > 0 {
		fmt.Fprintln(w, "warnings:")
		for _, wn := range p.Warnings {
			fmt.Fprintf(w, "  %s\n", wn)
		}
	}
	if len(p.Refusals) > 0 {
		fmt.Fprintln(w, "refused:")
		for _, r := range p.Refusals {
			fmt.Fprintf(w, "  %s\n", r)
		}
	}
}
