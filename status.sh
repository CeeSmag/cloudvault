#!/usr/bin/env bash

echo "==================== CLOUDVAULT STATUS ===================="
if systemctl is-active --quiet cloudvault; then
    echo "● CloudVault Service : ACTIVE (Running)"
else
    echo "● CloudVault Service : INACTIVE"
fi

HTTP_CODE=$(curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:8080/ || echo "Connection Failed")
echo "● Local Web Endpoint : http://127.0.0.1:8080 (HTTP $HTTP_CODE)"

echo -e "\n==================== TAILSCALE STATUS ====================="
TS_STATE=$(tailscale status --json 2>/dev/null | grep -o '"BackendState": *"[^"]*"' | cut -d'"' -f4)
if [ "$TS_STATE" = "Running" ]; then
    echo "● Tailscale Daemon   : CONNECTED ($TS_STATE)"
else
    echo "● Tailscale Daemon   : DISCONNECTED (${TS_STATE:-Offline})"
fi

echo -e "\n--- Tailscale Serve (HTTPS Proxy) ---"
tailscale serve status 2>/dev/null || echo "Tailscale serve is not active."

echo -e "\n--- Tailscale Mesh Devices ---"
tailscale status 2>/dev/null

echo -e "\n==================== RECENT TRAY & APP LOGS ==============="
journalctl -u cloudvault -n 6 --no-pager -o cat 2>/dev/null
echo "==========================================================="
