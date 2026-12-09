#!/usr/bin/env python3
"""Judge a loopback capture for plain-MySQL dials of a BDPROXY1 data port.

bd 1.4's proxy data port speaks BDPROXY1: the CLIENT sends
"BDPROXY1 <token> <nonce>\\n" first and the proxy never sends a greeting
(beads internal/storage/dbproxy/proxy/data_auth.go). A plain MySQL client
waits for a greeting that never comes until the proxy closes it after 5s.

Inputs:
  --pcap     a classic pcap of loopback TCP (tcpdump -i lo -w)
  --records  JSON lines {"file":..,"seen":..,"record":<proxy.pid JSON>} from
             the cell's proxy.pid poll, which reads every proxy.pid about
             once a second; seen is the poll's time in whole epoch seconds
Only data ports whose proxy.pid carries control_proto >= 1 (the post-upgrade
marker; there is no data_auth_required field) are judged; a bd 1.3 proxy
speaks plain MySQL legitimately.

A port has a role only while a record gives it one. A proxy publishes
proxy.pid after it binds its ports and removes it before it closes them, and
the kernel can hand a freed port to a later proxy in another role, so one
capture can hold a port as a bd 1.3 data port, a BDPROXY1 data port and a
control port in turn. Each connection is judged against the record live at
its first packet:
  - a record the poll saw both before and after that packet held the port
    then; of two such records (the proxy.pid a killed proxy left behind and
    the one of the proxy that bound the port after it), the one first seen
    later holds it;
  - otherwise, near a hand-over, the connection is judged when any record the
    poll saw within --poll-slack-secs (default 5s) of it made the port a
    BDPROXY1 data port: fail closed;
  - a connection no record covers is counted as not_judged.
A file whose record changes starts a new record, so a restarted proxy never
inherits its predecessor's ports.

A connection's client is the side that sent its SYN, whatever its ports: the
kernel hands a retired proxy's data port to a later client as its source
port, so a port this capture ever saw as a BDPROXY1 data port can sit on
either side of a connection. Every packet belongs to the connection between
its two endpoints in either direction; only a connection whose SYN the
capture lacks is oriented by the judged port it uses.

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
  refused                   the server reset the client's SYN with no
                            SYN-ACK: nothing listened on the port, so
                            no connection was made                     reported
  open                      no close was captured                      reported
A four-tuple can carry more than one connection: a client SYN starts a new
one when the last one closed or carried data, or when its ISN is new (a
retransmitted SYN repeats its ISN). Each connection is judged on its own, so
a valid handshake never hides an earlier foreign one on the same ports.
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
# How far from the polls that saw a record its proxy may still hold its ports:
# the poll sleeps 1s between passes, each pass runs a find and a few processes
# per file, and a loaded runner stretches both.
POLL_SLACK_SECS = 5.0
CLASSES = ("bdproxy1", "foreign_payload", "silent_until_server_close",
           "silent_until_client_gave_up", "tcp_probe", "refused", "open")
FOREIGN = ("foreign_payload", "silent_until_server_close", "silent_until_client_gave_up")
FIN, SYN, RST, ACK = 0x01, 0x02, 0x04, 0x10


class Claim:
    """One proxy.pid record, from the first to the last poll that saw it."""

    def __init__(self, record, seen):
        self.data_port = int(record.get("port") or 0)
        self.control_port = int(record.get("control_port") or 0)
        try:
            proto = int(record.get("control_proto") or 0)
        except (TypeError, ValueError):
            proto = 0
        self.bdproxy1 = proto >= 1
        self.first = self.last = seen

    def names(self, port):
        return port in (self.data_port, self.control_port)

    def judges(self, port):
        """Whether this record makes port a BDPROXY1 data port."""
        return self.bdproxy1 and port == self.data_port

    def held(self, ts):
        """Whether the poll saw this record both before and after ts. A poll
        stamped s read the file at some instant of [s, s + 1)."""
        return self.first + 1 <= ts <= self.last

    def near(self, ts, slack):
        return self.first - slack <= ts < self.last + 1 + slack


def load_claims(records_path):
    """Every proxy.pid record in poll order. A line that is not JSON (an
    empty proxy.pid, a poll killed mid-line) is skipped; a record without a
    poll time is bad input."""
    claims, current = [], {}  # current: file -> (record text, its Claim)
    with open(records_path) as f:
        for n, line in enumerate(f, 1):
            line = line.strip()
            if not line:
                continue
            try:
                obs = json.loads(line)
            except ValueError:
                continue
            rec = obs.get("record") if isinstance(obs, dict) else None
            if not isinstance(rec, dict):
                continue
            try:
                seen = float(obs["seen"])
            except (KeyError, TypeError, ValueError):
                raise ValueError(f"{records_path}:{n}: no poll time (seen) in {line[:120]}") from None
            text = json.dumps(rec, sort_keys=True)
            prev = current.get(obs.get("file"))
            if prev is not None and prev[0] == text:
                prev[1].first, prev[1].last = min(prev[1].first, seen), max(prev[1].last, seen)
                continue
            claim = Claim(rec, seen)
            claims.append(claim)
            current[obs.get("file")] = (text, claim)
    return claims


def bdproxy1_data_port_at(claims, port, ts, slack):
    """Whether port was a BDPROXY1 data port at ts, the first packet of a
    connection to it (the rules are in the module docstring)."""
    near = [c for c in claims if c.names(port) and c.near(ts, slack)]
    held = [c for c in near if c.held(ts)]
    if held:
        latest = max(c.first for c in held)
        near = [c for c in held if c.first == latest]
    return any(c.judges(port) for c in near)


def packets(pcap_path):
    """Yields (ts, src, sport, dst, dport, flags, seq, payload)."""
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
    sport, dport, seq = struct.unpack("!HHI", tcp[:8])
    doff = (tcp[12] >> 4) * 4
    flags = tcp[13]
    return (src.hex(), sport, dst.hex(), dport, flags, seq, tcp[doff:])


class Conn:
    """One TCP connection, from its first packet on. client and server are
    (address, port) endpoints."""

    def __init__(self, client, server, start, isn):
        self.client, self.start, self.isn = client, start, isn
        self.port, self.client_port = server[1], client[1]
        self.first_payload = None  # (sender, first bytes)
        self.accepted = False  # the server answered with a SYN-ACK
        self.closer = None
        self.reset = False  # the first close was a RST
        self.end = start

    def reopened_by(self, seq):
        """Whether a client SYN with this sequence number starts a new
        connection on the same four-tuple."""
        return self.closer is not None or self.first_payload is not None or seq != self.isn

    def observe(self, ts, from_client, flags, payload):
        sender = "client" if from_client else "server"
        if not from_client and flags & SYN and flags & ACK:
            self.accepted = True
        if payload and self.first_payload is None:
            self.first_payload = (sender, payload[:16])
        if flags & (FIN | RST) and self.closer is None:
            self.closer, self.end, self.reset = sender, ts, bool(flags & RST)

    def classify(self, silent_client_secs):
        if self.first_payload:
            # The proxy never speaks first to a BDPROXY1 client.
            sender, first = self.first_payload
            return "bdproxy1" if sender == "client" and first.startswith(MAGIC) else "foreign_payload"
        if self.closer == "server":
            # The kernel resets a SYN to a port nothing listens on, with no
            # SYN-ACK: no connection was made, so nothing waited for a
            # greeting. Without the client's SYN in the capture, a RST does
            # not show that the dial was refused.
            refused = self.isn is not None and self.reset and not self.accepted
            return "refused" if refused else "silent_until_server_close"
        if self.closer == "client":
            gave_up = self.end - self.start >= silent_client_secs
            return "silent_until_client_gave_up" if gave_up else "tcp_probe"
        return "open"

    def report(self, cls):
        return {"class": cls, "port": self.port, "client_port": self.client_port,
                "start": self.start, "duration": round(self.end - self.start, 3),
                "first_bytes": self.first_payload[1].hex() if self.first_payload else ""}


def connections(pcap_path, ports):
    """Every connection to a judged port, in capture order. Every connection
    is tracked, judged port or not, so its own packets keep the direction its
    SYN gave them (the module docstring)."""
    conns, live = [], {}  # live: a connection's two endpoints, either order -> Conn
    for ts, src, sport, dst, dport, flags, seq, payload in packets(pcap_path):
        sender, receiver = (src, sport), (dst, dport)
        pair = frozenset((sender, receiver))
        c = live.get(pair)
        if flags & SYN and not flags & ACK:
            # A client's SYN opens a connection; the server's SYN-ACK carries ACK.
            if c is None or c.client != sender or c.reopened_by(seq):
                c = live[pair] = Conn(sender, receiver, ts, seq)
                if dport in ports:
                    conns.append(c)
        elif c is None:
            # The capture lacks this connection's SYN: the judged port is the server.
            if dport in ports:
                c = Conn(sender, receiver, ts, None)
            elif sport in ports:
                c = Conn(receiver, sender, ts, None)
            else:
                continue
            live[pair] = c
            conns.append(c)
        c.observe(ts, sender == c.client, flags, payload)
    return conns


def judge(pcap_path, records_path, silent_client_secs=SILENT_CLIENT_SECS,
          poll_slack_secs=POLL_SLACK_SECS):
    claims = load_claims(records_path)
    ports = {c.data_port for c in claims if c.bdproxy1 and c.data_port}
    counts = dict.fromkeys(CLASSES, 0)
    foreign, not_judged = [], 0
    for c in connections(pcap_path, ports):
        if not bdproxy1_data_port_at(claims, c.port, c.start, poll_slack_secs):
            not_judged += 1
            continue
        cls = c.classify(silent_client_secs)
        counts[cls] += 1
        if cls in FOREIGN:
            foreign.append(c.report(cls))
    return {"judged_ports": sorted(ports), "counts": counts, "not_judged": not_judged,
            "foreign": foreign}


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--pcap", required=True)
    ap.add_argument("--records", required=True)
    ap.add_argument("--json")
    ap.add_argument("--require-judged", action="store_true",
                    help="exit 3 when no BDPROXY1 connection was seen (a blind sentinel)")
    ap.add_argument("--silent-client-secs", type=float, default=SILENT_CLIENT_SECS,
                    help="a silent client that closes after this long is foreign, not a TCP probe")
    ap.add_argument("--poll-slack-secs", type=float, default=POLL_SLACK_SECS,
                    help="how far from the polls that saw a proxy.pid record its proxy may hold its ports")
    args = ap.parse_args(argv)
    try:
        report = judge(args.pcap, args.records, args.silent_client_secs, args.poll_slack_secs)
    except (OSError, ValueError) as e:
        print(f"sentinel: {e}", file=sys.stderr)
        return 2
    if args.json:
        with open(args.json, "w") as f:
            json.dump(report, f, indent=2)
    print(f"judged BDPROXY1 data ports: {report['judged_ports'] or 'none (no control_proto>=1 proxy seen)'}")
    print("connections: " + ", ".join(f"{k}={v}" for k, v in report["counts"].items()))
    if report["not_judged"]:
        print(f"not judged (no BDPROXY1 record held the port then): {report['not_judged']}")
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
