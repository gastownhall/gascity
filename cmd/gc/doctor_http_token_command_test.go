package main

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/doctor"
)

func runHTTPTokenCommandCheck(t *testing.T) *doctor.CheckResult {
	t.Helper()
	c := &httpTokenCommandCheck{}
	if c.Name() != "http-token-command" {
		t.Fatalf("Name() = %q", c.Name())
	}
	return c.Run(&doctor.CheckContext{})
}

func TestHTTPTokenCommandCheckOKForDocumentedRecipe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setCloudTokenCommandEnv(t)
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusOK {
		t.Fatalf("status = %v (%s; %v), want OK", res.Status, res.Message, res.Details)
	}
}

func TestHTTPTokenCommandCheckOKWithoutCommand(t *testing.T) {
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "")
	if res := runHTTPTokenCommandCheck(t); res.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want OK", res.Status)
	}
}

func TestHTTPTokenCommandCheckWarnsOnUnsetVariable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testCloudTokenCommand)
	t.Setenv("BEADS_CLOUD_SCOPES", "")
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", res.Status)
	}
	if !strings.Contains(strings.Join(res.Details, "\n"), "$BEADS_CLOUD_SCOPES") {
		t.Fatalf("details %v do not name $BEADS_CLOUD_SCOPES", res.Details)
	}
}

func TestHTTPTokenCommandCheckWarnsOnUnforwardableVariable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", `127.0.0.1=curl -H "Authorization: Bearer $BEADS_CLOUD_API_KEY" https://sts.invalid`)
	t.Setenv("BEADS_CLOUD_API_KEY", "sk-test")
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", res.Status)
	}
	joined := strings.Join(res.Details, "\n")
	if !strings.Contains(joined, "$BEADS_CLOUD_API_KEY") {
		t.Fatalf("details %v do not name $BEADS_CLOUD_API_KEY", res.Details)
	}
	if strings.Contains(joined+res.Message+res.FixHint, "sk-test") {
		t.Fatal("check output leaks the variable's value")
	}
}

func TestHTTPTokenCommandCheckWarnsOnHomeWhenGCHasNone(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", `127.0.0.1=cat ~/.config/beads/tok`)
	res := runHTTPTokenCommandCheck(t)
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want Warning", res.Status)
	}
	if !strings.Contains(strings.Join(res.Details, "\n"), "HOME") {
		t.Fatalf("details %v do not mention HOME", res.Details)
	}
}
