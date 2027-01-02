package k8s

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	corev1 "k8s.io/api/core/v1"
	kuberuntime "k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	"github.com/gastownhall/gascity/internal/testutil"
)

func channelLaunchHub(t *testing.T) (*boxchannel.Hub, []byte) {
	t.Helper()
	return channelLaunchHubWithConfig(t, nil)
}

func channelLaunchHubWithConfig(t *testing.T, mutate func(*boxchannel.HubConfig)) (*boxchannel.Hub, []byte) {
	t.Helper()
	dir := t.TempDir()
	master := bytes.Repeat([]byte{0xa5}, 32)
	if err := os.WriteFile(filepath.Join(dir, "master"), master, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := boxchannel.HubConfig{
		Endpoint: "wss://127.0.0.1:8443", TLSMode: "pinned",
		MasterKeyPath: filepath.Join(dir, "master"), IdentityDir: filepath.Join(dir, "identity"),
		HandshakeDeadline: 2 * time.Second, HelloCap: 4096, MaxPreAuth: 4,
		PingInterval: 3 * time.Second, MissedPings: 4, ExecDeadline: 17 * time.Second,
		CancelGrace: 700 * time.Millisecond, ReconnectMin: 150 * time.Millisecond, ReconnectMax: 2300 * time.Millisecond,
		MaxInflight: 7, OutputCap: 131071,
		PodSynced: func() bool { return true },
		VerifyPod: func(context.Context, string, string, string) (bool, error) { return true, nil },
		Meter:     noop.NewMeterProvider().Meter("channel-launch-test"),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	hub, err := boxchannel.NewHub(cfg)
	if err != nil || hub == nil {
		t.Fatalf("constructing the channel Secret writer: %v", err)
	}
	return hub, master
}

// captureChannelLaunch drives the actual Start and realK8sOps paths up to pod
// creation, then injects a pod-create failure. It records the fake clientset's
// actual Kubernetes actions, including Secret cleanup after that failure.
func captureChannelLaunch(t *testing.T, raw string, cfg runtime.Config, security PodSecurityConfig) (*corev1.Pod, *corev1.Secret, []clienttesting.Action, []byte) {
	t.Helper()
	hub, master := channelLaunchHub(t)
	return captureChannelLaunchWithHub(t, hub, master, raw, cfg, security)
}

func captureChannelLaunchWithHub(t *testing.T, hub *boxchannel.Hub, master []byte, raw string, cfg runtime.Config, security PodSecurityConfig) (*corev1.Pod, *corev1.Secret, []clienttesting.Action, []byte) {
	t.Helper()
	client := k8sfake.NewClientset()
	var pod *corev1.Pod
	stop := errors.New("injected pod creation refusal")
	client.PrependReactor("create", "pods", func(action clienttesting.Action) (bool, kuberuntime.Object, error) {
		pod = action.(clienttesting.CreateAction).GetObject().(*corev1.Pod).DeepCopy()
		return true, nil, stop
	})
	p := newProviderWithOps(&realK8sOps{clientset: client, namespace: "test-ns"})
	p.podSecurity = security
	WithChannelHub(hub)(p)
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	if err := p.Start(ctx, raw, cfg); !errors.Is(err, stop) {
		t.Fatalf("Start did not reach the injected pod creation failure: %v", err)
	}
	if pod == nil {
		t.Fatal("Start did not submit a pod")
	}
	var secret *corev1.Secret
	for _, action := range client.Actions() {
		if action.Matches("create", "secrets") {
			if secret != nil {
				t.Fatal("one launch created more than one Secret")
			}
			secret = action.(clienttesting.CreateAction).GetObject().(*corev1.Secret).DeepCopy()
		}
	}
	if secret == nil {
		t.Fatal("enabled Start never created the per-launch derived-key Secret")
	}
	return pod, secret, client.Actions(), master
}

func TestChannelNextLaunchUsesItsBoundHubSettingsSnapshot(t *testing.T) {
	first, master := channelLaunchHub(t)
	_, oldSecret, _, _ := captureChannelLaunchWithHub(t, first, master, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	oldSettings := bytes.Clone(oldSecret.Data["settings.json"])
	next, nextMaster := channelLaunchHubWithConfig(t, func(cfg *boxchannel.HubConfig) {
		cfg.PingInterval = 7 * time.Second
		cfg.OutputCap = 131073
		cfg.HelloCap, cfg.MaxPreAuth = 8192, 9
	})
	_, nextSecret, _, _ := captureChannelLaunchWithHub(t, next, nextMaster, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	var settings map[string]int64
	if err := json.Unmarshal(nextSecret.Data["settings.json"], &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings) != 8 || settings["ping_interval"] != int64(7*time.Second) || settings["output_cap"] != 131073 {
		t.Fatalf("next launch lost its new hub snapshot or leaked hub-only values: %v", settings)
	}
	if !bytes.Equal(oldSettings, oldSecret.Data["settings.json"]) || bytes.Equal(oldSettings, nextSecret.Data["settings.json"]) {
		t.Fatal("next hub changed the old launch's settings or reused them")
	}
}

func TestChannelLaunchCreatesSecretBeforePodAndDeletesItOnPodFailure(t *testing.T) {
	_, secret, actions, _ := captureChannelLaunch(t, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	var got []string
	for _, action := range actions {
		if action.GetResource().Resource == "secrets" || action.Matches("create", "pods") {
			got = append(got, action.GetVerb()+" "+action.GetResource().Resource)
		}
		if action.GetResource().Resource == "secrets" {
			if action.GetNamespace() != "test-ns" || !slices.Contains([]string{"create", "update", "delete"}, action.GetVerb()) {
				t.Fatalf("Secret action violates the namespaced create/update/delete boundary: %#v", action)
			}
			if action.Matches("delete", "secrets") && action.(clienttesting.DeleteAction).GetName() != secret.Name {
				t.Fatal("failed Start deleted a different launch's Secret")
			}
		}
	}
	if want := []string{"create secrets", "create pods", "delete secrets"}; !slices.Equal(got, want) {
		t.Fatalf("launch resource ordering = %v, want %v", got, want)
	}
	if len(secret.OwnerReferences) != 0 {
		t.Fatal("Secret claimed a pod owner before the API assigned a UID")
	}
}

func TestChannelLaunchUsesOneCanonicalIdentityAndSanitizedSessionKey(t *testing.T) {
	for _, raw := range []string{"city/session", "city session", "ci雪ty/session"} {
		t.Run(raw, func(t *testing.T) {
			pod, secret, _, master := captureChannelLaunch(t, raw, runtime.Config{Command: "sample"}, PodSecurityConfig{})
			launch, session := pod.Annotations["gc-launch-id"], pod.Labels["gc-session"]
			if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(launch) {
				t.Fatalf("launch annotation is not canonical 16-byte lowercase hex: %q", launch)
			}
			if !strings.Contains(secret.Name, launch) || session != SanitizeLabel(raw) || session == raw {
				t.Fatalf("pod/Secret identities diverge: session=%q launch=%q Secret=%q", session, launch, secret.Name)
			}
			var info []byte
			for _, field := range []string{"gc-box.v1", session, launch} {
				info = binary.BigEndian.AppendUint32(info, uint32(len([]byte(field))))
				info = append(info, []byte(field)...)
			}
			key, err := hkdf.Key(sha256.New, master, nil, string(info), 32)
			if err != nil || string(secret.Data["launch_key"]) != hex.EncodeToString(key) {
				t.Fatal("provider Secret key was not derived from the pod's exact sanitized session and canonical launch")
			}
			if pod.Annotations["gc-session-name"] != raw {
				t.Fatal("public raw session annotation was not preserved")
			}
		})
	}
}

func TestChannelLaunchSecretContainsOnlyTypedMountedInputs(t *testing.T) {
	pod, secret, _, master := captureChannelLaunch(t, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	keys := make([]string, 0, len(secret.Data))
	for key := range secret.Data {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"endpoint", "launch_key", "settings.json", "tls_mode", "tls_pin"}) || len(secret.StringData) != 0 {
		t.Fatalf("per-launch Secret keys = %v; want only the approved typed mount", keys)
	}
	var settings map[string]int64
	if err := json.Unmarshal(secret.Data["settings.json"], &settings); err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{
		"ping_interval": int64(3 * time.Second), "missed_pings": 4, "exec_deadline": int64(17 * time.Second),
		"cancel_grace": int64(700 * time.Millisecond), "reconnect_min": int64(150 * time.Millisecond),
		"reconnect_max": int64(2300 * time.Millisecond), "max_inflight": 7, "output_cap": 131071,
	}
	if !reflect.DeepEqual(settings, want) {
		t.Fatalf("box settings = %v, want all eight configured fields and no hub-only settings", settings)
	}
	podJSON, err := json.Marshal(pod)
	if err != nil {
		t.Fatal(err)
	}
	derived, err := hex.DecodeString(string(secret.Data["launch_key"]))
	if err != nil || len(derived) != 32 {
		t.Fatal("Secret launch_key is not a 32-byte hex-encoded derived key")
	}
	for _, credential := range [][]byte{master, []byte(hex.EncodeToString(master)), []byte(base64.StdEncoding.EncodeToString(master)), secret.Data["launch_key"], []byte(base64.StdEncoding.EncodeToString(derived))} {
		if bytes.Contains(podJSON, credential) {
			t.Fatal("master or derived launch key escaped into the Pod JSON")
		}
	}
	if string(secret.Data["tls_mode"]) != "pinned" || string(secret.Data["endpoint"]) != "wss://127.0.0.1:8443" {
		t.Fatal("Secret trust or endpoint differs from its hub")
	}
}

func TestChannelLaunchMountsCurrentPodIdentityReadOnly(t *testing.T) {
	pod, secret, _, _ := captureChannelLaunch(t, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	container := pod.Spec.Containers[0]
	for _, mountPath := range []string{boxchannel.DefaultSecretDir, boxchannel.DefaultPodInfoDir} {
		var volume *corev1.Volume
		for _, mount := range container.VolumeMounts {
			if mount.MountPath == mountPath {
				if !mount.ReadOnly {
					t.Fatalf("box input mount %s is writable", mountPath)
				}
				for i := range pod.Spec.Volumes {
					if pod.Spec.Volumes[i].Name == mount.Name {
						volume = &pod.Spec.Volumes[i]
					}
				}
			}
		}
		if volume == nil {
			t.Fatalf("missing box input mount %s", mountPath)
		}
		if mountPath == boxchannel.DefaultSecretDir {
			if volume.Secret == nil || volume.Secret.SecretName != secret.Name {
				t.Fatal("box does not mount this launch's Secret")
			}
			continue
		}
		if volume.DownwardAPI == nil {
			t.Fatal("pod identity mount is not a downward API projection")
		}
		got := map[string]string{}
		for _, item := range volume.DownwardAPI.Items {
			if item.FieldRef != nil {
				got[item.Path] = item.FieldRef.FieldPath
			}
		}
		want := map[string]string{
			"session": "metadata.labels['gc-session']", "launch_id": "metadata.annotations['gc-launch-id']",
			"pod_name": "metadata.name", "pod_uid": "metadata.uid",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("downward API inputs = %v, want %v", got, want)
		}
	}
	if len(container.Ports) != 0 {
		t.Fatal("outbound-only box added an inbound container port")
	}
}

func TestChannelLaunchPreservesShellArgsAndRestrictedIdentity(t *testing.T) {
	for _, command := range []string{"sample 'quoted value'", "sample\nsecond --", "-- -leading"} {
		t.Run(command, func(t *testing.T) {
			uid, gid, group := int64(23456), int64(34567), int64(45678)
			security := PodSecurityConfig{RunAsUser: &uid, RunAsGroup: &gid, FSGroup: &group}
			cfg := runtime.Config{Command: command, PreStart: []string{"printf '%s' 'a quoted setup'\n"}}
			on, _, _, _ := captureChannelLaunch(t, "city/session", cfg, security)
			p := newProviderWithOps(newFakeK8sOps())
			p.podSecurity = security
			off, err := buildPod("city/session", cfg, p)
			if err != nil {
				t.Fatal(err)
			}
			box, legacy := on.Spec.Containers[0], off.Spec.Containers[0]
			if !slices.Equal(box.Args, legacy.Args) {
				t.Fatal("enabled wrapper changed the legacy shell's Args")
			}
			if !reflect.DeepEqual(box.SecurityContext, legacy.SecurityContext) || !reflect.DeepEqual(on.Spec.SecurityContext, off.Spec.SecurityContext) {
				t.Fatal("enabled wrapper changed Restricted security or configured UID/GID/fsGroup")
			}
			joined := strings.Join(box.Command, " ")
			if !strings.Contains(joined, "/usr/local/bin/gc box-agent serve") || !strings.HasSuffix(joined, " -- /bin/sh -c") || !slices.Contains(box.Command, "/usr/bin/tini") {
				t.Fatalf("enabled pod lacks the approved tini/box/shell supervision chain: %q", box.Command)
			}
		})
	}
}

func TestChannelIndependentStartsUseDifferentLaunchSecrets(t *testing.T) {
	firstPod, firstSecret, _, _ := captureChannelLaunch(t, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	secondPod, secondSecret, _, _ := captureChannelLaunch(t, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	if firstPod.Annotations["gc-launch-id"] == secondPod.Annotations["gc-launch-id"] || firstSecret.Name == secondSecret.Name || bytes.Equal(firstSecret.Data["launch_key"], secondSecret.Data["launch_key"]) {
		t.Fatal("independent starts reused a launch identity, Secret name or derived key")
	}
}
