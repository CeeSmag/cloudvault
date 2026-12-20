#!/usr/bin/env bash
set -euo pipefail

# End-to-end smoke test against a freshly started server.
# Usage: scripts/smoke-test.sh   (expects scripts/build.sh to have run)
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${CLOUDVAULT_BIN:-$ROOT/cloudvault}"
PORT="${CLOUDVAULT_TEST_PORT:-8765}"
PASSWORD="test-password"
TEST_BASE="$(mktemp -d)"
TEST_DIR="$TEST_BASE/test_storage"
COOKIE_JAR="$TEST_BASE/cookies.txt"

# Clean up previous test storage if exists
rm -rf "$TEST_DIR" "$COOKIE_JAR"

# The server keeps at least 500 MB of the disk free (the smallest reserve),
# so a temporary folder with less room could not take a single upload.
free_kb="$(df -Pk "$TEST_BASE" | awk 'NR==2 {print $4}')"
if [ "${free_kb:-0}" -lt $((600 * 1024)) ]; then
    echo "smoke-test: the temporary folder has only $((free_kb / 1024)) MB free; at least 600 MB are needed" >&2
    exit 1
fi

# Isolate the Unix control socket from the host's live XDG_RUNTIME_DIR.
export XDG_RUNTIME_DIR="$TEST_BASE/run"
mkdir -m 700 "$XDG_RUNTIME_DIR"

# Start CloudVault server in background. The test storage lives under a temp
# HOME (often a small tmpfs), so the reserve is the smallest one allowed.
"$BIN" --no-install --password "$PASSWORD" --addr "127.0.0.1:$PORT" --dir "$TEST_DIR" --trash-dir "$TEST_DIR/.trash" --disk-reserve 500MB &
SERVER_PID=$!

cleanup() {
    echo "Stopping test server (PID $SERVER_PID)..."
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
    rm -rf "$TEST_BASE"
}
trap cleanup EXIT

BASE_URL="http://127.0.0.1:$PORT"
READY=0
for _ in $(seq 1 40); do
    if curl -sf "$BASE_URL/api/ping" >/dev/null 2>&1; then
        READY=1
        break
    fi
    sleep 0.1
done
if [ "$READY" -ne 1 ]; then
    echo "FAIL: server did not become ready at $BASE_URL/api/ping" >&2
    exit 1
fi

echo "=== 1. Test Static UI Delivery ==="
HTTP_CODE=$(curl -s -o /dev/null -w "%{http_code}" "$BASE_URL/")
if [ "$HTTP_CODE" -ne 200 ]; then
    echo "FAIL: UI not served with 200, got $HTTP_CODE"
    exit 1
fi
echo "PASS: Static UI root served with 200 OK"

echo "=== 2. Test Unauthenticated API Access (Should be 401) ==="
HTTP_CODE=$(curl -s -o /dev/null -w "%{http_code}" "$BASE_URL/api/fs/list?path=/")
if [ "$HTTP_CODE" -ne 401 ]; then
    echo "FAIL: Expected 401, got $HTTP_CODE"
    exit 1
fi
echo "PASS: Protected API correctly denied with 401"

echo "=== 3. Test Invalid Password Login ==="
HTTP_CODE=$(curl -s -o /dev/null -w "%{http_code}" -X POST -H "Content-Type: application/json" -d '{"password":"wrong"}' "$BASE_URL/api/login")
if [ "$HTTP_CODE" -ne 401 ]; then
    echo "FAIL: Expected 401 for wrong password, got $HTTP_CODE"
    exit 1
fi
echo "PASS: Incorrect password correctly denied with 401"

echo "=== 4. Test Valid Login, Session Cookie, and Bearer Token ==="
LOGIN_RES=$(curl -s -c "$COOKIE_JAR" -X POST -H "Content-Type: application/json" -d "{\"password\":\"$PASSWORD\"}" "$BASE_URL/api/login")
echo "Login Response: $LOGIN_RES"
if ! grep -q "cv_session" "$COOKIE_JAR"; then
    echo "FAIL: cv_session cookie not set"
    exit 1
fi
if ! grep -q '"token":' <<<"$LOGIN_RES"; then
    echo "FAIL: token not returned in login JSON body for desktop clients"
    exit 1
fi
TOKEN=$(echo "$LOGIN_RES" | grep -o '"token":"[^"]*"' | cut -d'"' -f4)
echo "PASS: Session cookie cv_session and Bearer token successfully issued"

echo "=== 4b. Test Bearer Token Authentication (Desktop Client Flow) ==="
BEARER_RES=$(curl -s -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/fs/list?path=/")
if [ "$BEARER_RES" != "[]" ]; then
    echo "FAIL: Bearer token auth failed, got: $BEARER_RES"
    exit 1
fi
echo "PASS: Desktop client Bearer token authentication verified"

echo "=== 5. Test Authenticated Directory Listing ==="
LIST_RES=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/fs/list?path=/")
echo "Initial Root Listing: $LIST_RES"
if [ "$LIST_RES" != "[]" ]; then
    echo "FAIL: Expected empty initial listing, got $LIST_RES"
    exit 1
fi
echo "PASS: Directory listing works"

echo "=== 6. Test New Folder Creation (/api/fs/new) ==="
NEW_DIR_RES=$(curl -s -b "$COOKIE_JAR" -X POST -H "Content-Type: application/json" -d '{"path":"/Documents","type":"directory"}' "$BASE_URL/api/fs/new")
echo "New Folder Response: $NEW_DIR_RES"
if ! [ -d "$TEST_DIR/Documents" ]; then
    echo "FAIL: Directory Documents was not created on disk"
    exit 1
fi
echo "PASS: New folder created successfully"

echo "=== 7. Test New Text File Creation and Content Save ==="
NEW_FILE_RES=$(curl -s -b "$COOKIE_JAR" -X POST -H "Content-Type: application/json" -d '{"path":"/Documents/sample.txt","type":"file","content":"Hello CloudVault!"}' "$BASE_URL/api/fs/new")
echo "New File Response: $NEW_FILE_RES"
CONTENT=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/fs/content?path=/Documents/sample.txt")
if [ "$CONTENT" != "Hello CloudVault!" ]; then
    echo "FAIL: Content mismatch, got: $CONTENT"
    exit 1
fi
echo "PASS: Text file content verified: $CONTENT"

echo "=== 8. Test Multipart File Upload with Timestamp Preservation ==="
TEMP_UPLOAD="$TEST_BASE/upload_test.txt"
echo "Uploaded via multipart with mtime" > "$TEMP_UPLOAD"
CLIENT_MTIME="1600000000000" # Wed Sep 13 2020
UPLOAD_RES=$(curl -s -b "$COOKIE_JAR" -X POST \
    -F "path=/Documents" \
    -F "files=@$TEMP_UPLOAD;filename=uploaded.txt" \
    -F "mtimes=$CLIENT_MTIME" \
    "$BASE_URL/api/fs/upload")
echo "Upload Response: $UPLOAD_RES"
rm -f "$TEMP_UPLOAD"

UPLOADED_MTIME=$(stat -c %Y "$TEST_DIR/Documents/uploaded.txt")
if [ "$UPLOADED_MTIME" -ne 1600000000 ]; then
    echo "FAIL: Uploaded mtime $UPLOADED_MTIME != 1600000000"
    exit 1
fi
echo "PASS: Multipart upload with mtime preservation verified ($UPLOADED_MTIME)"

echo "=== 9. Test Copy Item (/api/fs/copy) ==="
COPY_RES=$(curl -s -b "$COOKIE_JAR" -X POST -H "Content-Type: application/json" -d '{"src":"/Documents/uploaded.txt","dest":"/Documents/uploaded_copy.txt"}' "$BASE_URL/api/fs/copy")
echo "Copy Response: $COPY_RES"
if ! [ -f "$TEST_DIR/Documents/uploaded_copy.txt" ]; then
    echo "FAIL: Copied file not found"
    exit 1
fi
echo "PASS: Copy file verified"

echo "=== 10. Test Move/Cut Item (/api/fs/cut) ==="
CUT_RES=$(curl -s -b "$COOKIE_JAR" -X POST -H "Content-Type: application/json" -d '{"src":"/Documents/uploaded_copy.txt","dest":"/Documents/uploaded_moved.txt"}' "$BASE_URL/api/fs/cut")
echo "Cut Response: $CUT_RES"
if [ -f "$TEST_DIR/Documents/uploaded_copy.txt" ] || ! [ -f "$TEST_DIR/Documents/uploaded_moved.txt" ]; then
    echo "FAIL: Move/cut operation failed"
    exit 1
fi
echo "PASS: Move/cut file verified"

echo "=== 11. Test Raw File Streaming with HTTP Range ==="
RANGE_HEADER=$(curl -s -I -b "$COOKIE_JAR" -H "Range: bytes=0-4" "$BASE_URL/api/fs/raw?path=/Documents/sample.txt" | tr -d '\r')
if ! grep -q "206 Partial Content" <<<"$RANGE_HEADER"; then
    echo "FAIL: Range request did not return 206 Partial Content"
    echo "$RANGE_HEADER"
    exit 1
fi
PARTIAL_BODY=$(curl -s -b "$COOKIE_JAR" -H "Range: bytes=0-4" "$BASE_URL/api/fs/raw?path=/Documents/sample.txt")
if [ "$PARTIAL_BODY" != "Hello" ]; then
    echo "FAIL: Expected 'Hello', got '$PARTIAL_BODY'"
    exit 1
fi
echo "PASS: HTTP Range streaming returned 206 with correct byte slice ('Hello')"

echo "=== 12. Test Move to Trash with 30-Day TTL Manifest (/api/fs/trash) ==="
TRASH_RES=$(curl -s -b "$COOKIE_JAR" -X POST -H "Content-Type: application/json" -d '{"path":"/Documents/uploaded_moved.txt"}' "$BASE_URL/api/fs/trash")
echo "Trash Response: $TRASH_RES"
if [ -f "$TEST_DIR/Documents/uploaded_moved.txt" ]; then
    echo "FAIL: File still exists in original location after trash"
    exit 1
fi
TRASH_ITEMS=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/fs/trash")
echo "Trash Items: $TRASH_ITEMS"
TRASH_ID=$(echo "$TRASH_ITEMS" | grep -o '"id":"[^"]*' | head -1 | cut -d'"' -f4)
if [ -z "$TRASH_ID" ]; then
    echo "FAIL: No trash item ID found"
    exit 1
fi
echo "PASS: File moved to trash with ID $TRASH_ID"

echo "=== 13. Test Trash Restore (/api/fs/trash/restore) ==="
RESTORE_RES=$(curl -s -b "$COOKIE_JAR" -X POST -H "Content-Type: application/json" -d "{\"id\":\"$TRASH_ID\"}" "$BASE_URL/api/fs/trash/restore")
echo "Restore Response: $RESTORE_RES"
if ! [ -f "$TEST_DIR/Documents/uploaded_moved.txt" ]; then
    echo "FAIL: Restored file not found in original location"
    exit 1
fi
echo "PASS: File restored from trash successfully"

echo "=== 14. Test Search (/api/fs/search) ==="
SEARCH_RES=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/fs/search?query=sample&mode=file&recursive=true")
echo "Search Result: $SEARCH_RES"
if ! grep -q "sample.txt" <<<"$SEARCH_RES"; then
    echo "FAIL: Search did not return sample.txt"
    exit 1
fi
echo "PASS: Recursive search returned matching item"

echo "=== 15. Test Properties (/api/fs/properties) ==="
PROPS_RES=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/fs/properties?path=/Documents/sample.txt")
echo "Properties: $PROPS_RES"
if ! grep -q "text/plain" <<<"$PROPS_RES"; then
    echo "FAIL: Properties did not include text/plain"
    exit 1
fi
echo "PASS: File properties verified"

echo "=== 16. Test Permanent Deletion (/api/fs/permanent) ==="
DEL_RES=$(curl -s -b "$COOKIE_JAR" -X DELETE "$BASE_URL/api/fs/permanent?path=/Documents/uploaded_moved.txt")
echo "Delete Response: $DEL_RES"
if [ -f "$TEST_DIR/Documents/uploaded_moved.txt" ]; then
    echo "FAIL: File was not permanently deleted"
    exit 1
fi
echo "PASS: Permanent deletion verified"

echo "=== 17. Test System Health Diagnostics API (/api/system/health) ==="
# 1. Unauthenticated request must be denied with 401
UNAUTH_CODE=$(curl -s -o /dev/null -w "%{http_code}" "$BASE_URL/api/system/health")
if [ "$UNAUTH_CODE" -ne 401 ]; then
    echo "FAIL: Unauthenticated /api/system/health must return 401, got $UNAUTH_CODE"
    exit 1
fi
echo "PASS: Unauthenticated /api/system/health is safely blocked with 401"

# 2. Authenticated request succeeds and does not leak host OS paths
HEALTH_RES=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/system/health")
echo "Health Response: $HEALTH_RES"
if ! grep -q -E '"status":"(HEALTHY|DEGRADED)"' <<<"$HEALTH_RES"; then
    echo "FAIL: Health endpoint did not return valid status"
    exit 1
fi
if grep -q "/home/" <<<"$HEALTH_RES"; then
    echo "FAIL: Health endpoint leaked host OS path in response!"
    exit 1
fi
echo "PASS: System Health API verified (authenticated and host OS paths sanitized)"

echo "=== 18. Test Tailscale Mesh Status Endpoint (/api/system/tailscale) ==="
# 1. Unauthenticated request must be denied with 401
UNAUTH_TS=$(curl -s -o /dev/null -w "%{http_code}" "$BASE_URL/api/system/tailscale")
if [ "$UNAUTH_TS" -ne 401 ]; then
    echo "FAIL: Unauthenticated /api/system/tailscale must return 401, got $UNAUTH_TS"
    exit 1
fi
echo "PASS: Unauthenticated /api/system/tailscale is safely blocked with 401"

# 2. Authenticated request succeeds
TS_RES=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/system/tailscale")
echo "Tailscale Response: $TS_RES"
if ! grep -q '"hostname":' <<<"$TS_RES"; then
    echo "FAIL: Tailscale endpoint did not return valid JSON"
    exit 1
fi
echo "PASS: Tailscale Status API verified (authenticated)"

echo "=== 18b. Security guarantees ==="
echo "probe" > "$TEST_DIR/keep.txt"
GET_DEL=$(curl -s -o /dev/null -w "%{http_code}" -b "$COOKIE_JAR" "$BASE_URL/api/fs/permanent?path=/keep.txt")
if [ "$GET_DEL" -ne 405 ] || [ ! -f "$TEST_DIR/keep.txt" ]; then
    echo "FAIL: GET on a delete route must be rejected (got $GET_DEL)"
    exit 1
fi
echo "PASS: State-changing route rejects GET (CSRF via link)"
XSITE=$(curl -s -o /dev/null -w "%{http_code}" -b "$COOKIE_JAR" -H "Origin: https://attacker.example" \
    -H "Content-Type: application/json" -d '{"path":"/","name":"x","type":"directory"}' "$BASE_URL/api/fs/mkdir")
if [ "$XSITE" -ne 403 ]; then
    echo "FAIL: Cross-site write must be rejected with 403 (got $XSITE)"
    exit 1
fi
echo "PASS: Cross-site write rejected"
HEADERS=$(curl -s -D - -o /dev/null "$BASE_URL/")
if ! grep -qi '^content-security-policy:' <<<"$HEADERS" || grep -qi '^server:\|^x-powered-by:' <<<"$HEADERS"; then
    echo "FAIL: Expected CSP and no server-identifying headers"
    exit 1
fi
echo "PASS: Security headers present, no Server/X-Powered-By"
ERR=$(curl -s -b "$COOKIE_JAR" "$BASE_URL/api/fs/list?path=/does-not-exist")
if ! grep -q '"request_id"' <<<"$ERR" || grep -q "$TEST_DIR" <<<"$ERR"; then
    echo "FAIL: Errors must be generic JSON with a request_id: $ERR"
    exit 1
fi
echo "PASS: Generic error with request_id, no host path"

echo "=== 18c. Test Change Feed Round Trip (/api/fs/changes) ==="
PING_RES=$(curl -s "$BASE_URL/api/ping")
if ! grep -q '"changes-feed"' <<<"$PING_RES"; then
    echo "FAIL: /api/ping does not announce changes-feed"
    exit 1
fi
BOOT=$(curl -s -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/fs/changes")
echo "Bootstrap: $BOOT"
FEED_EPOCH=$(echo "$BOOT" | grep -o '"epoch":"[^"]*"' | cut -d'"' -f4)
FEED_SEQ=$(echo "$BOOT" | grep -o '"seq":[0-9]*' | cut -d: -f2)
if [ -z "$FEED_EPOCH" ] || [ -z "$FEED_SEQ" ] || ! grep -q '"events":\[\]' <<<"$BOOT"; then
    echo "FAIL: bootstrap must give an epoch, a seq and no events"
    exit 1
fi
FEED_FILE="$(mktemp)"
echo "feed round trip" > "$FEED_FILE"
# a long-poll started before the upload must be woken by it
curl -s -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/fs/changes?since=$FEED_SEQ&epoch=$FEED_EPOCH&wait=20" > "$FEED_FILE.poll" &
POLL_PID=$!
sleep 0.5
curl -s -b "$COOKIE_JAR" -X POST -F "path=/Documents" -F "files=@$FEED_FILE;filename=feed.txt" "$BASE_URL/api/fs/upload" > /dev/null
wait "$POLL_PID"
echo "Long-poll answer: $(cat "$FEED_FILE.poll")"
if ! grep -q '"op":"add"' "$FEED_FILE.poll" || ! grep -q '"path":"/Documents/feed.txt"' "$FEED_FILE.poll"; then
    echo "FAIL: the waiting request did not receive the upload's add event"
    exit 1
fi
AFTER=$(curl -s -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/fs/changes?since=$FEED_SEQ&epoch=$FEED_EPOCH")
if ! grep -q '"path":"/Documents/feed.txt"' <<<"$AFTER" || grep -q '"reset":true' <<<"$AFTER"; then
    echo "FAIL: events after since must list the upload: $AFTER"
    exit 1
fi
STALE=$(curl -s -H "Authorization: Bearer $TOKEN" "$BASE_URL/api/fs/changes?since=$FEED_SEQ&epoch=00000000000000000000000000000000")
if ! grep -q '"reset":true' <<<"$STALE"; then
    echo "FAIL: a foreign epoch must answer reset: $STALE"
    exit 1
fi
rm -f "$FEED_FILE" "$FEED_FILE.poll"
echo "PASS: Change feed: bootstrap, long-poll wake-up, events after since and reset on a foreign epoch"

echo "=== 19. Test Logout ==="
LOGOUT_RES=$(curl -s -b "$COOKIE_JAR" -c "$COOKIE_JAR" -X POST "$BASE_URL/api/logout")
echo "Logout Response: $LOGOUT_RES"
HTTP_AFTER_LOGOUT=$(curl -s -o /dev/null -w "%{http_code}" -b "$COOKIE_JAR" "$BASE_URL/api/fs/list?path=/")
if [ "$HTTP_AFTER_LOGOUT" -ne 401 ]; then
    echo "FAIL: Expected 401 after logout, got $HTTP_AFTER_LOGOUT"
    exit 1
fi
echo "PASS: Session cleared and access denied with 401 after logout"

echo ""
echo "========================================="
echo "ALL SMOKE TESTS PASSED"
echo "========================================="
