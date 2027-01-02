#!/usr/bin/env python3
"""channel_census.py - sample one process tree from /proc at a fixed cadence.

The kind harness's runtime-channel lane starts it beside the host controller
and stops it when the counted window ends. Each sample is one JSON line:

    {"at": "<RFC 3339 UTC, microseconds>", "processes": [{pid, ppid, start_ticks, exe, argv}, ...]}

`processes` holds the root process, every descendant of it, and every other
process running the root's own executable (a gc CLI the harness or an agent
started is not a child of the controller, yet it builds a provider), read from
/proc in one pass. The report judges only the root's executable; the other
rows are kept as raw evidence. A helper that starts and exits between two
samples is invisible, so the cadence is the resolution of the census, and the
report states it. The sampler never signals, attaches to, or measures its
target.

The sampler stops when --stop-file appears or on SIGTERM/SIGINT, takes one
last sample, and only then writes --env-file (cadence, return code, the root's
pid and start ticks). A sampler that died leaves no env file, which the report
treats as a missing census, not as a clean one.

Usage: channel_census.py --root-pid PID --cadence-ms 100 --out FILE --env-file FILE --stop-file FILE
"""
import argparse
import datetime
import json
import os
import signal
import sys
import time

STOP = False


def _stop(_signum, _frame):
    global STOP
    STOP = True


def stamp():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def _stat(pid):
    """Return (ppid, start_ticks) from /proc/<pid>/stat, or None when it is gone."""
    try:
        with open("/proc/%d/stat" % pid, "rb") as handle:
            raw = handle.read().decode("utf-8", "replace")
    except OSError:
        return None
    # comm is parenthesised and may hold spaces or parentheses: split after the last one.
    fields = raw[raw.rfind(")") + 2:].split()
    try:
        return int(fields[1]), fields[19]
    except (IndexError, ValueError):
        return None


def _argv(pid):
    try:
        with open("/proc/%d/cmdline" % pid, "rb") as handle:
            return [part.decode("utf-8", "replace") for part in handle.read().split(b"\0") if part]
    except OSError:
        return []


def _exe(pid):
    try:
        return os.readlink("/proc/%d/exe" % pid)
    except OSError:
        return ""


def snapshot(root):
    """Return the rows of root, its descendants and its binary's other processes, by pid."""
    table = {}
    for name in os.listdir("/proc"):
        if name.isdigit():
            info = _stat(int(name))
            if info:
                table[int(name)] = info
    if root not in table:
        return []
    members = {root}
    grew = True
    while grew:
        grew = False
        for pid, (ppid, _) in table.items():
            if pid not in members and ppid in members:
                members.add(pid)
                grew = True
    root_exe = _exe(root)
    rows = []
    for pid in sorted(table):
        exe = _exe(pid)
        if pid in members or (root_exe and exe == root_exe):
            rows.append({"pid": pid, "ppid": table[pid][0], "start_ticks": table[pid][1], "exe": exe, "argv": _argv(pid)})
    return rows


def main(argv):
    parser = argparse.ArgumentParser()
    parser.add_argument("--root-pid", type=int, required=True)
    parser.add_argument("--cadence-ms", type=int, default=100)
    parser.add_argument("--out", required=True)
    parser.add_argument("--env-file", required=True)
    parser.add_argument("--stop-file", required=True)
    args = parser.parse_args(argv)
    if args.cadence_ms < 1:
        print("channel_census: --cadence-ms must be at least 1", file=sys.stderr)
        return 2
    signal.signal(signal.SIGTERM, _stop)
    signal.signal(signal.SIGINT, _stop)
    root = _stat(args.root_pid)
    if root is None:
        print("channel_census: process %d does not exist" % args.root_pid, file=sys.stderr)
        return 3
    cadence = args.cadence_ms / 1000.0
    next_at = time.monotonic()
    with open(args.out, "w", encoding="utf-8") as out:
        while True:
            last = STOP or os.path.exists(args.stop_file)
            rows = snapshot(args.root_pid)
            out.write(json.dumps({"at": stamp(), "processes": rows}, separators=(",", ":")) + "\n")
            out.flush()
            if last:
                break
            next_at += cadence
            delay = next_at - time.monotonic()
            if delay > 0:
                time.sleep(delay)
            else:
                next_at = time.monotonic()  # fell behind: the report will show the gap
    temporary = args.env_file + ".tmp"
    with open(temporary, "w", encoding="utf-8") as env:
        env.write("cadence_ms=%d\nreturncode=0\ncontroller_pid=%d\ncontroller_start_ticks=%s\n" % (args.cadence_ms, args.root_pid, root[1]))
    os.replace(temporary, args.env_file)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
