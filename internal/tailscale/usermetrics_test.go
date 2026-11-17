package tailscale

import (
	"testing"
	"time"
)

func TestParseUserMetricBytes(t *testing.T) {
	const text = `# HELP tailscaled_inbound_bytes_total Counts the number of bytes received from other peers
# TYPE tailscaled_inbound_bytes_total counter
tailscaled_inbound_bytes_total{path="derp"} 1000
tailscaled_inbound_bytes_total{path="ipv4"} 500.0
# HELP tailscaled_outbound_bytes_total Counts the number of bytes sent to other peers
# TYPE tailscaled_outbound_bytes_total counter
tailscaled_outbound_bytes_total{path="derp"} 200
tailscaled_outbound_bytes_total{path="ipv6"} 50
# HELP tailscaled_inbound_packets_total Counts the number of packets received from other peers
# TYPE tailscaled_inbound_packets_total counter
tailscaled_inbound_packets_total{path="derp"} 99
some_gauge 1
`
	in, out, ok := parseUserMetricBytes(text)
	if !ok {
		t.Fatal("expected counters")
	}
	if in != 1500 {
		t.Fatalf("inbound = %d, want 1500", in)
	}
	if out != 250 {
		t.Fatalf("outbound = %d, want 250", out)
	}
}

func TestParseUserMetricBytesEmpty(t *testing.T) {
	if _, _, ok := parseUserMetricBytes("# TYPE other_counter counter\nother_counter 1\n"); ok {
		t.Fatal("unrelated metrics are not enough")
	}
	if _, _, ok := parseUserMetricBytes(""); ok {
		t.Fatal("empty text is not enough")
	}
}

func TestParseUserMetricBytesUnlabeled(t *testing.T) {
	in, out, ok := parseUserMetricBytes("tailscaled_inbound_bytes_total 42\ntailscaled_outbound_bytes_total 7\n")
	if !ok || in != 42 || out != 7 {
		t.Fatalf("got in=%d out=%d ok=%v", in, out, ok)
	}
}

func TestSampleTrafficRates(t *testing.T) {
	var m Manager
	m.sampleTraffic([]byte("tailscaled_inbound_bytes_total 1000\ntailscaled_outbound_bytes_total 500\n"))
	if m.trafficReady {
		t.Fatal("first sample cannot know a rate")
	}
	m.trafficAt = m.trafficAt.Add(-time.Second)
	m.sampleTraffic([]byte("tailscaled_inbound_bytes_total 3000\ntailscaled_outbound_bytes_total 1500\n"))
	if !m.trafficReady {
		t.Fatal("second sample has rates")
	}
	if m.trafficRxRate < 1800 || m.trafficRxRate > 2100 || m.trafficTxRate < 900 || m.trafficTxRate > 1050 {
		t.Fatalf("rates rx %.0f tx %.0f, want about 2000 and 1000", m.trafficRxRate, m.trafficTxRate)
	}
}
