package system

import (
	"net"
	"strings"
	"sync"
	"time"
)

var (
	_, tailscaleCGNAT, _ = net.ParseCIDR("100.64.0.0/10")

	lanAddrCache struct {
		mu    sync.Mutex
		addrs []*net.IPNet
		at    time.Time
	}
)

const lanAddrCacheTTL = 5 * time.Second

// LANWebURLs lists the addresses other devices on the local network can use,
// e.g. http://192.0.2.10:8080. Empty when CloudVault only listens on this
// computer. Container/VM bridges and Tailscale addresses are left out.
func LANWebURLs(listenAddr string) []string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		if ip.IsLoopback() {
			return nil
		}
		return []string{"http://" + net.JoinHostPort(host, port)}
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		return nil // a host name: shown as configured elsewhere
	}
	var urls []string
	for _, ipNet := range LANInterfaceAddrs() {
		urls = append(urls, "http://"+net.JoinHostPort(ipNet.IP.String(), port))
	}
	return urls
}

var ignoredIfacePrefixes = []string{"docker", "br-", "veth", "virbr", "tailscale", "lxc"}

func isActivePhysicalInterface(ifc net.Interface) bool {
	if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
		return false
	}
	for _, p := range ignoredIfacePrefixes {
		if strings.HasPrefix(ifc.Name, p) {
			return false
		}
	}
	return true
}

// LANInterfaceAddrs are the IPv4 addresses of this PC's real network
// interfaces (Wi-Fi, Ethernet), without loopback, link-local, container/VM
// bridges and Tailscale addresses.
func LANInterfaceAddrs() []*net.IPNet {
	lanAddrCache.mu.Lock()
	if !lanAddrCache.at.IsZero() && time.Since(lanAddrCache.at) < lanAddrCacheTTL {
		cached := append([]*net.IPNet(nil), lanAddrCache.addrs...)
		lanAddrCache.mu.Unlock()
		return cached
	}
	lanAddrCache.mu.Unlock()

	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, ifc := range ifaces {
		if !isActivePhysicalInterface(ifc) {
			continue
		}
		out = appendLANIPv4Addrs(out, ifc)
	}

	lanAddrCache.mu.Lock()
	lanAddrCache.addrs = out
	lanAddrCache.at = time.Now()
	lanAddrCache.mu.Unlock()
	return append([]*net.IPNet(nil), out...)
}

func appendLANIPv4Addrs(out []*net.IPNet, ifc net.Interface) []*net.IPNet {
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLinkLocalUnicast() || tailscaleCGNAT.Contains(ipNet.IP) {
			continue
		}
		out = append(out, ipNet)
	}
	return out
}
