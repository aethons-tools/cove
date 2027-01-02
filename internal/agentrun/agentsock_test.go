package agentrun

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"testing"
)

// A second agent must not take a live agent's socket: serveAgentSocket
// refuses, and the live socket keeps answering (COV-530).
func TestServeAgentSocketRefusesLiveSocket(t *testing.T) {
	sock := shortSock(t)
	w := New(Config{TurnIO: &fakeTurnIO{}}, nil)
	stop, err := serveAgentSocket(sock, w.agentSocketHandler(), w.log)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	before, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if !AgentSocketLive(sock) {
		t.Fatal("a served socket is not live")
	}
	if _, err := serveAgentSocket(sock, http.NotFoundHandler(), w.log); !errors.Is(err, ErrAgentSocketLive) {
		t.Fatalf("second serve: err = %v, want ErrAgentSocketLive", err)
	}
	after, err := os.Stat(sock)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("the live socket was replaced or removed: %v", err)
	}
	if _, err := DialAgentSocket(sock).Turn(context.Background()); err != nil {
		t.Fatalf("the live agent stopped answering: %v", err)
	}
}

// A stale socket file (no one listening) is replaced.
func TestServeAgentSocketReplacesStaleSocket(t *testing.T) {
	sock := shortSock(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close() // the file stays; nothing answers
	if AgentSocketLive(sock) {
		t.Fatal("a stale socket is live")
	}
	if AgentSocketLive(sock + ".missing") {
		t.Fatal("a missing socket is live")
	}
	w := New(Config{TurnIO: &fakeTurnIO{}}, nil)
	stop, err := serveAgentSocket(sock, w.agentSocketHandler(), w.log)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	defer stop()
	if _, err := DialAgentSocket(sock).Turn(context.Background()); err != nil {
		t.Fatalf("the new socket does not answer: %v", err)
	}
}
