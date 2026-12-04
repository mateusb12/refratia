package intake

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"refratia/backend/src/features/fileIdentification/extractionfields"
)

// writeFile applies one file's writes to analysis, then validates in place the
// exam eyes they changed: invalid values are removed and each field gets its
// C4 diagnostic, enriched by the extractor's hints. Every extractor writes
// through it, so nothing unvalidated is emitted or checkpointed.
func writeFile(analysis map[string]any, file UploadedFile, write func(fieldHints) error) error {
	before := snapshotEyes(analysis)
	hints := fieldHints{}
	errorValue := write(hints)
	validateTouchedEyes(analysis, file, before, hints)
	return errorValue
}

// fieldHints is what the extractor knows about how it read each field, by
// exam|eye|field.
type fieldHints map[string]extractionfields.Hint

func (hints fieldHints) add(examKey, eye string, list []extractionfields.Hint) {
	for _, hint := range list {
		hints[examKey+"|"+eye+"|"+hint.Spec] = hint
	}
}

// snapshotEyes fingerprints every exam/eye so that we can tell which eyes a
// file touched (several files merge into one exam).
func snapshotEyes(analysis map[string]any) map[string]string {
	out := map[string]string{}
	exams, _ := analysis["exams"].(map[string]any)
	for key, raw := range exams {
		exam, _ := raw.(map[string]any)
		eyes, _ := exam["eyes"].(map[string]any)
		for eye, payload := range eyes {
			encoded, _ := json.Marshal(payload)
			out[key+"/"+eye] = string(encoded)
		}
	}
	return out
}

func validateTouchedEyes(analysis map[string]any, file UploadedFile, before map[string]string, hints fieldHints) {
	after := snapshotEyes(analysis)
	touched := map[string][]string{}
	for eyeKey, fingerprint := range after {
		if before[eyeKey] == fingerprint {
			continue
		}
		separator := strings.LastIndex(eyeKey, "/")
		key, eye := eyeKey[:separator], eyeKey[separator+1:]
		touched[key] = append(touched[key], eye)
	}
	exams, _ := analysis["exams"].(map[string]any)
	diagnostics, _ := analysis["extraction_diagnostics"].([]any)
	keys := make([]string, 0, len(touched))
	for examKey := range touched {
		keys = append(keys, examKey)
	}
	sort.Strings(keys)
	for _, key := range keys {
		exam, _ := exams[key].(map[string]any)
		if exam == nil {
			continue
		}
		eyes := touched[key]
		sort.Strings(eyes)
		for _, diagnostic := range extractionfields.ValidateEyes(file.Metadata.SHA256, key, exam, eyes) {
			if hint, ok := hints[key+"|"+diagnostic.Eye+"|"+diagnostic.Field]; ok {
				extractionfields.ApplyHint(&diagnostic, hint)
			}
			diagnostics = append(diagnostics, diagnostic.Map())
			if diagnostic.Status == "unreadable" {
				// Enumerations and hash prefix only: no values, no names.
				fmt.Printf("extraction_field sha=%.8s exam=%s eye=%s field=%s status=%s stage=%s\n",
					diagnostic.FileSHA256, diagnostic.ExamType, diagnostic.Eye, diagnostic.Field, diagnostic.Status, diagnostic.Stage)
			}
		}
	}
	if len(diagnostics) > 0 {
		analysis["extraction_diagnostics"] = diagnostics
	}
}
