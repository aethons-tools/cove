package userui

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// Short ids in the Jam app (metafore/books/architecture/usage/jam/ids.md):
// an id or ref in a route's path or query may be a short id, such as
// chn_aa0042, which fullID resolves to the full id; and each JSON field
// tagged short:"<Field>" carries the short id of its struct's Field, an id,
// beside it (writeJSON fills them). The app links with the short ids.

// fullID is s as a full id: a short id resolved (jam.ResolveID), anything
// else as it is. A short id no thing has stays as it is, so the lookup by it
// answers 404 as for any id that doesn't exist. A lookup that fails otherwise
// (the store's error) answers 500 and returns false: it says nothing of
// whether the thing exists. Short ids never change, so each is resolved
// once; but for an app token's, which goes with its token.
func (h *handler) fullID(w http.ResponseWriter, r *http.Request, s string) (string, bool) {
	id, err := h.resolveFull(r.Context(), s)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal", "could not look up the id")
		return "", false
	}
	return id, true
}

// resolveFull is s as a full id (fullID), or "" and the store's error,
// logged.
func (h *handler) resolveFull(ctx context.Context, s string) (string, error) {
	if !ident.IsShort(s) {
		return s, nil
	}
	if id, ok := h.fulls.Load(s); ok {
		return id.(string), nil
	}
	id, err := jam.ResolveID(ctx, h.d.Store, h.shortLog(), s)
	if errors.Is(err, jam.ErrNotFound) {
		return s, nil
	}
	if err != nil {
		h.lg.Error("userui: short id lookup failed", "id", s, "error", err.Error())
		return "", err
	}
	if id.Kind() != ident.AppToken {
		h.fulls.Store(s, string(id))
	}
	return string(id), nil
}

// pathID is the route's path value name as a full id (fullID).
func (h *handler) pathID(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	return h.fullID(w, r, r.PathValue(name))
}

// shortID is id's short id; "" when its kind has none, or it has none.
// Short ids never change, so each is looked up once.
func (h *handler) shortID(ctx context.Context, id string) string {
	if id == "" || !ident.HasShort(ident.ID(id).Kind()) {
		return ""
	}
	if s, ok := h.shorts.Load(id); ok {
		return s.(string)
	}
	s, err := jam.ShortID(ctx, h.d.Store, h.shortLog(), ident.ID(id))
	if err != nil {
		if !errors.Is(err, jam.ErrNotFound) {
			h.lg.Error("userui: short id lookup failed", "id", id, "error", err.Error())
		}
		return ""
	}
	h.shorts.Store(id, s)
	return s
}

// prefetchShort looks up at once the short ids of ids not looked up yet
// (shortID), so a response naming many things looks them up together. It
// returns the ids it found none for.
func (h *handler) prefetchShort(ctx context.Context, ids []ident.ID) map[string]bool {
	var want []ident.ID
	seen := map[ident.ID]bool{}
	for _, id := range ids {
		if id == "" || seen[id] || !ident.HasShort(id.Kind()) {
			continue
		}
		seen[id] = true
		if _, ok := h.shorts.Load(string(id)); !ok {
			want = append(want, id)
		}
	}
	none := map[string]bool{}
	if len(want) == 0 {
		return none
	}
	got, err := jam.ShortIDs(ctx, h.d.Store, h.shortLog(), want)
	if err != nil {
		h.lg.Error("userui: short ids lookup failed", "count", len(want), "error", err.Error())
		return none
	}
	for _, id := range want {
		if s, ok := got[id]; ok {
			h.shorts.Store(string(id), s)
		} else {
			none[string(id)] = true
		}
	}
	return none
}

// shortLog is the intercom's short ids of blobs and boards; none without a
// log.
func (h *handler) shortLog() shortLog {
	if h.d.Log == nil {
		return shortLog{}
	}
	return shortLog{h.d.Log}
}

// shortLog is Deps.Log's short ids (intercom.ShortIDs), none when it is nil.
type shortLog struct{ lg intercom.ShortIDs }

func (l shortLog) ResolveID(ctx context.Context, s string) (ident.ID, error) {
	if l.lg == nil {
		return "", jam.ErrNotFound
	}
	return l.lg.ResolveID(ctx, s)
}

func (l shortLog) ShortID(ctx context.Context, id ident.ID) (string, error) {
	if l.lg == nil {
		return "", jam.ErrNotFound
	}
	return l.lg.ShortID(ctx, id)
}

func (l shortLog) ShortIDs(ctx context.Context, ids []ident.ID) (map[ident.ID]string, error) {
	if l.lg == nil {
		return map[ident.ID]string{}, nil
	}
	return l.lg.ShortIDs(ctx, ids)
}

// writeJSON is writeJSON with v's short id fields filled (fillShort).
func (h *handler) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	p := reflect.New(reflect.TypeOf(v))
	p.Elem().Set(reflect.ValueOf(v))
	var ids []ident.ID
	shortSources(p, &ids)
	h.fillShort(r.Context(), p, h.prefetchShort(r.Context(), ids))
	writeJSON(w, status, p.Interface())
}

// shortSources appends to ids the id of each field a short:"<Field>" field
// in v names (fillShort).
func shortSources(v reflect.Value, ids *[]ident.ID) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			shortSources(v.Elem(), ids)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			shortSources(v.Index(i), ids)
		}
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if src := f.Tag.Get("short"); src != "" {
				*ids = append(*ids, ident.ID(v.FieldByName(src).String()))
				continue
			}
			shortSources(v.Field(i), ids)
		}
	}
}

// fillShort sets each string field tagged short:"<Field>" in v, at any depth
// through pointers, slices and structs, to the short id of Field: none for
// an id in none, which has none.
func (h *handler) fillShort(ctx context.Context, v reflect.Value, none map[string]bool) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			h.fillShort(ctx, v.Elem(), none)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			h.fillShort(ctx, v.Index(i), none)
		}
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() || !v.Field(i).CanSet() {
				continue
			}
			if src := f.Tag.Get("short"); src != "" {
				short := ""
				if id := v.FieldByName(src).String(); !none[id] {
					short = h.shortID(ctx, id)
				}
				v.Field(i).SetString(short)
				continue
			}
			h.fillShort(ctx, v.Field(i), none)
		}
	}
}

// sessionName is how the app names inst: its name, as the New message picker
// does, else its short id (ids.md#names-on-screen), else its full id.
func (h *handler) sessionName(ctx context.Context, inst jam.Instance) string {
	if inst.Name != "" {
		return inst.Name
	}
	if s := h.shortID(ctx, inst.ActorID); s != "" {
		return s
	}
	return inst.ActorID
}

// sessionNamer is sessionName over ctx.
func (h *handler) sessionNamer(ctx context.Context) func(jam.Instance) string {
	return func(inst jam.Instance) string { return h.sessionName(ctx, inst) }
}
