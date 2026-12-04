package examdate

import "testing"

func TestParse(t *testing.T) {
	cases := []struct{ raw, order, want string }{
		{"11/06/2026 09:56:02", MDY, "2026-11-06 09:56:02"},  // Pentacam
		{"06/11/26 - 10:17", DMY, "2026-11-06 10:17"},        // EyeSuite
		{"06/NOV/2026 09:55:59", DMY, "2026-11-06 09:55:59"}, // NIDEK
		{"LS900 06/11/2026 - 1", DMY, "2026-11-06"},
		{"31/02/2026", DMY, ""},
		// A year-first date is read year first whatever the device order: a
		// lensmeter slip "2017-08-28 14:36" was once stored as 2028-08-17.
		{"2017-08-28 14:36", DMY, "2017-08-28 14:36"},
		{"2017-08-28 14:36", MDY, "2017-08-28 14:36"},
		{"LENSMETER 2017-08-28", DMY, "2017-08-28"},
		{"2017-02-30", DMY, ""},
		{"LS900 04/11/2026 1 Anterior Cornea", Infer, "2026-11-04"},
		{"08/31/26 14:05", Infer, "2026-08-31 14:05"}, // day first is impossible: month first
		{"08/31/26 14:05", DMY, ""},
		{"Date 12-0CT-2024 09:30:15", Infer, "2024-10-12 09:30:15"},
		{"12/OUT/2024", Infer, "2024-10-12"},
		{"31/02/2024", Infer, ""}, // no such day in either order
		{"no date here", Infer, ""},
	}
	for _, c := range cases {
		got, ok := Parse(c.raw, c.order)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("Parse(%q, %q) = %q, %v; want %q", c.raw, c.order, got, ok, c.want)
		}
	}
}
