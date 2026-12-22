#!/usr/bin/env bash
# Copyright ThePhaseless 2026
# SPDX-License-Identifier: MPL-2.0

# Prints, as KEY=value lines for $GITHUB_ENV, what a release says about itself:
# BAZARR_VERSION, the Bazarr version it supports, and RELEASE_NOTES, the
# CHANGELOG.md section of the version given as the first argument.
set -euo pipefail

cd "$(dirname "$0")/.."

version="${1#v}"
bazarr="$(grep -oP '^BAZARR_VERSION=\K\S+' internal/provider/supported_bazarr_version.env)"
notes="$(awk -v ver="$version" '
  index($0, "## [" ver "]") == 1 { on = 1; next }
  on && /^## \[/ { exit }
  on { print }
' CHANGELOG.md | sed -e '/./,$!d')"
if [ -z "$notes" ]; then
  echo "CHANGELOG.md has no section for ${version}" >&2
  exit 1
fi

delimiter="EOF_$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
echo "BAZARR_VERSION=${bazarr}"
echo "RELEASE_NOTES<<${delimiter}"
echo "$notes"
echo "${delimiter}"
