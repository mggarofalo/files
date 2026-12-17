package meta

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mggarofalo/files/internal/testpg"
	"github.com/mggarofalo/files/internal/tree"
)

func testDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), testpg.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func names(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Name)
	}
	return out
}

func TestTreeOperations(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	if _, err := db.PutFile(ctx, "/docs/sub/a.txt", File{ObjectKey: "k1", Size: 3, ContentType: "text/plain"}, false); err != nil {
		t.Fatal(err)
	}
	if err := db.MakeFolder(ctx, "/empty"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PutFile(ctx, "/z.txt", File{ObjectKey: "k2"}, false); err != nil {
		t.Fatal(err)
	}
	root, err := db.List(ctx, tree.Root)
	if err != nil || !slices.Equal(names(root), []string{"docs", "empty", "z.txt"}) {
		t.Fatalf("root = %v, %v", names(root), err)
	}

	// Conflicts.
	if _, err := db.PutFile(ctx, "/docs/sub/a.txt", File{ObjectKey: "k3"}, false); !errors.Is(err, ErrExists) {
		t.Errorf("put existing: %v", err)
	}
	if _, err := db.PutFile(ctx, "/docs", File{ObjectKey: "k3"}, true); !errors.Is(err, ErrIsDir) {
		t.Errorf("put on folder: %v", err)
	}
	if _, err := db.PutFile(ctx, "/z.txt/x", File{ObjectKey: "k3"}, false); !errors.Is(err, ErrNotDir) {
		t.Errorf("put under file: %v", err)
	}
	if err := db.MakeFolder(ctx, "/empty"); !errors.Is(err, ErrExists) {
		t.Errorf("mkdir existing: %v", err)
	}
	if _, err := db.List(ctx, "/nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("list missing: %v", err)
	}

	// Replace keeps the ID and returns the old key.
	before, _ := db.Get(ctx, "/docs/sub/a.txt")
	old, err := db.PutFile(ctx, "/docs/sub/a.txt", File{ObjectKey: "k4", Size: 9}, true)
	after, _ := db.Get(ctx, "/docs/sub/a.txt")
	if err != nil || old != "k1" || after.ID != before.ID || after.ObjectKey != "k4" || after.Size != 9 {
		t.Errorf("replace: old=%q err=%v after=%+v", old, err, after)
	}

	// Move a folder with its subtree.
	if err := db.Move(ctx, "/docs", "/archive/2026/docs"); err != nil {
		t.Fatal(err)
	}
	moved, err := db.Get(ctx, "/archive/2026/docs/sub/a.txt")
	if err != nil || moved.ID != before.ID || moved.Parent != "/archive/2026/docs/sub" {
		t.Errorf("moved = %+v, %v", moved, err)
	}
	if _, err := db.Get(ctx, "/docs"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old path still there: %v", err)
	}
	if err := db.Move(ctx, "/archive", "/archive/x"); !errors.Is(err, tree.ErrInvalid) {
		t.Errorf("move into itself: %v", err)
	}
	if err := db.Move(ctx, "/z.txt", "/empty"); !errors.Is(err, ErrExists) {
		t.Errorf("move onto existing: %v", err)
	}
	if err := db.Move(ctx, "/nope", "/x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("move missing: %v", err)
	}
	// A sibling sharing a name prefix is not part of the subtree.
	if err := db.MakeFolder(ctx, "/archive2"); err != nil {
		t.Fatal(err)
	}
	if err := db.Move(ctx, "/archive", "/a"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get(ctx, "/archive2"); err != nil {
		t.Errorf("prefix sibling moved: %v", err)
	}

	// Delete a folder returns its keys.
	keys, err := db.Delete(ctx, "/a")
	if err != nil || !slices.Equal(keys, []string{"k4"}) {
		t.Errorf("delete = %v, %v", keys, err)
	}
	if _, err := db.Delete(ctx, "/a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete again: %v", err)
	}
	if _, err := db.Delete(ctx, tree.Root); !errors.Is(err, tree.ErrInvalid) {
		t.Errorf("delete root: %v", err)
	}
}

func TestShares(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.PutFile(ctx, "/f.bin", File{ObjectKey: "k"}, false); err != nil {
		t.Fatal(err)
	}
	f, _ := db.Get(ctx, "/f.bin")
	past := time.Now().Add(-time.Minute)

	live, err := db.CreateShare(ctx, f.ID, []byte("live"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateShare(ctx, f.ID, []byte("expired"), &past); err != nil {
		t.Fatal(err)
	}
	if got, err := db.UseShare(ctx, []byte("live")); err != nil || got.ID != f.ID {
		t.Errorf("use live: %+v %v", got, err)
	}
	if _, err := db.UseShare(ctx, []byte("expired")); !errors.Is(err, ErrNotFound) {
		t.Errorf("use expired: %v", err)
	}
	if _, err := db.UseShare(ctx, []byte("unknown")); !errors.Is(err, ErrNotFound) {
		t.Errorf("use unknown: %v", err)
	}

	// Survives a move.
	if err := db.Move(ctx, "/f.bin", "/d/g.bin"); err != nil {
		t.Fatal(err)
	}
	if got, err := db.UseShare(ctx, []byte("live")); err != nil || got.Path != "/d/g.bin" {
		t.Errorf("after move: %+v %v", got, err)
	}

	list, err := db.Shares(ctx, f.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("shares = %v, %v", list, err)
	}
	if err := db.RevokeShare(ctx, live.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UseShare(ctx, []byte("live")); !errors.Is(err, ErrNotFound) {
		t.Errorf("use revoked: %v", err)
	}

	// A folder cannot be shared; deleting the file drops its links.
	if err := db.MakeFolder(ctx, "/dir"); err != nil {
		t.Fatal(err)
	}
	dir, _ := db.Get(ctx, "/dir")
	if _, err := db.CreateShare(ctx, dir.ID, []byte("dir"), nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("share folder: %v", err)
	}
	if _, err := db.CreateShare(ctx, f.ID, []byte("again"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Delete(ctx, "/d/g.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UseShare(ctx, []byte("again")); !errors.Is(err, ErrNotFound) {
		t.Errorf("use after delete: %v", err)
	}
}
