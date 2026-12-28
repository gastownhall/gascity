package k8s

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// httpCredentialHostKeys are the Beads Cloud http credential-ladder pointers
// the controller projects into every session of an http city. On a pod they
// name controller-host files, helpers and networks.
var httpCredentialHostKeys = []string{
	"BEADS_CREDENTIALS_FILE", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE", "BEADS_HTTP_ALLOW_INSECURE",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
}

const rawHTTPTokenSentinel = "raw-beads-bearer-SENTINEL"

func httpCredentialProjection() map[string]string {
	env := map[string]string{"GC_AGENT": "mayor", runtime.BeadsHTTPTokenEnv: rawHTTPTokenSentinel}
	for _, key := range httpCredentialHostKeys {
		env[key] = "/HOST_ENV_SENTINEL/" + key
	}
	return env
}

func TestBuildPodKeepsHTTPCredentialProjectionOutOfThePod(t *testing.T) {
	for _, prebaked := range []bool{false, true} {
		var stderr bytes.Buffer
		p := newProviderWithOps(newFakeK8sOps())
		p.prebaked = prebaked
		p.stderr = &stderr
		p.cityName = "fixture-city"
		pod, err := buildPod("http-creds", runtime.Config{Command: "fixture-agent", Env: httpCredentialProjection()}, p)
		if err != nil {
			t.Fatalf("buildPod: %v", err)
		}
		for _, container := range append(pod.Spec.InitContainers, pod.Spec.Containers...) {
			for _, item := range container.Env {
				if item.Name == runtime.BeadsHTTPTokenEnv {
					t.Errorf("container %s carries BEADS_HTTP_TOKEN (valueFrom %v)", container.Name, item.ValueFrom != nil)
				}
				for _, key := range httpCredentialHostKeys {
					if item.Name == key {
						t.Errorf("container %s carries the controller's %s", container.Name, key)
					}
				}
			}
		}
		encoded := marshalHostEnvPod4a(t, pod)
		if bytes.Contains(encoded, []byte(rawHTTPTokenSentinel)) {
			t.Error("the raw bearer appears in the serialized Pod")
		}
		if bytes.Contains(encoded, []byte("HOST_ENV_SENTINEL")) {
			t.Error("a controller host credential pointer appears in the serialized Pod")
		}
		if got := stderr.String(); !strings.Contains(got, `agent "mayor"`) || !strings.Contains(got, `city "fixture-city"`) || !strings.Contains(got, "BEADS_HTTP_TOKEN") {
			t.Errorf("dropping the raw token must warn naming the agent and city; stderr=%q", got)
		}
		if strings.Contains(stderr.String(), rawHTTPTokenSentinel) {
			t.Error("the warning leaks the token")
		}
	}
}

func TestBuildPodWarnsOncePerAgentAboutADroppedHTTPToken(t *testing.T) {
	var stderr bytes.Buffer
	p := newProviderWithOps(newFakeK8sOps())
	p.stderr = &stderr
	for i := 0; i < 3; i++ {
		if _, err := buildPod("http-creds", runtime.Config{Command: "fixture-agent", Env: httpCredentialProjection()}, p); err != nil {
			t.Fatalf("buildPod: %v", err)
		}
	}
	if n := strings.Count(stderr.String(), "BEADS_HTTP_TOKEN"); n != 1 {
		t.Errorf("warned %d times for one agent, want 1: %q", n, stderr.String())
	}
	// A pinned empty token (the controller holds none) is no credential.
	var quiet bytes.Buffer
	pinned := newProviderWithOps(newFakeK8sOps())
	pinned.stderr = &quiet
	if _, err := buildPod("http-creds", runtime.Config{Command: "fixture-agent", Env: map[string]string{"GC_AGENT": "mayor", runtime.BeadsHTTPTokenEnv: ""}}, pinned); err != nil {
		t.Fatalf("buildPod: %v", err)
	}
	if quiet.Len() != 0 {
		t.Errorf("a pinned empty token must not warn: %q", quiet.String())
	}
}

// An operator points a pod at its own mounted credentials file, helper or
// proxy by authoring the key in config; that value is the pod's and is
// forwarded. An operator-authored raw token still never becomes a Pod-spec
// literal: [session.k8s] secret_env refuses BEADS_ names, so there is no
// secretKeyRef form for it either.
func TestBuildPodForwardsOperatorAuthoredHTTPPointersButNeverTheToken(t *testing.T) {
	operator := map[string]string{runtime.BeadsHTTPTokenEnv: "operator-" + rawHTTPTokenSentinel}
	for _, key := range httpCredentialHostKeys {
		operator[key] = "/pod/configured/" + key
	}
	env := httpCredentialProjection()
	env[runtime.BeadsHTTPTokenEnv] = operator[runtime.BeadsHTTPTokenEnv]
	var stderr bytes.Buffer
	p := newProviderWithOps(newFakeK8sOps())
	p.stderr = &stderr
	pod, err := buildPod("http-creds", runtime.Config{Command: "fixture-agent", Env: env, OperatorEnv: operator}, p)
	if err != nil {
		t.Fatalf("buildPod: %v", err)
	}
	actual := effectivePodEnv4a(pod.Spec.Containers[0].Env)
	for _, key := range httpCredentialHostKeys {
		if actual[key] != operator[key] {
			t.Errorf("operator-authored %s = %q, want %q", key, actual[key], operator[key])
		}
	}
	if _, ok := actual[runtime.BeadsHTTPTokenEnv]; ok {
		t.Error("an operator-authored raw token became a Pod-spec env entry")
	}
	if bytes.Contains(marshalHostEnvPod4a(t, pod), []byte(rawHTTPTokenSentinel)) {
		t.Error("the operator's raw bearer appears in the serialized Pod")
	}
	if !strings.Contains(stderr.String(), "BEADS_HTTP_TOKEN") {
		t.Error("dropping an operator-authored token must warn too")
	}
}
