package config

import (
	"strings"
	"testing"
)

func FuzzParseSizeMBAndListenAddr(f *testing.F) {
	for _, s := range []string{
		"",
		"500",
		"500MB",
		"20 GB",
		"1.5T",
		"-10GB",
		"999999999999999999999TB",
		"NaN",
		"Inf",
		"10XB",
		":8080",
		"0.0.0.0:8080",
		"[::]:8080",
		"192.0.2.10:9090",
		"localhost:8080",
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, input string) {
		mb, err := ParseSizeMB(input)
		if err == nil {
			if mb < 0 || mb >= MaxSizeMB {
				t.Fatalf("ParseSizeMB(%q) returned out-of-range value %d", input, mb)
			}
			formatted := FormatMB(mb)
			if formatted == "" {
				t.Fatalf("FormatMB(%d) returned empty string", mb)
			}
		}

		// Address helpers must never panic on arbitrary strings.
		_ = FormatListenAddr(input)
		_ = DialListenAddr(input)
		u := LocalWebURL(input)
		if !strings.HasPrefix(u, "http://") {
			t.Fatalf("LocalWebURL(%q) = %q lacks http:// prefix", input, u)
		}
	})
}
