package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/release"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
	"cloudvault/internal/termstyle"
)

// storageFolder is the storage folder as the health report sees it while no
// server runs. It opens nothing, so it makes nothing.
type storageFolder struct{ cfg *config.Config }

func (f storageFolder) RootDir() string { return config.ResolveStorageDir(f.cfg.StorageDir) }

func (f storageFolder) TrashDir() string {
	if f.cfg.TrashDir == "" {
		return filepath.Join(f.RootDir(), ".trash")
	}
	return config.ResolveStorageDir(f.cfg.TrashDir)
}

func (f storageFolder) TrashCount() (int, error) {
	items, err := filepath.Glob(filepath.Join(f.TrashDir(), "*.meta.json"))
	return len(items), err
}

func cmdDoctor(ctx context.Context, args []string, d Deps) int {
	fs := newFlagSet("doctor", d.Stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}

	cfg := d.LoadConfig()
	var report diag.DoctorReport
	fetched := false
	if d.LocalAPI != nil {
		if err := d.LocalAPI.GetDebugReport(ctx, *cfg, &report); err == nil {
			fetched = true
		}
	}
	if !fetched {
		report = d.RunDoctorOffline(cfg)
	}
	web := system.WebStep(cfg.WebappEnabled, release.InstalledWeb())
	check := diag.DoctorCheckItem{Name: "Web App", Status: "PASS", Details: web.Detail}
	if web.IsTodo() || web.IsWrong() {
		check.Status, check.Error = "WARN", "To fix it: cloudvault webapp install"
		if report.OverallStatus == "HEALTHY" {
			report.OverallStatus = "DEGRADED"
		}
	}
	report.Checks = append(report.Checks, check)
	if err := d.CheckStorage(*cfg); err != nil {
		report.OverallStatus = "CRITICAL"
		report.Checks = slices.Insert(report.Checks, 0, diag.DoctorCheckItem{Name: "Storage Folder", Status: "FAIL", Details: rows.Plain(err.Error())})
	}

	if *asJSON {
		if code := writeJSON(d.Stdout, report); code != ExitOK {
			return code
		}
	} else {
		renderDoctorText(d, report, fetched)
	}

	if report.OverallStatus == "HEALTHY" {
		return ExitOK
	}
	return ExitError
}

func renderDoctorText(d Deps, report diag.DoctorReport, live bool) {
	source := "offline"
	if live {
		source = "live"
	}
	statusBadge := paintDoctorStatus(d.Stdout, report.OverallStatus)
	fmt.Fprintf(d.Stdout, "CloudVault Doctor (%s): %s\n", source, statusBadge)
	for _, chk := range report.Checks {
		badge := paintDoctorStatus(d.Stdout, chk.Status)
		fmt.Fprintf(d.Stdout, "  [%s] %-22s %s\n", badge, chk.Name, chk.Details)
		if chk.Error != "" {
			fmt.Fprintf(d.Stdout, "         error: %s\n", chk.Error)
		}
	}
}

func paintDoctorStatus(w any, status string) string {
	out, ok := w.(interface{ Write([]byte) (int, error) })
	if !ok {
		return status
	}
	switch status {
	case "PASS", "HEALTHY":
		return termstyle.Paint(out, termstyle.BrightGreen, status)
	case "WARN", "DEGRADED":
		return termstyle.Paint(out, termstyle.Yellow, status)
	default:
		return termstyle.Paint(out, termstyle.Red, status)
	}
}
