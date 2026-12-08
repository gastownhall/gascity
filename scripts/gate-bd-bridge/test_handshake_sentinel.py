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


def write_records(path, control_proto=1):
    rec = {"pid": 1, "port": PROXY_PORT, "control_port": CONTROL_PORT}
    if control_proto is not None:
        rec["control_proto"] = control_proto
    with open(path, "w") as f:
        f.write(json.dumps({"file": "/c/.beads/dolt/proxy.pid", "seen": 0, "record": rec}) + "\n")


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


if __name__ == "__main__":
    unittest.main()
