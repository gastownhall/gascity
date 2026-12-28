package herdr

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This portable fake executes the test binary as a separate CLI process on
// every OS, including Windows. It never launches or contacts a herdr server.
// Rows model wrapped composer rows using newline separators; the kill semantics
// and 64-byte tokenizer cliff are derived, not live Claude compatibility proof.
const composerFakeImage = "herdr-composer-fake"

type composerBox struct {
	Text      string
	Cursor    int // rune offset, including synthetic row separators
	Submitted []string
}

type composerEvent struct {
	Verb   string
	Target string
	Args   []string
}

type composerScenario struct {
	Boxes        map[string]*composerBox
	Events       []composerEvent
	Status       string
	DetectedKind string
	Agentless    bool
	GateError    bool
	ClearError   bool
	PartialClear bool
	PromptCode   string
	TextTokens   int
}

func init() {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != composerFakeImage {
		return
	}
	if err := runComposerFake(os.Args[1:]); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(125)
	}
	os.Exit(0)
}

func runComposerFake(args []string) error {
	if len(args) < 4 || args[0] != "--session" || args[1] != "composer-test" {
		return fmt.Errorf("unexpected fake CLI arguments: %q", args)
	}
	path := filepath.Join(filepath.Dir(os.Args[0]), "composer.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var s composerScenario
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	result, code, err := s.command(args[2:])
	if err != nil {
		return err
	}
	data, err = json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	if code != "" {
		// Failed clear really exits nonzero, exercising the subprocess error
		// channel rather than only a successful CLI's typed-error envelope.
		if code == "invalid_key" {
			return fmt.Errorf("composer fake rejected send-keys: %s", code)
		}
		return json.NewEncoder(os.Stdout).Encode(envelope{Error: &herdrError{Code: code, Message: "composer fake rejection"}})
	}
	data, err = json.Marshal(result)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(envelope{Result: data})
}

func (s *composerScenario) command(args []string) (any, string, error) {
	verb := strings.Join(args[:2], " ")
	e := composerEvent{Verb: verb}
	if len(args) > 2 {
		e.Target = args[2]
		e.Args = args[3:]
	}
	s.Events = append(s.Events, e)
	switch verb {
	case "agent get":
		// Name resolution sees the registered name. Agentless scenarios model
		// the registry disappearing before the pane-targeted gate/delivery.
		if e.Target == composerPane && s.GateError {
			return nil, "transport_error", nil
		}
		if e.Target == composerPane && s.Agentless {
			return nil, "agent_not_found", nil
		}
		return struct {
			Agent agentInfo `json:"agent"`
		}{s.agent()}, "", nil
	case "agent list":
		agents := []agentInfo{}
		if !s.Agentless {
			agents = append(agents, s.agent())
		}
		return struct {
			Agents []agentInfo `json:"agents"`
		}{agents}, "", nil
	case "agent prompt", "pane run", "pane send-keys":
		return s.input(e)
	default:
		return nil, "", fmt.Errorf("unexpected composer command: %q", args)
	}
}

func (s *composerScenario) agent() agentInfo {
	return agentInfo{Name: composerName, Kind: s.DetectedKind, PaneID: composerPane, AgentStatus: s.Status}
}

func (s *composerScenario) input(e composerEvent) (any, string, error) {
	b := s.Boxes[e.Target]
	if b == nil {
		return nil, "", fmt.Errorf("input addressed unknown pane %q", e.Target)
	}
	switch e.Verb {
	case "agent prompt":
		code := s.PromptCode
		if strings.EqualFold(strings.TrimSpace(s.Status), "blocked") {
			code = "agent_blocked"
		} else if s.Agentless {
			code = "agent_not_ready" // registry, not message text, grants fallback
		}
		if code != "" {
			return nil, code, nil
		}
		b.paste(e.Args[0])
		b.submit()
	case "pane run":
		b.paste(e.Args[0])
	case "pane send-keys":
		if s.ClearError && (len(e.Args) != 1 || !strings.EqualFold(e.Args[0], "enter")) {
			if s.PartialClear && len(e.Args) > 0 {
				b.key(e.Args[0])
			}
			return nil, "invalid_key", nil
		}
		s.keys(b, e.Args)
	}
	return struct{}{}, "", nil
}

// A >=64-byte one-byte control burst becomes one text token, never kill-key
// events. What a live composer does with that token is deliberately unmodeled.
func (s *composerScenario) keys(b *composerBox, keys []string) {
	controlRun := len(keys) >= 64
	for _, key := range keys {
		controlRun = controlRun && (key == "ctrl+u" || key == "ctrl+k")
	}
	if controlRun {
		s.TextTokens++
		return
	}
	for _, key := range keys {
		b.key(key)
	}
}

func (b *composerBox) key(key string) {
	r := []rune(b.Text)
	switch key {
	case "ctrl+u":
		start := b.Cursor
		if start > 0 && r[start-1] == '\n' {
			start--
		} else {
			for start > 0 && r[start-1] != '\n' {
				start--
			}
		}
		b.Text = string(append(r[:start], r[b.Cursor:]...))
		b.Cursor = start
	case "ctrl+k":
		end := b.Cursor
		if end < len(r) && r[end] == '\n' {
			end++
		} else {
			for end < len(r) && r[end] != '\n' {
				end++
			}
		}
		b.Text = string(append(r[:b.Cursor], r[end:]...))
	case "Enter", "enter":
		b.submit()
	}
}

func (b *composerBox) paste(text string) {
	r := []rune(b.Text)
	b.Text = string(r[:b.Cursor]) + text + string(r[b.Cursor:])
	b.Cursor += len([]rune(text))
}

func (b *composerBox) submit() {
	b.Submitted = append(b.Submitted, b.Text)
	b.Text, b.Cursor = "", 0
}

type composerFixture struct {
	p    *Provider
	path string
}

func newComposerFixture(t *testing.T, draft string, cursor int, marker string) *composerFixture {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image := composerFakeImage
	if strings.HasSuffix(self, ".exe") {
		image += ".exe"
	}
	bin := filepath.Join(dir, image)
	if err := os.Link(self, bin); err != nil {
		copyComposerImage(t, self, bin)
	}
	// Windows requires unlinking the executable before TempDir removes its dir.
	t.Cleanup(func() {
		if err := os.Remove(bin); err != nil {
			t.Errorf("unlink composer fake: %v", err)
		}
	})
	p := New("composer-test", t.TempDir(), "", 0, 0)
	p.c.bin, p.c.settleDelay = bin, 0
	f := &composerFixture{p: p, path: filepath.Join(dir, "composer.json")}
	f.write(t, composerScenario{
		Status: "idle", DetectedKind: claudeKind,
		Boxes: map[string]*composerBox{
			composerPane:      {Text: draft, Cursor: cursor},
			"untargeted-pane": {Text: "another person's draft", Cursor: 0},
		},
	})
	if marker != "" {
		if err := p.SetMeta(composerName, metaAgentKind, marker); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func copyComposerImage(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close() //nolint:errcheck // read-only source
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatalf("copy composer fake: %v; close: %v", copyErr, closeErr)
	}
}

func (f *composerFixture) read(t *testing.T) composerScenario {
	t.Helper()
	data, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	var s composerScenario
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *composerFixture) write(t *testing.T, s composerScenario) {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
