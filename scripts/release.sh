#!/usr/bin/env bash
# What a release needs besides the programs: a key, and a list that is signed with it.
#
#   scripts/release.sh key FILE            make a key: the private half goes to FILE,
#                                          the public half into internal/release/keys.pem
#   scripts/release.sh list FOLDER "NEWS"  write FOLDER/list.json about the programs in
#                                          FOLDER; a ; stands between two pieces of news
#   scripts/release.sh sign FOLDER         sign that list with the private key in $RELEASE_KEY:
#                                          FOLDER/release.txt has the signature on its first
#                                          line, and the list after it
#   scripts/release.sh check FOLDER        print what may be published: the files that the signed
#                                          list names, when they are the right ones, and the list
#
# How it is used, by whom and where the key is kept: docs/releasing.md.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
KEYS="$ROOT/internal/release/keys.pem"

fail() {
    echo "release.sh: $*" >&2
    exit 1
}

make_key() {
    [[ "$(realpath -m "$1")" != "$ROOT"/* ]] || fail "not in this folder: everything in it is published. Choose another place, such as ~/cloudvault-release.key"
    # noclobber: a key that is there is never written over
    (umask 077 && set -o noclobber && openssl genpkey -algorithm ed25519 >"$1") || fail "no key was made"
    openssl pkey -in "$1" -pubout >>"$KEYS"
    echo "The key is in $1. Show it to nobody. What to do with it: docs/releasing.md"
}

file() {
    jq -n --arg name "$1" --argjson size "$(stat -c %s "$1")" --arg sha256 "$(sha256sum "$1" | cut -d ' ' -f 1)" '$ARGS.named'
}

write_list() {
    local version amd64 arm64
    grep -q 'BEGIN PUBLIC KEY' "$KEYS" || fail "there is no key yet, so no CloudVault would take this release"
    ! grep -q '"0\{64\}"' "$ROOT/internal/release/web.go" || fail "the web app in internal/release/web.go is still the stand-in, so nobody could install it"
    version="$("$ROOT/scripts/version.sh")"
    [[ "$version" =~ ^[0-9.]+$ ]] || fail "$version is not a version to publish: something is not committed"
    cd "$1"
    amd64="$(file cloudvault-linux-amd64)"
    arm64="$(file cloudvault-linux-arm64)"
    jq -n --arg version "$version" --arg news "$2" --argjson amd64 "$amd64" --argjson arm64 "$arm64" \
        '{$version, news: ($news | split(";") | map(gsub("^\\s+|\\s+$"; "") | select(. != ""))),
          files: {"linux-amd64": $amd64, "linux-arm64": $arm64}}' >list.json
}

sign_list() {
    [[ -n "${RELEASE_KEY:-}" ]] || fail "there is no key in RELEASE_KEY; on GitHub it is a secret of the environment \"release\""
    key() { printf '%s\n' "$RELEASE_KEY"; } # printf is a part of bash: the key is in no list of processes
    local public
    public="$(openssl pkey -in <(key) -pubout)"
    [[ "$(<"$KEYS")" == *"$public"* ]] || fail "this key is not in internal/release/keys.pem, so no CloudVault would take this release"
    { openssl pkeyutl -sign -rawin -inkey <(key) -in "$1/list.json" | base64 -w 0; echo; cat "$1/list.json"; } >"$1/release.txt"
}

check() {
    local n signature signatures signed=
    cd "$1"
    tail -n +2 release.txt >list.json
    read -ra signatures <release.txt # the first line: one of them has to be right
    for signature in "${signatures[@]}"; do
        for n in 1 2; do # the key in use, and the spare
            openssl pkeyutl -verify -rawin -pubin -inkey <(awk -v n="$n" '/BEGIN/ { i++ } i == n' "$KEYS") \
                -in list.json -sigfile <(base64 -d <<<"$signature" 2>/dev/null) >/dev/null 2>&1 && signed=yes
        done
    done
    [[ -n "$signed" ]] || fail "no key in internal/release/keys.pem has signed this list"
    jq -r '.files[] | .sha256 + "  " + .name' list.json | sha256sum --check --strict --quiet >&2 || fail "a file is not the one in the list"
    jq -r '.files[].name, "release.txt"' list.json
}

case "$#${1:-}" in
2key) make_key "$2" ;;
3list) write_list "$2" "$3" ;;
2sign) sign_list "$2" ;;
2check) check "$2" ;;
*) fail "see the top of this file for what it does" ;;
esac
