package tailscale

// parseUserMetricBytes sums Tailscale LocalClient UserMetrics counters for
// inbound and outbound peer traffic across every path label.

import (
	"strconv"
	"strings"
)

const (
	metricInboundBytes  = "tailscaled_inbound_bytes_total"
	metricOutboundBytes = "tailscaled_outbound_bytes_total"
)

// parseUserMetricBytes reads Prometheus text exposition and returns the sums of
// tailscaled_inbound_bytes_total and tailscaled_outbound_bytes_total. ok is
// false when neither counter family appears.
func parseUserMetricBytes(text string) (inbound, outbound uint64, ok bool) {
	found := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, rest, cut := strings.Cut(line, "{")
		if !cut {
			name, rest, cut = strings.Cut(line, " ")
			if !cut {
				continue
			}
		} else {
			_, rest, cut = strings.Cut(rest, "}")
			if !cut {
				continue
			}
			rest = strings.TrimSpace(rest)
		}
		name = strings.TrimSpace(name)
		if name != metricInboundBytes && name != metricOutboundBytes {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(fields[0], 64)
		if err != nil || v < 0 {
			continue
		}
		n := uint64(v)
		found = true
		if name == metricInboundBytes {
			inbound += n
		} else {
			outbound += n
		}
	}
	return inbound, outbound, found
}
