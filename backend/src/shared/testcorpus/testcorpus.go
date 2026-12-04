// Package testcorpus locates the real-document corpus (frontend/data) for
// tests. The corpus holds patient documents and is gitignored: a checkout
// without it skips the real-document tests, while a corpus that lacks a named
// fixture fails them.
package testcorpus

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Dir returns the corpus root, skipping t when the corpus is absent.
func Dir(t testing.TB) string {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(self), "..", "..", "..", "..", "frontend", "data")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Skip("real-document corpus (frontend/data) absent")
	}
	return dir
}

// Path returns the corpus file at rel (slash-separated), failing t when the
// corpus is present but the file is not.
func Path(t testing.TB, rel string) string {
	t.Helper()
	path := filepath.Join(Dir(t), filepath.FromSlash(rel))
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("corpus fixture missing: %s", rel)
	}
	return path
}

// Read returns the content of the corpus file at rel (see Path).
func Read(t testing.TB, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(Path(t, rel))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Glob returns the corpus files matching pattern (slash-separated, relative to
// the corpus root), failing t when the corpus is present but nothing matches.
func Glob(t testing.TB, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(Dir(t), filepath.FromSlash(pattern)))
	if err != nil || len(files) == 0 {
		t.Fatalf("corpus has no files matching %s", pattern)
	}
	return files
}
