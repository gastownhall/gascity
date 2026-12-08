#!/usr/bin/env python3
"""migration_guidance.py: the gate's model of gc's bd 1.4 migration guidance (WI-4).

WI-4 (gastownhall/gascity#9890) makes `gc start` refuse a city whose bd 1.4
would refuse a store still at the bd 1.3 schema, and print one row per scope:

  city  <root>   schema v66 -> v74   <command>
  rig <name>  <root>   schema v66 -> v74   <command>

The command depends on the scope's topology (verified in beads v1.4.0-rc.4):

  proxied / split / embedded       cd <scope> && bd migrate schema
  gc-managed Dolt (direct mode,    city: cd <city> && gc bd migrate schema
  dolt.auto-start: false)          rig:  cd <city> && gc bd --rig <name> migrate schema
  syncs with a Dolt remote         the same plus --force, on ONE clone only

Bare `bd migrate` is refused in proxied mode and is never needed: `bd migrate
schema` records bd's version. The gate's default migrate step runs exactly
`command()`, and c-upgrade judges gc's rows against it.

Subcommands:
  command --kind city|rig [--name N] --root R --city C [--force]
  rows --log START_LOG --city C --scope city:ROOT --scope rig:NAME:ROOT [--force LABEL]...
  supervisor --log SUPERVISOR_LOG
  step1 --log START_LOG    print step 1's commands, one per line (exit 1 if none)
  backup --log START_LOG   print step 2's copies as "SRC<TAB>NAME" (exit 1 if none)
  via-gc --root R      exit 0 when R is a gc-managed Dolt scope (via_gc), else 1
"""

import argparse
import json
import os
import re
import sys
from dataclasses import dataclass
from typing import Callable, List

MIGRATE = "bd migrate schema"
REFUSAL = "gc start: refusing to start: the beads stores listed above need the operator first"


def _dolt_mode(root):
    try:
        with open(os.path.join(root, ".beads", "metadata.json")) as f:
            return str(json.load(f).get("dolt_mode", "")).strip()
    except (OSError, ValueError):
        return ""


def _auto_start_disabled(root):
    try:
        text = open(os.path.join(root, ".beads", "config.yaml"), errors="replace").read()
    except OSError:
        return False
    if re.search(r"^\s*dolt\.auto-start:\s*false\s*$", text, re.M):
        return True
    # Nested form: dolt:\n  auto-start: false
    return bool(re.search(r"^dolt:\s*\n(?:[ \t]+.*\n)*?[ \t]+auto-start:\s*false\s*$", text, re.M))


def via_gc(root):
    """The scope lives on gc's managed Dolt sql-server: a plain bd cannot reach it."""
    return _dolt_mode(root) == "server" and _auto_start_disabled(root)


def command(kind, name, root, city, force=False):
    verb = MIGRATE + (" --force" if force else "")
    if not via_gc(root):
        return f"cd {root} && {verb}"
    if kind == "rig":
        return f"cd {city} && gc bd --rig {name} {verb[len('bd '):]}"
    return f"cd {city} && gc {verb}"


def _step(text, n):
    """The lines of numbered step n of gc's guidance (after its "  n. " line)."""
    lines, out, inside = text.splitlines(), [], False
    for line in lines:
        if re.match(rf"^  {n}\. ", line):
            inside = True
            out.append(line)
            continue
        if inside and re.match(r"^  \d+\. ", line):
            break
        if inside:
            out.append(line)
    return out


_GC_STOP = re.compile(r"^  1\. (gc stop \S.*?)\s*$")
_BD_DOLT_STOP = re.compile(r"^ {7}(cd \S.* && bd dolt stop)\s*$")


def step1_commands(text):
    """Step 1 as commands: `gc stop <city>`, `gc supervisor stop` when the
    guidance names it, then each bd-served store's `cd <root> && bd dolt stop`."""
    cmds = []
    for line in _step(text, 1):
        m = _GC_STOP.match(line) or _BD_DOLT_STOP.match(line)
        if m:
            cmds.append(m.group(1))
        elif "`gc supervisor stop`" in line:
            cmds.append("gc supervisor stop")
    return cmds


_CP = re.compile(r'^ {7}cp -a (\S.*?) "\$BACKUP/([^"]+)"\s*$')
_SHARED = re.compile(r"^ {7}\(rig (\S+)'s database is inside the city copy")


def backup_copies(text):
    """Step 2's cold copies as (source, name under $BACKUP)."""
    return [m.groups() for m in map(_CP.match, _step(text, 2)) if m]


def shared_data_dir_rigs(text):
    """Rigs step 2 says are backed up inside the city's Dolt data dir copy."""
    return [m.group(1) for m in map(_SHARED.match, _step(text, 2)) if m]


@dataclass
class Expected:
    label: str  # "city" or "rig <name>"
    roots: List[str]  # the scope's path and any resolved alias of it
    cmd_for: Callable[[str], str]  # the expected command, given the root gc printed


ROW = re.compile(r"^  (city|rig \S+)  (\S.*?)   schema v(\d+) -> v(\d+)   (.+?)\s*$")


def missing_rows(text, expected):
    """Every expected scope has a row: its label, its path, a forward schema
    transition and exactly its command. Returns one message per miss."""
    rows = [m.groups() for m in map(ROW.match, text.splitlines()) if m]
    miss = []
    for e in expected:
        mine = [r for r in rows if r[0] == e.label]
        if any(r[1] in e.roots and int(r[2]) < int(r[3]) and r[4] == e.cmd_for(r[1]) for r in mine):
            continue
        want = e.cmd_for(e.roots[0])
        got = "; ".join(f"{r[1]} v{r[2]}->v{r[3]} `{r[4]}`" for r in mine) or "no row"
        miss.append(f"{e.label}: want `{e.label}  {e.roots[0]}   schema vN -> vM   {want}`, got {got}")
    return miss


_DUR = re.compile(r"(\d+(?:\.\d+)?)(h|ms|m|s)")


def _seconds(go_duration):
    unit = {"h": 3600, "m": 60, "s": 1, "ms": 0.001}
    parts = _DUR.findall(go_duration)
    return sum(float(n) * unit[u] for n, u in parts) if parts else float("inf")


def judge_supervisor(text, max_recheck_secs=90):
    """WI-4's supervisor behaviour: a pending migration is its own init-failure
    class, re-checked within about a minute, never a STRUCTURAL park."""
    lines = text.splitlines()
    structural = [l for l in lines if "STRUCTURAL init failure" in l]
    first = [l for l in lines if "beads store migration pending:" in l]
    rechecks = [l for l in lines if "beads store migration pending, next check in" in l]
    delays = [m.group(1) for l in first + rechecks
              for m in [re.search(r"(?:Re-checking every|next check in) (\S+?)\.?$", l)] if m]
    detail = (f"{len(first)} pending line(s), {len(rechecks)} re-check(s), delays {delays or '-'}, "
              f"{len(structural)} STRUCTURAL line(s)")
    if structural:
        return False, detail + ": " + structural[0].strip()
    if not first:
        return False, detail + ": no `beads store migration pending` line"
    if not rechecks:
        return False, detail + ": the city was not re-checked"
    if not delays or any(_seconds(d) > max_recheck_secs for d in delays):
        return False, detail + f": a re-check delay exceeds {max_recheck_secs}s"
    return True, detail


def main(argv):
    p = argparse.ArgumentParser()
    sub = p.add_subparsers(dest="cmd", required=True)
    c = sub.add_parser("command")
    c.add_argument("--kind", choices=("city", "rig"), required=True)
    c.add_argument("--name", default="")
    c.add_argument("--root", required=True)
    c.add_argument("--city", required=True)
    c.add_argument("--force", action="store_true")
    r = sub.add_parser("rows")
    r.add_argument("--log", required=True)
    r.add_argument("--city", required=True)
    r.add_argument("--scope", action="append", default=[], help="city:ROOT or rig:NAME:ROOT")
    r.add_argument("--force", action="append", default=[], help="a scope label that syncs with a Dolt remote")
    s = sub.add_parser("supervisor")
    s.add_argument("--log", required=True)
    v = sub.add_parser("via-gc")
    v.add_argument("--root", required=True)
    for name in ("step1", "backup"):
        sub.add_parser(name).add_argument("--log", required=True)
    a = p.parse_args(argv)

    if a.cmd in ("step1", "backup"):
        text = open(a.log, errors="replace").read()
        if a.cmd == "step1":
            out = step1_commands(text)
        else:
            out = [f"{src}\t{name}" for src, name in backup_copies(text)]
        for line in out:
            print(line)
        return 0 if out else 1

    if a.cmd == "via-gc":
        ok = via_gc(a.root)
        print(f"{a.root}: dolt_mode={_dolt_mode(a.root)!r} auto-start-false={_auto_start_disabled(a.root)} "
              f"-> {'gc-managed Dolt' if ok else 'not gc-managed'}")
        return 0 if ok else 1

    if a.cmd == "command":
        print(command(a.kind, a.name, a.root, a.city, a.force))
        return 0
    if a.cmd == "rows":
        expected = []
        for spec in a.scope:
            kind, _, rest = spec.partition(":")
            name, root = ("", rest) if kind == "city" else rest.split(":", 1)
            label = "city" if kind == "city" else f"rig {name}"
            roots = list(dict.fromkeys([root, os.path.realpath(root)]))
            force = label in a.force

            def cmd_for(printed, kind=kind, name=name, root=root, force=force):
                # The mode is the scope's own; the path is the one gc printed.
                cmd = command(kind, name, root, a.city, force)
                return cmd.replace(f"cd {root} ", f"cd {printed} ", 1) if not via_gc(root) else cmd
            expected.append(Expected(label, roots, cmd_for))
        miss = missing_rows(open(a.log, errors="replace").read(), expected)
        for m in miss:
            print(m)
        if not miss:
            print("every scope has its row: " + ", ".join(e.label for e in expected))
        return 1 if miss else 0
    ok, detail = judge_supervisor(open(a.log, errors="replace").read())
    print(detail)
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
