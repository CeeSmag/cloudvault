package config

import (
	"net"
	"strings"
)

// FormatListenAddr is the listen address as shown to people: a bare ":port"
// reads as "localhost:port".
func FormatListenAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "localhost" + addr
	}
	return addr
}

// DialListenAddr is the address the dashboard uses to reach the local
// service: a wildcard listen address (0.0.0.0, ::, ":port") is dialled on
// 127.0.0.1, so the service sees a direct local request.
func DialListenAddr(addr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		if strings.HasPrefix(addr, ":") {
			return "127.0.0.1" + addr
		}
		return addr
	}
	switch host {
	case "", "0.0.0.0", "::", "localhost":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// LocalWebURL is the URL a browser on this computer opens for listenAddr.
// It handles ":port", "0.0.0.0:port", "localhost:port" and custom IP
// bindings; an empty address means DefaultListenAddr.
func LocalWebURL(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		addr = DefaultListenAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		if strings.HasPrefix(addr, ":") {
			return "http://127.0.0.1" + addr
		}
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "localhost" {
		return "http://127.0.0.1:" + port
	}
	return "http://" + net.JoinHostPort(host, port)
}
