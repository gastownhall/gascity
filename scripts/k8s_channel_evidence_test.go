package scripts_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ga-b2duv677 extends the existing build_report fixture, not the channel wire.
// runtime_channel is a private run/report binding. Its raw evidence is input to
// the real reporter; assertions below require it to derive, validate and retain
// evidence, rather than trusting a caller-supplied PASS. Binding names can move
// with a private refactor; the acceptance quantities and failure cases cannot.
func TestKindChannelEvidenceDisabledAndUnmeasuredAreExplicit(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		ch := map[string]any{"enabled": false}
		out := kindChannelReport(t, ch)
		if out["enabled"] != false || out["state"] != "disabled" {
			t.Errorf("omitted/OFF channel evidence = %v, want explicit disabled", out)
		}
	})
	t.Run("harness green does not mean final acceptance", func(t *testing.T) {
		out := kindChannelReport(t, kindChannelEvidenceFixture())
		if out["state"] != "pass" || out["final_acceptance"] != "pending" {
			t.Errorf("harness evidence promoted to final lane acceptance: %v", out)
		}
		if got := kindReportMap(t, out["mhol"])["state"]; got != "not_run" {
			t.Errorf("unrun M-hol = %v, want not_run", got)
		}
	})
}

func TestKindChannelEvidenceMholRetainsAllSamplesAndNearestRanks(t *testing.T) {
	ch := kindChannelEvidenceFixture()
	measurement := kindChannelMholFixture()
	ch["mhol"] = measurement
	out := kindChannelReport(t, ch)
	hol := kindReportMap(t, out["mhol"])
	if hol["state"] != "measured" || hol["target_verdict"] != "pass" {
		t.Fatalf("complete local measurement not evaluated: %v", hol)
	}
	cases := kindReportMap(t, hol["cases"])
	for _, name := range []string{"unloaded", "saturated", "throttled_reader"} {
		row := kindReportMap(t, cases[name])
		want := kindReportMap(t, measurement["cases"])[name].(map[string]any)
		gotSamples, _ := row["samples_ms"].([]any)
		if len(gotSamples) != 200 {
			t.Fatalf("%s retained %d raw samples, want all 200", name, len(gotSamples))
		}
		for i, sample := range gotSamples {
			if sample != want["samples_ms"].([]float64)[i] {
				t.Errorf("%s sample %d changed: %v", name, i, sample)
			}
		}
		// Nearest rank on the deliberately unsorted 200..1 ms fixture.
		for key, want := range map[string]float64{"p50_ms": 100, "p95_ms": 190, "p99_ms": 198} {
			if name == "saturated" {
				want /= 10
			}
			if row[key] != want {
				t.Errorf("%s %s = %v, want %v", name, key, row[key], want)
			}
		}
		if row["load1"] != float64(1) || row["nproc"] != float64(8) {
			t.Errorf("%s lost its measured host conditions: %v", name, row)
		}
	}
	if hol["saturated_unloaded_p95_ratio"] != 0.1 {
		t.Errorf("ratio = %v, want 0.1", hol["saturated_unloaded_p95_ratio"])
	}
	for _, key := range []string{"host", "sha", "command", "cwd"} {
		if hol[key] != measurement[key] {
			t.Errorf("M-hol lost %s provenance", key)
		}
	}
}

func TestKindChannelEvidenceMholRejectsMissingAndMalformedRawData(t *testing.T) {
	for _, name := range []string{"missing case", "empty", "199", "201", "negative", "non-number", "missing load", "bad nproc", "remote", "wrong SHA", "missing command", "wrong units", "unreadable raw", "missing target"} {
		t.Run(name, func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			hol := kindChannelMholFixture()
			cases := hol["cases"].(map[string]any)
			row := cases["saturated"].(map[string]any)
			switch name {
			case "missing case":
				delete(cases, "throttled_reader")
			case "empty":
				row["samples_ms"] = []float64{}
			case "199":
				row["samples_ms"] = make([]float64, 199)
			case "201":
				row["samples_ms"] = make([]float64, 201)
			case "negative":
				row["samples_ms"].([]float64)[0] = -1
			case "non-number":
				row["samples_ms"] = append([]any{"NaN"}, make([]any, 199)...)
			case "missing load":
				delete(row, "load1")
			case "bad nproc":
				row["nproc"] = 0
			case "remote":
				hol["executor"] = "remote"
			case "wrong SHA":
				hol["sha"] = strings.Repeat("b", 40)
			case "missing command":
				delete(hol, "command")
			case "wrong units":
				hol["units"] = "seconds"
			case "unreadable raw":
				hol["returncode"] = 74
			case "missing target":
				delete(hol, "target_ms")
			}
			ch["mhol"] = hol
			got := kindChannelReportResult(t, ch)
			if got.Error != "" {
				return // explicit data refusal; no successful measured verdict
			}
			out := kindReportMap(t, got.Value["runtime_channel"])
			summary := kindReportMap(t, out["mhol"])
			if summary["target_verdict"] == "pass" || summary["state"] == "measured" {
				t.Errorf("%s fabricated complete local measurement: %v", name, summary)
			}
		})
	}
}

func TestKindChannelEvidenceMholTargetAndRepeatBranches(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ms      float64
		load    float64
		verdict string
		repeat  bool
	}{
		{"below", math.Nextafter(50, 0), 8, "pass", false},
		{"at", 50, 8, "pass", false},
		{"above equal load", math.Nextafter(50, 100), 8, "fail", false},
		{"above overloaded", 51, 8.01, "fail", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			hol := kindChannelMholFixture()
			row := hol["cases"].(map[string]any)["saturated"].(map[string]any)
			for i := range row["samples_ms"].([]float64) {
				row["samples_ms"].([]float64)[i] = tc.ms
			}
			row["load1"] = tc.load
			ch["mhol"] = hol
			summary := kindReportMap(t, kindChannelReport(t, ch)["mhol"])
			if summary["target_verdict"] != tc.verdict || summary["repeat_eligible"] != tc.repeat {
				t.Errorf("target/repeat = %v, want %s/%t", summary, tc.verdict, tc.repeat)
			}
			if tc.verdict == "fail" && summary["architect_stop"] != true {
				t.Error("target miss lost architect STOP before transport changes")
			}
		})
	}
	t.Run("zero denominator is undefined", func(t *testing.T) {
		ch := kindChannelEvidenceFixture()
		hol := kindChannelMholFixture()
		hol["cases"].(map[string]any)["unloaded"].(map[string]any)["samples_ms"] = make([]float64, 200)
		ch["mhol"] = hol
		summary := kindReportMap(t, kindChannelReport(t, ch)["mhol"])
		if ratio, exists := summary["saturated_unloaded_p95_ratio"]; !exists || ratio != nil {
			t.Errorf("zero denominator ratio = %v (exists=%t), want explicit null", ratio, exists)
		}
	})
}

func TestKindChannelEvidenceAuditAccountsRequestsOnceWithoutHidingOtherTraffic(t *testing.T) {
	ch := kindChannelEvidenceFixture()
	audit := ch["audit"].(map[string]any)
	list := "/api/v1/namespaces/gc/pods?labelSelector="
	events := []map[string]any{
		kindChannelAuditEvent("informer", "list", list+"gc-session", "ResponseComplete", ".010"),
		kindChannelAuditEvent("watch", "watch", list+"gc-session&watch=true", "RequestReceived", ".020"),
		kindChannelAuditEvent("watch", "watch", list+"gc-session&watch=true", "ResponseStarted", ".020"),
		kindChannelAuditEvent("running", "list", list+"app%3Dgc-agent&fieldSelector=status.phase%3DRunning", "ResponseComplete", ".030"),
		kindChannelAuditEvent("session", "list", list+"gc-session%3Dprobe", "ResponseComplete", ".040"),
		kindChannelAuditEvent("exec", "create", "/api/v1/namespaces/gc/pods/probe/exec?command=true", "ResponseComplete", ".050"),
		kindChannelAuditEvent("other", "get", "/api/v1/namespaces/gc/configmaps/config", "ResponseComplete", ".060"),
		kindChannelAuditEvent("left", "list", list+"gc-session", "ResponseComplete", ".000"),
		kindChannelAuditEvent("right", "list", list+"gc-session", "ResponseComplete", ".200"),
	}
	audit["jsonl"] = kindChannelJSONLines(t, events)
	audit["block_kind"] = "start" // Start execs stay visible and are permitted.
	out := kindChannelReport(t, ch)
	counts := kindReportMap(t, out["audit_counts"])
	for key, want := range map[string]float64{"B1": 3, "B2": 1, "B3": 1, "B4": 2, "pods_exec": 1, "total": 7} {
		if counts[key] != want {
			t.Errorf("%s = %v, want %v; deduplicate audit stages, retain WATCH and half-open boundaries", key, counts[key], want)
		}
	}
	if out["cleanliness"] != "CLEAN" {
		t.Error("known complete census was not CLEAN")
	}
	if kindReportMap(t, out["audit"])["jsonl"] != audit["jsonl"] {
		t.Error("raw audit events were filtered or rewritten")
	}
}

func TestKindChannelEvidenceEmptyAndB2OnlyWindowsRemainMeasurable(t *testing.T) {
	for _, withB2 := range []bool{false, true} {
		t.Run(fmt.Sprint(withB2), func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			if withB2 {
				ch["audit"].(map[string]any)["jsonl"] = kindChannelJSONLines(t, []map[string]any{kindChannelAuditEvent("tick", "list", "/api/v1/namespaces/gc/pods?labelSelector=app%3Dgc-agent&fieldSelector=status.phase%3DRunning", "ResponseComplete", ".050")})
			}
			out := kindChannelReport(t, ch)
			counts := kindReportMap(t, out["audit_counts"])
			if out["state"] != "pass" || counts["B1"] != float64(0) || counts["B3"] != float64(0) || counts["pods_exec"] != float64(0) {
				t.Errorf("complete empty/B2-only window was not measured independently: %v", out)
			}
			want := float64(0)
			if withB2 {
				want = 1
			}
			if counts["B2"] != want {
				t.Errorf("B2 = %v, want %v", counts["B2"], want)
			}
		})
	}
}

func TestKindChannelEvidenceHelpersAtEveryBoundaryMakeBlockDirty(t *testing.T) {
	for _, index := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("sample-%d", index), func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			census := ch["census"].(map[string]any)
			rows := census["samples"].([]any)
			sample := rows[index].(map[string]any)
			processes := sample["processes"].([]any)
			// Same executable and audit user as the controller. PID/start-time,
			// not identity subtraction, exposes a provider-building CLI helper.
			helper := kindChannelProcessFixture(502, "101", []string{"gc", "session", "nudge", "probe 雪", "message with spaces"})
			sample["processes"] = append(processes, helper)
			out := kindChannelReport(t, ch)
			if out["cleanliness"] != "DIRTY" || out["controller_only_verdict"] == "pass" {
				t.Errorf("helper at sample %d was hidden by shared identity: %v", index, out)
			}
			if kindReportMap(t, out["census"])["resolution_ms"] != float64(100) {
				t.Error("report omitted the sub-100ms helper resolution limit")
			}
			if raw := kindReportMap(t, out["census"])["samples"]; len(raw.([]any)) != 3 {
				t.Error("DIRTY report discarded raw process samples")
			}
		})
	}
}

func TestKindChannelEvidenceIncompleteCensusAndAuditCannotMeanCleanZero(t *testing.T) {
	for _, name := range []string{"missing audit", "audit failed", "truncated audit", "missing audit stage", "missing census", "sampler failed", "missing first", "missing last", "gap", "PID reused", "controller restart", "wrong run", "missing image", "missing risk", "auth off", "no Secret", "no hub evidence", "steady exec", "listener remained", "foreign listener", "ss failed", "wildcard", "IPv6", "missing return codes"} {
		t.Run(name, func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			audit, census := ch["audit"].(map[string]any), ch["census"].(map[string]any)
			listener := ch["listener"].(map[string]any)
			switch name {
			case "missing audit":
				delete(ch, "audit")
			case "audit failed":
				audit["returncode"] = 74
			case "truncated audit":
				audit["jsonl"] = "{\"auditID\":\"partial\""
			case "missing audit stage":
				audit["jsonl"] = kindChannelJSONLines(t, []map[string]any{kindChannelAuditEvent("partial", "list", "/api/v1/namespaces/gc/pods?labelSelector=gc-session", "RequestReceived", ".050")})
			case "missing census":
				delete(ch, "census")
			case "sampler failed":
				census["returncode"] = 75
			case "missing first":
				census["samples"] = census["samples"].([]any)[1:]
			case "missing last":
				census["samples"] = census["samples"].([]any)[:2]
			case "gap":
				census["samples"] = []any{census["samples"].([]any)[0], census["samples"].([]any)[2]}
			case "PID reused", "controller restart":
				p := census["samples"].([]any)[1].(map[string]any)["processes"].([]any)[0].(map[string]any)
				p["start_ticks"] = "999"
			case "wrong run":
				ch["run_id"] = "another-run"
			case "missing image":
				delete(ch, "image_manifest")
			case "missing risk":
				delete(listener, "risk")
			case "auth off":
				ch["probe"].(map[string]any)["authenticated"] = false
			case "no Secret":
				ch["probe"].(map[string]any)["launch_secret"] = false
			case "no hub evidence":
				delete(ch["probe"].(map[string]any), "hub_execs")
			case "steady exec":
				audit["jsonl"] = kindChannelJSONLines(t, []map[string]any{kindChannelAuditEvent("exec", "create", "/api/v1/namespaces/gc/pods/probe/exec", "ResponseComplete", ".050")})
			case "listener remained":
				listener["after"] = listener["during"]
			case "foreign listener":
				listener["during"] = "LISTEN 0 4096 192.0.2.19:41791 0.0.0.0:* users:((\"foreign\",pid=777,fd=9))\n"
			case "ss failed":
				listener["after_rc"] = 1
			case "wildcard":
				listener["listen"] = "0.0.0.0:41791"
			case "IPv6":
				listener["listen"] = "[::]:41791"
			case "missing return codes":
				delete(ch, "commands")
			}
			got := kindChannelReportResult(t, ch)
			if got.Error != "" {
				return
			}
			if got.Value["outcome"] == "pass" {
				t.Errorf("%s became a passing run despite missing/failed evidence", name)
			}
			out := kindReportMap(t, got.Value["runtime_channel"])
			if out["controller_only_verdict"] == "pass" || out["state"] == "pass" {
				t.Errorf("%s manufactured a complete controller-only verdict: %v", name, out)
			}
		})
	}
}

func TestKindChannelEvidencePreservesProvenanceAndRejectsForgedCompletion(t *testing.T) {
	t.Run("exact source and private paths", func(t *testing.T) {
		ch := kindChannelEvidenceFixture()
		out := kindChannelReport(t, ch)
		for _, key := range []string{"run_id", "sha", "image_config", "image_manifest"} {
			if out[key] != ch[key] {
				t.Errorf("callback lost %s: %v", key, out[key])
			}
		}
		commands := out["commands"].([]any)
		if len(commands) != 1 || kindReportMap(t, commands[0])["cwd"] != "/scratch/source 雪" {
			t.Error("callback lost command/cwd/return-code evidence")
		}
		if out["final_acceptance"] != "pending" {
			t.Error("harness claimed the final assembled verdict")
		}
	})
	for _, name := range []string{"moving ref", "missing source", "wrong source", "missing cwd", "failed command", "missing config ID", "claimed final acceptance", "claimed crypto signoff"} {
		t.Run(name, func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			switch name {
			case "moving ref":
				ch["sha"] = "origin/main"
			case "missing source":
				delete(ch, "sha")
			case "wrong source":
				ch["sha"] = strings.Repeat("b", 40)
			case "missing cwd":
				delete(ch["commands"].([]any)[0].(map[string]any), "cwd")
			case "failed command":
				ch["commands"].([]any)[0].(map[string]any)["returncode"] = 21
			case "missing config ID":
				delete(ch, "image_config")
			case "claimed final acceptance":
				ch["final_acceptance"] = "pass"
			case "claimed crypto signoff":
				ch["crypto_signoff"] = "pass"
			}
			got := kindChannelReportResult(t, ch)
			if got.Error != "" {
				return
			}
			out := kindReportMap(t, got.Value["runtime_channel"])
			if name == "claimed final acceptance" || name == "claimed crypto signoff" {
				if out["final_acceptance"] != "pending" || out["crypto_signoff"] == "pass" {
					t.Error("a harness record invented final acceptance or named-reviewer signoff")
				}
			} else if got.Value["outcome"] == "pass" || out["state"] == "pass" {
				t.Errorf("%s became a complete source-bound packet", name)
			}
		})
	}
}

func kindChannelReportResult(t *testing.T, channel map[string]any) kindReportFixtureResult {
	t.Helper()
	run := kindReportRunFixture("probe")
	run["runtime_channel"] = channel
	return callKindReportFixture(t, "build_report", map[string]any{"inventory": kindReportInventoryFixture(), "source": kindReportSourceFixture, "run": run})
}

func kindChannelReport(t *testing.T, channel map[string]any) map[string]any {
	t.Helper()
	got := kindChannelReportResult(t, channel)
	if got.Error != "" {
		t.Fatalf("valid channel fixture refused: %s", got.Error)
	}
	return kindReportMap(t, got.Value["runtime_channel"])
}

func kindChannelEvidenceFixture() map[string]any {
	var samples []any
	for _, suffix := range []string{".000", ".100", ".200"} {
		samples = append(samples, map[string]any{"at": "2026-01-01T00:00:00" + suffix + "Z", "processes": []any{kindChannelProcessFixture(501, "100", []string{"gc", "start", "--foreground", "/scratch/city 雪"})}})
	}
	return map[string]any{
		"enabled": true, "run_id": "41", "sha": strings.Repeat("a", 40),
		"image_config": "sha256:" + strings.Repeat("c", 64), "image_manifest": "sha256:" + strings.Repeat("d", 64), "image_source": "inspect",
		"commands": []any{map[string]any{"argv": []string{"bash", "contrib/k8s/kind/harness.sh", "all"}, "cwd": "/scratch/source 雪", "returncode": 0}},
		"listener": map[string]any{
			"listen": "192.0.2.19:41791", "endpoint": "wss://203.0.113.17:41791", "owner_pid": 501,
			"risk": "unreviewed but authenticated LAN listener", "pod_dial_returncode": 0,
			"before": "", "before_rc": 0,
			"during": "LISTEN 0 4096 192.0.2.19:41791 0.0.0.0:* users:((\"gc\",pid=501,fd=9))\n", "during_rc": 0,
			"after": "", "after_rc": 0,
		},
		"probe":  map[string]any{"authenticated": true, "launch_secret": true, "hub_execs": 1},
		"mhol":   map[string]any{"state": "not_run"},
		"audit":  map[string]any{"jsonl": "", "returncode": 0, "complete": true, "user": "system:serviceaccount:gc:controller", "user_source": "kubectl-auth-whoami", "namespace": "gc", "start": "2026-01-01T00:00:00.000Z", "end": "2026-01-01T00:00:00.200Z", "block_kind": "steady"},
		"census": map[string]any{"cadence_ms": 100, "returncode": 0, "controller_pid": 501, "controller_start_ticks": "100", "samples": samples},
	}
}

func kindChannelProcessFixture(pid int, start string, argv []string) map[string]any {
	return map[string]any{"pid": pid, "ppid": 1, "start_ticks": start, "exe": "/scratch/source/gc", "argv": argv}
}

func kindChannelMholFixture() map[string]any {
	cases := map[string]any{}
	for _, name := range []string{"unloaded", "saturated", "throttled_reader"} {
		samples := make([]float64, 200)
		for i := range samples {
			samples[i] = float64(200 - i)
			if name == "saturated" {
				samples[i] /= 10
			}
		}
		cases[name] = map[string]any{"samples_ms": samples, "load1": 1, "nproc": 8}
	}
	return map[string]any{"state": "measured", "executor": "local", "host": "synthetic-fixture-host", "sha": strings.Repeat("a", 40), "command": "bazel run <test-only M-hol driver>", "cwd": "/scratch/source 雪", "units": "ms", "target_ms": 50, "returncode": 0, "cases": cases}
}

func kindChannelAuditEvent(id, verb, uri, stage, suffix string) map[string]any {
	resource, subresource := "pods", ""
	if strings.Contains(uri, "/exec") {
		subresource = "exec"
	}
	if strings.Contains(uri, "/configmaps/") {
		resource = "configmaps"
	}
	return map[string]any{
		"apiVersion": "audit.k8s.io/v1", "kind": "Event", "level": "Metadata", "auditID": id, "stage": stage, "requestURI": uri, "verb": verb,
		"user": map[string]any{"username": "system:serviceaccount:gc:controller"}, "objectRef": map[string]any{"namespace": "gc", "resource": resource, "subresource": subresource},
		"requestReceivedTimestamp": "2026-01-01T00:00:00" + suffix + "Z", "stageTimestamp": "2026-01-01T00:00:00" + suffix + "Z",
	}
}

func kindChannelJSONLines(t *testing.T, events []map[string]any) string {
	t.Helper()
	var out strings.Builder
	for _, event := range events {
		body, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(body)
		out.WriteByte('\n')
	}
	return out.String()
}

// ga-dqg6t7tx round 1 (F1): the judge counts a helper only when it is the
// controller's own binary. A non-gc child of the controller (a shell, sleep)
// is retained in the raw samples but is not a provider-building helper.
func TestKindChannelEvidenceOnlyGCBinaryProcessesMakeBlockDirty(t *testing.T) {
	ch := kindChannelEvidenceFixture()
	for _, row := range ch["census"].(map[string]any)["samples"].([]any) {
		sample := row.(map[string]any)
		bystander := kindChannelProcessFixture(601, "200", []string{"sleep", "1"})
		bystander["ppid"] = 501
		bystander["exe"] = "/usr/bin/sleep"
		sample["processes"] = append(sample["processes"].([]any), bystander)
	}
	out := kindChannelReport(t, ch)
	if out["cleanliness"] != "CLEAN" || out["controller_only_verdict"] != "pass" {
		t.Errorf("a non-gc child of the controller made the block %v/%v, want CLEAN/pass", out["cleanliness"], out["controller_only_verdict"])
	}
	if raw := kindReportMap(t, out["census"])["samples"]; len(raw.([]any)) != 3 {
		t.Error("the census dropped raw samples")
	}
}

// ga-dqg6t7tx round 1 (F1): the sampler must see a gc process that is NOT a
// descendant of the controller; only recording descendants reads it as clean.
func TestKindChannelCensusSamplerRecordsGCProcessesOutsideTheControllerTree(t *testing.T) {
	dir := t.TempDir()
	sleepPath, err := exec.LookPath("sleep")
	if err != nil {
		t.Skipf("no sleep binary to copy: %v", err)
	}
	body, err := os.ReadFile(sleepPath)
	if err != nil {
		t.Fatal(err)
	}
	gc := filepath.Join(dir, "gc")
	if err := os.WriteFile(gc, body, 0o755); err != nil {
		t.Fatal(err)
	}
	start := func(name string, args ...string) *exec.Cmd {
		cmd := exec.Command(name, args...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return cmd
	}
	controller := start(gc, "30")
	outsider := start(gc, "31") // same binary, not a child of the controller
	out, env, stop := filepath.Join(dir, "census.jsonl"), filepath.Join(dir, "census.env"), filepath.Join(dir, "census.stop")
	sampler := exec.Command("python3", "-I", filepath.Join(repoRoot(t), "contrib/k8s/kind/channel_census.py"),
		"--root-pid", fmt.Sprint(controller.Process.Pid), "--cadence-ms", "50", "--out", out, "--env-file", env, "--stop-file", stop)
	if err := sampler.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sampler.Process.Kill(); _ = sampler.Wait() })
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(readFileOrEmpty(out), fmt.Sprintf(`"pid": %d`, outsider.Process.Pid)) && !strings.Contains(readFileOrEmpty(out), fmt.Sprintf(`"pid":%d`, outsider.Process.Pid)) {
		if time.Now().After(deadline) {
			break
		}
		<-time.After(20 * time.Millisecond)
	}
	if err := os.WriteFile(stop, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sampler.Wait(); err != nil {
		t.Fatalf("sampler: %v", err)
	}
	text := readFileOrEmpty(out)
	if !strings.Contains(text, fmt.Sprintf(`"pid": %d`, outsider.Process.Pid)) && !strings.Contains(text, fmt.Sprintf(`"pid":%d`, outsider.Process.Pid)) {
		t.Errorf("the sampler never recorded gc process %d outside the controller tree:\n%s", outsider.Process.Pid, text)
	}
}

func readFileOrEmpty(path string) string {
	body, _ := os.ReadFile(path)
	return string(body)
}

// ga-dqg6t7tx round 1 (F2): the judge compares against the architect's fixed
// 50 ms itself. A record carrying another target can never pass, and the
// report prints the target the verdict was judged against.
func TestKindChannelEvidenceMholJudgesTheFixedTargetNotTheRecordedOne(t *testing.T) {
	for _, target := range []float64{25, 100} {
		t.Run(fmt.Sprint(target), func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			hol := kindChannelMholFixture()
			hol["target_ms"] = target
			ch["mhol"] = hol
			summary := kindReportMap(t, kindChannelReport(t, ch)["mhol"])
			if summary["state"] == "measured" || summary["target_verdict"] == "pass" {
				t.Errorf("a record with target_ms %v was judged: %v", target, summary)
			}
		})
	}
	t.Run("report prints the target", func(t *testing.T) {
		ch := kindChannelEvidenceFixture()
		ch["mhol"] = kindChannelMholFixture()
		text := kindChannelMarkdown(t, ch)
		if !strings.Contains(text, "target 50 ms") {
			t.Errorf("the job summary does not print the M-hol target:\n%s", text)
		}
	})
}

// ga-dqg6t7tx round 1 (F3): an audit identity that was not verified, or an
// audit window in which only other identities were seen, cannot reach pass.
func TestKindChannelEvidenceUnverifiedAuditIdentityCannotPass(t *testing.T) {
	other := func(id string) map[string]any {
		event := kindChannelAuditEvent(id, "list", "/api/v1/namespaces/gc/pods?labelSelector=gc-session", "ResponseComplete", ".050")
		event["user"] = map[string]any{"username": "system:admin"}
		return event
	}
	for _, name := range []string{"kubeconfig fallback", "missing source", "only other identities"} {
		t.Run(name, func(t *testing.T) {
			ch := kindChannelEvidenceFixture()
			audit := ch["audit"].(map[string]any)
			switch name {
			case "kubeconfig fallback":
				audit["user_source"] = "kubeconfig-user-name (unverified against the audit log)"
			case "missing source":
				delete(audit, "user_source")
			case "only other identities":
				audit["jsonl"] = kindChannelJSONLines(t, []map[string]any{other("o1")})
			}
			out := kindChannelReport(t, ch)
			if out["state"] == "pass" || out["controller_only_verdict"] == "pass" {
				t.Errorf("%s reached pass: state %v verdict %v", name, out["state"], out["controller_only_verdict"])
			}
		})
	}
	t.Run("report prints identity source and other identity count", func(t *testing.T) {
		ch := kindChannelEvidenceFixture()
		audit := ch["audit"].(map[string]any)
		counted := kindChannelAuditEvent("c1", "list", "/api/v1/namespaces/gc/pods?labelSelector=gc-session", "ResponseComplete", ".050")
		audit["jsonl"] = kindChannelJSONLines(t, []map[string]any{counted, other("o1")})
		text := kindChannelMarkdown(t, ch)
		for _, want := range []string{"other identity requests: 1", "source: kubectl-auth-whoami"} {
			if !strings.Contains(text, want) {
				t.Errorf("the job summary lacks %q:\n%s", want, text)
			}
		}
	})
}

// ga-dqg6t7tx round 1 (F4, m5): the image identity source and the probe's
// measured-or-placeholder labels reach the report and its text.
func TestKindChannelEvidenceReportsImageSourceAndProbeLabels(t *testing.T) {
	ch := kindChannelEvidenceFixture()
	fallback := "save-sha256 (the engine gave no digest; not a registry manifest digest)"
	ch["image_source"] = fallback
	probe := ch["probe"].(map[string]any)
	probe["basis"] = "structural: fixture basis"
	probe["hub_execs_source"] = "unmeasured: fixture placeholder"
	out := kindChannelReport(t, ch)
	if out["image_source"] != fallback {
		t.Errorf("image_source = %v, want the save-sha256 fallback label kept", out["image_source"])
	}
	text := kindChannelMarkdown(t, ch)
	for _, want := range []string{"image source: " + fallback, "structural: fixture basis", "unmeasured: fixture placeholder"} {
		if !strings.Contains(text, want) {
			t.Errorf("the job summary lacks %q:\n%s", want, text)
		}
	}
	t.Run("missing image source", func(t *testing.T) {
		ch := kindChannelEvidenceFixture()
		delete(ch, "image_source")
		if out := kindChannelReport(t, ch); out["state"] == "pass" {
			t.Error("an image with no recorded source reached pass")
		}
	})
}

func kindChannelMarkdown(t *testing.T, channel map[string]any) string {
	t.Helper()
	got := kindChannelReportResult(t, channel)
	if got.Error != "" {
		t.Fatalf("valid channel fixture refused: %s", got.Error)
	}
	rendered := callKindReportFixture(t, "markdown", map[string]any{"report": got.Value})
	text, _ := kindReportMap(t, rendered.Value)["text"].(string)
	return text
}
