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
// answers 404 as for any id that doesn't exist.
func (h *handler) fullID(ctx context.Context, s string) string {
	if !ident.IsShort(s) {
		return s
	}
	id, err := jam.ResolveID(ctx, h.d.Store, h.shortLog(), s)
	if err != nil {
		if !errors.Is(err, jam.ErrNotFound) {
			h.lg.Error("userui: short id lookup failed", "id", s, "error", err.Error())
		}
		return s
	}
	return string(id)
}

// pathID is the route's path value name as a full id (fullID).
func (h *handler) pathID(r *http.Request, name string) string {
	return h.fullID(r.Context(), r.PathValue(name))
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

// writeJSON is writeJSON with v's short id fields filled (fillShort).
func (h *handler) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	p := reflect.New(reflect.TypeOf(v))
	p.Elem().Set(reflect.ValueOf(v))
	h.fillShort(r.Context(), p)
	writeJSON(w, status, p.Interface())
}

// fillShort sets each string field tagged short:"<Field>" in v, at any depth
// through pointers, slices and structs, to the short id of Field.
func (h *handler) fillShort(ctx context.Context, v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			h.fillShort(ctx, v.Elem())
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			h.fillShort(ctx, v.Index(i))
		}
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() || !v.Field(i).CanSet() {
				continue
			}
			if src := f.Tag.Get("short"); src != "" {
				v.Field(i).SetString(h.shortID(ctx, v.FieldByName(src).String()))
				continue
			}
			h.fillShort(ctx, v.Field(i))
		}
	}
}
