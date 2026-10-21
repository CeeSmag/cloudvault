#!/usr/bin/env bash
# Print CloudVault's version for the checked-out commit.
#
#   scripts/version.sh [repo-dir]     # default: this repository
#
# The version is YYYY.M.D.N (no zero padding):
#   YYYY.M.D  the committer date of HEAD, in UTC
#   N         1-based position of HEAD among the commits made on that UTC day
#             along the first-parent history of main (the first commit of a day
#             is .1, the next .2, ...)
# so every commit has exactly one version and nobody edits a number by hand.
# It relies on main having a straight history (see RULES.md): rewriting pushed
# commits renumbers them.
#
# A working tree with uncommitted changes gets a "-dirty" suffix. Generated
# output does not count: graphify-out/ is rewritten by a hook after every
# commit, so it would make every build dirty. Outside a git checkout (e.g. a
# source tarball) the version is 0.0.0-dev, the same value a plain `go build`
# reports. A shallow clone cannot be counted and is an error.
set -euo pipefail

ROOT="${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
git_() { git -C "$ROOT" "$@"; }

if ! git_ rev-parse --verify --quiet HEAD >/dev/null 2>&1; then
    echo "0.0.0-dev"
    exit 0
fi

if [[ "$(git_ rev-parse --is-shallow-repository)" == "true" ]]; then
    echo "version.sh: shallow clone, cannot count the day's commits; run 'git fetch --unshallow'" >&2
    exit 1
fi

# One UTC date per commit, newest first.
days="$(TZ=UTC git_ log --first-parent --format=%cd --date=format-local:%Y-%m-%d HEAD)"
day="$(head -n 1 <<<"$days")"
n="$(grep -c -x -- "$day" <<<"$days")"

IFS=- read -r year month dom <<<"$day"
version="${year}.$((10#$month)).$((10#$dom)).${n}"

if [[ -n "$(git_ status --porcelain -- . ':(exclude)graphify-out' 2>/dev/null)" ]]; then
    version="${version}-dirty"
fi
echo "$version"
