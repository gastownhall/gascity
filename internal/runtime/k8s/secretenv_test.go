package k8s

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

func TestBuildPodKeepsArgvUnsafeEnvOutOfPodSpec(t *testing.T) {
	for _, mode := range privateLaunchModes4b() {
		t.Run(mode.name, func(t *testing.T) {
			cfg := privateConfig4b(t)
			if mode.dynamicUser {
				cfg.Env["LINUX_USERNAME"] = "private-agent"
			}
			provider := newProviderWithOps(newFakeK8sOps())
			configurePrivateProvider4b(provider, mode)
			pod, err := buildPod("private-session", cfg, provider)
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(pod)
			if err != nil {
				t.Fatal(err)
			}
			assertNoPrivateValues4b(t, body, privateValues4b(), "whole Pod manifest")
			for key, want := range privatePublicValues4b() {
				assertLiteralPodEnv4b(t, pod, key, want)
			}
			for key, want := range explicitHostValues4b() {
				assertLiteralPodEnv4b(t, pod, key, want)
			}
			assertLiteralPodEnv4b(t, pod, "GC_CITY", "/workspace")
			assertLiteralPodEnv4b(t, pod, "GC_DOLT_HOST", provider.managedServiceHost)
			assertLiteralPodEnv4b(t, pod, "GC_DOLT_PORT", provider.managedServicePort)
			assertLiteralPodEnv4b(t, pod, "GC_TMUX_SESSION", tmuxSession)
			claudeHome := "/home/gcagent"
			if mode.dynamicUser {
				claudeHome = "/home/private-agent"
				assertLiteralPodEnv4b(t, pod, "LINUX_USERNAME", "private-agent")
			}
			assertLiteralPodEnv4b(t, pod, "CLAUDE_CONFIG_DIR", claudeHome+"/.claude")
		})
	}
}

func linuxUsernameLookalikes4b() map[string]string {
	// I8(d) is exact and local to this adapter. Keep these look-alikes separate
	// from the private values shared with the cmd/gc minting-producer proof.
	return map[string]string{
		"LINUX_USERNAME_TOKEN": "PRIVATE_4B_USERNAME_TOKEN_x81",
		"LINUX_USERNAME2":      "PRIVATE_4B_USERNAME2_x82",
		"MY_LINUX_USERNAME":    "PRIVATE_4B_MY_USERNAME_x83",
		"linux_username":       "PRIVATE_4B_LOWER_USERNAME_x84",
	}
}

func TestLinuxUsernameStaysInPodSpecAndOutOfPrivatePayloads(t *testing.T) {
	lookalikes := linuxUsernameLookalikes4b()
	for _, prebaked := range []bool{false, true} {
		t.Run(fmt.Sprintf("prebaked=%t", prebaked), func(t *testing.T) {
			cfg := privateConfig4b(t)
			cfg.Env["LINUX_USERNAME"] = "private-agent"
			maps.Copy(cfg.Env, lookalikes)
			cfg.SessionSetup = []string{"setup-contract-probe first", "setup-contract-probe second"}
			cfg.SessionSetupScript = filepath.Join(t.TempDir(), "setup.sh")
			if err := os.WriteFile(cfg.SessionSetupScript, []byte("#!/bin/sh\nsetup-contract-probe script\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			ops := newPrivateOps4b()
			provider := newProviderWithOps(ops)
			provider.prebaked = prebaked
			if err := provider.Start(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatal(err)
			}
			assertLiteralPodEnv4b(t, ops.created, "LINUX_USERNAME", "private-agent")
			body, err := json.Marshal(ops.created)
			if err != nil {
				t.Fatal(err)
			}
			assertNoPrivateValues4b(t, body, lookalikes, "whole Pod manifest")
			seen := map[string]int{}
			// Match environment entries, not references to the name or the
			// public account value: an exec may use that value for su/ownership.
			entry := regexp.MustCompile(`\bLINUX_USERNAME=|["']LINUX_USERNAME["']\s*:`)
			for _, call := range ops.calls {
				if call.method != "execInPod" {
					continue
				}
				assertNoPrivateValues4b(t, []byte(strings.Join(call.cmd, "\n")), lookalikes, "exec argv")
				if !hasPrivatePayload4b(call.stdin) {
					continue
				}
				consumer := privateConsumer4b(call)
				seen[consumer]++
				copies := map[string]int{}
				for _, view := range privatePayloadViews4b(call.stdin) {
					if entry.MatchString(view) {
						t.Errorf("%s private stdin contains a LINUX_USERNAME entry", consumer)
					}
					for key, value := range lookalikes {
						copies[key] += strings.Count(view, value)
					}
				}
				for key := range lookalikes {
					if copies[key] != 1 {
						t.Errorf("%s stdin copies of %s = %d, want one", consumer, key, copies[key])
					}
				}
			}
			want := map[string]int{"initial": 1, "verifier": 1, "setup-first": 1, "setup-second": 1, "setup-script": 1}
			if !maps.Equal(seen, want) {
				t.Errorf("private consumers = %v, want %v", seen, want)
			}
		})
	}
}

func TestLinuxUsernameAppearsOnlyAtDocumentedPodSites(t *testing.T) {
	const account = "private-agent"
	for _, prebaked := range []bool{false, true} {
		t.Run(fmt.Sprintf("prebaked=%t", prebaked), func(t *testing.T) {
			cfg := privateConfig4b(t)
			maps.Copy(cfg.Env, linuxUsernameLookalikes4b())
			provider := newProviderWithOps(newFakeK8sOps())
			provider.prebaked = prebaked
			without, err := buildPod("private-session", cfg, provider)
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(without)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), account) {
				t.Fatal("account sentinel already occurs without LINUX_USERNAME")
			}
			cfg.Env["LINUX_USERNAME"] = account
			pod, err := buildPod("private-session", cfg, provider)
			if err != nil {
				t.Fatal(err)
			}
			assertLiteralPodEnv4b(t, pod, "LINUX_USERNAME", account)
			assertLiteralPodEnv4b(t, pod, "CLAUDE_CONFIG_DIR", "/home/"+account+"/.claude")
			container := &pod.Spec.Containers[0]
			if len(container.Args) == 0 {
				t.Fatal("main container has no entrypoint script")
			}
			su := regexp.MustCompile(`\bsu\s+-\s+["']?` + account + `["']?(?:\s|$)`).FindStringIndex(container.Args[0])
			if su == nil {
				t.Fatal("entrypoint does not launch through su as the configured account")
			}
			setup := container.Args[0][:su[0]]
			if !strings.Contains(setup, "useradd") || !strings.Contains(setup, account) {
				t.Error("entrypoint does not set up the configured account before su")
			}
			for i := range container.Env {
				if container.Env[i].Name == "LINUX_USERNAME" || container.Env[i].Name == "CLAUDE_CONFIG_DIR" {
					container.Env[i].Value = ""
				}
			}
			container.Args[0] = ""
			body, err = json.Marshal(pod)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), account) {
				t.Error("account escaped LINUX_USERNAME, CLAUDE_CONFIG_DIR and Args[0]")
			}
		})
	}
}

func TestEmptyLinuxUsernamePreservesImageUserLaunch(t *testing.T) {
	for _, prebaked := range []bool{false, true} {
		t.Run(fmt.Sprintf("prebaked=%t", prebaked), func(t *testing.T) {
			cfg := privateConfig4b(t)
			cfg.Env["LINUX_USERNAME"] = ""
			provider := newProviderWithOps(newFakeK8sOps())
			provider.prebaked = prebaked
			pod, err := buildPod("private-session", cfg, provider)
			if err != nil {
				t.Fatal(err)
			}
			assertLiteralPodEnv4b(t, pod, "LINUX_USERNAME", "")
			container := pod.Spec.Containers[0]
			if container.SecurityContext == nil || container.SecurityContext.RunAsNonRoot == nil || !*container.SecurityContext.RunAsNonRoot {
				t.Error("empty account must preserve the Restricted image-user security context")
			}
			entrypoint := strings.Join(container.Args, "\n")
			if strings.Contains(entrypoint, "useradd") || regexp.MustCompile(`\bsu\s+-\s+`).MatchString(entrypoint) {
				t.Error("empty account must not create a user or launch through su")
			}
		})
	}
}

// Identical to cmd/gc/private_env_chain_test.go, the real minting producer
// half. No test-only production bridge is needed to bind the two boundaries.
func controllerLeaseSentinels4b() map[string]string {
	return map[string]string{
		"GC_INSTANCE_TOKEN":   "CONTROLLER_LEASE_4B_INSTANCE",
		"BEADS_HOLDER_TOKEN":  "CONTROLLER_LEASE_4B_HOLDER",
		"GC_CONTROLLER_TOKEN": "CONTROLLER_LEASE_4B_AUTHORITY",
	}
}

func TestControllerLeaseTokensNeverReachPod(t *testing.T) {
	for key, value := range controllerLeaseSentinels4b() {
		t.Setenv(key, value)
	}
	ops := newPrivateOps4b()
	provider := newProviderWithOps(ops)
	provider.prebaked = true
	if err := provider.Start(privateContext4b(t), "private-session", privateConfig4b(t)); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(ops.created)
	if err != nil {
		t.Fatal(err)
	}
	for _, controllerValue := range controllerLeaseSentinels4b() {
		if strings.Contains(string(body), controllerValue) {
			t.Error("Pod contains the controller's lease or authority")
		}
		for _, call := range ops.calls {
			if strings.Contains(strings.Join(call.cmd, "\n")+call.stdin, controllerValue) {
				t.Error("Start transported the controller's lease or authority")
			}
		}
	}
}

func TestStartDeliversPrivateEnvOverStdinNeverArgv(t *testing.T) {
	for _, mode := range privateLaunchModes4b() {
		t.Run(mode.name, func(t *testing.T) {
			ops := newPrivateOps4b()
			provider := newProviderWithOps(ops)
			configurePrivateProvider4b(provider, mode)
			cfg := privateConfig4b(t)
			if mode.dynamicUser {
				cfg.Env["LINUX_USERNAME"] = "private-agent"
			}
			if err := provider.Start(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatalf("Start: %v", err)
			}
			initial := -1
			remoteRecord := -1
			verifier := -1
			for i, call := range ops.calls {
				assertNoPrivateValues4b(t, []byte(strings.Join(call.cmd, "\n")), privateValues4b(), "exec argv")
				if strings.Contains(strings.Join(call.cmd, " "), remoteStageRecordPath) {
					remoteRecord = i
				}
				if privateConsumer4b(call) == "verifier" {
					verifier = i
				}
				if hasPrivatePayload4b(call.stdin) && privateConsumer4b(call) == "initial" {
					if initial >= 0 {
						t.Error("initial private environment delivered more than once")
					}
					initial = i
					assertOnePrivateCopy4b(t, call.stdin)
				}
			}
			if initial < 0 {
				t.Fatal("Start never delivered the private environment over stdin")
			}
			if remoteRecord < 0 || initial <= remoteRecord {
				t.Error("initial private delivery must follow the durable remote-stage record")
			}
			if verifier <= remoteRecord || verifier >= initial {
				t.Error("order must be remote-stage record, hosted verifier, initial private delivery")
			}
			// Both launch shapes already have gates. Use their actual emitted
			// paths; private delivery must add no new marker or wait.
			pod := ops.pods[SanitizeName("private-session")]
			gates := privateLaunchGates4b(pod)
			if len(gates) == 0 {
				t.Fatal("agent entrypoint has no launch gate")
			}
			firstRelease := len(ops.calls)
			for _, gate := range gates {
				release := privateGateRelease4b(ops.calls, gate)
				if release >= 0 && release < firstRelease {
					firstRelease = release
				}
				if release <= initial {
					t.Errorf("gate %s was not released after initial private delivery", gate)
				}
			}
			for _, call := range ops.calls[initial+1 : firstRelease] {
				if call.method == "execInPod" {
					t.Error("initial delivery is not the last exec before gate release")
				}
			}
		})
	}
}

type privateLaunchMode4b struct {
	name        string
	prebaked    bool
	dynamicUser bool
	numericUser bool
}

func privateLaunchModes4b() []privateLaunchMode4b {
	// The image's numeric/default user shares one launch path. A configured
	// LINUX_USERNAME takes the distinct root-setup then su-login-shell path.
	return []privateLaunchMode4b{
		{name: "staged"},
		{name: "prebaked", prebaked: true},
		{name: "dynamic-user", dynamicUser: true},
		{name: "prebaked-dynamic-user", prebaked: true, dynamicUser: true},
		{name: "numeric-user", numericUser: true},
		{name: "prebaked-numeric-user", prebaked: true, numericUser: true},
	}
}

func configurePrivateProvider4b(p *Provider, mode privateLaunchMode4b) {
	p.prebaked = mode.prebaked
	if mode.numericUser {
		uid, gid, fsGroup := int64(12345), int64(23456), int64(34567)
		p.podSecurity = PodSecurityConfig{RunAsUser: &uid, RunAsGroup: &gid, FSGroup: &fsGroup}
	}
}

// This is a closed inventory of the current credential-free exec shapes, not
// a default for unknown commands. Private consumers are classified first.
func credentialFreeExec4b(call fakeCall) bool {
	cmd := call.cmd
	if len(cmd) == 0 {
		return false
	}
	if cmd[0] == "tmux" && len(cmd) > 1 {
		return slices.Contains([]string{"has-session", "display-message", "set-environment", "show-environment", "pipe-pane"}, cmd[1])
	}
	if slices.Contains(cmd, "gc-read-site-binding") || slices.Contains(cmd, "gc-rig-projection") || slices.Contains(cmd, podCityPrefixScript) || isPodCityInit(cmd) {
		return true
	}
	if slices.Equal(cmd, []string{"rm", "-rf", "/tmp/city-src"}) {
		return true
	}
	if slices.Equal(cmd, []string{"mkdir", "-p", "/tmp/city-src"}) || slices.Equal(cmd, tarExtractCommand("/tmp/city-src")) {
		return true
	}
	if len(cmd) == 2 && cmd[0] == "touch" {
		return cmd[1] == "/workspace/.gc-ready" || cmd[1] == "/workspace/.gc-workspace-ready" || strings.HasPrefix(cmd[1], "/tmp/gc-store-ready-") || strings.HasPrefix(cmd[1], "/tmp/gc-rig-projection-ready-")
	}
	if call.container == "stage" {
		return cmd[0] == "true" || cmd[0] == "mkdir" || cmd[0] == "tar" || (len(cmd) > 2 && cmd[0] == "sh" && (strings.Contains(cmd[2], "tar ") || strings.HasPrefix(cmd[2], "cp -a /workspace/.gc")))
	}
	text := strings.Join(cmd, " ")
	if strings.Contains(text, "respawn-pane -k") {
		return true
	}
	return len(cmd) == 3 && cmd[0] == "sh" && cmd[1] == "-c" && strings.Contains(cmd[2], remoteStageRecordPath) && strings.Contains(cmd[2], "cat > ")
}

func TestStartFailsClosedWhenPrivateEnvCannotBeDelivered(t *testing.T) {
	for _, prebaked := range []bool{false, true} {
		t.Run(fmt.Sprintf("prebaked=%t", prebaked), func(t *testing.T) {
			ops := newPrivateOps4b()
			ops.failConsumer = "initial"
			provider := newProviderWithOps(ops)
			provider.prebaked = prebaked
			err := provider.Start(privateContext4b(t), "private-session", privateConfig4b(t))
			if !errors.Is(err, errPrivateDelivery4b) {
				t.Errorf("Start must report the initial private-channel failure; got %v", err)
			}
			if ops.failed != 1 {
				t.Errorf("initial private delivery attempts = %d, want exactly one without fallback", ops.failed)
			}
			if len(ops.pods) != 0 {
				t.Error("failed private delivery left the pod running")
			}
			if ops.created == nil {
				t.Fatal("test did not reach pod creation")
			}
			for _, gate := range privateLaunchGates4b(ops.created) {
				if privateGateRelease4b(ops.calls, gate) >= 0 {
					t.Error("failed delivery released an agent launch gate")
				}
			}
			for _, call := range ops.calls {
				assertNoPrivateValues4b(t, []byte(strings.Join(call.cmd, "\n")), privateValues4b(), "failure-path exec argv")
			}
		})
	}
}

// The import loop keeps its own state in gc_l, gc_k, gc_v and gc_s, so a
// forwarded name spelled like one would be silently skipped or unset. Each is
// refused, and the error names the key and never the value.
func TestPrivateEnvRejectsImportLoopVariableNames(t *testing.T) {
	for _, name := range []string{"gc_l", "gc_k", "gc_v", "gc_s"} {
		t.Run(name, func(t *testing.T) {
			const secret = "synthetic-import-loop-sentinel"
			cfg := runtime.Config{Env: map[string]string{name: secret}}
			private, err := privateEnvFromConfig(cfg)
			if err == nil || private != nil {
				t.Fatalf("privateEnvFromConfig = (%v, %v), want an error and no set", private, err)
			}
			if !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), secret) {
				t.Errorf("error %q must name the key and never the value", err)
			}
			if _, _, err := privateEnvLaunchCommands(cfg, ""); err == nil {
				t.Error("the launcher must fail closed on a reserved name")
			}
		})
	}
}

func TestPrivateEnvEmptySetPreservesStartup(t *testing.T) {
	for _, prebaked := range []bool{false, true} {
		t.Run(fmt.Sprintf("prebaked=%t", prebaked), func(t *testing.T) {
			ops := newPrivateOps4b()
			provider := newProviderWithOps(ops)
			provider.prebaked = prebaked
			cfg := privateConfig4b(t)
			for key := range privateValues4b() {
				delete(cfg.Env, key)
				delete(cfg.OperatorEnv, key)
			}
			if err := provider.Start(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatalf("empty private set must preserve successful startup: %v", err)
			}
			if len(ops.pods) != 1 {
				t.Fatal("empty private set did not leave a running pod")
			}
		})
	}
}

func TestExecdCommandsSeePrivateEnvOnlyWhereTheyNeedIt(t *testing.T) {
	for _, fail := range []string{"", "setup-first", "setup-second", "setup-script"} {
		t.Run("fail="+fail, func(t *testing.T) {
			ops := newPrivateOps4b()
			ops.failConsumer = fail
			provider := newProviderWithOps(ops)
			provider.prebaked = true
			cfg := privateConfig4b(t)
			privateSetup4b(t, &cfg)
			if err := provider.Start(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatalf("Start must preserve best-effort setup semantics: %v", err)
			}
			assertPrivateInventory4b(t, ops.calls, map[string]int{
				"initial": 1, "verifier": 1, "setup-first": 1, "setup-second": 1, "setup-script": 1,
			})
			if fail != "" && ops.failed != 1 {
				t.Errorf("did not exercise %s private delivery failure", fail)
			}
			ops.calls = nil
			ops.failed = 0
			// Later consumers use THIS cfg, even though the respawned agent's
			// token refresh is outside this slice.
			cfg.Env["MY_SERVICE_TOKEN"] = "RELAUNCH_PRIVATE_4B_SERVICE"
			if err := provider.Relaunch(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatalf("Relaunch must preserve best-effort setup semantics: %v", err)
			}
			want := privateValues4b()
			want["MY_SERVICE_TOKEN"] = cfg.Env["MY_SERVICE_TOKEN"]
			assertPrivateInventoryValues4b(t, ops.calls, map[string]int{
				"setup-first": 1, "setup-second": 1, "setup-script": 1,
			}, want)
			if fail != "" && ops.failed != 1 {
				t.Errorf("Relaunch did not exercise %s private delivery failure", fail)
			}
		})
	}
}

func privateSetup4b(t *testing.T, cfg *runtime.Config) {
	t.Helper()
	cfg.SessionSetup = []string{"setup-contract-probe first", "", "setup-contract-probe second"}
	cfg.SessionSetupScript = filepath.Join(t.TempDir(), "setup.sh")
	if err := os.WriteFile(cfg.SessionSetupScript, []byte("#!/bin/sh\nsetup-contract-probe script\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertPrivateInventory4b(t *testing.T, calls []fakeCall, want map[string]int) {
	t.Helper()
	assertPrivateInventoryValues4b(t, calls, want, privateValues4b())
}

func assertPrivateInventoryValues4b(t *testing.T, calls []fakeCall, want map[string]int, values map[string]string) {
	t.Helper()
	seen := map[string]int{}
	for _, call := range calls {
		if call.method != "execInPod" {
			continue
		}
		assertNoPrivateValues4b(t, []byte(strings.Join(call.cmd, "\n")), values, "exec argv")
		consumer := privateConsumer4b(call)
		switch consumer {
		case "initial", "verifier", "setup-first", "setup-second", "setup-script":
			seen[consumer]++
			assertOnePrivateCopyValues4b(t, call.stdin, values)
		case "credential-free":
			assertNoPrivateValues4b(t, []byte(call.stdin), values, "credential-free exec stdin")
		default:
			t.Errorf("unclassified exec consumer: %q", call.cmd)
		}
	}
	if !maps.Equal(seen, want) {
		t.Errorf("private consumers = %v, want %v", seen, want)
	}
}

func TestPrivateExecInventoryRejectsUnclassifiedConsumers(t *testing.T) {
	call := fakeCall{method: "execInPod", cmd: []string{"future-credential-reader"}}
	if privateConsumer4b(call) != "unclassified" {
		t.Fatal("a new exec must require an explicit consumer classification")
	}
}

func privateValues4b() map[string]string {
	// This literal key set is also used by the cmd/gc producer half; token
	// transport is not an excuse to copy the controller's own incarnation.
	return map[string]string{
		"GC_INSTANCE_TOKEN":             "PRIVATE_4B_INSTANCE_x91",
		"BEADS_HOLDER_TOKEN":            "PRIVATE_4B_HOLDER_x92",
		"ANTHROPIC_API_KEY":             "PRIVATE_4B_ANTHROPIC_x93",
		"CLAUDE_CODE_OAUTH_TOKEN":       "PRIVATE_4B_OAUTH_x94",
		"GC_DOLT_USER":                  "PRIVATE_4B_DOLT_USER_x95",
		"GC_DOLT_PASSWORD":              "PRIVATE_4B_DOLT_PASS_x96",
		"BEADS_DOLT_SERVER_USER":        "PRIVATE_4B_DOLT_USER_x95",
		"BEADS_DOLT_PASSWORD":           "PRIVATE_4B_DOLT_PASS_x96",
		"GC_DOLT_CRED_CMD":              "PRIVATE_4B_CRED_CMD_x88",
		"BEADS_DOLT_CREDENTIAL_COMMAND": "PRIVATE_4B_CRED_CMD_x88",
		"MY_SERVICE_TOKEN":              "PRIVATE_4B_SERVICE_x99",
		"OTEL_EXPORTER_OTLP_HEADERS":    "PRIVATE_4B_OTEL_x90",
		"CLAUDE_CODE_EXPERIMENTAL_FLAG": "PRIVATE_4B_FLAG_x89",
	}
}

func privatePublicValues4b() map[string]string {
	return map[string]string{
		"GC_DOLT_DATABASE":           "ledger-db-4b",
		"GC_BEADS_PROJECT_ID":        "project-4b",
		"GC_BEADS_PREFIX":            "ga",
		"BEADS_DOLT_SERVER_DATABASE": "ledger-db-4b",
		"GC_SESSION_ID":              "session-4b",
		"GC_SESSION_NAME":            "private-session",
		"GC_RUNTIME_EPOCH":           "7",
		"GC_CONTINUATION_EPOCH":      "3",
		"GC_AGENT":                   "session-a",
		"BEADS_ACTOR":                "session-a",
		"LANG":                       "C.UTF-8",
		"MY_EMPTY_TOKEN":             "",
	}
}

func explicitHostValues4b() map[string]string {
	return map[string]string{
		"HOME":                           "/home/gcagent",
		"PATH":                           "/usr/local/bin:/usr/bin:/bin",
		"USER":                           "gcagent",
		"LOGNAME":                        "gcagent",
		"XDG_CONFIG_HOME":                "/pod/config",
		"XDG_PRIVATE_TEST_HOME":          "/pod/xdg",
		"GC_HOME":                        "/pod/gc-home",
		"GC_BIN":                         "/pod/bin",
		"GOOGLE_APPLICATION_CREDENTIALS": "/pod/credentials/google.json",
		"AWS_SHARED_CREDENTIALS_FILE":    "/pod/credentials/aws",
		"AWS_CONFIG_FILE":                "/pod/credentials/aws-config",
		"AWS_WEB_IDENTITY_TOKEN_FILE":    "/pod/credentials/aws-token",
	}
}

func privateConfig4b(t *testing.T) runtime.Config {
	t.Helper()
	city := t.TempDir()
	env := privatePublicValues4b()
	maps.Copy(env, explicitHostValues4b())
	maps.Copy(env, privateValues4b())
	maps.Copy(env, map[string]string{
		"GC_CITY": city, "GC_CITY_PATH": city, "GC_CITY_ROOT": city,
		"GC_STORE_ROOT": city, "GC_DOLT_HOST": "127.0.0.1", "GC_DOLT_PORT": "3307",
	})
	for _, field := range []string{"STORE_ROOT", "BEADS_PREFIX", "DOLT_DATABASE", "BEADS_PROJECT_ID", "DOLT_HOST", "DOLT_PORT"} {
		env["GC_K8S_CITY_"+field] = env["GC_"+field]
	}
	operator := explicitHostValues4b()
	operator["MY_SERVICE_TOKEN"] = privateValues4b()["MY_SERVICE_TOKEN"]
	return runtime.Config{Command: "agent-contract-probe", Env: env, OperatorEnv: operator, WorkDir: city}
}

func assertLiteralPodEnv4b(t *testing.T, pod *corev1.Pod, key, want string) {
	t.Helper()
	var entries []corev1.EnvVar
	for _, entry := range pod.Spec.Containers[0].Env {
		if entry.Name == key {
			entries = append(entries, entry)
		}
	}
	if len(entries) != 1 || entries[0].ValueFrom != nil || entries[0].Value != want {
		t.Errorf("%s must remain one correct literal Pod-spec entry", key)
	}
}

func privatePayloadViews4b(body string) []string {
	views := []string{body}
	// Payload representation belongs to the builder. Recognize plain text and
	// bounded nested base64 while the real shell round-trip owns exact bytes.
	word := regexp.MustCompile(`[A-Za-z0-9+/]{12,}={0,2}`)
	for depth, start := 0, 0; depth < 2; depth++ {
		end := len(views)
		for _, view := range views[start:end] {
			for _, token := range word.FindAllString(view, -1) {
				decoded, err := base64.StdEncoding.DecodeString(token)
				if err == nil && utf8.Valid(decoded) {
					views = append(views, string(decoded))
				}
			}
		}
		start = end
	}
	return views
}

func assertNoPrivateValues4b(t *testing.T, body []byte, secrets map[string]string, surface string) {
	t.Helper()
	for _, view := range privatePayloadViews4b(string(body)) {
		for key, value := range secrets {
			if !runtime.ArgvSecretEnvValue(key, value) {
				t.Fatalf("%s is not classified private by the shared predicate", key)
			}
			if strings.Contains(view, value) {
				t.Errorf("%s exposes private %s", surface, key)
			}
		}
	}
}

func hasPrivatePayload4b(body string) bool {
	for _, view := range privatePayloadViews4b(body) {
		if strings.Contains(view, privateValues4b()["GC_INSTANCE_TOKEN"]) {
			return true
		}
	}
	return false
}

func assertOnePrivateCopy4b(t *testing.T, body string) {
	t.Helper()
	assertOnePrivateCopyValues4b(t, body, privateValues4b())
}

func assertOnePrivateCopyValues4b(t *testing.T, body string, values map[string]string) {
	t.Helper()
	if strings.Contains(body, "\r") {
		t.Error("private delivery payload must use LF-only text")
	}
	for key, value := range values {
		copies := 0
		for _, view := range privatePayloadViews4b(body) {
			copies += strings.Count(view, value)
		}
		want := 0
		for _, other := range values {
			if other == value {
				want++
			}
		}
		if copies != want {
			t.Errorf("private stdin copies of %s = %d, want %d for the producer aliases", key, copies, want)
		}
	}
}

func privateConsumer4b(call fakeCall) string {
	text := strings.Join(privatePayloadViews4b(strings.Join(call.cmd, " ")+"\n"+call.stdin), "\n")
	for _, c := range []struct{ marker, consumer string }{
		{"bd config get", "verifier"},
		{"setup-contract-probe first", "setup-first"},
		{"setup-contract-probe second", "setup-second"},
		{"setup-contract-probe script", "setup-script"},
	} {
		if strings.Contains(text, c.marker) {
			return c.consumer
		}
	}
	if hasPrivatePayload4b(call.stdin) && strings.Contains(text, "umask") && strings.Contains(text, "mkdir") && strings.Contains(text, "cat >") {
		return "initial"
	}
	if credentialFreeExec4b(call) {
		return "credential-free"
	}
	return "unclassified"
}

func privateLaunchGates4b(pod *corev1.Pod) []string {
	if pod == nil {
		return nil
	}
	text := strings.Join(append(slices.Clone(pod.Spec.Containers[0].Command), pod.Spec.Containers[0].Args...), "\n")
	gate := regexp.MustCompile(`while\s+\[\s*!\s*-f\s+([^\s\]]+)\s*\]`)
	var gates []string
	for _, match := range gate.FindAllStringSubmatch(text, -1) {
		file := strings.Trim(match[1], "\"'")
		if strings.HasPrefix(file, "/") && !slices.Contains(gates, file) {
			gates = append(gates, file)
		}
	}
	return gates
}

func privateGateRelease4b(calls []fakeCall, gate string) int {
	for i, call := range calls {
		if call.method == "execInPod" && slices.Contains(call.cmd, "touch") && slices.Contains(call.cmd, gate) {
			return i
		}
	}
	return -1
}

var errPrivateDelivery4b = errors.New("synthetic private stdin delivery failure")

type privateOps4b struct {
	*fakeK8sOps
	created      *corev1.Pod
	failConsumer string
	failed       int
}

func newPrivateOps4b() *privateOps4b { return &privateOps4b{fakeK8sOps: newFakeK8sOps()} }

func (o *privateOps4b) createPod(ctx context.Context, pod *corev1.Pod) (*corev1.Pod, error) {
	o.created = pod.DeepCopy()
	created, err := o.fakeK8sOps.createPod(ctx, pod)
	if err == nil && len(pod.Spec.InitContainers) > 0 {
		created.Status.InitContainerStatuses = []corev1.ContainerStatus{{
			Name: "stage", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}}
	}
	return created, err
}

func (o *privateOps4b) execInPod(ctx context.Context, pod, container string, cmd []string, stdin io.Reader) (string, error) {
	var body []byte
	var err error
	if stdin != nil {
		body, err = io.ReadAll(stdin)
		if err != nil {
			return "", err
		}
	}
	out, execErr := o.fakeK8sOps.execInPod(ctx, pod, container, cmd, bytes.NewReader(body))
	if execErr == nil && len(cmd) == 6 && cmd[5] == archiveExtractAck {
		out = archiveExtractAck
	}
	if slices.Contains(cmd, "gc-read-site-binding") && execErr == nil {
		out = "/workspace/.gc/site.toml\n__GC_SITE_BINDING_MISSING__"
	}
	call := o.calls[len(o.calls)-1]
	if o.failConsumer != "" && hasPrivatePayload4b(string(body)) && privateConsumer4b(call) == o.failConsumer {
		o.failed++
		return "", errPrivateDelivery4b
	}
	return out, execErr
}

func privateContext4b(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	t.Cleanup(cancel)
	return ctx
}

func TestHostedVerifierPrivateDeliveryFailsClosed(t *testing.T) {
	for _, prebaked := range []bool{false, true} {
		t.Run(fmt.Sprintf("prebaked=%t", prebaked), func(t *testing.T) {
			ops := newPrivateOps4b()
			ops.failConsumer = "verifier"
			p := newProviderWithOps(ops)
			p.prebaked = prebaked
			if err := p.Start(privateContext4b(t), "private-session", privateConfig4b(t)); !errors.Is(err, errPrivateDelivery4b) {
				t.Errorf("Start did not return the verifier's private delivery error: %v", err)
			}
			if ops.failed != 1 || len(ops.pods) != 0 {
				t.Error("verifier delivery failure must delete the pod without retry")
			}
			for _, call := range ops.calls {
				if privateConsumer4b(call) == "initial" {
					t.Error("verifier failure must not stage a private file")
				}
				if call.method == "execInPod" && len(call.cmd) == 2 && call.cmd[0] == "touch" && call.container == "agent" {
					t.Error("verifier failure released a launch gate")
				}
			}
		})
	}
}

func TestPrivateEnvHostedVerifierAbsentWithoutIdentity(t *testing.T) {
	cfg := privateConfig4b(t)
	for _, prefix := range []string{"GC_", "GC_K8S_CITY_"} {
		for _, suffix := range []string{"DOLT_HOST", "DOLT_PORT", "DOLT_MANAGED_LOCAL", "DOLT_DATABASE", "BEADS_PROJECT_ID", "BEADS_PREFIX"} {
			delete(cfg.Env, prefix+suffix)
		}
	}
	ops := newPrivateOps4b()
	p := newProviderWithOps(ops)
	p.prebaked = true
	if err := p.Start(privateContext4b(t), "private-session", cfg); err != nil {
		t.Fatal(err)
	}
	for _, call := range ops.calls {
		if privateConsumer4b(call) == "verifier" {
			t.Error("no hosted identity must mean no verifier exec or private payload")
		}
	}
}

func TestPrivateEnvUnreadableSetupScriptRemainsBestEffort(t *testing.T) {
	cfg := privateConfig4b(t)
	cfg.SessionSetupScript = filepath.Join(t.TempDir(), "missing.sh")
	ops := newPrivateOps4b()
	p := newProviderWithOps(ops)
	p.prebaked = true
	var warnings bytes.Buffer
	p.stderr = &warnings
	if err := p.Start(privateContext4b(t), "private-session", cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warnings.String(), "reading session_setup_script") {
		t.Error("missing setup script must retain its warning")
	}
	assertPrivateInventory4b(t, ops.calls, map[string]int{"initial": 1, "verifier": 1})
}

func TestPrivateEnvPreservesCurrentRigGateOrder(t *testing.T) {
	for _, prebaked := range []bool{false, true} {
		t.Run(fmt.Sprintf("prebaked=%t", prebaked), func(t *testing.T) {
			cfg := privateConfig4b(t)
			city := cfg.Env["GC_CITY"]
			if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[[rigs]]\nname = \"task\"\npath = \"rigs/task\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg.Env["GC_RIG"] = "task"
			cfg.Env["GC_RIG_ROOT"] = filepath.Join(city, "rigs/task")
			cfg.WorkDir = filepath.Join(city, "rigs/task/new-bead")
			ops := newPrivateOps4b()
			p := newProviderWithOps(ops)
			p.prebaked = prebaked
			if err := p.Start(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatal(err)
			}
			assertPrivateInventory4b(t, ops.calls, map[string]int{"initial": 1, "verifier": 1})
			previous := -1
			for _, identity := range []string{"remote-stage", "rig-read", "rig-write", "verifier", "initial", "store-gate", "rig-gate", "tmux"} {
				index := -1
				for i, call := range ops.calls {
					if call.method != "execInPod" {
						continue
					}
					text := strings.Join(call.cmd, " ")
					switch {
					case identity == "remote-stage" && strings.Contains(text, remoteStageRecordPath):
						index = i
					case identity == "rig-read" && slices.Contains(call.cmd, "gc-read-site-binding"):
						index = i
					case identity == "rig-write" && slices.Contains(call.cmd, "gc-rig-projection"):
						index = i
					case (identity == "verifier" || identity == "initial") && privateConsumer4b(call) == identity:
						index = i
					case identity == "store-gate" && len(call.cmd) == 2 && call.cmd[0] == "touch" && (call.cmd[1] == "/workspace/.gc-workspace-ready" || strings.HasPrefix(call.cmd[1], "/tmp/gc-store-ready-")):
						index = i
					case identity == "rig-gate" && len(call.cmd) == 2 && call.cmd[0] == "touch" && strings.HasPrefix(call.cmd[1], "/tmp/gc-rig-projection-ready-"):
						index = i
					case identity == "tmux" && len(call.cmd) > 1 && call.cmd[0] == "tmux" && call.cmd[1] == "has-session":
						index = i
					}
					if index >= 0 {
						break
					}
				}
				if index <= previous {
					t.Errorf("%s did not follow the previous bootstrap action", identity)
				}
				previous = index
			}
			if got := len(privateLaunchGates4b(ops.created)); got != 2 {
				t.Errorf("launch gates = %d, want exactly existing store/workspace and rig gates", got)
			}
		})
	}
}

func TestPrivateEnvKeepsComputedPathsAndSecretReferences(t *testing.T) {
	cfg := privateConfig4b(t)
	city := cfg.Env["GC_CITY"]
	paths := map[string]string{
		"GC_DIR": city + "/task", "GC_CITY_RUNTIME_DIR": city + "/.gc/runtime",
		"GC_STORE_ROOT": city, "GC_BEADS_SCOPE_ROOT": city, "BEADS_DIR": city + "/.beads",
		"GC_RIG_ROOT": city + "/rigs/task", "GT_ROOT": city, "GC_PACK_DIR": city + "/packs/test",
		"GC_PACK_STATE_DIR": city + "/.gc/runtime/packs/test", "GC_CONTROL_DISPATCHER_TRACE_DEFAULT": city + "/.gc/runtime/trace",
	}
	maps.Copy(cfg.Env, paths)
	cfg.Env["CLAUDE_CONFIG_DIR"] = "controller-only-config-dir"
	cfg.Env["GITHUB_TOKEN"] = "PRIVATE_4B_GITHUB_FALLBACK"
	p := newProviderWithOps(newFakeK8sOps())
	pod, err := buildPod("private-session", cfg, p)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range paths {
		want := strings.Replace(value, city, "/workspace", 1)
		if key == "GC_DIR" {
			want = "/workspace"
		}
		assertLiteralPodEnv4b(t, pod, key, want)
	}
	assertLiteralPodEnv4b(t, pod, remoteStageControllerEnv, city)
	assertLiteralPodEnv4b(t, pod, remoteStageCityEnv, filepath.Base(city))
	assertLiteralPodEnv4b(t, pod, "CLAUDE_CONFIG_DIR", "/home/gcagent/.claude")
	refs := 0
	for _, entry := range pod.Spec.Containers[0].Env {
		if entry.Name != "GITHUB_TOKEN" {
			continue
		}
		refs++
		if entry.Value != "" || entry.ValueFrom == nil || entry.ValueFrom.SecretKeyRef == nil || entry.ValueFrom.SecretKeyRef.Name != "git-credentials" {
			t.Error("GITHUB_TOKEN must retain its Secret reference without a parallel literal")
		}
	}
	if refs != 1 {
		t.Error("GITHUB_TOKEN must have exactly one Secret reference")
	}
	mount := false
	for _, volume := range pod.Spec.Volumes {
		if volume.Secret != nil && volume.Secret.SecretName == "claude-credentials" {
			mount = true
		}
	}
	if !mount {
		t.Error("private delivery removed the existing Claude credential mount")
	}
	for _, key := range []string{"GC_DOLT_DATABASE", "GC_BEADS_PROJECT_ID", "GC_BEADS_PREFIX", "LINUX_USERNAME"} {
		if !runtime.ArgvSecretEnvValue(key, "identifier") {
			t.Errorf("%s must remain an adapter-local exception, not widen the shared predicate", key)
		}
	}
}
