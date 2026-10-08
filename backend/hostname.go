package main

import (
	"errors"
	"fmt"
	"strings"
)

// VaultDrive clients find the server by looking for a Tailscale device whose
// name starts with this prefix, so every hostname CloudVault uses keeps it.
// The user only chooses an optional suffix: "" -> "cloudvault",
// "office" -> "cloudvault-office".
const tailscaleHostnamePrefix = "cloudvault"

// maxHostnameLen is the DNS label limit Tailscale applies to device names.
const maxHostnameLen = 63

var errHostnameEmpty = errors.New("the name has no usable characters (use letters, digits and \"-\")")

// normalizeHostname turns user input (a suffix, or a full name) into a valid
// hostname that starts with the "cloudvault" prefix. It is the single place
// the rule is enforced: the dashboard, the API and loadConfig all use it.
//
//   - "" or "-"           -> "cloudvault"
//   - "Office PC"         -> "cloudvault-office-pc"
//   - "cloudvault-office" -> "cloudvault-office" (prefix typed anyway is not doubled)
//
// Input is lower-cased; spaces, dots and underscores become "-"; other
// characters are dropped; repeated and outer "-" are removed.
func normalizeHostname(input string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(input))
	if raw == "" || raw == "-" {
		return tailscaleHostnamePrefix, nil
	}

	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == ' ', r == '.', r == '_', r == '\t':
			b.WriteByte('-')
		}
	}
	s := collapseDashes(b.String())

	hadPrefix := false
	if strings.HasPrefix(s, tailscaleHostnamePrefix) {
		s = strings.Trim(s[len(tailscaleHostnamePrefix):], "-")
		hadPrefix = true
	}
	if s == "" {
		if hadPrefix {
			return tailscaleHostnamePrefix, nil
		}
		return "", errHostnameEmpty
	}

	full := tailscaleHostnamePrefix + "-" + s
	if len(full) > maxHostnameLen {
		return "", fmt.Errorf("the name is too long: %q is %d characters, the limit is %d", full, len(full), maxHostnameLen)
	}
	return full, nil
}

// hostnameSuffix returns the part after "cloudvault-" ("" for plain "cloudvault").
func hostnameSuffix(full string) string {
	return strings.TrimPrefix(strings.TrimPrefix(full, tailscaleHostnamePrefix), "-")
}

func collapseDashes(s string) string {
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return strings.Trim(s, "-")
}
