#!/usr/bin/env python3
"""Fold every bd-bridge gate cell into one matrix summary.

  summarize.py --results DIR --cells CELLS_JSON [--markdown OUT.md] [--json OUT.json]

DIR is searched recursively for cell.json files (one per cell artifact).
CELLS_JSON is the list of expected cells: [{"id":..,"title":..,"advisory":bool}].
A cell with no cell.json is "missing" (its job died before writing a result).
Exit 1 when any non-advisory cell is not "pass".
"""

import argparse
import json
import os
import sys


def load_results(root):
    out = {}
    for dirpath, _, files in os.walk(root):
        if "cell.json" in files:
            with open(os.path.join(dirpath, "cell.json")) as f:
                doc = json.load(f)
            out[doc["cell"]] = doc
    return out


def summarize(results, cells):
    rows, failed = [], False
    for cell in cells:
        doc = results.get(cell["id"])
        verdict = doc["verdict"] if doc else "missing"
        steps = doc["steps"] if doc else []
        req_fail = [s for s in steps if s["status"] == "fail" and s["kind"] == "required"]
        obs_fail = [s for s in steps if s["status"] == "fail" and s["kind"] != "required"]
        advisory = bool(cell.get("advisory"))
        if verdict != "pass" and not advisory:
            failed = True
        rows.append({
            "id": cell["id"], "title": cell.get("title", ""), "advisory": advisory,
            "verdict": verdict, "steps": len(steps),
            "required_failures": [{"name": s["name"], "detail": s["detail"]} for s in req_fail],
            "observed_failures": [s["name"] for s in obs_fail],
            "toolsets": doc.get("toolsets", "") if doc else "",
        })
    return {"verdict": "fail" if failed else "pass", "cells": rows}


def markdown(summary):
    lines = ["## bd bridge gate (gc v1.5.2)", "",
             f"Overall: **{summary['verdict'].upper()}**", "",
             "| Cell | Verdict | Steps | First required failure |",
             "| --- | --- | --- | --- |"]
    for r in summary["cells"]:
        first = r["required_failures"][0] if r["required_failures"] else None
        why = f"`{first['name']}`: {first['detail'][:160]}" if first else ""
        why = why.replace("|", "\\|").replace("\n", " ")
        tag = " (advisory)" if r["advisory"] else ""
        lines.append(f"| {r['id']}{tag} | {r['verdict']} | {r['steps']} | {why} |")
    lines.append("")
    for r in summary["cells"]:
        if r["required_failures"] or r["observed_failures"]:
            lines.append(f"### {r['id']}: {r['title']}")
            for f in r["required_failures"]:
                lines.append(f"- required `{f['name']}`: {f['detail'][:400]}")
            for n in r["observed_failures"]:
                lines.append(f"- observed `{n}`")
            lines.append("")
    return "\n".join(lines) + "\n"


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("--results", required=True)
    ap.add_argument("--cells", required=True)
    ap.add_argument("--markdown")
    ap.add_argument("--json")
    args = ap.parse_args(argv)
    with open(args.cells) as f:
        cells = json.load(f)
    summary = summarize(load_results(args.results), cells)
    md = markdown(summary)
    if args.markdown:
        with open(args.markdown, "w") as f:
            f.write(md)
    if args.json:
        with open(args.json, "w") as f:
            json.dump(summary, f, indent=2)
    sys.stdout.write(md)
    return 0 if summary["verdict"] == "pass" else 1


if __name__ == "__main__":
    sys.exit(main())
