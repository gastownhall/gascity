package docsync

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestAgentSetupFromReadme protects both entry points from #8749. An agent
// handed a GitHub URL may only see the README. In a clone it starts at AGENTS.md.
func TestAgentSetupFromReadme(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(repoRoot(), name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if !regexp.MustCompile(`(?im)^.*set this up.*README.*Get it running.*$`).MatchString(read("AGENTS.md")) {
		t.Error("route 'set this up' in a clone to README Get it running")
	}
	intro, rest, ok := strings.Cut(read("README.md"), "\n## Get it running\n")
	if !ok {
		t.Fatal("missing README Get it running section")
	}
	setup, _, _ := strings.Cut(rest, "\n## ")
	for _, cue := range []string{"set this up", "(#get-it-running)"} {
		if !strings.Contains(intro, cue) {
			t.Errorf("README agent handoff missing %q", cue)
		}
	}
	// Agents in a clone often extract only this section, skipping the intro.
	handoff, _, _ := strings.Cut(setup, "```")
	for _, cue := range []string{"step 5", "hello.sh", "Dashboard:", "migration"} {
		if !strings.Contains(handoff, cue) {
			t.Errorf("README Get it running needs %q before its first command", cue)
		}
	}
	for _, cue := range []string{"hello-world/codex", "hello-world/gemini", "Attached workflow", "/city/my-city/runs/"} {
		if !strings.Contains(setup, cue) {
			t.Errorf("README setup missing %q", cue)
		}
	}

	// Only count runnable examples. Explanatory prose, commented commands
	// and later contributor instructions cannot complete the setup.
	var commands []string
	for _, block := range regexp.MustCompile("(?ms)^```bash\\n(.*?)^```").FindAllStringSubmatch(setup, -1) {
		for _, line := range strings.Split(block[1], "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "#") {
				commands = append(commands, line)
			}
		}
	}
	remaining := strings.Join(strings.Fields(strings.Join(commands, "\n")), " ")
	for _, step := range []string{
		"brew install gascity", "gc version",
		"dolt config --global --get user.name", "dolt config --global --add user.name", "git config --global user.name",
		"dolt config --global --get user.email", "dolt config --global --add user.email", "git config --global user.email",
		"gc init ~/my-city --template gascity --default-provider claude",
		"mkdir ~/hello-world", "cd ~/hello-world", "git init", "git commit --allow-empty",
		"cd ~/my-city", "gc rig add ~/hello-world",
		"gc sling hello-world/claude", "hello.sh", "--on mol-do-work",
		"gc bd show", "git -C ~/hello-world show HEAD:hello.sh",
	} {
		_, remaining, ok = strings.Cut(remaining, step)
		if !ok {
			t.Fatalf("README standalone setup missing or out of order at %q", step)
		}
	}
}
