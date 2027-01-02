package collabhttp

import (
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/collab"
	"github.com/aethons-tools/cove/internal/jam/collabwire"
)

// CloseUnexposed never closes the built-in IDE (it is never exposed), but a
// kit ide on another port, and an app port, follow the exposure set. SSH
// tunnels are not its business.
// 13337 (the former built-in IDE port) has no exemption: unexposed, it closes.
func TestCloseUnexposedClosesEveryUnexposedPreview(t *testing.T) {
	l := NewLive()
	closed := make(chan string, 8)
	add := func(name string, right collab.Right, port int, viaPreview bool) {
		l.add(&liveEntry{
			LiveConn: collabwire.LiveConn{Session: "ses_a", User: name, Since: time.Now()},
			right:    right, port: port, viaPreview: viaPreview,
			close: func() { closed <- name },
		})
	}
	add("ide", collab.Preview, 13337, true)
	add("app", collab.Preview, 8080, true)
	add("kit-ide", collab.SSH, 8443, true)
	add("sshd", collab.SSH, int(SSHPort), false)
	if n := l.CloseUnexposed("ses_a", nil); n != 3 {
		t.Fatalf("closed %d, want 3", n)
	}
	got := map[string]bool{}
	for range 3 {
		select {
		case name := <-closed:
			got[name] = true
		case <-time.After(time.Second):
			t.Fatal("closes did not run")
		}
	}
	if !got["ide"] || !got["app"] || !got["kit-ide"] {
		t.Fatalf("closed %v, want ide, app and kit-ide", got)
	}
}

// List orders connections that share a start and user by right, so grouped
// rows keep their order across refreshes.
func TestListTieBreaksByRight(t *testing.T) {
	l := NewLive()
	at := time.Now()
	for range 8 {
		for _, r := range []collab.Right{collab.SSH, collab.Preview} {
			l.add(&liveEntry{LiveConn: collabwire.LiveConn{Session: "ses_a", User: "usr_a", Since: at}, right: r})
		}
	}
	got := l.List("ses_a")
	for i, c := range got {
		if want := map[bool]string{true: "preview", false: "ssh"}[i < 8]; c.Right != want {
			t.Fatalf("List()[%d].Right = %q, want %q", i, c.Right, want)
		}
	}
}
