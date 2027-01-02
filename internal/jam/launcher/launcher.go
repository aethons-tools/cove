// Package launcher is the real jam.Launcher: it raises/tears down/probes a
// managed cove on a Colima backend and bootstraps jam-studio-agent over SSH. It lives
// outside internal/jam core (which stays backend/connect-free) and is wired
// from cmd/jam.
package launcher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/backend"
	"github.com/aethons-tools/cove/internal/connect"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/naming"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/sshargs"
)

// Label tags every studio container this launcher runs.
const Label = "jam.studio"

// ActorLabel carries the actor id on every container the launcher raises, so
// a manager can inventory its studios from docker alone.
const ActorLabel = "jam.studio.actor"

// ManagerLabel names the remote manager that raised a container or created a
// state volume; absent for the local manager.
const ManagerLabel = "jam.studio.manager"

// raiseLabels are the labels a raise passes for actorID.
func (l *Launcher) raiseLabels(actorID string) []string {
	labels := []string{Label, ActorLabel + "=" + actorID}
	if l.cfg.Manager != "" {
		labels = append(labels, ManagerLabel+"="+l.cfg.Manager)
	}
	return labels
}

// Backend is the backend surface the launcher needs: the ephemeral run/dial/remove
// ops, GetStatus for probing, and the managed-kit build+inventory. The Colima
// backend value satisfies all three, so its build/inventory and its RunEphemeral
// share one docker daemon (COV-217).
type Backend interface {
	backend.DispatchOps     // RunEphemeral, Dial, RemoveContainer, Pause, Unpause
	backend.KitImageBuilder // BuildKitImage, HasKitImage (studio-kit prepare)
	backend.VolumeOps       // standing sessions' labeled state volumes
	GetStatus(container string) (backend.State, error)
}

// Config configures the Colima launcher.
type Config struct {
	Ops           Backend
	Runner        runner.Runner
	JamHost       string
	RuntimeAddr   string
	IdentityFile  string
	KnownHostsDir string
	DNS           []string
	Docker        bool   // colima.docker: the manager can run docker inside the sandbox; a studio gets it only when its kit asks too (RaiseSpec.Docker)
	Subscription  bool   // legacy-render fallback only: the supervisor always sets RaiseSpec.Connector, whose env carries the mode
	WorkDir       string // JAM_WORKDIR; default /home/agent/workspace
	// JamID labels the state volumes this Jam creates (JamLabel) and scopes
	// its sweep to them. It must be stable across restarts and distinct per
	// Jam sharing a docker host; default RuntimeAddr (the address coves dial
	// this Jam at — two Jams can't share it).
	JamID string
	Log   *slog.Logger // nil → discard
	// SSHUserCA is Jam's SSH user-CA public key (one authorized_keys line),
	// installed in every raised studio so its sshd accepts the short-lived
	// certs Jam issues for human collaborators. Empty = SSH collaboration off. The initial value; SetSSHUserCA changes it.
	SSHUserCA []byte
	// Manager names the remote Studio Manager this launcher serves. Empty is
	// the in-process local manager. A name scopes the container labels, state
	// volumes and inventory so managers can share one docker daemon; it also
	// makes the JamID default RuntimeAddr#Manager.
	Manager string
	// DestinationsDomain is the Jam's destinations domain ("" = none): its
	// subdomains join the baked infra egress list (".<domain>"), and a raise
	// maps the spec's DestinationHosts under it to the gateway (addHosts).
	DestinationsDomain string
	// JamIP is the address addHosts resolve to in a studio ("" = the host
	// gateway): the Jam's IP when it runs on another machine (COV-949).
	JamIP string

	// PrepareKit inputs (studio-cove build path). BuildRoot is where per-kit
	// build contexts are assembled (default os.TempDir()/jam-kit-builds).
	// PublicKey is the launcher's own SSH public key, baked into the built image's
	// authorized_keys so Jam can reach the raised cove (its private half is
	// IdentityFile). The build context comes entirely from the KitDefinition (data)
	// and resources compiled into this binary — no source kit directory, so the
	// build stays a data-only transfer (remote-tolerant); the FROM-base is resolved
	// per kit on the substrate (ResolveKitBase, gate ON). Inventory is the
	// launcher's prepared-kit source of truth (nil → the substrate backend's image
	// inventory).
	BuildRoot string
	PublicKey []byte
	Inventory Inventory
	// Track, when set, receives PrepareKit's and BuildKitDraft's progress:
	// one job per build, its steps, and its end (Progress). nil = none.
	Track TrackFunc

	clock clock // waitForSSH's budget and backoff; nil → the wall clock
	// assemble stages a KitDefinition's build context into buildDir. nil → the
	// real assemble.AssembleContext from the definition + PublicKey; a seam so
	// PrepareKit tests stay hermetic.
	assemble func(def KitDefinition, buildDir string) error
}

type Launcher struct {
	cfg       Config
	inv       Inventory
	mu        sync.Mutex             // guards inflight
	inflight  map[string]*sync.Mutex // per-ref build locks (de-dupe concurrent PrepareKit)
	asm       string                 // assembly fingerprint, part of every image tag
	sshCAWarn sync.Once              // warn once when the backend can't install the SSH CA
	caMu      sync.Mutex             // guards ca/caSet
	ca        []byte                 // SetSSHUserCA value, once caSet
	caSet     bool
}

var (
	_ jam.Launcher    = (*Launcher)(nil)
	_ jam.StateKeeper = (*Launcher)(nil)
)

func New(cfg Config) *Launcher {
	if cfg.clock == nil {
		cfg.clock = wallClock{}
	}
	if cfg.WorkDir == "" {
		cfg.WorkDir = "/home/agent/workspace"
	}
	if cfg.JamID == "" {
		cfg.JamID = cfg.RuntimeAddr
		if cfg.Manager != "" {
			cfg.JamID += "#" + cfg.Manager
		}
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	if cfg.BuildRoot == "" {
		cfg.BuildRoot = filepath.Join(os.TempDir(), "jam-kit-builds")
	}
	l := &Launcher{cfg: cfg, inflight: map[string]*sync.Mutex{}}
	asm, err := currentAsmDigest(cfg)
	if err != nil {
		cfg.Log.Warn("launcher: assembly identity unreadable; image tags key on the other inputs only", "error", err.Error())
	}
	l.asm = asm
	l.inv = cfg.Inventory
	if l.inv == nil {
		l.inv = backendInventory{ops: cfg.Ops, tag: l.imageTag}
	}
	if l.cfg.assemble == nil {
		l.cfg.assemble = l.defaultAssemble
	}
	return l
}

// container names actorID's container for this launcher's manager.
func (l *Launcher) container(actorID string) string {
	return naming.StudioContainerOn(l.cfg.Manager, actorID)
}

func (l *Launcher) Raise(ctx context.Context, spec jam.RaiseSpec, creds jam.LaunchCreds) (string, error) {
	name := l.container(spec.ActorID)
	// A studio raise always carries a kit: its image is jam-kit:<build-digest>-<asm>. A
	// launcher without that kit in its inventory returns ErrKitNotReady and creates
	// NO container, so the supervisor prepares the kit and retries.
	if spec.Kit.ID == "" {
		return "", fmt.Errorf("raise %s: no kit (studio raises require a kit)", name)
	}
	// The build-digest keys the image tag jam-kit:<Digest>; empty would yield an invalid tag.
	if spec.Kit.Digest == "" {
		return "", fmt.Errorf("raise %s: kit %s has no build-digest", name, spec.Kit.ID)
	}
	var image, digest string
	if d := spec.DraftImage; d != nil {
		// A draft studio runs its test build's image by id: the tag names
		// the latest build of that tree and may move. The supervisor built
		// (or checked) it just before; the kit inventory does not apply.
		// The id is checked: it reaches `docker run` argv, and an empty one
		// would run the mutable tag.
		if err := checkDraftImageID(d.ID); err != nil {
			return "", fmt.Errorf("raise %s: %w", name, err)
		}
		image, digest = d.Tag, d.ID
	} else {
		ok, err := l.inv.Has(spec.Kit)
		if err != nil {
			return "", fmt.Errorf("raise %s: inventory: %w", name, err)
		}
		if !ok {
			return "", fmt.Errorf("raise %s: %w", spec.Kit, ErrKitNotReady)
		}
		// Run the immutable jam-kit:<build-digest>-<asm> tag. No digest pin: the tag already
		// names the exact built image by its build-input digest.
		image = l.imageTag(spec.Kit)
	}
	// Only a studio whose kit asks for docker runs under Sysbox, with the
	// cache volume and systemd; Jam places it only where docker is enabled.
	if spec.Docker && !l.cfg.Docker {
		return "", fmt.Errorf("raise %s: %w", name, jam.ErrDockerNotEnabled)
	}
	mounts, err := l.stateMounts(spec, name)
	if err != nil {
		return "", fmt.Errorf("raise %s: %w", name, err)
	}
	if _, err := l.cfg.Ops.RunEphemeral(image, digest, name, l.raiseLabels(spec.ActorID), l.cfg.DNS, l.addHosts(spec), l.cfg.JamIP, spec.Docker, mounts...); err != nil {
		return "", fmt.Errorf("raise %s: run: %w", name, err)
	}
	// From here, clean up the container on any failure so a failed raise leaks nothing.
	launch := func() error {
		ep, cleanup, err := l.cfg.Ops.Dial(name)
		if err != nil {
			return fmt.Errorf("dial: %w", err)
		}
		defer cleanup()
		tgt := sshargs.Target{
			Host: ep.Host, User: ep.User, Port: ep.Port,
			IdentityFile:   l.cfg.IdentityFile,
			KnownHostsFile: filepath.Join(l.cfg.KnownHostsDir, name),
		}
		if err := l.waitForSSH(ctx, tgt); err != nil {
			return fmt.Errorf("wait for sshd: %w", err)
		}
		// The role's egress policy lands before jam-studio-agent (and so the agent)
		// starts, so the agent never runs under the wider kit default.
		if err := l.applyRoleEgress(name, spec); err != nil {
			return err
		}
		l.installSSHUserCA(name, spec.ActorID)
		return connect.LaunchStudioAgent(l.cfg.Runner, connect.StudioAgentOptions{
			Target: tgt, JamHost: l.cfg.JamHost, RuntimeAddr: l.cfg.RuntimeAddr,
			IdentityToken: creds.IdentityToken, LaunchSecret: creds.LaunchSecret,
			WorkDir: l.cfg.WorkDir, Prompt: spec.Prompt,
			// A personal session is a long-lived conversation: its agent stays
			// resident, waiting for its owner's reply after every turn.
			Resident: jam.IsResident(spec.SessionKind),
			// The connector (always set by the supervisor) carries the
			// Anthropic mode; Subscription only drives the legacy fallback render.
			Subscription: l.cfg.Subscription,
			Connector:    spec.Connector,
			Context:      spec.Context,
			SessionKind:  spec.SessionKind,
		})
	}
	if err := launch(); err != nil {
		if rmErr := l.cfg.Ops.RemoveContainer(name); rmErr != nil {
			l.cfg.Log.Warn("raise cleanup: remove container failed", "name", name, "error", rmErr)
		}
		return "", fmt.Errorf("raise %s: %w", name, err)
	}
	return name, nil
}

// StateLabel is the docker label on a standing session's state volumes; its
// value is the owning actor id. The standing reconciler sweeps by it: a
// labeled volume whose actor id is no longer declared is removed.
const StateLabel = "jam.studio.state"

// JamLabel scopes a state volume to the Jam that created it (its value is
// Config.JamID), so a Jam sweeps only its own volumes, never another's on a
// shared docker host.
const JamLabel = "jam.studio.jam"

// agentDataPath is where a standing session's agent-data volume mounts: the
// agent's CLAUDE_CONFIG_DIR (conversations, settings, logs).
const agentDataPath = "/agent-data"

// stateVolumes names a session's state volumes, given its container name:
// <container>-agent-data and <container>-workspace. The
// <container>-docker /var/lib/docker cache (which the backend mounts itself)
// is the studio's, not the session's: Teardown removes it.
func stateVolumes(name string) []string {
	return []string{naming.AgentDataVolume(name), naming.WorkspaceVolume(name)}
}

// stateMounts creates every state volume (labeled with the actor id and this
// Jam) and returns what a standing raise mounts to persist the session across
// restarts: its agent-data volume at /agent-data and its workspace volume at
// the agent's WorkDir. They outlive the --rm container and re-attach when the
// same actor id is raised again. Ephemeral and personal sessions get none:
// always fresh (COV-249).
func (l *Launcher) stateMounts(spec jam.RaiseSpec, name string) ([]backend.Mount, error) {
	vols := stateVolumes(name)
	for _, v := range vols {
		// -v would auto-create the volume, but without the labels the sweep keys on.
		labels := []string{StateLabel + "=" + spec.ActorID, JamLabel + "=" + l.cfg.JamID}
		if l.cfg.Manager != "" {
			labels = append(labels, ManagerLabel+"="+l.cfg.Manager)
		}
		if err := l.cfg.Ops.CreateVolume(v, labels...); err != nil {
			return nil, fmt.Errorf("create state volume %s: %w", v, err)
		}
	}
	return []backend.Mount{{Volume: vols[0], Target: agentDataPath}, {Volume: vols[1], Target: l.cfg.WorkDir}}, nil
}

// PurgeState deletes actorID's state volumes (and any -docker cache, e.g. one
// labelled as state before the cache became the studio's) so its next raise
// starts fresh. A volume still in use by a container errors (the caller
// retries later); an absent one is fine. So does a studio container still
// present under actorID's name, whether or not it mounts the volumes: state
// is never purged from under a studio.
func (l *Launcher) PurgeState(ctx context.Context, actorID string) error {
	name := l.container(actorID)
	if st, err := l.cfg.Ops.GetStatus(name); err != nil {
		return fmt.Errorf("purge %s state: checking for its studio: %w", name, err)
	} else if st != backend.StateAbsent {
		return fmt.Errorf("purge %s state: %w", name, ErrStudioPresent)
	}
	if err := l.cfg.Ops.RemoveVolumes(append(stateVolumes(name), naming.DockerVolume(name))...); err != nil {
		return fmt.Errorf("purge %s state: %w", name, err)
	}
	l.cfg.Log.Info("cove state purged", "id", actorID, "container", name)
	return nil
}

// ErrStudioPresent is a PurgeState refused because the session's studio
// container still exists.
var ErrStudioPresent = errors.New("its studio container still exists")

// StateOwners lists the actor ids owning this Jam's StateLabel-ed volumes,
// sorted.
func (l *Launcher) StateOwners(ctx context.Context) ([]string, error) {
	match := []string{JamLabel + "=" + l.cfg.JamID}
	if l.cfg.Manager != "" {
		match = append(match, ManagerLabel+"="+l.cfg.Manager)
	}
	vols, err := l.cfg.Ops.ListVolumes(StateLabel, match...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, id := range vols {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// applyRoleEgress pushes spec's role egress policy into the raised container. A
// nil policy is the kit default, which the image already boots with: nothing to
// apply at raise. Fail closed: a policy the backend can't apply fails the raise
// rather than falling back to the wider kit default.
func (l *Launcher) applyRoleEgress(name string, spec jam.RaiseSpec) error {
	if spec.Egress == nil {
		return nil
	}
	return l.applyEgress(name, spec.ActorID, spec.Project, spec.Role, spec.Egress)
}

// addHosts is the names a raise maps to JamIP (else the host gateway): the Jam host, then
// the spec's DestinationHosts that are exactly one valid subdomain label
// (jam.ValidSubdomain) under this launcher's destinations domain, sorted and
// unique. They reach docker argv, so any other entry — or every one when the
// launcher has no domain, as its images' egress admits none — is dropped with
// a warning naming it.
func (l *Launcher) addHosts(spec jam.RaiseSpec) []string {
	var ok []string
	for _, h := range spec.DestinationHosts {
		sub, under := strings.CutSuffix(h, "."+l.cfg.DestinationsDomain)
		if l.cfg.DestinationsDomain == "" || !under || jam.ValidSubdomain(sub) != nil {
			l.cfg.Log.Warn("destination host refused: not one subdomain label under this manager's destinations domain",
				"actor", spec.ActorID, "host", h, "destinations_domain", l.cfg.DestinationsDomain)
			continue
		}
		ok = append(ok, h)
	}
	slices.Sort(ok)
	return append([]string{l.cfg.JamHost}, slices.Compact(ok)...)
}

// SetSSHUserCA replaces the SSH user-CA key later raises install (nil turns
// SSH collaboration off). Safe concurrently with Raise.
func (l *Launcher) SetSSHUserCA(pub []byte) {
	l.caMu.Lock()
	defer l.caMu.Unlock()
	l.ca, l.caSet = slices.Clone(pub), true
}

func (l *Launcher) sshUserCA() []byte {
	l.caMu.Lock()
	defer l.caMu.Unlock()
	if l.caSet {
		return l.ca
	}
	return l.cfg.SSHUserCA
}

// installSSHUserCA installs Jam's SSH user-CA key in the raised studio, when
// one is configured. Never fails the raise: without the CA the studio simply
// has no human SSH (sshd's TrustedUserCAKeys file stays absent), so a backend
// without the op warns once and a failed install warns for that studio.
func (l *Launcher) installSSHUserCA(container, actorID string) {
	pub := l.sshUserCA()
	if len(pub) == 0 {
		return
	}
	ca, ok := l.cfg.Ops.(backend.SSHCA)
	if !ok {
		l.sshCAWarn.Do(func() {
			l.cfg.Log.Warn("launcher: backend cannot install the SSH user CA; SSH collaboration is unavailable in its studios")
		})
		return
	}
	if err := ca.InstallSSHUserCA(container, pub); err != nil {
		l.cfg.Log.Warn("SSH user CA install failed; SSH collaboration unavailable for this studio", "id", actorID, "error", err.Error())
		return
	}
	l.cfg.Log.Info("SSH user CA installed", "id", actorID)
}

// ApplyEgress sets a running cove's egress to p (nil = the kit default), via the
// same privileged backend op the raise uses; the sealed in-box helper enforces
// the kit's ceiling. Jam's supervisor calls it when the role's policy drifts
// from the one the cove is running under.
func (l *Launcher) ApplyEgress(ctx context.Context, inst jam.Instance, p *jam.EgressPolicy) error {
	return l.applyEgress(inst.Location, inst.ActorID, inst.Project, inst.Role, p)
}

// applyEgress applies p (nil = reset to the kit default) to container via the
// backend's RoleEgress op. A backend without the op errors — never a silent no-op.
func (l *Launcher) applyEgress(container, actorID, project, role string, p *jam.EgressPolicy) error {
	if project == "" {
		project = jam.DefaultProject
	}
	re, ok := l.cfg.Ops.(backend.RoleEgress)
	if !ok {
		return fmt.Errorf("backend does not support role egress (required for role %s/%s)", project, role)
	}
	if p == nil {
		if err := re.ResetRoleEgress(container); err != nil {
			return fmt.Errorf("reset role egress: %w", err)
		}
		l.cfg.Log.Info("role egress reset to kit default", "id", actorID, "project", project, "role", role)
		return nil
	}
	if err := re.ApplyRoleEgress(container, p.Domains); err != nil {
		return fmt.Errorf("apply role egress: %w", err)
	}
	l.cfg.Log.Info("role egress applied", "id", actorID, "project", project, "role", role, "domains", len(p.Domains))
	return nil
}

func (l *Launcher) Teardown(ctx context.Context, inst jam.Instance) error {
	tail, err := l.TeardownCapture(ctx, inst)
	if tail != "" {
		l.cfg.Log.Warn("cove agent log (tail, captured on teardown)", "id", inst.ActorID, "log", tail)
	}
	return err
}

// TeardownCapture does what Teardown does but returns the jam-studio-agent log tail
// (possibly "") instead of logging it, so a remote manager can ship it to Jam.
func (l *Launcher) TeardownCapture(ctx context.Context, inst jam.Instance) (string, error) {
	// An idled cove is docker-paused; SSH into a frozen container hangs (so the
	// log capture below blocks and the whole teardown stalls). Unpause first —
	// best-effort, and Pause/Unpause are idempotent so this is a harmless no-op
	// on a running cove — then the post-mortem capture works and removal is never
	// blocked on a paused container.
	if err := l.cfg.Ops.Unpause(inst.Location); err != nil {
		l.cfg.Log.Warn("teardown: unpause before capture failed (continuing)", "id", inst.ActorID, "error", err.Error())
	}
	// Post-mortem insurance: before the container is removed (a standing
	// session's agent-data and workspace volumes survive it; only PurgeState
	// deletes them), grab the tail of jam-studio-agent's log and record it, so a cove
	// that died — crash, auth failure, egress-blocked, one-shot exit — leaves a
	// reason in Jam's log instead of vanishing silently. Strictly best-effort:
	// any failure here never blocks the teardown.
	tail := l.captureAgentLog(inst.Location)
	if err := l.cfg.Ops.RemoveContainer(inst.Location); err != nil {
		return tail, err
	}
	// The -docker cache is the studio's: it goes with the container, so the
	// session's next studio starts with a clean Docker store. Best-effort.
	if l.cfg.Docker {
		if err := l.cfg.Ops.RemoveVolumes(naming.DockerVolume(inst.Location)); err != nil {
			l.cfg.Log.Warn("teardown: removing the studio's docker cache failed", "id", inst.ActorID, "error", err.Error())
		}
	}
	return tail, nil
}

// ForceStop kills and removes inst's container at once (jam.ForceStopper),
// for a teardown stuck past jam.TeardownStuckAfter: no unpause and no log
// capture, either of which may be what hangs (`docker rm -f` kills a paused
// container too). Its state volumes are kept; the studio's docker cache goes,
// best-effort, as in Teardown.
func (l *Launcher) ForceStop(ctx context.Context, inst jam.Instance) error {
	l.cfg.Log.Warn("force-stopping a studio whose teardown is stuck", "id", inst.ActorID, "container", inst.Location)
	if err := l.cfg.Ops.RemoveContainer(inst.Location); err != nil {
		return err
	}
	if l.cfg.Docker {
		if err := l.cfg.Ops.RemoveVolumes(naming.DockerVolume(inst.Location)); err != nil {
			l.cfg.Log.Warn("force-stop: removing the studio's docker cache failed", "id", inst.ActorID, "error", err.Error())
		}
	}
	return nil
}

// captureAgentLog returns the last few KB of jam-studio-agent's log from the cove, or
// "" if it can't be read (container gone, no ssh, no log yet). Best-effort.
func (l *Launcher) captureAgentLog(container string) string {
	ep, cleanup, err := l.cfg.Ops.Dial(container)
	if err != nil {
		return ""
	}
	defer cleanup()
	tgt := sshargs.Target{
		Host: ep.Host, User: ep.User, Port: ep.Port,
		IdentityFile:   l.cfg.IdentityFile,
		KnownHostsFile: filepath.Join(l.cfg.KnownHostsDir, container),
	}
	out, err := l.cfg.Runner.Output("ssh", append(sshargs.Base(tgt), "tail -c 4096 "+connect.StudioAgentLogVMPath+" 2>/dev/null")...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (l *Launcher) Probe(ctx context.Context, inst jam.Instance) (jam.Liveness, error) {
	st, err := l.cfg.Ops.GetStatus(inst.Location)
	if err != nil {
		return jam.LivenessUnknown, nil // transient — don't reap (COV-151)
	}
	switch st {
	case backend.StateRunning:
		return jam.LivenessAlive, nil
	default:
		return jam.LivenessDead, nil
	}
}

func (l *Launcher) Pause(ctx context.Context, inst jam.Instance) error {
	return l.cfg.Ops.Pause(inst.Location)
}

func (l *Launcher) Unpause(ctx context.Context, inst jam.Instance) error {
	return l.cfg.Ops.Unpause(inst.Location)
}

// sshWait bounds waitForSSH: it probes until sshWaitBudget of wall clock has
// passed, backing off from sshWaitStep by sshWaitStep to at most
// sshWaitMaxStep. A cold container can take well over 30s to bring sshd up
// (COV-784). Each probe gives up connecting after sshProbeConnectTimeout, so
// a hung connect can't outlast the budget by more than that.
const (
	sshWaitBudget          = 2 * time.Minute
	sshWaitStep            = time.Second
	sshWaitMaxStep         = 5 * time.Second
	sshProbeConnectTimeout = 10 * time.Second
)

// waitForSSH polls sshd with a trivial command until it answers, the wait
// budget runs out, or ctx is done. Each failed probe's stderr is logged at
// debug level; a failure carries the last probe's stderr, so the cause
// reaches the ticket and not just ssh's exit status.
func (l *Launcher) waitForSSH(ctx context.Context, tgt sshargs.Target) error {
	probe := append(sshargs.Probe(tgt, sshProbeConnectTimeout), "true")
	start := l.cfg.clock.Now()
	var stderr bytes.Buffer
	var err error
	for n, step := 1, sshWaitStep; ; n, step = n+1, min(step+sshWaitStep, sshWaitMaxStep) {
		stderr.Reset()
		if err = l.runProbe(ctx, &stderr, probe); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		l.cfg.Log.Debug("wait for sshd: probe failed", "host", tgt.Host, "port", tgt.Port,
			"probe", n, "error", err.Error(), "stderr", lastLines(stderr.String(), 3))
		if l.cfg.clock.Now().Sub(start) >= sshWaitBudget {
			break
		}
		if err = l.cfg.clock.Sleep(ctx, step); err != nil {
			break
		}
	}
	if tail := lastLines(stderr.String(), 3); tail != "" {
		return fmt.Errorf("%w: %s", err, tail)
	}
	return err
}

// runProbe runs one ssh probe under ctx: a runner that can stop a running
// command on cancel (runner.ContextRunner) gets ctx, any other is only
// refused once ctx is done.
func (l *Launcher) runProbe(ctx context.Context, stderr io.Writer, probe []string) error {
	if cr, ok := l.cfg.Runner.(runner.ContextRunner); ok {
		return cr.RunIOContext(ctx, nil, nil, stderr, "ssh", probe...)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.cfg.Runner.RunIO(nil, nil, stderr, "ssh", probe...)
}

// clock is waitForSSH's time source: Now measures its budget, and Sleep
// waits out a backoff step or returns ctx.Err() as soon as ctx is done.
type clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// lastLines returns s's last n non-blank lines, trimmed and joined by "; ".
func lastLines(s string, n int) string {
	var lines []string
	for _, ln := range strings.Split(s, "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			lines = append(lines, ln)
		}
	}
	return strings.Join(lines[max(0, len(lines)-n):], "; ")
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
