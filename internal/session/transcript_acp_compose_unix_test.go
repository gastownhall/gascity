//go:build unix

package session

// composeFakeACPAgent is a minimal ACP agent: it answers the handshake and
// replies to each prompt with two message chunks and an end_turn response. The
// provider runs it under `sh -c`; the Windows twin, which has no POSIX shell,
// is transcript_acp_compose_windows_test.go.
const composeFakeACPAgent = `exec python3 -u -c '
import sys, json
def send(msg):
    print(json.dumps(msg), flush=True)
for line in sys.stdin:
    try:
        msg = json.loads(line)
    except Exception:
        continue
    method, mid = msg.get("method", ""), msg.get("id")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif method == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "compose-1"}})
    elif method == "session/prompt":
        text = "".join(b.get("text", "") for b in msg["params"]["prompt"])
        for part in ("echo: ", text):
            send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "compose-1",
                  "update": {"sessionUpdate": "agent_message_chunk", "messageId": "m-" + str(mid), "content": {"type": "text", "text": part}}}})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
'`
