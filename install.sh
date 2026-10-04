#!/usr/bin/env bash
# ==============================================================================
# CloudVault - Universal Setup & Installation Script for Arch Linux & CachyOS
# Works dynamically for any user, device, and home directory.
# ==============================================================================
set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# Color constants
BOLD="\033[1m"
CYAN="\033[36m"
GREEN="\033[32m"
YELLOW="\033[33m"
RED="\033[31m"
RESET="\033[0m"

echo -e "${BOLD}${CYAN}"
echo "=================================================================="
echo "    CloudVault Universal Setup & Installer for Arch / CachyOS    "
echo "=================================================================="
echo -e "${RESET}"

# 1. Detect Operating System & Distribution
if [ -f /etc/os-release ]; then
    . /etc/os-release
    echo -e "Detected OS: ${GREEN}${PRETTY_NAME:-$NAME}${RESET}"
else
    echo -e "${YELLOW}Warning: /etc/os-release not found. Assuming Linux.${RESET}"
fi

# 2. Check for Go Compiler
if ! command -v go &>/dev/null; then
    echo -e "${RED}Error: Go compiler is not installed.${RESET}"
    echo "To install Go on Arch Linux / CachyOS, run:"
    echo "  sudo pacman -S --needed go"
    echo ""
    read -rp "Would you like to install Go now via pacman? [y/N]: " install_go
    if [[ "$install_go" =~ ^[Yy]$ ]]; then
        sudo pacman -S --needed go
    else
        echo "Please install Go and rerun this script."
        exit 1
    fi
fi
echo -e "Go Version: ${GREEN}$(go version)${RESET}"

# 3. Optional Components Check
echo ""
echo "Checking optional system components..."
if command -v tailscale &>/dev/null; then
    echo -e "  Tailscale:    ${GREEN}Installed${RESET}"
else
    echo -e "  Tailscale:    ${YELLOW}Not installed (optional for remote mesh access)${RESET}"
    echo "                Install later with: sudo pacman -S tailscale"
fi

if command -v notify-send &>/dev/null || command -v kdialog &>/dev/null; then
    echo -e "  Notification: ${GREEN}Desktop notifier available${RESET}"
else
    echo -e "  Notification: ${YELLOW}No desktop notifier found (optional: sudo pacman -S libnotify)${RESET}"
fi

# 4. Build CloudVault
echo ""
echo -e "${BOLD}Building CloudVault binary...${RESET}"
go build -v -ldflags="-s -w" -o cloudvault .
chmod 0755 cloudvault
echo -e "${GREEN}CloudVault built successfully!${RESET}"

# 5. Initialize Default Configuration
if [ ! -f config.json ]; then
    echo "Creating default configuration (config.json)..."
    cat <<EOF > config.json
{
  "master_password": "change-me",
  "listen_addr": "127.0.0.1:8080",
  "storage_dir": "./storage",
  "trash_dir": "./storage/.trash",
  "max_upload_mb": 5000,
  "trash_ttl_days": 30,
  "tray_enabled": true
}
EOF
    chmod 0644 config.json
    echo -e "${GREEN}Created config.json${RESET}"
fi

# Ensure default storage folders exist with proper permissions
mkdir -p storage/.trash
chmod 0755 storage storage/.trash

# 6. Install Command to User and System PATH
echo ""
echo "Configuring command PATH symlinks..."

# User PATH (~/.local/bin)
USER_BIN="$HOME/.local/bin"
mkdir -p "$USER_BIN"
ln -sf "$SCRIPT_DIR/cloudvault" "$USER_BIN/cloudvault"
echo -e "  Linked: ${GREEN}$USER_BIN/cloudvault${RESET}"

# System PATH (/usr/local/bin) if permissions allow or via sudo
if [ -w /usr/local/bin ]; then
    ln -sf "$SCRIPT_DIR/cloudvault" /usr/local/bin/cloudvault
    echo -e "  Linked: ${GREEN}/usr/local/bin/cloudvault${RESET}"
else
    if command -v sudo &>/dev/null; then
        echo "Creating system-wide symlink in /usr/local/bin (requires sudo)..."
        sudo ln -sf "$SCRIPT_DIR/cloudvault" /usr/local/bin/cloudvault || true
        echo -e "  Linked: ${GREEN}/usr/local/bin/cloudvault${RESET}"
    fi
fi

echo ""
echo -e "${BOLD}${GREEN}Installation Complete!${RESET}"
echo -e "You can run CloudVault from any terminal by typing: ${CYAN}cloudvault${RESET}"
echo ""

# 7. Next Actions Menu
echo "What would you like to do next?"
echo "  [1] Launch CloudVault Setup & Monitoring Dashboard (Recommended)"
echo "  [2] Configure & Enable CloudVault systemd service on startup"
echo "  [3] Run Automated Test Suite (./test_server.sh)"
echo "  [4] Exit"
read -rp "Select an option [1-4, default 1]: " next_action

case "$next_action" in
    2)
        echo ""
        "$SCRIPT_DIR/cloudvault" --dashboard
        ;;
    3)
        echo ""
        "$SCRIPT_DIR/test_server.sh"
        ;;
    4)
        echo "Done."
        ;;
    *)
        echo ""
        "$SCRIPT_DIR/cloudvault"
        ;;
esac
