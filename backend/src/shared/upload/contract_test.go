package upload

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"
)

// The frontend's upload limits (frontend/src/shared/contracts/upload-contract.json)
// must match the ones this package enforces.
func TestFrontendContractMatches(t *testing.T) {
	raw, err := os.ReadFile("../../../../frontend/src/shared/contracts/upload-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		UploadContentTypes map[string]string `json:"uploadContentTypes"`
		MaxUploadBytes     int64             `json:"maxUploadBytes"`
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	frontend := slices.Sorted(maps.Values(contract.UploadContentTypes))
	frontend = slices.Compact(frontend)
	if want := slices.Sorted(maps.Keys(AllowedTypes)); !slices.Equal(frontend, want) {
		t.Fatalf("upload-contract.json content types drifted:\n json: %v\n   go: %v", frontend, want)
	}
	if contract.MaxUploadBytes != MaxFileSize {
		t.Fatalf("upload-contract.json maxUploadBytes %d, MaxFileSize %d", contract.MaxUploadBytes, MaxFileSize)
	}
}
