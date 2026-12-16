package jam

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// What a session sees names things by name and short id
// (metafore/books/architecture/usage/jam/ids.md#names-on-screen): the
// /squawks routes show a channel's, a participant's, an attachment's and a
// board's short id, and take a short id wherever they take a full id. Jam
// itself stores, logs and compares full ids only.

// shortOf is id's short id (ShortID), or id as it is when it has none: a
// user's, or a thing the stores don't number.
func (ic *Intercom) shortOf(id ident.ID) string {
	if ic == nil || id == "" || ic.lg == nil && intercomShortKind(id.Kind()) {
		return string(id)
	}
	if _, err := ident.Parse(string(id)); err == nil && !ident.HasShort(id.Kind()) {
		return string(id)
	}
	s, err := ShortID(context.Background(), ic.store, ic.lg, id)
	if err != nil {
		if !errors.Is(err, ErrNotFound) && ic.log != nil {
			ic.log.Warn("intercom: reading a short id failed", "id", string(id), "err", err.Error())
		}
		return string(id)
	}
	return s
}

// SessionParty is p as a session sees it: its id as its short id, and an
// account, whose handle is the service's, labelled by its short id. A full
// id in its label (a session with no label, or one in a dm's or group's
// member list) shows as its short id too.
func (ic *Intercom) SessionParty(p Party) Party {
	p.ID = ident.ID(ic.shortOf(p.ID))
	if p.Kind == "account" {
		p.Label = string(p.ID)
		return p
	}
	p.Label = ic.shortLabel(p.Label)
	return p
}

// shortLabel is label with each ", "-separated name that is a full id
// replaced by its short id; " (archived)" stays at its end.
func (ic *Intercom) shortLabel(label string) string {
	base, archived := strings.CutSuffix(label, " (archived)")
	names := strings.Split(base, ", ")
	for i, n := range names {
		if id, err := ident.Parse(n); err == nil && ident.HasShort(id.Kind()) {
			names[i] = ic.shortOf(id)
		}
	}
	out := strings.Join(names, ", ")
	if archived {
		out += " (archived)"
	}
	return out
}

// sessionParts is parts as a session sees them: each attachment's ref as its
// short id.
func (ic *Intercom) sessionParts(parts []intercom.Part) []intercom.Part {
	if len(parts) == 0 {
		return parts
	}
	out := make([]intercom.Part, len(parts))
	for i, p := range parts {
		if p.Ref != "" {
			p.Ref = ic.shortOf(ident.ID(p.Ref))
		}
		out[i] = p
	}
	return out
}

// ShortIDHeader names, on a download a session may read (an attachment, a
// board's snapshot), the short id of what it is, which the studio's tools
// name the file they write by: so a full id in the request still leads to
// ~/attachments/<short id>-<name>.
const ShortIDHeader = "X-Short-Id"

// shortIDOnOK is w, setting ShortIDHeader to short on a 200 only: a refusal
// says nothing of a thing the session may not see.
func shortIDOnOK(w http.ResponseWriter, short string) http.ResponseWriter {
	return &shortIDWriter{ResponseWriter: w, short: short}
}

type shortIDWriter struct {
	http.ResponseWriter
	short string
	wrote bool
}

func (w *shortIDWriter) WriteHeader(code int) {
	if !w.wrote && code == http.StatusOK {
		w.Header().Set(ShortIDHeader, w.short)
	}
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *shortIDWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}
