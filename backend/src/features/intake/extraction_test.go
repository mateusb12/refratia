package intake

import (
	"context"
	"errors"
	"strings"
	"testing"

	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/config"
)

func TestPrepareExtractionFilesRejectsInvalidPDF(t *testing.T) {
	_, errorValue := prepareExtractionFiles(context.Background(), []UploadedFile{{Metadata: FileMetadata{Filename: "exame.pdf", ContentType: "application/pdf"}, Data: []byte("not a pdf")}})
	if errorValue == nil {
		t.Fatal("expected invalid PDF to fail during preprocessing")
	}
}

func TestStoredAnalysisRejectsDifferentFile(t *testing.T) {
	files := []FileMetadata{{Filename: "exame.pdf", SHA256: "hash-correto", Key: caselayout.DraftsPrefix + "intake/exame.pdf"}}
	valid := map[string]any{"source_files": []any{map[string]any{"path": "exame.pdf", "sha256": "hash-correto"}}}
	if errorValue := validateStoredAnalysis(valid, files); errorValue != nil {
		t.Fatalf("expected matching analysis: %v", errorValue)
	}

	tampered := map[string]any{"source_files": []any{map[string]any{"path": "exame.pdf", "sha256": "outro-hash"}}}
	if errorValue := validateStoredAnalysis(tampered, files); errorValue == nil {
		t.Fatal("expected mismatched file to be rejected")
	}
}

func TestIOLRepairFillsMissingMetricsWithoutOverwriting(t *testing.T) {
	analysis := map[string]any{"exams": map[string]any{
		"iol_calculation": map[string]any{
			"source": []any{"bio.pdf"},
			"eyes": map[string]any{
				"OD": map[string]any{"axial_length_mm": 24.6},
				"OS": map[string]any{},
			},
		},
	}}
	if !iolNeedsRepair(analysis["exams"].(map[string]any)["iol_calculation"].(map[string]any)) {
		t.Fatal("expected incomplete IOL payload to need repair")
	}
	mergeIOLRepair(analysis, map[string]any{"eyes": map[string]any{
		"OD": map[string]any{"axial_length_mm": 99.0, "keratometry": map[string]any{"k1_d": 43.68}},
		"OS": map[string]any{"axial_length_mm": 24.74},
	}})
	od := analysis["exams"].(map[string]any)["iol_calculation"].(map[string]any)["eyes"].(map[string]any)["OD"].(map[string]any)
	if od["axial_length_mm"] != 24.6 || od["keratometry"].(map[string]any)["k1_d"] != 43.68 {
		t.Fatal("IOL repair should preserve existing values and fill missing ones")
	}
}

func TestNormalizeExtractionMetadataMovesIdentityVerification(t *testing.T) {
	analysis := map[string]any{
		"exams": map[string]any{
			"pentacam_corneal_tomography": map[string]any{
				"source": []any{"pentacam.pdf"},
			},
			"verificacao_identidade": []any{
				map[string]any{
					"nome":       "PACIENTE TESTE SILVA",
					"nascimento": "03/04/1980",
				},
			},
		},
	}

	normalizeExtractionMetadata(analysis)

	if _, exists := analysis["verificacao_identidade"]; !exists {
		t.Fatal("verificacao_identidade deveria ter sido movida para a raiz")
	}

	exams, ok := analysis["exams"].(map[string]any)
	if !ok {
		t.Fatal("exams deveria continuar sendo um objeto")
	}

	if _, exists := exams["verificacao_identidade"]; exists {
		t.Fatal("verificacao_identidade não pode permanecer dentro de exams")
	}

	if _, exists := exams["pentacam_corneal_tomography"]; !exists {
		t.Fatal("o exame real não pode ser removido pela normalização")
	}
}

func TestDecodeFallbackAnalysisAllowsIdentityOnly(
	t *testing.T,
) {
	fallback, errorValue := decodeFallbackAnalysis(
		`{
			"verificacao_identidade": [
				{
					"source": "microscopia.jpeg",
					"nome_lido": "PACIENTE TESTE"
				}
			]
		}`,
	)

	if errorValue != nil {
		t.Fatalf("fallback apenas de identidade deveria ser válido: %v", errorValue)
	}

	if _, exists := fallback["exams"]; exists {
		t.Fatal("fallback de identidade não deveria inventar exams")
	}

	entries, ok :=
		fallback["verificacao_identidade"].([]any)

	if !ok || len(entries) != 1 {
		t.Fatalf("verificacao_identidade inesperada: %#v", fallback["verificacao_identidade"])
	}
}

func TestDecodeFallbackAnalysisAllowsPartialExamWithoutSource(
	t *testing.T,
) {
	fallback, errorValue := decodeFallbackAnalysis(
		`{
			"exams": {
				"pentacam_corneal_tomography": {
					"eyes": {
						"OD": {
							"pachymetry": {
								"thinnest_um": 529
							}
						}
					}
				}
			}
		}`,
	)

	if errorValue != nil {
		t.Fatalf("exame parcial sem source deveria ser válido no fallback: %v", errorValue)
	}

	exams, ok :=
		fallback["exams"].(map[string]any)

	if !ok {
		t.Fatalf("exams ausente: %#v", fallback)
	}

	if _, exists :=
		exams["pentacam_corneal_tomography"]; !exists {

		t.Fatal("exame parcial foi removido indevidamente")
	}
}

func TestDecodeFallbackAnalysisRejectsUnknownExam(
	t *testing.T,
) {
	_, errorValue := decodeFallbackAnalysis(
		`{
			"exams": {
				"exame_inventado": {
					"foo": "bar"
				}
			}
		}`,
	)

	if errorValue == nil {
		t.Fatal("fallback não pode aceitar tipo de exame desconhecido")
	}
}

func TestIdentityOnlyFallbackDoesNotRemoveLocalExams(
	t *testing.T,
) {
	local := map[string]any{
		"patient": map[string]any{
			"full_name":  "PACIENTE TESTE",
			"birth_date": "1980-01-01",
		},
		"exams": map[string]any{
			"fundus_retinography": map[string]any{
				"source": []any{
					"retina-od.jpeg",
					"retina-os.jpeg",
				},
			},
		},
	}

	fallback, errorValue := decodeFallbackAnalysis(
		`{
			"verificacao_identidade": [
				{
					"source": "microscopia.jpeg",
					"nome_lido": "PACIENTE TESTE"
				}
			]
		}`,
	)

	if errorValue != nil {
		t.Fatal(errorValue)
	}

	mergeFallbackAnalysis(local, fallback)

	exams, ok := local["exams"].(map[string]any)

	if !ok {
		t.Fatalf("exams local desapareceu: %#v", local)
	}

	if _, exists :=
		exams["fundus_retinography"]; !exists {

		t.Fatal("fallback parcial removeu exame local")
	}
}

// Whatever datetime alias the model used becomes exam_datetime; eye, mode,
// exam id and device default from the payload.
func TestNormalizeRetinographyCanonical(t *testing.T) {
	for _, alias := range []string{"acquisition_datetime", "date_time"} {
		eyes := map[string]any{
			"OD": map[string]any{"patient_id": "PACIENTE TESTE", alias: "2026-07-30 12:08:22"},
			"OS": map[string]any{"patient_id": "PACIENTE TESTE", alias: "2026-07-30 12:10:09", "mode": "Retina"},
		}
		exam := map[string]any{"eyes": eyes}
		normalizeRetinographyCanonical(map[string]any{"exams": map[string]any{"fundus_retinography": exam}})

		od, os := eyes["OD"].(map[string]any), eyes["OS"].(map[string]any)
		if od["eye"] != "OD" || os["eye"] != "OS" || od["mode"] != "Retina" || os["mode"] != "Retina" {
			t.Errorf("%s: eyes not canonical: %v %v", alias, od, os)
		}
		if od["exam_datetime"] != "2026-07-30 12:08:22" || os["exam_datetime"] != "2026-07-30 12:10:09" {
			t.Errorf("%s: exam_datetime not canonical: %v %v", alias, od, os)
		}
		if exam["id"] != "PACIENTE TESTE" || exam["device_or_mode"] != "Retina" {
			t.Errorf("%s: exam id/device not promoted: %v", alias, exam)
		}
	}
}

// Without an OpenAI key the fallback fails before any PDF is prepared: local
// results are kept with the reason in fallback_warning; none is an error.
func TestFallbackWithoutKey(t *testing.T) {
	files := []UploadedFile{{Metadata: FileMetadata{Filename: "exame.pdf", ContentType: "application/pdf"}, Data: []byte("not a pdf")}}
	if err := applyOpenAIFallback(context.Background(), config.OpenAI{}, map[string]any{"exams": map[string]any{}}, files); !errors.Is(err, errOpenAIKeyMissing) {
		t.Fatalf("no local results: %v, want the missing key (a PDF was prepared?)", err)
	}
	analysis := completeRetinaAnalysis()
	if err := applyOpenAIFallback(context.Background(), config.OpenAI{}, analysis, files); err != nil {
		t.Fatal(err)
	}
	warning, _ := analysis["extraction_notes"].(map[string]any)["fallback_warning"].(string)
	if !strings.Contains(warning, "OPENAI_API_KEY") {
		t.Fatalf("fallback_warning %q", warning)
	}
}
