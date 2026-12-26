package appui

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/webapp"
)

// manualHandler serves the customer manual (a static Antora site) under
// /app/manual/. The CSP lets the site load script files from Jam's origin, never
// inline script or style. A directory
// path answers its index.html; a file is served as asked (no index.html
// redirect, so the page's own URL works).
func manualHandler(m fs.FS) http.Handler {
	if !manualBuilt(m) {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "The manual isn't built into this Jam.", http.StatusNotFound)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(r.URL.Path, "/app/manual/")), "/")
		if name == "" {
			name = "."
		}
		if fi, err := fs.Stat(m, name); err == nil && fi.IsDir() {
			if !strings.HasSuffix(r.URL.Path, "/") { // relative links need the slash
				http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
				return
			}
			name = path.Join(name, "index.html")
		}
		f, err := m.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; object-src 'none'")
		if rs, ok := f.(io.ReadSeeker); ok {
			http.ServeContent(w, r, name, time.Time{}, rs)
			return
		}
		b, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "read error", http.StatusInternalServerError)
			return
		}
		http.ServeContent(w, r, name, time.Time{}, strings.NewReader(string(b)))
	})
}

// manualBuilt reports whether m holds a built manual: the help export,
// book.json, which scripts/manual.sh writes. manualHandler serves it, and the
// title bar's ? button links to it.
func manualBuilt(m fs.FS) bool {
	_, err := fs.Stat(m, "book.json")
	return err == nil
}

// manualBoot is the manual app's bootstrap.
type manualBoot struct {
	Brand string `json:"brand"`
}

// manualTree serves the embedded help export (a jam.PublicBookExport as JSON)
// under /app/manual/: book.json as is, its files decoded under files/, and
// the Jam app (which renders the book) for every other path. It parses the
// export once; a malformed one is an error.
func manualTree(book []byte, app fs.FS, brand string) (http.Handler, error) {
	var exp jam.PublicBookExport
	if err := json.Unmarshal(book, &exp); err != nil {
		return nil, fmt.Errorf("manual export: %w", err)
	}
	files := make(map[string][]byte, len(exp.Files))
	for p, enc := range exp.Files {
		b, err := base64.StdEncoding.DecodeString(enc)
		if err != nil {
			return nil, fmt.Errorf("manual export: file %q: %w", p, err)
		}
		files[p] = b
	}
	site := webapp.Handler(webapp.Config{
		Prefix: "/app/manual/", FS: app, Name: "the Jam app", Head: HeadMeta,
		Bootstrap: func(*http.Request) (any, error) { return manualBoot{Brand: brand}, nil },
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/app/manual/")
		switch {
		case rest == "book.json":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(book)
		case strings.HasPrefix(rest, "files/"):
			name := strings.TrimPrefix(rest, "files/")
			b, ok := files[name]
			if !ok || path.Clean(name) != name {
				http.NotFound(w, r)
				return
			}
			ct := mime.TypeByExtension(path.Ext(name))
			if ct == "" {
				ct = "application/octet-stream"
			}
			jam.SafeFileHeaders(w.Header(), ct, path.Base(name))
			w.Write(b)
		default:
			site.ServeHTTP(w, r)
		}
	}), nil
}
