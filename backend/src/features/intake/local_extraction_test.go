package intake

import (
	"testing"
)

func syntheticCompleteIOL(baseValue float64, source string) map[string]any {
	eye := func(eyeValue float64) map[string]any {
		return map[string]any{
			"axial_length_mm": eyeValue,
			"keratometry": map[string]any{
				"k1_d":                 eyeValue + 1,
				"k2_d":                 eyeValue + 2,
				"mean_k_d":             eyeValue + 3,
				"astigmatism_d":        eyeValue + 4,
				"astigmatism_axis_deg": eyeValue + 5,
			},
			"anterior_chamber_depth_mm": eyeValue + 6,
			"lens_thickness_mm":         eyeValue + 7,
			"white_to_white_mm":         eyeValue + 8,
			"target_refraction_d":       eyeValue + 9,
		}
	}

	return map[string]any{
		"source": []any{source},
		"eyes": map[string]any{
			"OD": eye(baseValue),
			"OS": eye(baseValue + 20),
		},
	}
}

func TestLocalIOLCannotBeOverwrittenByFallback(t *testing.T) {
	local := map[string]any{
		"exams": map[string]any{
			"iol_calculation": syntheticCompleteIOL(10, "bio.pdf"),
		},
	}

	fallback := map[string]any{
		"patient": map[string]any{
			"full_name":  "Paciente Sintético",
			"birth_date": "2000-01-01",
		},
		"exams": map[string]any{
			"iol_calculation": syntheticCompleteIOL(99, "bio.pdf"),
		},
	}

	resolved := localResolvedExamKeys(local, nil)
	if !resolved["iol_calculation"] {
		t.Fatal("IOL local completo não foi marcado como resolvido")
	}

	stripLocallyResolvedExams(fallback, resolved)
	mergeMissingValues(local, fallback)

	exams := local["exams"].(map[string]any)
	iol := exams["iol_calculation"].(map[string]any)
	od := iol["eyes"].(map[string]any)["OD"].(map[string]any)

	if got := od["axial_length_mm"]; got != float64(10) {
		t.Fatalf("fallback sobrescreveu valor local: got=%v", got)
	}

	patient := local["patient"].(map[string]any)
	if patient["full_name"] != "Paciente Sintético" {
		t.Fatal("fallback não preencheu gap de identidade")
	}
}

func TestCompleteLocalExtractionHasZeroGaps(t *testing.T) {
	analysis := map[string]any{
		"patient": map[string]any{
			"full_name":  "Paciente Sintético",
			"birth_date": "2000-01-01",
		},
		"verificacao_identidade": []any{
			map[string]any{
				"status": "ok",
				"source": "bio.pdf",
			},
		},
		"exams": map[string]any{
			"iol_calculation": syntheticCompleteIOL(10, "bio.pdf"),
		},
	}

	files := []UploadedFile{
		{Metadata: FileMetadata{Filename: "bio.pdf"}},
	}

	if gaps := collectLocalGaps(analysis, files); len(gaps) != 0 {
		t.Fatalf("esperava zero gaps; recebeu %v", gaps)
	}
}

func TestCompleteLocalSpecularMicroscopyIsResolved(t *testing.T) {
	analysis := map[string]any{
		"exams": map[string]any{
			"specular_microscopy": map[string]any{
				"eyes": map[string]any{
					"OD": map[string]any{"cell_density_cells_per_mm2": 2403.0},
					"OS": map[string]any{"cell_density_cells_per_mm2": 2184.0},
				},
			},
		},
	}
	if !localResolvedExamKeys(analysis, nil)["specular_microscopy"] {
		t.Fatal("microscopia especular completa não foi marcada como resolvida")
	}
}

// Retinography is resolved locally only with OD and OS read for the same patient.
func TestRetinographyLocalResolution(t *testing.T) {
	eye := func(eye, patient, datetime string) map[string]any {
		return map[string]any{"patient_id": patient, "eye": eye, "exam_datetime": datetime, "mode": "Retina"}
	}
	od := eye("OD", "PACIENTE TESTE", "2026-08-28 16:37:10")
	for name, tc := range map[string]struct {
		eyes map[string]any
		want bool
	}{
		"OD+OS":             {map[string]any{"OD": od, "OS": eye("OS", "PACIENTE TESTE", "2026-08-28 16:37:38")}, true},
		"OD only":           {map[string]any{"OD": od}, false},
		"identity diverges": {map[string]any{"OD": od, "OS": eye("OS", "OUTRO PACIENTE", "2026-08-28 16:37:38")}, false},
	} {
		analysis := map[string]any{"exams": map[string]any{"fundus_retinography": map[string]any{
			"id": "PACIENTE TESTE", "device_or_mode": "Retina", "eyes": tc.eyes,
		}}}
		if got := localResolvedExamKeys(analysis, nil)["fundus_retinography"]; got != tc.want {
			t.Errorf("%s: resolved = %v, want %v", name, got, tc.want)
		}
	}
}

func TestSpecularMicroscopyAOPartialProducesODGap(
	t *testing.T,
) {
	analysis := map[string]any{
		"exams": map[string]any{
			"specular_microscopy": map[string]any{
				"eyes": map[string]any{
					"OS": map[string]any{
						"cell_density_cells_per_mm2": 3366.0,
					},
				},
			},
		},
	}

	files := []UploadedFile{
		{
			Metadata: FileMetadata{
				Filename: "micro.jpg",
				ExamType: "specular_microscopy",
				Eye:      "AO",
			},
		},
	}

	gaps :=
		specularMicroscopyLocalGaps(analysis, files)

	expected :=
		"specular_microscopy.eyes.OD.cell_density_cells_per_mm2"

	if len(gaps) != 1 ||
		gaps[0] != expected {
		t.Fatalf("esperava somente gap OD; recebeu %#v", gaps)
	}

	if localResolvedExamKeys(analysis, files)["specular_microscopy"] {
		t.Fatal("AO com somente OS não pode estar resolvido")
	}
}

func TestSpecularMicroscopyAOCompleteHasNoGaps(
	t *testing.T,
) {
	analysis := map[string]any{
		"exams": map[string]any{
			"specular_microscopy": map[string]any{
				"eyes": map[string]any{
					"OD": map[string]any{
						"cell_density_cells_per_mm2": 3312.0,
					},
					"OS": map[string]any{
						"cell_density_cells_per_mm2": 3366.0,
					},
				},
			},
		},
	}

	files := []UploadedFile{
		{
			Metadata: FileMetadata{
				Filename: "micro.jpg",
				ExamType: "specular_microscopy",
				Eye:      "AO",
			},
		},
	}

	if gaps :=
		specularMicroscopyLocalGaps(analysis, files); len(gaps) != 0 {
		t.Fatalf("AO completo não deveria ter gaps: %#v", gaps)
	}

	if !localResolvedExamKeys(analysis, files)["specular_microscopy"] {
		t.Fatal("AO com OD+OS deveria estar resolvido")
	}
}

// A single-eye file is complete with only that eye read.
func TestSpecularMicroscopySingleEyeCanBeComplete(t *testing.T) {
	for _, eye := range []string{"OD", "OS"} {
		analysis := map[string]any{"exams": map[string]any{"specular_microscopy": map[string]any{
			"eyes": map[string]any{eye: map[string]any{"cell_density_cells_per_mm2": 3312.0}},
		}}}
		files := []UploadedFile{{Metadata: FileMetadata{Filename: "micro.jpg", ExamType: "specular_microscopy", Eye: eye}}}
		if gaps := specularMicroscopyLocalGaps(analysis, files); len(gaps) != 0 {
			t.Errorf("%s requested and present has gaps: %v", eye, gaps)
		}
		if !localResolvedExamKeys(analysis, files)["specular_microscopy"] {
			t.Errorf("%s-only not resolved", eye)
		}
	}
}

func TestSpecularMicroscopyPartialFileStaysInFallback(
	t *testing.T,
) {
	filename := "micro.jpg"

	analysis := map[string]any{
		"patient": map[string]any{
			"full_name":  "Paciente Teste",
			"birth_date": "2000-01-01",
		},
		"verificacao_identidade": []any{
			map[string]any{
				"source": filename,
			},
		},
		"exams": map[string]any{
			"specular_microscopy": map[string]any{
				"source": []any{
					filename,
				},
				"eyes": map[string]any{
					"OS": map[string]any{
						"cell_density_cells_per_mm2": 3366.0,
					},
				},
			},
		},
	}

	files := []UploadedFile{
		{
			Metadata: FileMetadata{
				Filename: filename,
				ExamType: "specular_microscopy",
				Eye:      "AO",
			},
		},
	}

	fallback :=
		localFallbackFiles(analysis, files)

	if len(fallback) != 1 {
		t.Fatalf(
			"arquivo AO parcial precisa permanecer no fallback; recebeu %d",
			len(fallback),
		)
	}
}

func TestSpecularFileDeclaredByContractKeyExpectsItsEyes(t *testing.T) {
	declared := UploadedFile{Metadata: FileMetadata{Filename: "micro.jpg", ExamType: "specular_microscopy", Eye: "OD"}}
	if eyes := specularMicroscopyFileExpectedEyes(declared); len(eyes) != 1 || eyes[0] != "OD" {
		t.Fatalf("expected eyes = %v, want [OD]", eyes)
	}
	both := UploadedFile{Metadata: FileMetadata{Filename: "micro.jpg", ExamType: "specular_microscopy", Eye: "AO"}}
	if eyes := specularMicroscopyFileExpectedEyes(both); len(eyes) != 2 {
		t.Fatalf("expected eyes of an AO file = %v, want [OD OS]", eyes)
	}
}
