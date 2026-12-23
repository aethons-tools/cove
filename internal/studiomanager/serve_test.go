package studiomanager

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/aethons-tools/cove/internal/harnessinstall"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/fleet"
	"github.com/aethons-tools/cove/internal/jam/launcher"
	"github.com/aethons-tools/cove/internal/jam/managers"
	"github.com/aethons-tools/cove/internal/jam/managers/managerpb"
	"github.com/aethons-tools/cove/internal/studio"
)

// recordingReconciler records each manager inventory Jam reconciles.
type recordingReconciler struct {
	mu  sync.Mutex
	got []jam.ManagerInventory
}

func (r *recordingReconciler) ReconcileManager(_ string, inv jam.ManagerInventory) jam.ManagerReconcile {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, inv)
	return jam.ManagerReconcile{}
}

func (r *recordingReconciler) inventories() []jam.ManagerInventory {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

// jamEnv is a real Hub, served over a swappable bufconn listener.
type jamEnv struct {
	hub    *managers.Hub
	router *fleet.Router
	rec    *recordingReconciler

	mu  sync.Mutex
	lis *bufconn.Listener
	srv *grpc.Server
}

func newJamEnv(t *testing.T, sshCA []byte) *jamEnv {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	e := &jamEnv{router: fleet.New(log), rec: &recordingReconciler{}}
	e.hub = managers.NewHub(managers.Config{
		Store: jam.NewMemStore(), Router: e.router, Reconciler: e.rec,
		Version: "v1", Log: log, SSHUserCA: sshCA,
	})
	if err := e.hub.Start(); err != nil {
		t.Fatal(err)
	}
	e.start()
	t.Cleanup(e.stop)
	return e
}

// start serves the hub on a fresh listener, which dial then returns.
func (e *jamEnv) start() {
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	managerpb.RegisterStudioManagerServer(srv, e.hub)
	go func() { _ = srv.Serve(lis) }()
	e.mu.Lock()
	e.lis, e.srv = lis, srv
	e.mu.Unlock()
}

func (e *jamEnv) stop() {
	e.mu.Lock()
	srv := e.srv
	e.mu.Unlock()
	srv.Stop()
}

func (e *jamEnv) dial(Config) (grpc.ClientConnInterface, error) {
	e.mu.Lock()
	lis := e.lis
	e.mu.Unlock()
	return grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
}

func (e *jamEnv) connected(name string) bool {
	for _, s := range e.hub.Statuses() {
		if s.Name == name {
			return s.Connected
		}
	}
	return false
}

// eventually polls cond for up to 3s.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	eventuallyFor(t, 3*time.Second, what, cond)
}

// eventuallyFor polls cond for up to d.
func eventuallyFor(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// serveOpts adjusts startServe; the zero value is m1's own token, a discarded
// log and a 10ms backoff.
type serveOpts struct {
	token  string // written in place of m1's token when set
	logs   *syncBuffer
	sleep  func(ctx context.Context, d time.Duration)
	domain string // colima.destinations-domain
}

// startServe adds m1 to the hub, writes its token and runs Serve for it
// against e with ops; it returns the Config and m1's token once Serve has
// been started.
func startServe(t *testing.T, e *jamEnv, ops launcher.Backend, o serveOpts) (Config, string) {
	t.Helper()
	tok, err := e.hub.Add("m1")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg := Config{
		Name: "m1", JamAddr: "jam.example.com:443", Capacity: 2, LogLevel: "info",
		TokenFile: filepath.Join(dir, "token"),
		Colima: ColimaConfig{
			RuntimeAddr: "jam.example.com:443", JamHost: "jam.example.com",
			IdentityFile:       filepath.Join(dir, "keys", "id_ed25519"),
			KnownHostsDir:      filepath.Join(dir, "known_hosts.d"),
			DestinationsDomain: o.domain,
		},
	}
	if o.token == "" {
		o.token = tok.Token
	}
	if err := os.WriteFile(cfg.TokenFile, []byte(o.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An existing key pair: EnsureFile reads it rather than running ssh-keygen.
	if err := os.MkdirAll(filepath.Dir(cfg.Colima.IdentityFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.Colima.IdentityFile, []byte("priv"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.Colima.IdentityFile+".pub", []byte("ssh-ed25519 AAAA jam-launcher\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	if o.logs != nil {
		log = slog.New(slog.NewTextHandler(o.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	if o.sleep == nil {
		o.sleep = func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, cfg, "v1", log, Deps{Runner: okRunner{}, Dial: e.dial, Ops: ops, Sleep: o.sleep})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Serve did not return after cancel")
		}
	})
	return cfg, tok.Token
}

func TestServeReportsRunningStudiosInHello(t *testing.T) {
	e := newJamEnv(t, nil)
	ops := &fakeBackend{containers: map[string]map[string]string{"cove-w1": studioOf("w1", "m1")}}
	var logs syncBuffer
	cfg, token := startServe(t, e, ops, serveOpts{logs: &logs})
	eventually(t, "m1 connected", func() bool { return e.connected("m1") })
	eventually(t, "connected logged", func() bool { return strings.Contains(logs.String(), "manager: connected to Jam") })
	if strings.Contains(logs.String(), token) {
		t.Fatalf("token logged:\n%s", logs.String())
	}
	if fi, err := os.Stat(cfg.Colima.KnownHostsDir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("known-hosts dir: %v %v", fi, err)
	}
	invs := e.rec.inventories()
	if len(invs) != 1 {
		t.Fatalf("inventories = %+v, want one", invs)
	}
	if want := []jam.ManagedStudio{{ActorID: "w1", Location: "cove-w1"}}; !slices.Equal(invs[0].Studios, want) {
		t.Fatalf("studios = %+v, want %+v", invs[0].Studios, want)
	}
}

func TestServeReconnectsAfterJamRestart(t *testing.T) {
	e := newJamEnv(t, nil)
	ops := &fakeBackend{containers: map[string]map[string]string{"cove-w1": studioOf("w1", "m1")}}
	startServe(t, e, ops, serveOpts{})
	eventually(t, "m1 connected", func() bool { return e.connected("m1") })

	e.stop()
	eventually(t, "m1 disconnected", func() bool { return !e.connected("m1") })
	e.start()
	eventually(t, "m1 reconnected", func() bool { return e.connected("m1") })

	if n := len(e.rec.inventories()); n < 2 {
		t.Fatalf("hellos = %d, want a second after the restart", n)
	}
	ops.snapshot(func(f *fakeBackend) {
		if len(f.removed)+len(f.paused)+len(f.unpaused) != 0 {
			t.Fatalf("studios touched across the restart: removed %v paused %v unpaused %v", f.removed, f.paused, f.unpaused)
		}
	})
}

// After a rotate, writing the new token to token-file is enough: each session
// reads it afresh, so the manager reconnects without a restart.
func TestServeRereadsTokenAfterRotate(t *testing.T) {
	e := newJamEnv(t, nil)
	cfg, _ := startServe(t, e, &fakeBackend{}, serveOpts{})
	eventually(t, "m1 connected", func() bool { return e.connected("m1") })

	tok, err := e.hub.Rotate("m1")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "m1 disconnected", func() bool { return !e.connected("m1") })
	if err := os.WriteFile(cfg.TokenFile, []byte(tok.Token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "m1 reconnected with the new token", func() bool { return e.connected("m1") })
}

func TestServeSetsSSHUserCAFromWelcome(t *testing.T) {
	e := newJamEnv(t, []byte("ca-line"))
	ops := &fakeBackend{}
	startServe(t, e, ops, serveOpts{})
	eventually(t, "m1 connected", func() bool { return e.connected("m1") })

	placed, err := e.router.RaiseOn(context.Background(), jam.RaiseSpec{
		ActorID: "w9", Kit: testKit, Placement: jam.Placement{Managers: []string{"m1"}, Timeout: 2 * time.Second},
	}, jam.LaunchCreds{IdentityToken: "t", LaunchSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	ops.snapshot(func(f *fakeBackend) {
		if got := string(f.caFor[placed.Location]); got != "ca-line" {
			t.Fatalf("CA installed in %q = %q, want ca-line (all: %v)", placed.Location, got, f.caFor)
		}
	})
}

// The destinations domain reaches the launcher: a raise over the wire maps
// the spec's subdomain hosts under it to the gateway beside the Jam host.
func TestServeMapsDestinationHosts(t *testing.T) {
	e := newJamEnv(t, nil)
	ops := &fakeBackend{}
	startServe(t, e, ops, serveOpts{domain: "dest.example.com"})
	eventually(t, "m1 connected", func() bool { return e.connected("m1") })

	_, err := e.router.RaiseOn(context.Background(), jam.RaiseSpec{
		ActorID: "w8", Kit: testKit, DestinationHosts: []string{"gh.dest.example.com", "evil.example"},
		Placement: jam.Placement{Managers: []string{"m1"}, Timeout: 2 * time.Second},
	}, jam.LaunchCreds{IdentityToken: "t", LaunchSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	ops.snapshot(func(f *fakeBackend) {
		if want := []string{"jam.example.com", "gh.dest.example.com"}; !slices.Equal(f.addHosts, want) {
			t.Fatalf("addHosts = %v, want %v", f.addHosts, want)
		}
	})
}

// Jam refuses a manager with an unknown token; Serve logs it once at Error and
// backs off the full 30s.
func TestServeLogsJamRefusal(t *testing.T) {
	e := newJamEnv(t, nil)
	var logs syncBuffer
	slept := make(chan time.Duration, 1)
	startServe(t, e, &fakeBackend{}, serveOpts{token: "bogus", logs: &logs, sleep: func(ctx context.Context, d time.Duration) {
		slept <- d
		<-ctx.Done() // one session only
	}})
	select {
	case d := <-slept:
		if d != 30*time.Second {
			t.Fatalf("backoff = %v, want 30s", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve never backed off")
	}
	var errLines []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "level=ERROR") {
			errLines = append(errLines, line)
		}
	}
	if len(errLines) != 1 || !strings.Contains(errLines[0], "refused") || !strings.Contains(errLines[0], "unknown manager token") {
		t.Fatalf("error lines = %q; log:\n%s", errLines, logs.String())
	}
	if e.connected("m1") {
		t.Fatal("m1 connected despite the unknown token")
	}
}

func TestTLSConfig(t *testing.T) {
	dir := t.TempDir()
	notPEM := filepath.Join(dir, "not.pem")
	if err := os.WriteFile(notPEM, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{name: "missing ca-file", cfg: Config{CAFile: filepath.Join(dir, "absent.pem")}, wantErr: "read ca-file"},
		{name: "non-PEM ca-file", cfg: Config{CAFile: notPEM}, wantErr: "holds no PEM certificate"},
		{name: "server name", cfg: Config{ServerName: "jam.internal"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tlsConfig(tc.cfg)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.ServerName != tc.cfg.ServerName || got.RootCAs == nil || got.MinVersion != tls.VersionTLS12 {
				t.Fatalf("tls config = ServerName %q RootCAs %v MinVersion %x", got.ServerName, got.RootCAs != nil, got.MinVersion)
			}
		})
	}
}

// hostBackend is a backend that measures its host.
type hostBackend struct{ *fakeBackend }

func (hostBackend) HostStats(context.Context) (jam.HostStats, error) {
	return jam.HostStats{DiskTotal: 100, DiskUsed: 7}, nil
}

// A backend that is a HostReporter reports its host to Jam after Welcome.
func TestServeReportsHostStats(t *testing.T) {
	e := newJamEnv(t, nil)
	startServe(t, e, hostBackend{&fakeBackend{}}, serveOpts{})
	eventually(t, "host reported", func() bool {
		for _, s := range e.hub.Statuses() {
			if s.Name == "m1" && s.Host != nil && s.Host.DiskUsed == 7 {
				return true
			}
		}
		return false
	})
}

// cleaningBackend measures a 96% full disk until its build cache is pruned.
type cleaningBackend struct {
	*fakeBackend
	mu     sync.Mutex
	pruned bool
}

func (b *cleaningBackend) HostStats(context.Context) (jam.HostStats, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pruned {
		return jam.HostStats{DiskTotal: 100, DiskUsed: 50}, nil
	}
	return jam.HostStats{DiskTotal: 100, DiskUsed: 96}, nil
}
func (*cleaningBackend) PruneDanglingImages(context.Context) error         { return nil }
func (*cleaningBackend) KitImages(context.Context) ([]jam.KitImage, error) { return nil, nil }
func (*cleaningBackend) RemoveImage(context.Context, string) error         { return nil }
func (*cleaningBackend) PruneVolumes(context.Context) error                { return nil }
func (b *cleaningBackend) PruneBuildCache(context.Context) error {
	b.mu.Lock()
	b.pruned = true
	b.mu.Unlock()
	return nil
}

// A backend that is also a HostCleaner is cleaned when its disk is critical,
// and the cleanup reaches Jam at once (not at the next periodic report).
func TestServeCleansAndReportsIt(t *testing.T) {
	e := newJamEnv(t, nil)
	startServe(t, e, &cleaningBackend{fakeBackend: &fakeBackend{}}, serveOpts{})
	eventually(t, "cleanup reported", func() bool {
		for _, s := range e.hub.Statuses() {
			if s.Name == "m1" && s.Host != nil && s.Host.LastCleanup != nil {
				c := s.Host.LastCleanup
				return c.Reason == "critical" && c.Freed == 46 && c.Err == ""
			}
		}
		return false
	})
}

// buildingBackend has no kit image and holds each kit build until release
// closes.
type buildingBackend struct {
	*fakeBackend
	release chan struct{}
}

func (*buildingBackend) HasKitImage(string) (bool, error) { return false, nil }
func (b *buildingBackend) BuildKitImage(dir, tag, base string, args map[string]string, noCache bool) (string, error) {
	<-b.release
	return b.fakeBackend.BuildKitImage(dir, tag, base, args, noCache)
}

// A kit prepare is a prepare-kit activity in the manager's status reports
// while it builds, and is gone once it ends.
func TestServeReportsKitPrepareActivity(t *testing.T) {
	e := newJamEnv(t, nil)
	b := &buildingBackend{fakeBackend: &fakeBackend{}, release: make(chan struct{})}
	startServe(t, e, b, serveOpts{})
	eventually(t, "connected", func() bool { return e.connected("m1") })
	kit := jam.KitRef{ID: "web", Version: 2, Digest: "d1"}
	done := make(chan error, 1)
	go func() {
		_, err := e.router.PrepareKitOn(context.Background(), "m1", jam.KitDefinition{Ref: kit, Kit: studio.StudioKit{Kind: studio.Kind}, Harness: harnessinstall.Default()})
		done <- err
	}()
	// Reports on a change are throttled to one a second.
	eventuallyFor(t, 10*time.Second, "building reported", func() bool {
		a, ok := e.hub.KitActivity(kit, "m1")
		return ok && a.Step == "building" && a.Kit == kit
	})
	close(b.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	eventuallyFor(t, 10*time.Second, "activity gone", func() bool { _, ok := e.hub.KitActivity(kit, ""); return !ok })
}
