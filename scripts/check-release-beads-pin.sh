#!/usr/bin/env bash
# check-release-beads-pin.sh [go.mod-path] [deps.env-path]
#
# Refuse a stable release unless both beads pins are exact releases (vX.Y.Z):
# the version go.mod requires, which gc links, and deps.env BD_VERSION, the bd
# a gc install gets. The two need not be equal. Reads the two files only.
#
# Runs in the stable release job (.github/workflows/release.yml) and in no
# pull request, Nightly or RC job: main pins a beads release candidate on
# purpose between releases.

set -euo pipefail

gomod="${1:-go.mod}"
depsenv="${2:-deps.env}"
status=0

for file in "$gomod" "$depsenv"; do
	if [[ ! -f "$file" ]]; then
		echo "check-release-beads-pin: $file not found" >&2
		exit 1
	fi
done

check_pin() {
	local file="$1" name="$2" version="$3"
	if [[ -z "$version" ]]; then
		echo "check-release-beads-pin: BLOCKED — $file: $name is missing" >&2
		status=1
	elif [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
		echo "check-release-beads-pin: BLOCKED — $file: $name is $version, not an exact release (vX.Y.Z)" >&2
		status=1
	fi
}

# Only require directives count: replace and exclude blocks also name modules.
linked=$(awk -v module="github.com/steveyegge/beads" '
	$1 == "require" && $2 == "(" { in_require = 1; next }
	in_require && $1 == ")" { in_require = 0; next }
	in_require && $1 == module { print $2 }
	$1 == "require" && $2 == module { print $3 }
' "$gomod")
installed=$(sed -n 's/^BD_VERSION=//p' "$depsenv")

check_pin "$gomod" "the required github.com/steveyegge/beads version" "$linked"
check_pin "$depsenv" "BD_VERSION" "$installed"

if [[ "$status" -ne 0 ]]; then
	echo "A stable gc release must link and install released beads versions." >&2
	exit "$status"
fi
echo "check-release-beads-pin: OK (links beads $linked, installs bd $installed)"
