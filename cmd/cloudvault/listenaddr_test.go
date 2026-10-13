package main

import (
	"net"
	"net/url"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

func TestDefaultListensOnLocalNetwork(t *testing.T) {
	if got := config.DefaultConfig().ListenAddr; got != "0.0.0.0:8080" {
		t.Fatalf("default listen address = %q, want 0.0.0.0:8080", got)
	}
	if got := getLocalWebURL(defaultListenAddr); got != "http://127.0.0.1:8080" {
		t.Fatalf("local URL for the default = %q", got)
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
		if got := dialListenAddr(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestLanWebURLs(t *testing.T) {
	if urls := lanWebURLs("127.0.0.1:8080"); len(urls) != 0 {
		t.Fatalf("this-computer-only must list no LAN URLs: %v", urls)
	}
	if urls := lanWebURLs("192.0.2.10:8080"); len(urls) != 1 || urls[0] != "http://192.0.2.10:8080" {
		t.Fatalf("specific address: %v", urls)
	}
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	for _, u := range lanWebURLs("0.0.0.0:8080") {
		p, err := url.Parse(u)
		if err != nil || p.Port() != "8080" {
			t.Fatalf("bad URL %q", u)
		}
		ip := net.ParseIP(p.Hostname())
		if ip == nil || ip.IsLoopback() || cgnat.Contains(ip) || strings.HasPrefix(p.Hostname(), "169.254.") {
			t.Fatalf("%q must not be offered as a LAN address", u)
		}
	}
}
