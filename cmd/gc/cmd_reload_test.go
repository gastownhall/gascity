package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/supervisor"
)

func TestCmdReloadApplied(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-cli-")
	writeCityTOML(t, dir, "test", "mayor")

	oldSend := sendReloadControlRequestHook
	oldUnavailable := reloadUnavailableMessageHook
	t.Cleanup(func() {
		sendReloadControlRequestHook = oldSend
		reloadUnavailableMessageHook = oldUnavailable
	})

	sendReloadControlRequestHook = func(cityPath string, req reloadControlRequest) (reloadControlReply, error) {
		if !samePath(cityPath, dir) {
			t.Fatalf("cityPath = %q, want %q", cityPath, canonicalTestPath(dir))
		}
		if !req.Wait || req.Timeout != "30s" {
			t.Fatalf("req = %+v, want wait=true timeout=30s", req)
		}
		return reloadControlReply{
			Outcome:  reloadOutcomeApplied,
			Message:  "Config reloaded: 1 agents, 0 rigs (rev abc123def456)",
			Revision: "abc123def4567890",
			Warnings: []string{"service reload: boom"},
		}, nil
	}
	reloadUnavailableMessageHook = func(string) string { return "" }

	var stdout, stderr bytes.Buffer
	if code := cmdReload([]string{dir}, false, false, false, "30s", true, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdReload = %d; stderr=%s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "Config reloaded: 1 agents, 0 rigs (rev abc123def456)" {
		t.Fatalf("stdout = %q", got)
	}
	if got := strings.TrimSpace(stderr.String()); got != "gc reload: warning: service reload: boom" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestCmdReloadJSONApplied(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-json-cli-")
	writeCityTOML(t, dir, "test", "mayor")

	oldSend := sendReloadControlRequestHook
	oldUnavailable := reloadUnavailableMessageHook
	t.Cleanup(func() {
		sendReloadControlRequestHook = oldSend
		reloadUnavailableMessageHook = oldUnavailable
	})

	sendReloadControlRequestHook = func(_ string, _ reloadControlRequest) (reloadControlReply, error) {
		return reloadControlReply{
			Outcome:  reloadOutcomeApplied,
			Message:  "Config reloaded",
			Revision: "abc123def4567890",
		}, nil
	}
	reloadUnavailableMessageHook = func(string) string { return "" }

	var stdout, stderr bytes.Buffer
	if code := cmdReload([]string{dir}, false, false, true, "30s", true, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdReload = %d; stderr=%s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q", stderr.String())
	}
	var got lifecycleActionJSON
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
	}
	if got.SchemaVersion != "1" || !got.OK || got.Command != "reload" || got.Outcome != "applied" || got.Revision != "abc123def4567890" {
		t.Fatalf("payload = %+v", got)
	}
	if got.Async == nil || *got.Async || got.Soft == nil || *got.Soft {
		t.Fatalf("async/soft = %v/%v, want false/false", got.Async, got.Soft)
	}
}

// reloadWarningsCLIFixture runs the reload CLI against a supplied controller
// reply without starting a city or sending a socket request.
func reloadWarningsCLIFixture(t *testing.T) func(reloadControlReply, bool, bool, bool) (int, []byte, string) {
	t.Helper()
	dir := shortSocketTempDir(t, "gc-reload-warnings-")
	writeCityTOML(t, dir, "test", "test-agent")

	oldSend := sendReloadControlRequestHook
	oldUnavailable := reloadUnavailableMessageHook
	t.Cleanup(func() {
		sendReloadControlRequestHook = oldSend
		reloadUnavailableMessageHook = oldUnavailable
	})
	reloadUnavailableMessageHook = func(string) string { return "" }

	return func(reply reloadControlReply, async, soft, jsonOut bool) (int, []byte, string) {
		sendReloadControlRequestHook = func(cityPath string, req reloadControlRequest) (reloadControlReply, error) {
			if !samePath(cityPath, dir) {
				t.Fatalf("cityPath = %q, want %q", cityPath, canonicalTestPath(dir))
			}
			if req.Wait != !async || req.Soft != soft {
				t.Fatalf("req = %+v, want wait=%t soft=%t", req, !async, soft)
			}
			return reply, nil
		}
		var stdout, stderr bytes.Buffer
		code := cmdReload([]string{dir}, async, soft, jsonOut, "30s", !async, &stdout, &stderr)
		return code, stdout.Bytes(), stderr.String()
	}
}

func decodeReloadWarningsJSON(t *testing.T, stdout []byte) map[string]any {
	t.Helper()
	if bytes.Count(stdout, []byte{'\n'}) != 1 || !bytes.HasSuffix(stdout, []byte{'\n'}) {
		t.Fatalf("stdout = %q, want exactly one newline-terminated JSON record", stdout)
	}
	var payload map[string]any
	if err := json.Unmarshal(stdout, &payload); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, stdout)
	}
	if payload == nil {
		t.Fatalf("stdout = %s, want a JSON object", stdout)
	}
	return payload
}

func TestCmdReloadJSONCarriesReplyWarnings(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	for _, tc := range []struct {
		name     string
		outcome  reloadOutcome
		async    bool
		soft     bool
		warnings []string
	}{
		{"applied_one", reloadOutcomeApplied, false, false, []string{"service reload: boom"}},
		{"applied_multiple", reloadOutcomeApplied, false, false, []string{"  config warning  ", "provider retained: \"local\"", "drift: α\nsecond line"}},
		{"no_change", reloadOutcomeNoChange, false, false, []string{"config warning", "provider retained"}},
		{"accepted_async", reloadOutcomeAccepted, true, false, []string{"acceptance warning"}},
		{"soft_applied", reloadOutcomeApplied, false, true, []string{v2SoftReloadUnavailableWarning, "service reload: boom"}},
		{"verbatim_duplicates_and_empty", reloadOutcomeApplied, false, false, []string{"repeat", "", "repeat"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := reloadControlReply{
				Outcome: tc.outcome, Message: "Reload result", Revision: "abc123def4567890", Warnings: tc.warnings,
			}
			code, stdout, stderr := runReload(reply, tc.async, tc.soft, true)
			if code != 0 || stderr != "" {
				t.Fatalf("cmdReload = %d; stderr = %q, want exit 0 and empty stderr", code, stderr)
			}
			payload := decodeReloadWarningsJSON(t, stdout)
			gotWarnings, ok := payload["warnings"].([]any)
			if !ok || len(gotWarnings) != len(tc.warnings) {
				t.Errorf("warnings = %#v, want %#v verbatim and in order", payload["warnings"], tc.warnings)
			} else {
				for i, warning := range tc.warnings {
					if gotWarnings[i] != warning {
						t.Errorf("warnings[%d] = %#v, want %q verbatim and in order", i, gotWarnings[i], warning)
					}
				}
			}
			if payload["async"] != tc.async || payload["soft"] != tc.soft || payload["outcome"] != string(tc.outcome) {
				t.Errorf("async/soft/outcome = %v/%v/%v, want %t/%t/%s", payload["async"], payload["soft"], payload["outcome"], tc.async, tc.soft, tc.outcome)
			}
			if err := validateJSONAgainstResultSchemaE([]string{"reload"}, stdout); err != nil {
				t.Errorf("warning-bearing reload JSON does not validate: %v", err)
			}

			reply.Warnings = nil
			code, cleanStdout, stderr := runReload(reply, tc.async, tc.soft, true)
			if code != 0 || stderr != "" {
				t.Fatalf("clean cmdReload = %d; stderr = %q, want exit 0 and empty stderr", code, stderr)
			}
			cleanPayload := decodeReloadWarningsJSON(t, cleanStdout)
			delete(payload, "warnings")
			withoutWarnings, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload without warnings: %v", err)
			}
			cleanJSON, err := json.Marshal(cleanPayload)
			if err != nil {
				t.Fatalf("marshal clean payload: %v", err)
			}
			if !bytes.Equal(withoutWarnings, cleanJSON) {
				t.Errorf("payload excluding warnings = %#v, want unchanged clean payload %#v", payload, cleanPayload)
			}
			if cleanPayload["schema_version"] != "1" || cleanPayload["ok"] != true || cleanPayload["revision"] != reply.Revision || cleanPayload["message"] != reply.Message {
				t.Errorf("clean payload changed existing semantics: %#v", cleanPayload)
			}
		})
	}
}

func TestCmdReloadJSONOmitsWarningsKeyWhenReplyHasNone(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	var nilStdout []byte
	for _, tc := range []struct {
		name     string
		outcome  reloadOutcome
		message  string
		async    bool
		warnings []string
	}{
		{"nil", reloadOutcomeApplied, "Config reloaded", false, nil},
		{"empty", reloadOutcomeApplied, "Config reloaded", false, []string{}},
		{"accepted_async", reloadOutcomeAccepted, "Reload requested.", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runReload(reloadControlReply{
				Outcome: tc.outcome, Message: tc.message, Warnings: tc.warnings,
			}, tc.async, false, true)
			if code != 0 || stderr != "" {
				t.Fatalf("cmdReload = %d; stderr = %q, want exit 0 and empty stderr", code, stderr)
			}
			payload := decodeReloadWarningsJSON(t, stdout)
			if value, present := payload["warnings"]; present {
				t.Errorf("warnings key is present with value %#v, want absent", value)
			}
			if err := validateJSONAgainstResultSchemaE([]string{"reload"}, stdout); err != nil {
				t.Errorf("clean reload JSON does not validate: %v", err)
			}
			if tc.name == "nil" {
				nilStdout = stdout
			} else if tc.name == "empty" && !bytes.Equal(stdout, nilStdout) {
				t.Errorf("empty warnings stdout = %s, want identical nil warnings stdout %s", stdout, nilStdout)
			}
		})
	}
}

func TestCmdReloadTextWarningsOnePerLineInOrder(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	code, stdout, stderr := runReload(reloadControlReply{
		Outcome: reloadOutcomeApplied, Message: "Config reloaded",
		Warnings: []string{"config warning", "provider retained", "service reload: boom"},
	}, false, false, false)
	if code != 0 {
		t.Fatalf("cmdReload = %d; stderr = %q, want exit 0", code, stderr)
	}
	if got, want := string(stdout), "Config reloaded\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	wantStderr := "gc reload: warning: config warning\ngc reload: warning: provider retained\ngc reload: warning: service reload: boom\n"
	if stderr != wantStderr {
		t.Errorf("stderr = %q, want %q", stderr, wantStderr)
	}
}

func TestCmdReloadJSONFailedBusyTimeoutUnchanged(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	for _, tc := range []struct {
		name   string
		reply  reloadControlReply
		stderr string
	}{
		{"failed", reloadControlReply{Outcome: reloadOutcomeFailed, Warnings: []string{"w"}, Error: "boom"}, "gc reload: warning: w\nboom\n"},
		{"busy", reloadControlReply{Outcome: reloadOutcomeBusy, Message: "controller is busy"}, "controller is busy\n"},
		{"timeout", reloadControlReply{Outcome: reloadOutcomeTimeout}, "gc reload: timeout\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runReload(tc.reply, false, false, true)
			if code != 1 {
				t.Errorf("cmdReload = %d, want exit 1", code)
			}
			if len(stdout) != 0 {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			if stderr != tc.stderr {
				t.Errorf("stderr = %q, want %q", stderr, tc.stderr)
			}
		})
	}
}

func TestReloadResultSchemaTypesWarnings(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	code, stdout, stderr := runReload(reloadControlReply{
		Outcome: reloadOutcomeApplied, Message: "Config reloaded",
	}, false, false, true)
	if code != 0 || stderr != "" {
		t.Fatalf("cmdReload = %d; stderr = %q, want exit 0 and empty stderr", code, stderr)
	}
	payload := decodeReloadWarningsJSON(t, stdout)
	if err := validateJSONAgainstResultSchemaE([]string{"reload"}, stdout); err != nil {
		t.Fatalf("clean reload JSON does not validate: %v", err)
	}

	for _, tc := range []struct {
		name  string
		value any
		valid bool
	}{
		{"strings", []string{"a", "b"}, true},
		{"string", "x", false},
		{"number", 1, false},
		{"number_element", []any{1}, false},
		{"null_element", []any{nil}, false},
		{"object", map[string]any{}, false},
		{"nested_array", [][]string{{"a"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload["warnings"] = tc.value
			data, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			err = validateJSONAgainstResultSchemaE([]string{"reload"}, data)
			if tc.valid && err != nil {
				t.Errorf("schema rejected string warnings: %v", err)
			} else if !tc.valid && err == nil {
				t.Errorf("schema accepted warnings = %#v, want rejection of non-string-array value", tc.value)
			}
		})
	}
}

func TestCmdReloadSoftPrintsAcceptedDriftCount(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	zero, positive := 0, 2
	for _, tc := range []struct {
		name  string
		soft  bool
		count *int
		line  string
	}{
		{"zero", true, &zero, "soft reload: accepted config drift on 0 session(s)\n"},
		{"positive", true, &positive, "soft reload: accepted config drift on 2 session(s)\n"},
		{"not_evaluated", true, nil, ""},
		{"non_soft_zero", false, &zero, ""},
		{"non_soft_positive", false, &positive, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runReload(reloadControlReply{
				Outcome: reloadOutcomeApplied, Message: "Config reloaded",
				AcceptedDriftCount: tc.count, Warnings: []string{"config warning", "provider retained"},
			}, false, tc.soft, false)
			if code != 0 {
				t.Fatalf("cmdReload = %d; stderr=%q, want exit 0", code, stderr)
			}
			if got, want := string(stdout), "Config reloaded\n"+tc.line; got != want {
				t.Errorf("stdout = %q, want %q", got, want)
			}
			if want := "gc reload: warning: config warning\ngc reload: warning: provider retained\n"; stderr != want {
				t.Errorf("stderr = %q, want %q", stderr, want)
			}
		})
	}
}

func TestCmdReloadSoftJSONCarriesAcceptedDriftCount(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	for _, tc := range []struct {
		name    string
		outcome reloadOutcome
		async   bool
		count   int
	}{
		{"applied_zero", reloadOutcomeApplied, false, 0},
		{"applied_positive", reloadOutcomeApplied, false, 7},
		{"no_change_zero", reloadOutcomeNoChange, false, 0},
		{"no_change_positive", reloadOutcomeNoChange, false, 3},
		{"accepted_async_zero", reloadOutcomeAccepted, true, 0},
		{"accepted_async_positive", reloadOutcomeAccepted, true, 2},
		{"exact_max_int", reloadOutcomeApplied, false, int(^uint(0) >> 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := reloadControlReply{
				Outcome: tc.outcome, Message: "Reload result", Revision: "abc123def4567890",
				Warnings:           []string{"  config warning  ", "provider retained: α", "repeat", "repeat"},
				AcceptedDriftCount: &tc.count,
			}
			code, stdout, stderr := runReload(reply, tc.async, true, true)
			if code != 0 || stderr != "" {
				t.Fatalf("cmdReload = %d; stderr = %q, want exit 0 and empty stderr", code, stderr)
			}
			// Keep the raw integer spelling: float64 decoding would lose large counts.
			payload := decodeReloadWarningsJSON(t, stdout)
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(stdout, &raw); err != nil {
				t.Fatalf("decode reload JSON: %v", err)
			}
			if got, want := string(raw["accepted_drift_count"]), fmt.Sprint(tc.count); got != want {
				t.Errorf("accepted_drift_count = %q, want exact integer %s", got, want)
			}
			if payload["schema_version"] != "1" || payload["ok"] != true || payload["async"] != tc.async || payload["soft"] != true || payload["outcome"] != string(tc.outcome) || payload["revision"] != reply.Revision || payload["message"] != reply.Message {
				t.Errorf("existing reload envelope changed: %#v", payload)
			}
			if err := validateJSONAgainstResultSchemaE([]string{"reload"}, stdout); err != nil {
				t.Errorf("counted soft reload JSON does not validate: %v", err)
			}

			reply.AcceptedDriftCount = nil
			code, absentStdout, stderr := runReload(reply, tc.async, true, true)
			if code != 0 || stderr != "" {
				t.Fatalf("absent-count cmdReload = %d; stderr = %q", code, stderr)
			}
			delete(raw, "accepted_drift_count")
			withoutCount, err := json.Marshal(raw)
			if err != nil {
				t.Fatalf("marshal payload without count: %v", err)
			}
			absentPayload := decodeReloadWarningsJSON(t, absentStdout)
			absentJSON, err := json.Marshal(absentPayload)
			if err != nil {
				t.Fatalf("marshal absent-count payload: %v", err)
			}
			if !bytes.Equal(withoutCount, absentJSON) {
				t.Errorf("removing count changed other fields: %s, want %s", withoutCount, absentJSON)
			}
		})
	}
}

func TestCmdReloadSoftJSONOmitsUnevaluatedDriftCount(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	for _, tc := range []struct {
		name     string
		outcome  reloadOutcome
		async    bool
		warnings []string
	}{
		{"waited_applied", reloadOutcomeApplied, false, nil},
		{"waited_no_change", reloadOutcomeNoChange, false, nil},
		{"accepted_async", reloadOutcomeAccepted, true, nil},
		{"v2_unsupported_soft", reloadOutcomeApplied, false, []string{v2SoftReloadUnavailableWarning, "provider retained"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runReload(reloadControlReply{
				Outcome: tc.outcome, Message: "Reload result", Warnings: tc.warnings,
			}, tc.async, true, true)
			if code != 0 || stderr != "" {
				t.Fatalf("cmdReload = %d; stderr = %q, want exit 0 and empty stderr", code, stderr)
			}
			payload := decodeReloadWarningsJSON(t, stdout)
			if count, present := payload["accepted_drift_count"]; present {
				t.Errorf("accepted_drift_count = %#v, want key absent when not evaluated", count)
			}
			if len(tc.warnings) > 0 {
				got, err := json.Marshal(payload["warnings"])
				if err != nil {
					t.Fatalf("marshal warnings: %v", err)
				}
				want, err := json.Marshal(tc.warnings)
				if err != nil {
					t.Fatalf("marshal expected warnings: %v", err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("warnings = %s, want %s", got, want)
				}
			}
			if err := validateJSONAgainstResultSchemaE([]string{"reload"}, stdout); err != nil {
				t.Errorf("unevaluated soft reload JSON does not validate: %v", err)
			}
		})
	}
}

func TestCmdReloadJSONNonSoftOmitsAcceptedDriftCount(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	for _, outcome := range []reloadOutcome{reloadOutcomeApplied, reloadOutcomeNoChange, reloadOutcomeAccepted} {
		for _, count := range []int{0, 4} {
			t.Run(fmt.Sprintf("%s_%d", outcome, count), func(t *testing.T) {
				reply := reloadControlReply{
					Outcome: outcome, Message: "Reload result", Warnings: []string{"provider retained"},
					AcceptedDriftCount: &count,
				}
				async := outcome == reloadOutcomeAccepted
				code, stdout, stderr := runReload(reply, async, false, true)
				if code != 0 || stderr != "" {
					t.Fatalf("cmdReload = %d; stderr = %q", code, stderr)
				}
				payload := decodeReloadWarningsJSON(t, stdout)
				if value, present := payload["accepted_drift_count"]; present {
					t.Errorf("non-soft accepted_drift_count = %#v, want key absent", value)
				}
				reply.AcceptedDriftCount = nil
				code, absentStdout, stderr := runReload(reply, async, false, true)
				if code != 0 || stderr != "" || !bytes.Equal(stdout, absentStdout) {
					t.Errorf("synthetic non-soft count changed output: code=%d stderr=%q stdout=%s want=%s", code, stderr, stdout, absentStdout)
				}
			})
		}
	}
}

func TestLifecycleJSONOmitsReloadDriftCount(t *testing.T) {
	for _, command := range []string{"stop", "suspend", "supervisor reload"} {
		t.Run(command, func(t *testing.T) {
			var stdout bytes.Buffer
			if err := writeLifecycleActionJSON(&stdout, lifecycleActionJSON{Command: command, Action: "done"}); err != nil {
				t.Fatalf("write lifecycle JSON: %v", err)
			}
			payload := decodeReloadWarningsJSON(t, stdout.Bytes())
			if count, present := payload["accepted_drift_count"]; present {
				t.Errorf("%s accepted_drift_count = %#v, want key absent", command, count)
			}
		})
	}
}

func TestReloadResultSchemaAcceptedDriftCount(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	code, stdout, stderr := runReload(reloadControlReply{Outcome: reloadOutcomeApplied}, false, true, true)
	if code != 0 || stderr != "" {
		t.Fatalf("cmdReload = %d; stderr = %q", code, stderr)
	}
	payload := decodeReloadWarningsJSON(t, stdout)
	if payload["schema_version"] != "1" {
		t.Errorf("schema_version = %#v, want 1", payload["schema_version"])
	}
	for _, tc := range []struct {
		name    string
		value   any
		present bool
		valid   bool
	}{
		{"absent", nil, false, true},
		{"zero", 0, true, true},
		{"positive", 5, true, true},
		{"negative", -1, true, false},
		{"fractional", 0.5, true, false},
		{"string", "5", true, false},
		{"boolean", true, true, false},
		{"null", nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			delete(payload, "accepted_drift_count")
			if tc.present {
				payload["accepted_drift_count"] = tc.value
			}
			data, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal reload payload: %v", err)
			}
			err = validateJSONAgainstResultSchemaE([]string{"reload"}, data)
			if tc.valid && err != nil {
				t.Errorf("schema rejected accepted_drift_count %s: %v", tc.name, err)
			} else if !tc.valid && err == nil {
				t.Errorf("schema accepted accepted_drift_count=%#v, want rejection", tc.value)
			}
		})
	}
}

func TestReloadResultSchemaDescribesAcceptedDriftCount(t *testing.T) {
	raw, err := readBuiltinSchema([]string{"reload"}, jsonSchemaResultRole)
	if err != nil {
		t.Fatalf("read reload result schema: %v", err)
	}
	var schema struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Minimum     *int   `json:"minimum"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("decode reload result schema: %v", err)
	}
	field, present := schema.Properties["accepted_drift_count"]
	if !present {
		t.Fatal("reload result schema must declare optional accepted_drift_count")
	}
	if field.Type != "integer" || field.Minimum == nil || *field.Minimum != 0 {
		t.Errorf("accepted_drift_count schema = %+v, want integer with minimum 0", field)
	}
	for _, required := range schema.Required {
		if required == "accepted_drift_count" {
			t.Error("accepted_drift_count must remain optional")
		}
	}
	description := strings.ToLower(field.Description)
	if !strings.Contains(description, "not evaluated") || !strings.Contains(description, "async") || !strings.Contains(description, "accepted") {
		t.Errorf("description = %q, want absent/not evaluated and async accepted semantics", field.Description)
	}
}

func TestCmdReloadSoftCountFailureOutputUnchanged(t *testing.T) {
	runReload := reloadWarningsCLIFixture(t)
	count := 2
	for _, tc := range []struct {
		name   string
		reply  reloadControlReply
		stderr string
	}{
		{"failed", reloadControlReply{Outcome: reloadOutcomeFailed, Warnings: []string{"w"}, Error: "boom"}, "gc reload: warning: w\nboom\n"},
		{"busy", reloadControlReply{Outcome: reloadOutcomeBusy, Message: "controller is busy"}, "controller is busy\n"},
		{"timeout", reloadControlReply{Outcome: reloadOutcomeTimeout}, "gc reload: timeout\n"},
	} {
		for _, jsonOut := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_json=%t", tc.name, jsonOut), func(t *testing.T) {
				tc.reply.AcceptedDriftCount = &count
				code, stdout, stderr := runReload(tc.reply, false, true, jsonOut)
				if code != 1 || len(stdout) != 0 || stderr != tc.stderr {
					t.Errorf("cmdReload = %d stdout=%q stderr=%q, want exit 1, empty stdout, stderr=%q", code, stdout, stderr, tc.stderr)
				}
			})
		}
	}
}

func TestReloadCommandSoftJSONAcceptedDriftCount(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-count-")
	writeCityTOML(t, dir, "test", "test-agent")
	oldSend := sendReloadControlRequestHook
	t.Cleanup(func() { sendReloadControlRequestHook = oldSend })
	count := 0
	called := false
	sendReloadControlRequestHook = func(cityPath string, req reloadControlRequest) (reloadControlReply, error) {
		called = true
		if !samePath(cityPath, dir) || !req.Soft || !req.Wait {
			t.Fatalf("request = %s %+v, want selected city, soft and waited", cityPath, req)
		}
		return reloadControlReply{Outcome: reloadOutcomeApplied, AcceptedDriftCount: &count}, nil
	}
	var stdout, stderr bytes.Buffer
	cmd := newReloadCmd(&stdout, &stderr)
	cmd.SetArgs([]string{dir, "--soft", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("reload --soft --json: %v; stderr=%q", err, stderr.String())
	}
	if !called || stderr.Len() != 0 {
		t.Fatalf("hook called=%t stderr=%q, want called with empty stderr", called, stderr.String())
	}
	payload := decodeReloadWarningsJSON(t, stdout.Bytes())
	if value, present := payload["accepted_drift_count"]; !present || value != float64(0) {
		t.Errorf("accepted_drift_count = %#v (present=%t), want explicit zero", value, present)
	}
}

func TestReloadControlReplyOmitsAcceptedDriftCountByDefault(t *testing.T) {
	data, err := json.Marshal(reloadControlReply{})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(data), "accepted_drift_count") {
		t.Fatalf("zero-value reloadControlReply JSON = %s, want accepted_drift_count omitted", data)
	}
}

func TestCmdReloadAsyncExplicitTimeoutInvalid(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-flags-")
	writeCityTOML(t, dir, "test", "mayor")

	var stdout, stderr bytes.Buffer
	if code := cmdReload([]string{dir}, true, false, false, "30s", true, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdReload = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "--async and --timeout cannot be used together") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCmdReloadControllerUnavailableUsesRicherMessage(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-unavail-")
	writeCityTOML(t, dir, "test", "mayor")

	oldSend := sendReloadControlRequestHook
	oldUnavailable := reloadUnavailableMessageHook
	t.Cleanup(func() {
		sendReloadControlRequestHook = oldSend
		reloadUnavailableMessageHook = oldUnavailable
	})

	sendReloadControlRequestHook = func(string, reloadControlRequest) (reloadControlReply, error) {
		return reloadControlReply{}, controllerCommandError{
			op:           "connecting to controller",
			err:          errors.New("dial failed"),
			unavailable:  true,
			unresponsive: false,
		}
	}
	reloadUnavailableMessageHook = func(string) string {
		return "city failed to start under supervisor: fetching packs: auth denied"
	}

	var stdout, stderr bytes.Buffer
	if code := cmdReload([]string{dir}, false, false, false, "5s", true, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdReload = %d, want 1", code)
	}
	if got := strings.TrimSpace(stderr.String()); got != "gc reload: city failed to start under supervisor: fetching packs: auth denied: connecting to controller: dial failed" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestCmdReloadControllerUnresponsiveUsesRicherMessage(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-unresponsive-")
	writeCityTOML(t, dir, "test", "mayor")

	oldSend := sendReloadControlRequestHook
	oldUnavailable := reloadUnavailableMessageHook
	t.Cleanup(func() {
		sendReloadControlRequestHook = oldSend
		reloadUnavailableMessageHook = oldUnavailable
	})

	sendReloadControlRequestHook = func(string, reloadControlRequest) (reloadControlReply, error) {
		return reloadControlReply{}, controllerCommandError{
			op:           "reading response",
			err:          errors.New("i/o timeout"),
			unresponsive: true,
		}
	}
	reloadUnavailableMessageHook = func(string) string {
		return "controller is running but not responding"
	}

	var stdout, stderr bytes.Buffer
	if code := cmdReload([]string{dir}, false, false, false, "5s", true, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdReload = %d, want 1", code)
	}
	if got := strings.TrimSpace(stderr.String()); got != "gc reload: controller is running but not responding: reading response: i/o timeout" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestCmdReloadPreservesProtocolErrors(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-protocol-")
	writeCityTOML(t, dir, "test", "mayor")

	oldSend := sendReloadControlRequestHook
	oldUnavailable := reloadUnavailableMessageHook
	t.Cleanup(func() {
		sendReloadControlRequestHook = oldSend
		reloadUnavailableMessageHook = oldUnavailable
	})

	sendReloadControlRequestHook = func(string, reloadControlRequest) (reloadControlReply, error) {
		return reloadControlReply{}, errors.New("parsing response: invalid character 'o' in literal null")
	}
	reloadUnavailableMessageHook = func(string) string {
		return "city is still starting under supervisor"
	}

	var stdout, stderr bytes.Buffer
	if code := cmdReload([]string{dir}, false, false, false, "5s", true, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdReload = %d, want 1", code)
	}
	if got := strings.TrimSpace(stderr.String()); got != "gc reload: parsing response: invalid character 'o' in literal null" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestCmdReloadFailedReplyPrintsWarnings(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-failed-warnings-")
	writeCityTOML(t, dir, "test", "mayor")

	oldSend := sendReloadControlRequestHook
	oldUnavailable := reloadUnavailableMessageHook
	t.Cleanup(func() {
		sendReloadControlRequestHook = oldSend
		reloadUnavailableMessageHook = oldUnavailable
	})

	sendReloadControlRequestHook = func(string, reloadControlRequest) (reloadControlReply, error) {
		return reloadControlReply{
			Outcome: reloadOutcomeFailed,
			Warnings: []string{
				`workspace.install_agent_hooks redefined by "override.toml"`,
			},
			Error: "strict mode: 1 collision warning(s)",
		}, nil
	}
	reloadUnavailableMessageHook = func(string) string { return "" }

	var stdout, stderr bytes.Buffer
	if code := cmdReload([]string{dir}, false, false, false, "5s", true, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdReload = %d, want 1", code)
	}
	got := stderr.String()
	if !strings.Contains(got, `gc reload: warning: workspace.install_agent_hooks redefined by "override.toml"`) {
		t.Fatalf("stderr = %q, want warning detail", got)
	}
	if !strings.Contains(got, "strict mode: 1 collision warning(s)") {
		t.Fatalf("stderr = %q, want strict error", got)
	}
}

func TestHandleReloadSocketCmdAsyncAccepted(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck

	reloadReqCh := make(chan reloadRequest)
	done := make(chan struct{})
	go func() {
		handleReloadSocketCmd(server, `{"wait":false}`, reloadReqCh)
		close(done)
	}()

	req := <-reloadReqCh
	if req.wait {
		t.Fatal("req.wait = true, want false")
	}
	req.acceptedCh <- reloadControlReply{
		Outcome: reloadOutcomeAccepted,
		Message: "Reload requested.",
	}

	reply := readReloadSocketReply(t, client)
	if reply.Outcome != reloadOutcomeAccepted {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeAccepted)
	}
	if reply.Message != "Reload requested." {
		t.Fatalf("reply.Message = %q", reply.Message)
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "reload socket handler exiting after client close")
}

func TestHandleReloadSocketCmdPropagatesSoft(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck

	reloadReqCh := make(chan reloadRequest)
	done := make(chan struct{})
	go func() {
		handleReloadSocketCmd(server, `{"wait":false,"soft":true}`, reloadReqCh)
		close(done)
	}()

	req := <-reloadReqCh
	if !req.soft {
		t.Fatal("req.soft = false, want true")
	}
	req.acceptedCh <- reloadControlReply{
		Outcome: reloadOutcomeAccepted,
		Message: "Reload requested.",
	}

	reply := readReloadSocketReply(t, client)
	if reply.Outcome != reloadOutcomeAccepted {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeAccepted)
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "reload socket handler exiting after client close")
}

func TestHandleReloadSocketCmdAsyncIgnoresInvalidTimeout(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck

	reloadReqCh := make(chan reloadRequest)
	done := make(chan struct{})
	go func() {
		handleReloadSocketCmd(server, `{"wait":false,"timeout":"bad"}`, reloadReqCh)
		close(done)
	}()

	req := <-reloadReqCh
	if req.wait {
		t.Fatal("req.wait = true, want false")
	}
	if req.timeout != 0 {
		t.Fatalf("req.timeout = %s, want 0 for async request", req.timeout)
	}
	req.acceptedCh <- reloadControlReply{
		Outcome: reloadOutcomeAccepted,
		Message: "Reload requested.",
	}

	reply := readReloadSocketReply(t, client)
	if reply.Outcome != reloadOutcomeAccepted {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeAccepted)
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "reload socket handler exiting after client close")
}

func TestHandleReloadSocketCmdSyncTimeout(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck

	reloadReqCh := make(chan reloadRequest)
	done := make(chan struct{})
	go func() {
		handleReloadSocketCmd(server, `{"wait":true,"timeout":"20ms"}`, reloadReqCh)
		close(done)
	}()

	req := <-reloadReqCh
	req.acceptedCh <- reloadControlReply{
		Outcome: reloadOutcomeAccepted,
		Message: "Reload requested.",
	}

	reply := readReloadSocketReply(t, client)
	if reply.Outcome != reloadOutcomeTimeout {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeTimeout)
	}
	if !strings.Contains(reply.Message, "may still complete later") {
		t.Fatalf("reply.Message = %q", reply.Message)
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "reload socket handler exiting after client close")
}

func TestHandleReloadSocketCmdBusyOnAcceptTimeout(t *testing.T) {
	oldAccept := controllerReloadAcceptTimeout
	controllerReloadAcceptTimeout = 20 * time.Millisecond
	t.Cleanup(func() { controllerReloadAcceptTimeout = oldAccept })

	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck

	reloadReqCh := make(chan reloadRequest)

	done := make(chan struct{})
	go func() {
		handleReloadSocketCmd(server, `{"wait":false}`, reloadReqCh)
		close(done)
	}()

	reply := readReloadSocketReply(t, client)
	if reply.Outcome != reloadOutcomeBusy {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeBusy)
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "reload socket handler exiting after client close")
	select {
	case req := <-reloadReqCh:
		t.Fatalf("unexpected queued reload request after busy reply: %+v", req)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestHandleReloadSocketCmdWaitsForAcceptedAfterHandoff(t *testing.T) {
	oldAccept := controllerReloadAcceptTimeout
	controllerReloadAcceptTimeout = 200 * time.Millisecond
	t.Cleanup(func() { controllerReloadAcceptTimeout = oldAccept })

	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck

	reloadReqCh := make(chan reloadRequest)
	done := make(chan struct{})
	go func() {
		handleReloadSocketCmd(server, `{"wait":false}`, reloadReqCh)
		close(done)
	}()

	time.Sleep(180 * time.Millisecond)
	req := <-reloadReqCh
	time.Sleep(50 * time.Millisecond)
	req.acceptedCh <- reloadControlReply{
		Outcome: reloadOutcomeAccepted,
		Message: "Reload requested.",
	}

	reply := readReloadSocketReply(t, client)
	if reply.Outcome != reloadOutcomeAccepted {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeAccepted)
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "reload socket handler exiting after client close")
}

func TestControllerReloadAcceptTimeoutDefault(t *testing.T) {
	if controllerReloadAcceptTimeout != 60*time.Second {
		t.Fatalf("controllerReloadAcceptTimeout = %s, want 60s", controllerReloadAcceptTimeout)
	}
}

func TestReloadControlReadTimeoutAsyncOutlastsAcceptAndAckWindow(t *testing.T) {
	readTimeout, err := reloadControlReadTimeout(reloadControlRequest{Wait: false})
	if err != nil {
		t.Fatal(err)
	}
	if readTimeout <= 15*time.Second {
		t.Fatalf("async read timeout = %s, want above old 15s client deadline", readTimeout)
	}
	if wantMin := 2*controllerReloadAcceptTimeout + 5*time.Second; readTimeout <= wantMin {
		t.Fatalf("async read timeout = %s, want above controller window %s", readTimeout, wantMin)
	}
}

func TestReloadControlReadTimeoutWaitIncludesRequestedTimeout(t *testing.T) {
	oldAccept := controllerReloadAcceptTimeout
	controllerReloadAcceptTimeout = 20 * time.Millisecond
	t.Cleanup(func() { controllerReloadAcceptTimeout = oldAccept })

	readTimeout, err := reloadControlReadTimeout(reloadControlRequest{Wait: true, Timeout: "40ms"})
	if err != nil {
		t.Fatal(err)
	}
	want := 2*controllerReloadAcceptTimeout + 40*time.Millisecond + 10*time.Second
	if readTimeout != want {
		t.Fatalf("read timeout = %s, want %s", readTimeout, want)
	}
}

func TestSendReloadControlRequestNoChange(t *testing.T) {
	skipSlowCmdGCTest(t, "starts real Dolt lifecycle")
	sp := runtime.NewFake()

	var reconcileCount atomic.Int32
	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			if a.Implicit {
				continue
			}
			ds[a.Name] = TemplateParams{SessionName: a.Name, TemplateName: a.Name, Command: "echo hello"}
		}
		return DesiredStateResult{State: ds}
	}

	dir := shortSocketTempDir(t, "gc-reload-no-change-")
	cleanupManagedDoltTestCity(t, dir)
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	tomlPath := writeCityTOML(t, dir, "test", "mayor")
	cfg, prov, err := loadCityConfigWithBuiltinPacks(dir)
	if err != nil {
		t.Fatal(err)
	}
	applyFeatureFlags(cfg)
	configRev := config.Revision(osFS{}, prov, cfg, dir)

	var stdout, stderr bytes.Buffer
	done := make(chan struct{})
	go func() {
		runController(dir, nil, tomlPath, cfg, configRev, buildFn, nil, sp, nil, nil, nil, nil, 0, events.Discard, nil, &stdout, &stderr)
		close(done)
	}()
	t.Cleanup(func() {
		tryStopController(dir, &bytes.Buffer{})
		select {
		case <-done:
		case <-time.After(hangBudget):
			// Best-effort: give up silently rather than fail the test; no
			// awaitClose/awaitCond substitute preserves that silent-timeout
			// semantic, so only the literal is upgraded to the shared budget.
		}
	})

	waitForController(t, dir)
	awaitCond(t, func() bool { return reconcileCount.Load() >= 1 }, "initial reconcile")

	reply, err := sendReloadControlRequest(dir, reloadControlRequest{Wait: true, Timeout: "1s"})
	if err != nil {
		t.Fatalf("sendReloadControlRequest: %v", err)
	}
	if reply.Outcome != reloadOutcomeNoChange {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeNoChange)
	}
	if reply.Message != "No config changes detected." {
		t.Fatalf("reply.Message = %q", reply.Message)
	}
	// The fixture intentionally uses [[agent]] which now emits a loud v1
	// surface deprecation warning at every config load. That warning is
	// not what this test guards — filter it out so the assertion still
	// reflects "no other warnings".
	if other := warningsWithoutV1Surfaces(reply.Warnings); len(other) != 0 {
		t.Fatalf("reply.Warnings = %v, want none (besides v1-surface deprecations)", other)
	}
}

func TestReloadConfigTracedRescansOrdersWhenConfigRevisionUnchanged(t *testing.T) {
	skipSlowCmdGCTest(t, "starts real Dolt lifecycle")
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "")

	dir := shortSocketTempDir(t, "gc-reload-orders-dynamic-")
	disableManagedDoltRecoveryForTest(t)
	cleanupManagedDoltTestCity(t, dir)
	tomlPath := filepath.Join(dir, "city.toml")
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("[pack]\nname = \"test\"\nschema = 1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pack.toml): %v", err)
	}

	result, err := tryReloadConfig(tomlPath, "test", dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := result.Cfg
	applyFeatureFlags(cfg)
	// Boot the bead lifecycle as the supervisor does before a runtime exists:
	// reload refuses a city whose store was never initialized.
	if err := startBeadsLifecycle(dir, "test", cfg, io.Discard); err != nil {
		t.Fatalf("boot bead lifecycle: %v", err)
	}
	var stdout, stderr bytes.Buffer
	initialOrders, err := scanOrderSetSnapshotFS(fsys.OSFS{}, dir, cfg, &stderr, "test")
	if err != nil {
		t.Fatalf("initial order scan: %v", err)
	}
	cr := &CityRuntime{
		bootCityStore:      recordCityStore(dir),
		cityPath:           dir,
		cityName:           "test",
		configName:         "test",
		tomlPath:           tomlPath,
		configRev:          result.Revision,
		cfg:                cfg,
		sp:                 runtime.NewFake(),
		dops:               newDrainOps(runtime.NewFake()),
		od:                 buildOrderDispatcherFromOrderSet(nil, dir, cfg, initialOrders.Orders, events.Discard, &stderr),
		orderSet:           initialOrders.Orders,
		orderSetSignature:  initialOrders.Signature,
		orderRescanEnabled: true,
		rec:                events.Discard,
		stdout:             &stdout,
		stderr:             &stderr,
		logPrefix:          "gc test",
	}
	lastProviderName := cfg.Session.Provider

	ordersDir := filepath.Join(dir, "orders")
	if err := os.MkdirAll(ordersDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orderPath := filepath.Join(ordersDir, "dynamic-tick.toml")
	if err := os.WriteFile(orderPath, []byte(`
[order]
exec = "true"
trigger = "cron"
schedule = "*/1 * * * *"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, dir, nil, reloadSourceManual)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("add reply.Outcome = %q, want %q; message=%q stderr=%q",
			reply.Outcome, reloadOutcomeApplied, reply.Message, stderr.String())
	}
	if strings.Contains(reply.Message, "No config changes detected") {
		t.Fatalf("add reply.Message = %q, should not report no change", reply.Message)
	}
	if !memoryDispatcherHasOrder(cr.od, "dynamic-tick") {
		t.Fatalf("dispatcher orders after add missing dynamic-tick")
	}

	if err := os.Remove(orderPath); err != nil {
		t.Fatal(err)
	}
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, dir, nil, reloadSourceManual)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("remove reply.Outcome = %q, want %q; message=%q stderr=%q",
			reply.Outcome, reloadOutcomeApplied, reply.Message, stderr.String())
	}
	if memoryDispatcherHasOrder(cr.od, "dynamic-tick") {
		t.Fatalf("dispatcher orders after removal still contain dynamic-tick")
	}
	if !strings.Contains(stderr.String(), "orders reloaded: removed dynamic-tick") {
		t.Fatalf("stderr = %q, want removal log", stderr.String())
	}

	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, dir, nil, reloadSourceManual)
	if reply.Outcome != reloadOutcomeNoChange {
		t.Fatalf("quiet reply.Outcome = %q, want %q; message=%q stderr=%q",
			reply.Outcome, reloadOutcomeNoChange, reply.Message, stderr.String())
	}
	if reply.Message != "No config changes detected." {
		t.Fatalf("quiet reply.Message = %q", reply.Message)
	}
}

func memoryDispatcherHasOrder(od orderDispatcher, name string) bool {
	m, ok := od.(*memoryOrderDispatcher)
	if !ok {
		return false
	}
	for _, a := range m.aa {
		if a.Name == name {
			return true
		}
	}
	return false
}

// warningsWithoutV1Surfaces filters out warnings produced by
// config.DetectLegacyV1Surfaces so existing tests whose fixtures use
// the deprecated v1 surfaces continue to assert on the non-v1 set.
func warningsWithoutV1Surfaces(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, w := range in {
		if config.IsLegacyV1SurfaceWarning(w) {
			continue
		}
		out = append(out, w)
	}
	return out
}

func TestSendReloadControlRequestInvalidConfig(t *testing.T) {
	skipSlowCmdGCTest(t, "starts real Dolt lifecycle")
	sp := runtime.NewFake()

	var reconcileCount atomic.Int32
	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			if a.Implicit {
				continue
			}
			ds[a.Name] = TemplateParams{SessionName: a.Name, TemplateName: a.Name, Command: "echo hello"}
		}
		return DesiredStateResult{State: ds}
	}

	dir := shortSocketTempDir(t, "gc-reload-invalid-")
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	tomlPath := writeCityTOML(t, dir, "test", "mayor")
	disableManagedDoltRecoveryForTest(t)
	cleanupManagedDoltTestCity(t, dir)
	cfg, prov, err := loadCityConfigWithBuiltinPacks(dir)
	if err != nil {
		t.Fatal(err)
	}
	applyFeatureFlags(cfg)
	var stdout, stderr bytes.Buffer
	allOrders, err := scanAllOrders(dir, cfg, &stderr, "gc reload test")
	if err != nil {
		t.Fatal(err)
	}
	for _, order := range allOrders {
		cfg.Orders.Skip = append(cfg.Orders.Skip, order.Name)
	}
	configRev := config.Revision(osFS{}, prov, cfg, dir)

	done := make(chan struct{})
	go func() {
		runController(dir, nil, tomlPath, cfg, configRev, buildFn, nil, sp, nil, nil, nil, nil, 30*time.Second, events.Discard, nil, &stdout, &stderr)
		close(done)
	}()
	t.Cleanup(func() {
		tryStopController(dir, &bytes.Buffer{})
		select {
		case <-done:
		case <-time.After(hangBudget):
			// Best-effort: give up silently rather than fail the test; no
			// awaitClose/awaitCond substitute preserves that silent-timeout
			// semantic, so only the literal is upgraded to the shared budget.
		}
	})

	waitForController(t, dir)
	awaitCond(t, func() bool { return reconcileCount.Load() >= 1 }, "initial reconcile")

	if err := os.WriteFile(tomlPath, []byte("[[[ bad toml"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdoutBeforeInvalid := stdout.String()
	var reply reloadControlReply
	deadline := time.After(45 * time.Second)
	for {
		reply, err = sendReloadControlRequest(dir, reloadControlRequest{Wait: true, Timeout: "30s"})
		if err != nil {
			t.Fatalf("sendReloadControlRequest: %v", err)
		}
		if reply.Outcome != reloadOutcomeBusy {
			break
		}
		if strings.Contains(stderr.String(), "config reload") {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("reload stayed busy; last reply = %+v", reply)
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	switch {
	case reply.Outcome == reloadOutcomeBusy:
		if !strings.Contains(stderr.String(), "config reload") {
			t.Fatalf("busy reload did not produce invalid config error; stderr=%q", stderr.String())
		}
	case reply.Outcome != reloadOutcomeFailed:
		t.Fatalf("reply.Outcome = %q, want %q; stdout=%q stderr=%q",
			reply.Outcome, reloadOutcomeFailed, stdout.String(), stderr.String())
	case !strings.Contains(reply.Error, "parsing city.toml"):
		t.Fatalf("reply.Error = %q", reply.Error)
	}
	if strings.Contains(strings.TrimPrefix(stdout.String(), stdoutBeforeInvalid), "Config reloaded:") {
		t.Fatalf("stdout unexpectedly contains reload success: %q", stdout.String())
	}
}

func readReloadSocketReply(t *testing.T, conn net.Conn) reloadControlReply {
	t.Helper()
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			t.Fatalf("read reply: %v", err)
		}
		t.Fatal("read reply: connection closed")
	}
	var reply reloadControlReply
	if err := json.Unmarshal(scanner.Bytes(), &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	return reply
}

func TestSupervisorCityInfoMatchesNormalizedPath(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())

	realDir := shortSocketTempDir(t, "gc-reload-supervisor-real-")
	linkDir := filepath.Join(t.TempDir(), "city-link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Dir(supervisor.RegistryPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(realDir, "test"); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/cities" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		payload := map[string]any{
			"items": []api.CityInfo{{
				Name:   "test",
				Path:   linkDir,
				Status: "starting_agents",
			}},
		}
		if err := json.NewEncoder(w).Encode(payload); err != nil {
			t.Fatalf("encode cities: %v", err)
		}
	}))
	defer server.Close()

	oldAlive := supervisorAliveHook
	oldBaseURL := supervisorAPIBaseURLHook
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorAPIBaseURLHook = oldBaseURL
	})
	supervisorAliveHook = func() int { return 4242 }
	supervisorAPIBaseURLHook = func() (string, error) { return server.URL, nil }

	info, ok := supervisorCityInfo(realDir)
	if !ok {
		t.Fatal("supervisorCityInfo returned ok=false")
	}
	if info.Path != linkDir {
		t.Fatalf("info.Path = %q, want %q", info.Path, linkDir)
	}
}

func TestReloadConfigTracedRebuildsProviderWhenPackRuntimeCommandChanges(t *testing.T) {
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_SESSION", "")

	dir := shortSocketTempDir(t, "gc-reload-rt-decl-")
	disableManagedDoltRecoveryForTest(t)
	cleanupManagedDoltTestCity(t, dir)

	packDir := filepath.Join(dir, "packs", "rtpack")
	scriptsDir := filepath.Join(packDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	opsA := filepath.Join(t.TempDir(), "a.log")
	opsB := filepath.Join(t.TempDir(), "b.log")
	writeProbeScript := func(name, marker string) {
		t.Helper()
		script := fmt.Sprintf("#!/bin/sh\necho \"$1\" >> %q\ncase \"$1\" in is-running) echo false ;; *) exit 2 ;; esac\n", marker)
		if err := os.WriteFile(filepath.Join(scriptsDir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeProbeScript("a.sh", opsA)
	writeProbeScript("b.sh", opsB)

	writePackTOML := func(command string) {
		t.Helper()
		packToml := fmt.Sprintf("[pack]\nname = \"rtpack\"\nschema = 1\n\n[runtimes.rtprov]\ncommand = %q\n", command)
		if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte(packToml), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writePackTOML("scripts/a.sh")

	tomlPath := filepath.Join(dir, "city.toml")
	cityToml := "[workspace]\nname = \"test\"\n\n[imports.rtpack]\nsource = \"packs/rtpack\"\n\n[session]\nprovider = \"rtprov\"\n"
	if err := os.WriteFile(tomlPath, []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := tryReloadConfig(tomlPath, "test", dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := result.Cfg
	applyFeatureFlags(cfg)
	// Boot the bead lifecycle as the supervisor does before a runtime exists:
	// reload refuses a city whose store was never initialized.
	if err := startBeadsLifecycle(dir, "test", cfg, io.Discard); err != nil {
		t.Fatalf("boot bead lifecycle: %v", err)
	}
	var stdout, stderr bytes.Buffer
	cr := &CityRuntime{
		bootCityStore: recordCityStore(dir),
		cityPath:      dir,
		cityName:      "test",
		configName:    "test",
		tomlPath:      tomlPath,
		configRev:     result.Revision,
		cfg:           cfg,
		sp:            runtime.NewFake(),
		dops:          newDrainOps(runtime.NewFake()),
		rec:           events.Discard,
		stdout:        &stdout,
		stderr:        &stderr,
		logPrefix:     "gc test",
	}
	// The reload restarts the config watcher; stop it with the test.
	t.Cleanup(cr.stopConfigWatcher)
	lastProviderName := cfg.Session.Provider

	// Same selection name, different declared command. The exec proxy
	// binds the command at construction time, so the reload must rebuild
	// the provider — otherwise every session op keeps forking the old
	// executable until a controller restart.
	writePackTOML("scripts/b.sh")

	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, dir, nil, reloadSourceManual)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q, want %q; message=%q error=%q stderr=%q",
			reply.Outcome, reloadOutcomeApplied, reply.Message, reply.Error, stderr.String())
	}
	cr.sp.IsRunning("probe")
	if _, err := os.Stat(opsB); err != nil {
		t.Fatalf("provider still bound to the old executable after reload: %v\nstdout:\n%s", err, stdout.String())
	}
	if _, err := os.Stat(opsA); err == nil {
		data, _ := os.ReadFile(opsA)
		t.Fatalf("old executable still invoked after reload: ops=%q", data)
	}
}
