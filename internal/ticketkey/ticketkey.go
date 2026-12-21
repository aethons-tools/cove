// Package ticketkey validates and builds the ticket keys Jam stores for
// GitHub issues ("owner/repo#<n>") and GitLab issues ("group/sub/project#<iid>",
// the project's full path). Linear keys ("AET-42") are opaque to it.
// It imports only the standard library so internal/jam and the trackers can
// both use it.
//
// Keys are canonical: the repo or project path lowercased (GitHub and GitLab
// treat them case-insensitively) and the number without leading zeros, so every
// spelling of one issue maps to one key — and one ticket channel.
package ticketkey

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var (
	// ErrGitHub is the fixed refusal for a malformed GitHub ticket key.
	ErrGitHub = errors.New("github ticket key must be owner/repo#<n>")
	// ErrRepo is the fixed refusal for a malformed GitHub repo.
	ErrRepo = errors.New("github repo must be owner/name")
	// ErrOtherRepo is the fixed refusal for a GitHub ticket key on a repo
	// other than the tracker's: nothing can be delivered there.
	ErrOtherRepo = errors.New("github ticket key is not on the tracker's repo")
	// ErrGitLab is the fixed refusal for a malformed GitLab ticket key.
	ErrGitLab = errors.New("gitlab ticket key must be group/project#<iid>")
	// ErrProject is the fixed refusal for a malformed GitLab project path.
	ErrProject = errors.New("gitlab project must be a full path, group/project or group/subgroup/project")

	githubKey = regexp.MustCompile(`^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([0-9]+)$`)
	repoRE    = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)$`)
	gitlabKey = regexp.MustCompile(`^([A-Za-z0-9_./-]+)#([0-9]+)$`)
	segmentRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// ValidRepo checks an "owner/name" repo. A segment made only of dots is
// refused: GitHub allows none, and "." or ".." would walk an API URL path.
func ValidRepo(repo string) error {
	m := repoRE.FindStringSubmatch(repo)
	if m == nil || onlyDots(m[1]) || onlyDots(m[2]) {
		return ErrRepo
	}
	return nil
}

func onlyDots(s string) bool { return strings.Trim(s, ".") == "" }

// ParseGitHub splits "owner/repo#<n>" into its canonical (lowercased) repo
// and issue number (n >= 1).
func ParseGitHub(key string) (repo string, n int, err error) {
	m := githubKey.FindStringSubmatch(key)
	if m == nil || ValidRepo(m[1]) != nil {
		return "", 0, ErrGitHub
	}
	n, err = strconv.Atoi(m[2])
	if err != nil || n < 1 {
		return "", 0, ErrGitHub
	}
	return strings.ToLower(m[1]), n, nil
}

// IsGitHub reports whether key is a well-formed GitHub ticket key.
func IsGitHub(key string) bool {
	_, _, err := ParseGitHub(key)
	return err == nil
}

// GitHub builds the canonical ticket key of issue n in repo.
func GitHub(repo string, n int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(n)
}

// ValidProject checks a GitLab project's full path: two or more segments
// (a group, any subgroups, the project), none empty or made only of dots
// ("." or ".." would walk an API URL path).
func ValidProject(project string) error {
	segs := strings.Split(project, "/")
	if len(segs) < 2 {
		return ErrProject
	}
	for _, s := range segs {
		if !segmentRE.MatchString(s) || onlyDots(s) {
			return ErrProject
		}
	}
	return nil
}

// ParseGitLab splits "group/project#<iid>" into its canonical (lowercased)
// project path and issue iid (iid >= 1).
func ParseGitLab(key string) (project string, iid int, err error) {
	m := gitlabKey.FindStringSubmatch(key)
	if m == nil || ValidProject(m[1]) != nil {
		return "", 0, ErrGitLab
	}
	iid, err = strconv.Atoi(m[2])
	if err != nil || iid < 1 {
		return "", 0, ErrGitLab
	}
	return strings.ToLower(m[1]), iid, nil
}

// IsGitLab reports whether key is a well-formed GitLab ticket key. A GitHub
// key is one too (a two-segment path): the connection's kind says which.
func IsGitLab(key string) bool {
	_, _, err := ParseGitLab(key)
	return err == nil
}

// GitLab builds the canonical ticket key of issue iid in project.
func GitLab(project string, iid int) string {
	return strings.ToLower(project) + "#" + strconv.Itoa(iid)
}

// Canonical returns key's canonical spelling, GitHub's or GitLab's
// ("Acme/Board#007" → "acme/board#7", "Grp/Sub/Proj#7" → "grp/sub/proj#7"),
// or ErrGitHub if key is neither form.
func Canonical(key string) (string, error) {
	if repo, n, err := ParseGitHub(key); err == nil {
		return GitHub(repo, n), nil
	}
	project, iid, err := ParseGitLab(key)
	if err != nil {
		return "", ErrGitHub
	}
	return GitLab(project, iid), nil
}

// COV-890 test: a Go-only change.
