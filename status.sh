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
TS_JSON=$(curl -s http://127.0.0.1:8080/api/system/tailscale 2>/dev/null)
if [ -n "$TS_JSON" ] && echo "$TS_JSON" | grep -q '"enabled":true'; then
    IS_CONN=$(echo "$TS_JSON" | grep -o '"connected":[^,]*' | cut -d: -f2)
    TS_IP=$(echo "$TS_JSON" | grep -o '"ip":"[^"]*"' | cut -d'"' -f4)
    TS_URL=$(echo "$TS_JSON" | grep -o '"serve_url":"[^"]*"' | cut -d'"' -f4)
    TS_DNS=$(echo "$TS_JSON" | grep -o '"magic_dns":"[^"]*"' | cut -d'"' -f4)
    AUTH_URL=$(echo "$TS_JSON" | grep -o '"auth_url":"[^"]*"' | cut -d'"' -f4)
    if [ "$IS_CONN" = "true" ]; then
        echo "● Embedded Tailscale : CONNECTED (tsnet)"
        echo "● Tailscale IP       : $TS_IP"
        echo "● MagicDNS Node      : $TS_DNS"
        echo "● Remote URL         : $TS_URL"
    else
        echo "● Embedded Tailscale : PENDING AUTH / CONNECTING (tsnet)"
        [ -n "$TS_IP" ] && echo "● State              : $TS_IP"
        [ -n "$AUTH_URL" ] && echo "● Login URL          : $AUTH_URL"
    fi
else
    TS_STATE=$(tailscale status --json 2>/dev/null | grep -o '"BackendState": *"[^"]*"' | cut -d'"' -f4)
    if [ "$TS_STATE" = "Running" ]; then
        echo "● Tailscale Daemon   : CONNECTED ($TS_STATE)"
    else
        echo "● Tailscale Status   : DISABLED / NOT CONNECTED"
    fi
fi

echo -e "\n==================== RECENT TRAY & APP LOGS ==============="
journalctl -u cloudvault -n 6 --no-pager -o cat 2>/dev/null
echo "==========================================================="
