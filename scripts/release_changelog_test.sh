#!/usr/bin/env bash
# Copyright ThePhaseless 2026
# SPDX-License-Identifier: MPL-2.0

# Tests release_changelog.sh and release_info.sh: each case copies them into a
# fixture dir with its own CHANGELOG.md, version file and settings table, runs
# release_changelog.sh, and compares the whole file.
#
#   scripts/release_changelog_test.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Keep the developer's git config (signing, hooks, default branch) out.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
  GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com \
  GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com

fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$1" "$2" "$3"; fail=1; fi; }

E="- Supports Bazarr 1.6.4 (the version tested in CI)."

# fixture <name>: sets d to a new fixture dir; the case then writes its
# CHANGELOG.md and expected.
fixture() {
  d="$tmp/$1"
  mkdir -p "$d/scripts" "$d/internal/provider"
  cp "$here/release_changelog.sh" "$here/release_info.sh" "$d/scripts/"
  echo "BAZARR_VERSION=1.6.4" > "$d/internal/provider/supported_bazarr_version.env"
  table general.ip addic7ed
}

# table <setting> <provider>...: writes the settings table of the fixture, with
# general.enabled_providers, general.port and one more setting, <section>.<key>.
table() {
  jq -n --arg setting "$1" '
    ($setting | capture("^(?<section>[^.]+)\\.(?<key>.+)$")) as $s
    | {general: {settings: {enabled_providers: {type: "set", known: $ARGS.positional}, port: {type: "int"}}}}
    | .[$s.section].settings[$s.key] = {type: "string"}
  ' --args "${@:2}" > "$d/internal/provider/settings.json"
}

# run: runs the script in $d and sets rc.
run() { (cd "$d" && scripts/release_changelog.sh 0.10.0 2026-12-14) && rc=0 || rc=$?; }

# check_file <name>: the script succeeded and CHANGELOG.md matches expected.
check_file() {
  check "$1 exit" 0 "$rc"
  check "$1" "$(cat "$d/expected")" "$(cat "$d/CHANGELOG.md")"
}

fixture CL1
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Changed
- Other change.

### Added

- x

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E
- Other change.

### Added

- x

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
run
check_file "CL1 one Changed list"

fixture CL2
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Added

- x

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Added

- x

### Changed

$E

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
run
check_file "CL2 no Changed heading"

fixture CL3
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Changed

## [0.9.0] - 2026-11-04

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E

## [0.9.0] - 2026-11-04

- y
EOF
cp "$d/expected" "$tmp/released"
run
check_file "CL3 empty Changed list"

fixture CL4
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

## [0.9.0] - 2026-11-04

- y
EOF
cp "$tmp/released" "$d/expected"
run
check_file "CL4 empty Unreleased section"

fixture CL5
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Added

- x
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Added

- x

### Changed

$E
EOF
run
check_file "CL5 first release"

# release_info.sh reads the section the case above wrote.
info="$("$d/scripts/release_info.sh" v0.10.0)" || true
check "RI1 release notes" "BAZARR_VERSION=1.6.4
RELEASE_NOTES<<EOF
### Added

- x

### Changed

$E
EOF" "$(sed -E 's/EOF_[0-9a-f]{16}/EOF/' <<< "$info")"
info="$("$d/scripts/release_info.sh" v0.1.0 2> /dev/null)" && rc=0 || rc=$?
check "RI2 no such section" " 1" "$info $rc"

fixture CL6
table general.ip addic7ed gone same
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

## [0.9.0] - 2026-11-04

- y
EOF
(cd "$d" && git init -q -b main && git add -A && git commit -q -m "chore: init" && git tag v0.9.0)
table flaresolverr.checker.url addic7ed new1 new2 same
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E
- New settings: \`bazarr_flaresolverr_configuration.checker_url\`.
- Settings gone from Bazarr: \`bazarr_general_configuration.ip\`.
- New subtitle providers: \`new1\`, \`new2\`.
- Subtitle providers gone from Bazarr: \`gone\`.

## [0.9.0] - 2026-11-04

- y
EOF
run
check_file "CL6 table changed since the last tag"

fixture CL7
printf '## [Unreleased]\n' > "$d/CHANGELOG.md"
cp "$d/CHANGELOG.md" "$d/expected"
(cd "$d" && git init -q -b main && git add -A && git commit -q -m "chore: init" && git tag v0.9.0)
echo '{' > "$d/internal/provider/settings.json"
run 2> /dev/null
check "CL7 broken table fails" yes "$([ "$rc" -ne 0 ] && echo yes || echo no)"
check "CL7 CHANGELOG.md unchanged" "$(cat "$d/expected")" "$(cat "$d/CHANGELOG.md")"

exit "$fail"
