// Package collabwire holds the studio-collaboration wire types the admin API
// answers with (internal/jam/collabhttp) and its clients decode
// (internal/jam/adminclient). It depends on nothing beyond ident, so a client
// need not pull in the server's dependencies.
package collabwire

import (
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// NoSuchStudio is the 404 body for a studio Jam does not have (ended, or never
// was), so a client can tell it from a 404 for a route that is off.
const NoSuchStudio = "no such studio"

// PortNotExposed is in the 404 body for a tunnel the studio refused because
// the port is not on its allow-list, PortNotAnswering in the 502 body for one
// it refused because nothing answered on the port (SSH's body is exactly it).
const (
	PortNotExposed   = "port not exposed"
	PortNotAnswering = "not answering"
)

// GrantView is a share grant as the API and UI show it.
type GrantView struct {
	User          string    `json:"user"` // the grantee's name
	UserID        ident.ID  `json:"user_id"`
	Rights        []string  `json:"rights"`
	ExpiresAt     time.Time `json:"expires_at"`
	CreatedAt     time.Time `json:"created_at"`
	GrantedBy     string    `json:"granted_by"`      // op:<operator-id> or usr_…
	GrantedByName string    `json:"granted_by_name"` // the grantor's user name when a user, else GrantedBy
	Expired       bool      `json:"expired"`
}

// UserRef names a roster user.
type UserRef struct {
	ID   ident.ID `json:"id"`
	Name string   `json:"name"`
}

// RoleAccess is what the studio's role gives the project's members, per
// right: "members" or "none" (defaults spelled out).
type RoleAccess struct {
	Project string `json:"project"`
	Role    string `json:"role"`
	Preview string `json:"preview"`
	SSH     string `json:"ssh"`
}

// AccessView is who can reach a studio and why: operators always; the
// personal session's requester; project members as the role says; each share
// grant. Live lists the open connections (ssh and preview); Previews the
// exposed previews with their URLs (PreviewsOn false: previews are off).
type AccessView struct {
	Session   string      `json:"session"`
	Requester *UserRef    `json:"requester,omitempty"`
	Role      RoleAccess  `json:"role"`
	Grants    []GrantView `json:"grants"`
	Live      []LiveConn  `json:"live"`
	// PreviewsOn is whether this Jam serves previews at all.
	PreviewsOn bool          `json:"previews_on"`
	Previews   []PreviewView `json:"previews"`
}

// PreviewView is one preview a session exposes.
type PreviewView struct {
	Name string `json:"name"`
	Port int    `json:"port"`
	URL  string `json:"url"`
}

// LiveConn is one open connection into a studio.
type LiveConn struct {
	Session string    `json:"session"`
	User    string    `json:"user"` // usr_… or op:<operator-id>, as in the audit lines
	Name    string    `json:"name"` // display name
	Since   time.Time `json:"since"`
	Right   string    `json:"right"` // "ssh" or "preview"
}

// LiveGroup is a studio's open connections of one user and right: Count of
// them, the oldest since Since.
type LiveGroup struct {
	User  string
	Name  string
	Right string
	Since time.Time
	Count int
}

// GroupLive collapses open connections to one LiveGroup per (user, right),
// in the order each pair first appears (List's oldest first).
func GroupLive(live []LiveConn) []LiveGroup {
	out := []LiveGroup{}
	at := map[[2]string]int{}
	for _, l := range live {
		k := [2]string{l.User, l.Right}
		if i, ok := at[k]; ok {
			out[i].Count++
			if l.Since.Before(out[i].Since) {
				out[i].Since = l.Since
			}
			continue
		}
		at[k] = len(out)
		out = append(out, LiveGroup{User: l.User, Name: l.Name, Right: l.Right, Since: l.Since, Count: 1})
	}
	return out
}
