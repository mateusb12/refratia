package intake

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/progress"
)

// memoryStorage is the slice of fileStorage.API the checkpoints use.
type memoryStorage struct {
	fileStorage.API
	mutex   sync.Mutex
	objects map[string][]byte
}

func newMemoryStorage() *memoryStorage { return &memoryStorage{objects: map[string][]byte{}} }

func (storage *memoryStorage) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	data, _ := io.ReadAll(input.Body)
	storage.mutex.Lock()
	defer storage.mutex.Unlock()
	storage.objects[aws.ToString(input.Key)] = data
	return &s3.PutObjectOutput{}, nil
}

func (storage *memoryStorage) object(key string) ([]byte, error) {
	storage.mutex.Lock()
	defer storage.mutex.Unlock()
	if data, found := storage.objects[key]; found {
		return data, nil
	}
	return nil, &smithy.GenericAPIError{Code: "NoSuchKey"}
}

func (storage *memoryStorage) GetObject(_ context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	data, err := storage.object(aws.ToString(input.Key))
	if err != nil {
		return nil, err
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func (storage *memoryStorage) HeadObject(_ context.Context, input *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	_, err := storage.object(aws.ToString(input.Key))
	return &s3.HeadObjectOutput{}, err
}

func completeRetinaAnalysis() map[string]any {
	return map[string]any{"exams": map[string]any{"fundus_retinography": map[string]any{
		"id": "R1", "device_or_mode": "Retina",
		"eyes": map[string]any{"OD": map[string]any{"patient_id": "R1", "eye": "OD", "exam_datetime": "2024-01-01T10:00:00"}},
	}}}
}

func retinaFile(eye string) UploadedFile {
	return UploadedFile{Metadata: FileMetadata{
		Filename: "doc.jpg", ContentType: "image/jpeg", Size: 3, SHA256: strings.Repeat("ab", 32),
		ExamType: "fundus_retinography", Eye: eye,
	}, Data: []byte("img")}
}

// saveThenPrepare runs the real write path (checkpointer.save) for file, then
// mutate may tamper with the stored object, then the real read path runs for next.
func saveThenPrepare(t *testing.T, file, next UploadedFile, mutate func(storage *memoryStorage, key string)) (bool, string, map[string]any) {
	t.Helper()
	storage := newMemoryStorage()
	checkpoints := &checkpointer{storage: &fileStorage.Repository{API: storage, Bucket: "bucket"}}
	outcome := fileOutcome{examType: "fundus_retinography", eye: file.Metadata.Eye, status: progress.FileExtracted}
	if _, err := checkpoints.save(context.Background(), file, outcome, completeRetinaAnalysis(), extractionStart{}); err != nil {
		t.Fatal(err)
	}
	key := processedFileCheckpointObjectKey(file.Metadata.SHA256)
	if _, err := storage.object(key); err != nil {
		t.Fatal("complete result was not checkpointed")
	}
	if mutate != nil {
		mutate(storage, key)
	}
	analysis := map[string]any{"exams": map[string]any{}}
	reused, miss, err := checkpoints.reuse(context.Background(), next, analysis)
	if err != nil {
		t.Fatal(err)
	}
	return reused != nil, miss, analysis
}

func rewriteCheckpoint(edit func(*processedFileCheckpoint)) func(*memoryStorage, string) {
	return func(storage *memoryStorage, key string) {
		var checkpoint processedFileCheckpoint
		data, _ := storage.object(key)
		json.Unmarshal(data, &checkpoint)
		edit(&checkpoint)
		storage.objects[key], _ = json.Marshal(checkpoint)
	}
}

func TestCheckpointReuse(t *testing.T) {
	file := retinaFile("OD")
	for _, test := range []struct {
		name   string
		next   UploadedFile
		mutate func(*memoryStorage, string)
		miss   string
	}{
		{"identical upload hits", file, nil, ""},
		{"renamed upload hits", func() UploadedFile { renamed := file; renamed.Metadata.Filename = "other.jpg"; return renamed }(), nil, ""},
		{"other processor version", file, rewriteCheckpoint(func(c *processedFileCheckpoint) { c.ProcessorVersion = "v1" }), "version"},
		{"incomplete result", file, rewriteCheckpoint(func(c *processedFileCheckpoint) {
			exam := c.Analysis["exams"].(map[string]any)["fundus_retinography"].(map[string]any)
			delete(exam["eyes"].(map[string]any)["OD"].(map[string]any), "exam_datetime")
		}), "incomplete"},
		{"unreadable object", file, func(storage *memoryStorage, key string) { storage.objects[key] = []byte("{not json") }, "unreadable"},
		{"declared eye changed", retinaFile("OS"), nil, "classification_inputs"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reused, miss, analysis := saveThenPrepare(t, file, test.next, test.mutate)
			if reused != (test.miss == "") || miss != test.miss {
				t.Fatalf("reused=%v miss=%q; want miss %q", reused, miss, test.miss)
			}
			exam, _ := analysis["exams"].(map[string]any)["fundus_retinography"].(map[string]any)
			if reused && (exam == nil || exam["source"].([]any)[0] != test.next.Metadata.Filename) {
				t.Fatalf("reused analysis not merged for the current file: %v", analysis)
			}
			if !reused && exam != nil {
				t.Fatal("a miss merged checkpoint data")
			}
		})
	}
}

// The checkpoint keeps only the eyes this file wrote, not what earlier files
// of the upload put in the same exam (per-eye writers such as Pentacam).
func TestCheckpointKeepsOnlyEyesTheFileWrote(t *testing.T) {
	analysis := map[string]any{"exams": map[string]any{"pentacam_corneal_tomography": map[string]any{
		"eyes": map[string]any{"OD": map[string]any{"k": 1.0}},
	}}}
	before := snapshotEyes(analysis)
	analysis["exams"].(map[string]any)["pentacam_corneal_tomography"].(map[string]any)["eyes"].(map[string]any)["OS"] =
		map[string]any{"k": 2.0}
	checkpoint := buildAnalysisForFileCheckpoint(analysis, retinaFile("OS"), "pentacam_corneal_tomography", "OS", before, 0)
	eyes := checkpoint["exams"].(map[string]any)["pentacam_corneal_tomography"].(map[string]any)["eyes"].(map[string]any)
	if _, leaked := eyes["OD"]; leaked || eyes["OS"] == nil {
		t.Fatalf("eyes in checkpoint: %v", eyes)
	}
	if buildAnalysisForFileCheckpoint(analysis, retinaFile("OS"), "pentacam_corneal_tomography", "OS", snapshotEyes(analysis), 0) != nil {
		t.Fatal("a file that wrote no eye must not be checkpointed")
	}
}

// The operator's reuse choice only ever turns reuse off: a file outside the
// set is extracted even with a usable result, and a file inside it without
// one is extracted too (never skipped).
func TestCheckpointReuseSelection(t *testing.T) {
	file := retinaFile("OD")
	storage := newMemoryStorage()
	repository := &fileStorage.Repository{API: storage, Bucket: "bucket"}
	saved := &checkpointer{storage: repository}
	outcome := fileOutcome{examType: "fundus_retinography", eye: "OD", status: progress.FileExtracted}
	if _, err := saved.save(context.Background(), file, outcome, completeRetinaAnalysis(), extractionStart{}); err != nil {
		t.Fatal(err)
	}
	other := file
	other.Metadata.SHA256 = strings.Repeat("cd", 32)
	for _, test := range []struct {
		name     string
		file     UploadedFile
		reusable map[string]bool
		miss     string
	}{
		{"absent selection reuses", file, nil, ""},
		{"chosen for reuse", file, map[string]bool{file.Metadata.SHA256: true}, ""},
		{"not chosen: extracted", file, map[string]bool{}, "selected"},
		{"chosen without result: extracted", other, map[string]bool{other.Metadata.SHA256: true}, "not_found"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reused, miss, err := (&checkpointer{storage: repository, reusable: test.reusable}).reuse(context.Background(), test.file, map[string]any{"exams": map[string]any{}})
			if err != nil {
				t.Fatal(err)
			}
			if (reused != nil) != (test.miss == "") || miss != test.miss {
				t.Fatalf("reused=%v miss=%q; want miss %q", reused != nil, miss, test.miss)
			}
		})
	}
}

// /check answers "processed" only when the analysis would reuse the result:
// the classification sent with it is part of the rule.
func TestCheckFileCheckpointsAppliesReuseRule(t *testing.T) {
	file := retinaFile("OD")
	storage := newMemoryStorage()
	repository := &fileStorage.Repository{API: storage, Bucket: "bucket"}
	outcome := fileOutcome{examType: "fundus_retinography", eye: "OD", status: progress.FileExtracted}
	if _, err := (&checkpointer{storage: repository}).save(context.Background(), file, outcome, completeRetinaAnalysis(), extractionStart{}); err != nil {
		t.Fatal(err)
	}
	for eye, want := range map[string]string{"OD": progress.CheckpointProcessed, "OS": progress.CheckpointNew} {
		body, _ := json.Marshal(map[string]any{
			"files":           []map[string]string{{"filename": "doc.jpg", "sha256": file.Metadata.SHA256}},
			"classifications": []map[string]string{{"sha256": file.Metadata.SHA256, "examType": "fundus_retinography", "eye": eye}},
		})
		recorder := httptest.NewRecorder()
		Handler{Storage: repository}.CheckFileCheckpoints(recorder, httptest.NewRequest(http.MethodPost, "/api/file-checkpoints/check", bytes.NewReader(body)))
		var response struct{ Files []fileCheckpointLookupResult }
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || len(response.Files) != 1 {
			t.Fatalf("%s: %d %s", eye, recorder.Code, recorder.Body)
		}
		if response.Files[0].Status != want {
			t.Fatalf("declared %s: status %q, want %q", eye, response.Files[0].Status, want)
		}
	}
}
