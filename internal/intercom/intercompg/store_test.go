package intercompg

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// A failed read logs under the step that failed, like the legacy log's
// reads, and a squawk whose parts don't decode keeps its id.
func TestLogReadNamesTheStep(t *testing.T) {
	cause := errors.New("boom")
	for _, c := range []struct {
		err  error
		want string
	}{
		{&readError{step: "query", err: cause}, `msg="intercompg: query" error=boom` + "\n"},
		{&readError{step: "scan", err: cause}, `msg="intercompg: scan" error=boom` + "\n"},
		{&readError{step: "parts", id: "sqk_1", err: cause}, `msg="intercompg: parts" error=boom id=sqk_1` + "\n"},
		{&readError{step: "rows", err: cause}, `msg="intercompg: rows" error=boom` + "\n"},
	} {
		var buf bytes.Buffer
		s := &Store{log: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{ReplaceAttr: dropTime}))}
		s.logRead(c.err)
		if got := strings.TrimPrefix(buf.String(), "level=ERROR "); got != c.want {
			t.Errorf("logRead(%v) logged %q, want %q", c.err, got, c.want)
		}
		if !errors.Is(c.err, cause) {
			t.Errorf("%v doesn't wrap its cause", c.err)
		}
	}
	if got := (&readError{step: "parts", id: "sqk_1", err: cause}).Error(); got != "parts of sqk_1: boom" {
		t.Errorf("Error() = %q", got)
	}
}

func dropTime(_ []string, a slog.Attr) slog.Attr {
	if a.Key == slog.TimeKey {
		return slog.Attr{}
	}
	return a
}
