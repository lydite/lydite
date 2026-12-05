package contract

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// isStdlib reports whether an import path names the standard library: its
// first element carries no dot, which a third-party module path does, and is
// not this module's own dotless root.
func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".") && first != "lydite"
}

func TestIsStdlib(t *testing.T) {
	for path, want := range map[string]bool{
		"strconv":             true,
		"crypto/sha256":       true,
		"gopkg.in/yaml.v3":    false,
		"lydite/lydite/other": false,
	} {
		if got := isStdlib(path); got != want {
			t.Errorf("isStdlib(%q) = %v, want %v", path, got, want)
		}
	}
}

// The package is importable by any producer, reader or schema generator only
// while it depends on nothing beyond the standard library.
func TestImportsOnlyTheStandardLibrary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		checked++
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		for _, spec := range parsed.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: unreadable import %s: %v", file, spec.Path.Value, err)
			}
			if !isStdlib(path) {
				t.Errorf("%s imports %q, which is not the standard library", file, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test file found to check")
	}
}
