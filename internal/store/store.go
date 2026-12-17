// Package store holds the file store's operations. It combines the metadata
// (internal/meta) with the bytes (internal/blob) and keeps them consistent:
// bytes are written before their row and deleted after it, so a failure can
// leave an orphan object but never a row without bytes.
package store

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/mggarofalo/files/internal/blob"
	"github.com/mggarofalo/files/internal/meta"
	"github.com/mggarofalo/files/internal/tree"
)

// Errors callers map to responses.
var (
	ErrInvalid  = tree.ErrInvalid
	ErrNotFound = meta.ErrNotFound
	ErrExists   = meta.ErrExists
	ErrNotDir   = meta.ErrNotDir
	ErrIsDir    = meta.ErrIsDir
)

// Entry and Share are the metadata types.
type (
	Entry = meta.Entry
	Share = meta.Share
)

// Store is the file store.
type Store struct {
	db    *meta.DB
	blobs blob.Store
	log   *slog.Logger
	now   func() time.Time
}

// New returns a Store.
func New(db *meta.DB, blobs blob.Store, log *slog.Logger) *Store {
	return &Store{db: db, blobs: blobs, log: log, now: time.Now}
}

// Ping checks the database.
func (s *Store) Ping(ctx context.Context) error { return s.db.Ping(ctx) }

// Get returns the entry at a canonical path.
func (s *Store) Get(ctx context.Context, p string) (Entry, error) { return s.db.Get(ctx, p) }

// List returns a folder's children.
func (s *Store) List(ctx context.Context, dir string) ([]Entry, error) { return s.db.List(ctx, dir) }

// MakeFolder creates a folder and its missing ancestors.
func (s *Store) MakeFolder(ctx context.Context, p string) error {
	if p == tree.Root {
		return ErrExists
	}
	return s.db.MakeFolder(ctx, p)
}

// Move renames or moves an entry.
func (s *Store) Move(ctx context.Context, from, to string) error { return s.db.Move(ctx, from, to) }

// Upload stores r as the file name in folder dir. An existing file is
// replaced only when replace is set.
func (s *Store) Upload(ctx context.Context, dir, name string, r io.Reader, replace bool) (Entry, error) {
	p, err := tree.Join(dir, name)
	if err != nil {
		return Entry{}, err
	}
	// Fail before moving bytes when the answer is already known.
	if e, err := s.db.Get(ctx, p); err == nil && (e.IsDir || !replace) {
		if e.IsDir {
			return Entry{}, ErrIsDir
		}
		return Entry{}, ErrExists
	}
	br := bufio.NewReaderSize(r, 512)
	head, _ := br.Peek(512) // a short file gives fewer bytes and an error we don't need
	ctype := contentType(name, head)

	key := newKey()
	n, err := s.blobs.Put(ctx, key, br, ctype)
	if err != nil {
		s.dropObject(key)
		return Entry{}, err
	}
	old, err := s.db.PutFile(ctx, p, meta.File{ObjectKey: key, Size: n, ContentType: ctype}, replace)
	if err != nil {
		s.dropObject(key)
		return Entry{}, err
	}
	if old != "" {
		s.dropObject(old)
	}
	return s.db.Get(ctx, p)
}

// Open returns a file's entry and its bytes. The caller closes the object.
func (s *Store) Open(ctx context.Context, p string) (Entry, blob.Object, error) {
	e, err := s.db.Get(ctx, p)
	if err != nil {
		return e, nil, err
	}
	if e.IsDir {
		return e, nil, ErrIsDir
	}
	o, err := s.blobs.Get(ctx, e.ObjectKey)
	return e, o, err
}

// Delete removes an entry (a folder with its contents) and then its bytes.
func (s *Store) Delete(ctx context.Context, p string) error {
	keys, err := s.db.Delete(ctx, p)
	if err != nil {
		return err
	}
	for _, k := range keys {
		s.dropObject(k)
	}
	return nil
}

// dropObject deletes bytes no row points at. A failure only leaves an
// orphan, so it is logged rather than returned.
func (s *Store) dropObject(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.blobs.Delete(ctx, key); err != nil {
		s.log.Warn("orphan object left behind", "key", key, "err", err)
	}
}

// Share creates a link to the file at p, expiring after ttl (0: never).
// The token is returned once and never stored.
func (s *Store) Share(ctx context.Context, p string, ttl time.Duration) (token string, sh Share, err error) {
	e, err := s.db.Get(ctx, p)
	if err != nil {
		return "", sh, err
	}
	if e.IsDir {
		return "", sh, ErrIsDir
	}
	var raw [32]byte
	_, _ = rand.Read(raw[:]) // crypto/rand.Read never fails
	token = base64.RawURLEncoding.EncodeToString(raw[:])
	var exp *time.Time
	if ttl > 0 {
		t := s.now().Add(ttl)
		exp = &t
	}
	sh, err = s.db.CreateShare(ctx, e.ID, hashToken(token), exp)
	return token, sh, err
}

var tokenRE = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// OpenShare returns the file behind a live link and its bytes.
func (s *Store) OpenShare(ctx context.Context, token string) (Entry, blob.Object, error) {
	if !tokenRE.MatchString(token) {
		return Entry{}, nil, ErrNotFound
	}
	e, err := s.db.UseShare(ctx, hashToken(token))
	if err != nil {
		return e, nil, err
	}
	o, err := s.blobs.Get(ctx, e.ObjectKey)
	return e, o, err
}

// Shares lists a file's links.
func (s *Store) Shares(ctx context.Context, entryID string) ([]Share, error) {
	return s.db.Shares(ctx, entryID)
}

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Revoke ends a link by its ID.
func (s *Store) Revoke(ctx context.Context, shareID string) error {
	if !uuidRE.MatchString(shareID) {
		return ErrNotFound
	}
	return s.db.RevokeShare(ctx, shareID)
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func newKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// extraTypes covers common extensions Go's built-in table lacks (the image
// has no /etc/mime.types).
var extraTypes = map[string]string{
	".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8",
	".csv": "text/csv; charset=utf-8", ".log": "text/plain; charset=utf-8",
	".mp4": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".wav": "audio/wav", ".ogg": "audio/ogg",
	".zip": "application/zip", ".heic": "image/heic",
}

// contentType picks a type from the extension, falling back to sniffing.
func contentType(name string, head []byte) string {
	ext := strings.ToLower(path.Ext(name))
	if t, ok := extraTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return http.DetectContentType(head)
}

// IsConflict reports errors that mean "the path is taken or of the wrong kind".
func IsConflict(err error) bool {
	return errors.Is(err, ErrExists) || errors.Is(err, ErrIsDir) || errors.Is(err, ErrNotDir)
}
