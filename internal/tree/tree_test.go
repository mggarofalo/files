package tree

import (
	"slices"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	ok := map[string]string{
		"":              "/",
		"/":             "/",
		"docs":          "/docs",
		"/docs/":        "/docs",
		"//a///b.txt":   "/a/b.txt",
		"/é/ü file.txt": "/é/ü file.txt",
		"/.hidden":      "/.hidden",
	}
	for in, want := range ok {
		got, err := Clean(in)
		if err != nil || got != want {
			t.Errorf("Clean(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"a/../b", "..", "/./x", "a\x00b", "a\nb", "\xff", "/" + strings.Repeat("x", 256)} {
		if _, err := Clean(in); err == nil {
			t.Errorf("Clean(%q) accepted", in)
		}
	}
}

func TestParentBaseJoin(t *testing.T) {
	cases := []struct{ p, parent, base string }{
		{"/", "/", ""},
		{"/a", "/", "a"},
		{"/a/b.txt", "/a", "b.txt"},
	}
	for _, c := range cases {
		if got := Parent(c.p); got != c.parent {
			t.Errorf("Parent(%q) = %q", c.p, got)
		}
		if got := Base(c.p); got != c.base {
			t.Errorf("Base(%q) = %q", c.p, got)
		}
	}
	if p, _ := Join("/", "a"); p != "/a" {
		t.Errorf("Join root = %q", p)
	}
	if p, _ := Join("/a", "b"); p != "/a/b" {
		t.Errorf("Join = %q", p)
	}
	if _, err := Join("/a", "x/y"); err == nil {
		t.Error("Join accepted a slash")
	}
}

func TestWithin(t *testing.T) {
	if !Within("/docs", "/docs") || !Within("/docs/a", "/docs") || !Within("/x", "/") {
		t.Error("expected within")
	}
	if Within("/docs2", "/docs") || Within("/doc", "/docs") {
		t.Error("prefix is not containment")
	}
}

func TestAncestors(t *testing.T) {
	if got := Ancestors("/a/b/c"); !slices.Equal(got, []string{"/a", "/a/b"}) {
		t.Errorf("Ancestors = %v", got)
	}
	if got := Ancestors("/a"); len(got) != 0 {
		t.Errorf("Ancestors(/a) = %v", got)
	}
}
