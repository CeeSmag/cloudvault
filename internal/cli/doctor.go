package cli

import (
	"context"
	"fmt"

	"cloudvault/internal/diag"
	"cloudvault/internal/termstyle"
)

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
