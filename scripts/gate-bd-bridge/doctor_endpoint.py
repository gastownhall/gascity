#!/usr/bin/env python3
"""doctor_endpoint.py: judge gc doctor's beads-store endpoint payload (WI-3).

`gc doctor --json` projects, for a bd-owned proxied city, a `beads-store`
result whose payload carries gc's read-only account of bd's proxy:
results[name=beads-store].payload.endpoint. A bd 1.4 proxy's record carries
`control_proto: 1`, and its data port accepts only bd's BDPROXY1 handshake, so
doctor must not probe it: `probe` stays absent.

The wire sentinel alone cannot be trusted to see this defect. Doctor's probe
gives up after 2s (proxyendpoint.ProbeSessionTimeout) while bd 1.4's proxy
closes a silent client after 5s, so the dial ends client-first and looks like a
TCP liveness probe unless the sentinel also times the silence (it does, see
handshake_sentinel.py silent_until_client_gave_up). This judge reads gc's own
account instead, which has no timing to misread.

Subcommands:
  bdproxy1 --log DOCTOR_LOG   exit 0 when the endpoint is live, control_proto
                              is 1 and no probe was attempted; 1 otherwise
  show --log DOCTOR_LOG       print the endpoint (always exit 0; observe)
"""

import argparse
import json
import sys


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


def endpoint_from_log(path):
    """The beads-store endpoint payload of the last doctor report in the log,
    or None when there is no report or no endpoint."""
    with open(path, errors="replace") as f:
        text = f.read()
    found = None
    for doc in _documents(text):
        results = doc.get("results")
        if not isinstance(results, list):
            continue
        found = None
        for r in results:
            if isinstance(r, dict) and r.get("name") == "beads-store":
                payload = r.get("payload") or {}
                ep = payload.get("endpoint") if isinstance(payload, dict) else None
                if isinstance(ep, dict):
                    found = ep
    return found


def judge_bdproxy1(ep):
    if ep is None:
        return False, "no beads-store payload.endpoint in the doctor report (not a proxied city, or no --json report)"
    summary = (f"verdict={ep.get('verdict')!r} control_proto={ep.get('control_proto')!r} "
               f"probe={ep.get('probe', '<absent>')!r} detail={ep.get('detail', '')!r}")
    if ep.get("verdict") != "live":
        # Doctor only probes a live proxy, so a non-live one proves nothing.
        return False, "endpoint is not live, so the no-probe check would be vacuous: " + summary
    if ep.get("control_proto") != 1:
        return False, "a bd 1.4 proxy record must carry control_proto: 1: " + summary
    if "probe" in ep:
        return False, "doctor probed a BDPROXY1 data port with plain MySQL: " + summary
    return True, summary


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    sub = ap.add_subparsers(dest="cmd", required=True)
    for name in ("bdproxy1", "show"):
        sub.add_parser(name).add_argument("--log", required=True)
    args = ap.parse_args(argv)
    ep = endpoint_from_log(args.log)
    if args.cmd == "show":
        print(json.dumps(ep, sort_keys=True) if ep is not None else "no beads-store endpoint payload")
        return 0
    ok, detail = judge_bdproxy1(ep)
    print(detail)
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
