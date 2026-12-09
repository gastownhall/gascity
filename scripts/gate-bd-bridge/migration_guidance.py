#!/usr/bin/env python3
"""migration_guidance.py: the gate's judge of gc's bd 1.4 migration guidance (WI-4).

WI-4 (gastownhall/gascity#9890) makes `gc start` refuse a city whose bd 1.4
would refuse a store still at the bd 1.3 schema, and print one row per scope:

  city  <root>   schema v66 -> v74   <command>
  rig <name>  <root>   schema v66 -> v74   <command>

The gate judges the command gc printed instead of re-deriving it. A row's
command must migrate exactly its own store, and `cd` alone does not name one:
an agent's shell exports BEADS_DIR, GC_CITY and GC_RIG, and bd and gc bd rank
them above the working directory (#9892). Two shapes name the store:

  cd <root> && BEADS_DIR=<root>/.beads <bd> migrate schema
      bd in the store; <bd> is bd from PATH or the city's pinned bd by path
  cd <city> && gc bd --city <city> [--rig <name>] migrate schema
      gc bd from the city, for a store on a Dolt server gc or bd runs

Either ends in `migrate schema`, plus --force exactly for a scope that syncs
with a Dolt remote, and sets nothing else: no BD_ALLOW_* or
BD_IGNORE_SCHEMA_SKEW. Bare `bd migrate` is refused in proxied mode and is
never the command. The drill runs the command a row prints (`command`), so it
migrates with exactly the text an operator runs.

Subcommands:
  rows --log START_LOG --city C --scope city:ROOT --scope rig:NAME:ROOT [--force LABEL]... [--via-gc]
                       every scope has its row (exit 1, one line per miss)
  command --log START_LOG --city C --scope SCOPE [--force LABEL]... [--via-gc]
                       print SCOPE's command from its row (exit 1 when none passes)
  supervisor --log SUPERVISOR_LOG
  step1 --log START_LOG    print step 1's commands, one per line (exit 1 if none)
  backup --log START_LOG   print step 2's copies as "SRC<TAB>NAME" (exit 1 if none)
  backup-covers --log START_LOG --scope city:ROOT --scope rig:NAME:ROOT
                       exit 1 when step 2 leaves a store out (missing_backups)
  via-gc --root R      exit 0 when R is a gc-managed Dolt scope (via_gc), else 1

--force LABEL names a scope ("city", "rig <name>") that syncs with a Dolt
remote; --via-gc requires the gc bd shape for every scope.
"""

import argparse
import json
import os
import re
import shlex
import sys
from dataclasses import dataclass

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
    """The scope lives on gc's managed Dolt sql-server: a plain bd cannot reach
    it. The drill uses it to check its fixture, never to judge gc's rows."""
    return _dolt_mode(root) == "server" and _auto_start_disabled(root)


_ASSIGNMENT = re.compile(r"[A-Za-z_][A-Za-z0-9_]*=")


def _words(command):
    """A printed command as shell words. Quotes are removed, and && ; | ( )
    are words of their own, so a second command cannot hide in a word."""
    lexer = shlex.shlex(command, posix=True, punctuation_chars=True)
    lexer.whitespace_split = True
    return list(lexer)


def _same_path(a, b):
    """Whether two printed paths name the same directory."""
    return not _aliases(a).isdisjoint(_aliases(b))


def _verb_problem(args, force):
    want = ["migrate", "schema"] + (["--force"] if force else [])
    return "" if args == want else f"runs `{' '.join(args)}`, want `{' '.join(want)}`"


def _bd_problem(cd, env, rest, scope, force):
    names = [e.partition("=")[0] for e in env]
    others = [n for n in names if n != "BEADS_DIR"]
    if others:
        return f"sets {', '.join(others)}: the command may set only BEADS_DIR"
    if not _same_path(cd, scope.root):
        return f"runs in {cd}, not in the store's {scope.root}"
    beads_dir = dict(e.partition("=")[::2] for e in env).get("BEADS_DIR")
    store = os.path.join(scope.root, ".beads")
    if beads_dir is None:
        return f"names no store: bd takes a shell's BEADS_DIR over its working directory, so it needs BEADS_DIR={store}"
    if not _same_path(beads_dir, store):
        return f"BEADS_DIR={beads_dir} is not the store's {store}"
    if not rest or not (rest[0] == "bd" or os.path.isabs(rest[0])):
        return "runs no bd (bd from PATH, or the city's pinned bd by its path)"
    return _verb_problem(rest[1:], force)


def _gc_bd_problem(cd, env, args, scope, city, force):
    if env:
        return f"sets {', '.join(e.partition('=')[0] for e in env)} before gc bd"
    if not _same_path(cd, city):
        return f"runs in {cd}, not in the city {city}"
    flags = {}
    while len(args) >= 2 and args[0] in ("--city", "--rig") and args[0] not in flags:
        flags[args[0]], args = args[1], args[2:]
    if "--city" not in flags:
        return "gc bd names no --city: it takes a shell's GC_CITY over its working directory"
    if not _same_path(flags["--city"], city):
        return f"--city {flags['--city']} is not the city {city}"
    rig = flags.get("--rig")
    if scope.kind == "rig" and rig != scope.name:
        return f"gc bd names {f'--rig {rig}' if rig else 'no --rig'}, want --rig {scope.name}"
    if scope.kind == "city" and rig is not None:
        return f"gc bd names --rig {rig} for the city's own store"
    return _verb_problem(args, force)


def problem(command, scope, city, force=False, via_gc=False):
    """Why a printed command does not migrate exactly scope's store: "" when it
    does (its shapes are in the module docstring)."""
    try:
        words = _words(command)
    except ValueError as e:
        return f"cannot split it into shell words: {e}"
    if len(words) < 4 or words[0] != "cd" or words[2] != "&&":
        return "does not start `cd <dir> && `"
    cd, rest = words[1], words[3:]
    env = []
    while rest and _ASSIGNMENT.match(rest[0]):
        env.append(rest.pop(0))
    if rest[:2] == ["gc", "bd"]:
        return _gc_bd_problem(cd, env, rest[2:], scope, city, force)
    if via_gc:
        return "does not run gc bd from the city: the store is on gc's managed Dolt server"
    return _bd_problem(cd, env, rest, scope, force)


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
# `cd <store> && BEADS_DIR=<store>/.beads <bd> dolt stop`, bd from PATH or the
# city's pinned bd.
_BD_DOLT_STOP = re.compile(r"^ {7}(cd \S.* && \S.* dolt stop)\s*$")


def step1_commands(text):
    """Step 1 as commands: `gc stop <city>`, `gc supervisor stop` when the
    guidance names it, then each bd-served store's `bd dolt stop` line."""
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


ROW = re.compile(r"^  (city|rig \S+)  (\S.*?)   schema v(\d+) -> v(\d+)   (.+?)\s*$")


@dataclass
class Row:
    label: str  # "city" or "rig <name>"
    path: str
    db: int  # the store's schema
    binary: int  # the schema the bd gc ran expects
    command: str


def guidance_rows(text):
    """Every row of gc's guidance table."""
    return [Row(m[1], m[2], int(m[3]), int(m[4]), m[5]) for m in map(ROW.match, text.splitlines()) if m]


def scope_row(text, scope, city, force=False, via_gc=False):
    """The row gc printed for scope: its label, its path (or a resolved alias
    of it), a forward schema transition and a command that migrates exactly
    its store. Returns (row, []) or (None, why each of its rows fails)."""
    why = []
    for r in guidance_rows(text):
        if r.label != scope.label:
            continue
        if not _same_path(r.path, scope.root):
            miss = f"path {r.path} is not {scope.root}"
        elif r.db >= r.binary:
            miss = f"schema v{r.db} -> v{r.binary} does not move forward"
        else:
            miss = problem(r.command, scope, city, force, via_gc)
        if not miss:
            return r, []
        why.append(f"`{r.command}` {miss}")
    return None, why


def missing_rows(text, scopes, city, force_labels=(), via_gc=False):
    """Every scope has its row (scope_row). Returns one message per miss."""
    miss = []
    for s in scopes:
        row, why = scope_row(text, s, city, s.label in force_labels, via_gc)
        if row is None:
            miss.append(f"{s.label} {s.root}: " + ("; ".join(why) or "no row"))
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
    row, why = scope_row(_read(a.log), a.scope, a.city, a.scope.label in a.force, a.via_gc)
    if row is None:
        print(f"{a.scope.label} {a.scope.root}: " + ("; ".join(why) or "no row"), file=sys.stderr)
        return 1
    print(row.command)
    return 0


def cmd_rows(a):
    return _verdict(missing_rows(_read(a.log), a.scope, a.city, a.force, a.via_gc),
                    "every scope has its row, and its command names its store: "
                    + ", ".join(s.label for s in a.scope))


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
    for name, run in (("rows", cmd_rows), ("command", cmd_command)):
        q = sub.add_parser(name)
        q.add_argument("--log", required=True)
        q.add_argument("--city", required=True)
        if name == "rows":
            q.add_argument("--scope", action="append", type=parse_scope, required=True, help="city:ROOT or rig:NAME:ROOT")
        else:
            q.add_argument("--scope", type=parse_scope, required=True, help="city:ROOT or rig:NAME:ROOT")
        q.add_argument("--force", action="append", default=[], help="a scope label that syncs with a Dolt remote")
        q.add_argument("--via-gc", action="store_true", help="every scope's command runs gc bd from the city")
        q.set_defaults(run=run)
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
