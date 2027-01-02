//go:build integration

package k8s

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
)

// This HTTP boundary records actual client-go requests by verb/resource. The
// fake exec refusal makes the legacy positive control observable without an
// SPDY server; channel tests must never reach that refusal.
func channelHTTPProvider(t *testing.T) (*Provider, *corev1.Pod, func() map[string]int) {
	t.Helper()
	clearDoltAndCityEnv(t)
	clearSchedulingEnv(t)
	_, _, pod := channelRoutingFixture()
	pod.UID = "http-fixture-uid"
	pod.Annotations["gc-launch-id"] = verifierLaunchID
	pod.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}
	var mu sync.Mutex
	counts := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resource := "pods"
		if strings.HasSuffix(r.URL.Path, "/exec") {
			resource = "pods/exec"
		}
		mu.Lock()
		counts[r.Method+" "+resource]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		var object any
		switch {
		case resource == "pods/exec":
			w.WriteHeader(http.StatusForbidden)
			object = metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: "Failure", Reason: metav1.StatusReasonForbidden, Code: http.StatusForbidden, Message: "fixture refuses SPDY"}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pods/"+pod.Name):
			object = pod
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pods"):
			object = corev1.PodList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"}, Items: []corev1.Pod{*pod}}
		default:
			t.Errorf("unexpected apiserver request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode(object); err != nil {
			t.Errorf("writing apiserver response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	data := fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- name: fixture\n  cluster:\n    server: %s\ncontexts:\n- name: channel-http\n  context:\n    cluster: fixture\ncurrent-context: channel-http\n", server.URL)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"KUBECONFIG": path, "KUBERNETES_SERVICE_HOST": "", "KUBERNETES_SERVICE_PORT": "", "GC_K8S_CONTEXT": "channel-http", "GC_K8S_NAMESPACE": "test-ns"} {
		t.Setenv(key, value)
	}
	p, err := NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	return p, pod, func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		copyCounts := map[string]int{}
		for key, count := range counts {
			copyCounts[key] = count
		}
		return copyCounts
	}
}

func TestChannelApiserverExecCounterObservesLegacyControl(t *testing.T) {
	p, pod, counts := channelHTTPProvider(t)
	delete(pod.Annotations, "gc-launch-id")
	if _, _, err := p.Exec(t.Context(), "city/session", []string{"true"}); err == nil {
		t.Fatal("legacy exec ignored the fixture's SPDY refusal")
	}
	got := counts()
	if got["GET pods"] == 0 || got["POST pods/exec"] == 0 {
		t.Fatalf("verb/resource counter did not observe real legacy requests: %v", got)
	}
}

func TestChannelApiserverCountsProveEverySiteAvoidsSPDY(t *testing.T) {
	for _, state := range []string{"no hub", "authenticated"} {
		t.Run(state, func(t *testing.T) {
			for _, site := range channelSteadySites() {
				t.Run(site.name, func(t *testing.T) {
					p, pod, counts := channelHTTPProvider(t)
					if state == "authenticated" {
						channelSteadyExecutables(t)
						rig := newChannelAdapterRig(t, func(cfg *boxchannel.HubConfig) { cfg.VerifyPod = p.verifyChannelPod })
						WithChannelHub(rig.hub)(p)
						rig.box(t, pod.Labels["gc-session"], verifierLaunchID, pod.Name, string(pod.UID))
					}
					var got channelSiteResult
					if state == "authenticated" && site.name == "Exec" {
						out, code, err := p.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", "printf 'raw\\000\\377\\n'"})
						got = channelSiteResult{output: string(out), code: code, err: err}
					} else {
						got = site.invoke(p, pod)
					}
					if state == "no hub" && site.typedError && !errors.Is(got.err, runtime.ErrRuntimeUnavailable) {
						t.Errorf("unavailable channel lost its typed cause: %v", got.err)
					}
					if state == "authenticated" && !reflect.DeepEqual(got, site.legacy) {
						t.Errorf("healthy channel result = %+v, want %+v", got, site.legacy)
					}
					for key, count := range counts() {
						if strings.HasSuffix(key, " pods/exec") && count != 0 {
							t.Errorf("%s %s made forbidden steady SPDY requests: %s=%d", state, site.name, key, count)
						}
					}
				})
			}
		})
	}
}
