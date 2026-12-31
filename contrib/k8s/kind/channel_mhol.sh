#!/usr/bin/env bash
# channel_mhol.sh - run the M-hol driver locally and record its verdict file.
#
# M-hol is how long one control frame waits at the single writer of a real
# TLS websocket loopback connection while bulk chunks are queued: unloaded,
# saturated, and with a throttled reader, N=200 raw samples each. The driver is
# TestMholControlFramesWaitAtMostOneCountedChunkOverRealTLS in
# internal/runtime/boxchannel; CI runs it only for its counted writer-priority
# bound, at 20 samples per case (GC_MHOL_SAMPLES unset). This script sets 200. This script is the LOCAL invocation: it forces Bazel to execute on this
# host (no remote executor, no cache, no cached result), reads back the raw
# samples the test recorded, and writes $MHOL_OUT for the harness report.
#
#   bash contrib/k8s/kind/channel_mhol.sh
#
# Run it on the commit the harness run reports (the report refuses a verdict whose
# sha differs), before the smoke stage ends: the harness copies mhol.json into
# its run then (also for an `all` run). The p95
# target is the architect's fixed 50 ms for the saturated case; it is recorded
# on this host and never gated anywhere else, and neither this script nor the
# report takes another target (MHOL_TARGET_MS, if set, must be 50). Each sample
# is the time from enqueue of a control frame to its receipt, a lower bound on
# a full round trip. The load average and CPU count are recorded per case.
set -Eeuo pipefail

SRC="${GASCITY_SRC:-$(git rev-parse --show-toplevel)}"
STATE="${HARNESS_STATE:-/var/tmp/gc-k8s-harness-${USER:-ci}}"
OUT="${MHOL_OUT:-$STATE/mhol.json}"
TARGET_MS=50
if [ -n "${MHOL_TARGET_MS:-}" ] && [ "$MHOL_TARGET_MS" != "$TARGET_MS" ]; then
  echo "channel_mhol: the M-hol target is fixed at ${TARGET_MS} ms; MHOL_TARGET_MS=$MHOL_TARGET_MS is refused" >&2
  exit 2
fi

cd "$SRC"
sha=$(git rev-parse HEAD)
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "channel_mhol: the work tree has uncommitted changes; the recorded sha would not describe what ran" >&2
  exit 2
fi
# The record's directory is private: created 0700, and refused when it is a
# symlink, owned by someone else, or writable by group or other.
OUT_DIR=$(dirname "$OUT")
if [ ! -e "$OUT_DIR" ]; then mkdir -p "$(dirname "$OUT_DIR")" && mkdir -m 0700 "$OUT_DIR"; fi
if [ -L "$OUT_DIR" ] || [ ! -d "$OUT_DIR" ] || [ "$(stat -c %u "$OUT_DIR")" != "$(id -u)" ] || [ $(( 8#$(stat -c %a "$OUT_DIR") & 8#022 )) -ne 0 ]; then
  echo "channel_mhol: $OUT_DIR must be a private directory you own (not a symlink, not group/other writable)" >&2
  exit 2
fi

target=//internal/runtime/boxchannel:boxchannel_test
cmd=(bazel test --config=integration --remote_executor= --remote_cache= --spawn_strategy=local
     --nocache_test_results --test_sharding_strategy=disabled
     --test_filter='^TestMholControlFramesWaitAtMostOneCountedChunkOverRealTLS$'
     --test_env=GO_TEST_WRAP_TESTV=1 --test_env=GC_MHOL_SAMPLES=200 --test_output=errors "$target")
echo "channel_mhol: ${cmd[*]} (cwd $PWD)" >&2
rc=0
"${cmd[@]}" || rc=$?

raw=""
# No --config here: .bazelrc defines integration for test only, so info rejects it.
testlogs=$(bazel info bazel-testlogs) || {
  echo "channel_mhol: bazel info bazel-testlogs failed; no record written" >&2
  exit 3
}
dir=$testlogs/internal/runtime/boxchannel/boxchannel_test/test.outputs
# Bazel leaves the undeclared outputs as a plain file by default and as
# outputs.zip only under --zip_undeclared_test_outputs; read whichever exists.
if [ -n "$testlogs" ] && [ -f "$dir/mhol-raw.json" ]; then
  raw=$(cat "$dir/mhol-raw.json") || raw=""
elif [ -n "$testlogs" ] && [ -f "$dir/outputs.zip" ]; then
  raw=$(python3 -I -c 'import sys, zipfile; print(zipfile.ZipFile(sys.argv[1]).read("mhol-raw.json").decode())' "$dir/outputs.zip" 2>/dev/null) || raw=""
fi
if [ -z "$raw" ]; then
  echo "channel_mhol: no mhol-raw.json under $dir (neither the plain file nor outputs.zip)" >&2
  # A passing run that recorded no samples measured nothing: write no record.
  [ "$rc" -ne 0 ] || exit 3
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
    "sample_basis": "enqueue-to-receipt: a lower bound on a control-frame round trip",
    "returncode": rc,
    "target_ms": int(os.environ["MHOL_TARGET"]),
    "cases": {},
}
if raw:
    parsed = json.loads(raw)
    record["cases"] = parsed.get("cases", {})
    record["samples_per_case"] = parsed.get("samples_per_case")
path = os.environ["MHOL_FILE"]
handle, temp = tempfile.mkstemp(dir=os.path.dirname(path) or ".", prefix=".mhol-")
with os.fdopen(handle, "w") as out:
    json.dump(record, out, indent=2)
    out.write("\n")
os.replace(temp, path)
print("channel_mhol: wrote", path)
PYEND
exit "$rc"
