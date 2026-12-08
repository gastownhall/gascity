#!/usr/bin/env python3
"""Judge a loopback capture for plain-MySQL dials of a BDPROXY1 data port.

bd 1.4's proxy data port speaks BDPROXY1: the CLIENT sends
"BDPROXY1 <token> <nonce>\\n" first and the proxy never sends a greeting
(beads internal/storage/dbproxy/proxy/data_auth.go). A plain MySQL client
waits for a greeting that never comes until the proxy closes it after 5s.

Inputs:
  --pcap     a classic pcap of loopback TCP (tcpdump -i lo -w)
  --records  JSON lines {"file":..,"seen":..,"record":<proxy.pid JSON>} from
             the cell's proxy.pid poll
Only data ports whose proxy.pid carries control_proto >= 1 (the post-upgrade
marker; there is no data_auth_required field) are judged; a bd 1.3 proxy
speaks plain MySQL legitimately.

Each TCP connection to a judged port is classified:
  bdproxy1                  first client payload starts with "BDPROXY1 "
  foreign_payload           first client payload is anything else      FAIL
  silent_until_server_close no client payload and the server closed    FAIL
                            first (a MySQL client waiting for a greeting)
  silent_until_client_gave_up no client payload, the client closed     FAIL
                            first but only after --silent-client-secs
                            (default 1s) of silence: a MySQL client
                            whose own budget is shorter than the
                            proxy's 5s, e.g. gc doctor's 2s probe
                            (proxyendpoint.ProbeSessionTimeout)
  tcp_probe                 no client payload, the client closed first
                            within --silent-client-secs (a bare
                            liveness dial)                             reported
  open                      capture ended mid-connection               reported
Exit 1 when any connection is foreign, 3 with --require-judged when no
BDPROXY1 handshake was seen at all, 0 otherwise, 2 on bad input.
"""

import argparse
import json
import struct
import sys

MAGIC = b"BDPROXY1 "
# A bare liveness dial (gc's ProbeDialTimeout is 500ms) connects and closes at
# once; a client still silent after this long was waiting for a greeting.
SILENT_CLIENT_SECS = 1.0
FOREIGN = ("foreign_payload", "silent_until_server_close", "silent_until_client_gave_up")
FIN, SYN, RST = 0x01, 0x02, 0x04


def judged_ports(records_path):
    data, control = set(), set()
    with open(records_path) as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            try:
                rec = json.loads(line).get("record") or {}
            except ValueError:
                continue
            if not isinstance(rec, dict):
                continue
            if rec.get("control_port"):
                control.add(int(rec["control_port"]))
            try:
                proto = int(rec.get("control_proto") or 0)
            except (TypeError, ValueError):
                proto = 0
            if proto >= 1 and rec.get("port"):
                data.add(int(rec["port"]))
    return data - control


def packets(pcap_path):
    """Yields (ts, src, sport, dst, dport, flags, payload)."""
    with open(pcap_path, "rb") as f:
        hdr = f.read(24)
        if len(hdr) < 24:
            return
        magic = struct.unpack("<I", hdr[:4])[0]
        if magic in (0xA1B2C3D4, 0xA1B23C4D):
            endian = "<"
        elif magic in (0xD4C3B2A1, 0x4D3CB2A1):
            endian = ">"
        else:
            raise ValueError("not a classic pcap (pcapng is not supported)")
        nano = magic in (0xA1B23C4D, 0x4D3CB2A1)
        linktype = struct.unpack(endian + "I", hdr[20:24])[0]
        while True:
            rh = f.read(16)
            if len(rh) < 16:
                return
            sec, frac, incl, _ = struct.unpack(endian + "IIII", rh)
            frame = f.read(incl)
            ts = sec + frac / (1e9 if nano else 1e6)
            pkt = _decode(linktype, frame)
            if pkt:
                yield (ts,) + pkt


def _decode(linktype, frame):
    if linktype == 1:  # Ethernet (Linux lo)
        off, etype = 14, frame[12:14]
    elif linktype == 113:  # Linux cooked v1
        off, etype = 16, frame[14:16]
    elif linktype == 276:  # Linux cooked v2
        off, etype = 20, frame[0:2]
    elif linktype == 0:  # BSD null
        fam = struct.unpack("<I", frame[:4])[0]
        off, etype = 4, (b"\x08\x00" if fam == 2 else b"\x86\xdd")
    elif linktype in (101, 12):  # raw IP
        off = 0
        etype = b"\x08\x00" if frame[:1] and frame[0] >> 4 == 4 else b"\x86\xdd"
    else:
        return None
    ip = frame[off:]
    if etype == b"\x08\x00" and len(ip) >= 20:
        ihl = (ip[0] & 0x0F) * 4
        if ip[9] != 6:
            return None
        total = struct.unpack("!H", ip[2:4])[0]
        src, dst = ip[12:16], ip[16:20]
        tcp = ip[ihl:total] if total else ip[ihl:]
    elif etype == b"\x86\xdd" and len(ip) >= 40:
        if ip[6] != 6:
            return None
        plen = struct.unpack("!H", ip[4:6])[0]
        src, dst = ip[8:24], ip[24:40]
        tcp = ip[40:40 + plen]
    else:
        return None
    if len(tcp) < 20:
        return None
    sport, dport = struct.unpack("!HH", tcp[:4])
    doff = (tcp[12] >> 4) * 4
    flags = tcp[13]
    return (src.hex(), sport, dst.hex(), dport, flags, tcp[doff:])


def judge(pcap_path, records_path, silent_client_secs=SILENT_CLIENT_SECS):
    ports = judged_ports(records_path)
    conns = {}
    for ts, src, sport, dst, dport, flags, payload in packets(pcap_path):
        if dport in ports:
            key, from_client = (src, sport, dst, dport), True
        elif sport in ports:
            key, from_client = (dst, dport, src, sport), False
        else:
            continue
        c = conns.get(key)
        if c is None or (from_client and flags & SYN and not flags & 0x10 and c.get("closed")):
            c = conns[key] = {"port": key[3], "client_port": key[1], "start": ts,
                              "first_payload": None, "closer": None, "closed": False}
        if payload and c["first_payload"] is None:
            c["first_payload"] = ("client" if from_client else "server", payload[:16])
        if flags & (FIN | RST) and c["closer"] is None:
            c["closer"] = "client" if from_client else "server"
            c["closed"] = True
            c["end"] = ts

    counts = {"bdproxy1": 0, "foreign_payload": 0, "silent_until_server_close": 0,
              "silent_until_client_gave_up": 0, "tcp_probe": 0, "open": 0}
    foreign = []
    for c in conns.values():
        fp = c["first_payload"]
        if fp and fp[0] == "client":
            cls = "bdproxy1" if fp[1].startswith(MAGIC) else "foreign_payload"
        elif fp and fp[0] == "server":
            # The proxy never speaks first to a BDPROXY1 client.
            cls = "foreign_payload"
        elif c["closer"] == "server":
            cls = "silent_until_server_close"
        elif c["closer"] == "client":
            silent = c.get("end", c["start"]) - c["start"]
            cls = "silent_until_client_gave_up" if silent >= silent_client_secs else "tcp_probe"
        else:
            cls = "open"
        counts[cls] += 1
        if cls in FOREIGN:
            foreign.append({"class": cls, "port": c["port"], "client_port": c["client_port"],
                            "start": c["start"], "duration": round(c.get("end", c["start"]) - c["start"], 3),
                            "first_bytes": fp[1].hex() if fp else ""})
    return {"judged_ports": sorted(ports), "counts": counts, "foreign": foreign}


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--pcap", required=True)
    ap.add_argument("--records", required=True)
    ap.add_argument("--json")
    ap.add_argument("--require-judged", action="store_true",
                    help="exit 3 when no BDPROXY1 connection was seen (a blind sentinel)")
    ap.add_argument("--silent-client-secs", type=float, default=SILENT_CLIENT_SECS,
                    help="a silent client that closes after this long is foreign, not a TCP probe")
    args = ap.parse_args(argv)
    try:
        report = judge(args.pcap, args.records, args.silent_client_secs)
    except (OSError, ValueError) as e:
        print(f"sentinel: {e}", file=sys.stderr)
        return 2
    if args.json:
        with open(args.json, "w") as f:
            json.dump(report, f, indent=2)
    print(f"judged BDPROXY1 data ports: {report['judged_ports'] or 'none (no control_proto>=1 proxy seen)'}")
    print("connections: " + ", ".join(f"{k}={v}" for k, v in report["counts"].items()))
    for c in report["foreign"]:
        print(f"FOREIGN {c['class']} port={c['port']} from={c['client_port']} "
              f"lasted={c['duration']}s first_bytes={c['first_bytes'] or '-'}")
    if report["foreign"]:
        return 1
    if args.require_judged and not report["counts"]["bdproxy1"]:
        print("BLIND: no BDPROXY1 handshake observed; the sentinel proved nothing")
        return 3
    return 0


if __name__ == "__main__":
    sys.exit(main())
