package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/mggarofalo/files/internal/blob"
	"github.com/mggarofalo/files/internal/meta"
	"github.com/mggarofalo/files/internal/store"
	"github.com/mggarofalo/files/internal/testpg"
)

type app struct {
	t *testing.T
	h http.Handler
}

func newApp(t *testing.T, maxUpload int64) *app {
	t.Helper()
	db, err := meta.Open(context.Background(), testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	log := slog.New(slog.DiscardHandler)
	s := &Server{Store: store.New(db, blob.NewMemory(), log), PublicURL: "https://files.example", MaxUpload: maxUpload, Log: log}
	return &app{t: t, h: s.Handler()}
}

func (a *app) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

func (a *app) get(target string) *httptest.ResponseRecorder {
	return a.do(httptest.NewRequestWithContext(a.t.Context(), http.MethodGet, target, nil))
}

func (a *app) post(target string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(a.t.Context(), http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.do(req)
}

func (a *app) upload(dir, name, body string, replace bool) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = io.WriteString(fw, body)
	_ = mw.Close()
	target := "/upload" + dir
	if replace {
		target += "?replace=1"
	}
	req := httptest.NewRequestWithContext(a.t.Context(), http.MethodPost, target, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	return a.do(req)
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %.300s", rec.Code, status, rec.Body)
	}
}

func TestFileLifecycle(t *testing.T) {
	a := newApp(t, 1<<20)

	expect(t, a.upload("/notes", "a.txt", "hello <script>alert(1)</script>", false), 201)
	expect(t, a.upload("/notes", "a.txt", "again", false), 409)
	expect(t, a.upload("/", "notes", "x", true), 409)
	expect(t, a.upload("/", "..", "x", false), 400)

	list := a.get("/browse/")
	expect(t, list, 200)
	if !strings.Contains(list.Body.String(), `href="/browse/notes"`) {
		t.Errorf("root listing lacks the folder: %s", list.Body)
	}
	expect(t, a.get("/browse/nope"), 404)
	if rec := a.get("/browse/notes/a.txt"); rec.Code != 302 || rec.Header().Get("Location") != "/view/notes/a.txt" {
		t.Errorf("browse on a file = %d %s", rec.Code, rec.Header().Get("Location"))
	}

	// Text preview is escaped.
	view := a.get("/view/notes/a.txt")
	expect(t, view, 200)
	if strings.Contains(view.Body.String(), "<script>alert") || !strings.Contains(view.Body.String(), "&lt;script&gt;alert(1)") {
		t.Errorf("text preview not escaped")
	}

	// Download.
	raw := a.get("/raw/notes/a.txt")
	expect(t, raw, 200)
	if raw.Body.String() != "hello <script>alert(1)</script>" {
		t.Errorf("raw body = %q", raw.Body)
	}
	if cd := raw.Header().Get("Content-Disposition"); cd != `attachment; filename=a.txt` {
		t.Errorf("disposition = %q", cd)
	}

	// Replace.
	expect(t, a.upload("/notes", "a.txt", "replaced", true), 201)
	if got := a.get("/raw/notes/a.txt").Body.String(); got != "replaced" {
		t.Errorf("after replace = %q", got)
	}

	// Mkdir, move, delete.
	expect(t, a.post("/mkdir", url.Values{"dir": {"/"}, "name": {"empty"}}), 303)
	expect(t, a.post("/mkdir", url.Values{"dir": {"/"}, "name": {"empty"}}), 409)
	expect(t, a.post("/mkdir", url.Values{"dir": {"/"}, "name": {"a/b"}}), 400)
	expect(t, a.post("/move", url.Values{"from": {"/notes"}, "to": {"/archive/notes"}}), 303)
	expect(t, a.get("/raw/archive/notes/a.txt"), 200)
	expect(t, a.post("/move", url.Values{"from": {"/archive"}, "to": {"/archive/x"}}), 400)
	expect(t, a.post("/move", url.Values{"from": {"/archive"}, "to": {"/empty"}}), 409)
	expect(t, a.post("/delete", url.Values{"path": {"/"}}), 400)
	expect(t, a.post("/delete", url.Values{"path": {"/archive"}}), 303)
	expect(t, a.get("/raw/archive/notes/a.txt"), 404)
}

func TestUploadLimit(t *testing.T) {
	a := newApp(t, 1024)
	expect(t, a.upload("/", "big.bin", strings.Repeat("x", 4096), false), 413)
	expect(t, a.get("/raw/big.bin"), 404)
	expect(t, a.upload("/", "small.bin", "ok", false), 201)
}

func TestSafeServing(t *testing.T) {
	a := newApp(t, 1<<20)
	expect(t, a.upload("/", "evil.html", "<script>alert(1)</script>", false), 201)
	expect(t, a.upload("/", "evil.svg", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`, false), 201)
	expect(t, a.upload("/", "doc.pdf", "%PDF-1.4", false), 201)

	html := a.get("/raw/evil.html?inline=1")
	if !strings.HasPrefix(html.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("html inline disposition = %q", html.Header().Get("Content-Disposition"))
	}
	svg := a.get("/raw/evil.svg?inline=1")
	if !strings.HasPrefix(svg.Header().Get("Content-Disposition"), "inline") ||
		!strings.HasPrefix(svg.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("svg headers = %v", svg.Header())
	}
	pdf := a.get("/raw/doc.pdf?inline=1")
	if !strings.HasPrefix(pdf.Header().Get("Content-Disposition"), "inline") ||
		strings.Contains(pdf.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("pdf headers = %v", pdf.Header())
	}
	for _, rec := range []*httptest.ResponseRecorder{html, svg, pdf} {
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Error("missing nosniff")
		}
	}
	// Pages forbid inline script and framing.
	page := a.get("/browse/")
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("page CSP = %q", csp)
	}
}

var linkRE = regexp.MustCompile(`https://files\.example/s/[A-Za-z0-9_-]{43}`)

func TestShareLinks(t *testing.T) {
	a := newApp(t, 1<<20)
	expect(t, a.upload("/", "f.txt", "shared bytes", false), 201)

	rec := a.post("/share", url.Values{"path": {"/f.txt"}, "ttl": {"7d"}})
	expect(t, rec, 200)
	link := linkRE.FindString(rec.Body.String())
	if link == "" {
		t.Fatalf("no link on the page")
	}
	path := strings.TrimPrefix(link, "https://files.example")

	got := a.get(path)
	expect(t, got, 200)
	if got.Body.String() != "shared bytes" || !strings.HasPrefix(got.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("share response = %q %v", got.Body, got.Header())
	}
	expect(t, a.post("/share", url.Values{"path": {"/f.txt"}, "ttl": {"forever"}}), 400)
	expect(t, a.get("/s/garbage"), 404)

	// Follows a rename.
	expect(t, a.post("/move", url.Values{"from": {"/f.txt"}, "to": {"/g.txt"}}), 303)
	if cd := a.get(path).Header().Get("Content-Disposition"); cd != "attachment; filename=g.txt" {
		t.Errorf("after move disposition = %q", cd)
	}

	// JSON create, then revoke by ID from the file page.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/share", strings.NewReader("path=/g.txt&ttl=never"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var out struct{ URL string }
	if err := json.NewDecoder(a.do(req).Body).Decode(&out); err != nil || !linkRE.MatchString(out.URL) {
		t.Fatalf("json share = %+v %v", out, err)
	}
	page := a.get("/view/g.txt").Body.String()
	ids := regexp.MustCompile(`name="id" value="([0-9a-f-]{36})"`).FindAllStringSubmatch(page, -1)
	if len(ids) != 2 {
		t.Fatalf("revoke buttons = %d", len(ids))
	}
	for _, id := range ids {
		expect(t, a.post("/revoke", url.Values{"id": {id[1]}, "path": {"/g.txt"}}), 303)
	}
	expect(t, a.get(path), 404)
	expect(t, a.get(strings.TrimPrefix(out.URL, "https://files.example")), 404)
}

func TestCrossOriginWrite(t *testing.T) {
	a := newApp(t, 1<<20)
	expect(t, a.upload("/", "keep.txt", "x", false), 201)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/delete", strings.NewReader("path=/keep.txt"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	expect(t, a.do(req), 403)
	expect(t, a.get("/raw/keep.txt"), 200)
}
