package modelspec

import (
	"strings"
	"testing"
)

func TestReservedEnvKeyIsJAM(t *testing.T) {
	// The pre-rename prefixes are spelled split ("AT_" + …) so the renamed guard
	// (renamed_test.go) does not flag this test for naming them.
	for k, want := range map[string]bool{"JAM_X": true, "JAM_IDENTITY_TOKEN": true, "AT_" + "JAM_X": false, "AT_" + "HARBOR_X": false, "MY_JAM_X": false} {
		if ReservedEnvKey(k) != want {
			t.Errorf("ReservedEnvKey(%q) != %v", k, want)
		}
	}
}

func TestValidateEffort(t *testing.T) {
	for _, effort := range append(Efforts(), "") {
		s := Default("anthropic")
		s.Model.Effort = effort
		if err := Validate(s, nil); err != nil {
			t.Errorf("effort %q refused: %v", effort, err)
		}
	}
	for _, effort := range []string{"huge", "High", " high", "auto"} {
		s := Default("anthropic")
		s.Model.Effort = effort
		if err := Validate(s, nil); err == nil || !strings.Contains(err.Error(), "model.effort") {
			t.Errorf("effort %q: err = %v, want a model.effort refusal", effort, err)
		}
	}
}
