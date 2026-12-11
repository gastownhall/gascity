package k8s

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/runtime"
)

var updateChannelLegacyPod = flag.Bool("update-channel-legacy-pod", false, "update the channel-off pod snapshot")

// TestChannelOffPodJSONIsUnchanged owns the off half of T17, including the
// command/Args and security/Secret projection fields. Regenerate only from a
// reviewed legacy source, with bazel run rather than a sandboxed bazel test.
func TestChannelOffPodJSONIsUnchanged(t *testing.T) {
	p := newProviderWithOps(newFakeK8sOps())
	uid, gid, fsGroup := int64(23456), int64(34567), int64(45678)
	p.podSecurity = PodSecurityConfig{RunAsUser: &uid, RunAsGroup: &gid, FSGroup: &fsGroup}
	pod, err := buildPod("legacy-channel-off", runtime.Config{
		Command:  "printf '%s\\n' 'a quoted value'\nprintf '%s' -- -leading\n",
		PreStart: []string{"printf '%s\\n' 'setup with quotes'"},
		Env:      map[string]string{"EXAMPLE": "newlines\nand 'quotes' -- -leading"},
	}, p)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(pod, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	path := filepath.Join(bazeltest.RepoRoot(t), "internal/runtime/k8s/testdata/channel-off-pod.json")
	if *updateChannelLegacyPod {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, want) {
		t.Fatal("channel-off pod JSON differs from the accepted legacy snapshot")
	}
}
