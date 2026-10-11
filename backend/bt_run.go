package main

// Starting and leaving the Bubble Tea dashboard.
//
// The order here matters. Before the program starts, the privileged helpers
// are switched to `sudo -n` (a password prompt would draw over the frame) and
// the standard logger is diverted into the log buffer (a library writing to
// stdout would do the same). After it quits, both are put back before
// anything prints, and only then does the uninstaller - the one thing that
// outlives the dashboard - get to run, in a terminal that is its own again.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// runBubbleDashboard opens the dashboard and does whatever the user asked for
// on the way out.
func runBubbleDashboard(cfg *Config) {
	restoreSudo := useNonInteractiveSudo()
	restoreLog := btCaptureLogging()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	b := newRealBackend(cfg)
	b.Start(ctx)

	m := newBTModel(b)
	final, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()

	// Let the collectors and the update subscription stop before anything
	// else; the terminal is already restored by Bubble Tea at this point.
	close(m.done)
	cancel()
	restoreSudo()
	restoreLog()

	if last, ok := final.(*btModel); ok && last != nil {
		m = last
	}
	if err != nil && !errors.Is(err, tea.ErrInterrupted) && !errors.Is(err, tea.ErrProgramKilled) {
		fmt.Fprintf(os.Stderr, "The dashboard stopped with an error: %v\n", err)
	}
	if m.exitMsg != "" {
		fmt.Println(m.exitMsg)
	}
	if m.exit == btExitUninstall {
		current := b.Config()
		runFullUninstall(&current, m.deleteStorage)
	}
}

// btStructuredLine matches a line the app has already put in the log buffer
// through its own logger, so capturing the standard logger does not record it
// twice.
var btStructuredLine = regexp.MustCompile(`\[(DEBUG|INFO|WARN|ERROR)\]\[`)

// btLogSink collects whatever the standard logger is given, so a library that
// logs cannot print over the frame. The lines show up in Diagnostics → Live
// Logs instead.
type btLogSink struct{}

func (btLogSink) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line == "" || btStructuredLine.MatchString(line) {
			continue
		}
		GlobalLogBuffer.Add(LogEntry{Level: LevelInfo, Category: "LOG", Message: line})
	}
	return len(p), nil
}

// btCaptureLogging diverts the standard logger and returns a function that
// puts it back.
func btCaptureLogging() func() {
	prev := log.Writer()
	log.SetOutput(btLogSink{})
	return func() { log.SetOutput(prev) }
}
