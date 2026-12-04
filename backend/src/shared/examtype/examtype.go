// Package examtype is the single exam-type vocabulary. Internally the
// pipeline speaks contract keys only; filename labels are parsed and printed
// here, at the edges.
//
// frontend/src/shared/contracts/exam-types.json mirrors All; TestFrontendCatalogMatches
// fails when they drift.
package examtype

import "strings"

type Protocol string

const (
	Official      Protocol = "official"
	OutOfProtocol Protocol = "out_of_protocol"
)

type ExamType struct {
	Key             string   `json:"key"`
	Label           string   `json:"label"`
	ShortLabel      string   `json:"shortLabel"`
	Protocol        Protocol `json:"protocol"`
	FilenameLabel   string   `json:"filenameLabel"`
	FilenameAliases []string `json:"filenameAliases"`
	ForcedEye       string   `json:"forcedEye,omitempty"`
}

const (
	Pentacam        = "pentacam_corneal_tomography"
	IOLCalculation  = "iol_calculation"
	Refractometry   = "refractometry"
	Specular        = "specular_microscopy"
	Retinography    = "fundus_retinography"
	OCT             = "oct_retina"
	AnteriorSegment = "anterior_segment_photo"
	TopographyOther = "corneal_topography_other"
)

var All = []ExamType{
	{Key: Pentacam, Label: "Tomografia corneana Pentacam", ShortLabel: "Pentacam", Protocol: Official, FilenameLabel: "PENTACAM", FilenameAliases: []string{"PENTACAM"}},
	{Key: IOLCalculation, Label: "Cálculo de lente intraocular", ShortLabel: "Biometria / EyeSuite", Protocol: Official, FilenameLabel: "EYESUITE", FilenameAliases: []string{"EYESUITE", "BIOMETRIA", "BIO"}},
	{Key: Refractometry, Label: "Refratometria", ShortLabel: "Auto-refrator / refratometria", Protocol: Official, FilenameLabel: "AUTO", FilenameAliases: []string{"AUTO"}},
	{Key: Specular, Label: "Microscopia especular", ShortLabel: "Microscopia especular", Protocol: Official, FilenameLabel: "MICROSCOPIA_ESPECULAR", FilenameAliases: []string{"MICROSCOPIA_ESPECULAR", "MICROSCOPIA ESPECULAR", "MICROSCOPIA"}, ForcedEye: "AO"},
	{Key: Retinography, Label: "Retinografia de fundo de olho", ShortLabel: "Retinografia", Protocol: Official, FilenameLabel: "RETINA", FilenameAliases: []string{"RETINA"}},
	{Key: OCT, Label: "OCT de retina", ShortLabel: "OCT de retina", Protocol: Official, FilenameLabel: "OCT", FilenameAliases: []string{"OCT"}},
	{Key: AnteriorSegment, Label: "Foto de segmento anterior", ShortLabel: "Segmento anterior", Protocol: OutOfProtocol, FilenameLabel: "ANTSEG", FilenameAliases: []string{"ANTSEG", "CORNEA"}},
	{Key: TopographyOther, Label: "Topografia corneana (outro aparelho)", ShortLabel: "Topografia", Protocol: OutOfProtocol, FilenameLabel: "TOPO", FilenameAliases: []string{"TOPO", "TOPOGRAFIA"}},
}

// Lookup returns the exam type of a contract key.
func Lookup(key string) (ExamType, bool) {
	key = strings.TrimSpace(key)
	for _, exam := range All {
		if exam.Key == key {
			return exam, true
		}
	}
	return ExamType{}, false
}

// FromFilenameLabel resolves a filename label (PENTACAM, BIO, MICROSCOPIA ESPECULAR…).
func FromFilenameLabel(label string) (ExamType, bool) {
	label = strings.ToUpper(strings.TrimSpace(label))
	for _, exam := range All {
		for _, alias := range exam.FilenameAliases {
			if alias == label {
				return exam, true
			}
		}
	}
	return ExamType{}, false
}

// Resolve accepts a contract key or a filename label and returns the exam
// type. It is for edges that receive either (stored checkpoints, form fields).
func Resolve(value string) (ExamType, bool) {
	if exam, ok := Lookup(value); ok {
		return exam, true
	}
	return FromFilenameLabel(value)
}

func IsOfficial(key string) bool {
	exam, ok := Lookup(key)
	return ok && exam.Protocol == Official
}

// NormalizeEye maps an eye label to OD, OS or AO (OE is the Portuguese OS).
func NormalizeEye(value string) (string, bool) {
	eye := strings.ToUpper(strings.TrimSpace(value))
	if eye == "OE" {
		eye = "OS"
	}
	return eye, eye == "OD" || eye == "OS" || eye == "AO"
}

// DocumentEyes expands a document eye into the eyes it holds: AO documents
// are binocular.
func DocumentEyes(value string) []string {
	eye, _ := NormalizeEye(value)
	if eye == "AO" {
		return []string{"OD", "OS"}
	}
	return []string{eye}
}
