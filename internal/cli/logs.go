package cli

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"cloudvault/internal/diag"
	"cloudvault/internal/termstyle"
)

type logsResponse struct {
	Total int             `json:"total"`
	Logs  []diag.LogEntry `json:"logs"`
}

func cmdLogs(ctx context.Context, args []string, d Deps) int {
	fs := newFlagSet("logs", d.Stderr)
	limit := fs.Int("n", 50, "maximum log entries to return")
	level := fs.String("level", "", "minimum log level (DEBUG, INFO, WARN, ERROR)")
	category := fs.String("category", "", "filter by category (HTTP, FS, AUTH, VIDEO, SYSTEM, ...)")
	follow := fs.Bool("f", false, "follow systemd journal live")
	followLong := fs.Bool("follow", false, "follow systemd journal live")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *limit <= 0 {
		fmt.Fprintln(d.Stderr, "Error: -n must be positive.")
		return ExitUsage
	}

	if *follow || *followLong {
		scope := d.DetectScope()
		if err := d.RunJournalctl(ctx, scope, *limit, true, d.Stdout, d.Stderr); err != nil {
			fmt.Fprintf(d.Stderr, "Error following journal: %v\n", err)
			return ExitError
		}
		return ExitOK
	}

	cfg := d.LoadConfig()
	query := buildLogsQuery(*limit, *level, *category)
	if d.LocalAPI != nil {
		var resp logsResponse
		if err := d.LocalAPI.GetLogs(ctx, *cfg, query, &resp); err == nil {
			if *asJSON {
				return writeJSON(d.Stdout, resp)
			}
			renderLogEntries(d, resp.Logs)
			return ExitOK
		}
	}

	if *asJSON {
		fmt.Fprintln(d.Stderr, "Error: CloudVault service is not reachable for JSON logs.")
		return ExitError
	}
	if err := d.RunJournalctl(ctx, d.DetectScope(), *limit, false, d.Stdout, d.Stderr); err != nil {
		fmt.Fprintf(d.Stderr, "Error reading logs: %v\n", err)
		return ExitError
	}
	return ExitOK
}

func buildLogsQuery(limit int, level, category string) string {
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	if level != "" {
		q.Set("level", strings.ToUpper(strings.TrimSpace(level)))
	}
	if category != "" {
		q.Set("category", strings.ToUpper(strings.TrimSpace(category)))
	}
	return q.Encode()
}

func renderLogEntries(d Deps, entries []diag.LogEntry) {
	if len(entries) == 0 {
		fmt.Fprintln(d.Stdout, "No matching log entries.")
		return
	}
	for _, e := range entries {
		ts := e.Timestamp.Format("2006-01-02 15:04:05")
		lvl := paintLogLevel(d, string(e.Level))
		fmt.Fprintf(d.Stdout, "%s [%s] [%s] %s\n", ts, lvl, e.Category, e.Message)
	}
}

func paintLogLevel(d Deps, level string) string {
	switch level {
	case "ERROR":
		return termstyle.Paint(d.Stdout, termstyle.Red, level)
	case "WARN":
		return termstyle.Paint(d.Stdout, termstyle.Yellow, level)
	case "INFO":
		return termstyle.Paint(d.Stdout, termstyle.BrightGreen, level)
	default:
		return termstyle.Paint(d.Stdout, termstyle.Dim, level)
	}
}
