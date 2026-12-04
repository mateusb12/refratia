package intake

import (
	"fmt"
	"strings"

	patientfeature "refratia/backend/src/features/persistence/patient"
)

func ensureExams(analysis map[string]any) map[string]any {
	exams, _ := analysis["exams"].(map[string]any)
	if exams == nil {
		exams = map[string]any{}
		analysis["exams"] = exams
	}
	return exams
}

// ensureExam returns analysis.exams[key], creating it when absent.
func ensureExam(analysis map[string]any, key string) map[string]any {
	exams := ensureExams(analysis)
	exam, _ := exams[key].(map[string]any)
	if exam == nil {
		exam = map[string]any{}
		exams[key] = exam
	}
	return exam
}

// setExam is the whole-exam writer: the file's exam replaces the batch's.
func setExam(analysis map[string]any, key, filename string, exam map[string]any) {
	exam["source"] = []any{filename}
	ensureExams(analysis)[key] = exam
}

func ensureEyes(exam map[string]any) map[string]any {
	eyes, _ := exam["eyes"].(map[string]any)
	if eyes == nil {
		eyes = map[string]any{}
		exam["eyes"] = eyes
	}
	return eyes
}

func addSource(exam map[string]any, filename string) {
	sources, _ := exam["source"].([]any)
	for _, source := range sources {
		if fmt.Sprint(source) == filename {
			return
		}
	}
	exam["source"] = append(sources, filename)
}

// localIdentityEntry starts a verificacao_identidade entry read by the local OCR.
func localIdentityEntry(source string) map[string]any {
	return map[string]any{"source": source, "confidence": "deterministic_template", "method": "local_ocr_tesseract"}
}

func appendIdentity(analysis map[string]any, entry map[string]any) {
	entries, _ := analysis["verificacao_identidade"].([]any)
	analysis["verificacao_identidade"] = append(entries, entry)
}

func hasIdentity(analysis map[string]any, source string) bool {
	entries, _ := analysis["verificacao_identidade"].([]any)
	for _, raw := range entries {
		if entry, _ := raw.(map[string]any); fmt.Sprint(entry["source"]) == source {
			return true
		}
	}
	return false
}

func appendDiagnostic(analysis map[string]any, diagnostic map[string]any) {
	diagnostics, _ := analysis["extraction_diagnostics"].([]any)
	analysis["extraction_diagnostics"] = append(diagnostics, diagnostic)
}

// mergeLocalPatientIdentity records one document's identity reading (once per
// source) and lets the patient feature derive patient.full_name / birth_date
// from ALL the evidence. The raw reading, with the device's day/month order,
// is appended first and canonicalised afterwards, so patient.birth_date is
// ISO or absent, never the raw device string.
func mergeLocalPatientIdentity(analysis map[string]any, entry map[string]any) {
	if !hasIdentity(analysis, fmt.Sprint(entry["source"])) {
		appendIdentity(analysis, entry)
	}
	adoptPatientIdentity(analysis, entry["nome_lido"])
}

// adoptPatientIdentity fills an empty patient.full_name with name, then lets
// the patient feature derive the identity from all verificacao_identidade
// readings (birth_date: ISO or absent).
func adoptPatientIdentity(analysis map[string]any, name any) {
	patient, _ := analysis["patient"].(map[string]any)
	if patient == nil {
		patient = map[string]any{}
		analysis["patient"] = patient
	}
	if current, _ := patient["full_name"].(string); strings.TrimSpace(current) == "" {
		patient["full_name"] = name
	}
	patientfeature.NormalizeIdentityFields(analysis)
	if _, ok := patientfeature.CanonicalBirthDate(analysis); !ok {
		delete(patient, "birth_date")
	}
}

// identityReading is the verificacao_identidade entry of a local reading of
// name, birth date and exam timestamp, as printed (dateOrder: the device's).
func identityReading(source, fullName, birthDateRaw, examDateRaw, dateOrder string) map[string]any {
	entry := localIdentityEntry(source)
	entry["nome_lido"], entry["nascimento_lido"], entry["timestamp_lido"] = fullName, birthDateRaw, examDateRaw
	if dateOrder != "" {
		entry["date_order"] = dateOrder
	}
	return entry
}
