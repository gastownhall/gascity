package boxchannel

import (
	"os"
	"strings"
	"testing"
)

func TestAgentBinaryPathMatchesContainerRecipe(t *testing.T) {
	recipe, err := os.ReadFile("../../../contrib/k8s/Dockerfile.agent")
	if err != nil {
		t.Fatal(err)
	}
	var installed string
	for _, line := range strings.Split(string(recipe), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "COPY" && fields[1] == "gc" {
			installed = fields[2]
		}
	}
	if installed == "" {
		t.Fatal("existing agent image has no gc installation instruction")
	}
	if AgentBinaryPath != installed {
		t.Fatalf("core agent binary path = %q; existing image installs %q", AgentBinaryPath, installed)
	}
}
