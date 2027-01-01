// Package termstyle provides NO_COLOR- and TTY-aware ANSI terminal formatting.
package termstyle

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	Reset       = "\033[0m"
	Bold        = "\033[1m"
	Dim         = "\033[2m"
	BrightCyan  = "\033[1;36m"
	BrightGreen = "\033[1;32m"
	Green       = "\033[38;2;46;204;113m"
	NeonGreen   = "\033[38;2;48;209;88m"
	Cyan        = "\033[38;2;100;210;255m"
	Yellow      = "\033[38;2;241;196;15m"
	Red         = "\033[38;2;231;76;60m"
	White       = "\033[38;2;255;255;255m"
	Border      = "\033[38;2;72;72;74m"
)

// Enabled reports whether ANSI colors should be emitted to w.
// Honors NO_COLOR (https://no-color.org/), TERM=dumb, and non-TTY writers.
func Enabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") {
		return false
	}
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return false
	}
	fi, err := f.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

// Code returns code when colors are enabled for w, or "" otherwise.
func Code(w io.Writer, code string) string {
	if !Enabled(w) {
		return ""
	}
	return code
}

// Paint wraps text with code + Reset when colors are enabled for w.
func Paint(w io.Writer, code, text string) string {
	if !Enabled(w) || code == "" {
		return text
	}
	return code + text + Reset
}

// Step says to whoever follows some work that it goes on with name, and what comes after that as
// far as it is known: a dashboard shows the steps, and everybody else gets a line.
func Step(w io.Writer, name string, next ...string) {
	if steps, ok := w.(interface{ Step(string, ...string) }); ok {
		steps.Step(name, next...)
		return
	}
	fmt.Fprintf(w, "%s...\n", name)
}
