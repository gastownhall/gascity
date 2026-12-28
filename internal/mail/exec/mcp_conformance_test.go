package exec //nolint:revive // internal package, always imported with alias

import (
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/mail"
	"github.com/gastownhall/gascity/internal/mail/mailtest"
)

// TestMCPMailConformance runs the mail conformance suite against the
// gc-mail-mcp-agent-mail contrib script with a mock curl. This validates
// that the MCP bridge script conforms to the mail.Provider contract when
// run through the exec provider. Requires jq on PATH.
func TestMCPMailConformance(t *testing.T) {
	if _, err := osexec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}

	// Locate the real MCP mail script relative to the module root.
	scriptPath, err := findMCPScript()
	if err != nil {
		skipOrFailMissingMCPScript(t, err)
	}

	mailtest.RunProviderTests(t, func(t *testing.T) mail.Provider {
		dir := t.TempDir()

		// State directory for the mock curl.
		stateDir := filepath.Join(dir, "state")
		for _, sub := range []string{"agents", "messages", "contacts"} {
			if err := os.MkdirAll(filepath.Join(stateDir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(stateDir, "next_id"), []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Write mock curl.
		binDir := filepath.Join(dir, "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(binDir, "curl"), []byte(mcpMockCurl(stateDir)), 0o755); err != nil {
			t.Fatal(err)
		}

		// Write wrapper script that sets env and delegates to the real script.
		wrapperPath := filepath.Join(dir, "mail-provider")
		if err := os.WriteFile(wrapperPath, []byte(mcpWrapper(binDir, scriptPath, stateDir)), 0o755); err != nil {
			t.Fatal(err)
		}

		return NewProvider(wrapperPath)
	})
}

// TestMCPMailReplyMissingOriginalIsNotFound is a regression guard for the mail
// removal contract on the reply path. The recipient cache (msg-agent/<id>) can
// outlive the message on the server: the original can be archived, deleted, or
// purged out of band so that fetch_inbox no longer returns it, while the local
// archived-state cache (msg-read/<id>) was never set. In that stale-cache
// window, replying to the removed id must surface mail.ErrNotFound and must NOT
// fall back to the cached recipient and deliver a fresh message.
//
// The generic runRemovalVisibilityContract does not cover this case because it
// removes the target through the provider's own Archive/Delete, which sets the
// local archived-state cache and short-circuits the reply path before it ever
// consults fetch_inbox.
func TestMCPMailReplyMissingOriginalIsNotFound(t *testing.T) {
	if _, err := osexec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}
	scriptPath, err := findMCPScript()
	if err != nil {
		skipOrFailMissingMCPScript(t, err)
	}

	dir := t.TempDir()

	stateDir := filepath.Join(dir, "state")
	for _, sub := range []string{"agents", "messages", "contacts"} {
		if err := os.MkdirAll(filepath.Join(stateDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stateDir, "next_id"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "curl"), []byte(mcpMockCurl(stateDir)), 0o755); err != nil {
		t.Fatal(err)
	}

	wrapperPath := filepath.Join(dir, "mail-provider")
	if err := os.WriteFile(wrapperPath, []byte(mcpWrapper(binDir, scriptPath, stateDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	p := NewProvider(wrapperPath)

	// Deliver a message so the bridge caches its recipient (msg-agent/<id>).
	target, err := p.Send("alice", "bob", "original", "please reply later")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	messagesDir := filepath.Join(stateDir, "messages")

	// Drop the message from the mock server WITHOUT going through the provider's
	// archive/delete, so the local archived-state cache is never written but the
	// recipient cache still points at bob and fetch_inbox now omits the id.
	if err := os.Remove(filepath.Join(messagesDir, target.ID+".json")); err != nil {
		t.Fatalf("remove server-side message: %v", err)
	}

	before := countMockMessages(t, messagesDir)

	if _, err := p.Reply(target.ID, "bob", "too late", "must not create"); !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("Reply(missing original) error = %v, want mail.ErrNotFound", err)
	}

	if after := countMockMessages(t, messagesDir); after != before {
		t.Errorf("Reply(missing original) delivered %d new message(s); want 0", after-before)
	}
}

// countMockMessages counts the stored message files in the mock server state
// directory, used to assert that a rejected reply delivers nothing.
func countMockMessages(t *testing.T, messagesDir string) int {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(messagesDir, "*.json"))
	if err != nil {
		t.Fatalf("glob mock messages: %v", err)
	}
	return len(matches)
}

// TestMCPMailBridgeSourceable verifies the bridge script is safely
// sourceable without errors and exposes main() plus the name-mapping
// functions that wrappers rely on. Wrappers like the cross-project
// contacts wrapper source the bridge to override specific functions
// before main() runs; this test is a regression guard against the
// bridge reverting to top-level operation parsing that would break
// sourcing.
func TestMCPMailBridgeSourceable(t *testing.T) {
	if _, err := osexec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	scriptPath, err := findMCPScript()
	if err != nil {
		skipOrFailMissingMCPScript(t, err)
	}
	// Source the script with no positional parameters, then assert the
	// expected functions exist. A sourced bridge must NOT execute any
	// case branches at source time.
	check := `source "$1" && ` +
		`declare -f main >/dev/null && ` +
		`declare -f gc_to_mcp_name >/dev/null && ` +
		`declare -f mcp_to_gc_name >/dev/null && ` +
		`declare -f ensure_agent >/dev/null && ` +
		`declare -f build_name_map_json >/dev/null && ` +
		`declare -f ensure_contact >/dev/null`
	cmd := osexec.Command("bash", "-c", check, "bash", scriptPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sourcing script failed: %v\noutput: %s", err, out)
	}
	if len(out) > 0 {
		t.Errorf("sourcing script produced unexpected output: %s", out)
	}
}

// TestMCPMailCrossPodNameResolution verifies that when GC_CITY is set,
// two independent provider instances (simulating separate K8s pods) share
// the name cache via the city directory, allowing the receiver to resolve
// the sender's gc name without calling mcp_agent_mail's whois API.
//
// Only the name-map subdir lives under GC_CITY. Per-message state
// (msg-agent, msg-read, msg-thread, msg-reply-to) stays pod-local so
// transient per-process state does not leak across pods.
func TestMCPMailCrossPodNameResolution(t *testing.T) {
	if _, err := osexec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}
	scriptPath, err := findMCPScript()
	if err != nil {
		skipOrFailMissingMCPScript(t, err)
	}

	dir := t.TempDir()
	cityDir := filepath.Join(dir, "city")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Shared mock MCP state — both "pods" talk to the same mock server.
	stateDir := filepath.Join(dir, "state")
	for _, sub := range []string{"agents", "messages", "contacts"} {
		if err := os.MkdirAll(filepath.Join(stateDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stateDir, "next_id"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "curl"), []byte(mcpMockCurl(stateDir)), 0o755); err != nil {
		t.Fatal(err)
	}

	// Pod A: sends a message from "mayor" to "clerk".
	wrapperA := filepath.Join(dir, "pod-a")
	if err := os.WriteFile(wrapperA, []byte(mcpWrapperWithCity(binDir, scriptPath, stateDir, cityDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	podA := NewProvider(wrapperA)

	msg, err := podA.Send("mayor", "clerk", "hello", "test message")
	if err != nil {
		t.Fatalf("pod A Send: %v", err)
	}
	if msg.From != "mayor" {
		t.Errorf("Send.From = %q, want %q", msg.From, "mayor")
	}

	// Pod B: a SEPARATE provider instance (fresh process, no in-memory cache).
	// It shares the city dir, so the name cache is shared on disk.
	wrapperB := filepath.Join(dir, "pod-b")
	if err := os.WriteFile(wrapperB, []byte(mcpWrapperWithCity(binDir, scriptPath, stateDir, cityDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	podB := NewProvider(wrapperB)

	// Pod B reads the inbox for "clerk" — should resolve "mayor" from the
	// shared cache, not fall back to the raw mcp name.
	msgs, err := podB.Inbox("clerk")
	if err != nil {
		t.Fatalf("pod B Inbox: %v", err)
	}
	if len(msgs) == 0 {
		t.Fatal("pod B Inbox returned 0 messages, want 1")
	}
	if msgs[0].From != "mayor" {
		t.Errorf("pod B Inbox[0].From = %q, want %q (shared cache should resolve gc name)", msgs[0].From, "mayor")
	}

	// Verify name-map is under city dir.
	cacheGlob, _ := filepath.Glob(filepath.Join(cityDir, ".gc", "mail-cache", "*", "name-map", "mayor"))
	if len(cacheGlob) == 0 {
		t.Error("name cache not found under GC_CITY/.gc/mail-cache/")
	}

	// Verify per-message state subdirs are NOT under city dir — they stay
	// pod-local so transient per-process state does not leak between pods.
	for _, sub := range []string{"msg-agent", "msg-read", "msg-thread", "msg-reply-to"} {
		leaked, _ := filepath.Glob(filepath.Join(cityDir, ".gc", "mail-cache", "*", sub, "*"))
		if len(leaked) > 0 {
			t.Errorf("%s entries leaked into GC_CITY: %v (should be pod-local)", sub, leaked)
		}
	}
}

// TestMCPMailProjectKeyIsolation verifies the cross-pod sharing contract:
// if two pods share GC_CITY but compute different GC_MCP_MAIL_PROJECT values,
// the name cache is isolated by PROJECT_HASH and no sharing occurs. This
// documents that cross-pod name resolution requires the controller to set
// identical GC_MCP_MAIL_PROJECT on every pod that shares a city volume.
func TestMCPMailProjectKeyIsolation(t *testing.T) {
	if _, err := osexec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}
	scriptPath, err := findMCPScript()
	if err != nil {
		skipOrFailMissingMCPScript(t, err)
	}

	dir := t.TempDir()
	cityDir := filepath.Join(dir, "city")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Shared mock MCP state — the mock doesn't segregate by project_key,
	// so both "pods" see each other's messages regardless of project value.
	// This lets us isolate the cache-sharing behavior from mcp-side routing.
	stateDir := filepath.Join(dir, "state")
	for _, sub := range []string{"agents", "messages", "contacts"} {
		if err := os.MkdirAll(filepath.Join(stateDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stateDir, "next_id"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "curl"), []byte(mcpMockCurl(stateDir)), 0o755); err != nil {
		t.Fatal(err)
	}

	// Pod A uses project-a; pod B uses project-b. Same GC_CITY, divergent keys.
	projectA := filepath.Join(dir, "project-a")
	projectB := filepath.Join(dir, "project-b")

	wrapperA := filepath.Join(dir, "pod-a")
	if err := os.WriteFile(wrapperA, []byte(mcpWrapperWithProject(binDir, scriptPath, stateDir, cityDir, projectA)), 0o755); err != nil {
		t.Fatal(err)
	}
	podA := NewProvider(wrapperA)

	if _, err := podA.Send("mayor", "clerk", "hello", "test message"); err != nil {
		t.Fatalf("pod A Send: %v", err)
	}

	wrapperB := filepath.Join(dir, "pod-b")
	if err := os.WriteFile(wrapperB, []byte(mcpWrapperWithProject(binDir, scriptPath, stateDir, cityDir, projectB)), 0o755); err != nil {
		t.Fatal(err)
	}
	podB := NewProvider(wrapperB)

	msgs, err := podB.Inbox("clerk")
	if err != nil {
		t.Fatalf("pod B Inbox: %v", err)
	}
	if len(msgs) == 0 {
		t.Fatal("pod B Inbox returned 0 messages, want 1")
	}
	// Pod B can see the message (mock is shared), but because its project
	// key hashes to a different PROJECT_HASH subdir under GC_CITY, its
	// name cache is isolated. Pod B cannot reverse-map "mayor" — it falls
	// back to the raw mcp name.
	if msgs[0].From == "mayor" {
		t.Errorf("pod B resolved gc name despite divergent GC_MCP_MAIL_PROJECT — sharing should be isolated by PROJECT_HASH")
	}

	// Verify two separate PROJECT_HASH subdirs were created under cityDir.
	hashDirs, _ := filepath.Glob(filepath.Join(cityDir, ".gc", "mail-cache", "*"))
	if len(hashDirs) < 2 {
		t.Errorf("expected >=2 PROJECT_HASH subdirs under cityDir, got %d: %v", len(hashDirs), hashDirs)
	}
}

// TestMCPMailServerFailureIsAnError holds the bridge to reporting a mail server
// that refuses a call or cannot be reached. curl exits 0 for any HTTP reply, so
// a status the bridge does not check reads as an empty result: an agent whose
// registration token is cached is told it has no mail, and one without is told
// its token is missing.
func TestMCPMailServerFailureIsAnError(t *testing.T) {
	if _, err := osexec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}
	scriptPath, err := findMCPScript()
	if err != nil {
		skipOrFailMissingMCPScript(t, err)
	}

	for _, tc := range []struct{ name, outage, want string }{
		{"unauthorized", `401 {"detail":"Unauthorized"}`, "HTTP 401"},
		{"forbidden", `403 {"detail":"Forbidden"}`, "HTTP 403"},
		{"redirect", "307", "HTTP 307"},
		{"bad gateway with an HTML body", "502 <html>Bad Gateway</html>", "HTTP 502"},
		{"unreachable", "000", "not reachable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stateDir, binDir := filepath.Join(dir, "state"), filepath.Join(dir, "bin")
			for _, sub := range []string{"state/agents", "state/messages", "state/contacts", "bin"} {
				if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			wrapperPath := filepath.Join(dir, "mail-provider")
			for path, content := range map[string]string{
				filepath.Join(stateDir, "next_id"): "1",
				filepath.Join(binDir, "curl"):      mcpMockCurl(stateDir),
				wrapperPath:                        mcpWrapperWithCity(binDir, scriptPath, stateDir, dir),
			} {
				if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			p := NewProvider(wrapperPath)

			// The server works first: alice and bob register, and bob has mail.
			if _, err := p.Send("alice", "bob", "subject", "body"); err != nil {
				t.Fatalf("Send to a working server: %v", err)
			}
			if err := os.WriteFile(filepath.Join(stateDir, "outage"), []byte(tc.outage+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			for op, call := range map[string]func() error{
				"ensure-running":      func() error { _, err := p.run(nil, "ensure-running"); return err },
				"Inbox(registered)":   func() error { _, err := p.Inbox("bob"); return err },
				"Count(registered)":   func() error { _, _, err := p.Count("bob"); return err },
				"Send(registered)":    func() error { _, err := p.Send("alice", "bob", "subject", "body"); return err },
				"Inbox(unregistered)": func() error { _, err := p.Inbox("carol"); return err },
			} {
				if err := call(); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("%s error = %v, want one that says %q", op, err, tc.want)
				}
			}
		})
	}
}

// findMCPScript locates contrib/mail-scripts/gc-mail-mcp-agent-mail by
// walking up from the working directory to find the module root.
func findMCPScript() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		candidate := filepath.Join(dir, "contrib", "mail-scripts", "gc-mail-mcp-agent-mail")
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", os.ErrNotExist
		}
		dir = parent
	}
}

// skipOrFailMissingMCPScript reports a contrib script that findMCPScript could
// not locate. Under bazel test the script reaches the test only as declared
// data, so a miss is a BUILD defect and fails: a skip there turns the whole
// MCP conformance suite into a silent no-op in the lane that gates merges.
// Elsewhere (a checkout without contrib/) it skips.
func skipOrFailMissingMCPScript(t *testing.T, err error) {
	t.Helper()
	if bazeltest.IsBazel() {
		t.Fatalf("MCP mail script not found under bazel test: declare //contrib:mail-scripts/gc-mail-mcp-agent-mail as data of the test target: %v", err)
	}
	t.Skipf("MCP mail script not found: %v", err)
}

// mcpWrapper returns a shell script that sets up the mock environment and
// delegates to the real gc-mail-mcp-agent-mail script.
func mcpWrapper(binDir, scriptPath, stateDir string) string {
	return mcpWrapperWithCity(binDir, scriptPath, stateDir, "")
}

// mcpWrapperWithCity returns a wrapper that also sets GC_CITY for shared
// cache. Uses stateDir as the project key — unique per test, and an
// absolute path as required by mcp_agent_mail's human_key validation.
func mcpWrapperWithCity(binDir, scriptPath, stateDir, cityDir string) string {
	return mcpWrapperWithProject(binDir, scriptPath, stateDir, cityDir, stateDir)
}

// mcpWrapperWithProject returns a wrapper that sets GC_CITY and an
// explicit GC_MCP_MAIL_PROJECT, decoupling the project key from the mock
// state directory. Used to simulate pods with divergent project keys.
func mcpWrapperWithProject(binDir, scriptPath, stateDir, cityDir, projectKey string) string {
	cityExport := ""
	if cityDir != "" {
		cityExport = `export GC_CITY="` + cityDir + `"` + "\n"
	}
	return `#!/usr/bin/env bash
set -euo pipefail
export PATH="` + binDir + `:$PATH"
export GC_MOCK_STATE_DIR="` + stateDir + `"
export GC_MCP_MAIL_URL="http://127.0.0.1:8765"
export GC_MCP_MAIL_PROJECT="` + projectKey + `"
` + cityExport + `exec "` + scriptPath + `" "$@"
`
}

// mcpMockCurl returns a mock curl script that simulates mcp_agent_mail v0.3.0.
// Matches the real API: ensure_project uses human_key, register_agent accepts
// name+program+model, send_message returns deliveries format,
// authenticated agent operations require the returned registration token,
// acknowledge_message requires agent_name, get_message is removed.
func mcpMockCurl(stateDir string) string {
	return `#!/usr/bin/env bash
set -euo pipefail

STATE_DIR="` + stateDir + `"

next_id() {
  local id
  id=$(cat "$STATE_DIR/next_id")
  echo $((id + 1)) > "$STATE_DIR/next_id"
  echo "$id"
}

now_ts() {
  date -u "+%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || echo "2026-02-28T12:00:00Z"
}

token_for() {
  local name="$1"
  printf 'token-%s' "$name"
}

require_token() {
  local action="$1" name="$2" token="$3" param="$4"
  if [ -z "$token" ] || [ "$token" != "$(token_for "$name")" ]; then
    jq -n --arg action "$action" --arg name "$name" --arg param "$param" '{
      jsonrpc: "2.0", id: 1,
      error: {code: -32000, message: ($action + " requires " + $param + " for agent " + $name)}
    }'
    exit 0
  fi
}

contact_file() {
  local from="$1" to="$2"
  printf '%s/contact-%s-%s' "$STATE_DIR/contacts" "$from" "$to"
}

require_contact() {
  local from="$1" to="$2"
  [ "$from" = "$to" ] && return 0
  if [ ! -f "$(contact_file "$from" "$to")" ]; then
    jq -n --arg from "$from" --arg to "$to" '{
      jsonrpc: "2.0", id: 1,
      error: {code: -32000, message: ("Contact approval required for recipients: " + $to + " from " + $from)}
    }'
    exit 0
  fi
}

# Parse curl args to extract URL and data.
url="" data="" write_out="" status=200
trap 'printf "%b" "${write_out/"%{http_code}"/$status}"' EXIT
while [ $# -gt 0 ]; do
  case "$1" in
    -s|-sS) shift ;;
    -X) shift 2 ;;
    -H) shift 2 ;;
    -d) data="$2"; shift 2 ;;
    -o) shift 2 ;;
    -w) write_out="$2"; shift 2 ;;
    *) url="$1"; shift ;;
  esac
done

# A test writes "<status> <body>" to the outage file to make the MCP endpoint
# refuse, or "000" to take the server down. Like curl, the mock exits 0 for any
# HTTP reply and 7 when nothing answers.
if [ -f "$STATE_DIR/outage" ] && read -r code body < "$STATE_DIR/outage"; then
  if [ "$code" = 000 ]; then
    status=000
    exit 7
  elif [[ "$url" == */mcp ]]; then
    status="$code"
    printf '%s' "$body"
    exit 0
  fi
fi

# Health check.
if [[ "$url" == */health/liveness ]]; then
  echo "OK"
  exit 0
fi

# MCP endpoint.
if [[ "$url" == */mcp ]] && [ -n "$data" ]; then
  tool=$(echo "$data" | jq -r '.params.name')
  args=$(echo "$data" | jq -c '.params.arguments')

  case "$tool" in
    register_agent)
      name=$(echo "$args" | jq -r '.name // empty')
      if [ -z "$name" ]; then
        name="AutoAgent$(next_id)"
      fi
      token="$(token_for "$name")"
      echo "$name" > "$STATE_DIR/agents/$name"
      jq -n --arg name "$name" --arg token "$token" '{
        jsonrpc: "2.0", id: 1,
        result: { content: [{type: "text", text: ({"id": 1, "name": $name, "program": "gc", "model": "agent", "registration_token": $token} | tojson)}] }
      }'
      ;;

    ensure_project)
      key=$(echo "$args" | jq -r '.human_key')
      jq -n --arg key "$key" '{
        jsonrpc: "2.0", id: 1,
        result: { content: [{type: "text", text: ({"id": 1, "slug": "test", "human_key": $key, "created_at": "2026-01-01T00:00:00Z"} | tojson)}] }
      }'
      ;;

    send_message)
      id=$(next_id)
      sender=$(echo "$args" | jq -r '.sender_name')
      sender_token=$(echo "$args" | jq -r '.sender_token // empty')
      require_token "send_message" "$sender" "$sender_token" "sender_token"
      to=$(echo "$args" | jq -r '.to[0]')
      require_contact "$sender" "$to"
      subject=$(echo "$args" | jq -r '.subject')
      body_md=$(echo "$args" | jq -r '.body_md')
      ts=$(now_ts)

      # Store message for inbox/read.
      jq -n --argjson id "$id" --arg sender "$sender" --arg to "$to" \
        --arg subject "$subject" --arg body_md "$body_md" --arg ts "$ts" \
        '{
          id: $id,
          from: $sender,
          to: $to,
          subject: $subject,
          body_md: $body_md,
          created_ts: $ts,
          acknowledged: false
        }' > "$STATE_DIR/messages/$id.json"

      # Return deliveries format (matches mcp_agent_mail v0.3.0).
      msg=$(cat "$STATE_DIR/messages/$id.json")
      jq -n --argjson msg "$msg" --arg project "/test/conformance" '{
        jsonrpc: "2.0", id: 1,
        result: { content: [{type: "text", text: ({
          deliveries: [{project: $project, payload: $msg}],
          count: 1
        } | tojson)}] }
      }'
      ;;

    macro_contact_handshake)
      requester=$(echo "$args" | jq -r '.requester // .agent_name // empty')
      target=$(echo "$args" | jq -r '.target // .to_agent // empty')
      requester_token=$(echo "$args" | jq -r '.requester_registration_token // empty')
      target_token=$(echo "$args" | jq -r '.target_registration_token // empty')
      require_token "macro_contact_handshake requester approval" "$requester" "$requester_token" "requester_registration_token"
      require_token "macro_contact_handshake target approval" "$target" "$target_token" "target_registration_token"
      printf approved > "$(contact_file "$requester" "$target")"
      jq -n --arg from "$requester" --arg to "$target" '{
        jsonrpc: "2.0", id: 1,
        result: { content: [{type: "text", text: ({
          request: {from: $from, to: $to, status: "approved"},
          response: {from: $from, to: $to, status: "approved"},
          welcome_message: null
        } | tojson)}] }
      }'
      ;;

    fetch_inbox)
      name=$(echo "$args" | jq -r '.agent_name')
      registration_token=$(echo "$args" | jq -r '.registration_token // empty')
      require_token "fetch_inbox" "$name" "$registration_token" "registration_token"
      include_bodies=$(echo "$args" | jq -r '.include_bodies // false')
      # Return ALL messages for this recipient (the script does local
      # read/archived filtering). mcp_agent_mail returns all messages too.
      msgs="[]"
      for f in "$STATE_DIR/messages/"*.json; do
        [ -f "$f" ] || continue
        msg=$(cat "$f")
        rcpt=$(echo "$msg" | jq -r '.to')
        if [ "$rcpt" = "$name" ]; then
          if [ "$include_bodies" = "true" ]; then
            msgs=$(echo "$msgs" | jq --argjson m "$msg" '. + [$m]')
          else
            msgs=$(echo "$msgs" | jq --argjson m "$msg" '. + [($m | del(.body_md))]')
          fi
        fi
      done
      jq -n --argjson msgs "$msgs" '{
        jsonrpc: "2.0", id: 1,
        result: { content: [{type: "text", text: ($msgs | tojson)}] }
      }'
      ;;

    acknowledge_message)
      name=$(echo "$args" | jq -r '.agent_name')
      registration_token=$(echo "$args" | jq -r '.registration_token // empty')
      require_token "acknowledge_message" "$name" "$registration_token" "registration_token"
      mid=$(echo "$args" | jq -r '.message_id')
      file="$STATE_DIR/messages/$mid.json"
      if [ ! -f "$file" ]; then
        jq -n '{
          jsonrpc: "2.0", id: 1,
          error: {code: -32000, message: "message not found"}
        }'
        exit 0
      fi
      # mcp_agent_mail acknowledge is idempotent — no error on re-ack.
      contents=$(jq '.acknowledged = true' "$file")
      echo "$contents" > "$file"
      ts=$(now_ts)
      jq -n --argjson mid "$mid" --arg ts "$ts" '{
        jsonrpc: "2.0", id: 1,
        result: { content: [{type: "text", text: ({"message_id": $mid, "acknowledged": true, "acknowledged_at": $ts, "read_at": $ts} | tojson)}] }
      }'
      ;;

    mark_message_read)
      name=$(echo "$args" | jq -r '.agent_name')
      registration_token=$(echo "$args" | jq -r '.registration_token // empty')
      require_token "mark_message_read" "$name" "$registration_token" "registration_token"
      mid=$(echo "$args" | jq -r '.message_id')
      file="$STATE_DIR/messages/$mid.json"
      if [ ! -f "$file" ]; then
        jq -n '{
          jsonrpc: "2.0", id: 1,
          error: {code: -32000, message: "message not found"}
        }'
        exit 0
      fi
      ts=$(now_ts)
      jq -n --argjson mid "$mid" --arg ts "$ts" '{
        jsonrpc: "2.0", id: 1,
        result: { content: [{type: "text", text: ({"message_id": $mid, "read": true, "read_at": $ts} | tojson)}] }
      }'
      ;;

    *)
      jq -n --arg tool "$tool" '{
        jsonrpc: "2.0", id: 1,
        error: {code: -32601, message: ("unknown tool: " + $tool)}
      }'
      ;;
  esac
  exit 0
fi

echo "mock curl: unhandled: $url" >&2
exit 1
`
}
