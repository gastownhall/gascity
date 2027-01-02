#!/usr/bin/env bash
# Repro for ga-3hqkah (gastownhall/gascity#4308): when `gc supervisor run` is
# PID 1 of a PID namespace, orphaned children re-parented to it must be reaped.
#
# Builds gc from this checkout, runs `gc supervisor run` as a container's PID 1,
# orphans three short-lived children into it (the same way bd's detached
# background children are orphaned), and asserts no zombie remains once they
# have exited. Exits 0 when gc reaps them, 1 when zombies leak, 2 on setup error.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
image=${REPRO_IMAGE:-node:22-slim}
work=$(mktemp -d)
ctr=""
cleanup() {
	if [ -n "$ctr" ]; then docker rm -f "$ctr" >/dev/null 2>&1 || true; fi
	rm -rf "$work"
}
trap cleanup EXIT

(cd "$root" && CGO_ENABLED=0 go build -o "$work/gc" ./cmd/gc) || { echo "setup: build failed" >&2; exit 2; }

ctr=$(docker run -d -e HOME=/tmp/h -e GC_HOME=/tmp/h/.gc -v "$work:/x:ro" \
	--entrypoint /x/gc "$image" supervisor run) || { echo "setup: docker run failed" >&2; exit 2; }

for _ in $(seq 1 60); do
	docker logs "$ctr" 2>&1 | grep -q 'Supervisor started' && break
	sleep 0.5
done
docker logs "$ctr" 2>&1 | grep -q 'Supervisor started' || { echo "setup: supervisor did not start" >&2; docker logs "$ctr" >&2; exit 2; }
[ "$(docker exec "$ctr" cat /proc/1/comm)" = gc ] || { echo "setup: PID 1 is not gc" >&2; exit 2; }

# Each inner sh backgrounds a sleep and exits at once, so the sleep is orphaned
# and re-parented to PID 1 (gc). After it exits only PID 1 can reap it.
for _ in 1 2 3; do
	docker exec "$ctr" sh -c 'sleep 0.3 &'
done

zombies=""
for _ in $(seq 1 20); do
	sleep 0.5
	zombies=$(docker exec "$ctr" sh -c 'for p in /proc/[0-9]*; do s=$(cut -d" " -f3,4 "$p/stat" 2>/dev/null) || continue; case "$s" in "Z 1") echo "pid=${p#/proc/} comm=$(cat "$p/comm") state=Z ppid=1";; esac; done')
	live=$(docker exec "$ctr" sh -c 'for p in /proc/[0-9]*; do [ "$(cat "$p/comm" 2>/dev/null)" = sleep ] && echo x; done | wc -l')
	# Wait until every orphan has exited (zombie or reaped), then judge.
	if [ "$(printf '%s\n' "$zombies" | grep -c . || true)" -ge "$live" ]; then break; fi
done

if [ -n "$zombies" ]; then
	echo "FAIL: gc as PID 1 left orphaned children unreaped:"
	printf '%s\n' "$zombies"
	exit 1
fi
echo "PASS: gc as PID 1 reaped all orphaned children"
