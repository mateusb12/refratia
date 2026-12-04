package classification

import (
	"strings"
	"testing"

	"refratia/backend/src/shared/examtype"
)

func TestParseClassificationsNormalizesContractKeys(
	t *testing.T,
) {
	classifications, err :=
		ParseClassifications(
			[]string{
				`[{"sha256":"abc","examType":"pentacam_corneal_tomography","eye":"od"}]`,
			},
		)

	if err != nil {
		t.Fatalf(
			"unexpected classification error: %v",
			err,
		)
	}

	classification :=
		classifications["abc"]

	if classification.ExamType != "pentacam_corneal_tomography" ||
		classification.Eye != "OD" {
		t.Fatalf(
			"classification was not normalized: %+v",
			classification,
		)
	}
}

func TestParseClassificationsAcceptsRefractometry(
	t *testing.T,
) {
	classifications, err := ParseClassifications([]string{
		`[{"sha256":"auto-file","examType":"refractometry","eye":"AO"}]`,
	})

	if err != nil {
		t.Fatalf("unexpected refractometry classification error: %v", err)
	}

	classification := classifications["auto-file"]
	if classification.ExamType != "refractometry" || classification.Eye != "AO" {
		t.Fatalf("refractometry classification was not normalized: %+v", classification)
	}
}

func TestParseClassificationsForcesSpecularMicroscopyToAO(t *testing.T) {
	classifications, err := ParseClassifications([]string{
		`[{"sha256":"micro-file","examType":"specular_microscopy","eye":"OD"}]`,
	})

	if err != nil {
		t.Fatalf("unexpected microscopy classification error: %v", err)
	}

	classification := classifications["micro-file"]
	if classification.ExamType != "specular_microscopy" || classification.Eye != "AO" {
		t.Fatalf("specular microscopy was not forced to AO: %+v", classification)
	}
}

func TestParseClassificationsRejectsUnknownExamType(
	t *testing.T,
) {
	_, err :=
		ParseClassifications(
			[]string{
				`[{"sha256":"abc","examType":"BATATA","eye":"OD"}]`,
			},
		)

	if err == nil {
		t.Fatal(
			"expected unknown examType to be rejected",
		)
	}
}

func TestParseClassificationsRejectsUnknownEye(
	t *testing.T,
) {
	_, err :=
		ParseClassifications(
			[]string{
				`[{"sha256":"abc","examType":"pentacam_corneal_tomography","eye":"XYZ"}]`,
			},
		)

	if err == nil {
		t.Fatal(
			"expected unknown eye to be rejected",
		)
	}
}

func TestCanonicalExamFilename(
	t *testing.T,
) {
	name :=
		CanonicalExamFilename(
			"Daniela Nogueira",
			"PENTACAM",
			"OD",
			"pdf",
			"0123456789abcdef",
		)

	if !strings.HasPrefix(
		name,
		"PENTACAM__OD__DANIELA_NOGUEIRA__",
	) ||
		!strings.HasSuffix(
			name,
			".pdf",
		) {
		t.Fatalf(
			"unexpected canonical filename: %s",
			name,
		)
	}
}

func TestClassificationFromNewFilenameFormat(t *testing.T) {
	tests := []struct {
		name, examType, eye string
	}{
		{"PENTACAM OD MARIA GORETE.pdf", "pentacam_corneal_tomography", "OD"},
		{"PENTACAM OE MARIA GORETE.pdf", "pentacam_corneal_tomography", "OS"},
		{"BIOMETRIA AO MARIA GORETE.pdf", "iol_calculation", "AO"},
		{"AUTO AO MARIA GORETE.pdf", "refractometry", "AO"},
		{"MICROSCOPIA AO MARIA GORETE.jpeg", "specular_microscopy", "AO"},
	}

	for _, test := range tests {
		examType, eye, ok := examtype.FromFilename(test.name)
		if !ok || examType != test.examType || eye != test.eye {
			t.Fatalf("%q classified as %q/%q/%v", test.name, examType, eye, ok)
		}
	}
}

func TestClassificationFromFlexibleFilenameFormat(t *testing.T) {
	tests := []struct {
		name, examType, eye string
	}{
		{"PENTACAM CRESO AVERSA OD .pdf", "pentacam_corneal_tomography", "OD"},
		{"PENTACAM CRESO AVERSA OS .pdf", "pentacam_corneal_tomography", "OS"},
		{"BIOMETRIA SKRT AO.pdf", "iol_calculation", "AO"},
		{"BIO SRK-T AO.pdf", "iol_calculation", "AO"},
		{"MICROSCOPIA ESPECULAR.jpeg", "specular_microscopy", "AO"},
	}

	for _, test := range tests {
		examType, eye, ok := examtype.FromFilename(test.name)
		if !ok || examType != test.examType || eye != test.eye {
			t.Fatalf("%q classified as %q/%q/%v", test.name, examType, eye, ok)
		}
	}
}

func TestClassifyTextByDeviceTitle(t *testing.T) {
	cases := map[string]string{
		"OCULUS - PENTACAM Geral":           "pentacam_corneal_tomography",
		"EyeSuite IOL, V4.12.0":             "iol_calculation",
		"Calculation ID (CID): 12":          "iol_calculation",
		"@@TP-15 simK 3mm":                  "corneal_topography_other",
		"PRK-6808 [REF] <R> SPH CYL AX":     "refractometry",
		"nothing recognisable here at all":  "",
		"PENTACAM and EyeSuite on one page": "",
	}
	for text, want := range cases {
		if got := ClassifyText(text); got != want {
			t.Errorf("ClassifyText(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestCanonicalExamFilenameIsUniquePerFileAndReparses(t *testing.T) {
	a := CanonicalExamFilename("Ana", "fundus_retinography", "OD", "jpeg", "aaaaaaaa11")
	b := CanonicalExamFilename("Ana", "fundus_retinography", "OD", "jpeg", "bbbbbbbb22")
	if a == b {
		t.Fatal("same exam+eye with different content must not share a draft key")
	}
	if !strings.HasPrefix(CanonicalExamFilename("Ana", "refractometry", "AO", "jpeg", "cc"), "AUTO__AO__ANA__") {
		t.Fatal("refractometry must be labelled AUTO")
	}
	if exam, eye, ok := examtype.FromFilename(a); !ok || exam != "fundus_retinography" || eye != "OD" {
		t.Fatalf("canonical name must reparse, got %q %q %v", exam, eye, ok)
	}
}

func TestOutOfProtocolTypesAreInTheVocabulary(t *testing.T) {
	for name, want := range map[string]string{
		"CORNEA__OD__X__20260101_000000.jpeg": "anterior_segment_photo",
		"ANTSEG OD EXAMPLE.jpeg":              "anterior_segment_photo",
		"EXAMPLE TOPO OD.pdf":                 "corneal_topography_other",
	} {
		got, _, ok := examtype.FromFilename(name)
		if !ok || got != want {
			t.Errorf("%q => %q,%v want %q", name, got, ok, want)
		}
	}
	for key, label := range map[string]string{"anterior_segment_photo": "ANTSEG", "corneal_topography_other": "TOPO"} {
		if got := CanonicalExamFilename("Ana", key, "OD", "jpeg", ""); !strings.HasPrefix(got, label+"__OD__") {
			t.Errorf("CanonicalExamFilename(%q)=%q, want label %s", key, got, label)
		}
		parsed, err := ParseClassifications([]string{`[{"sha256":"s","examType":"` + label + `","eye":"OD"}]`})
		if err != nil || parsed["s"].ExamType != key {
			t.Errorf("ParseClassifications(%q)=%+v,%v", label, parsed, err)
		}
	}
}

func TestTopographyEyeFromColumnHeaders(t *testing.T) {
	two := "#4380 - 9/18/2026 4:40:46 PM   #4381 - 9/18/2026 4:43:01 PM"
	one := "#4380 - 9/18/2026 4:40:46 PM"
	if TopographyEye(two) != "AO" {
		t.Fatal("two exam columns hold both eyes")
	}
	if TopographyEye(one) != "" {
		t.Fatal("a single column does not say which eye it is")
	}
}
