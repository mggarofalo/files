// Package web serves the HTML interface, the byte downloads and share links.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mggarofalo/files/internal/blob"
	"github.com/mggarofalo/files/internal/store"
	"github.com/mggarofalo/files/internal/tree"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// textPreviewBytes is how much of a text file the preview page shows.
const textPreviewBytes = 256 << 10

// Server is the HTTP interface.
type Server struct {
	Store     *store.Store
	PublicURL string // base for share links, e.g. https://files.example.com; "" derives it from the request
	MaxUpload int64  // largest accepted request body, in bytes
	Log       *slog.Logger

	pages map[string]*template.Template
}

// Public reports the paths that need no login: share links and the health check.
func Public(path string) bool {
	return path == "/healthz" || strings.HasPrefix(path, "/s/")
}

// Handler returns the routes. Authentication is the caller's (internal/auth);
// cross-origin writes are refused here.
func (s *Server) Handler() http.Handler {
	s.pages = parsePages()
	static, _ := fs.Sub(staticFS, "static")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/browse/", http.StatusFound)
	})
	mux.HandleFunc("GET /healthz", s.health)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /browse/{path...}", s.browse)
	mux.HandleFunc("GET /view/{path...}", s.view)
	mux.HandleFunc("GET /raw/{path...}", s.raw)
	mux.HandleFunc("POST /upload/{path...}", s.upload)
	mux.HandleFunc("POST /mkdir", s.mkdir)
	mux.HandleFunc("POST /move", s.move)
	mux.HandleFunc("POST /delete", s.delete)
	mux.HandleFunc("POST /share", s.share)
	mux.HandleFunc("POST /revoke", s.revoke)
	mux.HandleFunc("GET /s/{token}", s.shared)

	return http.NewCrossOriginProtection().Handler(securityHeaders(mux))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		// Pages; byte responses replace this with their own (see serveBytes).
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
			"media-src 'self'; frame-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	_, _ = io.WriteString(w, "ok\n")
}

// pathValue reads and canonicalises a {path...} wildcard.
func pathValue(r *http.Request) (string, error) { return tree.Clean(r.PathValue("path")) }

// fail maps a store error to a status and writes it.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, store.ErrNotFound), errors.Is(err, blob.ErrNotFound):
		status = http.StatusNotFound
	case store.IsConflict(err):
		status = http.StatusConflict
	case errors.As(err, &tooBig):
		status = http.StatusRequestEntityTooLarge
	}
	if status == http.StatusInternalServerError {
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	msg := http.StatusText(status)
	switch {
	case errors.Is(err, store.ErrExists):
		msg = "That name is already taken."
	case errors.Is(err, store.ErrIsDir):
		msg = "That is a folder."
	case errors.Is(err, store.ErrNotDir):
		msg = "A file is in the way: part of that path is a file, not a folder."
	case status == http.StatusBadRequest:
		msg = "That path or name isn't allowed."
	case status == http.StatusRequestEntityTooLarge:
		msg = "Too large: the limit is " + humanSize(s.MaxUpload) + "."
	}
	if wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
		return
	}
	s.renderStatus(w, status, "error.html", map[string]any{"Status": status, "Message": msg})
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func (s *Server) browse(w http.ResponseWriter, r *http.Request) {
	p, err := pathValue(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	entries, err := s.Store.List(r.Context(), p)
	if errors.Is(err, store.ErrNotDir) {
		redirect(w, r, href("/view", p), http.StatusFound)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, "browse.html", map[string]any{
		"Path": p, "Crumbs": crumbs(p), "Entries": entries, "MaxUpload": s.MaxUpload,
	})
}

// previewKind says how the file page shows a type: "image", "pdf", "video",
// "audio", "text" or "" (no preview).
func previewKind(contentType string) string {
	t, _, _ := mime.ParseMediaType(contentType)
	switch {
	case t == "image/png", t == "image/jpeg", t == "image/gif", t == "image/webp", t == "image/avif", t == "image/svg+xml":
		return "image"
	case t == "application/pdf":
		return "pdf"
	case t == "video/mp4", t == "video/webm", t == "video/quicktime":
		return "video"
	case t == "audio/mpeg", t == "audio/mp4", t == "audio/wav", t == "audio/ogg":
		return "audio"
	case strings.HasPrefix(t, "text/"), t == "application/json", t == "application/xml":
		return "text"
	}
	return ""
}

func (s *Server) view(w http.ResponseWriter, r *http.Request) {
	s.viewWith(w, r, "", nil)
}

// viewWith renders a file's page; newLink is a just-created share URL, shown once.
func (s *Server) viewWith(w http.ResponseWriter, r *http.Request, newLink string, path *string) {
	var p string
	var err error
	if path != nil {
		p = *path
	} else if p, err = pathValue(r); err != nil {
		s.fail(w, r, err)
		return
	}
	e, err := s.Store.Get(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if e.IsDir {
		redirect(w, r, href("/browse", p), http.StatusFound)
		return
	}
	shares, err := s.Store.Shares(r.Context(), e.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	kind := previewKind(e.ContentType)
	var text string
	var truncated bool
	if kind == "text" {
		text, truncated, err = s.readText(r.Context(), p)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !utf8.ValidString(text) {
			kind, text = "", ""
		}
	}
	s.render(w, "view.html", map[string]any{
		"Entry": e, "Crumbs": crumbs(p), "Kind": kind, "Text": text, "Truncated": truncated,
		"Shares": shares, "NewLink": newLink, "Now": time.Now(),
	})
}

func (s *Server) readText(ctx context.Context, p string) (string, bool, error) {
	_, o, err := s.Store.Open(ctx, p)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = o.Close() }()
	b, err := io.ReadAll(io.LimitReader(o, textPreviewBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(b) > textPreviewBytes {
		b = b[:textPreviewBytes]
		for len(b) > 0 && !utf8.Valid(b) { // don't cut a character in half
			b = b[:len(b)-1]
		}
		return string(b), true, nil
	}
	return string(b), false, nil
}

func (s *Server) raw(w http.ResponseWriter, r *http.Request) {
	p, err := pathValue(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	e, o, err := s.Store.Open(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer func() { _ = o.Close() }()
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	serveBytes(w, r, e, o, r.URL.Query().Get("inline") == "1")
}

// serveBytes sends stored bytes so they can never run script on this origin:
// inline only for previewable media, otherwise an attachment, and always a
// sandboxing CSP (PDF aside: browsers won't run their PDF viewer sandboxed,
// and a PDF runs no script on the page's origin).
func serveBytes(w http.ResponseWriter, r *http.Request, e store.Entry, o blob.Object, inline bool) {
	kind := previewKind(e.ContentType)
	inline = inline && (kind == "image" || kind == "pdf" || kind == "video" || kind == "audio")
	h := w.Header()
	if kind == "pdf" && inline {
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'")
	} else {
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": e.Name}))
	ctype := e.ContentType
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	h.Set("Content-Type", ctype)
	http.ServeContent(w, r, "", e.UpdatedAt, o)
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	dir, err := pathValue(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	replace := r.URL.Query().Get("replace") == "1"
	r.Body = http.MaxBytesReader(w, r.Body, s.MaxUpload)
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "expected a multipart upload", http.StatusBadRequest)
		return
	}
	var done []string
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		name := part.FileName()
		if part.FormName() != "file" || name == "" {
			_ = part.Close()
			continue
		}
		e, err := s.Store.Upload(r.Context(), dir, name, part, replace)
		_ = part.Close()
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.Log.Info("uploaded", "path", e.Path, "size", e.Size)
		done = append(done, e.Path)
	}
	if len(done) == 0 {
		http.Error(w, "no file in the upload", http.StatusBadRequest)
		return
	}
	if wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"uploaded": done})
		return
	}
	redirect(w, r, href("/browse", dir), http.StatusSeeOther)
}

// formPath reads a canonical path from a form field.
func formPath(r *http.Request, field string) (string, error) {
	return tree.Clean(r.PostFormValue(field))
}

func (s *Server) mkdir(w http.ResponseWriter, r *http.Request) {
	dir, err := formPath(r, "dir")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := tree.Join(dir, strings.TrimSpace(r.PostFormValue("name")))
	if err == nil {
		err = s.Store.MakeFolder(r.Context(), p)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, href("/browse", dir), http.StatusSeeOther)
}

func (s *Server) move(w http.ResponseWriter, r *http.Request) {
	from, err := formPath(r, "from")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	to, err := formPath(r, "to")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Store.Move(r.Context(), from, to); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("moved", "from", from, "to", to)
	back := href("/browse", tree.Parent(to))
	if r.PostFormValue("then") == "view" {
		back = href("/view", to)
	}
	redirect(w, r, back, http.StatusSeeOther)
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) {
	p, err := formPath(r, "path")
	if err == nil {
		err = s.Store.Delete(r.Context(), p)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("deleted", "path", p)
	redirect(w, r, href("/browse", tree.Parent(p)), http.StatusSeeOther)
}

// shareTTLs are the expiry choices offered; "" never expires.
var shareTTLs = map[string]time.Duration{
	"1h": time.Hour, "1d": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "never": 0,
}

func (s *Server) share(w http.ResponseWriter, r *http.Request) {
	p, err := formPath(r, "path")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ttl, ok := shareTTLs[r.PostFormValue("ttl")]
	if !ok {
		http.Error(w, "unknown expiry", http.StatusBadRequest)
		return
	}
	token, _, err := s.Store.Share(r.Context(), p, ttl)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("shared", "path", p, "ttl", ttl.String())
	link := s.publicBase(r) + "/s/" + token
	w.Header().Set("Cache-Control", "no-store")
	if wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"url": link})
		return
	}
	s.viewWith(w, r, link, &p)
}

func (s *Server) publicBase(r *http.Request) string {
	if s.PublicURL != "" {
		return strings.TrimRight(s.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Revoke(r.Context(), r.PostFormValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := formPath(r, "path")
	if err != nil {
		p = tree.Root
	}
	redirect(w, r, href("/view", p), http.StatusSeeOther)
}

// shared serves a share link. Every failure is the same bare 404.
func (s *Server) shared(w http.ResponseWriter, r *http.Request) {
	e, o, err := s.Store.OpenShare(r.Context(), r.PathValue("token"))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && !errors.Is(err, blob.ErrNotFound) {
			s.Log.Error("share link failed", "err", err)
		}
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	defer func() { _ = o.Close() }()
	s.Log.Info("share link used", "path", e.Path)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	serveBytes(w, r, e, o, false)
}

// redirect sends the browser to a local URL built by href, which always
// starts with a fixed "/prefix/", so it can't leave this site.
func redirect(w http.ResponseWriter, r *http.Request, local string, status int) {
	http.Redirect(w, r, local, status) //nolint:gosec // local is always an href() result
}

// href builds a link to a canonical path under prefix, escaping each name.
func href(prefix, p string) string {
	if p == tree.Root {
		return prefix + "/"
	}
	parts := strings.Split(p[1:], "/")
	for i, el := range parts {
		parts[i] = url.PathEscape(el)
	}
	return prefix + "/" + strings.Join(parts, "/")
}

type crumb struct{ Name, Path string }

func crumbs(p string) []crumb {
	out := []crumb{{Name: "files", Path: tree.Root}}
	for _, a := range append(tree.Ancestors(p), p) {
		if a != tree.Root {
			out = append(out, crumb{Name: tree.Base(a), Path: a})
		}
	}
	return out
}
