package system

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cloudvault/internal/assets"
	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
)

// InstallUserAssets installs CloudVault's man page, Freedesktop .desktop
// entry, scalable SVG icon, and bash/zsh/fish shell completions into the
// current user's XDG data/config directories (no sudo required).
func InstallUserAssets(execPath string) error {
	var errs []error
	writeAsset := func(dst string, data []byte) {
		if dst == "" {
			return
		}
		if err := fsatomic.WriteFileAtomicMkdir(dst, data, 0o644, 0o755); err != nil {
			errs = append(errs, fmt.Errorf("installing %s: %w", dst, err))
		}
	}

	if manDir := config.ManDir(false); manDir != "" {
		writeAsset(filepath.Join(manDir, "cloudvault.1"), assets.ManPage())
	}
	if desktopDir := config.DesktopDir(false); desktopDir != "" {
		writeAsset(filepath.Join(desktopDir, "cloudvault.desktop"), assets.DesktopEntry(execPath))
	}
	if iconDir := config.IconDir(false); iconDir != "" {
		writeAsset(filepath.Join(iconDir, "cloudvault.svg"), assets.IconSVG())
	}
	for _, sh := range assets.SupportedShells() {
		if p := config.CompletionPath(sh, false); p != "" {
			if script, err := assets.Completion(sh); err == nil {
				writeAsset(p, []byte(script))
			}
		}
	}
	return errors.Join(errs...)
}

// RemoveUserAssets deletes CloudVault's user-scoped man page, desktop entry,
// icon, and shell completions. Missing files are ignored.
func RemoveUserAssets() {
	for _, p := range userAssetPaths() {
		// Best-effort cleanup during uninstall; missing paths are expected.
		_ = os.Remove(p)
	}
}

func userAssetPaths() []string {
	var paths []string
	if d := config.ManDir(false); d != "" {
		paths = append(paths, filepath.Join(d, "cloudvault.1"))
	}
	if d := config.DesktopDir(false); d != "" {
		paths = append(paths, filepath.Join(d, "cloudvault.desktop"))
	}
	if d := config.IconDir(false); d != "" {
		paths = append(paths, filepath.Join(d, "cloudvault.svg"))
	}
	for _, sh := range assets.SupportedShells() {
		if p := config.CompletionPath(sh, false); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// InstallSystemAssets installs CloudVault's man page, desktop entry, icon, and
// shell completions into /usr/local/share via the provided privileged runner.
func InstallSystemAssets(execPath string, run func(...string) error) error {
	if run == nil {
		return errors.New("privileged command runner is required")
	}
	tmpDir, err := os.MkdirTemp("", "cloudvault-assets-*")
	if err != nil {
		return fmt.Errorf("creating staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	type pair struct {
		name string
		dst  string
		data []byte
	}
	items := []pair{
		{"cloudvault.1", filepath.Join(config.ManDir(true), "cloudvault.1"), assets.ManPage()},
		{"cloudvault.desktop", filepath.Join(config.DesktopDir(true), "cloudvault.desktop"), assets.DesktopEntry(execPath)},
		{"cloudvault.svg", filepath.Join(config.IconDir(true), "cloudvault.svg"), assets.IconSVG()},
	}
	for _, sh := range assets.SupportedShells() {
		if script, err := assets.Completion(sh); err == nil {
			items = append(items, pair{
				name: "completion-" + sh,
				dst:  config.CompletionPath(sh, true),
				data: []byte(script),
			})
		}
	}

	var errs []error
	for _, item := range items {
		staged := filepath.Join(tmpDir, item.name)
		if err := os.WriteFile(staged, item.data, 0o644); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := run("install", "-Dm644", staged, item.dst); err != nil {
			errs = append(errs, fmt.Errorf("installing %s: %w", item.dst, err))
		}
	}
	return errors.Join(errs...)
}

// RemoveSystemAssets removes system-wide assets from /usr/local/share via run.
func RemoveSystemAssets(run func(...string) error) {
	if run == nil {
		return
	}
	paths := []string{
		filepath.Join(config.ManDir(true), "cloudvault.1"),
		filepath.Join(config.DesktopDir(true), "cloudvault.desktop"),
		filepath.Join(config.IconDir(true), "cloudvault.svg"),
	}
	for _, sh := range assets.SupportedShells() {
		if p := config.CompletionPath(sh, true); p != "" {
			paths = append(paths, p)
		}
	}
	args := append([]string{"rm", "-f"}, paths...)
	// Best-effort cleanup during uninstall.
	_ = run(args...)
}
