package store

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mggarofalo/files/internal/blob"
	"github.com/mggarofalo/files/internal/meta"
	"github.com/mggarofalo/files/internal/testpg"
)

func newStore(t *testing.T) (*Store, *blob.Memory) {
	t.Helper()
	db, err := meta.Open(context.Background(), testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	mem := blob.NewMemory()
	return New(db, mem, slog.New(slog.DiscardHandler)), mem
}

func read(t *testing.T, s *Store, p string) string {
	t.Helper()
	_, o, err := s.Open(context.Background(), p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer func() { _ = o.Close() }()
	b, _ := io.ReadAll(o)
	return string(b)
}

func TestUploadReplaceDelete(t *testing.T) {
	s, mem := newStore(t)
	ctx := context.Background()

	e, err := s.Upload(ctx, "/notes", "a.txt", strings.NewReader("one"), false)
	if err != nil {
		t.Fatal(err)
	}
	if e.Path != "/notes/a.txt" || e.Size != 3 || !strings.HasPrefix(e.ContentType, "text/plain") {
		t.Errorf("entry = %+v", e)
	}
	if _, err := s.Upload(ctx, "/notes", "a.txt", strings.NewReader("two"), false); !errors.Is(err, ErrExists) {
		t.Errorf("upload existing: %v", err)
	}
	if _, err := s.Upload(ctx, "/", "notes", strings.NewReader("x"), true); !errors.Is(err, ErrIsDir) {
		t.Errorf("upload onto folder: %v", err)
	}
	if _, err := s.Upload(ctx, "/", "../x", strings.NewReader("x"), false); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad name: %v", err)
	}
	if mem.Len() != 1 {
		t.Errorf("objects after refused uploads = %d", mem.Len())
	}

	token, _, err := s.Share(ctx, "/notes/a.txt", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Upload(ctx, "/notes", "a.txt", strings.NewReader("two!"), true); err != nil {
		t.Fatal(err)
	}
	if got := read(t, s, "/notes/a.txt"); got != "two!" {
		t.Errorf("after replace = %q", got)
	}
	if mem.Len() != 1 {
		t.Errorf("old object not removed: %d objects", mem.Len())
	}
	// The link follows the replaced file.
	_, o, err := s.OpenShare(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(o)
	_ = o.Close()
	if string(b) != "two!" {
		t.Errorf("share after replace = %q", b)
	}

	if err := s.Delete(ctx, "/notes"); err != nil {
		t.Fatal(err)
	}
	if mem.Len() != 0 {
		t.Errorf("objects after delete = %d", mem.Len())
	}
	if _, _, err := s.OpenShare(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("share after delete: %v", err)
	}
}

func TestShareLifecycle(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.Upload(ctx, "/", "f.bin", strings.NewReader("data"), false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Share(ctx, "/", 0); !errors.Is(err, ErrIsDir) {
		t.Errorf("share root: %v", err)
	}
	token, sh, err := s.Share(ctx, "/f.bin", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 43 || sh.ExpiresAt == nil || !sh.Live(time.Now()) {
		t.Errorf("token %q share %+v", token, sh)
	}
	if err := s.Move(ctx, "/f.bin", "/moved/g.bin"); err != nil {
		t.Fatal(err)
	}
	e, o, err := s.OpenShare(ctx, token)
	if err != nil || e.Name != "g.bin" {
		t.Fatalf("open share after move: %+v %v", e, err)
	}
	_ = o.Close()
	for _, bad := range []string{"", "short", strings.Repeat("A", 43), token + "x"} {
		if _, _, err := s.OpenShare(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("token %q: %v", bad, err)
		}
	}
	if err := s.Revoke(ctx, "not-a-uuid"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoke junk: %v", err)
	}
	if err := s.Revoke(ctx, sh.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenShare(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked: %v", err)
	}

	// Expiry.
	tok2, _, err := s.Share(ctx, "/moved/g.bin", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Now().Add(-2 * time.Hour) }
	tok3, _, err := s.Share(ctx, "/moved/g.bin", time.Hour) // expired an hour ago
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenShare(ctx, tok3); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired: %v", err)
	}
	if _, o, err := s.OpenShare(ctx, tok2); err != nil {
		t.Errorf("live: %v", err)
	} else {
		_ = o.Close()
	}
}

func TestContentType(t *testing.T) {
	cases := map[string]string{
		"a.PNG":  "image/png",
		"a.txt":  "text/plain; charset=utf-8",
		"a.pdf":  "application/pdf",
		"noext":  "text/plain; charset=utf-8",
		"a.mp4":  "video/mp4",
		"a.svg":  "image/svg+xml",
		"a.html": "text/html; charset=utf-8",
	}
	for name, want := range cases {
		if got := contentType(name, []byte("hello")); got != want {
			t.Errorf("contentType(%q) = %q, want %q", name, got, want)
		}
	}
}
