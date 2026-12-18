package dropzone

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"refratia/backend/src/shared/fileStorage/memstore"
)

const testToken = "t"

// Synthetic names only: no real patient data.
const syntheticFilename = "PENTACAM__OD__PACIENTE_TESTE__20260101_120000.pdf"

func authed(method, path, body string) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+testToken)
	return request
}

func newHandler() (Handler, *memstore.Store) {
	repository, store := memstore.New()
	return Handler{Storage: repository, WriteToken: testToken}, store
}

func confirmBody(batchID, patientName string, files ...BatchFileEntry) string {
	raw, _ := json.Marshal(map[string]any{"batchId": batchID, "patientName": patientName, "files": files})
	return string(raw)
}

func putBatch(t *testing.T, store *memstore.Store, batch Batch) {
	t.Helper()
	raw, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	store.Set(BatchPrefix(batch.BatchID)+BatchFile, raw)
}

func uploadURL(t *testing.T, handler Handler, batchID, filename string) (path, batch string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"batchId": batchID, "filename": filename, "contentType": "application/pdf", "size": 1024})
	recorder := httptest.NewRecorder()
	handler.ServeUploadURL(recorder, authed(http.MethodPost, "/api/dropzone/upload-url", string(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("upload-url: %d %s", recorder.Code, recorder.Body)
	}
	var prepared struct {
		BatchID string `json:"batchId"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &prepared); err != nil {
		t.Fatal(err)
	}
	return prepared.Path, prepared.BatchID
}

// seedUploads puts two synthetic objects in storage, as the browser's PUT would.
func seedUploads(store *memstore.Store, batchID string) (pathA, pathB string) {
	pathA = BatchPrefix(batchID) + "tok1-a.pdf"
	pathB = BatchPrefix(batchID) + "tok2-b.pdf"
	store.Set(pathA, []byte("%PDF-1.4"))   // 8 bytes
	store.Set(pathB, []byte("%PDF-1.4!!")) // 10 bytes
	return pathA, pathB
}

func TestUploadURLCreatesBatchWhenNoBatchID(t *testing.T) {
	handler, _ := newHandler()
	path, batchID := uploadURL(t, handler, "", syntheticFilename)
	if !ValidBatchID(batchID) {
		t.Fatalf("batchId %q is not valid", batchID)
	}
	if !strings.HasPrefix(path, BatchPrefix(batchID)) {
		t.Fatalf("path %q is outside BatchPrefix(%q)", path, batchID)
	}
}

func TestUploadURLRejectsInvalidBatchID(t *testing.T) {
	handler, _ := newHandler()
	body := `{"batchId":"not-a-batch","filename":"a.pdf","contentType":"application/pdf","size":1}`
	recorder := httptest.NewRecorder()
	handler.ServeUploadURL(recorder, authed(http.MethodPost, "/api/dropzone/upload-url", body))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", recorder.Code)
	}
}

func TestConfirmSucceedsForStoredFiles(t *testing.T) {
	handler, store := newHandler()
	batchID := NewBatchID(time.Now())
	pathA, pathB := seedUploads(store, batchID)
	body := confirmBody(batchID, "PACIENTE TESTE",
		BatchFileEntry{Filename: "a.pdf", Path: pathA, ContentType: "application/pdf"},
		BatchFileEntry{Filename: "b.pdf", Path: pathB, ContentType: "application/pdf"})
	recorder := httptest.NewRecorder()
	handler.ServeConfirm(recorder, authed(http.MethodPost, "/api/dropzone/confirm", body))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
}

func TestConfirmMissingObjectIs404AndWritesNoBatch(t *testing.T) {
	handler, store := newHandler()
	batchID := NewBatchID(time.Now())
	pathA := BatchPrefix(batchID) + "tok1-a.pdf"
	pathB := BatchPrefix(batchID) + "tok2-b.pdf" // never uploaded
	store.Set(pathA, []byte("%PDF-1.4"))
	body := confirmBody(batchID, "PACIENTE TESTE",
		BatchFileEntry{Filename: "a.pdf", Path: pathA},
		BatchFileEntry{Filename: "b.pdf", Path: pathB})
	recorder := httptest.NewRecorder()
	handler.ServeConfirm(recorder, authed(http.MethodPost, "/api/dropzone/confirm", body))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", recorder.Code)
	}
	if _, ok := store.Object(BatchPrefix(batchID) + BatchFile); ok {
		t.Fatal("batch.json written although a file is missing")
	}
}

func TestBatchJSONPersistedWithStorageSizesAndNoSignedURL(t *testing.T) {
	handler, store := newHandler()
	batchID := NewBatchID(time.Now())
	pathA, pathB := seedUploads(store, batchID)
	body := confirmBody(batchID, "  PACIENTE TESTE  ",
		// Client-sent size and signedUrl must not be trusted or persisted.
		BatchFileEntry{Filename: "a.pdf", Path: pathA, Size: 999, SignedURL: "https://leak.invalid/x", ExamType: "PENTACAM", Eye: "OD", ContentType: "application/pdf"},
		BatchFileEntry{Filename: "b.pdf", Path: pathB, ContentType: "application/pdf"})
	recorder := httptest.NewRecorder()
	handler.ServeConfirm(recorder, authed(http.MethodPost, "/api/dropzone/confirm", body))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	raw, ok := store.Object(BatchPrefix(batchID) + BatchFile)
	if !ok {
		t.Fatal("batch.json not written")
	}
	if bytes.Contains(raw, []byte("signedUrl")) || bytes.Contains(raw, []byte("leak.invalid")) {
		t.Fatalf("batch.json persisted a signed URL:\n%s", raw)
	}
	var stored Batch
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Source != "dropzone" || stored.BatchID != batchID || stored.PatientName != "PACIENTE TESTE" {
		t.Fatalf("batch header = %+v", stored)
	}
	if len(stored.Files) != 2 || stored.Files[0].Size != 8 || stored.Files[1].Size != 10 {
		t.Fatalf("file sizes = %+v, want storage sizes 8 and 10", stored.Files)
	}
	if stored.Files[0].ExamType != "PENTACAM" || stored.Files[0].Eye != "OD" {
		t.Fatalf("classification lost: %+v", stored.Files[0])
	}
}

func TestListReturnsBatchesNewestFirst(t *testing.T) {
	handler, store := newHandler()
	older := Batch{BatchID: NewBatchID(time.Now()), Source: "dropzone", PatientName: "A", UploadedAt: "2026-12-10T10:00:00Z"}
	newest := Batch{BatchID: NewBatchID(time.Now()), Source: "dropzone", PatientName: "B", UploadedAt: "2026-12-14T09:00:00Z"}
	middle := Batch{BatchID: NewBatchID(time.Now()), Source: "dropzone", PatientName: "C", UploadedAt: "2026-12-12T08:00:00Z"}
	for _, batch := range []Batch{older, newest, middle} {
		putBatch(t, store, batch)
	}
	recorder := httptest.NewRecorder()
	handler.ServeList(recorder, authed(http.MethodGet, "/api/dropzone", ""))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}
	var listing struct {
		Batches []Batch `json:"batches"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	want := []string{newest.BatchID, middle.BatchID, older.BatchID}
	if len(listing.Batches) != len(want) {
		t.Fatalf("listed %d batches, want %d", len(listing.Batches), len(want))
	}
	for index, batch := range listing.Batches {
		if batch.BatchID != want[index] {
			t.Fatalf("position %d = %s, want %s", index, batch.BatchID, want[index])
		}
	}
}

func TestListSkipsIncompleteAndCorruptBatches(t *testing.T) {
	handler, store := newHandler()
	validID := NewBatchID(time.Now())
	valid := Batch{BatchID: validID, Source: "dropzone", PatientName: "OK", UploadedAt: "2026-12-14T09:00:00Z",
		Files: []BatchFileEntry{{Filename: "a.pdf", Path: BatchPrefix(validID) + "tok-a.pdf"}}}
	putBatch(t, store, valid)

	incomplete := NewBatchID(time.Now())
	store.Set(BatchPrefix(incomplete)+"tok-a.pdf", []byte("%PDF")) // objects, no batch.json

	corrupt := NewBatchID(time.Now())
	store.Set(BatchPrefix(corrupt)+BatchFile, []byte("{not json"))

	recorder := httptest.NewRecorder()
	handler.ServeList(recorder, authed(http.MethodGet, "/api/dropzone", ""))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 despite the bad folders: %s", recorder.Code, recorder.Body)
	}
	var listing struct {
		Batches []Batch `json:"batches"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Batches) != 1 || listing.Batches[0].BatchID != valid.BatchID {
		t.Fatalf("listed %+v, want only the valid batch", listing.Batches)
	}
	if listing.Batches[0].Files[0].SignedURL == "" {
		t.Fatal("listed file has no signed URL")
	}
}

func TestSameFilenameGetsDistinctPaths(t *testing.T) {
	handler, _ := newHandler()
	path1, batchID := uploadURL(t, handler, "", syntheticFilename)
	path2, _ := uploadURL(t, handler, batchID, syntheticFilename)
	if path1 == path2 {
		t.Fatalf("two uploads of one filename share the key %q", path1)
	}
}

func TestConfirmRejectsDuplicateFilenameOrPathBeforeStorage(t *testing.T) {
	batchID := NewBatchID(time.Now())
	path := BatchPrefix(batchID) + "tok-a.pdf"
	cases := map[string][]BatchFileEntry{
		"same filename": {{Filename: "a.pdf", Path: path}, {Filename: "a.pdf", Path: BatchPrefix(batchID) + "tok-b.pdf"}},
		"same path":     {{Filename: "a.pdf", Path: path}, {Filename: "b.pdf", Path: path}},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			handler, store := newHandler()
			// Any storage call fails the test: the duplicate check must come first.
			store.Fail = func(operation, key string) error { return errors.New("storage called: " + operation) }
			recorder := httptest.NewRecorder()
			handler.ServeConfirm(recorder, authed(http.MethodPost, "/api/dropzone/confirm", confirmBody(batchID, "PACIENTE TESTE", files...)))
			if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "arquivos duplicados no lote") {
				t.Fatalf("status %d body %s, want 400 duplicate", recorder.Code, recorder.Body)
			}
		})
	}
}

func TestDownloadAndDeleteTouchOnlyTheirBatch(t *testing.T) {
	handler, store := newHandler()
	batchID, otherID := NewBatchID(time.Now()), NewBatchID(time.Now())
	pathA, pathB := seedUploads(store, batchID)
	otherPath, _ := seedUploads(store, otherID)
	putBatch(t, store, Batch{BatchID: batchID, PatientName: "PACIENTE TESTE"})

	download := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeDownload(recorder, authed(http.MethodGet, "/api/dropzone/download?batchId="+batchID+"&path="+path, ""))
		return recorder
	}
	if got := download(pathA); got.Code != http.StatusOK || got.Body.String() != "%PDF-1.4" {
		t.Fatalf("download: %d %q", got.Code, got.Body)
	}
	if got := download(otherPath); got.Code != http.StatusBadRequest {
		t.Fatalf("download from another batch: %d", got.Code)
	}

	anonymous := httptest.NewRecorder()
	handler.ServeList(anonymous, httptest.NewRequest(http.MethodDelete, "/api/dropzone?batchId="+batchID, nil))
	if _, kept := store.Object(pathA); anonymous.Code != http.StatusUnauthorized || !kept {
		t.Fatalf("delete without token: %d, kept %v", anonymous.Code, kept)
	}
	recorder := httptest.NewRecorder()
	handler.ServeList(recorder, authed(http.MethodDelete, "/api/dropzone?batchId="+batchID, ""))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", recorder.Code, recorder.Body)
	}
	for _, key := range []string{pathA, pathB, BatchPrefix(batchID) + BatchFile} {
		if _, exists := store.Object(key); exists {
			t.Fatalf("%s still stored", key)
		}
	}
	if _, exists := store.Object(otherPath); !exists {
		t.Fatal("another batch was deleted")
	}
}
