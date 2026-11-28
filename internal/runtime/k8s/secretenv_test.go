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
			provider.prebaked = mode.prebaked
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
			want := map[string]int{"initial": 1, "bd-init": 1, "setup-first": 1, "setup-second": 1, "setup-script": 1}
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
			if container.SecurityContext != nil {
				t.Error("empty account must preserve the image user's security context")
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
			provider.prebaked = mode.prebaked
			cfg := privateConfig4b(t)
			if mode.dynamicUser {
				cfg.Env["LINUX_USERNAME"] = "private-agent"
			}
			if err := provider.Start(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatalf("Start: %v", err)
			}
			initial := -1
			remoteRecord := -1
			for i, call := range ops.calls {
				assertNoPrivateValues4b(t, []byte(strings.Join(call.cmd, "\n")), privateValues4b(), "exec argv")
				if strings.Contains(strings.Join(call.cmd, " "), remoteStageRecordPath) {
					remoteRecord = i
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
			// The staged gate already exists; the prebaked launcher must gain a
			// gate too. Its actual emitted wait paths identify release calls.
			pod := ops.pods[SanitizeName("private-session")]
			gates := privateLaunchGates4b(pod)
			if len(gates) == 0 {
				t.Fatal("agent entrypoint has no launch gate")
			}
			for _, gate := range gates {
				release := privateGateRelease4b(ops.calls, gate)
				if release <= initial {
					t.Errorf("gate %s was not released after initial private delivery", gate)
				}
			}
		})
	}
}

type privateLaunchMode4b struct {
	name        string
	prebaked    bool
	dynamicUser bool
}

func privateLaunchModes4b() []privateLaunchMode4b {
	// The image's numeric/default user shares one launch path. A configured
	// LINUX_USERNAME takes the distinct root-setup then su-login-shell path.
	return []privateLaunchMode4b{
		{name: "staged"},
		{name: "prebaked", prebaked: true},
		{name: "dynamic-user", dynamicUser: true},
	}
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
	for _, fail := range []string{"", "bd-init", "setup-first", "setup-second", "setup-script"} {
		t.Run("fail="+fail, func(t *testing.T) {
			ops := newPrivateOps4b()
			ops.failConsumer = fail
			provider := newProviderWithOps(ops)
			provider.prebaked = true
			cfg := privateConfig4b(t)
			cfg.SessionSetup = []string{"setup-contract-probe first", "", "setup-contract-probe second"}
			cfg.SessionSetupScript = filepath.Join(t.TempDir(), "setup.sh")
			if err := os.WriteFile(cfg.SessionSetupScript, []byte("#!/bin/sh\nsetup-contract-probe script\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := provider.Start(privateContext4b(t), "private-session", cfg); err != nil {
				t.Fatalf("later private delivery must preserve best-effort setup semantics: %v", err)
			}
			seen := map[string]int{}
			for _, call := range ops.calls {
				if call.method != "execInPod" {
					continue
				}
				assertNoPrivateValues4b(t, []byte(strings.Join(call.cmd, "\n")), privateValues4b(), "whole Start exec argv")
				consumer := privateConsumer4b(call)
				if hasPrivatePayload4b(call.stdin) {
					seen[consumer]++
					assertOnePrivateCopy4b(t, call.stdin)
				} else if consumer != "initial" {
					t.Errorf("%s did not receive its own private stdin payload", consumer)
				}
			}
			want := map[string]int{"initial": 1, "bd-init": 1, "setup-first": 1, "setup-second": 1, "setup-script": 1}
			if !maps.Equal(seen, want) {
				t.Errorf("private delivery consumers = %v, want %v (one copy per intended payload)", seen, want)
			}
			if fail != "" && ops.failed != 1 {
				t.Errorf("did not exercise %s private delivery failure", fail)
			}
		})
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
		"BEADS_DOLT_SERVER_USER":        "PRIVATE_4B_BD_USER_x97",
		"BEADS_DOLT_SERVER_PASSWORD":    "PRIVATE_4B_BD_PASS_x98",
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
		"BEADS_DOLT_SERVER_DATABASE": "server-db-4b",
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
				if err == nil && utf8.Valid(decoded) && !slices.Contains(views, string(decoded)) {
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
	if strings.Contains(body, "\r") {
		t.Error("private delivery payload must use LF-only text")
	}
	for key, value := range privateValues4b() {
		copies := 0
		for _, view := range privatePayloadViews4b(body) {
			copies += strings.Count(view, value)
		}
		if copies != 1 {
			t.Errorf("private stdin copies of %s = %d, want one in this intended payload", key, copies)
		}
	}
}

func privateConsumer4b(call fakeCall) string {
	text := strings.Join(privatePayloadViews4b(strings.Join(call.cmd, " ")+"\n"+call.stdin), "\n")
	for _, c := range []struct{ marker, consumer string }{
		{"bd init --server", "bd-init"},
		{"setup-contract-probe first", "setup-first"},
		{"setup-contract-probe second", "setup-second"},
		{"setup-contract-probe script", "setup-script"},
	} {
		if strings.Contains(text, c.marker) {
			return c.consumer
		}
	}
	return "initial"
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
