package intake

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/upload"
)

// Approve, then extract-side load: only the approved bytes come back, and any
// change after approval (copy, originals, identity, age) fails closed.
func TestAnonymizationApprovalEndToEndStorage(t *testing.T) {
	ctx, client, _ := integrationSetup(t)
	token := caselayout.NewAnonymizationToken()
	copyData := []byte("%PDF-1.4 synthetic anonymized copy")
	copyKey := caselayout.AnonymizedKey(token, "1-copy.pdf")
	originals := []UploadedFile{{Data: []byte("original"), Metadata: FileMetadata{Filename: "x.pdf", SHA256: upload.SHA256Hex([]byte("original"))}}}
	identity := anonymizationIdentitySHA("Paciente Sintetico", "1970-01-01")
	t.Cleanup(func() {
		client.Cleanup(ctx, []string{copyKey, anonymizationManifestKey(token), anonymizationApprovalKey(token)})
	})
	if err := client.Put(ctx, copyKey, copyData, "application/pdf"); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(anonymizationManifest{Version: anonymizerVersion, IdentitySHA: identity, Files: []anonymizationManifestFile{
		{OriginalSHA: originals[0].Metadata.SHA256, AnonymizedSHA: upload.SHA256Hex(copyData), Key: copyKey}}})
	if err := client.Put(ctx, anonymizationManifestKey(token), manifest, "application/json"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	if _, _, err := loadAnonymizedClaudeFiles(ctx, client, token, identity, originals, now); err == nil {
		t.Fatal("missing approval: extraction allowed")
	}
	if _, err := approveAnonymization(ctx, client, token, false, now); err == nil {
		t.Fatal("approval without operator confirmation recorded")
	}
	// Through the HTTP route, as the UI calls it: no token, no reviewer.
	recorder := httptest.NewRecorder()
	Handler{Storage: client}.ApproveAnonymization(recorder, httptest.NewRequest(http.MethodPost, "/api/intakes/anonymization/approve",
		strings.NewReader(`{"token":"`+token+`","confirmed":true}`)))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"operatorConfirmed":true`) {
		t.Fatalf("approve route: %d %s", recorder.Code, recorder.Body)
	}
	now = time.Now() // the route stamped its own clock
	approval, err := approveAnonymization(ctx, client, token, true, now.Add(time.Minute))
	if err != nil || !approval.OperatorConfirmed || approval.ApprovedAt.IsZero() || approval.ApprovedAt.After(now) {
		t.Fatalf("re-approval did not keep the recorded one: %+v, %v", approval, err)
	}

	files, recorded, err := loadAnonymizedClaudeFiles(ctx, client, token, identity, originals, now)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(files[0].Data, copyData) || files[0].ApprovedSHA256 != upload.SHA256Hex(copyData) || !recorded.OperatorConfirmed {
		t.Fatalf("loaded copy is not the approved one: sha=%s confirmed=%v", files[0].ApprovedSHA256, recorded.OperatorConfirmed)
	}

	changedOriginal := []UploadedFile{{Metadata: FileMetadata{SHA256: "other"}}}
	if _, _, err := loadAnonymizedClaudeFiles(ctx, client, token, identity, changedOriginal, now); err == nil {
		t.Error("changed original: extraction allowed")
	}
	if _, _, err := loadAnonymizedClaudeFiles(ctx, client, token, anonymizationIdentitySHA("Outra Pessoa", "1970-01-01"), originals, now); err == nil {
		t.Error("changed identity: extraction allowed")
	}
	if _, _, err := loadAnonymizedClaudeFiles(ctx, client, token, identity, originals, now.Add(caselayout.DraftTTL+time.Hour)); err == nil {
		t.Error("stale approval: extraction allowed")
	}
	if err := client.Put(ctx, copyKey, append(copyData, ' '), "application/pdf"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadAnonymizedClaudeFiles(ctx, client, token, identity, originals, now); err == nil {
		t.Error("copy changed after approval: extraction allowed")
	}
}
