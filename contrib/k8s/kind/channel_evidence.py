"""channel_evidence.py - derive the runtime-channel section of the kind report.

report.py loads this module by path. The harness keeps raw evidence (ss text,
audit JSONL, process-census samples, M-hol latency samples, command return
codes) and this module derives every verdict from it. A caller-supplied
verdict is never trusted: final_acceptance is always "pending" and the
crypto sign-off is never reported here, because both belong to later,
separately owned scopes.

Section states
  disabled    the channel switch was off; nothing was measured
  pass        every piece of evidence below is complete and consistent
  incomplete  evidence is missing, truncated, or unreadable
  fail        evidence contradicts a requirement (foreign listener, an
              unauthenticated probe, a failed command, steady-state pods/exec)

"pass" says the evidence packet is whole. Cleanliness is separate: a DIRTY
block keeps its raw rows and cannot support controller_only_verdict "pass".

Audit accounting (one deterministic rule, documented here and in the README)
  * events are grouped by auditID, so a request seen at several stages counts
    once; its time is its earliest requestReceivedTimestamp (stageTimestamp
    when absent)
  * the window is half open, [start, end)
  * a request is complete at ResponseComplete or Panic; a watch is also
    complete at ResponseStarted, so a WATCH never disappears from B1
  * only events by the configured user in the configured namespace are
    counted; the others are reported as other_identity, never dropped silently
  * the configured user must come from kubectl auth whoami; a name read from
    the kubeconfig is unverified, and a window whose only requests belong to
    other identities is incomplete, so a wrong identity cannot read as zero
  * B1 pods list/watch with labelSelector exactly "gc-session" (the informer)
    B2 pods list with app=gc-agent and status.phase=Running (ListRunning)
    B3 pods requests selecting gc-session=<name>
    B4 every other request; pods/exec is counted in B4 and, independently,
    in pods_exec
"""
import calendar
import json
import math
import os
import re
from urllib.parse import parse_qs, urlsplit

SHA_RE = re.compile(r"^[0-9a-f]{40}$")
DIGEST_RE = re.compile(r"^sha256:[0-9a-f]{64}$")
TIME_RE = re.compile(r"^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)(?:\.(\d{1,9}))?Z$")
PID_RE = re.compile(r"pid=(\d+)")
MHOL_CASES = ("unloaded", "saturated", "throttled_reader")
MHOL_SAMPLES = 200
MHOL_TARGET_MS = 50  # the architect's saturated p95 bound; a record cannot move it
VERIFIED_USER_SOURCE = "kubectl-auth-whoami"  # the only audit-identity source that names what the API server audits
BLOCK_KINDS = ("steady", "start")
FINAL_STATUS = "pending"


class _Findings:
    """Collects missing-evidence and contradiction messages."""

    def __init__(self):
        self.missing = []
        self.failed = []

    def miss(self, message):
        self.missing.append(message)

    def fail(self, message):
        self.failed.append(message)

    def state(self):
        if self.failed:
            return "fail"
        return "incomplete" if self.missing else "pass"

    def problems(self):
        return self.failed + self.missing


def _is_int(value):
    return isinstance(value, int) and not isinstance(value, bool)


def _is_number(value):
    return isinstance(value, (int, float)) and not isinstance(value, bool) and math.isfinite(value)


def _text(value):
    return isinstance(value, str) and value.strip() != ""


def parse_time_us(value):
    """Return microseconds since the epoch for an RFC 3339 UTC time, or None."""
    match = TIME_RE.match(value) if isinstance(value, str) else None
    if not match:
        return None
    year, month, day, hour, minute, second = (int(match.group(i)) for i in range(1, 7))
    fraction = (match.group(7) or "").ljust(6, "0")[:6]
    try:
        seconds = calendar.timegm((year, month, day, hour, minute, second, 0, 0, 0))
    except (ValueError, OverflowError):
        return None
    return seconds * 1_000_000 + int(fraction)


def nearest_rank(sorted_values, percentile):
    """Nearest-rank percentile of an ascending list (integer arithmetic)."""
    rank = (percentile * len(sorted_values) + 99) // 100
    return sorted_values[max(rank, 1) - 1]


def _mhol(raw, run_sha):
    """Return the M-hol summary: not_run, invalid, or measured with a verdict."""
    if not isinstance(raw, dict) or raw.get("state", "not_run") == "not_run":
        return {"state": "not_run"}
    found = _Findings()
    if raw.get("executor") != "local":
        found.fail("M-hol ran on a non-local executor; only a local run is the measured verdict")
    if not _text(raw.get("host")):
        found.miss("M-hol host is missing")
    if raw.get("sha") != run_sha or not SHA_RE.match(str(raw.get("sha"))):
        found.fail("M-hol source SHA does not match the run SHA")
    for key in ("command", "cwd"):
        if not _text(raw.get(key)):
            found.miss("M-hol %s is missing" % key)
    if raw.get("units") != "ms":
        found.fail("M-hol units must be ms")
    if raw.get("returncode") != 0 or not _is_int(raw.get("returncode")):
        found.fail("M-hol driver did not return 0")
    target = raw.get("target_ms")
    if not _is_number(target):
        found.miss("M-hol target_ms is missing or invalid")
    elif target != MHOL_TARGET_MS:
        found.fail("M-hol target_ms %s is not the architect's fixed %d ms; the judge never takes a target from the record" % (target, MHOL_TARGET_MS))
    cases = raw.get("cases") if isinstance(raw.get("cases"), dict) else {}
    derived = {}
    for name in MHOL_CASES:
        derived[name] = _mhol_case(name, cases.get(name), found)
    out = {"state": "invalid" if found.problems() else "measured", "problems": found.problems()}
    for key in ("executor", "host", "sha", "command", "cwd", "units", "sample_basis", "returncode", "target_ms"):
        if key in raw:
            out[key] = raw[key]
    out["cases"] = {name: row for name, row in derived.items() if row is not None}
    if out["state"] != "measured":
        return out
    out["judged_target_ms"] = MHOL_TARGET_MS
    unloaded, saturated = derived["unloaded"], derived["saturated"]
    out["saturated_unloaded_p95_ratio"] = (
        None if unloaded["p95_ms"] == 0 else saturated["p95_ms"] / unloaded["p95_ms"])
    out["target_verdict"] = "pass" if saturated["p95_ms"] <= MHOL_TARGET_MS else "fail"
    miss = out["target_verdict"] == "fail"
    out["architect_stop"] = miss
    out["repeat_eligible"] = miss and saturated["load1"] > saturated["nproc"]
    return out


def _mhol_case(name, row, found):
    if not isinstance(row, dict):
        found.miss("M-hol case %s is missing" % name)
        return None
    samples = row.get("samples_ms")
    if not isinstance(samples, list) or len(samples) != MHOL_SAMPLES:
        found.miss("M-hol case %s needs exactly %d raw samples" % (name, MHOL_SAMPLES))
        return None
    if not all(_is_number(s) and s >= 0 for s in samples):
        found.fail("M-hol case %s has a negative, non-finite or non-numeric sample" % name)
        return None
    load1, nproc = row.get("load1"), row.get("nproc")
    if not _is_number(load1) or load1 < 0:
        found.miss("M-hol case %s load1 is missing or unreadable" % name)
        return None
    if not _is_int(nproc) or nproc <= 0:
        found.fail("M-hol case %s nproc is invalid" % name)
        return None
    ordered = sorted(samples)
    return {"samples_ms": list(samples), "p50_ms": nearest_rank(ordered, 50),
            "p95_ms": nearest_rank(ordered, 95), "p99_ms": nearest_rank(ordered, 99),
            "load1": load1, "nproc": nproc}


def _check_provenance(raw, run, found):
    run = run if isinstance(run, dict) else {}
    run_id = raw.get("run_id")
    if not _text(str(run_id) if run_id is not None else "") or str(run_id) != str(run.get("id", "")):
        found.fail("channel run_id does not match the run being reported")
    sha = raw.get("sha")
    if not isinstance(sha, str) or not SHA_RE.match(sha):
        found.miss("source sha is missing or not an exact 40-hex commit")
    elif sha != run.get("sha"):
        found.fail("channel sha does not match the run's source sha")
    for key in ("image_config", "image_manifest"):
        if not isinstance(raw.get(key), str) or not DIGEST_RE.match(raw[key]):
            found.miss("%s is missing or not a sha256 digest" % key)
    if not _text(raw.get("image_source")):
        found.miss("image_source is missing: the report cannot say where the image digests came from")
    commands = raw.get("commands")
    if not isinstance(commands, list) or not commands:
        found.miss("no command/cwd/return-code evidence")
        return
    for command in commands:
        argv = command.get("argv") if isinstance(command, dict) else None
        if not (isinstance(argv, list) and argv and all(isinstance(a, str) for a in argv)):
            found.miss("a command record has no argv")
        elif not _text(command.get("cwd")):
            found.miss("command %s has no cwd" % argv[0])
        elif command.get("returncode") != 0 or not _is_int(command.get("returncode")):
            found.fail("command %s returned %r" % (argv[0], command.get("returncode")))


def _listen_lines(text, port):
    """Return (local address, pids) for each LISTEN row on port in ss text."""
    rows = []
    for line in str(text).splitlines():
        fields = line.split()
        if len(fields) < 5 or fields[0] != "LISTEN":
            continue
        if fields[3].rpartition(":")[2] == str(port):
            rows.append((fields[3], [int(p) for p in PID_RE.findall(line)]))
    return rows


def _split_host_port(address):
    host, _, port = str(address).rpartition(":")
    return host, port


def _specific_ipv4(host):
    parts = host.split(".")
    if len(parts) != 4 or not all(p.isdigit() and 0 <= int(p) <= 255 and str(int(p)) == p for p in parts):
        return False
    return host != "0.0.0.0" and not host.startswith("127.")


def _check_listener(listener, found):
    if not isinstance(listener, dict):
        found.miss("no listener evidence")
        return
    if not _text(listener.get("risk")):
        found.miss("the named unreviewed-authenticated LAN-listener risk is not recorded")
    host, port = _split_host_port(listener.get("listen", ""))
    if not _specific_ipv4(host) or not port.isdigit() or not 1 <= int(port) <= 65535:
        found.fail("listen %r is not a specific non-loopback IPv4 address and port" % listener.get("listen"))
        return
    endpoint = str(listener.get("endpoint", ""))
    ep = re.match(r"^wss://([^/:]+):(\d+)$", endpoint)
    if not ep or ep.group(2) != port:
        found.fail("endpoint %r is not wss://<host>:%s" % (endpoint, port))
    if listener.get("pod_dial_returncode") != 0 or not _is_int(listener.get("pod_dial_returncode")):
        found.fail("the pod could not dial the endpoint (return code %r)" % listener.get("pod_dial_returncode"))
    for phase in ("before", "during", "after"):
        rc = listener.get(phase + "_rc")
        if not _is_int(rc) or rc != 0 or not isinstance(listener.get(phase), str):
            found.fail("ss %s the run was not read cleanly (return code %r)" % (phase, rc))
            return
    if _listen_lines(listener["before"], port):
        found.fail("a listener already owned the port before the run")
    owner = listener.get("owner_pid")
    during = _listen_lines(listener["during"], port)
    if not during:
        found.fail("no listener on the port during the run")
    for address, pids in during:
        if address != listener["listen"]:
            found.fail("listener bound %s, not the configured %s" % (address, listener["listen"]))
        if not _is_int(owner) or pids != [owner]:
            found.fail("listener on the port belongs to %s, not the controller (%r)" % (pids, owner))
    if _listen_lines(listener["after"], port):
        found.fail("a listener survived teardown")


def _check_probe(probe, found):
    if not isinstance(probe, dict):
        found.miss("no probe evidence")
        return
    if probe.get("authenticated") is not True:
        found.fail("the probe did not run authenticated")
    if probe.get("launch_secret") is not True:
        found.fail("the probe did not use a per-launch Secret")
    if not _is_int(probe.get("hub_execs")) or probe["hub_execs"] < 0:
        found.miss("no hub exec count")


def _audit_events(jsonl, found):
    events = []
    if not isinstance(jsonl, str):
        found.miss("audit JSONL is not readable text")
        return events
    for number, line in enumerate(jsonl.splitlines(), 1):
        if not line.strip():
            continue
        try:
            event = json.loads(line)
        except ValueError:
            found.miss("audit line %d is truncated or not JSON" % number)
            return []
        if not isinstance(event, dict) or not _text(event.get("auditID")):
            found.miss("audit line %d has no auditID" % number)
            return []
        events.append(event)
    return events


def _group_requests(events):
    requests = {}
    for event in events:
        request = requests.setdefault(event["auditID"], {"stages": set(), "times": [], "event": event})
        request["stages"].add(event.get("stage"))
        stamp = parse_time_us(event.get("requestReceivedTimestamp")) or parse_time_us(event.get("stageTimestamp"))
        if stamp is not None:
            request["times"].append(stamp)
    return requests


def _classify(event):
    query = parse_qs(urlsplit(str(event.get("requestURI", ""))).query)
    label = (query.get("labelSelector") or [""])[0]
    field = (query.get("fieldSelector") or [""])[0]
    ref = event.get("objectRef") if isinstance(event.get("objectRef"), dict) else {}
    verb = event.get("verb")
    if ref.get("subresource") == "exec":
        return "pods_exec"
    if ref.get("resource") != "pods" or verb not in ("list", "watch"):
        return "B4"
    if label == "gc-session" and not field:
        return "B1"
    if label == "app=gc-agent" and field == "status.phase=Running":
        return "B2"
    if label.startswith("gc-session=") and len(label) > len("gc-session="):
        return "B3"
    return "B4"


def _audit_counts(audit, found):
    counts = {"B1": 0, "B2": 0, "B3": 0, "B4": 0, "pods_exec": 0, "total": 0, "other_identity": 0}
    if not isinstance(audit, dict):
        found.miss("no audit evidence")
        return counts
    if audit.get("returncode") != 0 or not _is_int(audit.get("returncode")):
        found.miss("the audit log was not read (return code %r)" % audit.get("returncode"))
        return counts
    if audit.get("complete") is not True:
        found.miss("the audit log is not marked complete")
    if audit.get("block_kind") not in BLOCK_KINDS:
        found.miss("audit block_kind must be one of %s" % ", ".join(BLOCK_KINDS))
    start, end = parse_time_us(audit.get("start")), parse_time_us(audit.get("end"))
    if start is None or end is None or start >= end:
        found.miss("the audit window is missing or empty")
        return counts
    if not _text(audit.get("user")) or not _text(audit.get("namespace")):
        found.miss("the audit identity (user, namespace) is missing")
        return counts
    if audit.get("user_source") != VERIFIED_USER_SOURCE:
        found.miss("the audit user %r is not verified (source %r, want %s)" % (audit["user"], audit.get("user_source"), VERIFIED_USER_SOURCE))
    events = _audit_events(audit.get("jsonl"), found)
    for request in _group_requests(events).values():
        if not request["times"]:
            found.miss("audit request %s has no timestamp" % request["event"]["auditID"])
            continue
        if not start <= min(request["times"]) < end:
            continue
        event = request["event"]
        if not _request_complete(event, request["stages"]):
            found.miss("audit request %s lacks its completion stage" % event["auditID"])
            continue
        ref = event.get("objectRef") if isinstance(event.get("objectRef"), dict) else {}
        user = event.get("user") if isinstance(event.get("user"), dict) else {}
        if user.get("username") != audit["user"] or ref.get("namespace") != audit["namespace"]:
            counts["other_identity"] += 1
            continue
        kind = _classify(event)
        counts["total"] += 1
        if kind == "pods_exec":
            counts["pods_exec"] += 1
            counts["B4"] += 1
        else:
            counts[kind] += 1
    if counts["other_identity"] and not counts["total"]:
        found.miss("the window holds %d requests by other identities and none by %s: the audit identity is probably wrong"
                   % (counts["other_identity"], audit["user"]))
    if audit.get("block_kind") == "steady" and counts["pods_exec"]:
        found.fail("steady-state block carried %d pods/exec requests" % counts["pods_exec"])
    return counts


def _request_complete(event, stages):
    if stages & {"ResponseComplete", "Panic"}:
        return True
    return event.get("verb") == "watch" and "ResponseStarted" in stages


def _census(census, audit, found):
    """Return (cleanliness, normalized census block); census gaps join found."""
    if not isinstance(census, dict):
        found.miss("no process census")
        return "UNKNOWN", {}
    out = dict(census)
    cadence = census.get("cadence_ms")
    out["resolution_ms"] = cadence if _is_number(cadence) else None
    local = _Findings()
    if census.get("returncode") != 0 or not _is_int(census.get("returncode")):
        local.miss("the census sampler failed (return code %r)" % census.get("returncode"))
    samples = census.get("samples") if isinstance(census.get("samples"), list) else []
    pid, ticks = census.get("controller_pid"), census.get("controller_start_ticks")
    helpers = 0
    if not _is_number(cadence) or cadence <= 0:
        local.miss("census cadence_ms is missing")
    elif len(samples) < 2 or not _is_int(pid) or not _text(ticks):
        local.miss("the census needs two or more samples and a controller identity")
    else:
        helpers = _scan_census(samples, pid, ticks, cadence, audit, local)
    found.missing.extend(local.missing)
    if helpers:
        return "DIRTY", out
    return ("UNKNOWN" if local.missing else "CLEAN"), out


def _scan_census(samples, pid, ticks, cadence, audit, found):
    helpers = 0
    previous = None
    for index, sample in enumerate(samples):
        at = parse_time_us(sample.get("at")) if isinstance(sample, dict) else None
        processes = sample.get("processes") if isinstance(sample, dict) else None
        if at is None or not isinstance(processes, list):
            found.miss("census sample %d is malformed" % index)
            continue
        if previous is not None:
            if at < previous:
                found.miss("census samples are out of order at %d" % index)
            elif (at - previous) >= 2 * cadence * 1000:
                found.miss("census gap of %.0f ms before sample %d (cadence %s ms)" % ((at - previous) / 1000, index, cadence))
        previous = at
        controller = next((p for p in processes if _is_controller(p, pid, ticks)), None)
        if controller is None:
            found.miss("census sample %d lacks the controller (restart or PID reuse)" % index)
            continue
        if not _text(controller.get("exe")):
            found.miss("census sample %d does not record the controller's executable" % index)
            continue
        helpers += sum(1 for p in processes if p is not controller and _same_binary(p, controller["exe"]))
    _check_census_span(samples, audit, found)
    return helpers


def _is_controller(process, pid, ticks):
    return isinstance(process, dict) and process.get("pid") == pid and str(process.get("start_ticks")) == str(ticks)


def _same_binary(process, exe):
    """Report whether a census row is the controller's own binary (a provider-building helper).

    A process of another binary (a shell, sleep) is kept as raw evidence but is
    not a helper. A row whose exe could not be read is matched by argv[0].
    """
    if not isinstance(process, dict):
        return False
    if _text(process.get("exe")):
        return process["exe"] == exe
    argv = process.get("argv")
    return bool(isinstance(argv, list) and argv and isinstance(argv[0], str) and os.path.basename(argv[0]) == os.path.basename(exe))


def _check_census_span(samples, audit, found):
    start = parse_time_us(audit.get("start")) if isinstance(audit, dict) else None
    end = parse_time_us(audit.get("end")) if isinstance(audit, dict) else None
    first = parse_time_us(samples[0].get("at")) if isinstance(samples[0], dict) else None
    last = parse_time_us(samples[-1].get("at")) if isinstance(samples[-1], dict) else None
    if start is None or end is None or first is None or last is None:
        return
    if first > start:
        found.miss("the census starts after the counted window")
    if last < end:
        found.miss("the census ends before the counted window")


def summarize(raw, run):
    """Return the runtime_channel report section for the raw channel evidence."""
    if isinstance(raw, dict) and raw.get("enabled") is not True:
        return {"enabled": False, "state": "disabled", "final_acceptance": FINAL_STATUS}
    out = {"enabled": True, "final_acceptance": FINAL_STATUS, "crypto_signoff": "not_authored_by_harness"}
    if not isinstance(raw, dict):
        out.update(state="incomplete", problems=["the channel record is malformed"])
        return out
    run = run if isinstance(run, dict) else {}
    found = _Findings()
    _check_provenance(raw, run, found)
    _check_listener(raw.get("listener"), found)
    _check_probe(raw.get("probe"), found)
    audit = raw.get("audit")
    counts = _audit_counts(audit, found)
    cleanliness, census = _census(raw.get("census"), audit, found)
    for key in ("run_id", "sha", "image_config", "image_manifest", "image_source", "commands", "listener", "probe"):
        if key in raw:
            out[key] = raw[key]
    out["audit"] = audit if isinstance(audit, dict) else {}
    out["audit_counts"] = counts
    out["census"] = census
    out["cleanliness"] = cleanliness
    out["mhol"] = _mhol(raw.get("mhol"), run.get("sha"))
    out["state"] = found.state()
    out["problems"] = found.problems()
    out["controller_only_verdict"] = "pass" if out["state"] == "pass" and cleanliness == "CLEAN" else (
        "fail" if cleanliness == "DIRTY" or out["state"] == "fail" else "incomplete")
    return out


def _read(directory, name):
    try:
        with open(os.path.join(directory, name), encoding="utf-8") as fh:
            return fh.read()
    except OSError:
        return None


def _read_env(directory, name):
    text = _read(directory, name)
    out = {}
    for line in (text or "").splitlines():
        key, sep, value = line.partition("=")
        if sep:
            out[key] = value
    return out


def _number(text):
    """Return text as an int when it is one, else unchanged (and so invalid)."""
    return int(text) if isinstance(text, str) and re.match(r"^-?\d+$", text) else text


def _read_jsonl(directory, name):
    text = _read(directory, name)
    if text is None:
        return None
    rows = []
    for line in text.splitlines():
        if line.strip():
            try:
                rows.append(json.loads(line))
            except ValueError:
                rows.append("<unreadable: %s>" % line)
    return rows


def _put(target, key, value):
    if value is not None and value != "":
        target[key] = value


def collect(directory, run):
    """Assemble raw channel evidence from the files the harness keeps.

    Returns None when the run kept no channel directory (a record made before
    the switch existed), {"enabled": False} for an OFF run, and otherwise the
    raw record summarize() judges. Missing files stay missing keys, so absent
    evidence is reported as absent and never as zero.
    """
    mode = (_read(directory, "enabled") or "").strip()
    if not mode:
        return None
    if mode != "on":
        return {"enabled": False}
    # The run identity and source commit are what the harness itself saw when it
    # ran; summarize() compares them with the run being reported.
    source = _read_env(directory, "source.env")
    raw = {"enabled": True}
    for key in ("run_id", "sha"):
        _put(raw, key, source.get(key))
    image = _read_env(directory, "image.env")
    for key in ("image_config", "image_manifest", "image_source"):
        _put(raw, key, image.get(key))
    commands = _read_jsonl(directory, "commands.jsonl")
    if commands is not None:
        raw["commands"] = commands
    raw["listener"] = _collect_listener(directory)
    probe = _read_env(directory, "probe.env")
    raw["probe"] = {"authenticated": probe.get("authenticated") == "true",
                    "launch_secret": probe.get("launch_secret") == "true"}
    if "hub_execs" in probe:
        raw["probe"]["hub_execs"] = _number(probe["hub_execs"])
    for key in ("basis", "hub_execs_source"):
        _put(raw["probe"], key, probe.get(key))
    audit = _read_env(directory, "audit.env")
    if audit:
        raw["audit"] = dict(audit, returncode=_number(audit.get("returncode")),
                            complete=audit.get("complete") == "true", jsonl=_read(directory, "audit.jsonl"))
    census = _read_env(directory, "census.env")
    samples = _read_jsonl(directory, "census.jsonl")
    if census:
        raw["census"] = {"cadence_ms": _number(census.get("cadence_ms")), "returncode": _number(census.get("returncode")),
                         "controller_pid": _number(census.get("controller_pid")),
                         "controller_start_ticks": census.get("controller_start_ticks"),
                         "samples": samples or []}
    mhol = _read(directory, "mhol.json")
    try:
        raw["mhol"] = json.loads(mhol) if mhol else {"state": "not_run"}
    except ValueError:
        raw["mhol"] = {"state": "unreadable"}
    return raw


def _collect_listener(directory):
    env = _read_env(directory, "listener.env")
    listener = {key: env[key] for key in ("listen", "endpoint", "risk") if env.get(key)}
    if "owner_pid" in env:
        listener["owner_pid"] = _number(env["owner_pid"])
    if "pod_dial_returncode" in env:
        listener["pod_dial_returncode"] = _number(env["pod_dial_returncode"])
    for phase in ("before", "during", "after"):
        text = _read(directory, "ss.%s" % phase)
        if text is not None:
            listener[phase] = text
        rc = _read(directory, "ss.%s.rc" % phase)
        if rc is not None:
            listener[phase + "_rc"] = _number(rc.strip())
    return listener
