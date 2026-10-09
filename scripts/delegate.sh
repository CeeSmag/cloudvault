#!/usr/bin/env bash
set -euo pipefail

# Hand a task to another AI CLI and print only its short final reply.
# Usage: scripts/delegate.sh [--remote] [--claude] [--edit] [--lines N] "task"
#   --remote   run in the VaultDrive repo on the other PC (over ssh)
#   --claude   use `claude -p` instead of Gemini (`agy -p`)
#   --edit     allow file edits (default: read-only / plan mode)
#   --lines N  ask for a final reply of at most N lines (default 15)
# The caller reviews the result with `git diff`; the delegate never commits.
HOST="${VAULTDRIVE_SSH_HOST:-vaultpc}"
REMOTE_DIR="${VAULTDRIVE_REMOTE_DIR:-~/Documents/vaultdrive-linux}"
REMOTE=0 TOOL=agy EDIT=0 LINES=15

while [ $# -gt 1 ]; do
  case "$1" in
    --remote) REMOTE=1 ;;
    --claude) TOOL=claude ;;
    --edit) EDIT=1 ;;
    --lines) LINES="$2"; shift ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done
[ $# -eq 1 ] || { sed -n '4,10p' "$0" >&2; exit 2; }

PROMPT="$1

Rules: read HANDOFF.md and CLAUDE.md first if they exist. Do not commit, push, use sudo, or touch the real config, service or mount. End with a reply of at most $LINES lines: what you did or found, files changed, and anything you are unsure about. No code listings in the reply."

if [ "$TOOL" = agy ]; then
  if [ $EDIT -eq 1 ]; then CMD='agy --mode accept-edits -p'; else CMD='agy --mode plan -p'; fi
else
  if [ $EDIT -eq 1 ]; then CMD='claude --permission-mode acceptEdits -p'; else CMD='claude --permission-mode plan -p'; fi
fi

if [ $REMOTE -eq 1 ]; then
  # The remote login shell is fish, so run through bash; the prompt goes over stdin.
  printf '%s' "$PROMPT" | ssh -o BatchMode=yes "$HOST" "bash -lc 'cd $REMOTE_DIR && $CMD \"\$(cat)\"'"
else
  cd "$(dirname "${BASH_SOURCE[0]}")/.."
  $CMD "$PROMPT"
fi
