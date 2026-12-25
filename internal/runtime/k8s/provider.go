package k8s

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	execerr "k8s.io/client-go/util/exec"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// Compile-time interface checks.
var (
	_ runtime.Provider                  = (*Provider)(nil)
	_ runtime.ExecProvider              = (*Provider)(nil)
	_ runtime.LivenessObserverWithError = (*Provider)(nil)
)

// livenessObservationTimeout bounds the Kubernetes API and pod-exec reads
// used by ObserveLivenessWithError and identity metadata reads.
const livenessObservationTimeout = 10 * time.Second

// Provider is a native Kubernetes session provider using client-go.
// Eliminates subprocess overhead by making direct API calls over reused
// HTTP/2 connections. Pod manifests are compatible with gc-session-k8s.
type Provider struct {
	ops                k8sOps
	namespace          string
	image              string
	k8sContext         string
	managedServiceHost string
	managedServicePort string
	cpuRequest         string
	memRequest         string
	cpuLimit           string
	memLimit           string
	serviceAccount     string              // pod service account name (GC_K8S_SERVICE_ACCOUNT)
	prebaked           bool                // skip staging + init container for prebaked images
	podSecurity        PodSecurityConfig   // optional pod-level UID/GID/fsGroup
	cityName           string              // the controller's city name, for the pod's remote-stage record
	nodeSelector       map[string]string   // GC_K8S_NODE_SELECTOR (JSON)
	tolerations        []corev1.Toleration // GC_K8S_TOLERATIONS (JSON)
	affinity           *corev1.Affinity    // GC_K8S_AFFINITY (JSON)
	priorityClassName  string              // GC_K8S_PRIORITY_CLASS_NAME
	secretEnv          []runtime.K8sSecretEnv
	secretMounts       []runtime.K8sSecretMount
	postStartSettle    time.Duration      // settle time before post-start liveness check
	stderr             io.Writer          // warning output (default os.Stderr)
	pokes              runtime.PokeLedger // gc's own input, discounted from GetLastActivity
	now                func() time.Time   // the poke ledger's clock; nil is time.Now
	informer           *podInformer       // shared pod cache; nil reads the API server directly
}

// PodSecurityConfig supplies optional numeric identities for generated agent
// pods. Unset fields are left to the image or Kubernetes admission policy.
// Gas City does not allocate UIDs.
type PodSecurityConfig struct {
	RunAsUser  *int64
	RunAsGroup *int64
	FSGroup    *int64
}

type schedulingFields struct {
	nodeSelector      map[string]string
	tolerations       []corev1.Toleration
	affinity          *corev1.Affinity
	priorityClassName string
}

// NewProvider creates a K8s session provider.
// Configuration is read from environment variables (matching gc-session-k8s):
//   - GC_K8S_NAMESPACE — namespace (default: "gc")
//   - GC_K8S_IMAGE — container image (required for Start)
//   - GC_K8S_CONTEXT — kubectl context (default: current)
//   - GC_K8S_SERVICE_ACCOUNT — pod service account name (default: namespace default)
//   - GC_K8S_CPU_REQUEST, GC_K8S_MEM_REQUEST — resource requests
//   - GC_K8S_CPU_LIMIT, GC_K8S_MEM_LIMIT — resource limits
//   - GC_K8S_RUN_AS_USER, GC_K8S_RUN_AS_GROUP, GC_K8S_FS_GROUP — optional pod identity overrides
//
// The in-cluster Dolt service alias defaults to the provider defaults
// (dolt.gc.svc.cluster.local:3307). Pods receive projected GC_DOLT_* env;
// GC_K8S_DOLT_* remains a deprecated compatibility input for the provider-
// managed in-cluster alias only.
//
// Uses rest.InClusterConfig() when running in a pod, falls back to
// clientcmd.BuildConfigFromFlags() for local development.
func NewProvider() (*Provider, error) {
	return NewProviderWithConfig(PodSecurityConfig{}, nil, nil)
}

// NewProviderWithConfig creates a K8s session provider using optional pod
// identity values from config and optional, configuration-backed Kubernetes
// Secret projections. GC_K8S_RUN_AS_USER, GC_K8S_RUN_AS_GROUP, and
// GC_K8S_FS_GROUP override their corresponding config values when set; the
// other GC_K8S_* environment settings retain their normal behavior.
func NewProviderWithConfig(config PodSecurityConfig, secretEnv []runtime.K8sSecretEnv, secretMounts []runtime.K8sSecretMount) (*Provider, error) {
	podSecurity, err := resolvePodSecurityConfig(config)
	if err != nil {
		return nil, err
	}
	namespace := envOrDefault("GC_K8S_NAMESPACE", "gc")
	image := os.Getenv("GC_K8S_IMAGE")
	k8sContext := os.Getenv("GC_K8S_CONTEXT")

	restConfig, err := buildRESTConfig(k8sContext)
	if err != nil {
		return nil, fmt.Errorf("building K8s config: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("creating K8s clientset: %w", err)
	}

	managedServiceHost, managedServicePort, err := managedServiceAlias()
	if err != nil {
		return nil, err
	}

	scheduling, err := parseSchedulingEnv()
	if err != nil {
		return nil, err
	}

	ops := &realK8sOps{
		clientset:  clientset,
		restConfig: restConfig,
		namespace:  namespace,
	}
	p := &Provider{
		ops:                ops,
		namespace:          namespace,
		image:              image,
		k8sContext:         k8sContext,
		managedServiceHost: managedServiceHost,
		managedServicePort: managedServicePort,
		cpuRequest:         envOrDefault("GC_K8S_CPU_REQUEST", "500m"),
		memRequest:         envOrDefault("GC_K8S_MEM_REQUEST", "1Gi"),
		cpuLimit:           envOrDefault("GC_K8S_CPU_LIMIT", "2"),
		memLimit:           envOrDefault("GC_K8S_MEM_LIMIT", "4Gi"),
		serviceAccount:     os.Getenv("GC_K8S_SERVICE_ACCOUNT"),
		prebaked:           os.Getenv("GC_K8S_PREBAKED") == "true",
		podSecurity:        podSecurity,
		postStartSettle:    3 * time.Second,
		stderr:             os.Stderr,
		nodeSelector:       scheduling.nodeSelector,
		tolerations:        scheduling.tolerations,
		affinity:           scheduling.affinity,
		priorityClassName:  scheduling.priorityClassName,
		secretEnv:          append([]runtime.K8sSecretEnv(nil), secretEnv...),
		secretMounts:       append([]runtime.K8sSecretMount(nil), secretMounts...),
	}
	attachPodInformer(p, ops)
	return p, nil
}

func resolvePodSecurityConfig(config PodSecurityConfig) (PodSecurityConfig, error) {
	runAsUser, err := resolvePodID(
		"GC_K8S_RUN_AS_USER", "session.k8s.run_as_user", config.RunAsUser,
		os.Getenv("GC_K8S_RUN_AS_USER"), 1,
	)
	if err != nil {
		return PodSecurityConfig{}, err
	}
	runAsGroup, err := resolvePodID(
		"GC_K8S_RUN_AS_GROUP", "session.k8s.run_as_group", config.RunAsGroup,
		os.Getenv("GC_K8S_RUN_AS_GROUP"), 0,
	)
	if err != nil {
		return PodSecurityConfig{}, err
	}
	fsGroup, err := resolvePodID(
		"GC_K8S_FS_GROUP", "session.k8s.fs_group", config.FSGroup,
		os.Getenv("GC_K8S_FS_GROUP"), 0,
	)
	if err != nil {
		return PodSecurityConfig{}, err
	}
	return PodSecurityConfig{RunAsUser: runAsUser, RunAsGroup: runAsGroup, FSGroup: fsGroup}, nil
}

func resolvePodID(envName, configName string, configured *int64, envValue string, minimum int64) (*int64, error) {
	value := configured
	source := configName
	if raw := strings.TrimSpace(envValue); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parsing %s %q as an integer: %w", envName, raw, err)
		}
		value = &parsed
		source = envName
	}
	if value == nil {
		return nil, nil
	}
	if *value < minimum {
		if minimum == 1 {
			return nil, fmt.Errorf("%s must be greater than zero", source)
		}
		return nil, fmt.Errorf("%s must not be negative", source)
	}
	resolved := *value
	return &resolved, nil
}

func parseSchedulingEnv() (schedulingFields, error) {
	var scheduling schedulingFields
	if v := os.Getenv("GC_K8S_NODE_SELECTOR"); v != "" {
		if err := json.Unmarshal([]byte(v), &scheduling.nodeSelector); err != nil {
			return schedulingFields{}, fmt.Errorf("parsing GC_K8S_NODE_SELECTOR: %w", err)
		}
	}
	if v := os.Getenv("GC_K8S_TOLERATIONS"); v != "" {
		if err := json.Unmarshal([]byte(v), &scheduling.tolerations); err != nil {
			return schedulingFields{}, fmt.Errorf("parsing GC_K8S_TOLERATIONS: %w", err)
		}
	}
	if v := os.Getenv("GC_K8S_AFFINITY"); v != "" {
		if err := json.Unmarshal([]byte(v), &scheduling.affinity); err != nil {
			return schedulingFields{}, fmt.Errorf("parsing GC_K8S_AFFINITY: %w", err)
		}
	}
	scheduling.priorityClassName = os.Getenv("GC_K8S_PRIORITY_CLASS_NAME")
	return scheduling, nil
}

// newProviderWithOps creates a provider with a custom k8sOps (for testing).
func newProviderWithOps(ops k8sOps) *Provider {
	return &Provider{
		ops:                ops,
		namespace:          "test-ns",
		image:              "test-image:latest",
		managedServiceHost: podManagedDoltHost,
		managedServicePort: podManagedDoltPort,
		cpuRequest:         "500m",
		memRequest:         "1Gi",
		cpuLimit:           "2",
		memLimit:           "4Gi",
		stderr:             io.Discard,
	}
}

// Start creates a new K8s pod running a tmux session with the agent command.
func (p *Provider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.image == "" {
		return fmt.Errorf("starting session %q: GC_K8S_IMAGE is required", name)
	}
	// Template resolution gives every pod session a store root. A managed session
	// without one came from a start with only partial hints, such as a client
	// delivering input while the controller recycles it. Its pod could not find
	// its store, so refuse and leave the start to the controller.
	if strings.TrimSpace(cfg.Env["GC_SESSION_ID"]) != "" && strings.TrimSpace(cfg.Env["GC_STORE_ROOT"]) == "" {
		return fmt.Errorf("starting session %q: no resolved store root; the controller must start this session: %w", name, runtime.ErrSessionNotFound)
	}
	if _, err := resolvePodHostedDoltIdentity(cfg.Env, "", p.managedServiceHost, p.managedServicePort); err != nil {
		return fmt.Errorf("resolving scoped store identity for session %q: %w", name, err)
	}
	ctrlCity := controllerCityPath(cfg.Env)
	var cityIdentity *podHostedDoltIdentity
	if !p.prebaked && ctrlCity != "" {
		identity, err := resolvePodHostedDoltIdentity(cfg.Env, "GC_K8S_CITY_", p.managedServiceHost, p.managedServicePort)
		if err != nil {
			return fmt.Errorf("resolving City store identity for session %q: %w", name, err)
		}
		cityIdentity = identity
	}
	podName := SanitizeName(name)
	label := SanitizeLabel(name)

	// Check for existing pod (any phase).
	existing, err := p.ops.listPods(ctx, "gc-session="+label, "")
	haveExisting := err == nil && len(existing) > 0
	if haveExisting {
		pod := &existing[0]
		if pod.Status.Phase == corev1.PodRunning {
			// Stale-pod detection: is the session's tmux server alive?
			alive, definitive, probeErr := p.probeTmuxLiveness(ctx, pod)
			if alive {
				return fmt.Errorf("%w: session %q (pod: %s)", runtime.ErrSessionExists, name, pod.Name)
			}
			// tmux not answering — but if the pod is young, workspace init may
			// still be blocking the tmux server from starting. Don't delete
			// pods that are still within the startup window.
			if time.Since(pod.CreationTimestamp.Time) < startupGracePeriod {
				return fmt.Errorf("%w: %w: session %q (pod: %s)", runtime.ErrSessionInitializing, runtime.ErrExistingSessionInitializing, name, pod.Name)
			}
			if !definitive {
				// Past the grace period the next statement deletes this pod.
				// Only a probe that actually ran inside the container may
				// authorize that: an apiserver or kubelet transport failure
				// says nothing about tmux, and treating it as a negative
				// destroys a live agent's box and the work in it. Report the
				// established "I could not tell" signal so the caller defers
				// instead of recreating.
				return fmt.Errorf("%w: tmux liveness probe for session %q (pod: %s) could not answer: %w",
					runtime.ErrRuntimeUnavailable, name, pod.Name, probeErr)
			}
			// Stale pod — tmux definitively dead and past grace period, recreate.
		}
	}
	// Don't let projection/config errors mask a healthy live Pod's normal
	// ErrSessionExists or ErrSessionInitializing result. Build before deleting
	// any stale Pod so a bad projection never destroys it.
	rigProjection, err := buildPodRigProjection(ctrlCity, cfg)
	if err != nil {
		return fmt.Errorf("preparing rig state for session %q: %w", name, err)
	}
	if haveExisting {
		// Clean up existing pod.
		_ = p.ops.deletePod(ctx, existing[0].Name, 5)
		_ = waitForDeletion(ctx, p.ops, existing[0].Name, 30*time.Second)
	}
	// Build and create pod.
	pod, err := buildPod(name, cfg, p)
	if err != nil {
		return fmt.Errorf("building pod for session %q: %w", name, err)
	}
	_, err = p.ops.createPod(ctx, pod)
	if err != nil {
		return fmt.Errorf("creating pod for session %q: %w", name, err)
	}

	// cleanup deletes the pod on any startup failure after creation.
	// Uses a fresh background context so cleanup succeeds even if the
	// original ctx was canceled (which is the common failure path).
	cleanup := func(_ string) {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = p.ops.deletePod(cleanupCtx, podName, 5)
	}

	workDirStaged := false

	if !p.prebaked {
		// Stage files via init container if needed.
		if needsStaging(cfg, ctrlCity) {
			staged, err := stageFiles(ctx, p.ops, podName, cfg, ctrlCity, p.stderr)
			if err != nil {
				cleanup("staging failed")
				return fmt.Errorf("staging files for session %q: %w", name, err)
			}
			workDirStaged = staged
		}
	}

	// Wait for main container to be running.
	if err := waitForPodRunning(ctx, p.ops, podName, 120*time.Second); err != nil {
		cleanup("pod not running")
		return fmt.Errorf("waiting for pod %q: %w", podName, err)
	}

	if !p.prebaked {
		// Initialize the city inside the pod.
		if ctrlCity != "" {
			skipRel := cityTemplateSkipRel(workDirStaged, ctrlCity, cfg.WorkDir)
			if err := initCityInPod(ctx, p.ops, podName, ctrlCity, skipRel, cityIdentity); err != nil {
				cleanup("City initialization failed")
				return fmt.Errorf("initializing City in pod for session %q: %w", name, err)
			}
		}
	}

	// Record the pod as a remote stage of the controller's city, staged and
	// prebaked alike (S5-A): on a split city its infrastructure-class
	// commands then refuse instead of creating a pod-local empty binding. A
	// direct write, so it works whatever gc the pod image carries. The pod
	// spec's remote-stage environment already covers the processes started
	// from it (remoteStageEnv); the record is the durable copy, and the only
	// cover for a process started with a cleared environment. Failing to write it fails the start: a pod that cannot be
	// marked is not one this controller hands work to.
	if ctrlCity != "" {
		if err := writeRemoteStageInPod(ctx, p.ops, podName, p.cityName, ctrlCity); err != nil {
			cleanup("remote stage record")
			return fmt.Errorf("recording pod %q as a remote stage of city %s (%s): %w; the pod was removed rather than run unmarked", podName, remoteStageCityName(p.cityName, ctrlCity), ctrlCity, err)
		}
	}

	if rigProjection != nil {
		if err := refreshPodRigSuspensionSnapshot(ctrlCity, rigProjection); err != nil {
			cleanup("rig suspension refresh failed")
			return fmt.Errorf("refreshing rig suspension state for session %q: %w", name, err)
		}
		if err := applyPodRigProjection(ctx, p.ops, podName, rigProjection); err != nil {
			cleanup("rig state projection failed")
			return fmt.Errorf("projecting rig state for session %q: %w", name, err)
		}
	}

	// The selected scope's hosted identity must be initialized and verified
	// before the entrypoint can run pre_start or start tmux.
	if reason, err := p.prepareLaunchExecs(ctx, podName, name, cfg); err != nil {
		cleanup(reason)
		return err
	}

	if !p.prebaked {
		if _, err := p.ops.execInPod(ctx, podName, "agent",
			[]string{"touch", "/workspace/.gc-workspace-ready"}, nil); err != nil {
			cleanup("workspace readiness signal failed")
			return fmt.Errorf("signaling workspace ready for session %q: %w", name, err)
		}
	} else if _, err := p.ops.execInPod(ctx, podName, "agent",
		[]string{"touch", pod.Annotations[storeReadyMarkerAnnotation]}, nil); err != nil {
		cleanup("store readiness signal failed")
		return fmt.Errorf("signaling store ready for session %q: %w", name, err)
	}

	if rigProjection != nil {
		marker := podEnvValue(pod, "GC_RIG_PROJECTION_MARKER")
		if marker == "" {
			cleanup("rig projection marker missing")
			return fmt.Errorf("pod for rig session %q has no rig projection readiness marker", name)
		}
		if _, err := p.ops.execInPod(ctx, podName, "agent", []string{"touch", marker}, nil); err != nil {
			cleanup("rig projection marker failed")
			return fmt.Errorf("marking rig projection ready for session %q: %w", name, err)
		}
	}

	// Wait for tmux session.
	if err := waitForTmux(ctx, p.ops, podName, 60*time.Second); err != nil {
		cleanup("tmux not ready")
		return fmt.Errorf("waiting for tmux in pod %q: %w", podName, err)
	}

	// Enable pane logging + run session setup (shared with the relaunch tail).
	p.runPodPostLaunchSetup(ctx, podName, cfg)

	// Answer startup dialogs (workspace trust, permissions) before the
	// liveness probe and the initial nudge, matching the tmux adapter.
	nudgeAllowed := true
	if k8sAcceptsStartupDialogs(cfg) {
		allowed, err := p.runStartupDialogPass(ctx, name, cfg)
		if err != nil {
			cleanup("startup dialogs canceled")
			return fmt.Errorf("accepting startup dialogs for session %q: %w", name, err)
		}
		nudgeAllowed = allowed
	}

	requiresPostStartLiveness := k8sRequiresPostStartLiveness(cfg)

	// Post-start liveness check: verify interactive sessions survived startup.
	// Agents that fail immediately (e.g. --resume with a stale session key)
	// exit within a second. A brief settle lets us detect this before
	// returning success to the reconciler, which triggers recordWakeFailure
	// and the crash-loop recovery (clear session_key, bump continuation_epoch).
	//
	// Some configured commands are intentionally one-turn processes. Those
	// should return from Start after the first tmux appearance and let normal
	// session reconciliation observe completion, rather than converting clean
	// command exit into startup failure.
	if requiresPostStartLiveness && p.postStartSettle > 0 {
		timer := time.NewTimer(p.postStartSettle)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			cleanup("post-start settle canceled")
			return fmt.Errorf("waiting for post-start settle for session %q: %w", name, ctx.Err())
		case <-timer.C:
		}
	}
	if requiresPostStartLiveness {
		_, tmuxErr := p.ops.execInPod(ctx, podName, "agent",
			[]string{"tmux", "has-session", "-t", tmuxSession}, nil)
		if tmuxErr != nil {
			cleanup("session died immediately after startup")
			return fmt.Errorf("%w: session %q died immediately after startup: %w",
				runtime.ErrSessionDiedDuringStartup, name, tmuxErr)
		}
	}

	// Send initial nudge if configured (matches tmux adapter step 6).
	if cfg.Nudge != "" && nudgeAllowed {
		_ = p.Nudge(name, runtime.TextContent(cfg.Nudge))
	}

	return nil
}

// prepareLaunchExecs runs the pod's exec steps that must finish before the
// first launch gate opens, in order: the hosted verifier, then the one-time
// delivery of the private environment (credentials and the incarnation token,
// kept out of the Pod spec), after the last exec that reads it, so the
// entrypoint finds it when it reads it. On failure it returns the cleanup
// reason with the error; the caller removes the pod rather than hand it work.
func (p *Provider) prepareLaunchExecs(ctx context.Context, podName, name string, cfg runtime.Config) (string, error) {
	if err := initBeadsInPod(ctx, p.ops, podName, cfg, projectedPodWorkDir(cfg), p.managedServiceHost, p.managedServicePort); err != nil {
		return "scoped beads initialization failed", fmt.Errorf("initializing scoped beads in pod for session %q: %w", name, err)
	}
	if err := deliverPrivateEnv(ctx, p.ops, podName, cfg); err != nil {
		return "private environment delivery failed", fmt.Errorf("delivering the private environment to pod %q for session %q: %w; the pod was removed rather than run without it", podName, name, err)
	}
	return "", nil
}

// runPodPostLaunchSetup enables pane logging and runs session_setup and
// session_setup_script inside the pod, best-effort. Shared by Start (after the
// entrypoint launches the agent) and Relaunch (after the respawn). k8s does not
// run SessionLive (RunLive is a no-op), matching the pre-un-weld behavior.
func (p *Provider) runPodPostLaunchSetup(ctx context.Context, podName string, cfg runtime.Config) {
	// Enable pane logging for diagnostics. No -o: the pipe survives
	// respawn-pane -k, and -o would toggle it off on every other Relaunch;
	// plain pipe-pane replaces any existing pipe, so this is idempotent.
	_, _ = p.ops.execInPod(ctx, podName, "agent",
		[]string{"tmux", "pipe-pane", "-t", tmuxSession, "cat >> /tmp/agent-output.log"}, nil)

	// Run session_setup commands inside the pod.
	for _, cmd := range cfg.SessionSetup {
		if cmd == "" {
			continue
		}
		_ = execWithPrivateEnv(ctx, p.ops, podName, cfg, []string{"sh", "-c", cmd}, nil)
	}

	// Run session_setup_script.
	if cfg.SessionSetupScript != "" {
		script, err := os.ReadFile(cfg.SessionSetupScript)
		if err != nil {
			fmt.Fprintf(p.stderr, "gc: warning: reading session_setup_script %q for %s: %v\n", cfg.SessionSetupScript, podName, err) //nolint:errcheck
		} else {
			_ = execWithPrivateEnv(ctx, p.ops, podName, cfg, []string{"sh"}, strings.NewReader(string(script)))
		}
	}
}

// Relaunch re-launches the agent inside the already-running (warm) pod without
// recreating it: it refreshes any rig-scoped site and suspension projection,
// respawns the in-pod tmux "main" pane (respawn-pane -k) with the (possibly
// changed) command over execInPod, then re-runs the post-launch setup tail. The
// pod stays warm via the entrypoint's `sleep infinity`, so a launch-only config
// change reaches the live pod without a full reprovision — the k8s half of the
// runtime/transport un-weld (B3a, mirroring tmux B1 / ssh).
//
// The pod must be Running with a live tmux "main" session and matching rig
// environment, else [runtime.ErrSessionNotFound]. Rig projection failures also
// wrap that error so the reconciler can provision a fresh Pod. Staging,
// city/beads init, and PreStart are NOT re-run here (k8s treats PreStart as
// provision-half); env is provision-half too (set in the pod spec at create
// time, not re-injected — respawn-pane carries no env). The remote-stage record
// is the exception: it is written again before the respawn, so a warm pod an
// older provider created is marked too. NOTE: tmux diverges — as of the relaunch
// pre_start fix it re-runs PreStart on Relaunch (launch-half), while k8s and ssh
// intentionally do not.
//
// CAVEAT (unverified on a real cluster — see the B3 design doc): for
// LINUX_USERNAME pods the entrypoint runs tmux under `su - <user>`, so the
// respawn is su-wrapped to reach that user's tmux socket; and if the in-pod tmux
// server itself died (not just the agent), respawn-pane fails and Relaunch
// returns ErrSessionNotFound so the reconciler reprovisions.
func (p *Provider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pod, err := p.findRunningPodObject(ctx, name)
	if err != nil {
		return fmt.Errorf("%w: session %q (no running pod to relaunch into)", runtime.ErrSessionNotFound, name)
	}
	podName := pod.Name
	// The tmux server + "main" session must be alive to respawn into; a dead
	// session means the box is not warm enough — reprovision, don't respawn.
	if _, err := p.ops.execInPod(ctx, podName, "agent",
		[]string{"tmux", "has-session", "-t", tmuxSession}, nil); err != nil {
		return fmt.Errorf("%w: session %q (pod %s has no live tmux session)", runtime.ErrSessionNotFound, name, podName)
	}
	if projection, projectionErr := buildPodRigProjection(controllerCityPath(cfg.Env), cfg); projectionErr != nil {
		return fmt.Errorf("preparing rig state for session %q: %w: %w", name, runtime.ErrSessionNotFound, projectionErr)
	} else if projection != nil {
		if podEnvValue(pod, "GC_RIG") != projection.binding.Name || podEnvValue(pod, "GC_RIG_ROOT") != projection.binding.Path {
			return fmt.Errorf("%w: session %q pod has stale rig environment", runtime.ErrSessionNotFound, name)
		}
		if err := applyPodRigProjection(ctx, p.ops, podName, projection); err != nil {
			return fmt.Errorf("projecting rig state for session %q: %w: %w", name, runtime.ErrSessionNotFound, err)
		}
	}

	// Record the warm pod as a remote stage before the agent respawns, as
	// Start does before its ready sentinel (S5-A): a pod an older provider
	// created carries neither the record nor the pod-spec environment, and
	// the respawned agent must not run unmarked. A failed write fails the
	// relaunch rather than respawning into an unmarked pod.
	if ctrlCity := cfg.Env["GC_CITY"]; ctrlCity != "" {
		if err := writeRemoteStageInPod(ctx, p.ops, podName, p.cityName, ctrlCity); err != nil {
			return fmt.Errorf("k8s relaunch %q: recording pod %q as a remote stage of city %s (%s): %w; the agent was not respawned", name, podName, remoteStageCityName(p.cityName, ctrlCity), ctrlCity, err)
		}
	}

	// Respawn the agent in the warm "main" session.
	if _, err := p.ops.execInPod(ctx, podName, "agent",
		buildRespawnCommand(cfg), nil); err != nil {
		return fmt.Errorf("k8s relaunch %q: respawn-pane: %w", name, err)
	}

	// The warm pane keeps the previous agent's scrollback, whose old prompt
	// would end the startup-dialog pass before the new agent draws its dialog.
	acceptDialogs := k8sAcceptsStartupDialogs(cfg)
	if acceptDialogs {
		if err := p.clearRelaunchHistory(ctx, name); err != nil {
			return fmt.Errorf("k8s relaunch %q: clearing history: %w", name, err)
		}
	}

	// Re-run the post-launch setup tail (pipe-pane logging + session_setup[/script]).
	p.runPodPostLaunchSetup(ctx, podName, cfg)

	nudgeAllowed := true
	if acceptDialogs {
		allowed, err := p.runStartupDialogPass(ctx, name, cfg)
		if err != nil {
			return fmt.Errorf("k8s relaunch %q: accepting startup dialogs: %w", name, err)
		}
		nudgeAllowed = allowed
	}

	// Post-relaunch liveness: detect an agent that dies immediately.
	if k8sRequiresPostStartLiveness(cfg) {
		if p.postStartSettle > 0 {
			timer := time.NewTimer(p.postStartSettle)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return fmt.Errorf("k8s relaunch %q: %w", name, ctx.Err())
			case <-timer.C:
			}
		}
		if _, err := p.ops.execInPod(ctx, podName, "agent",
			[]string{"tmux", "has-session", "-t", tmuxSession}, nil); err != nil {
			return fmt.Errorf("%w: session %q died immediately after relaunch: %w",
				runtime.ErrSessionDiedDuringStartup, name, err)
		}
	}

	if cfg.Nudge != "" && nudgeAllowed {
		_ = p.Nudge(name, runtime.TextContent(cfg.Nudge))
	}
	return nil
}

func k8sRequiresPostStartLiveness(cfg runtime.Config) bool {
	if cfg.Lifecycle == runtime.LifecycleOneShot {
		return false
	}
	return runtime.HasManagedStartupHints(cfg)
}

// Stop deletes the pod(s) for the named session. Missing/not-found is
// idempotent (no error: the session is genuinely gone), but a transport
// failure surfaces. A list failure is "unknown state", NOT "session gone" —
// swallowing it would let the seam adapter (Runtime.Teardown → Stop) drop
// tracking while pods and their PVCs keep running untracked, leaking the most
// expensive runtime. Delete errors are joined for the same reason; only a
// genuine Kubernetes NotFound (the pod raced to gone) is treated as idempotent.
// This mirrors the ssh provider's Stop discrimination.
func (p *Provider) Stop(name string) error {
	ctx := context.Background()
	label := SanitizeLabel(name)

	pods, err := p.ops.listPods(ctx, "gc-session="+label, "")
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil // session genuinely gone
		}
		return fmt.Errorf("k8s stop %q: listing pods: %w", name, err)
	}
	var errs []error
	for i := range pods {
		if delErr := p.ops.deletePod(ctx, pods[i].Name, 5); delErr != nil && !apierrors.IsNotFound(delErr) {
			errs = append(errs, fmt.Errorf("deleting pod %q: %w", pods[i].Name, delErr))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("k8s stop %q: %w", name, errors.Join(errs...))
	}
	return nil
}

// Interrupt sends Ctrl-C to the tmux session inside the pod.
func (p *Provider) Interrupt(name string) error {
	_ = p.carrier().Interrupt(context.Background(), name) // best-effort
	return nil
}

// IsRunning reports whether the session has a running pod with a live tmux session.
func (p *Provider) IsRunning(name string) bool {
	ctx := context.Background()
	podName, err := p.findRunningPod(ctx, name)
	if err != nil {
		return false
	}
	// Pod Running + tmux session alive.
	_, err = p.ops.execInPod(ctx, podName, "agent",
		[]string{"tmux", "has-session", "-t", tmuxSession}, nil)
	return err == nil
}

// ObserveLivenessWithError reports pod and agent-process liveness without
// collapsing Kubernetes API or pod-exec failures into confirmed absence.
func (p *Provider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	ctx, cancel := context.WithTimeout(context.Background(), livenessObservationTimeout)
	defer cancel()

	label := SanitizeLabel(name)
	pods, err := p.servePods(ctx, "gc-session="+label, "", func(pods []corev1.Pod) bool {
		pod := firstRunningPod(pods)
		if pod == nil {
			return false
		}
		// A cached "agent container not running" status makes probeTmuxLiveness
		// answer a definitive negative without exec; confirm it directly so a
		// lagging watch cannot report a live session stopped.
		if running, known := agentContainerRunning(pod); known && !running {
			return false
		}
		return true
	})
	if err != nil {
		return runtime.Liveness{}, fmt.Errorf("observing k8s session %q: listing pods: %w: %w", name, runtime.ErrRuntimeUnavailable, err)
	}
	if len(pods) == 0 {
		return runtime.Liveness{}, nil
	}
	pod := firstRunningPod(pods)
	if pod == nil {
		return runtime.Liveness{}, nil
	}

	alive, definitive, probeErr := p.probeTmuxLiveness(ctx, pod)
	if !definitive {
		return runtime.Liveness{}, fmt.Errorf("observing k8s session %q: tmux probe: %w: %w", name, runtime.ErrRuntimeUnavailable, probeErr)
	}
	if !alive {
		return runtime.Liveness{}, nil
	}
	if len(processNames) == 0 {
		return runtime.Liveness{Running: true, Alive: true}, nil
	}
	for _, processName := range processNames {
		if strings.TrimSpace(processName) == "" {
			continue
		}
		_, err := p.ops.execInPod(ctx, pod.Name, "agent", []string{"pgrep", "-f", processName}, nil)
		if err == nil {
			return runtime.Liveness{Running: true, Alive: true}, nil
		}
		var exitErr execerr.ExitError
		if errors.As(err, &exitErr) && exitErr.Exited() {
			continue
		}
		return runtime.Liveness{Running: true}, fmt.Errorf("observing k8s session %q process %q: %w: %w", name, processName, runtime.ErrRuntimeUnavailable, err)
	}
	return runtime.Liveness{Running: true}, nil
}

// IsAttached reports whether a user terminal is connected to the tmux
// session inside the pod.
func (p *Provider) IsAttached(name string) bool {
	ctx := context.Background()
	podName, err := p.findRunningPod(ctx, name)
	if err != nil {
		return false
	}
	output, err := p.ops.execInPod(ctx, podName, "agent",
		[]string{"tmux", "display-message", "-t", tmuxSession, "-p", "#{session_attached}"}, nil)
	if err != nil {
		return false
	}
	return strings.TrimSpace(output) == "1"
}

// Attach shells out to kubectl exec -it for full TTY passthrough.
func (p *Provider) Attach(name string) error {
	ctx := context.Background()
	podName, err := p.findRunningPod(ctx, name)
	if err != nil {
		return fmt.Errorf("attach: no running pod for session %q", name)
	}

	args := []string{}
	if p.k8sContext != "" {
		args = append(args, "--context", p.k8sContext)
	}
	args = append(args, "-n", p.namespace, "exec", "-it", podName, "--",
		"tmux", "attach", "-t", tmuxSession)

	cmd := exec.CommandContext(ctx, "kubectl", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// ProcessAlive checks if the named processes are running inside the pod.
func (p *Provider) ProcessAlive(name string, processNames []string) bool {
	if len(processNames) == 0 {
		return true
	}
	ctx := context.Background()
	label := SanitizeLabel(name)

	pods, err := p.servePods(ctx, "gc-session="+label, "", func(pods []corev1.Pod) bool {
		return len(pods) > 0 && pods[0].DeletionTimestamp == nil && pods[0].Status.Phase == corev1.PodRunning
	})
	if err != nil || len(pods) == 0 {
		return false
	}
	pod := &pods[0]

	// Check deletionTimestamp — pod in graceful shutdown is not alive.
	if pod.DeletionTimestamp != nil {
		return false
	}
	if pod.Status.Phase != corev1.PodRunning {
		return false
	}

	for _, pname := range processNames {
		_, err := p.ops.execInPod(ctx, pod.Name, "agent",
			[]string{"pgrep", "-f", pname}, nil)
		if err == nil {
			return true
		}
	}
	return false
}

// Nudge types a message into the tmux session followed by Enter.
// Uses -l (literal mode) so tmux key names in the message text are not
// interpreted as keystrokes. Content blocks are flattened to text. The
// delivery is a poke whose keystroke echo GetLastActivity discounts (see
// [Provider.poke]).
func (p *Provider) Nudge(name string, content []runtime.ContentBlock) error {
	ctx := context.Background()
	return p.poke(ctx, name, func() error { return p.carrier().Nudge(ctx, name, content) })
}

// SendKeys sends bare keystrokes to the tmux session, as a poke whose
// keystroke echo GetLastActivity discounts (see [Provider.poke]).
// Best-effort on a missing session (contract: no-op), but a genuine
// transport failure to a live pod is propagated (#4389).
func (p *Provider) SendKeys(name string, keys ...string) error {
	ctx := context.Background()
	if err := p.poke(ctx, name, func() error { return p.carrier().SendKeys(ctx, name, keys...) }); err != nil && !errors.Is(err, runtime.ErrSessionNotFound) {
		return err
	}
	return nil
}

// poke runs send, gc's own input to the session, and records it in the poke
// ledger: tmux counts gc's keystrokes as window activity even when the agent
// never answers, so GetLastActivity discounts their echo. The session's raw
// activity is read before send types anything, the genuine baseline, and
// again once send has delivered, the echo: the pod stamps both on its own
// clock, so the echo is matched there and only the grace runs on the
// provider's ([runtime.PokeLedger]).
func (p *Provider) poke(ctx context.Context, name string, send func() error) error {
	commit := p.pokes.Begin(name, p.rawActivity(ctx, name))
	if err := send(); err != nil {
		return err
	}
	commit(p.clock(), p.rawActivity(ctx, name))
	return nil
}

// clock is the poke ledger's time source.
func (p *Provider) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// RunLive re-applies session_live commands. Not yet supported for K8s.
func (p *Provider) RunLive(_ string, _ runtime.Config) error {
	return nil
}

// SetMeta stores a key-value pair in the tmux environment.
func (p *Provider) SetMeta(name, key, value string) error {
	ctx := context.Background()
	podName, err := p.findPod(ctx, name)
	if err != nil {
		return nil // best-effort
	}
	_, _ = p.ops.execInPod(ctx, podName, "agent",
		[]string{"tmux", "set-environment", "-t", tmuxSession, key, value}, nil)
	return nil
}

// GetMeta retrieves a metadata value from the tmux environment. Identity
// keys (isPodIdentityKey) are read from the serving pod's spec first, then
// that pod's tmux session environment, then (the capability token key only)
// tmux's global environment (getPodIdentityMeta).
func (p *Provider) GetMeta(name, key string) (string, error) {
	ctx := context.Background()
	if isPodIdentityKey(key) {
		return p.getPodIdentityMeta(ctx, name, key)
	}
	podName, err := p.findPod(ctx, name)
	if err != nil {
		return "", nil
	}
	output, err := p.ops.execInPod(ctx, podName, "agent",
		[]string{"tmux", "show-environment", "-t", tmuxSession, key}, nil)
	if err != nil {
		return "", nil
	}
	output = strings.TrimSpace(output)
	// tmux output: "KEY=VALUE" (set), "-KEY" (unset).
	if strings.HasPrefix(output, "-") {
		return "", nil // explicitly unset
	}
	if _, val, ok := strings.Cut(output, "="); ok {
		return val, nil
	}
	return "", nil
}

// getPodIdentityMeta reads an identity key for the serving pod. A non-empty
// value in the agent container's spec env wins, with no exec. Otherwise the
// same pod's tmux environment answers: the session scope first, which carries
// values stamped after launch by SetMeta (adoption, stampAdoptedRuntime), and,
// for a capability key only (runtime.MetaCapabilityEnvKey), tmux's global
// scope when the session has no entry at all. The incarnation token is
// delivered there and never reaches the Pod spec. A session entry, even an
// empty one or a "-KEY" removal marker, is the answer and is not looked past.
// Only tmux's own "unknown variable" reply is an absent entry; any other
// failed read is unavailable, not empty, so attribution reads unknown rather
// than foreign. Under LINUX_USERNAME the reads go to the dynamic user's tmux
// server (through `su - <user>`), which is the one the entrypoint started.
func (p *Provider) getPodIdentityMeta(ctx context.Context, name, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, livenessObservationTimeout)
	defer cancel()
	pods, err := p.servePods(ctx, "gc-session="+SanitizeLabel(name), "", func(pods []corev1.Pod) bool { return firstRunningPod(pods) != nil })
	if err != nil {
		return "", fmt.Errorf("reading k8s session %q metadata %s: listing pods: %w: %w", name, key, runtime.ErrRuntimeUnavailable, err)
	}
	pod := firstRunningPod(pods)
	if pod == nil {
		return "", runtime.ErrSessionNotFound
	}
	value, found, err := podSpecIdentityValue(pod, key)
	if err != nil {
		return "", fmt.Errorf("reading k8s session %q metadata %s: %w", name, key, err)
	}
	if found && value != "" {
		return value, nil
	}
	user := podEnvValue(pod, "LINUX_USERNAME")
	value, noEntry, err := p.tmuxIdentityRead(ctx, pod.Name, user, key, "-t", tmuxSession)
	if err != nil {
		return "", fmt.Errorf("reading k8s session %q metadata %s: tmux environment: %w: %w", name, key, runtime.ErrRuntimeUnavailable, err)
	}
	if !noEntry {
		return value, nil
	}
	if !runtime.MetaCapabilityEnvKey(key) {
		return "", fmt.Errorf("reading k8s session %q metadata %s: tmux environment: %w: no session entry", name, key, runtime.ErrRuntimeUnavailable)
	}
	value, noEntry, err = p.tmuxIdentityRead(ctx, pod.Name, user, key, "-g")
	if err != nil {
		return "", fmt.Errorf("reading k8s session %q metadata %s: tmux global environment: %w: %w", name, key, runtime.ErrRuntimeUnavailable, err)
	}
	if noEntry {
		return "", nil // both scopes say unset
	}
	return value, nil
}

// tmuxIdentityRead runs one `tmux show-environment` read on pod's agent
// container, scoped by scope ("-t <session>" or "-g"). noEntry is true only
// when tmux ran and answered "unknown variable" with an exit status; every
// other failure is returned as err. A set value, an empty value and a "-KEY"
// removal marker are answers (noEntry false): the marker reads empty. A
// non-empty user (LINUX_USERNAME) runs the read as that user through
// `su - <user> -c`, so it reaches the tmux server the entrypoint started as
// that user rather than root's; su passes tmux's exit status and stderr through.
func (p *Provider) tmuxIdentityRead(ctx context.Context, pod, user, key string, scope ...string) (value string, noEntry bool, err error) {
	output, err := p.ops.execInPod(ctx, pod, "agent", tmuxIdentityReadArgv(user, key, scope), nil)
	if err != nil {
		var exited execerr.ExitError
		if errors.As(err, &exited) && exited.Exited() && strings.Contains(err.Error(), "unknown variable") {
			return "", true, nil
		}
		return "", false, err
	}
	output = strings.TrimSpace(output)
	if strings.HasPrefix(output, "-") {
		return "", false, nil
	}
	if _, val, ok := strings.Cut(output, "="); ok {
		return val, false, nil
	}
	return "", false, nil
}

// tmuxIdentityReadArgv returns the `tmux show-environment` argv for one
// identity read: bare when user is empty, otherwise wrapped in
// `su - <user> -c` with every argument shell-quoted.
func tmuxIdentityReadArgv(user, key string, scope []string) []string {
	if user == "" {
		argv := append([]string{"tmux", "show-environment"}, scope...)
		return append(argv, key)
	}
	script := shellquote.Quote("tmux") + " show-environment"
	for _, arg := range scope {
		script += " " + shellquote.Quote(arg)
	}
	script += " " + shellquote.Quote(key)
	return []string{"su", "-", user, "-c", script}
}

// podSpecIdentityValue returns key's literal value in pod's agent container
// env. A value sourced through ValueFrom cannot be read here and is
// unavailable.
func podSpecIdentityValue(pod *corev1.Pod, key string) (string, bool, error) {
	for _, container := range pod.Spec.Containers {
		if container.Name != "agent" {
			continue
		}
		for _, value := range container.Env {
			if value.Name != key {
				continue
			}
			if value.ValueFrom != nil {
				return "", true, runtime.ErrRuntimeUnavailable
			}
			return value.Value, true, nil
		}
	}
	return "", false, nil
}

// isPodIdentityKey reports the identity keys read from the pod spec, with the
// tmux session environment as the fallback for values SetMeta stamped after
// launch and, for the capability token key, tmux's global environment, where a
// credential kept out of the Pod spec is delivered.
func isPodIdentityKey(key string) bool {
	switch key {
	case "GC_SESSION_ID", "GC_INSTANCE_TOKEN", "GC_RUNTIME_EPOCH":
		return true
	default:
		return false
	}
}

// firstRunningPod selects the same serving pod for liveness and identity
// reads. Terminating and failed replacements must not supply stale identity
// metadata for a different live pod.
func firstRunningPod(pods []corev1.Pod) *corev1.Pod {
	for i := range pods {
		if pods[i].DeletionTimestamp == nil && pods[i].Status.Phase == corev1.PodRunning {
			return &pods[i]
		}
	}
	return nil
}

// RemoveMeta removes a metadata key from the tmux environment.
func (p *Provider) RemoveMeta(name, key string) error {
	ctx := context.Background()
	podName, err := p.findPod(ctx, name)
	if err != nil {
		return nil // best-effort
	}
	_, _ = p.ops.execInPod(ctx, podName, "agent",
		[]string{"tmux", "set-environment", "-t", tmuxSession, "-u", key}, nil)
	return nil
}

// Peek captures the last N lines of tmux pane output (best-effort: empty on failure).
func (p *Provider) Peek(name string, lines int) (string, error) {
	out, _ := p.carrier().Peek(context.Background(), name, lines) // best-effort
	return out, nil
}

// ListRunning returns names of all running sessions with the given prefix.
func (p *Provider) ListRunning(prefix string) ([]string, error) {
	ctx := context.Background()
	pods, err := p.ops.listPods(ctx, "app=gc-agent", "status.phase=Running")
	if err != nil {
		return nil, err
	}
	var names []string
	for i := range pods {
		pod := &pods[i]
		// Prefer annotation (raw name) over label (sanitized).
		name := pod.Annotations["gc-session-name"]
		if name == "" {
			name = pod.Labels["gc-session"]
		}
		if name == "" {
			continue
		}
		if prefix == "" || strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	return names, nil
}

// ListRunningComplete implements [runtime.ListingAttestation]: the apiserver's
// Running-pod list either errors or lists every Running gc-agent pod. The
// listing is complete but not city-scoped: the selector is app=gc-agent in the
// shared namespace, so a same-named session of another city in that namespace
// is listed too and can mask this city's session dying.
func (p *Provider) ListRunningComplete() bool { return true }

// ListRunningShared implements [runtime.SharedListing]: the listing is every
// Running gc-agent pod in the namespace, which other cities may share.
func (p *Provider) ListRunningShared() bool { return true }

// GetLastActivity returns the time of the last I/O in the tmux session (zero
// if unknown), read as the local tmux provider reads it: the newest
// #{window_activity} of the session's windows, less the keystroke echo of
// gc's own nudges and keys (see [Provider.poke]). #{session_activity} is
// pinned at creation/attach time for a detached session and does not advance
// when the agent prints output.
func (p *Provider) GetLastActivity(name string) (time.Time, error) {
	return p.pokes.Discount(name, p.rawActivity(context.Background(), name), p.clock()), nil
}

// rawActivity reads the session's raw activity clock, the newest
// #{window_activity} of the in-pod tmux session's windows (zero if unknown).
func (p *Provider) rawActivity(ctx context.Context, name string) time.Time {
	activity, err := runtime.ReadTmuxWindowActivity(ctx, p, name, tmuxSession)
	if err != nil {
		return time.Time{}
	}
	return activity
}

// ClearScrollback clears the tmux scrollback buffer (best-effort).
func (p *Provider) ClearScrollback(name string) error {
	_ = p.carrier().ClearScrollback(context.Background(), name) // best-effort
	return nil
}

// Capabilities reports K8s provider capabilities. The K8s provider
// supports activity tracking via tmux window_activity but does not
// support attachment detection from the controller host.
func (p *Provider) Capabilities() runtime.ProviderCapabilities {
	return runtime.ProviderCapabilities{
		CanReportActivity: true,
	}
}

// SleepCapability reports that k8s sessions can participate in timed-only
// idle sleep. The controller cannot observe attachment state from the host.
func (p *Provider) SleepCapability(string) runtime.SessionSleepCapability {
	return runtime.SessionSleepCapabilityTimedOnly
}

// CopyTo copies a local file/directory into the pod via tar.
func (p *Provider) CopyTo(name, src, relDst string) error {
	ctx := context.Background()
	podName, err := p.findRunningPod(ctx, name)
	if err != nil {
		return nil // best-effort
	}
	dst := "/workspace"
	if relDst != "" {
		dst = "/workspace/" + relDst
	}
	return copyToPod(ctx, p.ops, podName, "agent", src, dst)
}

// --- Internal helpers ---

// livenessProbeAttempts is how many times probeTmuxLiveness will ask before
// reporting that it could not tell. The exec path through the apiserver and
// kubelet flakes independently of the pod, and a single blip is not evidence
// about tmux; two unanswered attempts in a row are at least a pattern.
const livenessProbeAttempts = 2

// probeTmuxLiveness asks whether the session's tmux server is alive inside pod.
//
// It returns three-valued, not two: alive, and whether the answer is
// definitive. A definitive answer means something actually established the
// fact — either the pod's own status says the agent container is not running,
// or `tmux has-session` ran inside it and exited. An indefinite answer means
// the exec never got there (SPDY dial failure, apiserver error, stream timeout,
// canceled context), which says nothing at all about tmux.
//
// Collapsing those two into "not alive" is how a transport flake becomes a
// deleted pod. Callers that act destructively on a negative must require
// definitive; callers that only defer may ignore it.
func (p *Provider) probeTmuxLiveness(ctx context.Context, pod *corev1.Pod) (alive, definitive bool, err error) {
	// The pod's status is a second, independent channel, and it settles the
	// case the exec cannot: a pod whose phase is Running but whose agent
	// container is not (crash loop, OOM, terminated) answers every exec with an
	// apiserver-level error that is indistinguishable from a flake. Reading
	// that as "I could not tell" would leave a genuinely broken pod in place
	// forever. The container not running IS a definitive tmux negative, and it
	// comes from the list we already did rather than from the connection that
	// is in doubt.
	if running, known := agentContainerRunning(pod); known && !running {
		return false, true, fmt.Errorf("agent container in pod %s is not running", pod.Name)
	}
	podName := pod.Name
	for attempt := 0; attempt < livenessProbeAttempts; attempt++ {
		_, err = p.ops.execInPod(ctx, podName, "agent",
			[]string{"tmux", "has-session", "-t", tmuxSession}, nil)
		if err == nil {
			return true, true, nil
		}
		var exitErr execerr.ExitError
		if errors.As(err, &exitErr) && exitErr.Exited() {
			// The command ran in the container and reported no session. That
			// is a real tmux negative — the same discrimination Provider.Exec
			// already draws between an exit status and a transport failure.
			return false, true, err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return false, false, err
}

// agentContainerRunning reports whether the pod's agent container is running,
// and whether the pod status said anything about it at all. A status that has
// not been populated yet is not evidence either way.
func agentContainerRunning(pod *corev1.Pod) (running, known bool) {
	if pod == nil {
		return false, false
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == "agent" {
			return cs.State.Running != nil, true
		}
	}
	return false, false
}

// findRunningPod finds a running pod by session label.
// carrier returns the tmux carrier that drives this provider's sessions over
// the pod exec connection ([Provider.Exec]). The in-box tmux session is always
// tmuxSession ("main").
func (p *Provider) carrier() runtime.Carrier {
	return runtime.NewTmuxCarrier(p, tmuxSession)
}

// Exec implements [runtime.ExecProvider]: it runs argv inside the session
// pod's "agent" container and returns the command's standard output and exit
// code (execInPod returns stdout; stderr is folded into err on a transport
// failure). A command that runs but exits non-zero yields that code with a nil
// error; only a transport failure (no running pod, stream error) yields err.
// This is the connection the tmux carrier drives the session through.
func (p *Provider) Exec(ctx context.Context, name string, argv []string) ([]byte, int, error) {
	podName, err := p.findRunningPod(ctx, name)
	if err != nil {
		return nil, -1, fmt.Errorf("k8s exec %q: %w", name, err)
	}
	out, err := p.ops.execInPod(ctx, podName, "agent", argv, nil)
	if err != nil {
		var exitErr execerr.ExitError
		if errors.As(err, &exitErr) && exitErr.Exited() {
			// Ran and exited non-zero: the command's own result, not a
			// transport failure (per the ExecProvider contract).
			return []byte(out), exitErr.ExitStatus(), nil
		}
		return []byte(out), -1, err
	}
	return []byte(out), 0, nil
}

// findRunningPod resolves the running pod for name. A missing pod (scaled
// down, evicted, never provisioned) is reported as [runtime.ErrSessionNotFound]
// so callers can distinguish "session is gone" from a genuine transport
// failure reaching a pod that does exist — the same distinction Relaunch
// already draws at its own call site.
func (p *Provider) findRunningPod(ctx context.Context, name string) (string, error) {
	pod, err := p.findRunningPodObject(ctx, name)
	if err != nil {
		return "", err
	}
	return pod.Name, nil
}

func (p *Provider) findRunningPodObject(ctx context.Context, name string) (*corev1.Pod, error) {
	label := SanitizeLabel(name)
	pods, err := p.sessionPods(ctx, "gc-session="+label, "status.phase=Running")
	if err != nil {
		return nil, err
	}
	if len(pods) == 0 {
		return nil, fmt.Errorf("%w: no running pod for session %q", runtime.ErrSessionNotFound, name)
	}
	return pods[0].DeepCopy(), nil
}

// findPod finds a pod by session label (any phase).
func (p *Provider) findPod(ctx context.Context, name string) (string, error) {
	label := SanitizeLabel(name)
	// A cached pod that is not running is a negative for the callers that act
	// on the pod (exec), so it is confirmed with one direct list.
	pods, err := p.servePods(ctx, "gc-session="+label, "", func(pods []corev1.Pod) bool { return firstRunningPod(pods) != nil })
	if err != nil {
		return "", err
	}
	if len(pods) == 0 {
		return "", fmt.Errorf("no pod for session %q", name)
	}
	return pods[0].Name, nil
}

// waitForDeletion waits for a pod to be deleted.
func waitForDeletion(ctx context.Context, ops k8sOps, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		_, err := ops.getPod(ctx, name)
		if err != nil {
			return nil // gone
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("pod %s not deleted after %s", name, timeout)
}

// waitForPodRunning waits for the pod to reach Running phase.
func waitForPodRunning(ctx context.Context, ops k8sOps, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		pod, err := ops.getPod(ctx, name)
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		switch pod.Status.Phase {
		case corev1.PodRunning:
			return nil
		case corev1.PodFailed:
			return fmt.Errorf("pod %s failed", name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("pod %s not running after %s", name, timeout)
}

// waitForTmux waits for the tmux session to be available inside the pod.
func waitForTmux(ctx context.Context, ops k8sOps, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		_, err := ops.execInPod(ctx, name, "agent",
			[]string{"tmux", "has-session", "-t", tmuxSession}, nil)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("tmux session not ready in pod %s after %s", name, timeout)
}

type podHostedDoltIdentity struct {
	ProjectID string
	Prefix    string
	Database  string
	Host      string
	Port      string
}

func resolvePodHostedDoltIdentity(env map[string]string, prefix, managedHost, managedPort string) (*podHostedDoltIdentity, error) {
	projectKey, prefixKey, databaseKey := "GC_BEADS_PROJECT_ID", "GC_BEADS_PREFIX", "GC_DOLT_DATABASE"
	if prefix != "" {
		projectKey, prefixKey, databaseKey = prefix+"BEADS_PROJECT_ID", prefix+"BEADS_PREFIX", prefix+"DOLT_DATABASE"
	}
	projected, err := validateProjectedHostedStoreIdentity(env, prefix, managedHost, managedPort)
	if err != nil {
		return nil, err
	}
	if len(projected) == 0 {
		return nil, nil
	}
	return &podHostedDoltIdentity{
		ProjectID: strings.TrimSpace(env[projectKey]),
		Prefix:    strings.TrimSpace(env[prefixKey]),
		Database:  strings.TrimSpace(env[databaseKey]),
		Host:      projected["GC_DOLT_HOST"],
		Port:      projected["GC_DOLT_PORT"],
	}, nil
}

// initCityInPod copies the city directory and runs gc init inside the pod.
func initCityInPod(ctx context.Context, ops k8sOps, podName, ctrlCity, skipRel string, identity *podHostedDoltIdentity) error {
	// Streaming may leave a partial directory if the source or pod exec fails.
	// Use a bounded cleanup context even when the caller has been canceled.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = ops.execInPod(cleanupCtx, podName, "agent", []string{"rm", "-rf", "/tmp/city-src"}, nil)
	}()

	// Copy the city directory into the pod, including its current .gc state.
	if err := copyDirToPodSkipping(ctx, ops, podName, "agent", ctrlCity, "/tmp/city-src", skipRel); err != nil {
		return err
	}
	if err := writePodCityPrefix(ctx, ops, podName, identity); err != nil {
		return fmt.Errorf("carrying canonical City prefix into pod template: %w", err)
	}
	// Run gc init --from with GC_DOLT=skip so it does not start a local Dolt
	// server. Hosted City identity is passed explicitly because init's scope
	// validation requires the controller-owned project identity.
	// exec inherits the agent container's selected-scope environment, which may
	// describe a hosted rig store rather than the HQ City being initialized.
	// Keep only the runtime environment needed to find gc and its home config,
	// plus the remote-stage identity that fences storage genesis before the
	// on-disk record exists; HQ hosted identity is supplied below through
	// explicit init flags.
	args := []string{
		"sh", "-c",
		`exec env -i PATH="$PATH" HOME="$HOME" GC_DOLT=skip GC_REMOTE_STAGE_CONTROLLER="$GC_REMOTE_STAGE_CONTROLLER" GC_REMOTE_STAGE_CITY="$GC_REMOTE_STAGE_CITY" "$0" "$@"`,
		"gc", "init", "--from", "/tmp/city-src", "/workspace",
	}
	if identity != nil {
		args = append(args,
			"--dolt-host", identity.Host,
			"--dolt-port", identity.Port,
			"--dolt-database", identity.Database,
			"--dolt-project-id", identity.ProjectID,
		)
	}
	args = append(args, "--no-start", "--skip-provider-readiness")
	_, err := ops.execInPod(ctx, podName, "agent", args, nil)
	if err != nil {
		return err
	}
	return nil
}

type podRigProjection struct {
	binding              config.RigSiteBinding
	suspension           suspensionstate.State
	linuxUsername        string
	citySuspendedOnStart bool
	rigSuspendedOnStart  bool
}

// buildPodRigProjection makes a launch-time snapshot of the selected rig's
// binding and effective city/rig suspension state. A running Pod does not
// receive later suspension changes through this snapshot until Relaunch
// refreshes it. This snapshot does not provide live suspend, no-new-claims, or
// bounded drain for running Pods; that behavior is unverified and tracked in
// #8241.
func buildPodRigProjection(ctrlCity string, cfg runtime.Config) (*podRigProjection, error) {
	rigName := strings.TrimSpace(cfg.Env["GC_RIG"])
	rigRoot := strings.TrimSpace(cfg.Env["GC_RIG_ROOT"])
	if rigName == "" && rigRoot == "" {
		return nil, nil
	}
	if rigName == "" || rigRoot == "" {
		return nil, fmt.Errorf("rig-scoped session requires both GC_RIG and GC_RIG_ROOT")
	}
	ctrlCity = strings.TrimSpace(ctrlCity)
	if ctrlCity == "" {
		return nil, fmt.Errorf("rig-scoped session has no controller City path")
	}
	ctrlCity, err := filepath.Abs(ctrlCity)
	if err != nil {
		return nil, fmt.Errorf("resolving controller City path: %w", err)
	}
	ctrlCity = filepath.Clean(ctrlCity)

	cityCfg, _, err := config.LoadWithIncludesOptions(fsys.OSFS{}, filepath.Join(ctrlCity, "city.toml"), config.LoadOptions{SkipRevisionSnapshot: true})
	if err != nil {
		return nil, fmt.Errorf("loading controller City config: %w", err)
	}
	if _, err := config.ApplySiteBindings(fsys.OSFS{}, ctrlCity, cityCfg); err != nil {
		return nil, fmt.Errorf("loading controller City site bindings: %w", err)
	}
	var rig *config.Rig
	for i := range cityCfg.Rigs {
		if cityCfg.Rigs[i].Name == rigName {
			rig = &cityCfg.Rigs[i]
			break
		}
	}
	if rig == nil {
		return nil, fmt.Errorf("rig %q is not declared in controller City config", rigName)
	}
	if strings.TrimSpace(rig.Path) == "" {
		return nil, fmt.Errorf("rig %q has no configured path in controller City config or site binding", rigName)
	}
	configuredRigRoot, err := resolveControllerPath(ctrlCity, rig.Path)
	if err != nil {
		return nil, fmt.Errorf("resolving configured path for rig %q: %w", rigName, err)
	}
	requestedRigRoot, err := resolveControllerPath(ctrlCity, rigRoot)
	if err != nil {
		return nil, fmt.Errorf("resolving GC_RIG_ROOT for rig %q: %w", rigName, err)
	}
	if requestedRigRoot != configuredRigRoot {
		return nil, fmt.Errorf("GC_RIG_ROOT %q does not match configured path for rig %q (%q)", requestedRigRoot, rigName, configuredRigRoot)
	}
	rel, err := filepath.Rel(ctrlCity, requestedRigRoot)
	if err != nil {
		return nil, fmt.Errorf("mapping rig %q into pod workspace: %w", rigName, err)
	}
	podRigRoot := filepath.Clean(filepath.Join(podWorkspaceRoot, rel))
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || !strings.HasPrefix(podRigRoot, podWorkspaceRoot+"/") {
		// K8s workers only mount the controller City at /workspace. An external
		// rig root cannot be projected into that namespace, so fail closed rather
		// than start with GC_RIG_ROOT pointing at a different directory.
		return nil, fmt.Errorf("rig path %q is outside controller City %q and cannot be mapped under /workspace", requestedRigRoot, ctrlCity)
	}
	suspension, err := suspensionstate.Load(fsys.OSFS{}, ctrlCity)
	if err != nil {
		return nil, fmt.Errorf("loading controller rig suspension state: %w", err)
	}
	effectiveCitySuspended := suspensionstate.EffectiveCitySuspended(suspension, cityCfg.Workspace.EffectiveSuspendedOnStart())
	effectiveSuspended := suspensionstate.EffectiveRigSuspended(suspension, rigName, rig.EffectiveSuspendedOnStart())
	// Preserve other rig and reserved agent overrides from the source file,
	// while projecting effective values for the selected city and rig.
	podSuspension := suspension
	podSuspension.City = suspensionstate.Override{Suspended: &effectiveCitySuspended}
	if podSuspension.Rigs == nil {
		podSuspension.Rigs = make(map[string]suspensionstate.Override)
	}
	podSuspension.Rigs[rigName] = suspensionstate.Override{Suspended: &effectiveSuspended}
	return &podRigProjection{
		binding:              config.RigSiteBinding{Name: rigName, Path: podRigRoot},
		suspension:           podSuspension,
		linuxUsername:        strings.TrimSpace(cfg.Env["LINUX_USERNAME"]),
		citySuspendedOnStart: cityCfg.Workspace.EffectiveSuspendedOnStart(),
		rigSuspendedOnStart:  rig.EffectiveSuspendedOnStart(),
	}, nil
}

// refreshPodRigSuspensionSnapshot rereads runtime suspension state immediately
// before projection so a suspend issued while the Pod is being prepared is not
// overwritten by the earlier validation snapshot.
func refreshPodRigSuspensionSnapshot(ctrlCity string, projection *podRigProjection) error {
	if projection == nil {
		return nil
	}
	suspension, err := suspensionstate.Load(fsys.OSFS{}, ctrlCity)
	if err != nil {
		return fmt.Errorf("loading controller rig suspension state: %w", err)
	}
	effectiveCitySuspended := suspensionstate.EffectiveCitySuspended(suspension, projection.citySuspendedOnStart)
	effectiveRigSuspended := suspensionstate.EffectiveRigSuspended(suspension, projection.binding.Name, projection.rigSuspendedOnStart)
	projection.suspension = suspension
	projection.suspension.City = suspensionstate.Override{Suspended: &effectiveCitySuspended}
	if projection.suspension.Rigs == nil {
		projection.suspension.Rigs = make(map[string]suspensionstate.Override)
	}
	projection.suspension.Rigs[projection.binding.Name] = suspensionstate.Override{Suspended: &effectiveRigSuspended}
	return nil
}

func applyPodRigProjection(ctx context.Context, ops k8sOps, podName string, projection *podRigProjection) error {
	if projection == nil {
		return nil
	}
	sitePath := config.SiteBindingPath(podWorkspaceRoot)
	readSiteScript := `set -eu
target=$(readlink -f "$1" 2>/dev/null || printf '%s' "$1")
if [ -e "$1" ]; then printf '%s\n' "$target"; cat "$1"; else printf '%s\n%s' "$target" '__GC_SITE_BINDING_MISSING__'; fi
`
	readOutput, err := ops.execInPod(ctx, podName, "agent", []string{"sh", "-c", readSiteScript, "gc-read-site-binding", sitePath}, nil)
	if err != nil {
		return fmt.Errorf("reading pod-local site binding: %w", err)
	}
	siteTarget, siteData, found := strings.Cut(readOutput, "\n")
	if !found || strings.TrimSpace(siteTarget) == "" {
		return fmt.Errorf("reading pod-local site binding returned no target path")
	}
	if siteData == "__GC_SITE_BINDING_MISSING__" {
		siteData = ""
	}
	projectedSite, err := config.ProjectRigSiteBinding([]byte(siteData), projection.binding)
	if err != nil {
		return fmt.Errorf("projecting pod-local site binding: %w", err)
	}
	projectedSuspension, err := json.MarshalIndent(projection.suspension, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding pod-local rig suspension state: %w", err)
	}
	writeCommand := podRigProjectionWriteCommand(
		projectedSite,
		projectedSuspension,
		siteTarget,
		citylayout.SuspensionStateFile(podWorkspaceRoot),
		projection.linuxUsername,
	)
	_, err = ops.execInPod(ctx, podName, "agent", writeCommand, nil)
	if err != nil {
		return fmt.Errorf("writing pod-local rig binding and suspension state: %w", err)
	}
	return nil
}

func podRigProjectionWriteCommand(projectedSite, projectedSuspension []byte, sitePath, suspensionPath, linuxUsername string) []string {
	writeScript := `set -eu
umask 022
mkdir -p "$(dirname "$3")" "$(dirname "$4")"
site_mode=$(stat -c '%a' "$3" 2>/dev/null || printf '%s' '644')
printf '%s' "$1" | base64 -d > "$3.tmp"
chmod "$site_mode" "$3.tmp"
mv "$3.tmp" "$3"
printf '%s' "$2" | base64 -d > "$4.tmp"
chmod 600 "$4.tmp"
mv "$4.tmp" "$4"
if [ -n "$5" ]; then
  attempts=0
  until id "$5" >/dev/null 2>&1; do
    attempts=$((attempts + 1))
    if [ "$attempts" -ge 30 ]; then
      echo "timed out waiting for dynamic user $5" >&2
      exit 1
    fi
    sleep 1
  done
  chown "$5" "$3" "$4" "$(dirname "$3")" "$(dirname "$4")"
fi
`
	return []string{
		"sh", "-c", writeScript, "gc-rig-projection",
		base64.StdEncoding.EncodeToString(projectedSite),
		base64.StdEncoding.EncodeToString(projectedSuspension),
		sitePath,
		suspensionPath,
		linuxUsername,
	}
}

func resolveControllerPath(ctrlCity, path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(ctrlCity, path)
	}
	resolved, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

// podCityTemplateTOML is the city.toml of the template gc init --from copies
// inside the pod.
const podCityTemplateTOML = "/tmp/city-src/city.toml"

// podCityPrefixScript sets [workspace] prefix in the pod's city template to
// sys.argv[1], leaving the rest of the file as it was and the file untouched
// when the key already holds that value. The result is re-parsed so a template
// the line edit cannot express fails instead of initializing a wrong prefix.
const podCityPrefixScript = `import json, os, re, sys, tomllib
p, f = sys.argv[1], sys.argv[2]
s = open(f, "rb").read().decode()
if tomllib.loads(s).get("workspace", {}).get("prefix") == p:
    sys.exit(0)
lines = s.splitlines(True)
line = "prefix = " + json.dumps(p) + "\n"
head = next((i for i, x in enumerate(lines) if x.split("#")[0].strip() == "[workspace]"), None)
if head is None:
    if lines and not lines[-1].endswith("\n"):
        lines[-1] += "\n"
    lines += ["\n", "[workspace]\n", line]
else:
    end = next((i for i in range(head + 1, len(lines)) if lines[i].lstrip().startswith("[")), len(lines))
    key = next((i for i in range(head + 1, end) if re.match(r"\s*prefix\s*=", lines[i])), None)
    if key is None:
        lines.insert(head + 1, line)
    else:
        lines[key] = line
out = "".join(lines)
got = tomllib.loads(out).get("workspace", {}).get("prefix")
if got != p:
    sys.exit("cannot set [workspace] prefix in " + f)
open(f + ".tmp", "w").write(out)
os.replace(f + ".tmp", f)
`

// writePodCityPrefix carries the city's canonical prefix into the copied
// template before gc init --from reads it. gc init --from takes the city
// prefix only from city.toml [workspace] prefix: the site binding under .gc/
// and .beads/config.yaml are not copied, and --prefix is exclusive with
// --from. A nil identity or empty prefix leaves the template unchanged.
func writePodCityPrefix(ctx context.Context, ops k8sOps, podName string, identity *podHostedDoltIdentity) error {
	if identity == nil || identity.Prefix == "" {
		return nil
	}
	prefixB64 := base64.StdEncoding.EncodeToString([]byte(identity.Prefix))
	script := fmt.Sprintf(`PREFIX=$(printf '%%s' '%s' | base64 -d) && exec python3 -c "$0" "$PREFIX" %s`,
		prefixB64, shellquote.Quote(podCityTemplateTOML))
	_, err := ops.execInPod(ctx, podName, "agent", []string{"sh", "-c", script, podCityPrefixScript}, nil)
	return err
}

// remoteStageRecordPath is where a pod's remote-stage record lives: gc reads
// <city>/.gc/remote-stage.toml, and the pod's city root is /workspace in
// both staged and prebaked pods.
const remoteStageRecordPath = podWorkspaceRoot + "/.gc/remote-stage.toml"

// The remote-stage environment cmd/gc's remote_stage.go honors from process
// start. Keep the names in step with cmd/gc (remoteStageControllerEnv,
// remoteStageCityEnv).
const (
	remoteStageControllerEnv = "GC_REMOTE_STAGE_CONTROLLER"
	remoteStageCityEnv       = "GC_REMOTE_STAGE_CITY"
)

// remoteStageCityName is the controller's city name, else its path's base.
func remoteStageCityName(cityName, ctrlCity string) string {
	if strings.TrimSpace(cityName) == "" {
		return filepath.Base(ctrlCity)
	}
	return cityName
}

// remoteStageEnv marks the processes started from a pod's environment as a
// remote stage of ctrlCity, or nothing without a controller city: the
// entrypoint, the agent and its tmux server (re-exported through su for
// LINUX_USERNAME pods: suRemoteStageExports), and kubectl exec'd commands. A
// process started with a deliberately cleared environment relies on the
// on-disk record.
func remoteStageEnv(cityName, ctrlCity string) []corev1.EnvVar {
	if strings.TrimSpace(ctrlCity) == "" {
		return nil
	}
	return []corev1.EnvVar{
		{Name: remoteStageControllerEnv, Value: ctrlCity},
		{Name: remoteStageCityEnv, Value: remoteStageCityName(cityName, ctrlCity)},
	}
}

// remoteStageRecord renders the record cmd/gc's remote_stage.go reads.
func remoteStageRecord(cityName, ctrlCity string, now time.Time) string {
	cityName = remoteStageCityName(cityName, ctrlCity)
	return fmt.Sprintf("controller_city = %q\ncontroller_path = %q\nstaged_at = %q\n", cityName, ctrlCity, now.UTC().Format(time.RFC3339))
}

// writeRemoteStageInPod writes the pod's remote-stage record with a plain
// shell write (temp file, then rename), independent of the pod's gc version.
func writeRemoteStageInPod(ctx context.Context, ops k8sOps, podName, cityName, ctrlCity string) error {
	script := "mkdir -p " + podWorkspaceRoot + "/.gc && cat > " + remoteStageRecordPath + ".tmp && mv -f " + remoteStageRecordPath + ".tmp " + remoteStageRecordPath
	_, err := ops.execInPod(ctx, podName, "agent", []string{"sh", "-c", script}, strings.NewReader(remoteStageRecord(cityName, ctrlCity, time.Now())))
	return err
}

// initBeadsInPod verifies the existing canonical hosted-Dolt scope before
// updating only the pod-local server endpoint mirror. Missing or conflicting
// state fails closed without initializing or mutating the hosted store.
func initBeadsInPod(ctx context.Context, ops k8sOps, podName string, cfg runtime.Config, workDir, managedServiceHost, managedServicePort string) error {
	identity, err := resolvePodHostedDoltIdentity(cfg.Env, "", managedServiceHost, managedServicePort)
	if err != nil {
		return err
	}
	if identity == nil {
		return nil
	}
	storeRoot := projectedPodStoreRoot(cfg, workDir)
	identityPath := shellquote.Quote(contract.ProjectIdentityPath(""))
	portNum, err := strconv.Atoi(identity.Port)
	if err != nil {
		return fmt.Errorf("invalid projected GC_DOLT_PORT %q: %w", identity.Port, err)
	}
	patchJSON, err := json.Marshal(map[string]any{
		"dolt_server_host": identity.Host,
		"dolt_server_port": portNum,
	})
	if err != nil {
		return fmt.Errorf("marshaling beads patch: %w", err)
	}
	patchB64 := base64.StdEncoding.EncodeToString(patchJSON)
	projectIDB64 := base64.StdEncoding.EncodeToString([]byte(identity.ProjectID))
	prefixB64 := base64.StdEncoding.EncodeToString([]byte(identity.Prefix))
	databaseB64 := base64.StdEncoding.EncodeToString([]byte(identity.Database))
	doltHostB64 := base64.StdEncoding.EncodeToString([]byte(identity.Host))
	doltPortB64 := base64.StdEncoding.EncodeToString([]byte(identity.Port))
	storeRootB64 := base64.StdEncoding.EncodeToString([]byte(storeRoot))

	initCmd := fmt.Sprintf(
		`WD=$(echo '%s' | base64 -d) && PROJECT_ID=$(echo '%s' | base64 -d) && PREFIX=$(echo '%s' | base64 -d) && `+
			`DATABASE=$(echo '%s' | base64 -d) && DOLT_HOST=$(echo '%s' | base64 -d) && DOLT_PORT=$(echo '%s' | base64 -d) && `+
			`PATCH=$(echo '%s' | base64 -d) && cd "$WD" || exit 1; `+
			`test -f .beads/metadata.json && test -f `+identityPath+` && test -f .beads/config.yaml || `+
			`{ echo 'hosted Dolt scoped beads files are incomplete' >&2; exit 1; }; `+
			`grep -Fqx "id = \"$PROJECT_ID\"" `+identityPath+` || `+
			`{ echo 'hosted Dolt project identity does not match session scope' >&2; exit 1; }; `+
			`python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); `+
			`assert str(m.get("dolt_database", "")).strip() == sys.argv[2]; `+
			`assert str(m.get("project_id", "")).strip() == sys.argv[3]' `+
			`.beads/metadata.json "$DATABASE" "$PROJECT_ID" || `+
			`{ echo 'hosted Dolt database or project identity does not match session scope' >&2; exit 1; }; `+
			`GOT_PREFIX=$(BEADS_DIR="$WD/.beads" bd config get issue_prefix 2>/dev/null) || exit 1; `+
			`[ "$GOT_PREFIX" = "$PREFIX" ] || { echo 'hosted Dolt beads prefix does not match session scope' >&2; exit 1; }; `+
			`python3 -c "import json,sys; m=json.load(open('.beads/metadata.json')); `+
			`p=json.loads(sys.argv[1]); m.update(p); `+
			`json.dump(m,open('.beads/metadata.json','w'),indent=2)" "$PATCH" 2>/dev/null || `+
			`printf '%%s' "$PATCH" | python3 -c "import json,sys; `+
			`m=json.load(open('.beads/metadata.json')); `+
			`p=json.loads(sys.stdin.read()); m.update(p); `+
			`json.dump(m,open('.beads/metadata.json','w'),indent=2)"`,
		storeRootB64, projectIDB64, prefixB64, databaseB64, doltHostB64, doltPortB64, patchB64,
	)
	// bd reads the Dolt credentials from the private environment, so the
	// verifier is a private-stdin consumer like the session setup commands.
	return execWithPrivateEnv(ctx, ops, podName, cfg, []string{"sh", "-c", initCmd}, nil)
}

// verifyBeadsInPod confirms that canonical tracked .beads files are already
// present in the mounted workspace for bd-backed sessions. It intentionally
// does not create or rewrite .beads state inside the pod.
//
//nolint:unparam // tests exercise this helper through the canonical managed service constants.
func verifyBeadsInPod(ctx context.Context, ops k8sOps, podName string, cfg runtime.Config, storeRoot, managedServiceHost, managedServicePort string) error {
	projected, err := projectedPodDoltEnv(cfg.Env, managedServiceHost, managedServicePort)
	if err != nil {
		return err
	}
	if len(projected) == 0 {
		return nil
	}
	_, err = ops.execInPod(ctx, podName, "agent", []string{
		"sh", "-c",
		`cd "$1" && test -f .beads/metadata.json && test -f .beads/config.yaml`,
		"sh", storeRoot,
	}, nil)
	if err != nil {
		return fmt.Errorf("canonical .beads files missing or unreadable at %s: %w", storeRoot, err)
	}
	return nil
}

func buildRESTConfig(k8sContext string) (*rest.Config, error) {
	// Try in-cluster first.
	cfg, err := rest.InClusterConfig()
	if err == nil {
		return cfg, nil
	}
	// Fall back to kubeconfig.
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	overrides := &clientcmd.ConfigOverrides{}
	if k8sContext != "" {
		overrides.CurrentContext = k8sContext
	}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides).ClientConfig()
}

func managedServiceAlias() (string, string, error) {
	host := strings.TrimSpace(os.Getenv("GC_K8S_DOLT_HOST"))
	port := strings.TrimSpace(os.Getenv("GC_K8S_DOLT_PORT"))
	switch {
	case host == "" && port == "":
		return podManagedDoltHost, podManagedDoltPort, nil
	case host == "" || port == "":
		return "", "", fmt.Errorf("requires both GC_K8S_DOLT_HOST and GC_K8S_DOLT_PORT when either is set")
	default:
		return host, port, nil
	}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
