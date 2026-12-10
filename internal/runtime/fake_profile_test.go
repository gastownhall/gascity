package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/acp"
	"github.com/gastownhall/gascity/internal/runtime/exec"
	"github.com/gastownhall/gascity/internal/runtime/herdr"
	"github.com/gastownhall/gascity/internal/runtime/k8s"
	"github.com/gastownhall/gascity/internal/runtime/ssh"
	"github.com/gastownhall/gascity/internal/runtime/subprocess"
	"github.com/gastownhall/gascity/internal/runtime/t3bridge"
	"github.com/gastownhall/gascity/internal/runtime/tmux"
)

// optionalInterfaces are the runtime package's optional provider
// interfaces, by name. TestOptionalInterfacesAreListed keeps it complete.
var optionalInterfaces = map[string]reflect.Type{
	"AttachmentObserverWithError":     reflect.TypeFor[runtime.AttachmentObserverWithError](),
	"BackgroundWorkObserver":          reflect.TypeFor[runtime.BackgroundWorkObserver](),
	"BackgroundWorkStopper":           reflect.TypeFor[runtime.BackgroundWorkStopper](),
	"BackendListingProvider":          reflect.TypeFor[runtime.BackendListingProvider](),
	"BackendsProvider":                reflect.TypeFor[runtime.BackendsProvider](),
	"ConditionalProcessTableScanner":  reflect.TypeFor[runtime.ConditionalProcessTableScanner](),
	"DeadRuntimeSessionChecker":       reflect.TypeFor[runtime.DeadRuntimeSessionChecker](),
	"DialogProvider":                  reflect.TypeFor[runtime.DialogProvider](),
	"EnvironmentBatchProvider":        reflect.TypeFor[runtime.EnvironmentBatchProvider](),
	"ExecProvider":                    reflect.TypeFor[runtime.ExecProvider](),
	"FreshByConstruction":             reflect.TypeFor[runtime.FreshByConstruction](),
	"FencedInputProvider":             reflect.TypeFor[runtime.FencedInputProvider](),
	"FencedInteractionProvider":       reflect.TypeFor[runtime.FencedInteractionProvider](),
	"FreshActivityProvider":           reflect.TypeFor[runtime.FreshActivityProvider](),
	"HeldFileProvider":                reflect.TypeFor[runtime.HeldFileProvider](),
	"FreshLivenessObserver":           reflect.TypeFor[runtime.FreshLivenessObserver](),
	"IdentityObserver":                reflect.TypeFor[runtime.IdentityObserver](),
	"IdentitySidecarProvider":         reflect.TypeFor[runtime.IdentitySidecarProvider](),
	"IdleProbeBudgetProvider":         reflect.TypeFor[runtime.IdleProbeBudgetProvider](),
	"IdleSnapshotProvider":            reflect.TypeFor[runtime.IdleSnapshotProvider](),
	"IdleWaitProvider":                reflect.TypeFor[runtime.IdleWaitProvider](),
	"ImmediateNudgeProvider":          reflect.TypeFor[runtime.ImmediateNudgeProvider](),
	"InputClearProvider":              reflect.TypeFor[runtime.InputClearProvider](),
	"InteractionProvider":             reflect.TypeFor[runtime.InteractionProvider](),
	"InterruptBoundaryWaitProvider":   reflect.TypeFor[runtime.InterruptBoundaryWaitProvider](),
	"InterruptNoteProvider":           reflect.TypeFor[runtime.InterruptNoteProvider](),
	"InterruptedTurnResetProvider":    reflect.TypeFor[runtime.InterruptedTurnResetProvider](),
	"InventoryGate":                   reflect.TypeFor[runtime.InventoryGate](),
	"InventoryLister":                 reflect.TypeFor[runtime.InventoryLister](),
	"InventoryProvider":               reflect.TypeFor[runtime.InventoryProvider](),
	"KeyedNudgeProvider":              reflect.TypeFor[runtime.KeyedNudgeProvider](),
	"ListingAttestation":              reflect.TypeFor[runtime.ListingAttestation](),
	"LocalTranscriptProvider":         reflect.TypeFor[runtime.LocalTranscriptProvider](),
	"LivenessObserver":                reflect.TypeFor[runtime.LivenessObserver](),
	"LivenessObserverWithError":       reflect.TypeFor[runtime.LivenessObserverWithError](),
	"ProcessTableScanner":             reflect.TypeFor[runtime.ProcessTableScanner](),
	"ProgramCaptureHealer":            reflect.TypeFor[runtime.ProgramCaptureHealer](),
	"ProgramStatusHoldProvider":       reflect.TypeFor[runtime.ProgramStatusHoldProvider](),
	"ProgramStatusProvider":           reflect.TypeFor[runtime.ProgramStatusProvider](),
	"ProgramStatusShadowProvider":     reflect.TypeFor[runtime.ProgramStatusShadowProvider](),
	"RelaunchProvider":                reflect.TypeFor[runtime.RelaunchProvider](),
	"Router":                          reflect.TypeFor[runtime.Router](),
	"ServerDeathConfirmer":            reflect.TypeFor[runtime.ServerDeathConfirmer](),
	"ServerLifecycleProvider":         reflect.TypeFor[runtime.ServerLifecycleProvider](),
	"SessionBindingProvider":          reflect.TypeFor[runtime.SessionBindingProvider](),
	"SessionEventProvider":            reflect.TypeFor[runtime.SessionEventProvider](),
	"SessionObjectKiller":             reflect.TypeFor[runtime.SessionObjectKiller](),
	"SessionRosterProvider":           reflect.TypeFor[runtime.SessionRosterProvider](),
	"SharedListing":                   reflect.TypeFor[runtime.SharedListing](),
	"SleepCapabilityProvider":         reflect.TypeFor[runtime.SleepCapabilityProvider](),
	"StartupNudgeHandbackProvider":    reflect.TypeFor[runtime.StartupNudgeHandbackProvider](),
	"SteerCapabilityProvider":         reflect.TypeFor[runtime.SteerCapabilityProvider](),
	"TmuxSubtreeFence":                reflect.TypeFor[runtime.TmuxSubtreeFence](),
	"TransportCapabilityProvider":     reflect.TypeFor[runtime.TransportCapabilityProvider](),
	"TurnEventProvider":               reflect.TypeFor[runtime.TurnEventProvider](),
	"TurnFenceProvider":               reflect.TypeFor[runtime.TurnFenceProvider](),
	"TurnInterruptCapabilityProvider": reflect.TypeFor[runtime.TurnInterruptCapabilityProvider](),
	"TurnObservationProvider":         reflect.TypeFor[runtime.TurnObservationProvider](),
	"TurnRunningProvider":             reflect.TypeFor[runtime.TurnRunningProvider](),
	"UnattendedSessionStopper":        reflect.TypeFor[runtime.UnattendedSessionStopper](),
	"V2ReadinessReporter":             reflect.TypeFor[runtime.V2ReadinessReporter](),
}

// notOptional are the package's exported interfaces that are not optional
// provider capabilities.
var notOptional = []string{"Attachment", "Carrier", "MetaStore", "Place", "Provider", "ProfileBackend", "Runtime", "Transport"}

// implemented lists the optional interfaces p implements, sorted.
func implemented(p any) []string {
	var got []string
	for name, it := range optionalInterfaces {
		if reflect.TypeOf(p).Implements(it) {
			got = append(got, name)
		}
	}
	slices.Sort(got)
	return got
}

// Kills an optional interface added to the package and left off the list,
// which the profile and forwarding tests would then not check.
func TestOptionalInterfacesAreListed(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, s := range g.Specs {
				ts, ok := s.(*ast.TypeSpec)
				if !ok || !ts.Name.IsExported() {
					continue
				}
				if _, iface := ts.Type.(*ast.InterfaceType); !iface {
					continue
				}
				if _, listed := optionalInterfaces[ts.Name.Name]; !listed && !slices.Contains(notOptional, ts.Name.Name) {
					t.Errorf("%s: interface %s is neither an optional interface nor listed as not one", file, ts.Name.Name)
				}
			}
		}
	}
}

// productionBackends builds each profiled backend's provider as the runtime
// registry does (cmd/gc/runtime_registry.go): the seam-backed provider, or
// herdr's own. tmux's is its raw provider, which the seam-backed one embeds
// and adds no method to (tmux TestSeamBackedCarriesTheRawSurface):
// constructing it is a tmux test resource.
func productionBackends(t *testing.T) map[runtime.Profile]runtime.Provider {
	t.Helper()
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kubeconfig, []byte(`apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "https://127.0.0.1:1"}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
users: [{name: u, user: {}}]
current-context: c
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", kubeconfig)
	kube, err := k8s.NewSeamBacked()
	if err != nil {
		t.Fatal(err)
	}
	ep, err := ssh.ParseEndpoint("u@h")
	if err != nil {
		t.Fatal(err)
	}
	return map[runtime.Profile]runtime.Provider{
		runtime.ProfileTmux:       &tmux.Provider{},
		runtime.ProfileACP:        acp.NewSeamBacked(acp.Config{}),
		runtime.ProfileSubprocess: subprocess.NewSeamBacked(),
		runtime.ProfileHerdr:      herdr.New("city", t.TempDir(), t.TempDir(), 0, 0),
		runtime.ProfileK8s:        kube,
		runtime.ProfileExec:       exec.NewSeamBacked(execConnectionPack(t)),
		runtime.ProfileExecV2:     exec.NewSeamBacked(execV2Pack(t)),
		runtime.ProfileSSH:        ssh.NewSeamBacked(ep),
		runtime.ProfileT3Bridge:   t3bridge.NewSeamBacked(),
	}
}

// execConnectionPack is an exec pack that declares the exec connection and
// input fencing (proc.exec, input-fence) alone, the tmux-in-a-box shape the
// exec profile models, and answers every other op as /bin/true does.
func execConnectionPack(t *testing.T) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "pack")
	body := "#!/bin/sh\n[ \"$1\" = protocol ] && echo '{\"version\":0,\"capabilities\":[\"proc.exec\",\"input-fence\"]}'\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// execV2Pack is execConnectionPack declaring observe.v1 and
// report-attachment too: v2-ready.
func execV2Pack(t *testing.T) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "pack")
	body := "#!/bin/sh\n[ \"$1\" = protocol ] && echo '{\"version\":0,\"capabilities\":[\"proc.exec\",\"input-fence\",\"observe.v1\",\"report-attachment\"]}'\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// Kills a profile that drifts from its backend: one optional interface more
// or fewer than the provider production builds, other capabilities, another
// answer from a fixed trait (sleep capability, fresh reads, an identity
// sidecar, a transport, an idle-proof budget, a turn-interrupt mode, input
// fencing, response fencing, local transcripts, a steer mode, observable
// identity, v2 readiness, an available inventory, an attested listing, a
// process-table scan), or no backend checked.
func TestFakeProfilesMatchTheirBackends(t *testing.T) {
	backends := productionBackends(t)
	for p := runtime.ProfileTmux; p <= runtime.ProfileExecV2; p++ {
		backend, ok := backends[p]
		if !ok {
			t.Errorf("profile %d: no production backend to match", p)
			continue
		}
		fake := runtime.NewFakeProfile(p, runtime.FullFake{Fake: runtime.NewFake()})
		if got, want := implemented(fake), implemented(backend); !slices.Equal(got, want) {
			t.Errorf("profile %d (%T) implements %v; its backend implements %v", p, backend, got, want)
		}
		if got, want := fake.Capabilities(), backend.Capabilities(); got != want {
			t.Errorf("profile %d (%T) reports %+v; its backend reports %+v", p, backend, got, want)
		}
		if got, want := traits(fake), traits(backend); got != want {
			t.Errorf("profile %s (%T) answers %s; its backend answers %s", p, backend, got, want)
		}
	}
}

// Kills a liveness read trusted to report its failures where it folds them
// into "not running" (herdr's agent query, an exec pack's is-running without
// observe.v1), and one distrusted where it reports them (k8s, ssh,
// t3bridge): each backend production builds, and its profile, answers
// ReportsLivenessFailures as its error-aware read behaves, and every
// FreshReadable one reports its failures.
func TestReportsLivenessFailuresMatchesEachBackend(t *testing.T) {
	want := map[runtime.Profile]bool{
		runtime.ProfileTmux:       true,
		runtime.ProfileACP:        true,
		runtime.ProfileSubprocess: true,
		runtime.ProfileHerdr:      false,
		runtime.ProfileK8s:        true,
		runtime.ProfileExec:       false,
		runtime.ProfileSSH:        true,
		runtime.ProfileT3Bridge:   true,
		runtime.ProfileExecV2:     true,
	}
	backends := productionBackends(t)
	for p := runtime.ProfileTmux; p <= runtime.ProfileExecV2; p++ {
		fake := runtime.NewFakeProfile(p, runtime.FullFake{Fake: runtime.NewFake()})
		for _, sp := range []runtime.Provider{backends[p], fake} {
			if got := runtime.ReportsLivenessFailures(sp); got != want[p] {
				t.Errorf("profile %d (%T): ReportsLivenessFailures = %v, want %v", p, sp, got, want[p])
			}
			if runtime.FreshReadable(sp) && !runtime.ReportsLivenessFailures(sp) {
				t.Errorf("profile %d (%T): FreshReadable but not ReportsLivenessFailures", p, sp)
			}
		}
	}
	if runtime.ReportsLivenessFailures(runtime.NewFake()) {
		t.Error("ReportsLivenessFailures(a Fake without the error-aware read) = true")
	}
}

// traits are p's answers to the optional interfaces that report a backend's
// fixed traits, "-" for one it does not implement.
func traits(p runtime.Provider) string {
	out := []string{"-", "-", "-", "-", "-", "-", "-", "-", "-", "-", "-", "-", "-", "-", "-"}
	if s, ok := p.(runtime.SleepCapabilityProvider); ok {
		out[0] = string(s.SleepCapability("s"))
	}
	if f, ok := p.(runtime.FreshByConstruction); ok {
		out[1] = strconv.FormatBool(f.LivenessReadsFresh())
	}
	if f, ok := p.(runtime.IdentitySidecarProvider); ok {
		out[2] = strconv.FormatBool(f.LocalIdentitySidecar())
	}
	if f, ok := p.(runtime.TransportCapabilityProvider); ok {
		out[3] = strconv.FormatBool(f.SupportsTransport("acp")) + "/" + strconv.FormatBool(f.SupportsTransport("tmux"))
	}
	if f, ok := p.(runtime.IdleProbeBudgetProvider); ok {
		out[4] = f.IdleProbeBudget().String()
	}
	if f, ok := p.(runtime.TurnInterruptCapabilityProvider); ok {
		out[5] = string(f.TurnInterruptMode("s"))
	}
	if f, ok := p.(runtime.FencedInputProvider); ok {
		out[6] = string(f.InputFencing("s"))
	}
	if f, ok := p.(runtime.LocalTranscriptProvider); ok {
		out[7] = strconv.FormatBool(f.LocalTranscripts())
	}
	if f, ok := p.(runtime.SteerCapabilityProvider); ok {
		out[8] = string(f.SteerMode("s"))
	}
	if f, ok := p.(runtime.FencedInteractionProvider); ok {
		out[9] = string(f.ResponseFencing("s"))
	}
	if f, ok := p.(runtime.IdentityObserver); ok {
		out[10] = strconv.FormatBool(f.IdentityObservable())
	}
	if f, ok := p.(runtime.V2ReadinessReporter); ok {
		missing, err := f.V2Readiness()
		out[11] = fmt.Sprintf("%v/%v", missing, err)
	}
	if f, ok := p.(runtime.InventoryGate); ok {
		out[12] = strconv.FormatBool(f.InventoryAvailable())
	}
	if f, ok := p.(runtime.ListingAttestation); ok {
		out[13] = strconv.FormatBool(f.ListRunningComplete())
	}
	if f, ok := p.(runtime.ConditionalProcessTableScanner); ok {
		out[14] = strconv.FormatBool(f.CanScanProcessTable())
	}
	return strings.Join(out, " ")
}

// Kills a full fake whose reads do not follow its sessions: liveness,
// zombies, environment (failing as a GetMeta would), a zombie kill and a
// broken fake.
func TestFullFakeAnswersFromItsState(t *testing.T) {
	f := runtime.NewFake()
	b := runtime.FullFake{Fake: f}
	if l, err := b.ObserveLivenessWithError("s", nil); err != nil || l.Running {
		t.Fatalf("unstarted: %+v, %v; want not running", l, err)
	}
	if err := f.Start(t.Context(), "s", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetMeta("s", "GC_SESSION_ID", "id"); err != nil {
		t.Fatal(err)
	}
	if l := b.ObserveLiveness("s", nil); !l.Running || !l.Alive {
		t.Fatalf("started: %+v, want running and alive", l)
	}
	f.Zombies["s"] = true
	if l, _ := b.ObserveLivenessSince("s", nil, time.Time{}); !l.Running || l.Alive {
		t.Fatalf("zombie: %+v, want running, not alive", l)
	}
	if env, err := b.GetAllEnvironment("s"); err != nil || env["GC_SESSION_ID"] != "id" {
		t.Fatalf("environment %v, %v; want the session's metadata", env, err)
	}
	if r, err := b.KillZombieObject("s", "$1", "1", "2"); r != runtime.SessionObjectKilled || err != nil || f.IsRunning("s") {
		t.Fatalf("zombie kill %v, %v; want killed and stopped", r, err)
	}
	if err := f.Start(t.Context(), "e", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	f.GetMetaErrors = map[string]map[string]error{"e": {"GC_SESSION_ID": runtime.ErrRuntimeUnavailable}}
	if _, err := b.GetAllEnvironment("e"); err == nil {
		t.Fatal("an environment read that a GetMeta error fails succeeded")
	}
	broken := runtime.FullFake{Fake: runtime.NewFailFake()}
	if _, err := broken.ObserveLivenessWithError("s", nil); err == nil {
		t.Fatal("a broken fake's error-bearing read succeeded")
	}
}

// Kills a full fake whose screen readings ignore its busy-turn knobs: a
// running session shows no turn and reads idle until ScreenTurnRunning names
// it, then shows the turn and reads busy; ScreenReadErrors fails the turn
// reading; an unstarted session cannot be looked at.
func TestFullFakeScreenShowsTheTurnItsKnobsSet(t *testing.T) {
	f := runtime.NewFake()
	b := runtime.FullFake{Fake: f}
	if _, err := b.TurnRunning("s"); !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("unstarted TurnRunning error = %v, want ErrSessionNotFound", err)
	}
	if err := f.Start(t.Context(), "s", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	read := func() (bool, bool) {
		t.Helper()
		running, err := b.TurnRunning("s")
		if err != nil {
			t.Fatalf("TurnRunning: %v", err)
		}
		idle, err := b.SnapshotIdle("s")
		if err != nil {
			t.Fatalf("SnapshotIdle: %v", err)
		}
		return running, idle
	}
	if running, idle := read(); running || !idle {
		t.Fatalf("no knob: running %v idle %v; want no turn, idle", running, idle)
	}
	f.ScreenTurnRunning = map[string]bool{"s": true}
	if running, idle := read(); !running || idle {
		t.Fatalf("ScreenTurnRunning: running %v idle %v; want a turn, busy", running, idle)
	}
	f.ScreenTurnRunning["s"] = false
	if running, idle := read(); running || !idle {
		t.Fatalf("turn ended: running %v idle %v; want no turn, idle", running, idle)
	}
	f.ScreenReadErrors = map[string]error{"s": runtime.ErrRuntimeUnavailable}
	if _, err := b.TurnRunning("s"); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("ScreenReadErrors: TurnRunning error = %v, want ErrRuntimeUnavailable", err)
	}
}

// Kills a full fake whose fresh activity read ignores its knobs: it reads the
// Activity GetLastActivity serves until PaneActivity moves the session's own
// clock past it, while GetLastActivity keeps the older one; PaneActivityErrors
// fails the read; an unstarted session cannot be read.
func TestFullFakeFreshActivityReadsThePaneClock(t *testing.T) {
	f := runtime.NewFake()
	b := runtime.FullFake{Fake: f}
	if _, err := b.FreshActivity("s"); !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("unstarted FreshActivity error = %v, want ErrSessionNotFound", err)
	}
	if err := f.Start(t.Context(), "s", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	cached, drawn := time.Unix(1000, 0), time.Unix(1060, 0)
	f.SetActivity("s", cached)
	if at, err := b.FreshActivity("s"); err != nil || !at.Equal(cached) {
		t.Fatalf("no knob: FreshActivity = %v, %v; want the Activity %v", at, err, cached)
	}
	f.PaneActivity = map[string]time.Time{"s": drawn}
	if at, err := b.FreshActivity("s"); err != nil || !at.Equal(drawn) {
		t.Fatalf("PaneActivity: FreshActivity = %v, %v; want %v", at, err, drawn)
	}
	if at, err := b.GetLastActivity("s"); err != nil || !at.Equal(cached) {
		t.Fatalf("PaneActivity: GetLastActivity = %v, %v; want the cached %v", at, err, cached)
	}
	f.PaneActivityErrors = map[string]error{"s": runtime.ErrRuntimeUnavailable}
	if _, err := b.FreshActivity("s"); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("PaneActivityErrors: FreshActivity error = %v, want ErrRuntimeUnavailable", err)
	}
}

// A profiled tmux must preserve composer clearing, including its caller's
// cancellation context and the backend's refusal to clear protected input.
func TestTmuxProfileForwardsInputClear(t *testing.T) {
	for _, result := range []error{nil, runtime.ErrInputClearSkipped} {
		b := &profileInputClearSpy{FullFake: runtime.FullFake{Fake: runtime.NewFake()}, result: result}
		p := runtime.NewFakeProfile(runtime.ProfileTmux, b)
		clearer, ok := p.(runtime.InputClearProvider)
		if !ok {
			t.Fatal("tmux profile lacks InputClearProvider")
		}
		ctx := t.Context()
		const window = 2 * time.Second
		if err := clearer.ClearInput(ctx, "session", window); !errors.Is(err, result) {
			t.Fatalf("ClearInput error = %v, want %v", err, result)
		}
		if b.calls != 1 || b.ctx != ctx || b.name != "session" || b.window != window {
			t.Fatalf("ClearInput did not forward context, session and restore window: %+v", b)
		}
	}
}

type profileInputClearSpy struct {
	runtime.FullFake
	ctx    context.Context
	name   string
	window time.Duration
	result error
	calls  int
}

func (b *profileInputClearSpy) ClearInput(ctx context.Context, name string, window time.Duration) error {
	b.ctx, b.name, b.window = ctx, name, window
	b.calls++
	return b.result
}

// turnFake is a FullFake whose turns test scripts set.
func turnFake() (*runtime.Fake, runtime.TurnFenceProvider) {
	f := runtime.NewFake()
	return f, runtime.FullFake{Fake: f}
}

// turnCalls are f's recorded turn-fence calls as "Method Key Value".
func turnCalls(f *runtime.Fake) []string {
	var out []string
	for _, c := range f.SnapshotCalls() {
		switch c.Method {
		case "ObserveTurn", "InterruptTurn", "WaitTurnEnded":
			out = append(out, strings.TrimSpace(c.Method+" "+c.Key+" "+c.Value))
		}
	}
	return out
}

// Kills a script that does not pop, does not repeat its last entry, or reads
// an unscripted session as running; and read errors that apply out of order or
// consume a script entry.
func TestFullFakeTurnScriptPopsAndRepeatsItsLastEntry(t *testing.T) {
	f, tf := turnFake()
	f.TurnScripts = map[string][]string{"s": {"t1", "", "t2"}}
	f.TurnReadErrors = map[string][]error{"s": {nil, runtime.ErrRuntimeUnavailable, nil}}
	ctx := t.Context()
	var got []string
	for range 5 {
		st, err := tf.ObserveTurn(ctx, "s")
		switch {
		case err != nil:
			got = append(got, "err:"+err.Error())
		default:
			got = append(got, st.TurnID)
		}
	}
	want := []string{"t1", "err:" + runtime.ErrRuntimeUnavailable.Error(), "", "t2", "t2"}
	if !slices.Equal(got, want) {
		t.Fatalf("reads = %q, want %q", got, want)
	}
	if st, err := tf.ObserveTurn(ctx, "unscripted"); err != nil || st.Active() {
		t.Fatalf("unscripted read = %+v, %v; want no turn", st, err)
	}
	if calls := turnCalls(f); len(calls) != 6 || calls[0] != "ObserveTurn" {
		t.Fatalf("calls = %q, want six bare ObserveTurn calls", calls)
	}
}

// Kills an InterruptTurn that interrupts a turn it did not read, that hides
// what it read, or that records the wrong effect.
func TestFullFakeInterruptTurnFencesOnItsRead(t *testing.T) {
	f, tf := turnFake()
	f.TurnScripts = map[string][]string{"s": {"t2", "", "t1", "t1"}}
	ctx := t.Context()

	_, err := tf.InterruptTurn(ctx, "s", "t1")
	var nc *runtime.TurnNotCurrentError
	if !errors.As(err, &nc) || nc.Current.TurnID != "t2" || nc.TurnID != "t1" || nc.Session != "s" {
		t.Fatalf("mismatch = %v, want not-current reading t2", err)
	}
	if _, err := tf.InterruptTurn(ctx, "s", "t1"); !errors.As(err, &nc) || nc.Current.Active() {
		t.Fatalf("idle = %v, want not-current reading no turn", err)
	}
	ack, err := tf.InterruptTurn(ctx, "s", "t1")
	if err != nil || ack.Fenced {
		t.Fatalf("match = %+v, %v; want sent, unfenced", ack, err)
	}
	f.FencedTurnInterrupts = true
	if ack, err := tf.InterruptTurn(ctx, "s", "t1"); err != nil || !ack.Fenced {
		t.Fatalf("fenced match = %+v, %v; want sent, fenced", ack, err)
	}
	boom := errors.New("boom")
	f.InterruptTurnErrors = map[string]error{"s": boom}
	if _, err := tf.InterruptTurn(ctx, "s", "t1"); !errors.Is(err, boom) {
		t.Fatalf("failing match = %v, want boom", err)
	}
	want := []string{"InterruptTurn t1 not_current", "InterruptTurn t1 not_current", "InterruptTurn t1 sent", "InterruptTurn t1 sent", "InterruptTurn t1 error"}
	if got := turnCalls(f); !slices.Equal(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

// Kills a WaitTurnEnded that sleeps, stops before the turn changes, misses a
// replacement turn, or waits forever on a script that never ends the turn.
func TestFullFakeWaitTurnEndedReadsTheScript(t *testing.T) {
	f, tf := turnFake()
	ctx := t.Context()
	f.TurnScripts = map[string][]string{"ends": {"t1", "t1", ""}, "replaced": {"t1", "t2"}, "stuck": {"t1", "t1"}, "flaky": {"t1", ""}}
	f.TurnReadErrors = map[string][]error{"flaky": {runtime.ErrRuntimeUnavailable}}

	if st, err := tf.WaitTurnEnded(ctx, "ends", "t1", time.Hour); err != nil || st.Active() {
		t.Fatalf("ends = %+v, %v; want no turn", st, err)
	}
	if st, err := tf.WaitTurnEnded(ctx, "replaced", "t1", time.Hour); err != nil || st.TurnID != "t2" {
		t.Fatalf("replaced = %+v, %v; want t2", st, err)
	}
	st, err := tf.WaitTurnEnded(ctx, "stuck", "t1", time.Hour)
	if !errors.Is(err, runtime.ErrTurnNotEnded) || st.TurnID != "t1" {
		t.Fatalf("stuck = %+v, %v; want ErrTurnNotEnded with t1", st, err)
	}
	if st, err := tf.WaitTurnEnded(ctx, "flaky", "t1", time.Hour); err != nil || st.Active() {
		t.Fatalf("flaky = %+v, %v; want the read after the outage", st, err)
	}
	want := []string{"WaitTurnEnded t1", "WaitTurnEnded t1", "WaitTurnEnded t1", "WaitTurnEnded t1"}
	if got := turnCalls(f); !slices.Equal(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tf.WaitTurnEnded(canceled, "stuck", "t1", time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled = %v, want context.Canceled", err)
	}
}

// Kills a broken fake that reads a turn, and a plain Fake that implements the
// capability, which would move every protocol test off its path.
func TestFullFakeTurnFenceWhenBrokenAndPlainFakeLacksIt(t *testing.T) {
	broken := runtime.FullFake{Fake: runtime.NewFailFake()}
	broken.TurnScripts = map[string][]string{"s": {"t1"}}
	ctx := t.Context()
	if _, err := broken.ObserveTurn(ctx, "s"); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("broken ObserveTurn = %v, want ErrRuntimeUnavailable", err)
	}
	if _, err := broken.InterruptTurn(ctx, "s", "t1"); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("broken InterruptTurn = %v, want ErrRuntimeUnavailable", err)
	}
	if _, err := broken.WaitTurnEnded(ctx, "s", "t1", time.Hour); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("broken WaitTurnEnded = %v, want ErrRuntimeUnavailable", err)
	}
	if got := turnCalls(broken.Fake); !slices.Equal(got, []string{"ObserveTurn", "InterruptTurn t1 error", "WaitTurnEnded t1"}) {
		t.Errorf("broken calls = %q", got)
	}
	if _, ok := any(runtime.NewFake()).(runtime.TurnFenceProvider); ok {
		t.Error("the plain Fake implements TurnFenceProvider")
	}
	if _, ok := runtime.NewFakeProfile(runtime.ProfileT3Bridge, runtime.FullFake{Fake: runtime.NewFake()}).(runtime.TurnFenceProvider); !ok {
		t.Error("the t3bridge profile lacks TurnFenceProvider")
	}
	if _, ok := runtime.NewFakeProfile(runtime.ProfileTmux, runtime.FullFake{Fake: runtime.NewFake()}).(runtime.TurnFenceProvider); ok {
		t.Error("the tmux profile implements TurnFenceProvider")
	}
}

// Kills a FullFake that interrupts or waits on an empty turn id, or that
// consumes a script entry doing so.
func TestFullFakeTurnFenceRefusesAnEmptyTurnID(t *testing.T) {
	f, tf := turnFake()
	f.TurnScripts = map[string][]string{"s": {"", "t1"}}
	ctx := t.Context()
	if _, err := tf.InterruptTurn(ctx, "s", ""); !errors.Is(err, runtime.ErrTurnUnnamed) || errors.Is(err, runtime.ErrTurnNotCurrent) {
		t.Fatalf("InterruptTurn(\"\") = %v, want only ErrTurnUnnamed", err)
	}
	if _, err := tf.WaitTurnEnded(ctx, "s", "", time.Hour); !errors.Is(err, runtime.ErrTurnUnnamed) {
		t.Fatalf("WaitTurnEnded(\"\") = %v, want ErrTurnUnnamed", err)
	}
	if st, err := tf.ObserveTurn(ctx, "s"); err != nil || st.Active() {
		t.Fatalf("next read = %+v, %v; want the script's first entry, no turn", st, err)
	}
	want := []string{"InterruptTurn  error", "WaitTurnEnded", "ObserveTurn"}
	if got := turnCalls(f); !slices.Equal(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

// Kills a FullFake WaitTurnEnded that reads past a session the runtime no
// longer hosts instead of treating it as the turn's end, as the bridge does.
func TestFullFakeWaitTurnEndedSessionGoneEndsTheTurn(t *testing.T) {
	f, tf := turnFake()
	f.TurnScripts = map[string][]string{"s": {"t1"}}
	f.TurnReadErrors = map[string][]error{"s": {runtime.ErrSessionNotFound}}
	if st, err := tf.WaitTurnEnded(t.Context(), "s", "t1", time.Hour); err != nil || st.Active() {
		t.Fatalf("session gone mid-wait = %+v, %v; want no turn, nil", st, err)
	}
}

// Kills a t3bridge profile whose turn capabilities differ from production's
// static V1 row, or that a FullFake script can change: the row is a fixed
// trait the profile answers itself.
func TestT3BridgeProfileAnswersProductionsTurnCapabilities(t *testing.T) {
	f := runtime.NewFake()
	f.TurnCapabilityScripts = map[string][]runtime.TurnCapabilities{"s": {{}}}
	fake, ok := runtime.NewFakeProfile(runtime.ProfileT3Bridge, runtime.FullFake{Fake: f}).(runtime.TurnObservationProvider)
	if !ok {
		t.Fatal("the t3bridge profile lacks TurnObservationProvider")
	}
	want := t3bridge.NewSeamBacked().(runtime.TurnObservationProvider).TurnCapabilities("s")
	if want == (runtime.TurnCapabilities{}) {
		t.Fatal("production t3bridge declares no turn capabilities")
	}
	if got := fake.TurnCapabilities("s"); got != want {
		t.Fatalf("t3bridge profile TurnCapabilities = %+v, production declares %+v", got, want)
	}
}

// A profiled tmux must reach the backend's background-work stop with its
// caller's context, and pass its answer back.
func TestTmuxProfileForwardsBackgroundWorkStop(t *testing.T) {
	for _, result := range []error{nil, runtime.ErrInteractionUnsupported} {
		b := &profileBackgroundStopSpy{FullFake: runtime.FullFake{Fake: runtime.NewFake()}, result: result}
		p := runtime.NewFakeProfile(runtime.ProfileTmux, b)
		stopper, ok := p.(runtime.BackgroundWorkStopper)
		if !ok {
			t.Fatal("tmux profile lacks BackgroundWorkStopper")
		}
		ctx := t.Context()
		if err := stopper.StopBackgroundWork(ctx, "session"); !errors.Is(err, result) {
			t.Fatalf("StopBackgroundWork error = %v, want %v", err, result)
		}
		if b.calls != 1 || b.ctx != ctx || b.name != "session" {
			t.Fatalf("StopBackgroundWork did not forward context and session: %+v", b)
		}
	}
}

type profileBackgroundStopSpy struct {
	runtime.FullFake
	ctx    context.Context
	name   string
	result error
	calls  int
}

func (b *profileBackgroundStopSpy) StopBackgroundWork(ctx context.Context, name string) error {
	b.ctx, b.name = ctx, name
	b.calls++
	return b.result
}

// A profiled tmux must reach the backend's background-work observation and
// pass its answer back.
func TestTmuxProfileForwardsBackgroundWorkObservation(t *testing.T) {
	for _, tc := range []struct {
		session string
		hasWork bool
		result  error
	}{
		{session: "s-true", hasWork: true, result: nil},
		{session: "s-false", hasWork: false, result: nil},
		{session: "s-unsupported", hasWork: false, result: runtime.ErrInteractionUnsupported},
		{session: "s-unavailable", hasWork: false, result: runtime.ErrRuntimeUnavailable},
	} {
		b := &profileBackgroundWorkSpy{FullFake: runtime.FullFake{Fake: runtime.NewFake()}, hasWork: tc.hasWork, result: tc.result}
		p := runtime.NewFakeProfile(runtime.ProfileTmux, b)
		obs, ok := p.(runtime.BackgroundWorkObserver)
		if !ok {
			t.Fatal("tmux profile lacks BackgroundWorkObserver")
		}
		got, err := obs.HasBackgroundWork(tc.session)
		if !errors.Is(err, tc.result) {
			t.Fatalf("HasBackgroundWork error = %v, want %v", err, tc.result)
		}
		if got != tc.hasWork {
			t.Fatalf("HasBackgroundWork = %v, want %v", got, tc.hasWork)
		}
		if b.calls != 1 || b.name != tc.session {
			t.Fatalf("HasBackgroundWork did not forward session: %+v", b)
		}
	}
}

type profileBackgroundWorkSpy struct {
	runtime.FullFake
	name    string
	hasWork bool
	result  error
	calls   int
}

func (b *profileBackgroundWorkSpy) HasBackgroundWork(name string) (bool, error) {
	b.name = name
	b.calls++
	return b.hasWork, b.result
}

// Kills a FullFake whose default background-work observation does not report
// no work for a live session, fails to wrap ErrSessionNotFound for a missing
// one, or does not record the calls.
func TestFullFakeHasBackgroundWorkDefault(t *testing.T) {
	f := runtime.NewFake()
	b := runtime.FullFake{Fake: f}
	if err := f.Start(t.Context(), "live", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	if hasWork, err := b.HasBackgroundWork("live"); hasWork || err != nil {
		t.Fatalf("HasBackgroundWork(live) = %v, %v; want false, nil", hasWork, err)
	}
	if hasWork, err := b.HasBackgroundWork("missing"); hasWork || !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("HasBackgroundWork(missing) = %v, %v; want false, wrapped ErrSessionNotFound", hasWork, err)
	}
	var gotCalls []string
	for _, c := range f.SnapshotCalls() {
		if c.Method == "HasBackgroundWork" {
			gotCalls = append(gotCalls, c.Method+" "+c.Name)
		}
	}
	wantCalls := []string{"HasBackgroundWork live", "HasBackgroundWork missing"}
	if !slices.Equal(gotCalls, wantCalls) {
		t.Fatalf("calls = %q, want %q", gotCalls, wantCalls)
	}
}

// corpseBackend is a full fake whose liveness read reports corpses.
type corpseBackend struct {
	runtime.FullFake
	corpses map[string]bool
	err     error
}

func (b corpseBackend) ObserveLivenessWithError(name string, pn []string) (runtime.Liveness, error) {
	if b.err != nil {
		return runtime.Liveness{}, b.err
	}
	if b.corpses[name] {
		return runtime.Liveness{Corpse: true, ObjectID: "c", ObjectCreated: "t"}, nil
	}
	return b.FullFake.ObserveLivenessWithError(name, pn)
}

// Kills a v2 exec profile whose identity read disagrees with the exec
// provider's: a dead box (a corpse its backend still lists) answers its
// identity, an absent name ErrSessionNotFound, and a failed read
// ErrRuntimeUnavailable; the profile that is not v2-ready reads none.
func TestExecV2ProfileObservesACorpsesIdentity(t *testing.T) {
	f := runtime.NewFake()
	if err := f.SetMeta("dead", "GC_SESSION_ID", "gc-1"); err != nil {
		t.Fatal(err)
	}
	b := corpseBackend{FullFake: runtime.FullFake{Fake: f}, corpses: map[string]bool{"dead": true}}
	obs := runtime.NewFakeProfile(runtime.ProfileExecV2, b).(runtime.IdentityObserver)
	if id, err := obs.ObserveIdentity("dead"); err != nil || id["GC_SESSION_ID"] != "gc-1" {
		t.Errorf("corpse: %v, %v; want its identity", id, err)
	}
	if _, err := obs.ObserveIdentity("gone"); !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Errorf("absent: %v, want ErrSessionNotFound", err)
	}
	failing := b
	failing.err = errors.New("backend down")
	if _, err := runtime.NewFakeProfile(runtime.ProfileExecV2, failing).(runtime.IdentityObserver).ObserveIdentity("dead"); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("failed read: %v, want ErrRuntimeUnavailable", err)
	}
	if _, err := runtime.NewFakeProfile(runtime.ProfileExec, b).(runtime.IdentityObserver).ObserveIdentity("dead"); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("exec profile, not v2-ready: %v, want ErrRuntimeUnavailable", err)
	}
}

// gatedInventory is a full fake whose inventory is gated as available.
type gatedInventory struct {
	runtime.FullFake
	available bool
}

func (g gatedInventory) InventoryAvailable() bool { return g.available }

// Kills an InventoryFor that offers an inventory its provider gated off
// (a script that is not v2-ready), or withholds an ungated one (tmux).
func TestInventoryFor(t *testing.T) {
	full := runtime.FullFake{Fake: runtime.NewFake()}
	for name, tc := range map[string]struct {
		p    runtime.Provider
		want bool
	}{
		"no inventory":    {runtime.NewFake(), false},
		"ungated":         {full, true},
		"gated off":       {gatedInventory{full, false}, false},
		"gated on":        {gatedInventory{full, true}, true},
		"exec profile":    {runtime.NewFakeProfile(runtime.ProfileExec, full), false},
		"exec v2 profile": {runtime.NewFakeProfile(runtime.ProfileExecV2, full), true},
		"tmux profile":    {runtime.NewFakeProfile(runtime.ProfileTmux, full), true},
		"nil":             {nil, false},
	} {
		if inv, ok := runtime.InventoryFor(tc.p); ok != tc.want || ok != (inv != nil) {
			t.Errorf("%s: InventoryFor = %v, %v; want %v", name, inv, ok, tc.want)
		}
	}
}
