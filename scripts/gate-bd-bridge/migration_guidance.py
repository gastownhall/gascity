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
  backup-covers --log START_LOG --scope city:ROOT --scope rig:NAME:ROOT
                       exit 1 when step 2 leaves a store out (missing_backups)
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


@dataclass
class Scope:
    kind: str  # "city" or "rig"
    name: str  # the rig's name; "" for the city
    root: str

    @property
    def label(self):
        """The scope's label in gc's guidance rows."""
        return "city" if self.kind == "city" else f"rig {self.name}"


def parse_scope(spec):
    """A --scope argument: city:ROOT or rig:NAME:ROOT."""
    kind, _, rest = spec.partition(":")
    if kind == "city" and rest:
        return Scope("city", "", rest)
    name, _, root = rest.partition(":")
    if kind == "rig" and name and root:
        return Scope("rig", name, root)
    raise ValueError(f"want city:ROOT or rig:NAME:ROOT, got {spec!r}")


def _metadata(root):
    """The scope's .beads/metadata.json, or {} when it cannot be read."""
    try:
        with open(os.path.join(root, ".beads", "metadata.json")) as f:
            doc = json.load(f)
    except (OSError, ValueError):
        return {}
    return doc if isinstance(doc, dict) else {}


def _dolt_mode(root):
    return str(_metadata(root).get("dolt_mode", "")).strip()


def data_dir(root):
    """The scope's Dolt data dir as gc resolves it (scopeDoltDataDir): the
    metadata's dolt_data_dir, relative to .beads/, else .beads/dolt."""
    recorded = str(_metadata(root).get("dolt_data_dir") or "").strip()
    return os.path.normpath(os.path.join(root, ".beads", recorded or "dolt"))


def database_in_city_data_dir(city_root, rig_root):
    """The evidence gc's scopeStoreLivesInTheCitysManagedDolt reads: the rig's
    dolt_database is a Dolt database inside the city's data dir."""
    database = str(_metadata(rig_root).get("dolt_database") or "").strip()
    return bool(database) and os.path.exists(os.path.join(data_dir(city_root), database, ".dolt"))


def _auto_start_disabled(root):
    try:
        text = open(os.path.join(root, ".beads", "config.yaml"), errors="replace").read()
    except OSError:
        return False
    if re.search(r"^\s*dolt\.auto-start:\s*false\s*$", text, re.M):
        return True
    # Nested form: dolt:\n  auto-start: false. Parsed line by line: a regex
    # over the indented block can backtrack exponentially (CodeQL py/redos).
    in_dolt = False
    for line in text.splitlines():
        if not line.strip():
            continue
        if line[0] not in " \t":
            in_dolt = line.rstrip() == "dolt:" or re.fullmatch(r"dolt:\s*", line) is not None
            continue
        if in_dolt and re.fullmatch(r"[ \t]+auto-start:\s*false\s*", line):
            return True
    return False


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


def _aliases(path):
    """A path as printed and as resolved, to compare with a path gc printed."""
    return {os.path.normpath(path), os.path.realpath(path)}


def _store_home(scope, city, said_shared):
    """The scope whose data dir holds scope's store: the city's for a rig step
    2 names as inside the city copy whose database really lives there."""
    if scope.kind == "rig" and scope.name in said_shared and city and database_in_city_data_dir(city.root, scope.root):
        return city
    return scope


def missing_backups(text, scopes):
    """Step 2 copies every scope's store (_store_home's data dir). Returns one
    message per store step 2 leaves out."""
    copied = set().union(*(_aliases(src) for src, _ in backup_copies(text)))
    said_shared = set(shared_data_dir_rigs(text))
    city = next((s for s in scopes if s.kind == "city"), None)
    miss = []
    for s in scopes:
        home = _store_home(s, city, said_shared)
        want = data_dir(home.root)
        if copied.isdisjoint(_aliases(want)):
            why = " (step 2 says it is inside the city copy, but its database is not in the city's data dir)"
            miss.append(f"{s.label}: step 2 copies no {want}" + (why if s.name in said_shared and home is s else ""))
    return miss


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


def expected_row(scope, city, force):
    """The row gc must print for a scope: its label, its path (or a resolved
    alias of it) and exactly its command."""
    def cmd_for(printed):
        # The mode is the scope's own; the path is the one gc printed.
        cmd = command(scope.kind, scope.name, scope.root, city, force)
        return cmd if via_gc(scope.root) else cmd.replace(f"cd {scope.root} ", f"cd {printed} ", 1)
    return Expected(scope.label, list(dict.fromkeys([scope.root, os.path.realpath(scope.root)])), cmd_for)


def _read(path):
    with open(path, errors="replace") as f:
        return f.read()


def _verdict(miss, ok_line):
    """Prints every miss, or ok_line when there is none; the exit code."""
    print("\n".join(miss) if miss else ok_line)
    return 1 if miss else 0


def _listing(lines):
    """Prints lines one per line; exit 1 when there are none."""
    for line in lines:
        print(line)
    return 0 if lines else 1


def cmd_command(a):
    print(command(a.kind, a.name, a.root, a.city, a.force))
    return 0


def cmd_rows(a):
    expected = [expected_row(s, a.city, s.label in a.force) for s in a.scope]
    return _verdict(missing_rows(_read(a.log), expected),
                    "every scope has its row: " + ", ".join(e.label for e in expected))


def cmd_step1(a):
    return _listing(step1_commands(_read(a.log)))


def cmd_backup(a):
    return _listing([f"{src}\t{name}" for src, name in backup_copies(_read(a.log))])


def cmd_backup_covers(a):
    return _verdict(missing_backups(_read(a.log), a.scope),
                    "step 2 copies every store: " + ", ".join(s.label for s in a.scope))


def cmd_supervisor(a):
    ok, detail = judge_supervisor(_read(a.log))
    print(detail)
    return 0 if ok else 1


def cmd_via_gc(a):
    ok = via_gc(a.root)
    print(f"{a.root}: dolt_mode={_dolt_mode(a.root)!r} auto-start-false={_auto_start_disabled(a.root)} "
          f"-> {'gc-managed Dolt' if ok else 'not gc-managed'}")
    return 0 if ok else 1


def main(argv):
    p = argparse.ArgumentParser()
    sub = p.add_subparsers(dest="cmd", required=True)
    c = sub.add_parser("command")
    c.add_argument("--kind", choices=("city", "rig"), required=True)
    c.add_argument("--name", default="")
    c.add_argument("--root", required=True)
    c.add_argument("--city", required=True)
    c.add_argument("--force", action="store_true")
    c.set_defaults(run=cmd_command)
    r = sub.add_parser("rows")
    r.add_argument("--log", required=True)
    r.add_argument("--city", required=True)
    r.add_argument("--scope", action="append", type=parse_scope, default=[], help="city:ROOT or rig:NAME:ROOT")
    r.add_argument("--force", action="append", default=[], help="a scope label that syncs with a Dolt remote")
    r.set_defaults(run=cmd_rows)
    b = sub.add_parser("backup-covers")
    b.add_argument("--log", required=True)
    b.add_argument("--scope", action="append", type=parse_scope, required=True, help="city:ROOT or rig:NAME:ROOT")
    b.set_defaults(run=cmd_backup_covers)
    s = sub.add_parser("supervisor")
    s.add_argument("--log", required=True)
    s.set_defaults(run=cmd_supervisor)
    v = sub.add_parser("via-gc")
    v.add_argument("--root", required=True)
    v.set_defaults(run=cmd_via_gc)
    for name, run in (("step1", cmd_step1), ("backup", cmd_backup)):
        q = sub.add_parser(name)
        q.add_argument("--log", required=True)
        q.set_defaults(run=run)
    a = p.parse_args(argv)
    return a.run(a)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
