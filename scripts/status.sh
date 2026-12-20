#!/usr/bin/env bash
set -euo pipefail

echo "==================== CLOUDVAULT STATUS ===================="
if systemctl is-active --quiet cloudvault 2>/dev/null; then
    echo "● CloudVault Service : ACTIVE (Running)"
else
    echo "● CloudVault Service : INACTIVE"
fi

PING_JSON="$(curl -sf --max-time 2 http://127.0.0.1:8080/api/ping 2>/dev/null || true)"
if [ -n "$PING_JSON" ]; then
    VERSION="$(printf '%s' "$PING_JSON" | jq -r '.version // "unknown"' 2>/dev/null || echo "unknown")"
    echo "● Local Web Endpoint : http://127.0.0.1:8080 (OK, version $VERSION)"
else
    HTTP_CODE="$(curl -s --max-time 2 -o /dev/null -w "%{http_code}" http://127.0.0.1:8080/ || echo "Connection Failed")"
    echo "● Local Web Endpoint : http://127.0.0.1:8080 (HTTP $HTTP_CODE)"
fi

echo -e "\n==================== TAILSCALE STATUS ====================="
if command -v tailscale >/dev/null 2>&1; then
    TS_STATE="$(tailscale status --json 2>/dev/null | jq -r '.BackendState // empty' 2>/dev/null || true)"
    if [ "$TS_STATE" = "Running" ]; then
        echo "● Tailscale Daemon   : CONNECTED ($TS_STATE)"
    elif [ -n "$TS_STATE" ]; then
        echo "● Tailscale Daemon   : $TS_STATE"
    else
        echo "● Tailscale Status   : Use the CloudVault dashboard for embedded tsnet status"
    fi
else
    echo "● Tailscale Status   : Use the CloudVault dashboard for embedded tsnet status"
fi

echo -e "\n==================== RECENT APP LOGS ==============="
journalctl -u cloudvault -n 6 --no-pager -o cat 2>/dev/null || true
echo "==========================================================="
