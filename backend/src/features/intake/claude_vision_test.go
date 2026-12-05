package intake

import (
	"os"
	"path/filepath"
	"refratia/backend/src/features/fileIdentification/extractionfields"
	"refratia/backend/src/shared/config"
	"refratia/backend/src/shared/upload"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestMergeClaudeResultMapsValidatesAndKeepsDash(t *testing.T) {
	analysis := map[string]any{}
	file := UploadedFile{Metadata: FileMetadata{Filename: "PENTACAM_OD.pdf", SHA256: "abc", Eye: "OD"}}
	_, err := mergeClaudeResult(analysis, file, "pentacam_corneal_tomography", claudeFileResult{
		ExamType:        "pentacam_corneal_tomography",
		PrintedExamDate: ptr("11/06/2026 09:56:02"),
		Measurements: []claudeMeasurement{
			{Eye: "OD", Field: "k1_d", Status: "read", Value: ptr(40.9), Page: 3},
			{Eye: "OD", Field: "pachy_thinnest_um", Status: "read", Value: ptr(5840.0), Page: 3}, // out of range
			{Eye: "OD", Field: "tkc", Status: "read", Text: ptr("-"), Page: 8},
			{Eye: "OD", Field: "isv", Status: "unreadable", Page: 8},
			{Eye: "OS", Field: "k2_d", Status: "read", Value: ptr(42.1), Page: 3}, // wrong eye for an OD file
			{Eye: "OD", Field: "invented_index", Status: "read", Value: ptr(1.0), Page: 1},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eyes := analysis["exams"].(map[string]any)["pentacam_corneal_tomography"].(map[string]any)["eyes"].(map[string]any)
	od := eyes["OD"].(map[string]any)
	if od["anterior_cornea"].(map[string]any)["k1_d"] != 40.9 {
		t.Errorf("k1_d not mapped: %v", od)
	}
	if pachy, _ := od["pachymetry"].(map[string]any); pachy != nil && pachy["thinnest_um"] != nil {
		t.Error("implausible pachymetry kept")
	}
	if _, ok := eyes["OS"]; ok {
		t.Error("OS value from an OD file kept")
	}
	status := map[string]string{}
	for _, raw := range analysis["extraction_diagnostics"].([]any) {
		d := raw.(map[string]any)
		status[d["field"].(string)] = d["status"].(string) + "/" + d["stage"].(string)
	}
	for field, want := range map[string]string{"k1_d": "valid/validation", "pachy_thinnest_um": "unreadable/validation", "tkc": "not_applicable/recognition", "isv": "unreadable/recognition", "km_d": "missing/mapping"} {
		if status[field] != want {
			t.Errorf("%s diagnostic = %q, want %q", field, status[field], want)
		}
	}
	if !pentacamTKCPrintedDash(analysis, "abc", "OD") {
		t.Error("TKC dash not recorded with the OCR convention")
	}
	entry := analysis["verificacao_identidade"].([]any)[0].(map[string]any)
	if entry["timestamp_lido"] != "2026-11-06 09:56:02" || entry["date_order"] != "MDY" {
		t.Errorf("identity entry = %v", entry)
	}
	if _, err := mergeClaudeResult(map[string]any{}, file, "pentacam_corneal_tomography", claudeFileResult{ExamType: "iol_calculation"}, nil); err == nil {
		t.Error("exam type mismatch accepted")
	}
}

func TestMergeClaudeResultStoresSigned4mmComaPerEye(t *testing.T) {
	analysis := map[string]any{}
	for _, f := range []struct {
		eye  string
		read []claudeMeasurement
	}{
		{"OD", []claudeMeasurement{
			{Eye: "OD", Field: "coma0_4mm_wfa_cornea_um", Status: "read", Value: ptr(-0.038), Page: 5},
			{Eye: "OD", Field: "coma90_4mm_wfa_cornea_um", Status: "read", Value: ptr(-0.013), Page: 5},
			{Eye: "OD", Field: "coma0_4mm_wfa_ant_um", Status: "read", Value: ptr(-0.055), Page: 5},
			{Eye: "OD", Field: "coma90_4mm_wfa_post_um", Status: "unreadable", Page: 5},
			{Eye: "OS", Field: "coma0_4mm_wfa_cornea_um", Status: "read", Value: ptr(0.5), Page: 5},           // other eye: rejected
			{Eye: "OD", Field: "coma_4mm_wfa_cornea_magnitude_um", Status: "read", Value: ptr(0.04), Page: 5}, // calculated, never read
		}},
		{"OS", []claudeMeasurement{
			{Eye: "OS", Field: "coma0_4mm_wfa_cornea_um", Status: "read", Value: ptr(0.016), Page: 5},
			{Eye: "OS", Field: "coma90_4mm_wfa_cornea_um", Status: "read", Value: ptr(-0.145), Page: 5},
		}},
	} {
		file := UploadedFile{Metadata: FileMetadata{Filename: "PENTACAM_" + f.eye + ".pdf", SHA256: f.eye, Eye: f.eye}}
		if _, err := mergeClaudeResult(analysis, file, "pentacam_corneal_tomography", claudeFileResult{ExamType: "pentacam_corneal_tomography", Measurements: f.read}, nil); err != nil {
			t.Fatal(err)
		}
	}
	eyes := analysis["exams"].(map[string]any)["pentacam_corneal_tomography"].(map[string]any)["eyes"].(map[string]any)
	col := func(eye, column string) map[string]any {
		c, _ := eyes[eye].(map[string]any)["aberrometry_cornea_4mm"].(map[string]any)[column].(map[string]any)
		return c
	}
	if c := col("OD", "wfa_cornea"); c["coma0_um"] != -0.038 || c["coma90_um"] != -0.013 {
		t.Errorf("OD WFA Córnea = %v", c)
	}
	if c := col("OD", "wfa_anterior"); c["coma0_um"] != -0.055 || len(c) != 1 {
		t.Errorf("OD WFA Anterior = %v", c)
	}
	if c := col("OD", "wfa_posterior"); c != nil {
		t.Errorf("unreadable posterior stored: %v", c)
	}
	if c := col("OS", "wfa_cornea"); c["coma0_um"] != 0.016 || c["coma90_um"] != -0.145 {
		t.Errorf("OS WFA Córnea = %v (an OD file must not write OS)", c)
	}
	if _, ok := eyes["OD"].(map[string]any)["corneal_rings"]; ok {
		t.Error("4 mm values leaked into the 5 mm corneal_rings path")
	}
}

func TestClaudeVisionRejectsDocumentsNotAnonymizedLocally(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "fixture.json")
	os.WriteFile(fixture, []byte(`{"files":{}}`), 0o644)
	claude := config.Claude{Fixture: fixture, Model: "claude-sonnet-5-5"}
	status := claudeVisionStatus(claude)
	for name, file := range map[string]UploadedFile{
		"original upload":          {Data: []byte("original"), Metadata: FileMetadata{Filename: "x.pdf", ContentType: "application/pdf", ExamType: "pentacam_corneal_tomography", Eye: "OD"}},
		"anonymized, not a PDF":    {Data: []byte("img"), Anonymized: true, Metadata: FileMetadata{Filename: "x.jpg", ContentType: "image/jpeg", ExamType: "pentacam_corneal_tomography", Eye: "OD"}},
		"anonymized, not approved": {Data: []byte("pdf"), Anonymized: true, Metadata: FileMetadata{Filename: "x.pdf", ContentType: "application/pdf", ExamType: "pentacam_corneal_tomography", Eye: "OD"}},
		"bytes changed after approval": {Data: []byte("pdf2"), Anonymized: true, ApprovedSHA256: upload.SHA256Hex([]byte("pdf")),
			Metadata: FileMetadata{Filename: "x.pdf", ContentType: "application/pdf", ExamType: "pentacam_corneal_tomography", Eye: "OD"}},
	} {
		_, err := extractPatientClaude(t.Context(), claude, status, []UploadedFile{file}, nil, "", nil)
		if err == nil || (file.Anonymized && file.Metadata.ContentType == "application/pdf" && !strings.Contains(err.Error(), "aprovado")) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestClaudePatientIdentityTypedOrLocal(t *testing.T) {
	identity, source, _, err := claudePatientIdentity(t.Context(), nil, LocalIdentity{FullName: "Ana Lima", BirthDate: "1970-01-02"})
	if err != nil || source == "" || identity["patient"].(map[string]any)["full_name"] != "Ana Lima" {
		t.Fatalf("typed identity = %v %q %v", identity, source, err)
	}
	// Nothing typed and no readable EyeSuite: blocked, never an empty identity.
	unreadable := UploadedFile{Data: []byte("not a pdf"), Metadata: FileMetadata{Filename: "e.pdf", ExamType: "iol_calculation", Eye: "AO"}}
	if _, _, _, err := claudePatientIdentity(t.Context(), []UploadedFile{unreadable}, LocalIdentity{}); err == nil {
		t.Fatal("unreadable EyeSuite accepted without a typed identity")
	}
}

// Tokens are totalled across documents; only a known model in live mode costs
// money (the price table itself is configuration, not asserted here).
func TestClaudeUsageSummaryCost(t *testing.T) {
	results := []claudeFileResult{{}, {}}
	results[0].Usage.InputTokens, results[0].Usage.OutputTokens = 600_000, 100_000
	results[1].Usage.InputTokens, results[1].Usage.CacheReadInputTokens = 400_000, 1_000_000
	live := claudeUsageSummary("claude-sonnet-5-5", "live", results)
	if live["input_tokens"] != int64(1_000_000) || live["output_tokens"] != int64(100_000) || live["cache_read_input_tokens"] != int64(1_000_000) || live["documents"] != 2 {
		t.Fatalf("token totals: %v", live)
	}
	if cost, _ := live["cost_usd"].(float64); live["priced"] != true || cost <= 0 {
		t.Fatalf("known model not priced: %v", live)
	}
	if more := claudeUsageSummary("claude-sonnet-5-5", "live", append(results, results[0]))["cost_usd"].(float64); more <= live["cost_usd"].(float64) {
		t.Fatalf("an extra document did not cost more: %v", more)
	}
	if summary := claudeUsageSummary("unknown-model", "live", results); summary["priced"] != false || summary["cost_usd"] != nil {
		t.Fatalf("unknown model priced: %v", summary)
	}
	if summary := claudeUsageSummary("claude-sonnet-5-5", "fixture", results); summary["cost_usd"] != 0.0 {
		t.Fatalf("replayed fixture charged: %v", summary)
	}
}

// Every field Claude may be asked for has a hint in the exam spec.
func TestClaudeHintsCoverEverySpecField(t *testing.T) {
	for key, spec := range examSpecs {
		if spec.claudeHints == nil {
			continue
		}
		for _, field := range extractionfields.Fields(key) {
			if spec.claudeHints[field.Name] == "" {
				t.Errorf("%s.%s has no Claude hint", key, field.Name)
			}
		}
	}
}
