package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"cloudvault/internal/system"
)

func cmdWebapp(ctx context.Context, args []string, d Deps) int {
	do := map[string]func(context.Context) (string, error){"install": d.InstallWebapp, "remove": d.RemoveWebapp}[strings.Join(args, " ")]
	if do == nil {
		fmt.Fprintln(d.Stderr, "Usage: cloudvault webapp <install|remove>")
		return ExitUsage
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP) // so that nothing is left behind
	defer stop()
	system.TaskOutput = func(context.Context) io.Writer { return d.Stdout }
	msg, err := do(ctx)
	return report(d, msg, err)
}
