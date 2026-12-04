// Package caselayout is the object layout of the RefratIA bucket: where cases,
// drafts, confirmation receipts and file checkpoints live, the shape of their
// IDs, and how a case marker (paciente_compilado.json) is read.
package caselayout

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"iter"
	"strings"
	"time"

	"refratia/backend/src/shared/fileStorage"
)

const (
	CasesPrefix         = "refratia/cases/"
	DraftsPrefix        = "refratia/drafts/"
	CheckpointsPrefix   = "refratia/file-checkpoints/"
	ConfirmationsPrefix = "refratia/intake-confirmations/"

	// MarkerName is the compiled analysis of a case; a case folder without it
	// is not a case.
	MarkerName = "paciente_compilado.json"

	// MaxAnalysisSize caps how many bytes of a stored analysis JSON are read.
	MaxAnalysisSize = 5 << 20

	// DraftTTL is how long an analyzed intake waits for its confirmation.
	DraftTTL = 24 * time.Hour

	stampLayout = "20060102T150405Z"
)

func CasePrefix(caseID string) string { return CasesPrefix + caseID + "/" }

func MarkerKey(caseID string) string { return CasePrefix(caseID) + MarkerName }

func CaseObjectKey(caseID, name string) string { return CasePrefix(caseID) + name }

// IsCaseObject reports whether key is a document of the case: inside its
// folder and not the marker.
func IsCaseObject(caseID, key string) bool {
	prefix := CasePrefix(caseID)
	return strings.HasPrefix(key, prefix) && key != prefix && key != prefix+MarkerName
}

// CaseIDOf returns the case whose folder holds key.
func CaseIDOf(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, CasesPrefix)
	caseID, _, _ := strings.Cut(rest, "/")
	return caseID, ok && caseID != ""
}

func DraftPrefix(intakeID string) string { return DraftsPrefix + intakeID + "/" }

func DraftKey(intakeID string) string { return DraftPrefix(intakeID) + "intake.json" }

func DraftObjectKey(intakeID, name string) string { return DraftPrefix(intakeID) + name }

func AnonymizedKey(token, name string) string {
	return DraftsPrefix + "anonymized/" + token + "/" + name
}

func ConfirmationKey(intakeID string) string { return ConfirmationsPrefix + intakeID + ".json" }

func CheckpointKey(version, sha256, name string) string {
	return CheckpointsPrefix + version + "/" + strings.ToLower(sha256) + "/" + name
}

// RandomToken is 8 hex characters. crypto/rand.Read never fails since Go 1.24.
func RandomToken() string {
	var token [4]byte
	_, _ = rand.Read(token[:])
	return hex.EncodeToString(token[:])
}

func NewIntakeID(now time.Time) string {
	return "intake-" + now.UTC().Format(stampLayout) + "-" + RandomToken()
}

// CaseIDForIntake is the case an intake creates when its patient has none.
func CaseIDForIntake(intakeID string) string {
	return "case-" + strings.TrimPrefix(intakeID, "intake-")
}

func ValidIntakeID(id string) bool { return validStampID(id, "intake-") }

func ValidCaseID(id string) bool { return validStampID(id, "case-") }

func validStampID(id, prefix string) bool {
	rest, ok := strings.CutPrefix(id, prefix)
	stamp, token, found := strings.Cut(rest, "-")
	if !ok || !found || len(token) != 8 {
		return false
	}
	_, timeError := time.Parse(stampLayout, stamp)
	_, tokenError := hex.DecodeString(token)
	return timeError == nil && tokenError == nil
}

func NewAnonymizationToken() string { return "anon-" + RandomToken() }

func ValidAnonymizationToken(token string) bool {
	rest, ok := strings.CutPrefix(token, "anon-")
	_, err := hex.DecodeString(rest)
	return ok && len(rest) == 8 && err == nil
}

// CaseIDs yields the ID of every case folder.
func CaseIDs(ctx context.Context, store *fileStorage.Repository) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		for folder, err := range store.ListFolders(ctx, CasesPrefix) {
			if err != nil {
				yield("", err)
				return
			}
			caseID := strings.TrimSuffix(strings.TrimPrefix(folder, CasesPrefix), "/")
			if caseID != "" && !yield(caseID, nil) {
				return
			}
		}
	}
}

func LoadMarker(ctx context.Context, store *fileStorage.Repository, caseID string) (map[string]any, error) {
	analysis, _, err := LoadMarkerBytes(ctx, store, caseID)
	return analysis, err
}

// LoadMarkerBytes also returns the stored bytes, for writers that must put
// the marker back exactly as it was when a later step fails.
func LoadMarkerBytes(ctx context.Context, store *fileStorage.Repository, caseID string) (map[string]any, []byte, error) {
	raw, err := store.ReadBytes(ctx, MarkerKey(caseID), MaxAnalysisSize)
	if err != nil {
		return nil, nil, err
	}
	var analysis map[string]any
	if err := fileStorage.DecodeJSON(raw, &analysis); err != nil {
		return nil, nil, err
	}
	return analysis, raw, nil
}

// ReferencedPaths is the set of source_files[].path of an analysis: the case
// objects its marker keeps.
func ReferencedPaths(analysis map[string]any) map[string]bool {
	result := map[string]bool{}
	files, _ := analysis["source_files"].([]any)
	for _, raw := range files {
		source, _ := raw.(map[string]any)
		if path, _ := source["path"].(string); path != "" {
			result[path] = true
		}
	}
	return result
}
