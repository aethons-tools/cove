package userui

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/jam/collab"
)

// An admin viewer frames as an operator, and its token's expiry rides along
// so the frame session and its connections end then (COV-264).
func TestCollabPrincipalCarriesOperatorExpiry(t *testing.T) {
	exp := time.Date(2027, 1, 2, 3, 0, 0, 0, time.UTC)
	alice := jam.Participant{UserID: ident.New(ident.User), Name: "alice"}
	r := appui.WithPrincipal(httptest.NewRequest("GET", "/", nil), appui.Principal{User: &alice, Admin: true, Operator: jam.Operator{ID: "op-1", Expires: exp}})
	if got := collabPrincipal(r, alice); got != (collab.Principal{UserID: alice.UserID, Operator: "op-1", Expires: exp}) {
		t.Fatalf("admin: %+v", got)
	}
	r = appui.WithPrincipal(httptest.NewRequest("GET", "/", nil), appui.Principal{User: &alice})
	if got := collabPrincipal(r, alice); got != (collab.Principal{UserID: alice.UserID}) {
		t.Fatalf("member: %+v", got)
	}
}

func TestMintLimiterSlides(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newMintLimiter(func() time.Time { return now })
	alice, bob := ident.New(ident.User), ident.New(ident.User)
	for range maxFrameMints {
		if !l.allow(alice) {
			t.Fatal("refused under the cap")
		}
		now = now.Add(time.Second)
	}
	if l.allow(alice) {
		t.Fatal("allowed over the cap")
	}
	if !l.allow(bob) {
		t.Fatal("one user's mints count against another")
	}
	// The oldest falls out of the window: one more is allowed, then not.
	now = time.Unix(1000, 0).Add(frameMintWindow)
	if !l.allow(alice) {
		t.Fatal("still refused once the oldest left the window")
	}
	if l.allow(alice) {
		t.Fatal("allowed two after one left the window")
	}
}
