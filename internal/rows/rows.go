// Package rows names rows of the dashboard in the messages of the packages below
// it. Those know neither the number that a row has nor who reads the message: the
// dashboard writes {row:restart} as "[8] Restart CloudVault", and everybody else has
// Plain say it in other words.
package rows

import (
	"maps"
	"regexp"
	"slices"
)

// The rows that messages name.
const (
	Password    = "{row:password}"
	Folder      = "{row:folder}"
	Start       = "{row:start}"
	Boot        = "{row:boot}"
	Listen      = "{row:network.listen}"
	Firewall    = "{row:network.firewall}"
	Login       = "{row:tailscale.login}"
	Restart     = "{row:restart}"
	Webapp      = "{row:webapp}"
	Update      = "{row:update}"
	Diagnostics = "{row:diagnostics}"
)

// plain is what to use instead of each row where there is no dashboard: a command,
// or the way to the row.
var plain = map[string]string{
	"password":         "Master Password in the dashboard",
	"folder":           "Files Folder in the dashboard",
	"start":            "cloudvault start",
	"boot":             "cloudvault service boot on",
	"network.listen":   "At Home in the dashboard",
	"network.firewall": "At Home in the dashboard",
	"tailscale.login":  "Away From Home in the dashboard",
	"restart":          "cloudvault restart",
	"webapp":           "cloudvault webapp install",
	"update":           "cloudvault update",
	"diagnostics":      "cloudvault logs",
}

var name = regexp.MustCompile(`\{row:([^{}]+)\}`)

// Named is message with each row in it written as ref does, which takes its ID.
func Named(message string, ref func(id string) string) string {
	return name.ReplaceAllStringFunc(message, func(s string) string { return ref(name.FindStringSubmatch(s)[1]) })
}

// Plain is message for somebody who is not in the dashboard.
func Plain(message string) string {
	return Named(message, func(id string) string { return plain[id] })
}

// IDs lists the rows that messages name.
func IDs() []string { return slices.Sorted(maps.Keys(plain)) }
