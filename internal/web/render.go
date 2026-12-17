package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"time"

	"github.com/mggarofalo/files/internal/tree"
)

var funcs = template.FuncMap{
	"href":   href,
	"size":   humanSize,
	"when":   func(t time.Time) string { return t.Local().Format("2006-01-02 15:04") },
	"parent": tree.Parent,
	"join": func(dir, name string) string {
		p, _ := tree.Join(dir, name)
		return p
	},
}

func parsePages() map[string]*template.Template {
	pages := map[string]*template.Template{}
	for _, page := range []string{"browse.html", "view.html", "error.html"} {
		pages[page] = template.Must(template.New(page).Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+page))
	}
	return pages
}

// render writes a page; a template error becomes a 500 before anything is sent.
func (s *Server) render(w http.ResponseWriter, page string, data map[string]any) {
	s.renderStatus(w, http.StatusOK, page, data)
}

func (s *Server) renderStatus(w http.ResponseWriter, status int, page string, data map[string]any) {
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, "layout", data); err != nil {
		s.Log.Error("template", "page", page, "err", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
