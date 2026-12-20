package inboundsummary

import "testing"

func TestObserveIndexedCountsDistinctOnlineEmails(t *testing.T) {
	online := map[string]struct{}{"alpha": {}, "beta": {}}
	members := []Membership{{"alpha", true}, {"alpha", true}, {"beta", true}}
	for _, tc := range []struct {
		name       string
		members    []Membership
		want       Counts
		wantOnline int
	}{
		{"duplicates", members, Counts{Total: 3, Active: 3}, 2},
		{"repeat", members, Counts{Total: 3, Active: 3}, 2},
		{"single", members[:1], Counts{Total: 1, Active: 1}, 1},
		{"disabled first", []Membership{{"alpha", false}, {"alpha", true}}, Counts{Total: 2, Disabled: 1, Active: 1}, 1},
		{"case mismatch", []Membership{{"Alpha", true}}, Counts{Total: 1, Active: 1}, 0},
	} {
		counts, got, next := ObserveIndexed(true, tc.members, nil, online, 100, 10, 0)
		if got != tc.wantOnline || counts != tc.want || next != 0 {
			t.Fatalf("%s: got online=%d counts=%+v next=%d, want online=%d counts=%+v next=0", tc.name, got, counts, next, tc.wantOnline, tc.want)
		}
	}
}
