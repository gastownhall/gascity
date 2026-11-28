package k8s

import (
	"bytes"
	"encoding/json"
	"maps"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	corev1 "k8s.io/api/core/v1"
)

// Keep this literal list identical to cmd/gc/hostenv_chain_test.go. These are
// the architect-approved inherited host-context keys; XDG_EXTRA_HOME checks
// that XDG_ is a prefix contract rather than a list of today's known names.
var hostContextKeys4a = []string{
	"HOME", "PATH", "USER", "LOGNAME",
	"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "XDG_EXTRA_HOME",
	"GC_HOME", "GC_BIN", "GOOGLE_APPLICATION_CREDENTIALS", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AWS_WEB_IDENTITY_TOKEN_FILE",
}

// The producer-half guard supplies these too, with GC_SUPERVISOR_ENV unset.
// They do not reach cfg.Env on main and are not new adapter drop-table keys.
var windowsHostKeys4a = []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA", "HOMEDRIVE", "HOMEPATH", "SystemRoot", "TEMP", "TMP"}

func TestExplicitWindowsEnvironmentIsStillConfiguration(t *testing.T) {
	env := map[string]string{}
	for _, key := range windowsHostKeys4a {
		env[key] = `C:\configured\` + key
	}
	actual := observeForwardedEnv4a(t, runtime.Config{Env: maps.Clone(env), OperatorEnv: maps.Clone(env)})
	for key, want := range env {
		if actual[key] != want {
			t.Errorf("explicit Windows config %s was lost", key)
		}
	}
}

func TestBuildPodEnvDropsInheritedHostContext(t *testing.T) {
	for _, windows := range []bool{false, true} {
		flavor := "posix"
		if windows {
			flavor = "windows_values"
		}
		for _, prebaked := range []bool{false, true} {
			mode := "staged"
			if prebaked {
				mode = "prebaked"
			}
			t.Run(flavor+"/"+mode, func(t *testing.T) {
				env := hostContextSentinels4a(windows)
				pod := buildHostEnvPod4a(t, runtime.Config{Command: "fixture-agent", Env: env}, prebaked)
				encoded := marshalHostEnvPod4a(t, pod)
				actual := effectivePodEnv4a(pod.Spec.Containers[0].Env)
				for _, key := range hostContextKeys4a {
					if _, ok := actual[key]; ok {
						t.Errorf("inherited %s is still a Pod env entry; the image must supply its process context", key)
					}
				}
				if bytes.Contains(encoded, []byte("HOST_ENV_SENTINEL")) {
					t.Errorf("an inherited host value remains anywhere in the serialized Pod (%s)", flavor)
				}
			})
		}
	}
}

func TestBuildPodEnvHonorsOperatorAuthoredHostContext(t *testing.T) {
	for _, tc := range []struct {
		name           string
		windows, empty bool
	}{
		{"operator_values_win", false, false},
		{"windows_operator_values_stay_literal", true, false},
		{"explicit_empty_is_present", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			merged := hostContextSentinels4a(false)
			operator := map[string]string{}
			for _, key := range hostContextKeys4a {
				operator[key] = "/configured/" + key
				if tc.windows {
					operator[key] = `C:\configured\` + key
					if key == "PATH" {
						operator[key] = `C:\configured\bin;D:\literal-tools`
					}
				}
				if tc.empty {
					operator[key] = ""
				}
			}
			pod := buildHostEnvPod4a(t, runtime.Config{Command: "fixture-agent", Env: merged, OperatorEnv: maps.Clone(operator)}, false)
			actual := effectivePodEnv4a(pod.Spec.Containers[0].Env)
			encoded := marshalHostEnvPod4a(t, pod)
			for key, want := range operator {
				if got, ok := actual[key]; !ok || got != want {
					t.Errorf("Pod env %s does not preserve the OperatorEnv value and presence", key)
				}
			}
			if bytes.Contains(encoded, []byte("HOST_ENV_SENTINEL")) {
				t.Error("an operator override retained a stale inherited value elsewhere in the Pod")
			}
		})
	}
}

func TestOperatorAuthoredHostContextStaysAPodSpecEntry(t *testing.T) {
	operator := map[string]string{"HOME": "/configured/home", "GC_HOME": "/configured/state"}
	pod := buildHostEnvPod4a(t, runtime.Config{Command: "fixture-agent", Env: maps.Clone(operator), OperatorEnv: maps.Clone(operator)}, false)
	actual := effectivePodEnv4a(pod.Spec.Containers[0].Env)
	for key, want := range operator {
		if got, ok := actual[key]; !ok || got != want {
			t.Errorf("explicit %s must be a Pod-spec entry before the launcher runs", key)
		}
	}
}

func TestHostContextAdapterPinsRemainAuthoritative(t *testing.T) {
	for _, tc := range []struct{ name, user, home string }{
		{"default", "gcagent", ""},
		{"dynamic", "probe4a", ""},
		{"explicit_home/default", "gcagent", "/configured/home"},
		{"explicit_home/dynamic", "probe4a", "/configured/home"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"CLAUDE_CONFIG_DIR": "/configured/ignored", "GC_TMUX_SESSION": "ignored-session"}
			if tc.user != "gcagent" {
				env["LINUX_USERNAME"] = tc.user
			}
			if tc.home != "" {
				env["HOME"] = tc.home
			}
			pod := buildHostEnvPod4a(t, runtime.Config{Command: "fixture-agent", Env: env, OperatorEnv: maps.Clone(env)}, false)
			actual := effectivePodEnv4a(pod.Spec.Containers[0].Env)
			if actual["CLAUDE_CONFIG_DIR"] != "/home/"+tc.user+"/.claude" || actual["GC_TMUX_SESSION"] != tmuxSession {
				t.Error("adapter Claude/tmux pins lost precedence over operator input")
			}
		})
	}
}

func TestForwardedPodEnvPreservesConfiguredValues(t *testing.T) {
	configured := map[string]string{
		"GC_AGENT": "fixture-agent", "GC_ALIAS": "rig/fixture", "GC_SESSION_ID": "session-fixture", "GC_SESSION_NAME": "fixture-session",
		"GC_RUNTIME_EPOCH": "7", "GC_CONTINUATION_EPOCH": "9", "GC_TEMPLATE": "rig/fixture", "GC_SESSION_ORIGIN": "manual",
		"BEADS_ACTOR": "fixture-actor", "GC_RIG": "rig", "GC_PROVIDER": "fixture-provider", "GC_BEADS_PREFIX": "fx",
		"HOME": "/configured/home", "GC_HOME": "/configured/state",
		"TZ": "UTC", "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8", "LC_MESSAGES": "C",
		"OTEL_SERVICE_NAME": "fixture-service", "OTEL_EXPORTER_OTLP_HEADERS": "fixture-header=synthetic",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "CLAUDE_CODE_ENABLE_TELEMETRY": "0",
		"CUSTOM_CONFIGURED_VALUE": "synthetic-value", "CUSTOM_EXPLICIT_EMPTY": "",
	}
	forwarded := observeForwardedEnv4a(t, runtime.Config{Env: maps.Clone(configured), OperatorEnv: maps.Clone(configured)})
	for key, want := range configured {
		if got, ok := forwarded[key]; !ok || got != want {
			t.Errorf("forwarded set lost configured %s or its value/presence", key)
		}
	}
}

// observeForwardedEnv4a is the sole observation point for forwarded-set positive
// assertions. The slice 4a extraction repoints this one call to its private
// forwarding helper without changing assertions, before slice 4b splits private
// values. This observer applies no origin rule, projection or filtering; only
// literal values are observed, never Secret references as empty literals.
func observeForwardedEnv4a(t *testing.T, cfg runtime.Config) map[string]string {
	t.Helper()
	return effectivePodEnv4a(mustBuildPodEnv(t, cfg.Env, "/workspace/rig", podManagedDoltHost, podManagedDoltPort))
}

func TestHostContextCredentialProjectionsRemainReadOnly(t *testing.T) {
	pod := buildHostEnvPod4a(t, runtime.Config{Command: "fixture-agent"}, false)
	var secretVolume, readOnlyMount, gitTokenRef bool
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == "claude-config" && volume.Secret != nil && volume.Secret.SecretName == "claude-credentials" {
			secretVolume = true
		}
	}
	for _, mount := range pod.Spec.Containers[0].VolumeMounts {
		if mount.Name == "claude-config" && mount.MountPath == "/tmp/claude-secret" && mount.ReadOnly {
			readOnlyMount = true
		}
	}
	for _, item := range pod.Spec.Containers[0].Env {
		if item.Name == "GITHUB_TOKEN" && item.ValueFrom != nil && item.ValueFrom.SecretKeyRef != nil {
			ref := item.ValueFrom.SecretKeyRef
			gitTokenRef = ref.Name == "git-credentials" && ref.Key == "token" && ref.Optional != nil && *ref.Optional
		}
	}
	if !secretVolume || !readOnlyMount || !gitTokenRef {
		t.Error("Claude read-only Secret projection or optional GitHub token reference was lost")
	}
}

// This is the adapter half of TestHostContextProducerSentinelAudit in
// cmd/gc/hostenv_chain_test.go. Both halves use the literal list above. The
// three exceptions below are the complete architecture-approved audit set.
func TestHostContextSentinelChainAtK8sEdge(t *testing.T) {
	// The ordinary city basename is an identity, not a leaked host path.
	const city = "/HOST_ENV_SENTINEL/city"
	const externalRig = "/HOST_ENV_SENTINEL_EXTERNAL_RIG"
	for _, tc := range []struct {
		name                  string
		inherited, outsideRig bool
	}{
		{"projection_only/in_city", false, false},
		{"projection_only/external_rig", false, true},
		{"inherited/in_city", true, false},
		{"inherited/external_rig", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			if tc.inherited {
				env = hostContextSentinels4a(false)
			}
			for _, key := range []string{"GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_STORE_ROOT", "GC_BEADS_SCOPE_ROOT", "GT_ROOT"} {
				env[key] = city
			}
			env["GC_DIR"], env["GC_RIG_ROOT"], env["BEADS_DIR"] = city+"/rig", city+"/rig", city+"/rig/.beads"
			env["GC_CITY_RUNTIME_DIR"] = city + "/.gc/runtime"
			env["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"] = city + "/.gc/runtime/trace.log"
			env["GC_PACK_STATE_DIR"], env["GC_PACK_DIR"] = city+"/.gc/runtime/packs", city+"/packs/fixture"
			if tc.outsideRig {
				env["GC_RIG_ROOT"] = externalRig
			}
			pod := buildHostEnvPod4a(t, runtime.Config{Command: "fixture-agent", WorkDir: city + "/rig", Env: env}, false)
			audit := pod.DeepCopy()
			for i := range audit.Spec.Containers {
				for j := range audit.Spec.Containers[i].Env {
					item := &audit.Spec.Containers[i].Env[j]
					switch {
					case item.Name == "GC_REMOTE_STAGE_CONTROLLER" && item.Value == city:
						// Exemption 1, ga-61pa5gih.4: remote-stage refusal input.
						item.Value = "<remote-stage-controller>"
					case tc.outsideRig && item.Name == "GC_RIG_ROOT" && item.Value == externalRig:
						// Exemption 3, ga-61pa5gih.8: external rig path staging.
						item.Value = "<external-rig-root>"
					}
				}
				for j := range audit.Spec.Containers[i].VolumeMounts {
					mount := &audit.Spec.Containers[i].VolumeMounts[j]
					if mount.Name == "city" && mount.MountPath == city {
						// Exemption 2, ga-61pa5gih.4: staged absolute city mount.
						mount.MountPath = "<staged-city-mount>"
					}
				}
			}
			if bytes.Contains(marshalHostEnvPod4a(t, audit), []byte("HOST_ENV_SENTINEL")) {
				t.Error("serialized Pod retains an inherited host path beyond the exact three approved exemptions")
			}
		})
	}
}

func hostContextSentinels4a(windows bool) map[string]string {
	env := make(map[string]string, len(hostContextKeys4a))
	for _, key := range hostContextKeys4a {
		env[key] = "/HOST_ENV_SENTINEL/" + key
		if windows {
			env[key] = `C:\Users\HOST_ENV_SENTINEL\` + key
			if key == "PATH" {
				env[key] = `C:\Windows\System32;C:\tools\HOST_ENV_SENTINEL_PATH`
			}
		}
	}
	return env
}

func buildHostEnvPod4a(t *testing.T, cfg runtime.Config, prebaked bool) *corev1.Pod {
	t.Helper()
	p := newProviderWithOps(newFakeK8sOps())
	p.prebaked = prebaked
	pod, err := buildPod("host-env-fixture", cfg, p)
	if err != nil {
		t.Fatalf("buildPod: %v", err)
	}
	if len(pod.Spec.Containers) != 1 {
		t.Fatalf("agent container count=%d, want 1", len(pod.Spec.Containers))
	}
	return pod
}

func marshalHostEnvPod4a(t *testing.T, pod *corev1.Pod) []byte {
	t.Helper()
	data, err := json.Marshal(pod)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func effectivePodEnv4a(items []corev1.EnvVar) map[string]string {
	out := map[string]string{}
	for _, item := range items {
		if item.ValueFrom == nil {
			out[item.Name] = item.Value
		}
	}
	return out
}
