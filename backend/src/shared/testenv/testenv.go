// Package testenv gates tests that write to Postgres and S3. They run only
// against the isolated test infrastructure (backend/testinfra/test.env), never
// against the developer .env, which points at production.
//
// Test gating in this repo, in one place:
//   - DB/S3 integration tests: RequireIsolated (load test.env first).
//   - Real-document tests: shared/testcorpus (skip only when frontend/data is
//     absent; a missing named fixture fails).
//   - Private ground truth kept outside the repo (frontend/data/_gt-local):
//     the test that reads it skips when the file is absent (e.g.
//     eyesuite/kaxis_real_test.go readGT).
//
// Nothing else switches tests on or off.
package testenv

import (
	"os"
	"strings"
	"testing"
)

// RequireIsolated skips t unless the isolated test env is loaded: .env loading
// is disabled (REFRATIA_NO_DOTENV) and the bucket is a "-test" bucket.
func RequireIsolated(t testing.TB) {
	t.Helper()
	if os.Getenv("REFRATIA_NO_DOTENV") == "" || !strings.HasSuffix(os.Getenv("BUCKET_NAME"), "-test") {
		t.Skip("integration test: source backend/testinfra/test.env first")
	}
}
