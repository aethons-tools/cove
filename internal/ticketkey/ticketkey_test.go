package ticketkey

import (
	"errors"
	"testing"
)

func TestParseGitHub(t *testing.T) {
	for _, c := range []struct {
		key  string
		repo string
		n    int
		ok   bool
	}{
		{"acme/board#12", "acme/board", 12, true},
		{"Acme-Co/board.go#1", "acme-co/board.go", 1, true}, // canonical: lowercased (F16)
		{"a_b/c-d#999999", "a_b/c-d", 999999, true},
		{"acme/board#007", "acme/board", 7, true},         // canonical: no leading zeros (F16)
		{"#12", "", 0, false},                             // a bare #N is not a Jam key
		{"AET-42", "", 0, false},                          // a Linear key
		{"acme/board#", "", 0, false},                     // no number
		{"acme/board#0", "", 0, false},                    // issue numbers start at 1
		{"acme/board#000", "", 0, false},                  // still zero
		{"acme/board#x1", "", 0, false},                   // not a number
		{"acme#12", "", 0, false},                         // no repo
		{"acme/board/x#12", "", 0, false},                 // a path, not owner/repo
		{"acme/..#12", "", 0, false},                      // would walk the URL path
		{"../board#12", "", 0, false},                     // would walk the URL path
		{"acme/board#12 ", "", 0, false},                  // trailing space
		{"acme/bo ard#12", "", 0, false},                  // space
		{"acme/board#99999999999999999999", "", 0, false}, // overflows int
	} {
		repo, n, err := ParseGitHub(c.key)
		if c.ok != (err == nil) || repo != c.repo || n != c.n {
			t.Errorf("ParseGitHub(%q) = %q, %d, %v; want %q, %d, ok=%v", c.key, repo, n, err, c.repo, c.n, c.ok)
		}
		if err != nil && !errors.Is(err, ErrGitHub) {
			t.Errorf("ParseGitHub(%q) error %v is not ErrGitHub", c.key, err)
		}
		if IsGitHub(c.key) != c.ok {
			t.Errorf("IsGitHub(%q) = %v", c.key, !c.ok)
		}
	}
	if ErrGitHub.Error() != "github ticket key must be owner/repo#<n>" {
		t.Fatalf("ErrGitHub text = %q", ErrGitHub.Error())
	}
}

func TestGitHubBuildsAKeyThatParses(t *testing.T) {
	k := GitHub("acme/board", 7)
	if k != "acme/board#7" {
		t.Fatalf("GitHub = %q", k)
	}
	if repo, n, err := ParseGitHub(k); err != nil || repo != "acme/board" || n != 7 {
		t.Fatalf("round trip = %q %d %v", repo, n, err)
	}
	if k := GitHub("Acme/Board", 7); k != "acme/board#7" {
		t.Fatalf("GitHub with mixed case = %q; want canonical acme/board#7", k)
	}
}

// F16: every spelling of one issue maps to one canonical key (and so one
// ticket channel).
func TestCanonicalMapsVariantsToOneKey(t *testing.T) {
	for _, k := range []string{
		"acme/board#7", "acme/board#007", "Acme/Board#7", "ACME/BOARD#0007",
	} {
		got, err := Canonical(k)
		if err != nil || got != "acme/board#7" {
			t.Errorf("Canonical(%q) = %q, %v; want acme/board#7", k, got, err)
		}
	}
	for _, k := range []string{"AET-42", "#7", "acme/board#0", "acme/..#7"} {
		if got, err := Canonical(k); err == nil || !errors.Is(err, ErrGitHub) || got != "" {
			t.Errorf("Canonical(%q) = %q, %v; want ErrGitHub", k, got, err)
		}
	}
}

func TestValidRepo(t *testing.T) {
	for repo, ok := range map[string]bool{
		"acme/board": true, "a.b/c_d-e": true, "Acme/Board": true,
		"": false, "acme": false, "acme/": false, "/board": false, "acme/board/x": false,
		"acme/..": false, "./board": false, "acme/...": false, "acme/bo ard": false,
	} {
		if err := ValidRepo(repo); (err == nil) != ok {
			t.Errorf("ValidRepo(%q) = %v; want ok=%v", repo, err, ok)
		} else if err != nil && !errors.Is(err, ErrRepo) {
			t.Errorf("ValidRepo(%q) error %v is not ErrRepo", repo, err)
		}
	}
	if ErrRepo.Error() != "github repo must be owner/name" {
		t.Fatalf("ErrRepo text = %q", ErrRepo.Error())
	}
}

func TestValidProject(t *testing.T) {
	for project, ok := range map[string]bool{
		"group/name": true, "Group/Sub/Name": true, "a.b/c_d-e/f": true, "g/s1/s2/s3/name": true,
		"": false, "group": false, "group/": false, "/name": false, "group//name": false,
		"group/./name": false, "group/../name": false, "../name": false, "group/..": false,
		"group/na me": false, "group/name#1": false,
	} {
		if err := ValidProject(project); (err == nil) != ok {
			t.Errorf("ValidProject(%q) = %v; want ok=%v", project, err, ok)
		} else if err != nil && !errors.Is(err, ErrProject) {
			t.Errorf("ValidProject(%q) error %v is not ErrProject", project, err)
		}
	}
}

func TestParseGitLab(t *testing.T) {
	for _, c := range []struct {
		key     string
		project string
		iid     int
		ok      bool
	}{
		{"group/name#12", "group/name", 12, true},
		{"Group/Sub/Name#007", "group/sub/name", 7, true}, // canonical: lowercased, no leading zeros
		{"a/b/c/d/e#1", "a/b/c/d/e", 1, true},
		{"group#12", "", 0, false},         // one segment
		{"group//name#12", "", 0, false},   // empty segment
		{"group/./name#12", "", 0, false},  // dot segment
		{"group/../name#12", "", 0, false}, // would walk the URL path
		{"group/name#0", "", 0, false},
		{"group/name#", "", 0, false},
		{"group/name", "", 0, false},
		{"AET-42", "", 0, false},
		{"group/name#12 ", "", 0, false},
	} {
		project, iid, err := ParseGitLab(c.key)
		if c.ok != (err == nil) || project != c.project || iid != c.iid {
			t.Errorf("ParseGitLab(%q) = %q, %d, %v; want %q, %d, ok=%v", c.key, project, iid, err, c.project, c.iid, c.ok)
		}
		if err != nil && !errors.Is(err, ErrGitLab) {
			t.Errorf("ParseGitLab(%q) error %v is not ErrGitLab", c.key, err)
		}
		if IsGitLab(c.key) != c.ok {
			t.Errorf("IsGitLab(%q) = %v", c.key, !c.ok)
		}
	}
}

func TestGitLabRoundTrip(t *testing.T) {
	k := GitLab("Group/Sub/Name", 7)
	if k != "group/sub/name#7" {
		t.Fatalf("GitLab = %q", k)
	}
	if p, iid, err := ParseGitLab(k); err != nil || p != "group/sub/name" || iid != 7 {
		t.Fatalf("round trip = %q %d %v", p, iid, err)
	}
	for _, v := range []string{"group/sub/name#7", "Group/Sub/Name#007", "GROUP/SUB/NAME#0007"} {
		if got, err := Canonical(v); err != nil || got != k {
			t.Errorf("Canonical(%q) = %q, %v; want %q", v, got, err, k)
		}
	}
	for _, v := range []string{"group#7", "group//name#7", "group/../name#7", "group/name#0"} {
		if got, err := Canonical(v); err == nil || got != "" {
			t.Errorf("Canonical(%q) = %q, %v; want an error", v, got, err)
		}
	}
}
