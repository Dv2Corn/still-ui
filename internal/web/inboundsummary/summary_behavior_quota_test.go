package inboundsummary

import "testing"

func TestObserveIndexedExactQuotaBoundary(t *testing.T) {
	const total = 1 << 54
	members := []Membership{{Email: "alpha", Enabled: true}}
	online := map[string]struct{}{"alpha": {}}
	for _, tc := range []struct {
		up         int64
		want       Counts
		wantOnline int
	}{
		{total - 1, Counts{Total: 1, Active: 1, Expiring: 1}, 1},
		{total - 2, Counts{Total: 1, Active: 1}, 1},
		{total, Counts{Total: 1, Depleted: 1}, 0},
	} {
		traffic := map[string]Traffic{"alpha": {Email: "alpha", Total: total, Up: tc.up}}
		got, count, next := ObserveIndexed(true, members, traffic, online, 100, 0, 2)
		if got != tc.want || count != tc.wantOnline || next != 0 {
			t.Errorf("up=%d: got %+v online=%d next=%d, want %+v online=%d next=0", tc.up, got, count, next, tc.want, tc.wantOnline)
		}
	}
}
