// Package assets embeds CloudVault's Linux desktop, manual page, and shell
// completion assets so the single binary installs consistent files everywhere.
package assets

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed cloudvault.1
var manPage []byte

//go:embed cloudvault.svg
var iconSVG []byte

// ManPage returns the embedded cloudvault(1) roff manual page.
func ManPage() []byte {
	out := make([]byte, len(manPage))
	copy(out, manPage)
	return out
}

// IconSVG returns the embedded scalable hicolor SVG icon.
func IconSVG() []byte {
	out := make([]byte, len(iconSVG))
	copy(out, iconSVG)
	return out
}

// DesktopEntry renders the Freedesktop .desktop launcher pointing to execPath.
func DesktopEntry(execPath string) []byte {
	clean := strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(strings.TrimSpace(execPath))
	if clean == "" {
		clean = "cloudvault"
	}
	if strings.ContainsAny(clean, " \t\"") {
		clean = `"` + strings.ReplaceAll(clean, `"`, `\"`) + `"`
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=CloudVault
GenericName=Personal Cloud Storage
Comment=Manage CloudVault self-hosted file storage and Tailscale mesh
Exec=%s
Icon=cloudvault
Terminal=true
Categories=Network;FileTools;System;
Keywords=cloud;storage;files;nas;tailscale;vault;
StartupNotify=false
`, clean)
	return []byte(content)
}
