"""Self-test for handshake_sentinel.py: synthetic loopback captures.

Run: python3 -m unittest discover -s scripts/gate-bd-bridge -p 'test_*.py'
"""

import json
import os
import struct
import tempfile
import unittest

import handshake_sentinel as hs

PROXY_PORT = 40001
CONTROL_PORT = 40002


def _tcp(sport, dport, flags, payload=b"", seq=1):
    # 20-byte TCP header, data offset 5.
    off_flags = (5 << 12) | flags
    return struct.pack("!HHIIHHHH", sport, dport, seq, 0, off_flags, 65535, 0, 0) + payload


def _ipv4(tcp):
    total = 20 + len(tcp)
    hdr = struct.pack("!BBHHHBBH4s4s", 0x45, 0, total, 0, 0, 64, 6, 0,
                      bytes([127, 0, 0, 1]), bytes([127, 0, 0, 1]))
    return hdr + tcp


def _eth(ip):
    return b"\x00" * 12 + b"\x08\x00" + ip


SYN, ACK, PSH, FIN, RST = 0x02, 0x10, 0x08, 0x01, 0x04


def write_pcap(path, packets):
    """packets: list of (ts, sport, dport, flags, payload[, seq])."""
    with open(path, "wb") as f:
        f.write(struct.pack("<IHHiIII", 0xA1B2C3D4, 2, 4, 0, 0, 192, 1))
        for ts, sport, dport, flags, payload, *seq in packets:
            frame = _eth(_ipv4(_tcp(sport, dport, flags, payload, *seq)))
            sec = int(ts)
            usec = int((ts - sec) * 1e6)
            f.write(struct.pack("<IIII", sec, usec, len(frame), len(frame)))
            f.write(frame)


PIDFILE = "/c/.beads/dolt/proxy.pid"


def proxy(port, control_port, control_proto=1, pid=1):
    rec = {"pid": pid, "port": port, "control_port": control_port}
    if control_proto is not None:
        rec["control_proto"] = control_proto
    return rec


def write_poll(path, *sightings):
    """sightings: (file, record, seconds the poll saw it), as lib.sh's poll
    writes them: one line per file per pass, in time order."""
    lines = sorted((s, i, f, rec) for i, (f, rec, seen) in enumerate(sightings) for s in seen)
    with open(path, "w") as f:
        for s, _, file, rec in lines:
            f.write(json.dumps({"file": file, "seen": s, "record": rec}) + "\n")


def write_records(path, control_proto=1):
    # The proxy lives through the whole capture: the poll sees it every second.
    write_poll(path, (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT, control_proto), range(0, 11)))


MYSQL_GREETING = b"\x4a\x00\x00\x00\x0a8.0.33\x00"
# A data port whose proxy has stopped, and a Dolt sql-server, which greets
# first; neither is a BDPROXY1 data port when the kernel reuses the first.
RETIRED_PORT = 40003
RETIRED_PIDFILE = "/old/.beads/dolt/proxy.pid"
DOLT_PORT = 3307


class SentinelTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.pcap = os.path.join(self.dir, "lo.pcap")
        self.records = os.path.join(self.dir, "records.jsonl")

    def judge(self, packets, control_proto=1):
        write_pcap(self.pcap, packets)
        write_records(self.records, control_proto)
        return hs.judge(self.pcap, self.records)

    def test_bd_client_speaking_bdproxy1_first_is_clean(self):
        rep = self.judge([
            (0.0, 50000, PROXY_PORT, SYN, b""),
            (0.0, PROXY_PORT, 50000, SYN | ACK, b""),
            (0.01, 50000, PROXY_PORT, PSH | ACK, b"BDPROXY1 " + b"a" * 64 + b" " + b"b" * 32 + b"\n"),
            (0.02, PROXY_PORT, 50000, PSH | ACK, b"BDPROXY1 proof\n"),
        ])
        self.assertEqual(rep["foreign"], [])
        self.assertEqual(rep["counts"]["bdproxy1"], 1)

    def test_plain_mysql_client_waiting_for_greeting_is_foreign(self):
        rep = self.judge([
            (0.0, 50001, PROXY_PORT, SYN, b""),
            (0.0, PROXY_PORT, 50001, SYN | ACK, b""),
            (5.0, PROXY_PORT, 50001, FIN | ACK, b""),
        ])
        self.assertEqual(len(rep["foreign"]), 1)
        self.assertEqual(rep["foreign"][0]["class"], "silent_until_server_close")

    def test_non_bdproxy1_first_payload_is_foreign(self):
        rep = self.judge([
            (0.0, 50002, PROXY_PORT, SYN, b""),
            (0.01, 50002, PROXY_PORT, PSH | ACK, b"\x20\x00\x00\x01\x85\xa6"),
        ])
        self.assertEqual(rep["foreign"][0]["class"], "foreign_payload")

    def test_tcp_liveness_probe_is_reported_not_failed(self):
        rep = self.judge([
            (0.0, 50003, PROXY_PORT, SYN, b""),
            (0.0, PROXY_PORT, 50003, SYN | ACK, b""),
            (0.001, 50003, PROXY_PORT, FIN | ACK, b""),
        ])
        self.assertEqual(rep["foreign"], [])
        self.assertEqual(rep["counts"]["tcp_probe"], 1)

    def test_silent_client_that_gives_up_before_the_proxy_is_foreign(self):
        # gc doctor's MySQL probe (proxyendpoint.ProbeSessionTimeout, 2s)
        # waits for a greeting and gives up before bd 1.4's 5s close: the
        # client closes first, but only after sitting silent for seconds.
        rep = self.judge([
            (0.0, 50006, PROXY_PORT, SYN, b""),
            (0.0, PROXY_PORT, 50006, SYN | ACK, b""),
            (2.0, 50006, PROXY_PORT, FIN | ACK, b""),
        ])
        self.assertEqual(len(rep["foreign"]), 1)
        self.assertEqual(rep["foreign"][0]["class"], "silent_until_client_gave_up")
        self.assertEqual(rep["counts"]["tcp_probe"], 0)

    def test_silent_client_threshold_is_configurable(self):
        write_pcap(self.pcap, [
            (0.0, 50007, PROXY_PORT, SYN, b""),
            (0.4, 50007, PROXY_PORT, FIN | ACK, b""),
        ])
        write_records(self.records)
        self.assertEqual(hs.judge(self.pcap, self.records)["foreign"], [])
        rep = hs.judge(self.pcap, self.records, silent_client_secs=0.3)
        self.assertEqual(rep["foreign"][0]["class"], "silent_until_client_gave_up")

    def test_pre_1_4_proxy_without_control_proto_is_not_judged(self):
        rep = self.judge([
            (0.0, 50004, PROXY_PORT, SYN, b""),
            (5.0, PROXY_PORT, 50004, FIN | ACK, b""),
        ], control_proto=None)
        self.assertEqual(rep["foreign"], [])
        self.assertEqual(rep["judged_ports"], [])

    def test_control_port_traffic_is_ignored(self):
        rep = self.judge([
            (0.0, 50005, CONTROL_PORT, SYN, b""),
            (5.0, CONTROL_PORT, 50005, FIN | ACK, b""),
        ])
        self.assertEqual(rep["foreign"], [])

    def test_reused_four_tuple_judges_each_connection(self):
        # A plain MySQL dial the proxy closes, then a valid bd client that the
        # kernel gives the same source port: the valid handshake must not
        # erase the foreign connection before it is judged.
        rep = self.judge([
            (0.0, 50008, PROXY_PORT, SYN, b"", 100),
            (0.0, PROXY_PORT, 50008, SYN | ACK, b""),
            (5.0, PROXY_PORT, 50008, FIN | ACK, b""),
            (5.0, 50008, PROXY_PORT, FIN | ACK, b""),
            (6.0, 50008, PROXY_PORT, SYN, b"", 900),
            (6.0, PROXY_PORT, 50008, SYN | ACK, b""),
            (6.01, 50008, PROXY_PORT, PSH | ACK, b"BDPROXY1 " + b"a" * 64 + b"\n"),
        ])
        self.assertEqual(rep["counts"]["bdproxy1"], 1)
        self.assertEqual(rep["counts"]["silent_until_server_close"], 1)
        self.assertEqual([c["class"] for c in rep["foreign"]], ["silent_until_server_close"])
        self.assertEqual(rep["foreign"][0]["start"], 0.0)

    def test_reused_four_tuple_fails_the_cli_even_with_require_judged(self):
        write_pcap(self.pcap, [
            (0.0, 50009, PROXY_PORT, SYN, b"", 100),
            (5.0, PROXY_PORT, 50009, FIN | ACK, b""),
            (6.0, 50009, PROXY_PORT, SYN, b"", 900),
            (6.01, 50009, PROXY_PORT, PSH | ACK, b"BDPROXY1 x\n"),
        ])
        write_records(self.records)
        out = os.path.join(self.dir, "out.json")
        self.assertEqual(hs.main(["--pcap", self.pcap, "--records", self.records, "--json", out,
                                  "--require-judged"]), 1)

    def test_new_isn_on_a_tuple_whose_close_was_not_captured_is_a_new_connection(self):
        # tcpdump dropped the first connection's close: a SYN with a new ISN
        # still starts a new connection, so the silent one is reported on its
        # own instead of borrowing the later BDPROXY1 handshake.
        rep = self.judge([
            (0.0, 50010, PROXY_PORT, SYN, b"", 100),
            (6.0, 50010, PROXY_PORT, SYN, b"", 900),
            (6.01, 50010, PROXY_PORT, PSH | ACK, b"BDPROXY1 x\n"),
        ])
        self.assertEqual(rep["counts"]["bdproxy1"], 1)
        self.assertEqual(rep["counts"]["open"], 1)

    def test_data_after_a_missed_close_cannot_hide_a_foreign_payload(self):
        rep = self.judge([
            (0.0, 50011, PROXY_PORT, SYN, b"", 100),
            (0.01, 50011, PROXY_PORT, PSH | ACK, b"BDPROXY1 x\n"),
            (6.0, 50011, PROXY_PORT, SYN, b"", 100),
            (6.01, 50011, PROXY_PORT, PSH | ACK, b"\x20\x00\x00\x01\x85\xa6"),
        ])
        self.assertEqual(rep["counts"]["bdproxy1"], 1)
        self.assertEqual([c["class"] for c in rep["foreign"]], ["foreign_payload"])

    def test_retransmitted_syn_is_the_same_connection(self):
        rep = self.judge([
            (0.0, 50012, PROXY_PORT, SYN, b"", 100),
            (1.0, 50012, PROXY_PORT, SYN, b"", 100),
            (1.0, PROXY_PORT, 50012, SYN | ACK, b""),
            (1.01, 50012, PROXY_PORT, PSH | ACK, b"BDPROXY1 x\n"),
        ])
        self.assertEqual(rep["counts"], {"bdproxy1": 1, "foreign_payload": 0, "silent_until_server_close": 0,
                                         "silent_until_client_gave_up": 0, "tcp_probe": 0, "refused": 0,
                                         "open": 0})

    def test_refused_syn_is_reported_not_failed(self):
        # A dial of a judged port nothing listens on any more (its proxy has
        # stopped): the kernel answers the SYN with RST|ACK and no SYN-ACK.
        # No connection was made, so nothing waited for a greeting.
        rep = self.judge([
            (0.0, 50013, PROXY_PORT, SYN, b""),
            (0.0, PROXY_PORT, 50013, RST | ACK, b""),
        ])
        self.assertEqual(rep["foreign"], [])
        self.assertEqual(rep["counts"]["refused"], 1)

    def test_valid_handshake_then_refused_syn_on_the_same_port_passes_the_cli(self):
        write_pcap(self.pcap, [
            (0.0, 50014, PROXY_PORT, SYN, b""),
            (0.0, PROXY_PORT, 50014, SYN | ACK, b""),
            (0.01, 50014, PROXY_PORT, PSH | ACK, b"BDPROXY1 " + b"a" * 64 + b"\n"),
            (0.02, 50014, PROXY_PORT, FIN | ACK, b""),
            (0.02, PROXY_PORT, 50014, FIN | ACK, b""),
            (9.0, 50015, PROXY_PORT, SYN, b""),
            (9.0, PROXY_PORT, 50015, RST | ACK, b""),
        ])
        write_records(self.records)
        out = os.path.join(self.dir, "out.json")
        self.assertEqual(hs.main(["--pcap", self.pcap, "--records", self.records, "--json", out,
                                  "--require-judged"]), 0)
        with open(out) as f:
            counts = json.load(f)["counts"]
        self.assertEqual((counts["bdproxy1"], counts["refused"]), (1, 1))

    def test_server_reset_after_its_syn_ack_is_foreign(self):
        # The proxy accepted the dial, so a silent client was waiting for a
        # greeting however the connection ended.
        rep = self.judge([
            (0.0, 50016, PROXY_PORT, SYN, b""),
            (0.0, PROXY_PORT, 50016, SYN | ACK, b""),
            (5.0, PROXY_PORT, 50016, RST | ACK, b""),
        ])
        self.assertEqual([c["class"] for c in rep["foreign"]], ["silent_until_server_close"])

    def test_server_reset_without_the_clients_syn_is_foreign(self):
        # Without the client's SYN in the capture, a RST does not show that
        # the dial was refused.
        rep = self.judge([
            (5.0, PROXY_PORT, 50017, RST | ACK, b""),
        ])
        self.assertEqual([c["class"] for c in rep["foreign"]], ["silent_until_server_close"])

    def test_main_exit_codes(self):
        write_pcap(self.pcap, [
            (0.0, 50001, PROXY_PORT, SYN, b""),
            (5.0, PROXY_PORT, 50001, FIN | ACK, b""),
        ])
        write_records(self.records)
        out = os.path.join(self.dir, "out.json")
        self.assertEqual(hs.main(["--pcap", self.pcap, "--records", self.records, "--json", out]), 1)
        write_pcap(self.pcap, [])
        self.assertEqual(hs.main(["--pcap", self.pcap, "--records", self.records, "--json", out]), 0)

    def test_require_judged_fails_a_blind_sentinel(self):
        write_pcap(self.pcap, [])
        with open(self.records, "w"):
            pass
        out = os.path.join(self.dir, "out.json")
        self.assertEqual(hs.main(["--pcap", self.pcap, "--records", self.records, "--json", out]), 0)
        self.assertEqual(hs.main(["--pcap", self.pcap, "--records", self.records, "--json", out,
                                  "--require-judged"]), 3)

    def test_record_without_a_poll_time_is_bad_input(self):
        write_pcap(self.pcap, [])
        with open(self.records, "w") as f:
            f.write(json.dumps({"file": PIDFILE, "record": proxy(PROXY_PORT, CONTROL_PORT)}) + "\n")
        out = os.path.join(self.dir, "out.json")
        self.assertEqual(hs.main(["--pcap", self.pcap, "--records", self.records, "--json", out]), 2)


class PortLifetimeTest(unittest.TestCase):
    """A port holds the role a proxy.pid record gave it only while the poll
    saw that record: the kernel hands a freed port to the next proxy."""

    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.pcap = os.path.join(self.dir, "lo.pcap")
        self.records = os.path.join(self.dir, "records.jsonl")

    def judge(self, packets, *sightings):
        write_pcap(self.pcap, packets)
        write_poll(self.records, *sightings)
        return hs.judge(self.pcap, self.records)

    def main(self, packets, *sightings):
        write_pcap(self.pcap, packets)
        write_poll(self.records, *sightings)
        return hs.main(["--pcap", self.pcap, "--records", self.records,
                        "--json", os.path.join(self.dir, "out.json"), "--require-judged"])

    def test_bd13_greeting_on_a_port_a_later_bdproxy1_proxy_reuses_is_not_judged(self):
        # A bd 1.3 proxy (no control_proto) greets its MySQL clients; after
        # the upgrade a bd 1.4 proxy draws the same data port. Only the
        # handshake made while the bd 1.4 record held the port is judged.
        packets = [
            (1.0, 50020, PROXY_PORT, SYN, b""),
            (1.0, PROXY_PORT, 50020, SYN | ACK, b""),
            (1.01, PROXY_PORT, 50020, PSH | ACK, MYSQL_GREETING),
            (8.5, 50021, PROXY_PORT, SYN, b""),
            (8.5, PROXY_PORT, 50021, SYN | ACK, b""),
            (8.51, PROXY_PORT, 50021, PSH | ACK, MYSQL_GREETING),
            (11.5, 50022, PROXY_PORT, SYN, b""),
            (11.5, PROXY_PORT, 50022, SYN | ACK, b""),
            (11.51, 50022, PROXY_PORT, PSH | ACK, b"BDPROXY1 " + b"a" * 64 + b"\n"),
        ]
        sightings = ((PIDFILE, proxy(PROXY_PORT, CONTROL_PORT, None, pid=1), range(0, 10)),
                     (PIDFILE, proxy(PROXY_PORT, 40003, pid=2), range(10, 21)))
        rep = self.judge(packets, *sightings)
        self.assertEqual(rep["foreign"], [])
        self.assertEqual(rep["counts"]["bdproxy1"], 1)
        self.assertEqual(rep["not_judged"], 2)
        self.assertEqual(self.main(packets, *sightings), 0)

    def test_silent_dial_of_a_data_port_later_reused_as_a_control_port_fails(self):
        # The plain-MySQL dial hit a BDPROXY1 data port; that a later proxy
        # took the port for its control listener does not excuse it, and that
        # proxy's own control traffic on the port is not judged.
        packets = [
            (1.0, 50030, PROXY_PORT, SYN, b""),
            (1.0, PROXY_PORT, 50030, SYN | ACK, b""),
            (6.0, PROXY_PORT, 50030, FIN | ACK, b""),
            (11.5, 50031, 40003, SYN, b""),
            (11.5, 40003, 50031, SYN | ACK, b""),
            (11.51, 50031, 40003, PSH | ACK, b"BDPROXY1 " + b"a" * 64 + b"\n"),
            (12.0, 50032, PROXY_PORT, SYN, b""),
            (12.0, PROXY_PORT, 50032, SYN | ACK, b""),
            (12.01, 50032, PROXY_PORT, PSH | ACK, b"IDENT mac\n"),
        ]
        sightings = ((PIDFILE, proxy(PROXY_PORT, CONTROL_PORT, pid=1), range(0, 7)),
                     (PIDFILE, proxy(40003, PROXY_PORT, pid=2), range(10, 21)))
        rep = self.judge(packets, *sightings)
        self.assertEqual([(c["class"], c["port"], c["start"]) for c in rep["foreign"]],
                         [("silent_until_server_close", PROXY_PORT, 1.0)])
        self.assertEqual(rep["counts"]["bdproxy1"], 1)
        self.assertEqual(rep["not_judged"], 1)
        self.assertEqual(self.main(packets, *sightings), 1)

    def test_dial_between_a_data_record_and_the_ports_next_role_is_judged(self):
        # No poll saw either record around the dial: the port may still have
        # been the BDPROXY1 data port, so the dial is judged (fail closed).
        rep = self.judge([
            (6.5, 50040, PROXY_PORT, SYN, b""),
            (6.51, 50040, PROXY_PORT, PSH | ACK, b"\x20\x00\x00\x01\x85\xa6"),
        ], (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT, pid=1), range(0, 5)),
            (PIDFILE, proxy(40005, PROXY_PORT, pid=2), range(9, 16)))
        self.assertEqual([c["class"] for c in rep["foreign"]], ["foreign_payload"])

    def test_stale_record_does_not_outrank_the_proxy_that_bound_the_port_after_it(self):
        # A killed proxy leaves its proxy.pid behind, so the poll keeps
        # seeing it; the record first seen later holds the port.
        rep = self.judge([
            (15.0, 50050, PROXY_PORT, SYN, b""),
            (15.0, PROXY_PORT, 50050, SYN | ACK, b""),
            (15.01, 50050, PROXY_PORT, PSH | ACK, b"IDENT mac\n"),
        ], ("/a/.beads/dolt/proxy.pid", proxy(PROXY_PORT, CONTROL_PORT, pid=1), range(0, 21)),
            ("/b/.beads/dolt/proxy.pid", proxy(40005, PROXY_PORT, pid=2), range(10, 21)))
        self.assertEqual(rep["foreign"], [])
        self.assertEqual(rep["not_judged"], 1)

    def test_dial_long_after_the_proxy_record_is_gone_is_not_judged(self):
        # The proxy stopped and removed its proxy.pid; whatever listens on
        # the port later is no BDPROXY1 proxy.
        rep = self.judge([
            (1.0, 50060, PROXY_PORT, SYN, b""),
            (1.01, 50060, PROXY_PORT, PSH | ACK, b"BDPROXY1 x\n"),
            (30.0, 50061, PROXY_PORT, SYN, b""),
            (30.0, PROXY_PORT, 50061, SYN | ACK, b""),
            (30.01, PROXY_PORT, 50061, PSH | ACK, MYSQL_GREETING),
        ], (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT), range(0, 6)))
        self.assertEqual(rep["foreign"], [])
        self.assertEqual((rep["counts"]["bdproxy1"], rep["not_judged"]), (1, 1))

    def test_dial_just_before_the_poll_first_saw_the_proxy_is_judged(self):
        # bd dials its new proxy as soon as it is up, before the next poll.
        rep = self.judge([
            (9.2, 50070, PROXY_PORT, SYN, b""),
            (9.2, PROXY_PORT, 50070, SYN | ACK, b""),
            (14.2, PROXY_PORT, 50070, FIN | ACK, b""),
        ], (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT), range(10, 21)))
        self.assertEqual([c["class"] for c in rep["foreign"]], ["silent_until_server_close"])

    # The kernel also hands a retired proxy's data port to a later client as
    # its source port. The connection's SYN says which side is the client, so
    # the server's packets to that port never read as a phantom client's.

    def test_plain_mysql_dial_from_a_retired_data_port_still_fails_the_cli(self):
        # The retired proxy was last seen long before the dial: the server's
        # SYN-ACK and FIN, sent to the retired port, must not file the
        # plain-MySQL dial as open and leave only a valid handshake judged.
        packets = [
            (12.0, 50000, PROXY_PORT, SYN, b""),
            (12.0, PROXY_PORT, 50000, SYN | ACK, b""),
            (12.01, 50000, PROXY_PORT, PSH | ACK, b"BDPROXY1 token nonce\n"),
            (14.0, RETIRED_PORT, PROXY_PORT, SYN, b""),
            (14.0, PROXY_PORT, RETIRED_PORT, SYN | ACK, b""),
            (19.0, PROXY_PORT, RETIRED_PORT, FIN | ACK, b""),
        ]
        sightings = ((RETIRED_PIDFILE, proxy(RETIRED_PORT, 40004), range(0, 4)),
                     (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT), range(10, 25)))
        rep = self.judge(packets, *sightings)
        self.assertEqual([(c["class"], c["port"], c["client_port"]) for c in rep["foreign"]],
                         [("silent_until_server_close", PROXY_PORT, RETIRED_PORT)])
        self.assertEqual((rep["counts"]["bdproxy1"], rep["counts"]["open"], rep["not_judged"]), (1, 0, 0))
        self.assertEqual(self.main(packets, *sightings), 1)

    def test_valid_session_from_a_just_retired_data_port_passes(self):
        # Within the poll slack of the retired record, the server's bytes to
        # the retired port must not be judged as a client's first payload.
        packets = [
            (12.0, RETIRED_PORT, PROXY_PORT, SYN, b""),
            (12.0, PROXY_PORT, RETIRED_PORT, SYN | ACK, b""),
            (12.01, RETIRED_PORT, PROXY_PORT, PSH | ACK, b"BDPROXY1 " + b"a" * 64 + b"\n"),
            (12.02, PROXY_PORT, RETIRED_PORT, PSH | ACK, MYSQL_GREETING),
            (13.0, RETIRED_PORT, PROXY_PORT, FIN | ACK, b""),
            (13.0, PROXY_PORT, RETIRED_PORT, FIN | ACK, b""),
        ]
        sightings = ((RETIRED_PIDFILE, proxy(RETIRED_PORT, 40004), range(0, 11)),
                     (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT), range(5, 25)))
        rep = self.judge(packets, *sightings)
        self.assertEqual(rep["foreign"], [])
        self.assertEqual((rep["counts"]["bdproxy1"], rep["not_judged"]), (1, 0))
        self.assertEqual(self.main(packets, *sightings), 0)

    def test_greeting_server_dialed_from_a_just_retired_data_port_is_not_judged(self):
        # A proxy dials its Dolt sql-server, which greets first, from a
        # just-retired data port: no connection to a judged port was made.
        packets = [
            (12.0, 50000, PROXY_PORT, SYN, b""),
            (12.0, PROXY_PORT, 50000, SYN | ACK, b""),
            (12.01, 50000, PROXY_PORT, PSH | ACK, b"BDPROXY1 " + b"a" * 64 + b"\n"),
            (12.5, RETIRED_PORT, DOLT_PORT, SYN, b""),
            (12.5, DOLT_PORT, RETIRED_PORT, SYN | ACK, b""),
            (12.51, DOLT_PORT, RETIRED_PORT, PSH | ACK, MYSQL_GREETING),
            (13.0, RETIRED_PORT, DOLT_PORT, FIN | ACK, b""),
        ]
        sightings = ((RETIRED_PIDFILE, proxy(RETIRED_PORT, 40004), range(0, 11)),
                     (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT), range(5, 25)))
        rep = self.judge(packets, *sightings)
        self.assertEqual(rep["foreign"], [])
        self.assertEqual((rep["counts"]["bdproxy1"], rep["not_judged"]), (1, 0))
        self.assertEqual(self.main(packets, *sightings), 0)

    def test_judged_port_without_its_syn_is_still_the_server(self):
        # A capture that starts mid-connection has only the judged port to
        # say which side is the server.
        rep = self.judge([
            (12.0, PROXY_PORT, 50080, PSH | ACK, MYSQL_GREETING),
        ], (PIDFILE, proxy(PROXY_PORT, CONTROL_PORT), range(10, 25)))
        self.assertEqual([(c["class"], c["port"], c["client_port"]) for c in rep["foreign"]],
                         [("foreign_payload", PROXY_PORT, 50080)])


if __name__ == "__main__":
    unittest.main()
