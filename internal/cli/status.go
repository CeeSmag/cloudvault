package cli

import (
	"context"
	"fmt"

	"cloudvault/internal/config"
	"cloudvault/internal/release"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
	"cloudvault/internal/termstyle"
)

type statusReport struct {
	Version        string `json:"version"`
	Commit         string `json:"commit"`
	Scope          string `json:"scope"`
	ServiceActive  bool   `json:"service_active"`
	ServiceEnabled bool   `json:"service_enabled"`
	PID            int    `json:"pid,omitempty"`
	Uptime         string `json:"uptime"`
	Online         bool   `json:"online"`
	ListenAddr     string `json:"listen_addr"`
	LocalURL       string `json:"local_url"`
	StorageDir     string `json:"storage_dir"`
	StorageProblem string `json:"storage_problem,omitempty"`
	StorageLimitMB int64  `json:"storage_limit_mb"`
	WebappEnabled  bool   `json:"webapp_enabled"`
	WebappVersion  string `json:"webapp_version,omitempty"` // of the one that is installed
	ControlSocket  string `json:"control_socket,omitempty"`
	Tailscale      string `json:"tailscale"`
	TailscaleURL   string `json:"tailscale_url,omitempty"`
}

func cmdStatus(ctx context.Context, args []string, d Deps) int {
	fs := newFlagSet("status", d.Stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}

	cfg := d.LoadConfig()
	scope := d.DetectScope()
	svc := d.ServiceStatus()
	online, _ := d.ServiceOnline(cfg.ListenAddr)

	rep := statusReport{
		Version:        config.Version,
		Commit:         config.Commit,
		Scope:          string(scope),
		ServiceActive:  svc.Active,
		ServiceEnabled: svc.Enabled,
		PID:            svc.PID,
		Uptime:         svc.UptimeStr,
		Online:         online,
		ListenAddr:     cfg.ListenAddr,
		LocalURL:       config.LocalWebURL(cfg.ListenAddr),
		StorageDir:     config.ResolveStorageDir(cfg.StorageDir),
		StorageLimitMB: cfg.StorageLimitMB,
		WebappEnabled:  cfg.WebappEnabled,
		WebappVersion:  release.InstalledWeb(),
		ControlSocket:  config.ControlSocketPath(),
		Tailscale:      tailscaleSummary(ctx, cfg, online, d.LocalAPI),
	}
	if err := d.CheckStorage(*cfg); err != nil {
		rep.StorageProblem = rows.Plain(err.Error())
	}
	if online && d.LocalAPI != nil {
		if ts, err := d.LocalAPI.GetTailscale(ctx, *cfg); err == nil && ts.ServeURL != "" {
			rep.TailscaleURL = ts.ServeURL
		}
	}

	if *asJSON {
		return writeJSON(d.Stdout, rep)
	}
	renderStatusText(d, rep, scope)
	return ExitOK
}

func tailscaleSummary(ctx context.Context, cfg *config.Config, online bool, client LocalClient) string {
	if !cfg.TailscaleEnabled {
		return "disabled"
	}
	if !online || client == nil {
		return "enabled (service offline)"
	}
	ts, err := client.GetTailscale(ctx, *cfg)
	if err != nil {
		return "enabled (unreachable)"
	}
	if ts.Connected {
		if ts.ServeURL != "" {
			return "connected (" + ts.ServeURL + ")"
		}
		if ts.IP != "" {
			return "connected (" + ts.IP + ")"
		}
		return "connected"
	}
	if ts.BackendState != "" {
		return ts.BackendState
	}
	return "disconnected"
}

func renderStatusText(d Deps, rep statusReport, scope system.ServiceScope) {
	stateLabel := termstyle.Paint(d.Stdout, termstyle.Yellow, "offline")
	if rep.Online {
		stateLabel = termstyle.Paint(d.Stdout, termstyle.BrightGreen, "online")
	}
	fmt.Fprintf(d.Stdout, "CloudVault %s (%s)\n", rep.Version, rep.Commit)
	fmt.Fprintf(d.Stdout, "  Status:     %s (%s)\n", stateLabel, rep.Uptime)
	fmt.Fprintf(d.Stdout, "  Service:    scope=%s enabled=%v", scope, rep.ServiceEnabled)
	if rep.PID > 0 {
		fmt.Fprintf(d.Stdout, " pid=%d", rep.PID)
	}
	fmt.Fprintln(d.Stdout)
	fmt.Fprintf(d.Stdout, "  Local URL:  %s (webapp=%v)\n", rep.LocalURL, rep.WebappEnabled)
	fmt.Fprintf(d.Stdout, "  Web app:    %s\n", system.WebStep(rep.WebappEnabled, rep.WebappVersion).Detail)
	fmt.Fprintf(d.Stdout, "  Storage:    %s\n", rep.StorageDir)
	if rep.StorageProblem != "" {
		fmt.Fprintf(d.Stdout, "  Problem:    %s\n", termstyle.Paint(d.Stdout, termstyle.Red, rep.StorageProblem))
	}
	if rep.ControlSocket != "" {
		fmt.Fprintf(d.Stdout, "  Control:    %s\n", rep.ControlSocket)
	}
	fmt.Fprintf(d.Stdout, "  Tailscale:  %s\n", rep.Tailscale)
}
