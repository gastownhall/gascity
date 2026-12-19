#!/bin/sh
# gc dolt health-check — Parse `gc dolt health --json` for order outcomes.
#
# Reads a health JSON report from stdin, echoes it to stdout for diagnostics,
# and exits nonzero with a concise stderr message for critical data-plane
# failures. This lets the generic order runner record `order.failed` with a
# useful message without making `gc dolt health --json` itself fail before
# programmatic consumers can parse the report.
set -e

PACK_DIR="${GC_PACK_DIR:-$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)}"
. "$PACK_DIR/assets/scripts/proxied_scope.sh"

report=$(cat)
printf '%s\n' "$report"

# A bd-owned proxied scope has no gc-managed server, so `gc dolt health` sends
# a skip document instead of a server section. Recognize both the document and
# the scope itself: the order pipes the two commands together, and either end
# alone is enough to prove there is nothing to fail on.
case "$report" in
  *'"'"$GC_DOLT_PROXIED_SKIP_REASON"'"'*) exit 0 ;;
esac
if bd_owns_proxied_scope; then
  exit 0
fi

json_field() {
  field="$1"
  if command -v jq >/dev/null 2>&1; then
    printf '%s\n' "$report" | jq -r "if $field == null then \"\" else $field end" 2>/dev/null || true
    return
  fi
  key=$(printf '%s' "$field" | sed 's/^\.server\.//')
  printf '%s\n' "$report" \
    | sed -n "/\"server\"[[:space:]]*:/,/}/p" \
    | sed -n "s/.*\"$key\"[[:space:]]*:[[:space:]]*\\([^,}]*\\).*/\\1/p" \
    | head -1 \
    | tr -d ' "'
}

reachable=$(json_field ".server.reachable")
running=$(json_field ".server.running")
pid=$(json_field ".server.pid")
port=$(json_field ".server.port")
latency=$(json_field ".server.latency_ms")
# port_holder_pid is set when the managed runtime state is stale and some
# other process listens on the port it recorded: name it, so the order's
# failure message points at the squatter.
port_holder_pid=$(json_field ".server.port_holder_pid")
holder_note=""
case "$port_holder_pid" in
  ''|0|*[!0-9]*) ;;
  *) holder_note=" port_holder_pid=$port_holder_pid" ;;
esac

case "$reachable" in
  true) exit 0 ;;
  false)
    echo "Dolt server unreachable: running=${running:-unknown} pid=${pid:-0} port=${port:-unknown} latency_ms=${latency:-0}${holder_note}" >&2
    exit 1
    ;;
  *)
    echo "Dolt health report missing server.reachable" >&2
    exit 1
    ;;
esac
