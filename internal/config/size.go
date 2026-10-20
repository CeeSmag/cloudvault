package config

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// bytesPerMB is the unit the configuration counts sizes in (1 MB = 1024 KiB,
// like the dashboard and the web app).
const bytesPerMB = 1 << 20

// MaxSizeMB is the largest size the configuration holds: one more megabyte
// and converting it to bytes would overflow an int64.
const MaxSizeMB = math.MaxInt64 / bytesPerMB

// sizeUnits maps what a person may type after a number to megabytes. Every
// unit counts in 1024s, so "1 GB" here is the same 1 GB the dashboard shows.
var sizeUnits = map[string]float64{
	"":    1,
	"m":   1,
	"mb":  1,
	"mib": 1,
	"g":   1024,
	"gb":  1024,
	"gib": 1024,
	"t":   1024 * 1024,
	"tb":  1024 * 1024,
	"tib": 1024 * 1024,
}

// ParseSizeMB reads a size typed by a person: "750" (megabytes), "500MB",
// "20 GB", "1.5T". Fractions are rounded down to whole megabytes. It refuses
// empty input, negative values, unknown units and sizes too large to store.
func ParseSizeMB(input string) (int64, error) {
	s := strings.ToLower(strings.TrimSpace(input))
	if s == "" {
		return 0, errors.New("enter a size, e.g. 20GB or 500MB")
	}
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '.') {
		end++
	}
	if end == 0 {
		if strings.HasPrefix(s, "-") {
			return 0, errors.New("a size cannot be negative")
		}
		return 0, fmt.Errorf("%q is not a size; enter a number such as 20GB or 500MB", strings.TrimSpace(input))
	}
	unit := strings.TrimSpace(s[end:])
	perUnit, ok := sizeUnits[unit]
	if !ok {
		return 0, fmt.Errorf("unknown unit %q; use MB, GB or TB", unit)
	}
	n, err := strconv.ParseFloat(s[:end], 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("%q is not a number", s[:end])
	}
	mb := n * perUnit
	if mb >= float64(MaxSizeMB) {
		return 0, fmt.Errorf("%s is too large", strings.TrimSpace(input))
	}
	return int64(mb), nil
}

// FormatMB writes a size in megabytes the way the dashboard shows it:
// "500 MB", "20 GB", "1.5 GB", "2 TB".
func FormatMB(mb int64) string {
	switch {
	case mb >= 1024*1024 && mb%(1024*1024) == 0:
		return fmt.Sprintf("%d TB", mb/(1024*1024))
	case mb >= 1024*1024:
		return trimZero(float64(mb)/(1024*1024)) + " TB"
	case mb >= 1024 && mb%1024 == 0:
		return fmt.Sprintf("%d GB", mb/1024)
	case mb >= 1024:
		return trimZero(float64(mb)/1024) + " GB"
	default:
		return fmt.Sprintf("%d MB", mb)
	}
}

// trimZero formats with one decimal, dropping a trailing ".0".
func trimZero(v float64) string {
	return strings.TrimSuffix(strconv.FormatFloat(math.Floor(v*10)/10, 'f', 1, 64), ".0")
}
