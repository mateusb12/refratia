package main

import (
	"testing"

	"refratia/backend/src/features/fileIdentification/extractionfields"
	"refratia/backend/src/shared/examtype"
)

func TestCompareAndAge(t *testing.T) {
	dp := 1
	sp := extractionfields.FieldSpec{DecimalsPrinted: &dp}
	if !compareField(FieldValue{Value: 43.2}, sp, 43.24) || compareField(FieldValue{Value: 43.2}, sp, 43.3) {
		t.Fatal("numeric rounding compare")
	}
	if !compareField(FieldValue{Value: 0.097}, extractionfields.FieldSpec{DecimalsPrinted: func() *int { d := 3; return &d }()}, "0.097 µm @ 151°") {
		t.Fatal("coma string")
	}
	if !compareField(FieldValue{Value: "Autorrefração"}, extractionfields.FieldSpec{}, "autorrefracao") {
		t.Fatal("accent fold")
	}
	a := map[string]any{"patient": map[string]any{"birth_date": ""}, "age": 0.0}
	if len(ageViolations(a)) == 0 {
		t.Fatal("age 0 must be flagged")
	}
}

func TestNameAndDuplicates(t *testing.T) {
	if ok, _ := nameCmp("AVERSA MARTINELLI CRESO", "Creso Aversa Martinelli"); !ok {
		t.Fatal("token multiset compare")
	}
	if ok, _ := nameCmp("DANIELA JNOGUEIRA ROCHA", "Daniela Nogueira Rocha"); ok {
		t.Fatal("typo must not match")
	}
	if structural([]string{"object size changed: x 1 -> 2"}) || !structural([]string{"object added: y"}) {
		t.Fatal("duplicate definition")
	}
}

func TestNotEvaluable(t *testing.T) {
	ps := []*PatientRun{{Slug: "x", Fields: []FieldRes{{ExamType: "e", Field: "f", Outcome: "missing"}, {ExamType: "e", Field: "g", Outcome: "missing", PathSeen: true}}}}
	markContractMismatch(ps)
	if ps[0].Fields[0].Outcome != "contract_mismatch" || ps[0].Fields[1].Outcome != "missing" {
		t.Fatal("contract_mismatch only when the path is absent everywhere")
	}
	g := &GT{}
	g.Expected.Count = 2
	sn := &Snaps{Pre: &Snap{}, Post1: &Snap{Objects: map[string]int64{}}, Post2: &Snap{}, Post3: &Snap{}, CS1: 200, CS2: 200, CS3: 200}
	cks, _ := evalPersistence(g, sn)
	byName := map[string]Check{}
	for _, c := range cks {
		byName[c.Name] = c
	}
	// No exam rows: the count check fails, and the checks that inspect rows
	// are not evaluable rather than vacuously passing.
	if c := byName["exam_row_count"]; c.OK || c.NE {
		t.Fatalf("exam_row_count with 0 of 2 rows: %+v", c)
	}
	for _, name := range []string{"exam_rows_match_expected", "exam_patient_id_matches_patient", "case_id_consistent", "exam_objects_exist_with_size"} {
		if c, ok := byName[name]; !ok || !c.NE || c.OK {
			t.Errorf("%s must be not evaluable with no rows: %+v", name, c)
		}
	}
}

func TestContractMismatchCountsInDenominator(t *testing.T) {
	p := &PatientRun{Fields: []FieldRes{{Outcome: "pass"}, {Outcome: "contract_mismatch"}, {Outcome: "not_in_app"}}}
	acc, _, na, _ := perPatient(p)
	if acc.total != 2 || acc.pass != 1 || na != 1 {
		t.Fatalf("got %+v na=%d", acc, na)
	}
}

func TestPlaceholderWhereNullIsIncorrect(t *testing.T) {
	if isEmpty("—") || isEmpty("-") || isEmpty("–") || !isEmpty(" ") {
		t.Fatal("dash placeholders must count as app values")
	}
}

func TestOutOfProtocolFieldsAreOptional(t *testing.T) {
	g := &GT{Files: []GTFile{
		{ExamType: examtype.AnteriorSegment, Fields: map[string]map[string]FieldValue{"OD": {"x": {Value: 1, Verification: "agent_visual", ProtocolRole: "decisive"}}}},
		{ExamType: examtype.Pentacam, Fields: map[string]map[string]FieldValue{"OD": {"x": {Value: 1, Verification: "agent_visual", ProtocolRole: "decisive"}}}},
	}}
	spec := &extractionfields.Spec{}
	res := scorePatient("p", g, spec, nil, nil)
	for _, r := range res {
		if want := r.ExamType == examtype.Pentacam; r.Required() != want {
			t.Fatalf("%s: required=%v, want %v (role %s)", r.ExamType, r.Required(), want, r.Role)
		}
	}
}

// A typed (numeric) axis is compared by value, like its printed form.
func TestTypedComaAxisIsCompared(t *testing.T) {
	d := 0
	spec := extractionfields.FieldSpec{Kind: "int", DecimalsPrinted: &d}
	for got, want := range map[any]bool{207.0: true, "207°": true, 208.0: false, nil: false} {
		if compareField(FieldValue{Value: 207.0}, spec, got) != want {
			t.Errorf("axis 207 vs %v: want match=%v", got, want)
		}
	}
}
