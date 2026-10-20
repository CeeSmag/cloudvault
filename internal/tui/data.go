package tui

// Background data collection for the TUI. Nothing here runs on the UI loop:
// probes (HTTP, systemctl, tailscale, statfs, journalctl, diagnostics) run in
// goroutines and publish immutable snapshots under a mutex.

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// dashSnapshot is everything the main dashboard renders that comes from the
// system. It is copied by value out of dashData.
type dashSnapshot struct {
	Ready     bool // slow probes have completed at least once
	CVOnline  bool
	Sys       SystemdStatus
	Storage   StorageStats
	Vault     vaultUsage
	Integrity integrityStatus
	Applied   appliedSettings
	StoreErr  string // why the storage folder cannot be used ("" = fine)
	TS        TailscaleLiveInfo
	TSEnabled bool // config-on-disk TailscaleEnabled ([9] state)
	Met       SystemMetrics
	CPUPct    float64
	RxRate    float64 // bytes/s
	TxRate    float64 // bytes/s
	RxRateStr string
	TxRateStr string
	Uptime    string
	CVUptime  string

	Home       string // the user's home folder (shown as ~)
	ConfigFile string // the config file path

	TSS    tsServiceStatus // login state from the running service's API
	TSSErr string          // why TSS is unavailable (e.g. the service is not running)
	FW     fwState         // ufw state for the listen port
	LAN    []string        // local-network URLs of the web app
}

// diagSnapshot feeds the Diagnostic Center views.
type diagSnapshot struct {
	Report   *DoctorReport
	Trashed  int
	LogLines []string // journalctl lines (already colourised); nil when unavailable
	Updated  time.Time
}

type dashData struct {
	cfg atomic.Pointer[Config] // read-only copy for probes

	mu   sync.Mutex
	snap dashSnapshot
	diag diagSnapshot
	net  *timeSeries // combined rx+tx bytes/s, 1 sample per second

	wantDiag atomic.Bool // Diagnostic Center (or a sub-view) is open
	wantLogs atomic.Bool // Live log view is open

	kickSlow  chan struct{}
	kickDiag  chan struct{}
	kickVault chan struct{}
	updated   chan struct{} // non-blocking "something changed" signal

	running sync.WaitGroup // the collector goroutines (see Wait)
}

func newDashData(cfg *Config) *dashData {
	d := &dashData{
		net:       newTimeSeries(10 * time.Minute),
		kickSlow:  make(chan struct{}, 1),
		kickDiag:  make(chan struct{}, 1),
		kickVault: make(chan struct{}, 1),
		updated:   make(chan struct{}, 1),
	}
	d.setConfig(cfg)
	return d
}

// setConfig publishes a private copy of cfg for the probe goroutines.
func (d *dashData) setConfig(cfg *Config) {
	c := *cfg
	d.cfg.Store(&c)
}

func (d *dashData) notify() {
	select {
	case d.updated <- struct{}{}:
	default:
	}
}

func kick(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Refresh asks the slow prober (and diagnostics, if open) to run now.
func (d *dashData) Refresh() {
	invalidateTailscaleCache()
	kick(d.kickSlow)
	kick(d.kickDiag)
	kick(d.kickVault)
}

func (d *dashData) Snapshot() dashSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.snap
}

func (d *dashData) Diag() diagSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.diag
}

// NetSamples returns a copy of the traffic history.
func (d *dashData) NetSamples() []tsSample {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.net.Samples()
}

// Start launches the collector goroutines; they stop when ctx is cancelled.
func (d *dashData) Start(ctx context.Context) {
	d.running.Add(4)
	for _, loop := range []func(context.Context){d.fastLoop, d.slowLoop, d.diagLoop, d.vaultLoop} {
		go func() {
			defer d.running.Done()
			loop(ctx)
		}()
	}
}

// Wait blocks until the collectors started by Start have stopped (after
// their context was cancelled).
func (d *dashData) Wait() { d.running.Wait() }

func tuiPanicGuard() {
	if r := recover(); r != nil {
		panic(r)
	}
}

// fastLoop samples cheap /proc counters exactly once per second, so the
// graphs have a uniform time axis no matter how often the UI redraws.
func (d *dashData) fastLoop(ctx context.Context) {
	defer tuiPanicGuard()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		d.sampleFast(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *dashData) sampleFast(now time.Time) {
	d.mu.Lock()
	pid := d.snap.Sys.PID
	d.mu.Unlock()

	rxStr, txStr, _ := getNetTrafficRates()
	historyMu.Lock()
	rx, tx := lastRxRate, lastTxRate
	primed := !lastNetCheck.IsZero()
	historyMu.Unlock()
	cpu := getCPUUsage()
	met := getSystemMetrics(pid)
	uptime := getSystemUptimeFormatted()

	d.mu.Lock()
	d.snap.CPUPct = cpu
	d.snap.Met = met
	d.snap.RxRate, d.snap.TxRate = rx, tx
	d.snap.RxRateStr, d.snap.TxRateStr = rxStr, txStr
	d.snap.Uptime = uptime
	d.snap.CVUptime = getCloudVaultProcessUptime(met.CloudPID, d.snap.CVOnline || d.snap.Sys.Active, d.snap.Sys.ActiveEnter)
	if primed {
		d.net.Add(now, rx+tx)
	}
	d.mu.Unlock()
	d.notify()
}

// slowLoop runs the expensive probes (each has its own timeout) about once a
// second, or immediately when kicked after an action.
func (d *dashData) slowLoop(ctx context.Context) {
	defer tuiPanicGuard()
	for {
		cfg := loadConfig() // settings may change outside the dashboard
		d.setConfig(cfg)
		online, _ := checkCloudVaultStatus(cfg.ListenAddr)
		sys := getCloudVaultServiceStatus()
		storage := getStorageStats(cfg.StorageDir)
		storeErr := storageProblem(cfg.StorageDir)
		ts := getTailscaleLiveInfoCached()
		tsEnabled := isTailscaledEnabled()
		tss, tssErr := fetchTailscaleStatus(cfg)
		fw := readFirewall(listenPort(cfg.ListenAddr))
		lan := lanWebURLs(cfg.ListenAddr)

		d.mu.Lock()
		d.snap.CVOnline = online
		d.snap.Sys = sys
		d.snap.Storage = storage
		d.snap.StoreErr = storeErr
		d.snap.TS = ts
		d.snap.TSEnabled = tsEnabled
		d.snap.TSS, d.snap.TSSErr = tss, ""
		if tssErr != nil {
			d.snap.TSSErr = tssErr.Error()
		}
		d.snap.FW = fw
		d.snap.LAN = lan
		d.snap.Home, d.snap.ConfigFile = getUserHome(), configFilePath()
		d.snap.Ready = true
		d.mu.Unlock()
		d.notify()

		select {
		case <-ctx.Done():
			return
		case <-d.kickSlow:
		case <-time.After(time.Second):
		}
	}
}

// vaultLoop measures the vault and the trash. A walk of a big storage folder
// takes a while, so it runs apart from the one-second probe, and until the
// first walk is done the dashboard shows "measuring…".
func (d *dashData) vaultLoop(ctx context.Context) {
	defer tuiPanicGuard()
	for {
		cfg := d.cfg.Load()
		u, uerr := measureVault(cfg)
		integ := fetchIntegrity(cfg)
		applied := fetchApplied(cfg)
		d.mu.Lock()
		if uerr == nil {
			d.snap.Vault = u
		}
		d.snap.Integrity = integ
		d.snap.Applied = applied
		d.mu.Unlock()
		d.notify()
		select {
		case <-ctx.Done():
			return
		case <-d.kickVault:
		case <-time.After(30 * time.Second):
		}
	}
}

// diagLoop refreshes Diagnostic Center data while one of its views is open.
func (d *dashData) diagLoop(ctx context.Context) {
	defer tuiPanicGuard()
	for {
		if d.wantDiag.Load() {
			cfg := d.cfg.Load()
			rep := GetDiagnosticsReport(cfg)
			trashed, _ := listTrashItems()
			var logs []string
			if d.wantLogs.Load() {
				logs = fetchJournalLines(200)
			}
			d.mu.Lock()
			d.diag = diagSnapshot{Report: rep, Trashed: len(trashed), LogLines: logs, Updated: time.Now()}
			d.mu.Unlock()
			d.notify()
		}
		select {
		case <-ctx.Done():
			return
		case <-d.kickDiag:
		case <-time.After(time.Second):
		}
	}
}

// fetchJournalLines returns the last n cloudvault journal lines (colourised),
// or nil when the service isn't active or journalctl is unavailable.
func fetchJournalLines(n int) []string {
	if !getCloudVaultServiceStatus().Active {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "journalctl", "-u", "cloudvault", "-n", strconv.Itoa(n), "--no-pager").Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if idx := strings.Index(line, "cloudvault["); idx != -1 {
			if end := strings.Index(line[idx:], ": "); end != -1 {
				line = line[idx+end+2:]
			}
		}
		lines = append(lines, colorizeLogLine(line))
	}
	return lines
}

// storageProblem says in a few words why dir cannot hold files ("" = fine).
func storageProblem(dir string) string {
	if dir == "" {
		return "not set"
	}
	st, err := os.Stat(dir)
	switch {
	case os.IsNotExist(err):
		return "folder missing"
	case err != nil:
		return "cannot be read"
	case !st.IsDir():
		return "not a folder"
	case syscall.Access(dir, 2) != nil: // W_OK
		return "not writable"
	}
	return ""
}
