package colima

import (
	"errors"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/backend"
	"github.com/aethons-tools/cove/internal/runner"
)

func TestRunEphemeralArgs(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	// No digest (legacy manifest): the ephemeral run falls back to the tag.
	inst, err := c.RunEphemeral("img:tag", "", "disp-1", []string{"jam.work"}, nil, nil, "", false)
	if err != nil {
		t.Fatalf("RunEphemeral: %v", err)
	}
	if inst.Container != "disp-1" || inst.Image != "img:tag" {
		t.Fatalf("instance = %+v", inst)
	}
	got := strings.Join(f.Calls[len(f.Calls)-1].Args, " ")
	for _, want := range []string{"run -d", "--name disp-1", "--rm", "--label jam.work", "--init", "-p 127.0.0.1::2222", "img:tag"} {
		if !strings.Contains(got, want) {
			t.Errorf("run args missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "-v ") {
		t.Errorf("ephemeral run must not mount a volume:\n%s", got)
	}
	// No image.dns configured (nil): no --dns flag, so the container inherits
	// Docker's default resolver (COV-106).
	if strings.Contains(got, "--dns") {
		t.Errorf("ephemeral run with no image.dns must not pin a resolver:\n%s", got)
	}
}

// TestRunEphemeralDNS: a configured image.dns pins the container's resolvers,
// one --dns pair per IP, on the ephemeral dispatch run (COV-106).
func TestRunEphemeralDNS(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	// Jam add-hosts render as --add-host h:host-gateway (COV-138)
	fh := &runner.Fake{}
	if _, err := NewWithContext(fh, "").RunEphemeral("img:tag", "", "disp-1", []string{"jam.work"}, nil, []string{"jam.local"}, "", false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dockerCall(fh.Calls, "run"), " "); !strings.Contains(got, "--add-host jam.local:host-gateway") {
		t.Fatalf("ephemeral run must map the Jam host:\n%s", got)
	}
	// a Jam IP maps it there instead (COV-949)
	fi := &runner.Fake{}
	if _, err := NewWithContext(fi, "").RunEphemeral("img:tag", "", "disp-1", []string{"jam.work"}, nil, []string{"jam.local"}, "192.0.2.10", false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dockerCall(fi.Calls, "run"), " "); !strings.Contains(got, "--add-host jam.local:192.0.2.10") || strings.Contains(got, "host-gateway") {
		t.Fatalf("ephemeral run must map the Jam host to the Jam IP:\n%s", got)
	}

	if _, err := c.RunEphemeral("img:tag", "", "disp-1", []string{"jam.work"}, []string{"10.0.0.53", "10.0.0.54"}, nil, "", false); err != nil {
		t.Fatalf("RunEphemeral: %v", err)
	}
	got := strings.Join(f.Calls[len(f.Calls)-1].Args, " ")
	for _, want := range []string{"--dns 10.0.0.53", "--dns 10.0.0.54"} {
		if !strings.Contains(got, want) {
			t.Errorf("run args missing %q:\n%s", want, got)
		}
	}
}

// TestRunEphemeralPinsDigest: like the persistent create path, the ephemeral
// dispatch run pins the built-image digest when one was captured, running it
// instead of the mutable tag while still recording the tag for display (COV-78).
func TestRunEphemeralPinsDigest(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	inst, err := c.RunEphemeral("img:tag", "sha256:cafe", "disp-1", []string{"jam.work"}, nil, nil, "", false)
	if err != nil {
		t.Fatalf("RunEphemeral: %v", err)
	}
	if inst.Image != "img:tag" || inst.ImageDigest != "sha256:cafe" {
		t.Fatalf("instance must keep the tag and record the digest: %+v", inst)
	}
	got := strings.Join(f.Calls[len(f.Calls)-1].Args, " ")
	if !strings.Contains(got, "sha256:cafe") || strings.Contains(got, "img:tag") {
		t.Errorf("ephemeral run must pin the digest, not the tag:\n%s", got)
	}
}

// TestRunEphemeralDocker: a docker:true dispatch runs the ephemeral worker under
// Sysbox too — --runtime=sysbox-runc, -e JAM_DOCKER=1, and a -docker cache volume
// named after the worker container — after asserting the runtime is present
// (COV-117). docker:false is byte-for-byte the pre-COV-117 argv (asserted above).
func TestRunEphemeralDocker(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: sysboxRuntimesOutput}}}
	c := NewWithContext(f, "")
	if _, err := c.RunEphemeral("img:tag", "", "disp-1", []string{"jam.work"}, nil, nil, "", true); err != nil {
		t.Fatalf("RunEphemeral: %v", err)
	}
	got := strings.Join(f.Calls[len(f.Calls)-1].Args, " ")
	for _, want := range []string{"--runtime=sysbox-runc", "-e JAM_DOCKER=1", "-v disp-1-docker:/var/lib/docker"} {
		if !strings.Contains(got, want) {
			t.Errorf("docker:true ephemeral run missing %q:\n%s", want, got)
		}
	}
	for _, banned := range []string{"--privileged", "docker.sock", "--device", "--security-opt"} {
		if strings.Contains(got, banned) {
			t.Errorf("docker:true ephemeral run must never emit %q:\n%s", banned, got)
		}
	}
	// docker:true boots systemd as PID 1, so tini (--init) is omitted (COV-118).
	if strings.Contains(got, "--init") {
		t.Errorf("docker:true ephemeral run must omit --init (systemd is PID 1):\n%s", got)
	}
}

// TestRunEphemeralDockerRequiresSysbox: docker:true dispatch fails fast with the
// actionable message when the VM daemon lacks the sysbox-runc runtime (COV-117).
func TestRunEphemeralDockerRequiresSysbox(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: `{"runc":{"path":"runc"}}`}}}
	c := NewWithContext(f, "")
	_, err := c.RunEphemeral("img:tag", "", "disp-1", []string{"jam.work"}, nil, nil, "", true)
	if err == nil || !strings.Contains(err.Error(), "sysbox-runc") {
		t.Fatalf("docker:true dispatch must fail actionably without sysbox-runc; err=%v", err)
	}
	if dockerCall(f.Calls, "run") != nil {
		t.Fatalf("preflight must fail before running the container: %+v", f.Calls)
	}
}

// TestRunEphemeralMounts: each Mount becomes `-v <volume>:<target>` on the
// --rm run — named volumes survive --rm, so a re-run re-attaches them (COV-249).
func TestRunEphemeralMounts(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	if _, err := c.RunEphemeral("img:tag", "", "jam-studio-s1", []string{"jam.studio"}, nil, nil, "", false,
		backend.Mount{Volume: "jam-studio-s1-agent-data", Target: "/agent-data"},
		backend.Mount{Volume: "jam-studio-s1-workspace", Target: "/home/agent/workspace"},
	); err != nil {
		t.Fatalf("RunEphemeral: %v", err)
	}
	got := strings.Join(dockerCall(f.Calls, "run"), " ")
	for _, want := range []string{"--rm", "-v jam-studio-s1-agent-data:/agent-data", "-v jam-studio-s1-workspace:/home/agent/workspace"} {
		if !strings.Contains(got, want) {
			t.Errorf("run args missing %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, " img:tag") {
		t.Errorf("image must stay the last run arg:\n%s", got)
	}
}

// TestRemoveVolumes: `docker volume rm -f <names...>` (absent = no-op); no
// names runs nothing.
func TestRemoveVolumes(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	if err := c.RemoveVolumes(); err != nil || len(f.Calls) != 0 {
		t.Fatalf("no names: err=%v calls=%v; want a no-op", err, f.Calls)
	}
	if err := c.RemoveVolumes("a-agent-data", "a-workspace"); err != nil {
		t.Fatalf("RemoveVolumes: %v", err)
	}
	if got := strings.Join(dockerCall(f.Calls, "volume"), " "); got != "volume rm -f a-agent-data a-workspace" {
		t.Errorf("args = %q", got)
	}
}

// TestCreateVolumeLabels: `docker volume create --label k=v <name>`, so a
// state volume carries its owner from the moment it exists (COV-249).
func TestCreateVolumeLabels(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	if err := c.CreateVolume("v1", "jam.studio.state=standing-a-b-c"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dockerCall(f.Calls, "volume"), " "); got != "volume create --label jam.studio.state=standing-a-b-c v1" {
		t.Errorf("args = %q", got)
	}
}

// TestListVolumes: lists the volumes carrying a label key (and every match
// label=value), name → the key's value.
func TestListVolumes(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "v1\tid-1\nv2\tid-2\n\n"}}}
	c := NewWithContext(f, "")
	got, err := c.ListVolumes("jam.studio.state", "jam.studio.jam=j1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["v1"] != "id-1" || got["v2"] != "id-2" {
		t.Fatalf("got %v", got)
	}
	args := strings.Join(dockerCall(f.Calls, "volume"), " ")
	if !strings.Contains(args, "volume ls --filter label=jam.studio.state --filter label=jam.studio.jam=j1 --format") || !strings.Contains(args, `{{.Label "jam.studio.state"}}`) {
		t.Errorf("args = %q", args)
	}
}

// TestPauseUnpauseArgs: Pause/Unpause shell out to `docker pause`/`docker
// unpause` on the named container, mirroring RemoveContainer's preflight +
// dargs shape (COV-162).
func TestPauseUnpauseArgs(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	if err := c.Pause("cove-1"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := c.Unpause("cove-1"); err != nil {
		t.Fatalf("Unpause: %v", err)
	}
	if got := strings.Join(dockerCall(f.Calls, "pause"), " "); got != "pause cove-1" {
		t.Errorf("Pause args = %q; want %q", got, "pause cove-1")
	}
	if got := strings.Join(dockerCall(f.Calls, "unpause"), " "); got != "unpause cove-1" {
		t.Errorf("Unpause args = %q; want %q", got, "unpause cove-1")
	}
}

func TestPauseIdempotentWhenAlreadyPaused(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "Error response from daemon: container abc is already paused", Err: &runner.ExitError{Code: 1}}}}
	if err := NewWithContext(f, "").Pause("abc"); err != nil {
		t.Fatalf("Pause of an already-paused container must be a no-op success, got %v", err)
	}
}

func TestPausePropagatesRealError(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "Error response from daemon: No such container: abc", Err: &runner.ExitError{Code: 1}}}}
	if err := NewWithContext(f, "").Pause("abc"); err == nil {
		t.Fatal("Pause must propagate a non-benign docker error")
	}
}

func TestUnpauseIdempotentWhenNotPaused(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "Error response from daemon: container abc is not paused", Err: &runner.ExitError{Code: 1}}}}
	if err := NewWithContext(f, "").Unpause("abc"); err != nil {
		t.Fatalf("Unpause of a non-paused container must be a no-op success, got %v", err)
	}
}

// TestRunEphemeralLabels: each label becomes one `--label <l>`, in order.
func TestRunEphemeralLabels(t *testing.T) {
	f := &runner.Fake{}
	c := NewWithContext(f, "")
	if _, err := c.RunEphemeral("img:tag", "", "cove-w1", []string{"jam.studio", "jam.studio.actor=w1"}, nil, nil, "", false); err != nil {
		t.Fatalf("RunEphemeral: %v", err)
	}
	if got := strings.Join(dockerCall(f.Calls, "run"), " "); !strings.Contains(got, "--label jam.studio --label jam.studio.actor=w1") {
		t.Errorf("args = %q", got)
	}
}

// TestListContainersArgvAndParse: docker ps filtered by key and every match
// label; name -> key's value.
func TestListContainersArgvAndParse(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "cove-w1\tw1\ncove-w2\tw2\n"}}}
	c := NewWithContext(f, "")
	got, err := c.ListContainers("jam.studio.actor", "jam.studio.manager=m1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["cove-w1"] != "w1" || got["cove-w2"] != "w2" {
		t.Fatalf("got %v", got)
	}
	want := "ps --filter label=jam.studio.actor --filter label=jam.studio.manager=m1 --format {{.Names}}\t{{.Label \"jam.studio.actor\"}}"
	if a := strings.Join(dockerCall(f.Calls, "ps"), " "); a != want {
		t.Errorf("args = %q; want %q", a, want)
	}
	empty, err := NewWithContext(&runner.Fake{Outputs: []runner.FakeResult{{Stdout: ""}}}, "").ListContainers("k")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty = %v, %v", empty, err)
	}
}

// TestRemoveContainerAbsentIsSuccess: a daemon "No such container" is success;
// any other failure is returned.
func TestRemoveContainerAbsentIsSuccess(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "Error response from daemon: No such container: cove-w1", Err: &runner.ExitError{Code: 1}}}}
	if err := NewWithContext(f, "").RemoveContainer("cove-w1"); err != nil {
		t.Fatalf("absent container must be success, got %v", err)
	}
	if got := strings.Join(dockerCall(f.Calls, "rm"), " "); got != "rm -f cove-w1" {
		t.Errorf("args = %q", got)
	}
	g := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "Error response from daemon: boom", Err: &runner.ExitError{Code: 1}}}}
	if err := NewWithContext(g, "").RemoveContainer("cove-w1"); err == nil {
		t.Fatal("other failures must propagate")
	}
}

// TestDockerIdempotentErrorCarriesOutput: a non-benign failure keeps docker's
// own message (trimmed) and still wraps the exit error.
func TestDockerIdempotentErrorCarriesOutput(t *testing.T) {
	f := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "Error response from daemon: removal of container cove-w1 is already in progress\n", Err: &runner.ExitError{Code: 1}}}}
	err := NewWithContext(f, "").RemoveContainer("cove-w1")
	if err == nil || !strings.HasSuffix(err.Error(), ": Error response from daemon: removal of container cove-w1 is already in progress") {
		t.Fatalf("err = %q, want docker's message", err)
	}
	var ee *runner.ExitError
	if !errors.As(err, &ee) || ee.Code != 1 {
		t.Fatalf("err = %v, want it to wrap the exit error", err)
	}
}
