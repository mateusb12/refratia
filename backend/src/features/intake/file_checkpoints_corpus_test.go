package intake

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"sync"
	"testing"

	"refratia/backend/src/features/examParsers/pentacam"
	"refratia/backend/src/features/fileIdentification/classification"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/progress"
)

// Real extraction path, one corpus patient: a fresh upload writes checkpoints,
// an identical upload reuses every checkpointed document and yields the same
// analysis, and a batch with one changed document extracts only that document
// again. Reuse is read from the file_result events the client receives.
func TestCheckpointReuseOnCorpus(t *testing.T) {
	uploads := corpusUploads(t)
	// As the frontend does: analyze receives the type and eye inspect recognized.
	inspections := make([]classification.FileInspection, len(uploads))
	for index, upload := range uploads {
		inspections[index] = classification.InspectFile(context.Background(), classification.File{
			Filename: upload.name, ContentType: upload.contentType, Size: int64(len(upload.data)), Data: upload.data,
		})
		// The user assigns the eye inspect left open (the benchmark sends the
		// ground truth); DetectEye stands in for that here.
		if inspections[index].RecognizedExamType == "pentacam_corneal_tomography" && inspections[index].RecognizedEye == "" {
			inspections[index].RecognizedEye, _ = pentacam.DetectEye(context.Background(), upload.data)
		}
	}
	toFiles := func() []UploadedFile {
		files := make([]UploadedFile, len(uploads))
		for index, upload := range uploads {
			sum := sha256.Sum256(upload.data)
			files[index] = UploadedFile{Data: upload.data, Metadata: FileMetadata{
				Filename: upload.name, ContentType: upload.contentType, Size: int64(len(upload.data)), SHA256: hex.EncodeToString(sum[:]),
				ExamType: inspections[index].RecognizedExamType, Eye: inspections[index].RecognizedEye,
			}}
		}
		return files
	}
	// runWith returns the analysis and, per filename, whether it was reused.
	runWith := func(storage *memoryStorage, force bool, files []UploadedFile) (map[string]any, map[string]bool) {
		var mutex sync.Mutex
		reused := map[string]bool{}
		executionContext := progress.WithReporter(context.Background(), func(event progress.Event) {
			if event.Type == progress.EventFileResult {
				payload, _ := event.Payload.(map[string]any)
				mutex.Lock()
				reused[event.Filename] = payload["reused"] == true
				mutex.Unlock()
			}
		})
		analysis, err := extractPatientLocal(executionContext, files, &checkpointer{storage: &fileStorage.Repository{API: storage, Bucket: "bucket"}, force: force})
		if err != nil {
			t.Fatal(err)
		}
		if len(reused) != len(files) {
			t.Fatalf("%d file_result events for %d files", len(reused), len(files))
		}
		return analysis, reused
	}
	storage := newMemoryStorage()
	run := func(files []UploadedFile) (map[string]any, map[string]bool) { return runWith(storage, false, files) }
	// Re-running OCR on the same report can move a diagnostic's evidence
	// (bbox, candidates, votes) without changing status or value: known
	// variation, compared without it.
	normalized := func(analysis map[string]any) any {
		var value map[string]any
		encoded, _ := json.Marshal(analysis)
		json.Unmarshal(encoded, &value)
		diagnostics, _ := value["extraction_diagnostics"].([]any)
		for _, raw := range diagnostics {
			if diagnostic, _ := raw.(map[string]any); diagnostic != nil {
				delete(diagnostic, "bbox")
				delete(diagnostic, "candidates")
				delete(diagnostic, "votes")
			}
		}
		return value
	}

	files := toFiles()
	fresh, freshReused := run(files)
	eligible := map[string]bool{}
	for _, file := range files {
		if freshReused[file.Metadata.Filename] {
			t.Errorf("%s reused on an empty store", file.Metadata.Filename)
		}
		if _, err := storage.object(processedFileCheckpointObjectKey(file.Metadata.SHA256)); err == nil {
			eligible[file.Metadata.Filename] = true
		}
	}
	if len(eligible) == 0 {
		t.Fatal("fresh upload wrote no checkpoint")
	}

	repeat, repeatReused := run(toFiles())
	for _, file := range files {
		if name := file.Metadata.Filename; repeatReused[name] != eligible[name] {
			t.Errorf("%s: reused=%v, checkpointed=%v", name, repeatReused[name], eligible[name])
		}
	}
	if !reflect.DeepEqual(normalized(fresh), normalized(repeat)) {
		t.Error("identical upload: reused analysis differs from the fresh one")
	}

	changed := -1
	for index, file := range files {
		if eligible[file.Metadata.Filename] && file.Metadata.ContentType == "application/pdf" {
			changed = index
			break
		}
	}
	if changed < 0 {
		t.Fatal("no checkpointed PDF in the corpus folder to change")
	}
	batch := toFiles()
	// Bytes after %%EOF: a different SHA-256, the same rendered document.
	batch[changed].Data = append(append([]byte{}, batch[changed].Data...), '\n')
	sum := sha256.Sum256(batch[changed].Data)
	batch[changed].Metadata.SHA256, batch[changed].Metadata.Size = hex.EncodeToString(sum[:]), int64(len(batch[changed].Data))
	cachedBatch, batchReused := run(batch)
	for index, file := range batch {
		want := index != changed && eligible[file.Metadata.Filename]
		if batchReused[file.Metadata.Filename] != want {
			t.Errorf("changed batch, %s: reused=%v, want %v", file.Metadata.Filename, batchReused[file.Metadata.Filename], want)
		}
	}

	// A reused document must yield what extracting it again in the same batch
	// yields: the changed batch, and the checkpointed documents alone (none of
	// the identity documents of the batch that wrote their checkpoints).
	var subset []UploadedFile
	for _, file := range toFiles() {
		if eligible[file.Metadata.Filename] {
			subset = append(subset, file)
		}
	}
	cachedSubset, _ := run(subset)
	for name, pair := range map[string]struct {
		cached map[string]any
		files  []UploadedFile
	}{"changed batch": {cachedBatch, batch}, "checkpointed alone": {cachedSubset, subset}} {
		forced, _ := runWith(newMemoryStorage(), true, pair.files)
		if !reflect.DeepEqual(normalized(pair.cached), normalized(forced)) {
			t.Errorf("%s: cached analysis differs from forced-fresh extraction", name)
		}
	}
}
