package jam

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/blobstore"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

func (f *sqFixture) upload(inst Instance, body string) string {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/squawks/uploads", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok-"+inst.ActorID)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("X-Filename", "log.txt")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	var out struct {
		Ref string `json:"ref"`
	}
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		f.t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	return out.Ref
}

// A session uploads, sends it to its default conversation with no text, and its members
// (another session included) read it; one outside can't.
func TestSquawksAttachRoundTrip(t *testing.T) {
	f := newSqFixture(t)
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	f.defaultGroup(f.standing, f.alice.ID)
	ref := f.upload(f.standing, "line 1\nline 2\n")
	if code, _ := f.send(f.standing, `{"attachments":["`+ref+`"]}`); code != http.StatusOK {
		t.Fatalf("send with only an attachment = %d", code)
	}
	in := f.log.InboxSince(f.alice.ID, 0, 0)
	last := in[len(in)-1]
	if len(last.Parts) != 2 || last.Parts[0].Ref != ref || !intercom.IsFilesOnly(last) || last.Parts[0].Name != "log.txt" || last.Body != "log.txt" {
		t.Fatalf("alice got %+v", last)
	}
	// The sender reads its own attachment back through /squawks/blobs.
	rec := f.do(http.MethodGet, "/squawks/blobs/"+ref, f.standing, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "line 1\nline 2\n" {
		t.Fatalf("session reads = %d %q", rec.Code, rec.Body)
	}
	if rec := f.do(http.MethodGet, "/squawks/blobs/"+ref, f.ticket, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("a session outside the channel reads = %d", rec.Code)
	}
	// Re-sending the same ref, or someone else's, is refused.
	if code, _ := f.send(f.standing, `{"body":"again","attachments":["`+ref+`"]}`); code != http.StatusBadRequest {
		t.Fatalf("re-attach = %d", code)
	}
	if code, _ := f.send(f.ticket, `{"body":"x","attachments":["`+ref+`"]}`); code != http.StatusBadRequest {
		t.Fatalf("someone else's = %d", code)
	}
	if rec := f.do(http.MethodGet, "/squawks/uploads", f.standing, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET uploads = %d", rec.Code)
	}
}

func TestSquawksAttachOff(t *testing.T) {
	f := newSqFixture(t)
	if rec := f.do(http.MethodPost, "/squawks/uploads", f.standing, "x"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("upload off = %d", rec.Code)
	}
	if code, _ := f.send(f.standing, `{"body":"x","attachments":["`+string(ident.New(ident.Blob))+`"]}`); code != http.StatusBadRequest {
		t.Fatalf("refs off = %d", code)
	}
	if code, _ := f.send(f.standing, `{"body":""}`); code != http.StatusBadRequest {
		t.Fatalf("empty send = %d", code)
	}
}

// A person attaches through /me/send.
func TestParticipantSendAttachments(t *testing.T) {
	f := newICFixture(t)
	att := NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20)
	b, err := att.Upload(t.Context(), f.bob.ID, "shot.png", "image/png", strings.NewReader("png"), -1)
	if err != nil {
		t.Fatal(err)
	}
	h := NewParticipantSendHandler(f.store, f.ic, nil)
	h.SetAttachments(att)
	if w := meSend(t, h, f.bob, `{"to":"`+string(f.room.ID)+`","attachments":["`+string(b.ID)+`"]}`); w.Code != http.StatusNoContent {
		t.Fatalf("send = %d %s", w.Code, w.Body)
	}
	got, _ := f.log.GetBlob(b.ID)
	if got.State != intercom.BlobAttached || got.Channel != f.room.ID {
		t.Fatalf("blob = %+v", got)
	}
	if w := meSend(t, h, f.bob, `{"to":"`+string(f.room.ID)+`","body":"x","attachments":["`+string(b.ID)+`"]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("re-attach = %d", w.Code)
	}
}

// The blob route is matched before the suffix routes: a path under
// /squawks/blobs/ never reaches commit (or uploads), and an id with a / is
// refused.
func TestSquawksBlobRouteBeforeSuffixes(t *testing.T) {
	f := newSqFixture(t)
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	for _, p := range []string{"/squawks/blobs/x/commit", "/squawks/blobs/x/uploads", "/squawks/blobs/x/targets"} {
		if rec := f.do(http.MethodPost, p, f.standing, `{"up_to":"1"}`); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d %s, want 405", p, rec.Code, rec.Body)
		}
		if rec := f.do(http.MethodGet, p, f.standing, ""); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %s, want 404", p, rec.Code, rec.Body)
		}
	}
}

// A files-only send names no one's file it may not attach: an unknown ref and
// someone else's get the same refusal, and neither name is echoed.
func TestSquawksFilesOnlyRefusalAlike(t *testing.T) {
	f := newSqFixture(t)
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	f.defaultGroup(f.ticket, f.alice.ID)
	theirs := f.upload(f.standing, "secret")
	unknown := f.do(http.MethodPost, "/squawks", f.ticket, `{"attachments":["`+string(ident.New(ident.Blob))+`"]}`)
	other := f.do(http.MethodPost, "/squawks", f.ticket, `{"attachments":["`+theirs+`"]}`)
	if unknown.Code != http.StatusBadRequest || other.Code != http.StatusBadRequest {
		t.Fatalf("codes = %d, %d", unknown.Code, other.Code)
	}
	if u, o := strings.TrimSpace(unknown.Body.String()), strings.TrimSpace(other.Body.String()); u != o || u != "invalid attachments" {
		t.Fatalf("bodies = %q, %q, want both %q", u, o, "invalid attachments")
	}
}

// The server marks a body it filled with the file names; a sender's own text
// that happens to equal them carries no mark.
func TestSquawksFilesOnlyMark(t *testing.T) {
	f := newSqFixture(t)
	f.h.SetAttachments(NewAttachments(f.log, blobstore.NewMem(), f.ic, 1<<20))
	f.defaultGroup(f.standing, f.alice.ID)
	if code, _ := f.send(f.standing, `{"attachments":["`+f.upload(f.standing, "a")+`"]}`); code != http.StatusOK {
		t.Fatalf("files-only send = %d", code)
	}
	if code, _ := f.send(f.standing, `{"body":"log.txt","attachments":["`+f.upload(f.standing, "b")+`"]}`); code != http.StatusOK {
		t.Fatalf("send with text = %d", code)
	}
	in := f.log.InboxSince(f.alice.ID, 0, 0)
	filled, typed := in[len(in)-2], in[len(in)-1]
	if !intercom.IsFilesOnly(filled) || filled.Body != "log.txt" {
		t.Fatalf("filled = %+v, want marked", filled)
	}
	if intercom.IsFilesOnly(typed) {
		t.Fatalf("typed = %+v, want unmarked", typed)
	}
}
