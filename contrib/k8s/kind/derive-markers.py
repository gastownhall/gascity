#!/usr/bin/env python3
"""derive-markers.py - derive WORKAROUND(<id>) markers from a harness file.

Reads the harness, never edits it. Prints one JSON object:
  sites      every marker occurrence (line, raw text, id, qualifier, verdict)
  ids        unique valid ids, sorted
  counts     naive (strict "WORKAROUND(<id>)" regex), parsed (comma-qualified
             accepted), duplicates, malformed, placeholders

A marker is "WORKAROUND(<id>)" or "WORKAROUND(<id>, <source location>)". A
marker whose closing parenthesis is missing on its line is malformed, not
skipped: a truncated marker must never look like "no workaround here".

Ported from the investigator's derive-markers.py (ga-cxsrr9yy); the
unterminated-marker rule is the addition.

Usage: derive-markers.py <harness.sh>
"""
import json
import re
import sys

ID_RE = re.compile(r"^[a-z0-9][a-z0-9-]*$")
MARKER_RE = re.compile(r"WORKAROUND\(([^)\n]*)(\)|$)")
NAIVE_RE = re.compile(r"WORKAROUND\(([a-z0-9-]+)\)")


def derive(text: str) -> dict:
    """Return the marker sites, sorted unique ids and counts found in text."""
    sites, ids, seen = [], [], {}
    naive = set()
    for lineno, line in enumerate(text.splitlines(), 1):
        for m in NAIVE_RE.finditer(line):
            naive.add(m.group(1))
        for m in MARKER_RE.finditer(line):
            raw = m.group(1)
            ident, _, qual = raw.partition(",")
            ident, qual = ident.strip(), qual.strip()
            if not m.group(2):
                verdict = "malformed"  # unterminated: no closing parenthesis
            elif ident == "<id>":
                verdict = "placeholder"  # the header's own doc text
            elif not ID_RE.match(ident):
                verdict = "malformed"
            elif ident in seen:
                verdict = "duplicate"
            else:
                verdict = "ok"
                seen[ident] = lineno
                ids.append(ident)
            sites.append({"line": lineno, "raw": m.group(0), "id": ident,
                          "qualifier": qual, "verdict": verdict})

    def count(verdict: str) -> int:
        return sum(1 for s in sites if s["verdict"] == verdict)

    return {
        "sites": sites,
        "ids": sorted(ids),
        "counts": {
            "naive_strict_regex_unique": len(naive),
            "parsed_unique_ids": len(ids),
            "marker_sites": len(sites),
            "duplicates": count("duplicate"),
            "malformed": count("malformed"),
            "placeholders": count("placeholder"),
        },
    }


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: derive-markers.py <harness.sh>")
    with open(sys.argv[1], encoding="utf-8") as fh:
        print(json.dumps(derive(fh.read()), indent=2))
