#!/usr/bin/env python3
"""Host-side verdict for the pod-to-pod mail check in harness.sh.

usage:
  mail-verdict.py message-id BEAD_JSON
  mail-verdict.py check SENDER READER COUNT_JSON MESSAGE_JSON BEAD_JSON

The inputs are what the host's own gc printed: `gc mail count <reader> --json`,
`gc mail peek <id> --json` and `gc bd show <reader bead> --json`. The reader
closes its bead with "mail <message id> nonce <nonce>"; check passes only when
the reader holds exactly one message, it came from the sender, and that reason
carries its nonce.
"""

import json
import re
import sys

_REASON = re.compile(r"mail (\S+) nonce (\S+)")
_NONCE = re.compile(r"k8s-mail-nonce:([0-9a-f-]{36})")


def _reason(bead) -> "re.Match":
    """Parse the message id and nonce out of the reader bead's close reason."""
    row = bead[0] if isinstance(bead, list) and bead else bead
    if not isinstance(row, dict) or row.get("status") != "closed":
        raise ValueError("reader bead is not closed")
    match = _REASON.fullmatch(str(row.get("close_reason") or "").strip())
    if not match:
        raise ValueError("reader close reason names no message and nonce: %r" % row.get("close_reason"))
    return match


def verdict(count: dict, message: dict, bead, sender: str, reader: str) -> dict:
    """Return the delivered message's id and nonce, or raise ValueError."""
    reason = _reason(bead)
    msg = message.get("message") or {}
    if count.get("total") != 1:
        raise ValueError("%s holds %s messages, want 1 message" % (reader, count.get("total")))
    if msg.get("id") != reason.group(1):
        raise ValueError("reader named message id %s, the host saw %s" % (reason.group(1), msg.get("id")))
    if msg.get("from") != sender:
        raise ValueError("message is from %r, want %r" % (msg.get("from"), sender))
    if msg.get("to") != reader:
        raise ValueError("message is to %r, want %r" % (msg.get("to"), reader))
    nonce = _NONCE.search(str(msg.get("body") or ""))
    if not nonce or nonce.group(1) != reason.group(2):
        raise ValueError("close reason does not carry the message's nonce")
    return {"message_id": msg["id"], "nonce": nonce.group(1)}


def _load(path: str):
    with open(path, encoding="utf-8") as handle:
        return json.load(handle)


def main(argv: list) -> int:
    try:
        if len(argv) == 2 and argv[0] == "message-id":
            print(_reason(_load(argv[1])).group(1))
        elif len(argv) == 6 and argv[0] == "check":
            got = verdict(_load(argv[3]), _load(argv[4]), _load(argv[5]), argv[1], argv[2])
            print("message %s nonce %s" % (got["message_id"], got["nonce"]))
        else:
            print(__doc__, file=sys.stderr)
            return 2
    except (OSError, ValueError) as error:
        print(str(error), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
