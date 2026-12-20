package common

import (
	"strconv"
	"unicode/utf8"
)

// FormatTraffic formats traffic bytes into human-readable units (B, KB, MB, GB, TB, PB).
func FormatTraffic(trafficBytes int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	unitIndex := 0
	scale := int64(1)

	for unitIndex < len(units)-1 && trafficBytes >= scale*1024 {
		scale *= 1024
		unitIndex++
	}
	if scale == 1 {
		return strconv.FormatInt(trafficBytes, 10) + ".00B"
	}

	// Scale only the remainder to avoid overflow, then round ties to even.
	whole := trafficBytes / scale
	fraction := (trafficBytes % scale) * 100
	hundredths := fraction / scale
	if twice := 2 * (fraction % scale); twice > scale || (twice == scale && hundredths%2 != 0) {
		hundredths++
	}
	if hundredths == 100 {
		whole++
		hundredths = 0
	}
	digits := strconv.FormatInt(hundredths, 10)
	if hundredths < 10 {
		digits = "0" + digits
	}
	return strconv.FormatInt(whole, 10) + "." + digits + units[unitIndex]
}

// maxStatusTextBytes bounds an error text a third party shapes before it is stored as a
// row's status; legitimate messages are a line or two.
const maxStatusTextBytes = 1024

// TruncateStatusText cuts s to maxStatusTextBytes on a UTF-8 boundary.
func TruncateStatusText(s string) string {
	if len(s) <= maxStatusTextBytes {
		return s
	}
	cut := maxStatusTextBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "... (truncated)"
}
