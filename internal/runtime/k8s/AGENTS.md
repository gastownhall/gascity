# Native Kubernetes session provider

The native provider's default agent Pods must satisfy Restricted Pod Security:
run as non-root, disable privilege escalation, drop all capabilities, and use
the RuntimeDefault seccomp profile. Leave UID, primary GID, and `fsGroup`
unset unless the city config or operator explicitly supplies them. Gas City does
not allocate UIDs; Kubernetes admission may assign one.

The agent image uses numeric `1001:0` as its non-root fallback. Writable image
paths use group 0 with group permissions matching the owner permissions. When
`[session.k8s] run_as_group` or `GC_K8S_RUN_AS_GROUP` selects a nonzero primary
GID, preserve that GID and add supplementary GID 0 so HOME and prebaked
workspace remain writable. Preserve any configured `fsGroup`; staged `emptyDir`
workspaces need it or a cluster-assigned `fsGroup` so kubelet applies writable
volume ownership. Do not make directories world-writable or add runtime chown to
the normal non-legacy path.

`LINUX_USERNAME` is a compatibility exception: its existing startup path needs
UID 0 for account creation, sudoers setup, ownership changes, and `su`. Keep
standalone use intact, but reject it when any UID, GID, or `fsGroup` is
explicitly configured through TOML or `GC_K8S_*` environment overrides. Do not
describe those Pods as Restricted-compatible.

## Pod informer (controller only)

Five session-pod reads are served from one shared, namespaced pod informer
(`informer.go`) instead of a LIST per operation: `ObserveLivenessWithError`,
`ProcessAlive`, `getPodIdentityMeta`, `findRunningPodObject` and `findPod`.
`Start`, `Stop` and `ListRunning` stay direct; they act on, or attest to the
completeness of, the API server's answer, so a cache must never stand in for it.
Keep it that way when adding a call site: a read that gates a destructive action
or a completeness claim lists directly.

- **Opt-in is process-level and controller-only.** `EnablePodInformer(ctx)` is
  called by the two controller entry points in `cmd/gc` (`doStartStandalone` in
  controller mode, `startOneCity`) through `enableK8sPodInformer`. There is no
  env var, config key or interface for it. A provider built while no opt-in is
  live (CLI helpers, one-shot start, pollers) has no informer and reads
  directly. Several opt-ins, one per supervised city, share one registry that
  stops when the last context ends.
- **One LIST and WATCH per (kubeconfig context, namespace) per process.** The
  informer selects pods by the label `gc-session` (existence), resync is 0, and
  it opts out of streamed WatchList so the API sees one LIST then one WATCH.
  Managed fields are stripped on the way in. `podInformer.pod(name)` returns a
  copy with name, UID, phase, deletion timestamp, init and app container
  waiting reason and message, conditions, labels and annotations.
- **Only three selectors are served from cache:** `gc-session=<label>`,
  `app=gc-agent`, and the field `status.phase=Running`. Any other selector or
  field is a counted direct read. Cached lists are sorted by name.
- **A cache-served negative is confirmed.** When the cached answer is not
  positive for the caller (no pod, or no running pod for the sites that need
  one), one direct list decides before the caller acts. A failed confirming
  list is an error, never absence (wrapped in `ErrRuntimeUnavailable` at the
  two observation sites). For liveness, a cached running pod whose `agent`
  container status is known not running is also a negative, because
  `probeTmuxLiveness` treats it as definitive without exec, so it is confirmed
  directly.
- **An unusable informer falls back, counted.** Not synced, initial sync failed
  or stopped each read directly, increment `fallbackCounts()[reason]`, and log
  the reason once to the provider's stderr writer.
- The `gc-session` label is set unconditionally in `buildPod` and has been since
  `pod.go` was created (`0bea5715ed3`); the informer's label scope relies on it.

## Runtime-channel hello admission

The provider receives the city-owned hub through `WithChannelHub` (or
`ChannelBinding.Option`, which also binds the hub's callbacks to the provider)
and the first-connection window through `WithChannelFirstConnectionTimeout`. It
calls the facade but never constructs or serves a hub. The config resolver owns
defaults and env; the provider applies no channel default. A positive window
bounds only `WaitReady` after SPDY setup. A nonpositive window leaves that wait
bounded by the caller's context. No hub or a legacy pod ignores the option.
Own-window expiry composes the pod cause or the egress/image guidance and
cleans the launch resources. Caller cancellation preserves its context error;
tests must not pin the own-window error's Go type or wrap.

The provider acceptance contract uses the informer only for the hub's
`PodSynced` gate (`ChannelBinding.PodSynced`: false until a provider is bound,
then informer present, not stopped, and synced). Cold, unsynced and stopped
informers refuse admission before calling the verifier, with zero pod GETs. A
stopped informer cannot retain a sticky successful sync result.

The verifier (`verifyChannelPod`) reads no informer state. Each candidate hello
that reaches it makes exactly one direct `ops.getPod(ctx, podName)` with empty
`GetOptions` under the caller's handshake deadline. UID, launch annotation and a
nil deletion timestamp determine identity; phase and session labels do not.
NotFound and identity mismatches return `(false, nil)`; other errors return
`(false, err)`. There is no retry, LIST or remembered admission result.
Steady-state operations add no pod GETs. Session binding belongs to the
handshake and the provider's derived key from the pod's sanitized label. The
authoritative C18 ruling is on ga-2h2527te and ga-38jje5k2, stamped
2026-12-11T07:03Z.

### Channel launch and steady-state routing

- The ten steady-state sites (IsRunning, ObserveLivenessWithError, IsAttached,
  ProcessAlive, SetMeta, GetMeta, getPodIdentityMeta, RemoveMeta,
  probeTmuxLiveness, Exec) all reach the pod through the one unexported
  `Provider.execSteady`. A pod without the `gc-launch-id` annotation stays on
  SPDY. A channel pod goes through the hub; with no hub or no connection it is
  immediately unavailable (`ErrRuntimeUnavailable`) and never falls back to
  SPDY. Start, staging and Relaunch stay on SPDY. `channel_boundary_test.go`
  fixes which functions may call `execInPod` directly.
- A channel launch creates one derived-key Secret (`gc-box-<launch_id>`) before
  the pod, then updates its ownerReference to the pod (no `blockOwnerDeletion`).
  Stop and every Start failure delete it. The controller's RBAC on Secrets is
  create, update and delete only; it never gets or lists one. K never appears in
  Pod JSON.
- Channel Secret volume: one `defaultMode`, 0440, no per-item mode, mounted
  read-only. The channel sets no UID, GID, fsGroup or supplemental group,
  chowns nothing and widens nothing. The box can read it only when the pod's
  groups include GID 0 or the volume's fsGroup; otherwise it exits 2 at startup
  and Start fails closed. The remedy is `[session.k8s] fs_group` or
  `GC_K8S_FS_GROUP`.
