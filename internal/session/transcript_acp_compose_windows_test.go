//go:build windows

package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime"
)

// composeAgentEnv, set in the environment of the process the ACP provider
// starts, turns that process (this test binary) into the compose fake agent.
const composeAgentEnv = "GC_SESSION_COMPOSE_ACP_AGENT"

// composeFakeACPAgent is the Windows twin of the unix compose agent: the same
// ACP conversation, served by this test binary instead of an inline python3
// script, because the provider runs the command under PowerShell and a
// Windows host need not have python3 or any POSIX shell. The PowerShell
// command sets composeAgentEnv and starts the test binary, whose init hook
// (below) answers the handshake and each prompt, then exits.
var composeFakeACPAgent = composeFakeACPAgentCommand()

func composeFakeACPAgentCommand() string {
	exe, err := os.Executable()
	if err != nil {
		return "throw 'cannot locate the test binary to serve as the compose ACP agent'"
	}
	return fmt.Sprintf("$env:%s = '1'; & %s", composeAgentEnv, runtime.ShellQuote(exe))
}

func init() {
	if os.Getenv(composeAgentEnv) == "" {
		return
	}
	serveComposeFakeACPAgent(os.Stdin, os.Stdout)
	os.Exit(0)
}

// serveComposeFakeACPAgent answers the ACP handshake and replies to each
// prompt with two message chunks ("echo: " and the prompt text) and an
// end_turn response, until in closes.
func serveComposeFakeACPAgent(in io.Reader, out io.Writer) {
	enc := json.NewEncoder(out)
	send := func(msg map[string]any) { _ = enc.Encode(msg) }
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		var msg struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
			Params struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			} `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "compose-1"}})
		case "session/prompt":
			var text strings.Builder
			for _, block := range msg.Params.Prompt {
				text.WriteString(block.Text)
			}
			for _, part := range []string{"echo: ", text.String()} {
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": "compose-1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"messageId":     "m-" + string(msg.ID),
						"content":       map[string]any{"type": "text", "text": part},
					},
				}})
			}
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
		}
	}
}
