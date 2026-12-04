package pentacam

import (
	"context"
	"maps"
	"sync"
	"testing"

	pdfutil "refratia/backend/src/shared/pdf"

	"refratia/backend/src/shared/testcorpus"
)

// Screen pages of the three report layouts (12, 11 and 9 pages), from
// benchmark/groundtruth. "Mapas" (page 3) maps to no screen; aberrometry spans
// several pages and the first wins.
var screenLayouts = []struct {
	rel  string
	want map[Screen]int
}{
	{"maria-gorete/PENTACAM OD MARIA GORETE.pdf", map[Screen]int{
		ScreenGeneral: 1, ScreenScheimpflug: 2, ScreenRefractive: 4, ScreenAberrometry: 5, ScreenPachymetry: 8,
		ScreenTopometric: 9, ScreenCataract: 10, ScreenBelin: 11, ScreenRings: 12,
	}},
	{"maria-gorete/PENTACAM OE MARIA GORETE.pdf", map[Screen]int{
		ScreenGeneral: 1, ScreenScheimpflug: 2, ScreenRefractive: 4, ScreenAberrometry: 5, ScreenPachymetry: 7,
		ScreenTopometric: 8, ScreenCataract: 9, ScreenBelin: 10, ScreenRings: 11,
	}},
	{"francisco/PENTACAM__OD__JOAO_FRANCISCO_DE_AGUIAR__20260828_164038.pdf", map[Screen]int{
		ScreenGeneral: 1, ScreenScheimpflug: 2, ScreenRefractive: 4, ScreenPachymetry: 5,
		ScreenTopometric: 6, ScreenCataract: 7, ScreenBelin: 8, ScreenRings: 9,
	}},
}

// Every layout maps to its printed screens, also while three readers detect
// screens at once (more readers than half the engines).
func TestDetectScreensUnderContention(t *testing.T) {
	documents := make([][]byte, len(screenLayouts))
	for index, layout := range screenLayouts {
		documents[index] = testcorpus.Read(t, layout.rel)
	}
	var group sync.WaitGroup
	for range 3 {
		group.Go(func() {
			for index, data := range documents {
				pageCount, _, inspectError := pdfutil.Inspect(context.Background(), data)
				got, detectError := DetectScreens(context.Background(), data, pageCount)
				if inspectError != nil || detectError != nil || !maps.Equal(got, screenLayouts[index].want) {
					t.Errorf("%s: got %v (%v, %v), want %v", screenLayouts[index].rel, got, inspectError, detectError, screenLayouts[index].want)
				}
			}
		})
	}
	group.Wait()
}

// A canceled request reports the cancellation instead of a partial screen map.
// ponytail: mid-flight cancel (between page reads) is parallelwork.Map's job;
// it has no deterministic hook here, so only the canceled-on-entry case runs.
func TestDetectScreensCanceled(t *testing.T) {
	data := testcorpus.Read(t, screenLayouts[0].rel)
	executionContext, cancel := context.WithCancel(context.Background())
	cancel()
	if got, detectError := DetectScreens(executionContext, data, 12); detectError == nil || got != nil {
		t.Fatalf("canceled: got %v, %v", got, detectError)
	}
}
