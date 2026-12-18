package jam

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// A manual raise's label may not hold a "/": in a session target the first
// "/" ends the project, so such a label could never be addressed.
func TestRaiseManualRefusesSlashInLabel(t *testing.T) {
	_, _, _, _, err := RaiseManual(context.Background(), NewMemStore(), nil, nil, "jam/x", RaiseSpec{Role: "dev"})
	if err == nil || WriteStatus(err, 500) != http.StatusBadRequest || !strings.Contains(err.Error(), `may not contain "/"`) {
		t.Fatalf("raise labelled jam/x = %v", err)
	}
}

// A manual raise's label may not read as a short id (ident.IsShort, in any
// case or lenient spelling): the short id resolves first, so such a label
// could reach another session.
func TestRaiseManualRefusesShortIDLabel(t *testing.T) {
	for _, label := range []string{"ses_aa0003", "SES_AAOOO3", "chn_ab0012"} {
		// A label let through stops at the denied grant (409), not a raise.
		_, _, _, _, err := RaiseManual(context.Background(), NewMemStore(), &Supervisor{}, &fakeSessionAlloc{}, label, RaiseSpec{Role: "dev"})
		if err == nil || WriteStatus(err, 500) != http.StatusBadRequest || !strings.Contains(err.Error(), "can't look like a short id") {
			t.Errorf("raise labelled %s = %v", label, err)
		}
	}
}
