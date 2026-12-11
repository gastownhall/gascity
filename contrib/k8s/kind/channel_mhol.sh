#!/usr/bin/env bash
# channel_mhol.sh - run the M-hol driver locally and record its verdict file.
#
# M-hol is how long one control frame waits at the single writer of a real
# TLS websocket loopback connection while bulk chunks are queued: unloaded,
# saturated, and with a throttled reader, N=200 raw samples each. The driver is
# TestMholControlFramesWaitAtMostOneCountedChunkOverRealTLS in
# internal/runtime/boxchannel; CI runs it only for its counted writer-priority
# bound. This script is the LOCAL invocation: it forces Bazel to execute on this
# host (no remote executor, no cache, no cached result), reads back the raw
# samples the test recorded, and writes $MHOL_OUT for the harness report.
#
#   bash contrib/k8s/kind/channel_mhol.sh
#
# Run it on the commit the harness run reports (the report refuses a verdict whose
# sha differs), before the harness's `report` stage or an `all` run. The p95
# target is 50 ms for the saturated case; it is recorded on this host and never
# gated anywhere else. The load average and CPU count are recorded per case.
set -Eeuo pipefail

SRC="${GASCITY_SRC:-$(git rev-parse --show-toplevel)}"
STATE="${HARNESS_STATE:-/var/tmp/gc-k8s-harness-${USER:-ci}}"
OUT="${MHOL_OUT:-$STATE/mhol.json}"
TARGET_MS="${MHOL_TARGET_MS:-50}"
case "$TARGET_MS" in ''|*[!0-9]*|0) echo "channel_mhol: MHOL_TARGET_MS must be a positive whole number of milliseconds" >&2; exit 2 ;; esac

cd "$SRC"
sha=$(git rev-parse HEAD)
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "channel_mhol: the work tree has uncommitted changes; the recorded sha would not describe what ran" >&2
  exit 2
fi
mkdir -p "$(dirname "$OUT")"

target=//internal/runtime/boxchannel:boxchannel_test
cmd=(bazel test --config=integration --remote_executor= --remote_cache= --spawn_strategy=local
     --nocache_test_results --test_sharding_strategy=disabled
     --test_filter='^TestMholControlFramesWaitAtMostOneCountedChunkOverRealTLS$'
     --test_env=GO_TEST_WRAP_TESTV=1 --test_output=errors "$target")
echo "channel_mhol: ${cmd[*]} (cwd $PWD)" >&2
rc=0
"${cmd[@]}" || rc=$?

raw=""
dir=$(bazel info bazel-testlogs --config=integration 2>/dev/null)/internal/runtime/boxchannel/boxchannel_test/test.outputs
if [ -f "$dir/outputs.zip" ]; then
  raw=$(python3 -I -c 'import sys, zipfile; print(zipfile.ZipFile(sys.argv[1]).read("mhol-raw.json").decode())' "$dir/outputs.zip" 2>/dev/null) || raw=""
fi

MHOL_RC=$rc MHOL_RAW=$raw MHOL_SHA=$sha MHOL_TARGET=$TARGET_MS MHOL_CMD="${cmd[*]}" MHOL_CWD=$PWD MHOL_FILE=$OUT \
python3 -I - <<'PYEND'
import json, os, socket, tempfile

rc = int(os.environ["MHOL_RC"])
raw = os.environ["MHOL_RAW"]
record = {
    "state": "measured",
    "executor": "local",
    "host": socket.gethostname(),
    "sha": os.environ["MHOL_SHA"],
    "command": os.environ["MHOL_CMD"],
    "cwd": os.environ["MHOL_CWD"],
    "units": "ms",
    "returncode": rc,
    "target_ms": int(os.environ["MHOL_TARGET"]),
    "cases": {},
}
if raw:
    record["cases"] = json.loads(raw).get("cases", {})
path = os.environ["MHOL_FILE"]
handle, temp = tempfile.mkstemp(dir=os.path.dirname(path) or ".", prefix=".mhol-")
with os.fdopen(handle, "w") as out:
    json.dump(record, out, indent=2)
    out.write("\n")
os.replace(temp, path)
print("channel_mhol: wrote", path)
PYEND
exit "$rc"
