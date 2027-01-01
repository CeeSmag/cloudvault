package system

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/rows"
)

var (
	lanAddrCache struct {
		mu    sync.Mutex
		addrs []*net.IPNet
		at    time.Time
	}
)

const lanAddrCacheTTL = 5 * time.Second

// LANWebURLs lists the addresses other devices on the local network can use,
// e.g. http://192.0.2.10:8080. Empty when CloudVault only listens on this
// computer. Container/VM bridges, Tailscale addresses and addresses of the
// internet, such as a rented server has, are left out.
func LANWebURLs(listenAddr string) []string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		if !ip.IsPrivate() {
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

// Where the kernel lists the network cards, and what systemd makes in a container, which LXC
// is as well (variables for tests).
var (
	sysClassNet   = "/sys/class/net"
	containerPath = "/run/systemd/container"
)

// realCard reports whether name is a device, or a bridge, a bond or a VLAN over one. The
// networks of a VPN, of containers and of virtual machines are none.
func realCard(name string) bool {
	lower, _ := filepath.Glob(filepath.Join(sysClassNet, name, "lower_*"))
	return fileExists(filepath.Join(sysClassNet, name, "device")) || slices.ContainsFunc(lower, func(path string) bool {
		return realCard(strings.TrimPrefix(filepath.Base(path), "lower_"))
	})
}

// leadsOut reports whether name is the card of a container that leads out of it: its other
// end is outside. That of a tunnel or a bridge in the container is the card itself.
func leadsOut(name string) bool {
	self, _ := os.ReadFile(filepath.Join(sysClassNet, name, "ifindex"))
	other, _ := os.ReadFile(filepath.Join(sysClassNet, name, "iflink"))
	return fileExists(containerPath) && !bytes.Equal(self, other)
}

func isActivePhysicalInterface(ifc net.Interface) bool {
	return ifc.Flags&net.FlagUp != 0 && ifc.Flags&net.FlagLoopback == 0 && (realCard(ifc.Name) || leadsOut(ifc.Name))
}

// LANInterfaceAddrs are the IPv4 addresses of this PC's real network
// interfaces (Wi-Fi, Ethernet) in a home network, without loopback, link-local,
// container/VM bridges, Tailscale and public addresses.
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
		if !ok || ipNet.IP.To4() == nil || !ipNet.IP.IsPrivate() {
			continue
		}
		out = append(out, ipNet)
	}
	return out
}

// listenProbe is a variable so that no test opens the port of the real service.
var listenProbe = net.Listen

// runningListenAddr is where the running server listens, "" for none (a variable for tests).
var runningListenAddr = func() string {
	cfg := loadConfig()
	running, err := localapi.NewClient().GetSettings(context.Background(), cfg)
	if err != nil && !serviceStatus().Active {
		return ""
	}
	return cmp.Or(running.ListenAddr, cfg.ListenAddr) // an older one does not say
}

func portHolder(addr string) string {
	if anothersPort(ListenPort(addr)) {
		if _, answers := cloudVaultAnswers(addr); answers {
			return "CloudVault of another account on this computer"
		}
	}
	return "another program"
}

// CheckListenAddr reports why the server could not listen on addr (host:port).
func CheckListenAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	p, perr := strconv.Atoi(port)
	if err != nil || perr != nil || p < 1 || p > 65535 || host != "" && host != "localhost" && net.ParseIP(host) == nil {
		return errors.New("use an IP address and a port, e.g. 0.0.0.0:8080 (your home network) or 127.0.0.1:8080 (this computer only)")
	}
	ln, err := listenProbe("tcp", addr)
	switch {
	case err == nil:
		return ln.Close()
	case (errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EACCES)) && ListenPort(runningListenAddr()) == port:
		return nil // CloudVault itself has it
	case errors.Is(err, syscall.EADDRINUSE):
		return fmt.Errorf("%s has port %s. Choose another one, such as 8090: %s", portHolder(addr), port, rows.Listen)
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return fmt.Errorf("%s is not an address of this computer; use 0.0.0.0:%s for your whole home network", host, port)
	case errors.Is(err, syscall.EACCES):
		return fmt.Errorf("port %s is kept for the system; use one from 1024 on, such as 8080", port)
	}
	return fmt.Errorf("your cloud cannot be reached at that address: %w", err)
}
