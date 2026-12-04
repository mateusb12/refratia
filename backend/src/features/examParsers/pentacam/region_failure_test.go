package pentacam

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// A fixed-box reader whose region cannot be read reports it instead of
// silently returning nothing; the caller's verdict (abort) is propagated.
func TestFallbackReadersReportRegionFailures(t *testing.T) {
	broken := []byte("not an image")
	var failed []string
	record := func(_ int, err error, keys ...string) error {
		if err != nil {
			failed = append(failed, keys...)
		}
		return nil
	}
	if err := fillPentacamFocusedCells(context.Background(), map[int][]byte{4: broken}, map[string]any{}, pentacamPageLayout{}, nil, record); err != nil {
		t.Fatal(err)
	}
	if want := []string{"k1_d", "k2_d", "km_d", "astigmatism_d"}; !slices.Equal(failed, want) {
		t.Fatalf("failed keys = %v, want %v", failed, want)
	}

	abort := errors.New("abort")
	if err := fillPentacamFocusedCells(context.Background(), map[int][]byte{4: broken}, map[string]any{}, pentacamPageLayout{}, nil, func(int, error, ...string) error { return abort }); err != abort {
		t.Fatalf("got %v, want the caller's abort", err)
	}

	for name, read := range map[string]func(context.Context, []byte) (float64, bool, error){
		"ihd": readPentacamIHD, "thinnest": readPentacamThinnestPachymetry, "acd": readPentacamACD,
	} {
		if _, _, err := read(context.Background(), broken); err == nil {
			t.Errorf("%s: unreadable page reported no error", name)
		}
		if _, _, err := read(context.Background(), nil); err != nil {
			t.Errorf("%s: absent page (screen not in the report) reported %v", name, err)
		}
	}
}
