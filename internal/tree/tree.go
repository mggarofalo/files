// Package tree holds the rules for paths in the file tree. It is pure: no I/O.
//
// A path is absolute, "/"-separated, with no trailing slash except the root "/".
package tree

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Root is the path of the root folder.
const Root = "/"

// MaxNameBytes is the longest allowed name.
const MaxNameBytes = 255

// ErrInvalid reports a path or name that breaks the rules.
var ErrInvalid = errors.New("invalid path")

// ValidName reports whether name may be one element of a path.
func ValidName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > MaxNameBytes || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r == '/' || r == 0 || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Clean turns user input such as "docs/a.txt", "/docs/" or "" into a canonical
// path ("/docs/a.txt", "/docs", "/"). Empty elements from repeated or trailing
// slashes are dropped; any other invalid element is an error.
func Clean(p string) (string, error) {
	var parts []string
	for _, el := range strings.Split(p, "/") {
		if el == "" {
			continue
		}
		if !ValidName(el) {
			return "", ErrInvalid
		}
		parts = append(parts, el)
	}
	return "/" + strings.Join(parts, "/"), nil
}

// Parent returns the folder holding p. The root's parent is the root.
func Parent(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return Root
	}
	return p[:i]
}

// Base returns the last element of p, or "" for the root.
func Base(p string) string {
	return p[strings.LastIndexByte(p, '/')+1:]
}

// Join appends a valid name to a canonical folder path.
func Join(dir, name string) (string, error) {
	if !ValidName(name) {
		return "", ErrInvalid
	}
	if dir == Root {
		return "/" + name, nil
	}
	return dir + "/" + name, nil
}

// Within reports whether p is dir itself or lies inside it.
func Within(p, dir string) bool {
	if dir == Root {
		return true
	}
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// Ancestors returns the folders above p, outermost first, excluding the root.
// Ancestors("/a/b/c") is ["/a", "/a/b"].
func Ancestors(p string) []string {
	var out []string
	for i := 1; i < len(p); i++ {
		if p[i] == '/' {
			out = append(out, p[:i])
		}
	}
	return out
}
