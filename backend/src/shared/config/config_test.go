package config

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestReadEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	contents := "# comment\n\nPLAIN=value\nexport EXPORTED=1\n  SPACED = padded  \nDOUBLE=\"quoted\"\nSINGLE='quoted'\nEMPTY=\nURL=postgres://u:p@h/db?x=1\nNOEQUALS\n#COMMENTED=x\n"
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadEnvFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"PLAIN": "value", "EXPORTED": "1", "SPACED": "padded", "DOUBLE": "quoted",
		"SINGLE": "quoted", "EMPTY": "", "URL": "postgres://u:p@h/db?x=1",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if _, err := ReadEnvFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing file must be an error")
	}
}
