#!/usr/bin/env bash
# Copyright ThePhaseless 2026
# SPDX-License-Identifier: MPL-2.0

# Turns the Unreleased section of CHANGELOG.md into the section of version,
# dated date, and adds what a Bazarr bump changed since the last release: the
# supported version, and the settings and subtitle providers that came or went
# in internal/provider/settings.json.
#
#   scripts/release_changelog.sh 0.5.0 2026-10-06
set -euo pipefail
export LC_ALL=C # sort and comm must agree on the order

cd "$(dirname "$0")/.."

version="$1" date="$2"
table=internal/provider/settings.json

bazarr="$(grep -oP '^BAZARR_VERSION=\K\S+' internal/provider/supported_bazarr_version.env)"
entry="- Supports Bazarr ${bazarr} (the version tested in CI)."

# changed <label> <jq filter> <-13 for added, -23 for removed>: a list entry
# naming what the filter lists in only one of the two tables.
last="$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude '*-*' 2>/dev/null || true)"
changed() {
  local old new names
  # Variables, because a failure inside <(...) would go unnoticed.
  old="$(git show "$last:$table" | jq -r "$2" | sort)"
  new="$(jq -r "$2" "$table" | sort)"
  # shellcheck disable=SC2016 # Markdown backticks
  names="$(comm "$3" <(echo "$old") <(echo "$new") | sed 's/.*/`&`/' | paste -sd, | sed 's/,/, /g')"
  if [ -n "$names" ]; then entry+=$'\n'"- $1: ${names}."; fi
}
if [ -n "$last" ] && git cat-file -e "$last:$table" 2>/dev/null; then
  # shellcheck disable=SC2016 # jq variables
  settings='to_entries[] | .key as $s | .value.settings | keys[] | "bazarr_\($s)_configuration.\(gsub("\\."; "_"))"'
  providers='.general.settings.enabled_providers.known[]'
  changed "New settings" "$settings" -13
  changed "Settings gone from Bazarr" "$settings" -23
  changed "New subtitle providers" "$providers" -13
  changed "Subtitle providers gone from Bazarr" "$providers" -23
fi

ENTRY="$entry" awk -v ver="$version" -v date="$date" '
  !done && /^## \[Unreleased\]$/ {
    print; print ""; print "## [" ver "] - " date
    in_section = 1
    next
  }
  in_section && /^## \[/ {
    if (!added) { print "### Changed"; print ""; print ENVIRON["ENTRY"]; print "" }
    in_section = 0; done = 1
  }
  # Lines after the Changed heading: drop blanks (the entry brought one) up to
  # the first other line, and put one back before a heading that comes next.
  drop_blank {
    if ($0 == "") next
    drop_blank = 0
    if ($0 ~ /^#/) print ""
  }
  in_section && /^### Changed$/ && !added {
    print; print ""; print ENVIRON["ENTRY"]
    added = 1; drop_blank = 1
    next
  }
  { print }
  END { if (in_section && !added) { print ""; print "### Changed"; print ""; print ENVIRON["ENTRY"] } }
' CHANGELOG.md > CHANGELOG.md.new
mv CHANGELOG.md.new CHANGELOG.md
