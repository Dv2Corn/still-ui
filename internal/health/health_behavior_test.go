package health

import "testing"

func TestWorkingSetEqualInactiveFile(t *testing.T) {
	for _, tc := range []struct {
		current     uint64
		stat        string
		wantUsed    uint64
		wantPercent float64
	}{
		{500, "inactive_file 500\n", 0, 0},
		{100, "inactive_file 500\n", 100, 100},
		{500, "", 500, 100},
		{500, "inactive_file invalid\n", 500, 100},
		{1000, "inactive_file 500\n", 500, 50},
	} {
		used := WorkingSet(tc.current, tc.stat)
		if used != tc.wantUsed {
			t.Errorf("WorkingSet(%d, %q) = %d, want %d", tc.current, tc.stat, used, tc.wantUsed)
		}
		if got := Percent(used, tc.current); got != tc.wantPercent {
			t.Errorf("Percent(%d, %d) for %q = %g, want %g", used, tc.current, tc.stat, got, tc.wantPercent)
		}
	}
}
