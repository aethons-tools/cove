package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tempOut is a file standing in for stdout or stderr; read returns what was
// written to it.
func tempOut(t *testing.T) (f *os.File, read func() string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, func() string {
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

// noEnv fails the test if anything reads the environment: -h and an unknown
// argument must start nothing (COV-530).
func noEnv(t *testing.T) func(string) string {
	return func(k string) string {
		t.Errorf("read %s: the command started", k)
		return ""
	}
}

func TestDispatchHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		stdout, out := tempOut(t)
		stderr, errOut := tempOut(t)
		if code := dispatch([]string{arg}, noEnv(t), stdout, stderr); code != 0 {
			t.Errorf("%s: exit %d, want 0", arg, code)
		}
		if !strings.HasPrefix(out(), "usage: jam-studio-agent") {
			t.Errorf("%s: stdout = %q, want the usage", arg, out())
		}
		if errOut() != "" {
			t.Errorf("%s: stderr = %q", arg, errOut())
		}
	}
}

func TestDispatchUnknownArgument(t *testing.T) {
	for _, arg := range []string{"-v", "--version", "run"} {
		stdout, out := tempOut(t)
		stderr, errOut := tempOut(t)
		if code := dispatch([]string{arg}, noEnv(t), stdout, stderr); code == 0 {
			t.Errorf("%s: exit 0, want non-zero", arg)
		}
		if out() != "" {
			t.Errorf("%s: stdout = %q", arg, out())
		}
		if !strings.Contains(errOut(), `unknown argument "`+arg+`"`) {
			t.Errorf("%s: stderr = %q", arg, errOut())
		}
	}
}

// A second agent started beside a live one exits with an error before it
// connects, and leaves the live socket alone.
func TestRunRefusesBesideALiveAgent(t *testing.T) {
	dir, err := os.MkdirTemp("", "as") // short: a unix socket path is bounded
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	old := agentSocketPath
	agentSocketPath = sock
	t.Cleanup(func() { agentSocketPath = old })

	prompt := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(prompt, []byte("do the work"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"JAM_RUNTIME_ADDR": "127.0.0.1:1", "JAM_IDENTITY_TOKEN": "tok", "JAM_LAUNCH_SECRET": "sec",
		"JAM_AGENT_PROMPT_FILE": prompt,
	}
	stdout, _ := tempOut(t)
	stderr, errOut := tempOut(t)
	if code := dispatch(nil, func(k string) string { return env[k] }, stdout, stderr); code == 0 {
		t.Fatal("exit 0 beside a live agent")
	}
	if !strings.Contains(errOut(), "another agent is live") {
		t.Fatalf("stderr = %q", errOut())
	}
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("the live socket was touched: %v", err)
	}
}
