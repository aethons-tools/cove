package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/cli"
)

// The global flags' documented values (manual: commands/jam/command-syntax.adoc,
// "Global flags").
var (
	logModes  = []string{"attended", "unattended"}
	logLevels = map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}
)

// commandGroups are the commands that take a subcommand, keyed by the command
// path, so `jam <group> -h` lists the subcommands instead of failing. mint
// answers -h itself.
var commandGroups = map[string][]string{
	"destination":          {"list"},
	"attention":            {"list"},
	"manager":              {"add", "list", "rotate", "revoke"},
	"model-spec":           {"list", "show"},
	"assistant-spec":       {"list", "show"},
	"role":                 {"list", "inspect", "images"},
	"project":              {"list", "member", "escalation", "chat-service"},
	"project member":       {"list"},
	"project escalation":   {"list"},
	"project chat-service": {"show"},
	"user":                 {"list", "show", "oidc"},
	"account":              {"list", "add", "link", "unlink"},
	"room":                 {"list"},
	"connection":           {"list"},
	"kit":                  {"list", "show", "versions", "diff", "import", "track", "untrack", "sync"},
	"config":               {"write", "diff", "sync", "status"},
	"pool":                 {"add", "list"},
	"studio":               {"raise", "list", "status", "upgrade", "teardown", "inspect", "share", "unshare", "access"},
	"cove":                 {"raise", "list", "status", "upgrade", "teardown", "inspect", "share", "unshare", "access"},
	"standing":             {"list", "reset", "upgrade"},
	"egress":               {"show"},
	"context":              {"show"},
	"session":              {"request", "list", "release"},
	"push":                 {"keygen"},
	"vscode":               {"install"},
}

// withGlobals wraps a command so the global flags apply to it: it checks
// --log-mode and --log-level, makes the run's logger (slog.Default while the
// command runs) and answers -h on a command group. Only the command name and
// exit code are logged: arguments can hold a token.
func withGlobals(c cli.Command, getenv func(string) string) cli.Command {
	run := c.Run
	c.Run = func(args []string, g cli.Globals, stdout, stderr io.Writer) int {
		if g.LogMode != "" && !slices.Contains(logModes, g.LogMode) {
			fmt.Fprintf(stderr, "jam: invalid --log-mode %q: want attended or unattended\n", g.LogMode)
			return 2
		}
		if _, ok := logLevels[g.LogLevel]; g.LogLevel != "" && !ok {
			fmt.Fprintf(stderr, "jam: invalid --log-level %q: want debug, info, warn or error\n", g.LogLevel)
			return 2
		}
		if groupHelp(c, args, stdout) {
			return 0
		}
		if g.DryRun && !dryRunCommands[dryRunPath(c.Name, args)] {
			fmt.Fprintf(stderr, "jam: --dry-run: jam %s doesn't support it (only update, config sync, studio teardown and revoke do)\n", dryRunPath(c.Name, args))
			return 2
		}
		if c.Name == "serve" {
			// A running Jam keeps its plain-text stderr log unless asked
			// otherwise, and no unrotated debug file grows beside it.
			g.LogMode = firstNonEmpty(g.LogMode, getenv("JAM_LOG_MODE"), "attended")
			g.NoLogFile = true
		}
		lg, closeLog := commandLogger(g, getenv, profileOf(args), stderr)
		defer closeLog()
		prev := slog.Default()
		slog.SetDefault(lg)
		defer slog.SetDefault(prev)
		lg.Debug("jam command", "command", c.Name, "version", version, "dry_run", g.DryRun)
		code := run(args, g, stdout, stderr)
		lg.Debug("jam command done", "command", c.Name, "exit", code)
		return code
	}
	return c
}

// groupHelp prints the subcommands of a command group to stdout when args
// asks for help before naming a subcommand, reporting whether it did.
func groupHelp(c cli.Command, args []string, stdout io.Writer) bool {
	path := c.Name
	subs, ok := commandGroups[path]
	if !ok {
		return false
	}
	for len(args) > 0 {
		switch args[0] {
		case "-h", "-help", "--help":
			fmt.Fprintf(stdout, "Usage of %s:\n  jam %s <subcommand> [flags] [args]\n\n", path, path)
			if path == c.Name {
				fmt.Fprintf(stdout, "%s\n\n", c.Brief)
			}
			fmt.Fprintf(stdout, "subcommands: %s\nRun `jam %s <subcommand> -h` to list a subcommand's flags.\n", strings.Join(subs, ", "), path)
			return true
		}
		next, ok := commandGroups[path+" "+args[0]]
		if !ok {
			return false
		}
		path, subs, args = path+" "+args[0], next, args[1:]
	}
	return false
}

// profileOf is the profile a command's arguments name with --app, else the
// default one.
func profileOf(args []string) string {
	for i, a := range args {
		if a == "--" {
			break
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "app" {
			continue
		}
		if !hasValue && i+1 < len(args) {
			value = args[i+1]
		}
		if validateApp(value) == nil {
			return value
		}
	}
	return defaultApp
}

// logFilePath is the debug log file of a profile: $XDG_CACHE_HOME/jam/<profile>.log,
// else ~/.cache/jam/<profile>.log ("" when no home directory resolves).
func logFilePath(profile string) string {
	dir := os.Getenv("XDG_CACHE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".cache")
	}
	return filepath.Join(dir, "jam", profile+".log")
}

// commandLogger makes a run's logger from the global flags (JAM_LOG_MODE and
// JAM_LOG_LEVEL stand in for an unset one): text on stderr when attended, JSON
// when unattended, at --log-level (default info); and, unless --no-log-file,
// JSON at debug level appended to the profile's log file. A log file that
// can't be opened is skipped with a warning; the command still runs.
func commandLogger(g cli.Globals, getenv func(string) string, profile string, stderr io.Writer) (*slog.Logger, func()) {
	level := logLevels[firstNonEmpty(g.LogLevel, getenv("JAM_LOG_LEVEL"), "info")]
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler
	if attendedLog(firstNonEmpty(g.LogMode, getenv("JAM_LOG_MODE")), stderr) {
		h = slog.NewTextHandler(stderr, opts)
	} else {
		h = slog.NewJSONHandler(stderr, opts)
	}
	closeLog := func() {}
	if path := logFilePath(profile); !g.NoLogFile && path != "" {
		f, err := openLogFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "jam: warning: not writing the log file: %v (--no-log-file turns it off)\n", err)
		} else {
			h = slog.NewMultiHandler(h, slog.NewJSONHandler(f, &slog.HandlerOptions{Level: slog.LevelDebug}))
			closeLog = func() { f.Close() }
		}
	}
	return slog.New(h), closeLog
}

// attendedLog reports whether a run logs for a person: --log-mode attended,
// or no mode and stderr is a terminal.
func attendedLog(mode string, stderr io.Writer) bool {
	switch mode {
	case "attended":
		return true
	case "unattended":
		return false
	}
	f, ok := stderr.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func openLogFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
