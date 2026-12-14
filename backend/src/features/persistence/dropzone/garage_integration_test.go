package dropzone

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/testenv"
)

// Full presigned path against the isolated Garage: upload-url, a real HTTP PUT
// of synthetic bytes, confirm, then the listing shows the file and its link reads it back.
func TestPresignedUploadRoundTripToGarage(t *testing.T) {
	testenv.RequireIsolated(t)
	ctx := context.Background()
	config, err := fileStorage.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	repository, err := fileStorage.New(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	handler := Handler{Storage: repository, WriteToken: testToken}
	content := []byte("%PDF-1.4 synthetic")

	body, _ := json.Marshal(map[string]any{"filename": syntheticFilename, "contentType": "application/pdf", "size": len(content)})
	recorder := httptest.NewRecorder()
	handler.ServeUploadURL(recorder, authed(http.MethodPost, "/api/dropzone/upload-url", string(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("upload-url: %d %s", recorder.Code, recorder.Body)
	}
	var prepared struct {
		BatchID   string            `json:"batchId"`
		UploadURL string            `json:"uploadUrl"`
		Path      string            `json:"path"`
		Headers   map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &prepared); err != nil {
		t.Fatal(err)
	}
	// Cleanup even when a later step fails.
	t.Cleanup(func() {
		repository.Cleanup(ctx, []string{prepared.Path, BatchPrefix(prepared.BatchID) + BatchFile})
	})

	put, err := http.NewRequestWithContext(ctx, http.MethodPut, prepared.UploadURL, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range prepared.Headers {
		put.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(put)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("presigned PUT: status %d", response.StatusCode)
	}

	confirm := confirmBody(prepared.BatchID, "PACIENTE TESTE", BatchFileEntry{Filename: syntheticFilename, Path: prepared.Path, ExamType: "PENTACAM", Eye: "OD", ContentType: "application/pdf"})
	recorder = httptest.NewRecorder()
	handler.ServeConfirm(recorder, authed(http.MethodPost, "/api/dropzone/confirm", confirm))
	if recorder.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", recorder.Code, recorder.Body)
	}

	recorder = httptest.NewRecorder()
	handler.ServeList(recorder, authed(http.MethodGet, "/api/dropzone", ""))
	var listing struct {
		Batches []Batch `json:"batches"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	var found *BatchFileEntry
	for _, batch := range listing.Batches {
		if batch.BatchID == prepared.BatchID && len(batch.Files) == 1 {
			found = &batch.Files[0]
		}
	}
	if found == nil {
		t.Fatalf("batch %s not listed", prepared.BatchID)
	}
	if found.Size != int64(len(content)) || found.SignedURL == "" {
		t.Fatalf("listed file = %+v", found)
	}
	get, err := http.Get(found.SignedURL)
	if err != nil {
		t.Fatal(err)
	}
	defer get.Body.Close()
	read, _ := io.ReadAll(get.Body)
	if get.StatusCode != http.StatusOK || !bytes.Equal(read, content) {
		t.Fatalf("signed GET: status %d, %d bytes", get.StatusCode, len(read))
	}
}
