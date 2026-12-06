package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionk8s "github.com/gastownhall/gascity/internal/runtime/k8s"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// T11 crosses the actual start entry points and the existing K8s constructor
// seam. The sentinel ends startup before it launches a controller or an agent.
func TestK8sPodInformerControllerOptInAndCLIDirect(t *testing.T) {
	for _, route := range []string{"cli-construction", "one-shot-start", "standalone-controller", "supervisor-controller"} {
		t.Run(route, func(t *testing.T) {
			clearGCEnv(t)
			t.Setenv("GC_HOME", t.TempDir())
			t.Setenv("GC_BEADS", "file")
			t.Setenv("GC_DOLT", "skip")
			t.Chdir(t.TempDir())
			cityPath := t.TempDir()
			if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
				t.Fatal(err)
			}
			cityTOML := "[workspace]\nname = \"informer-city\"\n[beads]\nprovider = \"file\"\n[session]\nprovider = \"k8s\"\n[daemon]\nsession_reconciler = \"legacy\"\n"
			if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
				t.Fatal(err)
			}
			stop := errors.New("test constructor reached: stop before runtime launch")
			var optIns, constructions int
			var optInContext context.Context
			oldEnable, oldConstructor := enableK8sPodInformer, newSeamBackedK8sProvider
			t.Cleanup(func() { enableK8sPodInformer, newSeamBackedK8sProvider = oldEnable, oldConstructor })
			enableK8sPodInformer = func(ctx context.Context) {
				optIns++
				optInContext = ctx
				if ctx == nil || ctx.Done() == nil {
					t.Error("controller informer must have a cancellable lifetime")
				}
			}
			newSeamBackedK8sProvider = func(sessionk8s.PodSecurityConfig, []runtime.K8sSecretEnv, []runtime.K8sSecretMount, string) (runtime.Provider, error) {
				constructions++
				return nil, stop
			}
			var stdout, stderr bytes.Buffer
			switch route {
			case "cli-construction":
				if _, err := k8sProviderFromSession(config.K8sConfig{}, "informer-city"); !errors.Is(err, stop) {
					t.Fatalf("CLI constructor = %v, want sentinel", err)
				}
			case "one-shot-start", "standalone-controller":
				if code := doStartStandalone([]string{cityPath}, route == "standalone-controller", &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), stop.Error()) {
					t.Fatalf("start did not reach K8s constructor: code=%d stderr=%s", code, stderr.String())
				}
			case "supervisor-controller":
				oldPrepare := supervisorPrepareCity
				t.Cleanup(func() { supervisorPrepareCity = oldPrepare })
				supervisorPrepareCity = func(string, string, *config.City, io.Writer, func(string)) error { return nil }
				reg := supervisor.NewRegistry(supervisor.RegistryPath())
				if err := reg.Register(cityPath, "informer-city"); err != nil {
					t.Fatal(err)
				}
				startOneCity(supervisor.CityEntry{Path: cityPath, Name: "informer-city"}, reg, newCityRegistry(), supervisor.PublicationConfig{}, &stdout, &stderr)
				if !strings.Contains(stderr.String(), stop.Error()) {
					t.Fatalf("supervisor did not reach K8s constructor: %s", stderr.String())
				}
			}
			if constructions != 1 {
				t.Errorf("K8s constructions = %d, want 1", constructions)
			}
			want := 0
			if strings.HasSuffix(route, "-controller") {
				want = 1
			}
			if optIns != want {
				t.Errorf("%s informer opt-ins = %d, want %d", route, optIns, want)
			}
			if optInContext != nil {
				select {
				case <-optInContext.Done():
				default:
					t.Error("failed controller startup left informer context alive")
				}
			}
		})
	}
}
