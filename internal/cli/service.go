package cli

import (
	"context"
	"fmt"
	"io"

	"cloudvault/internal/system"
)

func parseScope(name string, args []string, fallback system.ServiceScope, errOut io.Writer) (system.ServiceScope, []string, int) {
	fs := newFlagSet(name, errOut)
	useUser := fs.Bool("user", false, "target rootless systemd --user service")
	useSystem := fs.Bool("system", false, "target system-wide /etc/systemd/system service")
	if err := fs.Parse(args); err != nil {
		return "", nil, ExitUsage
	}
	if *useUser && *useSystem {
		fmt.Fprintln(errOut, "Error: --user and --system cannot both be set.")
		return "", nil, ExitUsage
	}
	switch {
	case *useUser:
		return system.ScopeUser, fs.Args(), ExitOK
	case *useSystem:
		return system.ScopeSystem, fs.Args(), ExitOK
	default:
		return fallback, fs.Args(), ExitOK
	}
}

func cmdStart(ctx context.Context, args []string, d Deps) int {
	scope, _, code := parseScope("start", args, d.DetectScope(), d.Stderr)
	if code != ExitOK {
		return code
	}
	msg, err := d.StartService(ctx, scope)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	fmt.Fprintln(d.Stdout, msg)
	return ExitOK
}

func cmdStop(ctx context.Context, args []string, d Deps) int {
	scope, _, code := parseScope("stop", args, d.DetectScope(), d.Stderr)
	if code != ExitOK {
		return code
	}
	msg, err := d.StopService(ctx, scope)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	fmt.Fprintln(d.Stdout, msg)
	return ExitOK
}

func cmdRestart(ctx context.Context, args []string, d Deps) int {
	scope, _, code := parseScope("restart", args, d.DetectScope(), d.Stderr)
	if code != ExitOK {
		return code
	}
	msg, err := d.RestartService(ctx, scope)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	fmt.Fprintln(d.Stdout, msg)
	return ExitOK
}

func cmdReload(ctx context.Context, args []string, d Deps) int {
	fs := newFlagSet("reload", d.Stderr)
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	msg, err := d.ReloadService(ctx)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	fmt.Fprintln(d.Stdout, msg)
	return ExitOK
}

func cmdService(_ context.Context, args []string, d Deps) int {
	if len(args) == 0 {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault service <install|uninstall|boot|unit> [--user|--system]")
		return ExitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "install":
		return cmdServiceInstall(rest, d)
	case "uninstall":
		return cmdServiceUninstall(rest, d)
	case "boot":
		return cmdServiceBoot(rest, d)
	case "unit":
		return cmdServiceUnit(rest, d)
	default:
		fmt.Fprintf(d.Stderr, "Unknown service subcommand %q (expected install, uninstall, boot, or unit).\n", sub)
		return ExitUsage
	}
}

func cmdServiceInstall(args []string, d Deps) int {
	scope, _, code := parseScope("service install", args, system.ScopeSystem, d.Stderr)
	if code != ExitOK {
		return code
	}
	cfg := d.LoadConfig()
	if err := d.InstallService(scope, *cfg, d.Stdout); err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	return ExitOK
}

func cmdServiceUninstall(args []string, d Deps) int {
	scope, _, code := parseScope("service uninstall", args, d.DetectScope(), d.Stderr)
	if code != ExitOK {
		return code
	}
	if err := d.UninstallService(scope, d.Stdout); err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	return ExitOK
}

func cmdServiceBoot(args []string, d Deps) int {
	reordered := make([]string, 0, len(args))
	var pos []string
	for _, a := range args {
		if a == "--user" || a == "--system" || a == "-user" || a == "-system" {
			reordered = append(reordered, a)
		} else {
			pos = append(pos, a)
		}
	}
	reordered = append(reordered, pos...)

	scope, rest, code := parseScope("service boot", reordered, d.DetectScope(), d.Stderr)
	if code != ExitOK {
		return code
	}
	if len(rest) != 1 || (rest[0] != "on" && rest[0] != "off") {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault service boot <on|off> [--user|--system]")
		return ExitUsage
	}
	msg, err := d.SetBootEnabled(scope, rest[0] == "on")
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	fmt.Fprintln(d.Stdout, msg)
	return ExitOK
}

func cmdServiceUnit(args []string, d Deps) int {
	scope, _, code := parseScope("service unit", args, d.DetectScope(), d.Stderr)
	if code != ExitOK {
		return code
	}
	unit, err := d.RenderUnit(scope)
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	fmt.Fprint(d.Stdout, unit)
	return ExitOK
}
