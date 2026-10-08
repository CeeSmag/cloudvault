package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// CloudVault has no built-in password: until one is set (first run, or
// after "Reset All Settings") the server refuses to start and the dashboard
// asks for a new one before doing anything else.

const minMasterPasswordLen = 8

var errSetupAborted = errors.New("no master password was set")

// ensureMasterPassword runs the first-time setup when cfg has no master
// password. It saves the new password (reporting a failed save).
func ensureMasterPassword(cfg *Config, reader *bufio.Reader, out io.Writer) error {
	if cfg.MasterPassword != "" {
		return nil
	}
	fmt.Fprintf(out, "\n%sCloudVault first-time setup%s\n", ansiBrightCyan, ansiReset)
	fmt.Fprintln(out, "Create the master password for the web app (at least 8 characters).")
	fmt.Fprintln(out, "CloudVault does not serve any files until it is set.")
	for attempt := 0; attempt < 5; attempt++ {
		p1, err := readSecret(reader, out, "\nNew master password: ")
		if err != nil {
			return errSetupAborted
		}
		if len([]rune(p1)) < minMasterPasswordLen {
			fmt.Fprintf(out, "%s✗ Use at least %d characters.%s\n", ansiBrightRed, minMasterPasswordLen, ansiReset)
			continue
		}
		p2, err := readSecret(reader, out, "Repeat the password: ")
		if err != nil {
			return errSetupAborted
		}
		if p1 != p2 {
			fmt.Fprintf(out, "%s✗ The passwords do not match. Try again.%s\n", ansiBrightRed, ansiReset)
			continue
		}
		cfg.MasterPassword = p1
		if err := saveConfig(cfg); err != nil {
			cfg.MasterPassword = ""
			return fmt.Errorf("could not save the config file %s: %w", configFilePath(), err)
		}
		fmt.Fprintf(out, "%s✓ Master password saved.%s\n", ansiBrightGreen, ansiReset)
		return nil
	}
	return errSetupAborted
}

// stdinIsTerminal is a variable so tests can feed input through a reader.
var stdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// readSecret reads a line without echo when stdin is a terminal.
func readSecret(reader *bufio.Reader, out io.Writer, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	if reader.Buffered() == 0 && stdinIsTerminal() {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(out)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
