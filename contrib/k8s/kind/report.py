#!/usr/bin/env python3
"""report.py - build the durable kind smoke report.

The harness writes a run record (JSON) as it goes; this script joins it with
the workaround inventory and the markers actually present in the harness
source, and prints the report (schema gascity.k8s-kind-smoke.report/v1).

Workaround accounting is derived, never hand-counted:
  applied             inventory entries whose mode status is "applied" for this
                      run's mode, minus those removed with proof
  removed_with_proof  an id whose run evidence says applied=false,
                      without_workaround=true, exercised=true, result=pass
  verified_needed     an id whose removal experiment (applied=false,
                      without_workaround=true) exercised its path and failed
                      at one of the stages the entry names. A failure anywhere
                      else proves nothing about this workaround. When no
                      entry has a removal experiment the list is empty and
                      verified_needed_measured is false, so "none verified"
                      never reads as "none needed"
  not_exercised       entries whose mode status says this mode never reaches
                      the workaround's path

A run that died before writing its record reports outcome "incomplete" and
counts every inventory id that could apply, so unknown evidence never reads as
zero workarounds.

Usage: report.py [--state <dir>] <inventory.json> <harness.sh>
       report.py --markdown <report.json>

With --state the run record is collected from the files the harness keeps in
<dir>; without it the report is the incomplete one for a run that died before
writing a record (identity from GITHUB_* and the harness env). --markdown
renders an existing report for a job summary.
"""
import importlib.util
import json
import os
import re
import sys

SCHEMA = "gascity.k8s-kind-smoke.report/v1"
INVENTORY_SCHEMA = "gascity.k8s-kind-smoke.workaround-inventory/v1"


def _sibling_module(filename: str, name: str):
    path = os.path.join(os.path.dirname(os.path.abspath(__file__)), filename)
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def _derive_module():
    return _sibling_module("derive-markers.py", "kind_derive_markers")


def _channel_module():
    return _sibling_module("channel_evidence.py", "kind_channel_evidence")


def _check_identity(inventory: dict, source_text: str) -> list:
    """Return the inventory entries after proving ids match the source markers."""
    entries = inventory.get("entries")
    if not isinstance(entries, list):
        raise ValueError("inventory has no entries list")
    inv_ids = []
    for entry in entries:
        ident = entry.get("id") if isinstance(entry, dict) else None
        if not ident:
            raise ValueError("inventory entry without an id")
        if ident in inv_ids:
            raise ValueError("duplicate inventory id %r" % ident)
        inv_ids.append(ident)
    derived = _derive_module().derive(source_text)
    counts = derived["counts"]
    if counts["malformed"]:
        raise ValueError("%d malformed WORKAROUND marker(s) in the harness" % counts["malformed"])
    if counts["duplicates"]:
        raise ValueError("%d duplicate WORKAROUND marker(s) in the harness" % counts["duplicates"])
    markers = set(derived["ids"])
    for ident in sorted(markers - set(inv_ids)):
        raise ValueError("marker %r has no inventory entry" % ident)
    for ident in sorted(set(inv_ids) - markers):
        raise ValueError("inventory id %r has no marker in the harness" % ident)
    return entries


def _status(entry: dict, mode) -> str:
    modes = entry.get("modes") or {}
    if mode in modes:
        return str(modes[mode])
    # Unknown mode: the entry applies if any mode applies it.
    return "applied" if "applied" in {str(v) for v in modes.values()} else "not-exercised"


def _entry_stages(entry: dict) -> set:
    """The harness stage names an inventory entry's free-text stage lists."""
    text = re.sub(r"\([^)]*\)", "", str(entry.get("stage") or ""))
    return {part.strip() for part in text.split(",") if part.strip()}


def build_report(inventory: dict, source_text: str, run) -> dict:
    """Join a run record with the inventory into the durable report."""
    entries = _check_identity(inventory, source_text)
    complete = isinstance(run, dict) and "smoke" in run and "cleanup" in run
    record = run if isinstance(run, dict) else {}
    mode = record.get("mode") or None
    evidence = record.get("workaround_evidence") or {}

    failed_stage = record.get("failed_stage") or ""
    applied, not_exercised, removed, needed = [], [], [], []
    measured = False
    for entry in entries:
        ident = entry["id"]
        ev = evidence.get(ident) or {}
        experiment = ev.get("applied") is False and ev.get("without_workaround") is True
        measured = measured or experiment
        proven = experiment and ev.get("exercised") is True and ev.get("result") == "pass"
        needed_here = (experiment and ev.get("exercised") is True and ev.get("result") == "fail"
                       and failed_stage in _entry_stages(entry))
        if proven:
            removed.append(ident)
        elif needed_here:
            needed.append(ident)
        elif _status(entry, mode) == "applied":
            applied.append(ident)
        else:
            not_exercised.append(ident)

    smoke = record.get("smoke") or {"bead_id": "", "closed": False,
                                    "seconds_to_close": None, "verified_by": ""}
    cleanup = record.get("cleanup") or {"result": "unknown", "leftovers": []}
    outcome = record.get("outcome") or "incomplete"
    if not complete:
        outcome = "incomplete" if outcome == "pass" else outcome
    elif outcome == "pass" and not (smoke.get("closed") is True and cleanup.get("result") == "pass"):
        outcome = "fail"

    channel = None
    if "runtime_channel" in record:
        channel = _channel_module().summarize(record["runtime_channel"], record.get("run") or {})
        if channel["enabled"] and channel["state"] != "pass" and outcome == "pass":
            outcome = "fail"

    report = {
        "schema": SCHEMA,
        "run": record.get("run") or {},
        "mode": mode or "unknown",
        "engine": record.get("engine") or "unknown",
        "versions": record.get("versions") or {},
        "stages": record.get("stages") or [],
        "smoke": smoke,
        "cleanup": cleanup,
        "workarounds": {
            "applied": applied,
            "verified_needed": needed,
            "verified_needed_measured": measured,
            "not_exercised": not_exercised,
            "removed_with_proof": removed,
            "counts": {
                "applied": len(applied),
                "verified_needed": len(needed),
                "not_exercised": len(not_exercised),
                "removed_with_proof": len(removed),
            },
        },
        "injected_failure": record.get("injected_failure") or "none",
        "outcome": outcome,
        "failed_stage": record.get("failed_stage") or "",
    }
    if channel is not None:
        report["runtime_channel"] = channel
    return report


def _read_kv(path: str) -> dict:
    """Read a key=value file; a missing file is an empty record."""
    out = {}
    try:
        with open(path, encoding="utf-8") as fh:
            for line in fh:
                key, sep, value = line.rstrip("\n").partition("=")
                if sep:
                    out[key] = value
    except OSError:
        pass
    return out


def _read_tsv(path: str) -> list:
    """Read a tab-separated file into lists of fields; missing means empty."""
    try:
        with open(path, encoding="utf-8") as fh:
            return [line.rstrip("\n").split("\t") for line in fh if line.strip()]
    except OSError:
        return []


def _run_identity(environ: dict) -> dict:
    return {
        "id": environ.get("GITHUB_RUN_ID") or environ.get("HARNESS_RUN_ID", ""),
        "attempt": environ.get("GITHUB_RUN_ATTEMPT", ""),
        "event": environ.get("GITHUB_EVENT_NAME") or "local",
        "sha": environ.get("GITHUB_SHA") or environ.get("HARNESS_SHA", ""),
        "ref": environ.get("GITHUB_REF", ""),
    }


def incomplete_record(environ: dict) -> dict:
    """Return the record for a run that died before it could write one."""
    return {
        "outcome": "incomplete",
        "failed_stage": "before-report",
        "mode": environ.get("HARNESS_MODE") or environ.get("SMOKE_AGENT") or "unknown",
        "engine": environ.get("HARNESS_ENGINE") or environ.get("ENGINE") or "unknown",
        "run": _run_identity(environ),
        "injected_failure": environ.get("HARNESS_INJECT_FAILURE") or environ.get("INJECT_FAILURE") or "none",
    }


def collect(state_dir: str, environ: dict) -> dict:
    """Assemble the run record from the files the harness keeps under state_dir."""
    outcome = _read_kv(os.path.join(state_dir, "outcome.env"))
    smoke_env = _read_kv(os.path.join(state_dir, "smoke.env"))
    cleanup_env = _read_kv(os.path.join(state_dir, "cleanup.env"))
    result = outcome.get("outcome") or "incomplete"
    stages = []
    for row in _read_tsv(os.path.join(state_dir, "stages.tsv")):
        if len(row) == 3:
            seconds = int(row[2]) if row[2].isdigit() else 0
            stages.append({"name": row[0], "result": row[1], "seconds": seconds})
    versions = {row[0]: row[1] for row in _read_tsv(os.path.join(state_dir, "versions.tsv")) if len(row) == 2}
    leftovers = [row[0] for row in _read_tsv(os.path.join(state_dir, "cleanup.leftovers"))]
    # Images the run used but deliberately does not remove (pulled node and
    # registry images, the caller's :latest names): not failures, but not gone.
    retained = sorted({row[0] for row in _read_tsv(os.path.join(state_dir, "cleanup.retained"))})
    seconds_to_close = smoke_env.get("seconds_to_close", "")
    sha = environ.get("GITHUB_SHA", "")
    mode = environ.get("HARNESS_MODE") or environ.get("SMOKE_AGENT") or "unknown"
    evidence = {}
    for row in _read_tsv(os.path.join(state_dir, "evidence.tsv")):
        if len(row) != 2:
            continue
        applied = row[1] == "1"
        previous = evidence.get(row[0], {})
        evidence[row[0]] = {
            "applied": applied and previous.get("applied", True),
            "without_workaround": (not applied) or previous.get("without_workaround", False),
            "exercised": True,
            "result": "pass" if result == "pass" else "fail",
            "sha": sha,
            "mode": mode,
        }
    run = _run_identity(environ)
    channel = _channel_module().collect(os.path.join(state_dir, "channel"), run)
    record = {
        "outcome": result,
        "failed_stage": outcome.get("failed_stage", ""),
        "mode": mode,
        "engine": environ.get("HARNESS_ENGINE") or environ.get("ENGINE") or "unknown",
        "run": run,
        "versions": versions,
        "stages": stages,
        "smoke": {
            "bead_id": smoke_env.get("bead_id", ""),
            "closed": smoke_env.get("closed") == "true",
            "seconds_to_close": int(seconds_to_close) if seconds_to_close.isdigit() else None,
            "verified_by": smoke_env.get("verified_by", ""),
        },
        "cleanup": {"result": cleanup_env.get("result", "unknown"), "leftovers": leftovers, "retained": retained},
        "injected_failure": environ.get("HARNESS_INJECT_FAILURE") or environ.get("INJECT_FAILURE") or "none",
        "workaround_evidence": evidence,
    }
    if channel is not None:
        record["runtime_channel"] = channel
    return record


def render_markdown(report: dict) -> str:
    """Render a report as the Markdown a job summary shows."""
    wa = report.get("workarounds", {})
    counts = wa.get("counts", {})
    smoke = report.get("smoke", {})
    cleanup = report.get("cleanup", {})
    run = report.get("run", {})
    lines = [
        "### Kubernetes kind smoke: %s" % report.get("outcome", "unknown"),
        "",
        "| | |",
        "|---|---|",
        "| mode | %s |" % report.get("mode", "unknown"),
        "| engine | %s |" % report.get("engine", "unknown"),
        "| run | %s attempt %s (%s) |" % (run.get("id", ""), run.get("attempt", ""), run.get("event", "")),
        "| commit | %s |" % run.get("sha", ""),
        "| failed stage | %s |" % (report.get("failed_stage") or "none"),
        "| injected failure | %s |" % report.get("injected_failure", "none"),
        "| slung bead | %s (closed: %s, verified by %s) |" % (
            smoke.get("bead_id") or "none", str(smoke.get("closed", False)).lower(), smoke.get("verified_by") or "nothing"),
        "| cleanup | %s |" % cleanup.get("result", "unknown"),
        "| left in place on purpose | %s |" % (", ".join(cleanup.get("retained") or []) or "nothing"),
        "",
        "Workarounds applied in this mode: %s; removed with proof: %s; verified needed: %s; not exercised: %s."
        % (counts.get("applied", "?"), counts.get("removed_with_proof", "?"),
           counts.get("verified_needed", "?") if wa.get("verified_needed_measured") else "not measured",
           counts.get("not_exercised", "?")),
        "",
    ]
    if wa.get("applied"):
        lines.append("Applied: " + ", ".join(wa["applied"]))
        lines.append("")
    lines.extend(_channel_markdown(report.get("runtime_channel")))
    if report.get("mode") == "probe":
        lines.append("This probe run exercises no Claude login, trust, inference, mail or rig path; "
                     "those are not covered by this lane.")
    return "\n".join(lines) + "\n"


def _channel_markdown(channel) -> list:
    """Return the job-summary lines for the runtime-channel section, if any."""
    if not isinstance(channel, dict):
        return []
    if not channel.get("enabled"):
        return ["Runtime channel: off (not measured).", ""]
    counts = channel.get("audit_counts") or {}
    audit = channel.get("audit") or {}
    probe = channel.get("probe") or {}
    mhol = channel.get("mhol") or {}
    lines = [
        "Runtime channel: %s; cleanliness %s; controller-only %s; final acceptance %s."
        % (channel.get("state"), channel.get("cleanliness"), channel.get("controller_only_verdict"),
           channel.get("final_acceptance")),
        "Audit requests: B1 %s, B2 %s, B3 %s, B4 %s, pods/exec %s, total %s."
        % tuple(counts.get(key, "?") for key in ("B1", "B2", "B3", "B4", "pods_exec", "total")),
        "Audit identity: %s (source: %s); other identity requests: %s."
        % (audit.get("user", "unknown"), audit.get("user_source", "unknown"), counts.get("other_identity", "?")),
        "Image identity: image source: %s." % channel.get("image_source", "unknown"),
        "Probe: %s; hub execs %s (%s)." % (probe.get("basis", "no basis recorded"), probe.get("hub_execs", "?"),
                                          probe.get("hub_execs_source", "no source recorded")),
        "M-hol: %s%s%s." % (mhol.get("state", "not_run"),
                            ", target " + str(mhol["target_verdict"]) if mhol.get("target_verdict") else "",
                            " (target %s ms)" % mhol["judged_target_ms"] if mhol.get("judged_target_ms") is not None else ""),
    ]
    lines.extend("Problem: %s" % problem for problem in channel.get("problems") or [])
    lines.append("")
    return lines


def main(argv: list) -> int:
    """Print the report (or its Markdown) for an inventory, a harness source and a run."""
    args = argv[1:]
    state = None
    markdown = False
    while args and args[0].startswith("--"):
        flag = args.pop(0)
        if flag == "--state" and args:
            state = args.pop(0)
        elif flag == "--markdown":
            markdown = True
        else:
            sys.stderr.write("report.py: unknown flag %s\n" % flag)
            return 2
    if markdown:
        if len(args) != 1:
            sys.stderr.write("usage: report.py --markdown <report.json>\n")
            return 2
        with open(args[0], encoding="utf-8") as fh:
            sys.stdout.write(render_markdown(json.load(fh)))
        return 0
    if len(args) != 2:
        sys.stderr.write("usage: report.py [--state <dir>] <inventory.json> <harness.sh>\n"
                         "       report.py --markdown <report.json>\n")
        return 2
    with open(args[0], encoding="utf-8") as fh:
        inventory = json.load(fh)
    with open(args[1], encoding="utf-8") as fh:
        source = fh.read()
    run = collect(state, dict(os.environ)) if state else incomplete_record(dict(os.environ))
    try:
        report = build_report(inventory, source, run)
    except ValueError as error:
        sys.stderr.write("report.py: %s\n" % error)
        return 1
    print(json.dumps(report, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
