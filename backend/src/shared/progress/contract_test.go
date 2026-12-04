package progress

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestFrontendContractMatches(t *testing.T) {
	raw, err := os.ReadFile("../../../../frontend/src/shared/contracts/stream-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var frontend map[string]any
	if err := json.Unmarshal(raw, &frontend); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"eventTypes": map[string]any{
			"run": EventRun, "progress": EventProgress, "taskProgress": EventTaskProgress, "partial": EventPartial,
			"fileResult": EventFileResult, "fields": EventFields, "error": EventError, "result": EventResult,
		},
		"taskStatuses":         []any{TaskStatusRunning, TaskStatusCompleted, TaskStatusFailed},
		"fileResultStatuses":   []any{FileExtracted, FileIdentified, FilePartial, FileFailed},
		"checkpointStatuses":   []any{CheckpointProcessed, CheckpointSaved, CheckpointNew},
		"checkpointBatchLimit": float64(CheckpointBatchLimit),
	}
	if !reflect.DeepEqual(frontend, want) {
		t.Fatalf("stream-contract.json drifted from package progress:\n json: %v\n   go: %v", frontend, want)
	}
}
