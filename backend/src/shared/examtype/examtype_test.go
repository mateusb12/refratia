package examtype

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestFrontendCatalogMatches(t *testing.T) {
	raw, err := os.ReadFile("../../../../frontend/src/shared/contracts/exam-types.json")
	if err != nil {
		t.Fatal(err)
	}
	var frontend, want []any
	if err := json.Unmarshal(raw, &frontend); err != nil {
		t.Fatal(err)
	}
	goJSON, _ := json.Marshal(All)
	_ = json.Unmarshal(goJSON, &want)
	if !reflect.DeepEqual(frontend, want) {
		t.Fatalf("frontend exam-types.json drifted from examtype.All:\n go: %s\nts: %s", goJSON, raw)
	}
}

func TestResolveAcceptsKeysAndLabels(t *testing.T) {
	for value, key := range map[string]string{"BIO": IOLCalculation, "AUTO": Refractometry, "microscopia especular": Specular, "CORNEA": AnteriorSegment, Pentacam: Pentacam} {
		if exam, ok := Resolve(value); !ok || exam.Key != key {
			t.Errorf("Resolve(%q) = %q, %v; want %q", value, exam.Key, ok, key)
		}
	}
	if _, ok := Resolve("XYZ"); ok {
		t.Error("Resolve accepted an unknown label")
	}
}
