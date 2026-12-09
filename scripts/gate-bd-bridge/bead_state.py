#!/usr/bin/env python3
"""Judge the state bd reports for the gate's beads, field by field.

A read-back step logs `gc bd show <id> --json` or `gc bd list --all --json`:
the command line, a notice from gc, then bd's JSON array of issues. A grep of
that log cannot catch a lost close or claim, because the command line, a
title such as "gate closed first" or any other bead can carry the word. This
parses the issues and compares each wanted bead's own status and assignee.

  bead_state.py --log LOG --want ID=STATUS[:ASSIGNEE] [--want ...]
  bead_state.py --log LOG --manifest MANIFEST --scope city|rig

ID=STATUS wants the bead unassigned. --manifest derives the wants from the
drill's manifest (run-cell.sh write_manifest): see manifest_wants.
Exit 0 when every bead reads back as wanted, 1 when one does not or is
missing, 2 on unreadable input.
"""

import argparse
import json
import re
import sys
from dataclasses import dataclass

# A JSON document starts at the head of a line; the command line run_step logs
# first and gc's notices never do.
_DOC_START = re.compile(r"^[\[{]", re.M)


@dataclass(frozen=True)
class Want:
    bead_id: str
    status: str
    assignee: str = ""  # "" wants the bead unassigned

    def __str__(self):
        return f"{self.bead_id}={self.status}" + (f":{self.assignee}" if self.assignee else "")


def parse_want(spec):
    """ID=STATUS (unassigned) or ID=STATUS:ASSIGNEE."""
    bead_id, eq, state = spec.partition("=")
    status, colon, assignee = state.partition(":")
    if not (bead_id and eq and status) or (colon and not assignee):
        raise ValueError(f"want ID=STATUS or ID=STATUS:ASSIGNEE, got {spec!r}")
    return Want(bead_id, status, assignee)


def manifest_wants(manifest, scope):
    """What the manifest's items must read back as. The work loop leaves the
    open item open, the claimed item in_progress and assigned to the
    manifest's worker, and the closed item closed. c-upgrade closes the
    claimed item in phase 1 (claimed_closed_in_p1); it keeps its assignee.
    The rig item stays open."""
    if scope == "rig":
        return [Want(manifest["rig"], "open")]
    claimed = "closed" if manifest.get("claimed_closed_in_p1") else "in_progress"
    return [Want(manifest["open"], "open"),
            Want(manifest["claimed"], claimed, manifest["worker"]),
            Want(manifest["closed"], "closed")]


def _issue_dicts(doc):
    if isinstance(doc, list):
        for item in doc:
            yield from _issue_dicts(item)
    elif isinstance(doc, dict):
        if isinstance(doc.get("id"), str) and "status" in doc:
            yield doc
        elif "data" in doc:
            yield from _issue_dicts(doc["data"])


def issues(text):
    """Every bd issue in the JSON documents of a step log, by id."""
    dec, found, pos = json.JSONDecoder(), {}, 0
    while True:
        m = _DOC_START.search(text, pos)
        if not m:
            return found
        try:
            doc, pos = dec.raw_decode(text, m.start())
        except ValueError:
            pos = m.end()
            continue
        for item in _issue_dicts(doc):
            found[item["id"]] = item


def mismatches(found, wants):
    """One message per wanted bead that is missing or in another state."""
    miss = []
    for w in wants:
        got = found.get(w.bead_id)
        if got is None:
            miss.append(f"{w.bead_id}: not in bd's output")
            continue
        status, assignee = str(got.get("status") or ""), str(got.get("assignee") or "")
        if (status, assignee) != (w.status, w.assignee):
            miss.append(f"{w.bead_id}: want status={w.status!r} assignee={w.assignee!r}, "
                        f"got status={status!r} assignee={assignee!r}")
    return miss


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    p.add_argument("--log", required=True, help="a read-back step's log")
    p.add_argument("--want", action="append", type=parse_want, default=[], metavar="ID=STATUS[:ASSIGNEE]")
    p.add_argument("--manifest", help="the drill's manifest.json")
    p.add_argument("--scope", choices=("city", "rig"), help="which manifest items the log holds")
    a = p.parse_args(argv)
    if bool(a.manifest) != bool(a.scope):
        p.error("--manifest and --scope go together")
    if not (a.want or a.manifest):
        p.error("nothing to judge: give --want or --manifest with --scope")
    try:
        wants = list(a.want)
        if a.manifest:
            with open(a.manifest) as f:
                wants += manifest_wants(json.load(f), a.scope)
        with open(a.log, errors="replace") as f:
            found = issues(f.read())
    except (OSError, ValueError, KeyError) as e:
        print(f"bead_state: {e!r}", file=sys.stderr)
        return 2
    miss = mismatches(found, wants)
    print("\n".join(miss) if miss else "every bead reads back as wanted: " + ", ".join(map(str, wants)))
    return 1 if miss else 0


if __name__ == "__main__":
    sys.exit(main())
