package intake

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"refratia/backend/src/shared/caselayout"
)

func approvedManifest() anonymizationManifest {
	return anonymizationManifest{Version: anonymizerVersion, IdentitySHA: "id", Files: []anonymizationManifestFile{{OriginalSHA: "o1", AnonymizedSHA: "a1", Key: "k1"}}}
}

// An approval counts only when attributed, fresh and for the exact manifest.
func TestAnonymizationApprovalCovers(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	valid := anonymizationApproval{OperatorConfirmed: true, ApprovedAt: now.Add(-time.Hour), Manifest: approvedManifest()}
	if err := valid.covers(approvedManifest(), now); err != nil {
		t.Fatalf("valid approval rejected: %v", err)
	}
	changed := func(mutate func(*anonymizationManifest)) anonymizationManifest {
		manifest := approvedManifest()
		manifest.Files = append([]anonymizationManifestFile(nil), manifest.Files...)
		mutate(&manifest)
		return manifest
	}
	for name, c := range map[string]struct {
		approval anonymizationApproval
		manifest anonymizationManifest
	}{
		"missing approval":        {anonymizationApproval{}, approvedManifest()},
		"not confirmed":           {anonymizationApproval{ApprovedAt: valid.ApprovedAt, Manifest: approvedManifest()}, approvedManifest()},
		"stale":                   {anonymizationApproval{OperatorConfirmed: true, ApprovedAt: now.Add(-caselayout.DraftTTL - time.Minute), Manifest: approvedManifest()}, approvedManifest()},
		"dated in the future":     {anonymizationApproval{OperatorConfirmed: true, ApprovedAt: now.Add(time.Hour), Manifest: approvedManifest()}, approvedManifest()},
		"anonymized copy changed": {valid, changed(func(m *anonymizationManifest) { m.Files[0].AnonymizedSHA = "a2" })},
		"original changed":        {valid, changed(func(m *anonymizationManifest) { m.Files[0].OriginalSHA = "o2" })},
		"identity changed":        {valid, changed(func(m *anonymizationManifest) { m.IdentitySHA = "other" })},
		"anonymizer version":      {valid, changed(func(m *anonymizationManifest) { m.Version++ })},
		"file added":              {valid, changed(func(m *anonymizationManifest) { m.Files = append(m.Files, m.Files[0]) })},
	} {
		if err := c.approval.covers(c.manifest, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// No login exists: the approval route needs no write token or reviewer
// (never 401/403), only the operator's explicit confirmation of a valid
// anonymization; nothing is read or written without it.
func TestApproveAnonymizationNeedsOnlyOperatorConfirmation(t *testing.T) {
	for name, c := range map[string]struct {
		method, body string
		want         int
	}{
		"GET":                      {http.MethodGet, "", http.StatusMethodNotAllowed},
		"bad body":                 {http.MethodPost, "{", http.StatusBadRequest},
		"not confirmed":            {http.MethodPost, `{"token":"x"}`, http.StatusUnprocessableEntity},
		"confirmed, invalid token": {http.MethodPost, `{"token":"x","confirmed":true}`, http.StatusUnprocessableEntity},
	} {
		request := httptest.NewRequest(c.method, "/api/intakes/anonymization/approve", strings.NewReader(c.body))
		recorder := httptest.NewRecorder()
		Handler{}.ApproveAnonymization(recorder, request)
		if recorder.Code != c.want {
			t.Errorf("%s: status %d, want %d (%s)", name, recorder.Code, c.want, recorder.Body)
		}
	}
}
