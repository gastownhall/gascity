#!/usr/bin/env bash
# Verify this checkout's .githooks are active directly or through another hooks directory.
#
# The gates in .githooks cannot report their own absence: when another installer
# claims core.hooksPath (beads points it at .beads/hooks), git stops invoking
# them entirely and every commit looks clean while formatting, lint-changed (nogo
# lint and vet) and the codegen+stage steps are all skipped. That is how spec-derived
# drift reached the mainline. This check is the external detector; run it
# with `make check-hooks`.
set -euo pipefail

repo_root="$(cd "$(git rev-parse --show-toplevel)" && pwd -P)"
configured="$(git config --get core.hooksPath || true)"

expected="$repo_root/.githooks"

if [ ! -d "$expected" ]; then
	echo "ERROR: $expected does not exist — this does not look like a gascity clone." >&2
	exit 1
fi
expected="$(cd "$expected" && pwd -P)"

if [ -z "$configured" ]; then
	actual=""
else
	# core.hooksPath may be relative to the repo root or absolute. Resolve both
	# spellings to a canonical path before comparing.
	case "$configured" in
	/*) candidate="$configured" ;;
	*) candidate="$repo_root/$configured" ;;
	esac
	actual="$(cd "$candidate" 2>/dev/null && pwd -P || true)"
fi

if [ "$actual" = "$expected" ]; then
	exit 0
fi

fail() {
	{
		echo "ERROR: $1"
		echo "  core.hooksPath: ${configured:-<unset — git defaults to .git/hooks>}"
		echo "  expected:       $expected"
		echo
		echo "Both executable pre-commit and pre-push hooks must prove they reach this checkout's .githooks."
		echo "Every gate in .githooks is skipped when another directory owns core.hooksPath without that chain."
		echo
		echo "Fix it with:  make setup"
		echo
		echo "Beads is not lost by doing this: .githooks chains every beads-managed hook"
		echo "through .githooks/lib/beads-chain.sh. If beads reclaims core.hooksPath"
		echo "later (its installer does), re-run 'make setup'."
	} >&2
	exit 1
}

if [ -z "$actual" ]; then
	fail ".githooks is not this clone's git hooks directory."
fi

if [ ! -x "$actual/pre-commit" ] || [ ! -x "$actual/pre-push" ]; then
	fail "configured hooksPath must contain executable pre-commit and pre-push hooks."
fi

# timeout(1) or gtimeout, else the perl fallback stock macOS needs.
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=../.githooks/lib/local-runtime.sh
. "$script_dir/../.githooks/lib/local-runtime.sh"
timeout_bin="$(command -v timeout || command -v gtimeout || true)"
if [ -z "$timeout_bin" ] && ! command -v perl >/dev/null 2>&1; then
	fail "no timeout, gtimeout or perl, so the configured hooks cannot be checked safely."
fi

# bounded_probe CMD...: CMD for at most $probe_limit seconds (exit 124).
bounded_probe() {
	if [ -n "$timeout_bin" ]; then
		"$timeout_bin" --kill-after=1s "${probe_limit}s" "$@"
	else
		run_bounded "$probe_limit" "$@"
	fi
}

probe="$(python3 -c 'import secrets; print(secrets.token_hex(16))')" || fail "could not create a random hooks probe."

# Seconds a foreign hook may take to answer; the tests shorten it.
probe_limit="${GC_HOOKS_PROBE_TIMEOUT:-10}"

probe_hook() {
	local hook="$1"
	local output status want
	if output="$(bounded_probe env GC_HOOKS_PROBE="$probe" "$actual/$hook" </dev/null 2>&1)"; then
		:
	else
		status=$?
		if [ "$status" -eq 124 ] || [ "$status" -eq 137 ]; then
			fail "$hook timed out after $probe_limit seconds while checking its .githooks chain."
		fi
		fail "$hook failed the .githooks probe (exit $status)."
	fi
	want="GC_HOOKS_PROBE=$probe .githooks=$expected"
	if [ "$output" != "$want" ]; then
		probe_prefix="GC_HOOKS_PROBE=$probe .githooks="
		case "$output" in
			"$probe_prefix"*)
				reported="${output#"$probe_prefix"}"
				fail "$hook reported unexpected .githooks directory: $reported"
				;;
		esac
		fail "$hook did not prove it chains this checkout's .githooks."
	fi
}

probe_hook pre-commit
probe_hook pre-push
echo "OK: another directory chains this checkout's .githooks."
exit 0
