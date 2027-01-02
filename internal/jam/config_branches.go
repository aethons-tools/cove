package jam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5/plumbing/filemode"

	"github.com/aethons-tools/cove/internal/jam/configrepo"
)

// The config branch editor (the architecture book's config-branches.md): the admin
// console edits a branch of the followed config repo. A branch's workspace
// is a scratch MemStore holding its config tree, so the console's existing
// forms edit it; Save writes the scratch store back as one commit.

// ConfigBranches is the followed repo's branches as the editor sees them.
type ConfigBranches struct {
	Repo    *configrepo.Repo
	PRs     configrepo.PRs // the host's pull (GitHub) or merge (GitLab) requests; nil = none
	Dir     string         // the config dir in the repo ("" = its root)
	Fetcher KitFetcher     // fetches .source.yml kits while a branch loads
	Env     ConfigEnv      // the live planner's env (Followed, Follower)
	Live    Store
	Log     *slog.Logger

	mu         sync.Mutex
	workspaces map[string]*ConfigWorkspace
	// dropped are workspaces Drop forgot, kept until the branch loads again
	// so their open kit drafts carry over (carryDrafts).
	dropped map[string]*ConfigWorkspace
}

// ConfigWorkspace is one branch at Head, loaded into Store. A save moves
// Head; callers serialize use of one workspace with its Lock.
type ConfigWorkspace struct {
	Branch string
	Head   string // read with HeadNow while requests may run
	Store  *MemStore

	sync.Mutex // one request at a time on the workspace

	headMu sync.Mutex       // guards Head
	base   ConfigTreeExport // the rendering at Head: what a save diffs against
	seeded []string         // the live Jam-only projects seeded into Store, never rendered
}

// HeadNow is the workspace's head.
func (ws *ConfigWorkspace) HeadNow() string {
	ws.headMu.Lock()
	defer ws.headMu.Unlock()
	return ws.Head
}

func (ws *ConfigWorkspace) setHead(h string) {
	ws.headMu.Lock()
	ws.Head = h
	ws.headMu.Unlock()
}

// Workspace is branch's workspace: the cached one while the branch is still
// at its head, else loaded afresh. A branch whose tree does not plan is a
// 409 naming its refusals.
func (b *ConfigBranches) Workspace(ctx context.Context, branch string) (*ConfigWorkspace, error) {
	if branch == b.Repo.Branch {
		return nil, configrepo.ErrFollowedBranch
	}
	heads, err := b.Repo.Branches(ctx)
	if err != nil {
		return nil, err
	}
	head := ""
	for _, h := range heads {
		if h.Name == branch {
			head = h.Head
		}
	}
	if head == "" {
		b.forget(branch) // deleted on the host: nothing of it carries to a branch of the same name
		return nil, configrepo.ErrNoBranch
	}
	b.mu.Lock()
	prev, ok := b.workspaces[branch]
	if ok && prev.HeadNow() == head {
		b.mu.Unlock()
		return prev, nil
	}
	if !ok {
		prev = b.dropped[branch]
	}
	b.mu.Unlock()
	ws, err := b.load(ctx, branch)
	if err != nil {
		return nil, err
	}
	if prev != nil {
		b.carryDrafts(prev, ws)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.workspaces == nil {
		b.workspaces = map[string]*ConfigWorkspace{}
	}
	b.workspaces[branch] = ws
	delete(b.dropped, branch)
	return ws, nil
}

// Drop forgets branch's cached workspace; its open kit drafts carry over to
// the next one loaded.
func (b *ConfigBranches) Drop(branch string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ws, ok := b.workspaces[branch]; ok {
		b.dropLocked(ws)
	}
}

// DropWorkspace is Drop of ws only: a late failure on an older workspace of
// the branch never drops a newer one.
func (b *ConfigBranches) DropWorkspace(ws *ConfigWorkspace) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.workspaces[ws.Branch] == ws {
		b.dropLocked(ws)
	}
}

func (b *ConfigBranches) dropLocked(ws *ConfigWorkspace) {
	if b.dropped == nil {
		b.dropped = map[string]*ConfigWorkspace{}
	}
	b.dropped[ws.Branch] = ws
	delete(b.workspaces, ws.Branch)
}

// forget drops everything kept for branch, its drafts included: the branch
// is gone, or a new one of the same name begins.
func (b *ConfigBranches) forget(branch string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.workspaces, branch)
	delete(b.dropped, branch)
}

// carryDrafts copies from's open kit drafts into to, a fresh load of the
// same branch: a draft is never committed until it is published, so a
// reload would otherwise lose it. Version numbers restart with each load,
// so a draft is rebased onto its kit's current version, but only when that
// version holds the files the draft was opened from; a kit that changed on
// the branch since (a push, another tab's publish) loses the draft, logged,
// rather than having its change overwritten by a later publish.
func (b *ConfigBranches) carryDrafts(from, to *ConfigWorkspace) {
	from.Lock() // a request still running on the old workspace finishes first
	carried := from.Store.draftCarries()
	from.Unlock()
	for _, c := range carried {
		kit, ok := to.Store.GetKit(c.draft.Kit)
		switch {
		case c.baseTree == "":
			b.logDraftLost(to.Branch, c.draft.Kit, "its kit, base version or files are not all in the workspace")
			continue
		case !ok || kit.Trees[kit.Current] != c.baseTree:
			b.logDraftLost(to.Branch, c.draft.Kit, "its kit changed on the branch")
			continue
		}
		d := c.draft
		d.Base = kit.Current
		if err := to.Store.PutKitDraft(d, c.objs); err != nil {
			b.logDraftLost(to.Branch, c.draft.Kit, err.Error())
		}
	}
}

func (b *ConfigBranches) logDraftLost(branch, kit, why string) {
	if b.Log != nil {
		b.Log.Info("config branch: kit draft not carried over", "branch", branch, "kit", kit, "why", why)
	}
}

// Unchanged reports whether ws's config still renders as it did at its
// head: a refused write that changed nothing keeps the workspace (and its
// open kit drafts) as it is. Kit drafts are not rendered; a draft write is
// one PutKitDraft, which a refusal leaves as it was.
func (b *ConfigBranches) Unchanged(ws *ConfigWorkspace) bool {
	exp, err := renderWorkspace(ws.Store, ws.seeded)
	if err != nil {
		return false
	}
	ch := b.diff(ws.base, exp)
	return len(ch.Put) == 0 && len(ch.Delete) == 0
}

// planEnv is Env without the follower, for a branch's plans on a scratch
// store: they never touch it, and have no units and run no cutover.
func (b *ConfigBranches) planEnv() ConfigEnv {
	env := b.Env
	env.Follower, env.Conditions = nil, nil
	env.Cutover, env.ProjectUnits = nil, nil // a scratch store has no units, and runs no cutover
	return env
}

// mergeEnv is Env as Merge's check plans against the live Jam: as the
// follower plans, so it refuses what the follower would (the units'
// rules), but a dry run, which runs no cutover.
func (b *ConfigBranches) mergeEnv() ConfigEnv {
	env := b.Env
	env.Follower, env.Conditions, env.Cutover = nil, nil, nil
	return env
}

// load reads branch into a fresh scratch store.
func (b *ConfigBranches) load(ctx context.Context, branch string) (*ConfigWorkspace, error) {
	head, files, err := b.Repo.Files(ctx, branch)
	if err != nil {
		return nil, err
	}
	tree, err := b.treeOf(files)
	if err != nil {
		return nil, err
	}
	scratch, err := b.seededStore()
	if err != nil {
		return nil, err
	}
	src := b.Env.Followed
	src.Ref = branch
	_, err = ApplyConfigTree(ctx, scratch, b.Fetcher, tree, b.planEnv(), ConfigApplyOptions{Source: src, Commit: head, Now: time.Now()}, nil, "branch:"+branch)
	if errors.Is(err, ErrConfigRefused) {
		return nil, writeErr(http.StatusConflict, "branch %s does not plan: %s", branch, strings.TrimPrefix(err.Error(), ErrConfigRefused.Error()+":\n"))
	}
	if err != nil {
		return nil, err
	}
	seeded := b.stillSeeded(scratch)
	base, err := renderWorkspace(scratch, seeded)
	if err != nil {
		return nil, err
	}
	return &ConfigWorkspace{Branch: branch, Head: head, Store: scratch, base: base, seeded: seeded}, nil
}

// seededStore is a fresh scratch store holding an empty record of each live
// project no config repo manages (a Jam-only project), so a branch's
// accept-sessions-from can name one as it can on main. It only reads Live.
func (b *ConfigBranches) seededStore() (*MemStore, error) {
	st := NewMemStore()
	for _, n := range b.jamOnlyProjects() {
		if err := st.CreateProject(n); err != nil && !errors.Is(err, ErrProjectExists) {
			return nil, err
		}
	}
	return st, nil
}

// jamOnlyProjects is the live projects without a config mark.
func (b *ConfigBranches) jamOnlyProjects() []string {
	if b.Live == nil {
		return nil
	}
	managed := map[string]bool{}
	for _, mk := range b.Live.ListConfigMarks() {
		if mk.Kind == ConfigKindProject {
			managed[mk.Name] = true
		}
	}
	var out []string
	for _, n := range b.Live.ListProjects() {
		if !managed[n] {
			out = append(out, n)
		}
	}
	return out
}

// stillSeeded is the seeded projects st's config tree did not write: a
// branch's repo project of the same name replaces the seed (and is marked).
func (b *ConfigBranches) stillSeeded(st *MemStore) []string {
	marked := map[string]bool{}
	for _, mk := range st.ListConfigMarks() {
		if mk.Kind == ConfigKindProject {
			marked[mk.Name] = true
		}
	}
	var out []string
	for _, n := range b.jamOnlyProjects() {
		if !marked[n] {
			out = append(out, n)
		}
	}
	return out
}

// treeOf loads the config tree from files' config dir.
func (b *ConfigBranches) treeOf(files map[string]configrepo.File) (*ConfigTree, error) {
	tmp, err := os.MkdirTemp("", "jam-branch-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := materializeFiles(tmp, b.configFiles(files)); err != nil {
		return nil, err
	}
	return LoadConfigTree(tmp)
}

// configPath is p relative to the config dir; ok=false outside it.
func (b *ConfigBranches) configPath(p string) (string, bool) {
	if b.Dir == "" {
		return p, true
	}
	rel, ok := strings.CutPrefix(p, b.Dir+"/")
	return rel, ok
}

// configFiles is files' config-dir files, by path relative to the dir.
func (b *ConfigBranches) configFiles(files map[string]configrepo.File) map[string]configrepo.File {
	out := make(map[string]configrepo.File, len(files))
	for p, f := range files {
		if rel, ok := b.configPath(p); ok {
			out[rel] = f
		}
	}
	return out
}

// Save commits ws's store back to its branch: the files whose rendering
// changed since the workspace was loaded or last saved (ExportConfigTree,
// every object), put or removed. Files it didn't render differently stay as
// the branch has them (hand edits, comments), as do files outside the
// config dir and jam.yml. No change, no commit. A branch that moved since ws
// was read is configrepo.ErrStale; any failure drops ws (its store may hold
// the unsaved edit).
func (b *ConfigBranches) Save(ctx context.Context, ws *ConfigWorkspace, author configrepo.Signature, msg string) error {
	exp, err := renderWorkspace(ws.Store, ws.seeded)
	var ch configrepo.Changes
	if err == nil {
		ch = b.diff(ws.base, exp)
		if len(ch.Put) == 0 && len(ch.Delete) == 0 {
			return nil // nothing to commit (a draft write, a no-op save)
		}
		err = b.checkPlans(ctx, ws, ch)
	}
	if err == nil {
		var head string
		if head, err = b.Repo.Commit(ctx, ws.Branch, ws.HeadNow(), ch, author, msg); err == nil {
			ws.setHead(head)
			ws.base = exp
			return nil
		}
	}
	b.DropWorkspace(ws)
	return err
}

// checkPlans refuses a save whose tree would not plan: the branch could not
// be loaded again (say, an escalation chain naming a user who does not
// exist). It plans exactly what the next load reads: the branch's files at
// ws's head with ch applied. A kit source whose fetch fails here is the
// network or the remote, not the change: 503, try again, with the refusals.
func (b *ConfigBranches) checkPlans(ctx context.Context, ws *ConfigWorkspace, ch configrepo.Changes) error {
	head, files, err := b.Repo.Files(ctx, ws.Branch)
	if err != nil {
		return err
	}
	if head != ws.HeadNow() {
		return configrepo.ErrStale
	}
	for p, f := range ch.Put {
		files[p] = f
	}
	for _, p := range ch.Delete {
		delete(files, p)
	}
	tree, err := b.treeOf(files)
	if err != nil {
		return err
	}
	src := b.Env.Followed
	src.Ref = ws.Branch
	scratch, err := b.seededStore()
	if err != nil {
		return err
	}
	res, err := ApplyConfigTree(ctx, scratch, b.Fetcher, tree, b.planEnv(), ConfigApplyOptions{DryRun: true, Source: src, Commit: head, Now: time.Now()}, nil, "save:"+ws.Branch)
	switch {
	case err != nil:
		return err
	case tree.KitFetchFailed:
		return writeErr(http.StatusServiceUnavailable, "not saved: the branch's kit sources could not be fetched to check the save; try again: %s", strings.Join(res.Plan.Refusals, "\n"))
	case len(res.Plan.Refusals) > 0:
		return writeErr(http.StatusConflict, "not saved: the branch would no longer load: %s", strings.Join(res.Plan.Refusals, "\n"))
	}
	return nil
}

// renderWorkspace is st's config tree as the repo holds it, without the
// seeded Jam-only projects: a save never writes them to the branch. No serve
// config: the repo's jam.yml is compare-only, never edited from a branch.
func renderWorkspace(st *MemStore, seeded []string) (ConfigTreeExport, error) {
	exp, err := ExportConfigTree(st.configSnapshot(), st.ListConfigMarks(), nil, true)
	if err != nil {
		return exp, err
	}
	for _, n := range seeded {
		delete(exp.Files, ConfigKey{ConfigKindProject, n}.Path())
		delete(exp.Files, "projects/"+n+"/context.md")
	}
	return exp, nil
}

// diff is what changed from the rendering before to after, as repo paths.
func (b *ConfigBranches) diff(before, after ConfigTreeExport) configrepo.Changes {
	ch := configrepo.Changes{Put: map[string]configrepo.File{}}
	full := func(rel string) string { return path.Join(b.Dir, rel) }
	for p, c := range after.Files {
		if old, ok := before.Files[p]; !ok || old != c {
			ch.Put[full(p)] = configrepo.File{Data: []byte(c), Mode: filemode.Regular}
		}
	}
	for p := range before.Files {
		if _, ok := after.Files[p]; !ok {
			ch.Delete = append(ch.Delete, full(p))
		}
	}
	kitFiles := func(fs []ConfigKitFile) map[string]ConfigKitFile {
		m := make(map[string]ConfigKitFile, len(fs))
		for _, f := range fs {
			m[f.Path] = f
		}
		return m
	}
	mode := func(m uint32) filemode.FileMode {
		if m&0o111 != 0 {
			return filemode.Executable
		}
		return filemode.Regular
	}
	for dir, fs := range after.Kits {
		old := kitFiles(before.Kits[dir])
		for _, f := range fs {
			if o, ok := old[f.Path]; !ok || !bytes.Equal(o.Data, f.Data) || o.Mode != f.Mode {
				ch.Put[full(dir+"/"+f.Path)] = configrepo.File{Data: f.Data, Mode: mode(f.Mode)}
			}
		}
	}
	for dir, fs := range before.Kits {
		now := kitFiles(after.Kits[dir])
		for _, f := range fs {
			if _, ok := now[f.Path]; !ok {
				ch.Delete = append(ch.Delete, full(dir+"/"+f.Path))
			}
		}
	}
	return ch
}

// configBranchStatus maps the configrepo errors (and conflicts) for ConfigStatus.
func configBranchStatus(err error) (int, string, bool) {
	var ce *configrepo.ConflictError
	var co *configrepo.CheckedOutError
	switch {
	case errors.Is(err, configrepo.ErrStale):
		return http.StatusConflict, err.Error(), true
	case errors.Is(err, configrepo.ErrNoBranch):
		return http.StatusNotFound, err.Error(), true
	case errors.Is(err, configrepo.ErrBranchExists):
		return http.StatusConflict, err.Error(), true
	case errors.Is(err, configrepo.ErrFollowedBranch):
		return http.StatusBadRequest, err.Error(), true
	case errors.As(err, &co):
		return http.StatusConflict, co.Error(), true
	case errors.As(err, &ce):
		return http.StatusConflict, "Merge refused: " + ce.Error() + ". Open a pull request instead.", true
	case errors.Is(err, configrepo.ErrRemote):
		return http.StatusBadGateway, err.Error(), true
	}
	return 0, "", false
}

// ConfigBranchInfo is one branch for the editor's branch list.
type ConfigBranchInfo struct {
	Name     string `json:"name"`
	Head     string `json:"head"`
	Followed bool   `json:"followed"` // the branch the Jam follows: read-only
}

// List is the followed branch, then the others by name.
func (b *ConfigBranches) List(ctx context.Context) ([]ConfigBranchInfo, error) {
	bs, err := b.Repo.Branches(ctx)
	if err != nil {
		return nil, err
	}
	out := []ConfigBranchInfo{}
	var rest []ConfigBranchInfo
	for _, br := range bs {
		info := ConfigBranchInfo{Name: br.Name, Head: br.Head, Followed: br.Name == b.Repo.Branch}
		if info.Followed {
			out = append(out, info)
		} else {
			rest = append(rest, info)
		}
	}
	return append(out, rest...), nil
}

// Create makes branch name at the followed head.
func (b *ConfigBranches) Create(ctx context.Context, name string) (ConfigBranchInfo, error) {
	head, err := b.Repo.CreateBranch(ctx, name)
	if err != nil {
		return ConfigBranchInfo{}, err
	}
	b.forget(name) // a new branch starts clean, whatever an old one of its name left

	return ConfigBranchInfo{Name: name, Head: head}, nil
}

// DefaultBranchName is an operator's own branch: jam/<operator>, lowercased,
// anything outside [a-z0-9._-] a dash.
func DefaultBranchName(operator string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(operator) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			sb.WriteRune(r)
		default:
			sb.WriteByte('-')
		}
	}
	name := strings.Trim(sb.String(), "-.")
	if name == "" {
		name = "operator"
	}
	return "jam/" + name
}

// Merge merges branch (at head) into the followed branch, refusing a merge
// whose config would not plan against the live Jam (ErrConfigRefused, with
// the refusals; nothing pushed). The follower then applies it at once.
func (b *ConfigBranches) Merge(ctx context.Context, branch, head string, author configrepo.Signature) (configrepo.MergeResult, error) {
	check := func(files map[string]configrepo.File) error {
		tree, err := b.treeOf(files)
		if err != nil {
			return err
		}
		res, err := ApplyConfigTree(ctx, b.Live, b.Fetcher, tree, b.mergeEnv(), ConfigApplyOptions{DryRun: true, Source: b.Env.Followed, Now: time.Now()}, nil, "merge:"+branch)
		if err != nil {
			return err
		}
		if len(res.Plan.Refusals) > 0 {
			return fmt.Errorf("%w:\n%s", ErrConfigRefused, strings.Join(res.Plan.Refusals, "\n"))
		}
		return nil
	}
	res, err := b.Repo.Merge(ctx, branch, head, author, "jam: merge "+branch, check)
	if err != nil {
		return res, err
	}
	b.Drop(branch)
	if b.Log != nil {
		b.Log.Info("config branch merged", "operator", author.Name, "branch", branch, "head", res.Head, "fastForward", res.FastForward, "noOp", res.NoOp)
	}
	if f := b.Env.Follower; f != nil && !res.NoOp {
		go f.Tick(context.WithoutCancel(ctx)) // applies the merge now, not within the minute
	}
	return res, nil
}

// errNoPRs is a PR on a Jam with no pull or merge request client.
var errNoPRs = writeErr(http.StatusNotImplemented, "pull requests need config.github or config.gitlab")

// PR opens (or finds the open) pull request (GitLab: merge request) from
// branch into the followed branch.
func (b *ConfigBranches) PR(ctx context.Context, branch string) (configrepo.PullRequest, error) {
	if b.PRs == nil {
		return configrepo.PullRequest{}, errNoPRs
	}
	if branch == b.Repo.Branch {
		return configrepo.PullRequest{}, configrepo.ErrFollowedBranch
	}
	return b.PRs.OpenPR(ctx, branch, b.Repo.Branch, "Jam config: "+branch,
		"Config changes made in the Jam admin console on branch `"+branch+"`.")
}

// FindPR is branch's open pull request, if any (none without a client).
func (b *ConfigBranches) FindPR(ctx context.Context, branch string) (configrepo.PullRequest, bool, error) {
	if b.PRs == nil {
		return configrepo.PullRequest{}, false, nil
	}
	return b.PRs.FindPR(ctx, branch, b.Repo.Branch)
}
