package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
)

// "Reset All Settings" (dashboard → [4] → [7]) deletes the config file and the
// Tailscale identity. Stored files, the trash and the installed program or
// service are not touched.

// serverLocked is set after a reset: the running server then refuses every
// sign-in and request until CloudVault is set up again and restarted, so it
// never keeps serving with credentials that no longer exist.
var serverLocked atomic.Bool

const lockedMessage = "CloudVault was reset. Set it up again in the dashboard, then restart the service."

// settingsFiles lists the files and folders a reset deletes.
func settingsFiles() []string {
	paths := []string{getTailscaleStateDir()}
	home := getUserHome()
	if home != "" && home != "/home" {
		paths = append(paths,
			filepath.Join(home, ".config", "couldvault-config.json"),
			filepath.Join(home, ".config", "cloudvault-config.json"))
	}
	if p := configFilePath(); !contains(paths, p) {
		paths = append(paths, p)
	}
	return paths
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// resetAllSettingsFiles deletes the config and the Tailscale state. Every
// failure is returned (missing files are fine).
func resetAllSettingsFiles() error {
	var errs []error
	for _, p := range settingsFiles() {
		if err := os.RemoveAll(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("could not delete %s: %w", p, err))
		}
	}
	return errors.Join(errs...)
}

// handleSystemReset serves POST /api/system/reset: the running server stops
// its Tailscale node before the state is deleted, then locks itself.
func handleSystemReset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	cancelTailscaleLogin(false)
	stopEmbeddedTailscale()
	if err := resetAllSettingsFiles(); err != nil {
		serverError(w, r, "Could not reset all settings", err)
		return
	}
	serverLocked.Store(true)
	LogWarn("SYSTEM", "All settings were reset from the dashboard; access is locked until CloudVault is set up again and restarted")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
}
