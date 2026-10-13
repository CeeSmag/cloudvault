package main

import (
	"fmt"
	"net"
	"strings"

	"cloudvault/internal/config"
)

var defaultListenAddr = config.DefaultListenAddr

func formatListenAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "localhost" + addr
	}
	return addr
}

// dialListenAddr is the address the dashboard uses to reach the local
// service: a wildcard listen address (0.0.0.0, ::, ":port") is dialled on
// 127.0.0.1, so the service sees a direct local request.
func dialListenAddr(addr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return formatListenAddr(addr)
	}
	switch host {
	case "", "0.0.0.0", "::", "localhost":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// getLocalWebURL computes the local browser-accessible HTTP URL dynamically derived from listenAddr.
func getLocalWebURL(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		addr = defaultListenAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		if strings.HasPrefix(addr, ":") {
			return "http://127.0.0.1" + addr
		}
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "localhost" {
		return fmt.Sprintf("http://127.0.0.1:%s", port)
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}

// lanWebURLs lists the addresses other devices on the local network can use.
func lanWebURLs(listenAddr string) []string {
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
		return nil
	}
	var urls []string
	for _, ipNet := range lanInterfaceAddrs() {
		urls = append(urls, "http://"+net.JoinHostPort(ipNet.IP.String(), port))
	}
	return urls
}

func lanInterfaceAddrs() []*net.IPNet {
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := ifc.Name
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "tailscale") || strings.HasPrefix(name, "lxc") {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLinkLocalUnicast() || cgnat.Contains(ipNet.IP) {
				continue
			}
			out = append(out, ipNet)
		}
	}
	return out
}
