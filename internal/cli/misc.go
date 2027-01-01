package cli

import (
	"context"
	"fmt"

	"cloudvault/internal/assets"
	"cloudvault/internal/config"
	"cloudvault/internal/system"
)

func cmdCompletion(_ context.Context, args []string, d Deps) int {
	if len(args) != 1 {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault completion <bash|zsh|fish>")
		return ExitUsage
	}
	script, err := assets.Completion(args[0])
	if err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitUsage
	}
	fmt.Fprint(d.Stdout, script)
	return ExitOK
}

func cmdInstall(_ context.Context, args []string, d Deps) int {
	fs := newFlagSet("install", d.Stderr)
	useUser := fs.Bool("user", false, "install to ~/.local/bin and XDG user dirs")
	useSystem := fs.Bool("system", false, "install to /usr/local/bin and system dirs")
	fs.Bool("no-prompt", false, "no effect, accepted for compatibility with scripts")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *useUser && *useSystem {
		fmt.Fprintln(d.Stderr, "Error: --user and --system cannot both be set.")
		return ExitUsage
	}
	var scope system.ServiceScope
	switch {
	case *useUser:
		scope = system.ScopeUser
	case *useSystem:
		scope = system.ScopeSystem
	}
	if err := d.InstallBinary(scope, d.Stdout); err != nil {
		fmt.Fprintf(d.Stderr, "Error: %v\n", err)
		return ExitError
	}
	sayWebMissing(d)
	return ExitOK
}

func cmdVersion(_ context.Context, args []string, d Deps) int {
	fs := newFlagSet("version", d.Stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *asJSON {
		return writeJSON(d.Stdout, map[string]string{
			"version": config.Version,
			"commit":  config.Commit,
		})
	}
	fmt.Fprintf(d.Stdout, "cloudvault %s (%s)\n", config.Version, config.Commit)
	return ExitOK
}
