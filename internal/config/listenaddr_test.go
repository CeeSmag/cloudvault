package config

import "testing"

func TestDefaultListensOnLocalNetwork(t *testing.T) {
	if got := DefaultConfig().ListenAddr; got != "0.0.0.0:8080" {
		t.Fatalf("default listen address = %q, want 0.0.0.0:8080", got)
	}
	if got := LocalWebURL(DefaultListenAddr); got != "http://127.0.0.1:8080" {
		t.Fatalf("local URL for the default = %q", got)
	}
}

func TestFormatListenAddr(t *testing.T) {
	cases := map[string]string{
		":8080":           "localhost:8080",
		"0.0.0.0:8080":    "0.0.0.0:8080",
		"192.0.2.10:8080": "192.0.2.10:8080",
	}
	for in, want := range cases {
		if got := FormatListenAddr(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestDialListenAddr(t *testing.T) {
	cases := map[string]string{
		"0.0.0.0:8080":     "127.0.0.1:8080",
		":8080":            "127.0.0.1:8080",
		"[::]:9000":        "127.0.0.1:9000",
		"localhost:8080":   "127.0.0.1:8080",
		"127.0.0.1:8080":   "127.0.0.1:8080",
		"192.0.2.10:8080":  "192.0.2.10:8080",
		"cloudvault.local": "cloudvault.local",
	}
	for in, want := range cases {
		if got := DialListenAddr(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestLocalWebURL(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"127.0.0.1:8080", "http://127.0.0.1:8080"},
		{":8080", "http://127.0.0.1:8080"},
		{"0.0.0.0:8080", "http://127.0.0.1:8080"},
		{"localhost:8080", "http://127.0.0.1:8080"},
		{"127.0.0.1:9090", "http://127.0.0.1:9090"},
		{":3000", "http://127.0.0.1:3000"},
		{"192.0.2.100:8080", "http://192.0.2.100:8080"},
		{"", "http://127.0.0.1:8080"},
	}

	for _, tc := range tests {
		got := LocalWebURL(tc.input)
		if got != tc.expected {
			t.Errorf("LocalWebURL(%q) = %q, expected %q", tc.input, got, tc.expected)
		}
	}
}
