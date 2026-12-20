package common

import "testing"

func TestFormatTrafficExactPBRounding(t *testing.T) {
	const pb = int64(1) << 50
	for _, tc := range []struct {
		bytes int64
		want  string
	}{
		{8*pb + pb/8 + 1, "8.13PB"},
		{8*pb + pb/8, "8.12PB"},
		{8*pb + 3*pb/8, "8.38PB"},
		{1<<63 - 1, "8192.00PB"},
		{1048575, "1024.00KB"},
	} {
		if got := FormatTraffic(tc.bytes); got != tc.want {
			t.Errorf("FormatTraffic(%d) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
}
