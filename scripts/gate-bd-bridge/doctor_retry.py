#!/usr/bin/env python3
"""doctor_retry.py: may a failed gc doctor run be retried during cold start?

gc doctor's `order-firing-current` check goes blocking when an order that has
never fired is overdue by 1.5x its interval. Right after `gc start` the
supervisor has not ticked every order yet, and in direct mode (bd serves its
own Dolt) a tick is slow, so the check is red in short windows (seen around
[45s, 115s) after start) and clears on its own. That is a cold-start false
positive, identical in v1.5.1, not a bridge regression. The gate re-runs doctor
when that check is the ONLY blocking failure (lib.sh doctor_with_order_retry).

  classify --log DOCTOR_LOG
      Reads the last `gc doctor --json` report in the step log.
      exit 0  the report has no blocking failure
      exit 3  the only blocking failure is order-firing-current (retry)
      exit 1  anything else: another blocking failure, no report, or a report
              whose blocking_failed count disagrees with its results
"""

import argparse
import json
import sys

RETRYABLE = "order-firing-current"
EXIT_CLEAN, EXIT_FAIL, EXIT_RETRY = 0, 1, 3


def _documents(text):
    """Every JSON object that starts at the head of a line, in order."""
    dec, pos = json.JSONDecoder(), 0
    text = "\n" + text
    while True:
        i = text.find("\n{", pos)
        if i < 0:
            return
        try:
            doc, end = dec.raw_decode(text, i + 1)
        except ValueError:
            pos = i + 1
            continue
        pos = end
        if isinstance(doc, dict):
            yield doc


def last_report(path):
    with open(path, errors="replace") as f:
        text = f.read()
    report = None
    for doc in _documents(text):
        if isinstance(doc.get("results"), list):
            report = doc
    return report


def classify(report):
    """(exit code, detail) for one doctor report."""
    if report is None:
        return EXIT_FAIL, "no gc doctor --json report in the log"
    blocking = [
        r for r in report["results"]
        if isinstance(r, dict) and r.get("status") == "error" and r.get("severity") == "blocking"
    ]
    names = [str(r.get("name")) for r in blocking]
    counted = report.get("blocking_failed")
    if counted is not None and counted != len(blocking):
        return EXIT_FAIL, f"blocking_failed={counted!r} but {len(blocking)} blocking error result(s): {names}"
    if not blocking:
        return EXIT_CLEAN, "no blocking failure"
    if names == [RETRYABLE]:
        details = blocking[0].get("details") or []
        overdue = [d for d in details if isinstance(d, str) and "overdue" in d]
        return EXIT_RETRY, f"only blocking failure is {RETRYABLE}: {'; '.join(overdue) or blocking[0].get('message', '')}"
    return EXIT_FAIL, f"blocking failure(s): {', '.join(names)}"


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("classify")
    p.add_argument("--log", required=True)
    args = parser.parse_args(argv)
    code, detail = classify(last_report(args.log))
    print(detail)
    return code


if __name__ == "__main__":
    sys.exit(main())
