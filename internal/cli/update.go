package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"cloudvault/internal/system"
)

func cmdUpdate(ctx context.Context, args []string, d Deps) int {
	fs := newFlagSet("update", d.Stderr)
	check := fs.Bool("check", false, "only check for an update")
	yes := fs.Bool("yes", false, "install without confirmation, for scripts")
	prepare := fs.Bool("prepare", false, "internal: prepares a new version before it replaces the installed one")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE) // also when the connection breaks it comes to a good end
	defer stop()
	system.TaskOutput = func(context.Context) io.Writer { return d.Stdout }
	if *prepare {
		return report(d, "Preparation complete.", d.Updates.Prepare(ctx))
	}
	msg, err := d.Updates.LookForUpdate(ctx)
	u := d.ReadUpdate()
	if err != nil || *check || u.New == "" || u.ByHand != "" {
		return report(d, msg, err)
	}
	fmt.Fprintf(d.Stdout, "CloudVault %s\n\n%s\n\n", u.New, strings.Join(u.Question(), "\n"))
	if !*yes {
		fmt.Fprint(d.Stdout, "Install it now? [y/N] ")
		answer, _ := bufio.NewReader(io.LimitReader(d.Stdin, 100)).ReadString('\n') // no answer is a no
		if answer = strings.ToLower(strings.TrimSpace(answer)); answer != "y" && answer != "yes" {
			fmt.Fprintln(d.Stdout, "No changes made.")
			return ExitOK
		}
	}
	msg, err = d.Updates.InstallUpdate(ctx, u.New)
	return report(d, msg, err)
}
