package intake

import (
	"fmt"
	"slices"
	"strings"

	"refratia/backend/src/features/examParsers/pentacam"
	"refratia/backend/src/shared/examdate"
	"refratia/backend/src/shared/examtype"
)

// examSpec is what the intake pipeline knows about one exam type beyond its
// fields (those are field_spec.json, read through extractionfields).
type examSpec struct {
	// eyeGaps lists what one eye of the exam still lacks for the protocol;
	// none means the eye is complete.
	eyeGaps func(exam map[string]any, eye string) []string
	// fileEyes are the eyes a file declared as eye must complete to be
	// checkpointed; nil when its result can't be told apart from the other
	// eye's, so it never is.
	fileEyes func(eye string) []string
	// wholeExam: the writer replaces the whole exam, so the batch keeps only
	// the last file of the type. The others write one eye at a time.
	wholeExam bool
	// dateOrder is the day/month order of the device's printed slash dates:
	// only the Pentacam prints MM/DD/YYYY; EyeSuite, NIDEK and the BR
	// refractometers print DD/MM/YYYY.
	dateOrder string
	// claudeHints tells Claude Vision where each spec field is printed; only
	// exams with hints are offered to Claude.
	claudeHints map[string]string
}

var examSpecs = map[string]examSpec{
	examtype.Pentacam:       {eyeGaps: pentacamEyeGaps, fileEyes: singleEye, dateOrder: pentacam.DateOrder, claudeHints: pentacamClaudeHints()},
	examtype.IOLCalculation: {eyeGaps: iolEyeGaps, fileEyes: bothEyes, wholeExam: true, dateOrder: examdate.DMY, claudeHints: iolClaudeHints},
	examtype.Specular:       {eyeGaps: specularEyeGaps, fileEyes: declaredEyes, wholeExam: true, dateOrder: examdate.DMY, claudeHints: specularClaudeHints},
	examtype.Refractometry:  {eyeGaps: refractometryEyeGaps, dateOrder: examdate.DMY, claudeHints: refractometryClaudeHints},
	examtype.Retinography:   {eyeGaps: retinaEyeGaps, fileEyes: singleEye},
}

func singleEye(eye string) []string {
	if eye == "OD" || eye == "OS" {
		return []string{eye}
	}
	return nil
}

func bothEyes(string) []string { return []string{"OD", "OS"} }

func declaredEyes(eye string) []string {
	if eye == "AO" {
		return bothEyes(eye)
	}
	return singleEye(eye)
}

func examOf(analysis map[string]any, key string) map[string]any {
	exams, _ := analysis["exams"].(map[string]any)
	exam, _ := exams[key].(map[string]any)
	return exam
}

func eyeOf(exam map[string]any, eye string) map[string]any {
	eyes, _ := exam["eyes"].(map[string]any)
	payload, _ := eyes[eye].(map[string]any)
	return payload
}

// eyesComplete reports whether the exam key of analysis exists and every one
// of eyes (at least one) is complete.
func eyesComplete(analysis map[string]any, key string, eyes []string) bool {
	exam := examOf(analysis, key)
	if exam == nil || len(eyes) == 0 {
		return false
	}
	for _, eye := range eyes {
		if len(examSpecs[key].eyeGaps(exam, eye)) > 0 {
			return false
		}
	}
	return true
}

func missingNumbers(eye map[string]any, prefix string, paths [][]string) []string {
	gaps := []string{}
	for _, path := range paths {
		if !hasNumberAtAnyPath(eye, path) {
			gaps = append(gaps, prefix+strings.Join(path, "."))
		}
	}
	return gaps
}

var pentacamRequiredNumericPaths = [][]string{
	{"anterior_cornea", "k1_d"},
	{"anterior_cornea", "k2_d"},
	{"anterior_cornea", "km_d"},
	{"anterior_cornea", "astigmatism_d"},
	{"pachymetry", "thinnest_um"},
	{"belin_ambrosio", "d"},
	{"belin_ambrosio", "art_max"},
	{"topometric_indices_8mm", "isv"},
	{"topometric_indices_8mm", "iva"},
	{"topometric_indices_8mm", "iha"},
	{"topometric_indices_8mm", "ihd"},
	{"topometric_indices_8mm", "ki"},
	{"topometric_indices_8mm", "cki"},
	{"corneal_rings", "zernike", "5mm", "z31_coma"},
	{"anterior_segment", "internal_anterior_chamber_depth_mm"},
	{"cataract_preop", "total_corneal_z40_6mm_um"},
}

func pentacamEyeGaps(exam map[string]any, eye string) []string {
	payload := eyeOf(exam, eye)
	if payload == nil {
		return []string{"pentacam." + eye}
	}
	gaps := missingNumbers(payload, "pentacam."+eye+".", pentacamRequiredNumericPaths)
	topometric, _ := payload["topometric_indices_8mm"].(map[string]any)
	if topometric == nil || topometric["tkc"] == nil || strings.TrimSpace(fmt.Sprint(topometric["tkc"])) == "" {
		gaps = append(gaps, pentacamTKCGap(eye))
	}
	return gaps
}

func pentacamTKCGap(eye string) string { return "pentacam." + eye + ".topometric_indices_8mm.tkc" }

// pentacamLocalGaps lists the gaps of the Pentacam eyes the batch extracted.
func pentacamLocalGaps(analysis map[string]any) []string {
	exam := examOf(analysis, examtype.Pentacam)
	gaps := []string{}
	for _, eye := range presentEyes(exam) {
		gaps = append(gaps, pentacamEyeGaps(exam, eye)...)
	}
	return gaps
}

func presentEyes(exam map[string]any) []string {
	eyes := []string{}
	for _, eye := range []string{"OD", "OS"} {
		if eyeOf(exam, eye) != nil {
			eyes = append(eyes, eye)
		}
	}
	return eyes
}

var iolRequiredNumericPaths = [][]string{
	{"axial_length_mm"},
	{"keratometry", "k1_d"},
	{"keratometry", "k2_d"},
	{"keratometry", "mean_k_d"},
	{"keratometry", "astigmatism_d"},
	{"keratometry", "astigmatism_axis_deg"},
	{"lens_thickness_mm"},
	{"white_to_white_mm"},
	{"target_refraction_d"},
}

func iolEyeGaps(exam map[string]any, eye string) []string {
	payload := eyeOf(exam, eye)
	gaps := missingNumbers(payload, "", iolRequiredNumericPaths)
	if !hasNumberAtAnyPath(payload, []string{"anterior_chamber_depth_mm"}, []string{"aqueous_depth_mm"}) {
		gaps = append(gaps, "anterior_chamber_depth_mm")
	}
	return gaps
}

// iolNeedsRepair: an EyeSuite eye lacks a biometry value (OpenAI repair).
func iolNeedsRepair(exam map[string]any) bool {
	return len(iolEyeGaps(exam, "OD")) > 0 || len(iolEyeGaps(exam, "OS")) > 0
}

func refractometryEyeGaps(exam map[string]any, eye string) []string {
	payload := eyeOf(exam, eye)
	if payload == nil {
		return []string{eye}
	}
	return missingNumbers(payload, "", [][]string{{"sphere_d"}, {"cylinder_d"}, {"axis_deg"}})
}

func specularEyeGaps(exam map[string]any, eye string) []string {
	if density, ok := eyeOf(exam, eye)["cell_density_cells_per_mm2"].(float64); ok && density > 0 {
		return nil
	}
	return []string{"specular_microscopy.eyes." + eye + ".cell_density_cells_per_mm2"}
}

// retinaEyeGaps: the photo of eye was read in a Retina-mode exam, with the
// exam's patient id and its timestamp.
func retinaEyeGaps(exam map[string]any, eye string) []string {
	id, _ := exam["id"].(string)
	mode, _ := exam["device_or_mode"].(string)
	payload := eyeOf(exam, eye)
	patientID, _ := payload["patient_id"].(string)
	payloadEye, _ := payload["eye"].(string)
	examDateTime, _ := payload["exam_datetime"].(string)
	if payload == nil || strings.TrimSpace(id) == "" || !strings.EqualFold(strings.TrimSpace(mode), "Retina") ||
		!strings.EqualFold(strings.TrimSpace(patientID), strings.TrimSpace(id)) || !strings.EqualFold(strings.TrimSpace(payloadEye), eye) ||
		strings.TrimSpace(examDateTime) == "" {
		return []string{"fundus_retinography.eyes." + eye}
	}
	return nil
}

// specularDeclaredEyes: the eyes the batch's specular files declare.
func specularDeclaredEyes(files []UploadedFile) []string {
	declared := map[string]bool{}
	for _, file := range files {
		for _, eye := range specularMicroscopyFileExpectedEyes(file) {
			declared[eye] = true
		}
	}
	return slices.DeleteFunc([]string{"OD", "OS"}, func(eye string) bool { return !declared[eye] })
}

// specularMicroscopyFileExpectedEyes: the eyes a specular file declares (both
// when it declares none, so half the exam is never silently complete); nil
// for another exam type.
func specularMicroscopyFileExpectedEyes(file UploadedFile) []string {
	examType, eye := file.Metadata.ExamType, file.Metadata.Eye
	if examType != examtype.Specular {
		return nil
	}
	if eye == "OD" || eye == "OS" {
		return []string{eye}
	}
	return []string{"OD", "OS"}
}

func specularMicroscopyLocalGaps(analysis map[string]any, files []UploadedFile) []string {
	exam := examOf(analysis, examtype.Specular)
	gaps := []string{}
	for _, eye := range specularDeclaredEyes(files) {
		gaps = append(gaps, specularEyeGaps(exam, eye)...)
	}
	return gaps
}

func specularMicroscopyFileNeedsFallback(analysis map[string]any, file UploadedFile) bool {
	expected := specularMicroscopyFileExpectedEyes(file)
	return len(expected) > 0 && !eyesComplete(analysis, examtype.Specular, expected)
}

// localResolvedExamKeys lists the exams the local extraction completed: both
// eyes, except the Pentacam (the eyes it extracted) and specular microscopy
// (the eyes its files declare, both when none does).
func localResolvedExamKeys(analysis map[string]any, files []UploadedFile) map[string]bool {
	resolved := map[string]bool{}
	for key := range examSpecs {
		eyes := []string{"OD", "OS"}
		switch key {
		case examtype.Pentacam:
			eyes = presentEyes(examOf(analysis, key))
		case examtype.Specular:
			if declared := specularDeclaredEyes(files); len(declared) > 0 {
				eyes = declared
			}
		}
		if eyesComplete(analysis, key, eyes) {
			resolved[key] = true
		}
	}
	return resolved
}

func localPatientIdentityComplete(analysis map[string]any) bool {
	patient, _ := analysis["patient"].(map[string]any)
	name, _ := patient["full_name"].(string)
	birth, _ := patient["birth_date"].(string)
	return strings.TrimSpace(name) != "" && strings.TrimSpace(birth) != ""
}

func hasNumberAtAnyPath(root map[string]any, paths ...[]string) bool {
	for _, path := range paths {
		var value any = root
		for _, key := range path {
			object, ok := value.(map[string]any)
			if !ok {
				value = nil
				break
			}
			value = object[key]
		}
		if _, ok := value.(float64); ok {
			return true
		}
	}
	return false
}
