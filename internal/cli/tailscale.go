package cli

import (
	"context"
	"errors"
	"fmt"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/rows"
)

func cmdTailscale(ctx context.Context, args []string, d Deps) int {
	if len(args) == 0 {
		return cmdTailscaleStatus(ctx, nil, d)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status":
		return cmdTailscaleStatus(ctx, rest, d)
	case "url":
		return cmdTailscaleURL(ctx, rest, d)
	case "enable":
		return cmdTailscaleToggle(ctx, true, d)
	case "disable":
		return cmdTailscaleToggle(ctx, false, d)
	case "https":
		return cmdTailscaleHTTPS(ctx, rest, d)
	default:
		fmt.Fprintf(d.Stderr, "Unknown tailscale subcommand %q (expected status, url, enable, disable, or https).\n", sub)
		return ExitUsage
	}
}

func cmdTailscaleStatus(ctx context.Context, args []string, d Deps) int {
	fs := newFlagSet("tailscale status", d.Stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	cfg := d.LoadConfig()
	if d.LocalAPI == nil {
		fmt.Fprintln(d.Stderr, "Error: local API client unavailable.")
		return ExitError
	}
	st, err := d.LocalAPI.GetTailscale(ctx, *cfg)
	if err != nil {
		return report(d, "", err)
	}
	if *asJSON {
		return writeJSON(d.Stdout, st)
	}
	fmt.Fprintf(d.Stdout, "Tailscale:\n")
	fmt.Fprintf(d.Stdout, "  Enabled:    %v\n", st.Enabled)
	fmt.Fprintf(d.Stdout, "  Connected:  %v\n", st.Connected)
	if st.Hostname != "" {
		fmt.Fprintf(d.Stdout, "  Hostname:   %s\n", st.Hostname)
	}
	if st.IP != "" {
		fmt.Fprintf(d.Stdout, "  IP:         %s\n", st.IP)
	}
	if st.ServeURL != "" {
		fmt.Fprintf(d.Stdout, "  URL:        %s\n", st.ServeURL)
	}
	if st.BackendState != "" {
		fmt.Fprintf(d.Stdout, "  State:      %s\n", st.BackendState)
	}
	return ExitOK
}

func cmdTailscaleURL(ctx context.Context, args []string, d Deps) int {
	fs := newFlagSet("tailscale url", d.Stderr)
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	cfg := d.LoadConfig()
	if d.LocalAPI == nil {
		fmt.Fprintln(d.Stderr, "Error: local API client unavailable.")
		return ExitError
	}
	st, err := d.LocalAPI.GetTailscale(ctx, *cfg)
	if err != nil {
		return report(d, "", err)
	}
	if !st.Connected {
		fmt.Fprintln(d.Stderr, "Remote access is off or not logged in: no address leads here from outside.")
		return ExitError
	}
	if st.ServeURL != "" {
		fmt.Fprintln(d.Stdout, st.ServeURL)
		return ExitOK
	}
	if st.MagicDNS != "" {
		fmt.Fprintf(d.Stdout, "http://%s\n", st.MagicDNS)
		return ExitOK
	}
	if st.IP != "" {
		fmt.Fprintf(d.Stdout, "http://%s\n", st.IP)
		return ExitOK
	}
	fmt.Fprintln(d.Stderr, "Tailscale URL is not available yet.")
	return ExitError
}

func cmdTailscaleToggle(ctx context.Context, enabled bool, d Deps) int {
	if err := d.UpdateConfig(func(c *config.Config) {
		c.TailscaleEnabled = enabled
	}); err != nil {
		fmt.Fprintf(d.Stderr, "Error saving config: %v\n", err)
		return ExitError
	}
	cfg := d.LoadConfig()
	if d.LocalAPI != nil {
		_, err := d.LocalAPI.UpdateTailscale(ctx, *cfg, localapi.TailscaleUpdate{Enabled: &enabled})
		if err != nil && !errors.Is(err, localapi.ErrServiceDown) {
			fmt.Fprintf(d.Stderr, "Saved config, but live update failed: %s\n", rows.Plain(err.Error()))
			return ExitError
		}
		fmt.Fprintln(d.Stdout, localapi.FormatApplyStatus(err))
		return ExitOK
	}
	fmt.Fprintln(d.Stdout, "Saved.")
	return ExitOK
}

func cmdTailscaleHTTPS(ctx context.Context, args []string, d Deps) int {
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault tailscale https <on|off>")
		return ExitUsage
	}
	httpsOn := args[0] == "on"
	if err := d.UpdateConfig(func(c *config.Config) {
		c.TailscaleHTTPS = httpsOn
	}); err != nil {
		fmt.Fprintf(d.Stderr, "Error saving config: %v\n", err)
		return ExitError
	}
	cfg := d.LoadConfig()
	if d.LocalAPI != nil {
		_, err := d.LocalAPI.UpdateTailscale(ctx, *cfg, localapi.TailscaleUpdate{HTTPS: &httpsOn})
		if err != nil && !errors.Is(err, localapi.ErrServiceDown) {
			fmt.Fprintf(d.Stderr, "Saved config, but live update failed: %s\n", rows.Plain(err.Error()))
			return ExitError
		}
		fmt.Fprintln(d.Stdout, localapi.FormatApplyStatus(err))
		return ExitOK
	}
	fmt.Fprintln(d.Stdout, "Saved.")
	return ExitOK
}
