package appui

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestManualNotBuilt(t *testing.T) {
	rec := httptest.NewRecorder()
	manualHandler(fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequest("GET", "/app/manual/", nil))
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "isn't built") {
		t.Fatalf("got %d %q", rec.Code, rec.Body)
	}
}

func TestManualBuiltFromHelpExport(t *testing.T) {
	if !manualBuilt(fstest.MapFS{"book.json": {Data: []byte(`{"pages":[]}`)}}) {
		t.Error("book.json present: want built")
	}
	if manualBuilt(fstest.MapFS{"index.html": {Data: []byte("<html>")}}) {
		t.Error("only a protophor build's index.html: want not built")
	}
}

func TestManualCSP(t *testing.T) {
	fsys := fstest.MapFS{"book.json": {Data: []byte(`{"pages":[]}`)}, "index.html": {Data: []byte("manual page")}}
	rec := httptest.NewRecorder()
	manualHandler(fsys).ServeHTTP(rec, httptest.NewRequest("GET", "/app/manual/", nil))
	if rec.Code != 200 {
		t.Fatalf("code = %d", rec.Code)
	}
	want := "default-src 'self'; script-src 'self'; object-src 'none'"
	if got := rec.Header().Get("Content-Security-Policy"); got != want {
		t.Errorf("CSP = %q, want %q", got, want)
	}
}

func TestManualPaths(t *testing.T) {
	h := manualHandler(fstest.MapFS{
		"book.json":               {Data: []byte(`{"pages":[]}`)},
		"index.html":              {Data: []byte("root")},
		"jam/released/index.html": {Data: []byte("page")},
	})
	for _, tc := range []struct {
		path string
		code int
		body string
	}{
		{"/app/manual/", 200, "root"},
		{"/app/manual/jam/released/", 200, "page"},
		{"/app/manual/jam/released", 301, ""},
		{"/app/manual/nope.html", 404, ""},
		{"/app/manual/../../etc/passwd", 404, ""},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s: %d %q, want %d %q", tc.path, rec.Code, rec.Body, tc.code, tc.body)
		}
	}
}

const testExport = `{"book":{},"pages":[],"files":{"images/a.png":"` + "iVBORw0KGgo=" + `"}}`

func TestManualTreeServesTheExport(t *testing.T) {
	h, err := manualTree([]byte(testExport), fstest.MapFS{}, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/app/manual/book.json", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" ||
		rec.Header().Get("Cache-Control") != "no-store" || rec.Body.String() != testExport {
		t.Fatalf("got %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
}

func TestManualTreeServesFiles(t *testing.T) {
	h, _ := manualTree([]byte(testExport), fstest.MapFS{}, "Acme")
	want, _ := base64.StdEncoding.DecodeString("iVBORw0KGgo=")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/app/manual/files/images/a.png", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline") ||
		rec.Header().Get("Content-Security-Policy") != "sandbox" || rec.Body.String() != string(want) {
		t.Fatalf("got %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	for _, p := range []string{"files/../x", "files/nope.png"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/app/manual/"+p, nil)
		h.ServeHTTP(rec, req)
		if rec.Code != 404 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

func TestManualTreeServesTheApp(t *testing.T) {
	app := fstest.MapFS{"index.html": {Data: []byte("<html><head><!--jam:head--></head><body><!--jam:bootstrap--></body></html>")}}
	h, _ := manualTree([]byte(testExport), app, "Acme")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/app/manual/projects/change-a-book", nil))
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(rec.Body.String(), `"brand":"Acme"`) {
		t.Fatalf("got %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/app/manual/assets/x.js", nil))
	if rec.Code != 404 {
		t.Errorf("assets: %d", rec.Code)
	}
}

func TestManualTreeRefusesBadJSON(t *testing.T) {
	if _, err := manualTree([]byte("{"), fstest.MapFS{}, ""); err == nil {
		t.Fatal("want an error")
	}
}

// With no book.json (a stray static index.html doesn't count), the manual
// isn't built.
func TestManualWithoutBookJSONIsNotBuilt(t *testing.T) {
	mux := Handler(Deps{Gate: NewGate(GateConfig{Log: discardLog()}), ManualBook: nil, Manual: fstest.MapFS{"index.html": {Data: []byte("root")}}, App: fstest.MapFS{}})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/app/manual/", nil)
	req.RemoteAddr, req.Host = "127.0.0.1:1234", "127.0.0.1:8443"
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "isn't built") {
		t.Fatalf("got %d %q", rec.Code, rec.Body)
	}
}
