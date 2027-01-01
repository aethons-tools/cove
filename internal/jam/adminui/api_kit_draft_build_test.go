package adminui_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/jam/appui"
)

// rawDo sends a raw-body request with headers, same-origin, as operator op-1.
func rawDo(t *testing.T, h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, rd)
	r.Header.Set("Origin", "http://example.com") // httptest's Host
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, appui.WithPrincipal(r, appui.Principal{Admin: true, Operator: jam.Operator{ID: "op-1"}}))
	return rec
}

// logBuilder builds every draft at once, writing a line to its log.
type logBuilder struct{}

func (logBuilder) BuildKitDraft(_ context.Context, _ jam.KitDefinition, tag string, log io.Writer) (string, error) {
	_, _ = io.WriteString(log, "#1 building "+tag+"\n")
	return "sha256:img", nil
}
func (logBuilder) HasKitDraftImage(string) (bool, error) { return true, nil }

// blockBuilder builds until the build is cancelled.
type blockBuilder struct{ started chan struct{} }

func (b blockBuilder) BuildKitDraft(ctx context.Context, _ jam.KitDefinition, _ string, _ io.Writer) (string, error) {
	close(b.started)
	<-ctx.Done()
	return "", ctx.Err()
}
func (blockBuilder) HasKitDraftImage(string) (bool, error) { return false, nil }

func TestDraftBuildRoutes(t *testing.T) {
	store, _ := draftFixture(t)
	builds := jam.NewKitDraftBuilds(context.Background(), store, jam.OneDraftManager("local", logBuilder{}), slog.New(slog.DiscardHandler))
	var logs bytes.Buffer
	h := adminui.RegisterAppForTest(store, slog.New(slog.NewTextHandler(&logs, nil)), nil, nil, anyCred, nil, adminui.WithKitDraftBuilds(builds))
	etag := draftETag(t, store)
	b, _ := json.Marshal(map[string]string{"etag": etag})
	var v jam.KitDraftBuild
	rec := rawDo(t, h, "POST", "/app/admin/api/kits/app/draft/build", string(b), map[string]string{"Content-Type": "application/json"})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.ID == "" {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	if want := `msg="ui kit draft build-started" operator=op-1 kit=app tree=` + v.Tree[:12] + " build=" + v.ID + "\n"; !strings.Contains(logs.String(), want) {
		t.Errorf("logs missing %q:\n%s", want, logs.String())
	}
	// Building the unchanged draft again, once built, reuses the image: no
	// build starts.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		rec = rawDo(t, h, "GET", "/app/admin/api/kits/app/draft/build?since=0", "", nil)
		if json.Unmarshal(rec.Body.Bytes(), &v) == nil && v.State == jam.DraftBuildSucceeded || time.Now().After(deadline) {
			break
		}
	}
	logs.Reset()
	rec = rawDo(t, h, "POST", "/app/admin/api/kits/app/draft/build", string(b), map[string]string{"Content-Type": "application/json"})
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.State != jam.DraftBuildSucceeded {
		t.Fatalf("again = %d %s", rec.Code, rec.Body)
	}
	if want := `msg="ui kit draft build-reused" operator=op-1 kit=app tree=` + v.Tree[:12] + " build=" + v.ID + " reused=image\n"; !strings.Contains(logs.String(), want) || strings.Contains(logs.String(), "build-started") {
		t.Errorf("logs missing %q:\n%s", want, logs.String())
	}
	builds.Wait(5 * time.Second)
	rec = rawDo(t, h, "GET", "/app/admin/api/kits/app/draft/build?since=0", "", nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.State != jam.DraftBuildSucceeded || !strings.Contains(v.Log, "#1 building") {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	wantErr(t, rawDo(t, h, "GET", "/app/admin/api/kits/app/draft/build?since=-1", "", nil), 400, "bad_request")
	wantErr(t, rawDo(t, h, "POST", "/app/admin/api/kits/app/draft/build/cancel", "", nil), 404, "not_found")

	// Without a builder, Build says why.
	off := adminui.RegisterAppForTest(store, testLogger(), nil, nil, anyCred, nil)
	wantErr(t, rawDo(t, off, "POST", "/app/admin/api/kits/app/draft/build", string(b), map[string]string{"Content-Type": "application/json"}), 503, "unavailable")
}

// Cancel stops the running build and leaves an audit line.
func TestDraftBuildCancel(t *testing.T) {
	store, _ := draftFixture(t)
	bb := blockBuilder{started: make(chan struct{})}
	builds := jam.NewKitDraftBuilds(context.Background(), store, jam.OneDraftManager("local", bb), slog.New(slog.DiscardHandler))
	var logs bytes.Buffer
	h := adminui.RegisterAppForTest(store, slog.New(slog.NewTextHandler(&logs, nil)), nil, nil, anyCred, nil, adminui.WithKitDraftBuilds(builds))
	b, _ := json.Marshal(map[string]string{"etag": draftETag(t, store)})
	if rec := rawDo(t, h, "POST", "/app/admin/api/kits/app/draft/build", string(b), map[string]string{"Content-Type": "application/json"}); rec.Code != 200 {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	<-bb.started
	var v jam.KitDraftBuild
	rec := rawDo(t, h, "POST", "/app/admin/api/kits/app/draft/build/cancel", "", nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.State != jam.DraftBuildFailed {
		t.Fatalf("cancel = %d %s", rec.Code, rec.Body)
	}
	if want := `msg="ui kit draft build-cancelled" operator=op-1 kit=app tree=` + v.Tree[:12] + " build=" + v.ID + "\n"; !strings.Contains(logs.String(), want) {
		t.Errorf("logs missing %q:\n%s", want, logs.String())
	}
}
