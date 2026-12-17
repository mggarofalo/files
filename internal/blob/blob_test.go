package blob

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func exercise(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	n, err := s.Put(ctx, "k1", strings.NewReader("hello world"), "text/plain")
	if err != nil || n != 11 {
		t.Fatalf("put = %d, %v", n, err)
	}
	o, err := s.Get(ctx, "k1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Seek(6, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(o)
	_ = o.Close()
	if string(b) != "world" {
		t.Errorf("read after seek = %q", b)
	}
	if err := s.Delete(ctx, "k1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "k1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("get deleted: %v", err)
	}
	if err := s.Delete(ctx, "k1"); err != nil {
		t.Errorf("delete missing: %v", err)
	}
}

func TestMemory(t *testing.T) { exercise(t, NewMemory()) }

func TestS3(t *testing.T) {
	ep := os.Getenv("FILES_TEST_S3_ENDPOINT")
	if ep == "" {
		t.Skip("FILES_TEST_S3_ENDPOINT not set")
	}
	s, err := NewS3(context.Background(), S3Config{Endpoint: ep, Bucket: "files-test", AccessKey: "x", SecretKey: "x"})
	if err != nil {
		t.Fatal(err)
	}
	exercise(t, s)
}
