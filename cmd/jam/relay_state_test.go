package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/relay"
)

// What an older Jam's Discord relay kept in the relay state files — its
// cursors, its egress mark and its receipts — is dropped at start, each
// logged, with or without push (serve calls it before, and apart from, the
// push engine); push's and Linear's state stays.
func TestDropDiscordRelayState(t *testing.T) {
	dir := t.TempDir()
	cursorsPath, markersPath, receiptsPath := relayStatePaths(dir)
	cursors, err := newFileCursors(cursorsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range [][2]string{{"discord", "prj_a"}, {"discord", "prj_b"}, {"linear", "prj_a"}} {
		if err := cursors.SetIngress(k[0], k[1], "c"); err != nil {
			t.Fatal(err)
		}
	}
	markers, err := newFileMarkers(markersPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{"discord", "push"} {
		if err := markers.SetEgress(service, relay.EgressMark{LastSeq: 7}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(receiptsPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	if err := dropDiscordRelayState(dir, log); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(logs.String(), "dropped the Discord relay's"); got != 3 {
		t.Errorf("logged %d drops, want 3:\n%s", got, logs.String())
	}
	if _, err := os.Stat(receiptsPath); !os.IsNotExist(err) {
		t.Errorf("receipts file: %v, want it gone", err)
	}
	// Reopened from disk: only push's and Linear's state is left.
	cursors, _ = newFileCursors(cursorsPath)
	markers, _ = newFileMarkers(markersPath)
	if cursors.Ingress("discord", "prj_a") != "" || cursors.Ingress("discord", "prj_b") != "" || cursors.Ingress("linear", "prj_a") != "c" {
		t.Errorf("cursors = %v", cursors.m)
	}
	if markers.has("discord") || markers.Egress("push").LastSeq != 7 {
		t.Errorf("markers = %v", markers.m)
	}

	// Nothing left to drop: nothing logged, no error.
	logs.Reset()
	if err := dropDiscordRelayState(dir, log); err != nil {
		t.Fatal(err)
	}
	if logs.Len() != 0 {
		t.Errorf("logged %q, want nothing", logs.String())
	}
}

// A Jam that never kept relay state (no push, no files, or no state
// directory yet) drops nothing and gets no relay state files.
func TestDropDiscordRelayStateCreatesNothing(t *testing.T) {
	for name, dir := range map[string]string{
		"empty state dir":   t.TempDir(),
		"missing state dir": filepath.Join(t.TempDir(), "jam"),
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			if err := dropDiscordRelayState(dir, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
				t.Fatal(err)
			}
			if logs.Len() != 0 {
				t.Errorf("logged %q, want nothing", logs.String())
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("state dir has %v, want nothing", entries)
			}
		})
	}
}
