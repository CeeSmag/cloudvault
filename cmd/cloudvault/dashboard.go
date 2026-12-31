package main

import (
	"context"
	"io"

	"github.com/CeeSmag/dashygotui/logs"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/dashboard"
	"cloudvault/internal/diag"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
)

// newDashboardDeps wires the terminal dashboard to the live system adapters. fresh says that
// CloudVault was not set up yet when the program was started.
func newDashboardDeps(fresh bool) dashboard.Deps {
	system.DebugLog = func(format string, args ...any) {
		if diag.IsVerboseDebug() {
			diag.LogDebug("SYSTEM", format, args...)
		}
	}
	apiClient := localapi.NewClient(localapi.WithDebugLog(func(format string, args ...any) {
		if diag.IsVerboseDebug() {
			diag.LogDebug("IPC", format, args...)
		}
	}))
	system.TaskOutput = func(ctx context.Context) io.Writer { return logs.TaskOutput(ctx) }
	var sampler system.Sampler
	center := diag.Center{API: apiClient}
	settings := system.Settings{
		Vault:             &system.VaultMeter{},
		API:               apiClient,
		ExtraCleanupPaths: []string{auth.SessionKeyPath(), tailscale.DefaultStateDir()},
	}
	return dashboard.Deps{
		Version:   config.Version,
		Service:   system.Service{},
		Tailscale: tailscale.Remote{API: apiClient, OpenURL: system.OpenBrowser},
		Diag:      &center,
		Settings:  settings,
		Read: func(ctx context.Context) (dashboard.Snapshot, error) {
			saved, err := config.Load()
			if err != nil {
				return dashboard.Snapshot{}, err
			}
			cfg := *saved
			svc := system.ReadServiceStateWith(ctx, cfg, apiClient)
			ts := tailscale.ReadWith(ctx, cfg, apiClient)
			cfg.TailscaleEnabled = ts.Enabled
			remote := system.RemoteStatus{
				Err:          ts.Err,
				LoginPending: ts.Service.LoginActive || ts.Service.AuthURL != "",
				Connected:    ts.LoggedIn || ts.Mesh.Connected,
				ServeActive:  ts.Mesh.ServeActive,
			}
			return dashboard.Snapshot{
				Host:      sampler.Sample(),
				Service:   svc,
				Settings:  settings.ReadSettings(cfg),
				Setup:     system.ReadSetup(cfg, svc, remote, fresh),
				Tailscale: ts,
				Diag:      center.Read(ctx, cfg),
			}, nil
		},
	}
}
