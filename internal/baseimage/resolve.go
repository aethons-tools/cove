package baseimage

import (
	"fmt"
	"io"
	"strings"

	"github.com/aethons-tools/cove/internal/basedigest"
	"github.com/aethons-tools/cove/internal/legacynames"
)

// Docker is the minimal execution surface the resolver needs. The backend
// implements it (pinned to its docker context); the resolver stays I/O-free so
// its selection + gate logic is unit-tested against a fake.
type Docker interface {
	// Build builds the image whose context is contextDir (a kit image/ dir with a
	// Dockerfile) and returns a ref for the resulting image that is usable both as
	// a `FROM ${BASE}` base and for a provenance-gate inspect (the backend tags the
	// bare local image ID under a local tag and returns that).
	Build(contextDir string) (string, error)
	// Layers returns ref's OCI rootfs diff_ids (pulling ref if needed).
	Layers(ref string) ([]string, error)
}

// Spec is the base-selection input for one build. Exactly the first non-empty of
// DockerfileDir / Base / DefaultRef is used (the caller keeps the first two
// mutually exclusive).
type Spec struct {
	DockerfileDir   string // kit image/ dir to build as the base; wins if set
	Base            string // config.yml image.base; used if DockerfileDir == ""
	DefaultRef      string // jam-studio-base@<blessed[0]>; used if both empty
	AllowUnverified bool   // --allow-unverified-base: downgrade a failed gate to a warning

	// BlessedLayers, when set, returns a blessed ref's diff_ids embedded at build
	// time (basedigest.BlessedLayers for the build arch); ok=false means none are
	// embedded. The gate compares embedded layers without docker and calls
	// Docker.Layers (inspect, pulling if needed) only for a ref without them.
	BlessedLayers func(ref string) (layers []string, ok bool)
}

// blessedLayers reads a blessed ref's diff_ids — embedded when available, else
// via docker — and names the source for the reject diagnostic.
func (s Spec) blessedLayers(d Docker, ref string) ([]string, string, error) {
	if s.BlessedLayers != nil {
		if l, ok := s.BlessedLayers(ref); ok && len(l) > 0 {
			return l, "embedded", nil
		}
	}
	l, err := d.Layers(ref)
	return l, "docker", err
}

// Resolve selects the base image the sealed hardening layer is applied FROM, runs
// the provenance gate against the blessed jam-studio-base(s), and returns the ref
// to pass as the hardening build's BASE arg. A base that descends from no blessed
// image is rejected — unless spec.AllowUnverified, which downgrades the rejection
// to a loud warning on warn and proceeds.
func Resolve(d Docker, s Spec, blessedRefs []string, warn io.Writer) (string, error) {
	ref, userChosen, err := resolveRef(d, s)
	if err != nil {
		return "", err
	}
	if userChosen && isPreRenameRepo(ref) {
		return "", fmt.Errorf("base image %s was renamed %s; update the kit (metafore/books/architecture/usage/jam/renamed-from-at.md)",
			legacynames.BaseImageRepo, basedigest.Image)
	}
	// The default ref IS a blessed jam-studio-base (we pin it), so it is trusted by
	// construction — no inspection needed. Only a kit-chosen base (image.base or an
	// image/Dockerfile) must prove its provenance.
	if !userChosen {
		return ref, nil
	}

	child, err := d.Layers(ref)
	if err != nil {
		return "", fmt.Errorf("read base image layers for %s: %w", ref, err)
	}

	// Read the blessed refs in order and stop at the first the base descends
	// from: layers embedded at build time are free, but a ref without them is
	// read via docker (which may pull it), and one match is all the gate needs. On a
	// reject every ref has been read, so the diagnostic explains itself: which
	// blessed refs could be read, how their layers compare to the resolved base,
	// and — crucially — whether a ref yielded no layers at all (which reads
	// identically to "not descended" without this note, e.g. inspecting a
	// multi-arch index digest that has no .RootFS).
	var diag strings.Builder
	fmt.Fprintf(&diag, "resolved base %s: %s\n", ref, summarizeLayers(child))
	for _, br := range blessedRefs {
		switch layers, src, err := s.blessedLayers(d, br); {
		case err != nil:
			fmt.Fprintf(&diag, "  blessed %s: could NOT read layers: %v\n", br, err)
		case len(layers) == 0:
			fmt.Fprintf(&diag, "  blessed %s: inspect returned no layers — a multi-arch index digest? "+
				"the gate needs a per-arch image's diff_ids\n", br)
		case DescendsFrom(child, layers):
			return ref, nil
		default:
			fmt.Fprintf(&diag, "  blessed %s: %s, %s [base descends from it: %v]\n",
				br, summarizeLayers(layers), src, DescendsFrom(child, layers))
		}
	}

	if s.AllowUnverified {
		fmt.Fprintf(warn, "%s\nWARNING: base %s does not descend from any blessed jam-studio-base.\n%s"+
			"The sealed hardening layer cannot verify its prerequisites (egress stack, agent\n"+
			"user, expected layout). Proceeding only because --allow-unverified-base was set.\n%s\n",
			warnRule, ref, diag.String(), warnRule)
		return ref, nil
	}
	return "", fmt.Errorf("base %s does not descend from any blessed jam-studio-base "+
		"(the sealed hardening layer cannot trust its prerequisites):\n%s"+
		"Pass --allow-unverified-base to override (at your own risk)", ref, diag.String())
}

// summarizeLayers renders a layer list for the gate's diagnostic: count plus the
// first and last short digests, enough to eyeball where two lists diverge.
func summarizeLayers(layers []string) string {
	if len(layers) == 0 {
		return "0 layers"
	}
	if len(layers) == 1 {
		return "1 layer (" + shortDigest(layers[0]) + ")"
	}
	return fmt.Sprintf("%d layers (first %s … last %s)", len(layers),
		shortDigest(layers[0]), shortDigest(layers[len(layers)-1]))
}

func shortDigest(l string) string {
	l = strings.TrimPrefix(l, "sha256:")
	if len(l) > 12 {
		return l[:12]
	}
	return l
}

const warnRule = "!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!"

// resolveRef picks the base ref per the design's precedence: a kit Dockerfile is
// built (its image ID becomes the base), else image.base, else the default. The
// bool reports whether the base was kit-chosen (and so must pass the gate); the
// default is blessed by construction.
func resolveRef(d Docker, s Spec) (string, bool, error) {
	switch {
	case s.DockerfileDir != "":
		id, err := d.Build(s.DockerfileDir)
		if err != nil {
			return "", false, fmt.Errorf("build kit base image (%s): %w", s.DockerfileDir, err)
		}
		return id, true, nil
	case s.Base != "":
		return s.Base, true, nil
	default:
		return s.DefaultRef, false, nil
	}
}

// isPreRenameRepo reports whether ref names the pre-rename base repository
// (by tag or digest). The layer gate alone would pass it: a re-cut base has
// the same layers under the new name.
func isPreRenameRepo(ref string) bool {
	rest, ok := strings.CutPrefix(ref, legacynames.BaseImageRepo)
	return ok && (rest == "" || rest[0] == '@' || rest[0] == ':')
}
