// Package meta keeps the file tree's metadata and share links in Postgres.
// Paths it receives are already canonical (see internal/tree).
package meta

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mggarofalo/files/internal/tree"
)

var (
	// ErrNotFound: no entry (or live share) at that path or token.
	ErrNotFound = errors.New("not found")
	// ErrExists: the path is already taken.
	ErrExists = errors.New("already exists")
	// ErrNotDir: a path's parent, or an ancestor, is a file.
	ErrNotDir = errors.New("not a folder")
	// ErrIsDir: a file operation named a folder.
	ErrIsDir = errors.New("is a folder")
)

// Entry is a file or folder.
type Entry struct {
	ID          string
	Path        string
	Parent      string
	Name        string
	IsDir       bool
	ObjectKey   string // files only
	Size        int64
	ContentType string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Share is a public link to one file. The token itself is never stored.
type Share struct {
	ID         string
	EntryID    string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
	Downloads  int
	LastUsedAt *time.Time
}

// Live reports whether the link still works at now.
func (s Share) Live(now time.Time) bool {
	return s.RevokedAt == nil && (s.ExpiresAt == nil || now.Before(*s.ExpiresAt))
}

// DB is the metadata store.
type DB struct {
	pool *pgxpool.Pool
}

// Open connects and applies pending migrations.
func Open(ctx context.Context, url string) (*DB, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &DB{pool: pool}, nil
}

// Close releases the pool.
func (d *DB) Close() { d.pool.Close() }

// Ping checks the database is reachable.
func (d *DB) Ping(ctx context.Context) error { return d.pool.Ping(ctx) }

const entryCols = `id::text, path, parent, name, is_dir, coalesce(object_key, ''), size, content_type, created_at, updated_at`

func scanEntry(row pgx.Row) (Entry, error) {
	var e Entry
	err := row.Scan(&e.ID, &e.Path, &e.Parent, &e.Name, &e.IsDir, &e.ObjectKey, &e.Size, &e.ContentType, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

// Get returns the entry at path. The root is reported as a folder with no ID.
func (d *DB) Get(ctx context.Context, path string) (Entry, error) {
	if path == tree.Root {
		return Entry{Path: tree.Root, Parent: tree.Root, IsDir: true}, nil
	}
	return scanEntry(d.pool.QueryRow(ctx, `SELECT `+entryCols+` FROM entries WHERE path = $1`, path))
}

// List returns a folder's children, folders first, then by name.
func (d *DB) List(ctx context.Context, dir string) ([]Entry, error) {
	if e, err := d.Get(ctx, dir); err != nil {
		return nil, err
	} else if !e.IsDir {
		return nil, ErrNotDir
	}
	rows, err := d.pool.Query(ctx, `SELECT `+entryCols+` FROM entries WHERE parent = $1 ORDER BY is_dir DESC, name`, dir)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) { return scanEntry(r) })
}

// ensureFolders creates the given folders where missing and fails with
// ErrNotDir if any of them is a file.
func ensureFolders(ctx context.Context, tx pgx.Tx, paths []string) error {
	for _, p := range paths {
		if _, err := tx.Exec(ctx, `INSERT INTO entries (path, parent, name, is_dir) VALUES ($1, $2, $3, true)
			ON CONFLICT (path) DO NOTHING`, p, tree.Parent(p), tree.Base(p)); err != nil {
			return err
		}
	}
	var files int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM entries WHERE path = ANY($1) AND NOT is_dir`, paths).Scan(&files); err != nil {
		return err
	}
	if files > 0 {
		return ErrNotDir
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// MakeFolder creates the folder at path and any missing ancestors.
func (d *DB) MakeFolder(ctx context.Context, path string) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := ensureFolders(ctx, tx, tree.Ancestors(path)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO entries (path, parent, name, is_dir) VALUES ($1, $2, $3, true)`,
			path, tree.Parent(path), tree.Base(path))
		if isUniqueViolation(err) {
			return ErrExists
		}
		return err
	})
}

// File describes stored bytes for PutFile.
type File struct {
	ObjectKey   string
	Size        int64
	ContentType string
}

// PutFile records a file at path, creating missing ancestors. If a file is
// already there it is replaced only when replace is true; the replaced
// object's key is returned so the caller can delete its bytes. The entry keeps
// its ID, so share links survive a replace.
func (d *DB) PutFile(ctx context.Context, path string, f File, replace bool) (oldKey string, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := ensureFolders(ctx, tx, tree.Ancestors(path)); err != nil {
			return err
		}
		var isDir bool
		err := tx.QueryRow(ctx, `SELECT is_dir, coalesce(object_key, '') FROM entries WHERE path = $1 FOR UPDATE`, path).Scan(&isDir, &oldKey)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			_, err = tx.Exec(ctx, `INSERT INTO entries (path, parent, name, is_dir, object_key, size, content_type)
				VALUES ($1, $2, $3, false, $4, $5, $6)`, path, tree.Parent(path), tree.Base(path), f.ObjectKey, f.Size, f.ContentType)
			if isUniqueViolation(err) {
				return ErrExists
			}
			return err
		case err != nil:
			return err
		case isDir:
			return ErrIsDir
		case !replace:
			return ErrExists
		}
		_, err = tx.Exec(ctx, `UPDATE entries SET object_key = $2, size = $3, content_type = $4, updated_at = now()
			WHERE path = $1`, path, f.ObjectKey, f.Size, f.ContentType)
		return err
	})
	if err != nil {
		return "", err
	}
	return oldKey, nil
}

// Move renames the entry at from to to, carrying a folder's whole subtree.
// Missing ancestors of to are created. Bytes are untouched.
func (d *DB) Move(ctx context.Context, from, to string) error {
	if from == tree.Root || to == tree.Root || tree.Within(to, from) {
		return fmt.Errorf("move %s to %s: %w", from, to, tree.ErrInvalid)
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM entries WHERE path = $1 FOR UPDATE`, from).Scan(&id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := ensureFolders(ctx, tx, tree.Ancestors(to)); err != nil {
			return err
		}
		// Children first keep their own name; their parent is rewritten by prefix.
		_, err := tx.Exec(ctx, `UPDATE entries SET
				path = $2 || substr(path, length($1) + 1),
				parent = $2 || substr(parent, length($1) + 1),
				updated_at = now()
			WHERE starts_with(path, $1 || '/')`, from, to)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE entries SET path = $2, parent = $3, name = $4, updated_at = now() WHERE id = $1`,
				id, to, tree.Parent(to), tree.Base(to))
		}
		if isUniqueViolation(err) {
			return ErrExists
		}
		return err
	})
}

// Delete removes the entry at path and, for a folder, everything inside it.
// It returns the object keys of the removed files, whose bytes the caller
// must delete. Share links go with their files.
func (d *DB) Delete(ctx context.Context, path string) (keys []string, err error) {
	if path == tree.Root {
		return nil, fmt.Errorf("delete root: %w", tree.ErrInvalid)
	}
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM entries WHERE path = $1 OR starts_with(path, $1 || '/')
			RETURNING coalesce(object_key, '')`, path)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(all) == 0 {
			return ErrNotFound
		}
		for _, k := range all {
			if k != "" {
				keys = append(keys, k)
			}
		}
		return nil
	})
	return keys, err
}

const shareCols = `id::text, entry_id::text, created_at, expires_at, revoked_at, downloads, last_used_at`

func scanShare(row pgx.Row) (Share, error) {
	var s Share
	err := row.Scan(&s.ID, &s.EntryID, &s.CreatedAt, &s.ExpiresAt, &s.RevokedAt, &s.Downloads, &s.LastUsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// CreateShare records a link to the file with the given entry ID.
func (d *DB) CreateShare(ctx context.Context, entryID string, tokenHash []byte, expiresAt *time.Time) (Share, error) {
	return scanShare(d.pool.QueryRow(ctx, `INSERT INTO shares (entry_id, token_hash, expires_at)
		SELECT id, $2, $3 FROM entries WHERE id = $1 AND NOT is_dir
		RETURNING `+shareCols, entryID, tokenHash, expiresAt))
}

// UseShare finds the file behind a live link and counts the download.
func (d *DB) UseShare(ctx context.Context, tokenHash []byte) (Entry, error) {
	return scanEntry(d.pool.QueryRow(ctx, `WITH s AS (
			UPDATE shares SET downloads = downloads + 1, last_used_at = now()
			WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
			RETURNING entry_id)
		SELECT `+entryCols+` FROM entries WHERE id = (SELECT entry_id FROM s)`, tokenHash))
}

// Shares lists a file's links, newest first.
func (d *DB) Shares(ctx context.Context, entryID string) ([]Share, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+shareCols+` FROM shares WHERE entry_id = $1 ORDER BY created_at DESC`, entryID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Share, error) { return scanShare(r) })
}

// RevokeShare ends a link. Revoking twice is not an error.
func (d *DB) RevokeShare(ctx context.Context, id string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE shares SET revoked_at = coalesce(revoked_at, now()) WHERE id = $1::uuid`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
