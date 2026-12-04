package intake

import (
	"strings"
	"testing"
)

// Checkpoint objects are addressed by content: one document, one result and
// one source key, never shared with another document or with each other.
func TestCheckpointKeysAreContentAddressed(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	keys := map[string]string{
		"result a": processedFileCheckpointObjectKey(a), "source a": uploadedFileCheckpointObjectKey(a),
		"result b": processedFileCheckpointObjectKey(b), "source b": uploadedFileCheckpointObjectKey(b),
	}
	seen := map[string]string{}
	for name, key := range keys {
		if other, found := seen[key]; found {
			t.Fatalf("%s and %s share key %q", name, other, key)
		}
		seen[key] = name
	}
	if processedFileCheckpointObjectKey(a) != keys["result a"] || uploadedFileCheckpointObjectKey(a) != keys["source a"] {
		t.Fatal("same document, different key")
	}
}

func TestValidFileCheckpointSHA256(
	testingContext *testing.T,
) {
	valid :=
		"0123456789abcdef0123456789abcdef" +
			"0123456789abcdef0123456789abcdef"

	if !validFileCheckpointSHA256(valid) {
		testingContext.Fatal("valid SHA-256 should be accepted")
	}

	if validFileCheckpointSHA256("1234") {
		testingContext.Fatal("short SHA-256 must be rejected")
	}
}
