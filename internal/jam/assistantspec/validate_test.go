package assistantspec

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func valid() Spec {
	return Spec{
		Name:        "haiku-assistant",
		Model:       Model{ID: "claude-haiku-4-5-20251001"},
		Principal:   Principal{Credential: "anthropic"},
		Provider:    "vertex",
		ProviderEnv: map[string]string{"CLOUD_ML_REGION": "us-east5"},
		Duties:      Duties{Triage: true, Focus: true, Links: true},
		Timeouts:    Timeouts{Triage: "500ms", Focus: "10s", Links: "3s"},
		Note:        "the default assistant",
	}
}

func TestValidateAcceptsValid(t *testing.T) {
	if err := Validate(valid(), nil); err != nil {
		t.Fatalf("valid spec refused: %v", err)
	}
	minimal := Spec{Name: "a", Model: Model{ID: "m"}, Principal: Principal{Credential: "c"}, Provider: "anthropic", Duties: Duties{Links: true}}
	if err := Validate(minimal, nil); err != nil {
		t.Fatalf("minimal spec refused: %v", err)
	}
}

func TestValidateRefuses(t *testing.T) {
	for _, tc := range []struct {
		name string
		mut  func(*Spec)
		want string
	}{
		{"no name", func(s *Spec) { s.Name = "" }, "name is required"},
		{"no model", func(s *Spec) { s.Model.ID = " " }, "model.id is required"},
		{"no provider", func(s *Spec) { s.Provider = "" }, "provider is required"},
		{"bad provider", func(s *Spec) { s.Provider = "openai" }, `provider "openai" is not supported`},
		{"credential env", func(s *Spec) { s.ProviderEnv = map[string]string{"ANTHROPIC_API_KEY": "sk-secret"} }, `provider-env: "ANTHROPIC_API_KEY" carries a credential`},
		{"reserved env", func(s *Spec) { s.ProviderEnv = map[string]string{"JAM_X": "1"} }, `provider-env key "JAM_X" is reserved`},
		{"protected env", func(s *Spec) { s.ProviderEnv = map[string]string{"PATH": "x"} }, `provider-env: "PATH"`},
		{"no duty", func(s *Spec) { s.Duties = Duties{} }, "at least one of triage, focus or links"},
		{"timeout too short", func(s *Spec) { s.Timeouts.Triage = "100ms" }, `timeouts.triage "100ms"`},
		{"timeout too long", func(s *Spec) { s.Timeouts.Focus = "11s" }, `timeouts.focus "11s"`},
		{"timeout not a duration", func(s *Spec) { s.Timeouts.Links = "soon" }, `timeouts.links "soon"`},
		{"long note", func(s *Spec) { s.Note = strings.Repeat("x", MaxNote+1) }, "note is 301 bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := valid()
			tc.mut(&s)
			err := Validate(s, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "sk-secret") {
				t.Fatal("refusal echoes an env value")
			}
		})
	}
}

func TestValidateChecksPrincipal(t *testing.T) {
	want := errors.New("principal refused")
	if err := Validate(valid(), func(Principal) error { return want }); !errors.Is(err, want) {
		t.Fatalf("err = %v, want the principal check's own error", err)
	}
}

func TestTimeoutDefaults(t *testing.T) {
	s := valid()
	if got := s.Timeout(DutyTriage); got != 500*time.Millisecond {
		t.Fatalf("triage = %s", got)
	}
	s.Timeouts = Timeouts{}
	for duty, want := range map[string]time.Duration{DutyTriage: 3 * time.Second, DutyFocus: 10 * time.Second, DutyLinks: 3 * time.Second} {
		if got := s.Timeout(duty); got != want {
			t.Errorf("%s = %s, want %s", duty, got, want)
		}
	}
	s.Timeouts.Links = "1h" // refused by Validate: reads as the default
	if got := s.Timeout(DutyLinks); got != 3*time.Second {
		t.Fatalf("out-of-range links = %s", got)
	}
}
