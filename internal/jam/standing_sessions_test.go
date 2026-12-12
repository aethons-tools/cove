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
