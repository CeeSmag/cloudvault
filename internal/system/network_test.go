package system_test

import (
	"net"
	"net/url"
	"strings"
	"testing"

	"cloudvault/internal/system"
)

func TestLANWebURLs(t *testing.T) {
	if urls := system.LANWebURLs("127.0.0.1:8080"); len(urls) != 0 {
		t.Fatalf("this-computer-only must list no LAN URLs: %v", urls)
	}
	if urls := system.LANWebURLs("192.0.2.10:8080"); len(urls) != 1 || urls[0] != "http://192.0.2.10:8080" {
		t.Fatalf("specific address: %v", urls)
	}
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	for _, u := range system.LANWebURLs("0.0.0.0:8080") {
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
