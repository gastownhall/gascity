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

## Private environment stays out of the Pod spec

A Pod spec is the argv analog: anyone who can read pods can read every literal
env value in it. `secretenv.go` applies `runtime.ArgvSecretEnvValue` to the
forwarded environment and keeps what it selects (credentials, the incarnation
token, any non-allow-listed key with a value) out of the Pod manifest and out of
every exec argv. Requirement: RUNTIME-CONTRACT-025.

- **Delivery.** `Start` delivers the private set once over `kubectl exec` stdin,
  after the hosted verifier and before the first launch gate opens, in staged and
  prebaked Pods. There is no gate of its own: add none, and keep the delivery the
  last exec before the first gate touch. The launcher reads the file after the
  last gate and before `pre_start`, as data, and removes it. A failed delivery is
  one attempt, then cleanup and an error wrapping the cause.
- **Consumers.** A `kubectl exec` child inherits only the Pod-spec environment.
  A command that needs a private value (today the hosted verifier and
  `session_setup` commands and script, at start and relaunch) goes through
  `execWithPrivateEnv`, which puts the payload on its stdin. Every other exec
  stays credential-free; do not add a consumer without a test that names it.
- **Classification.** The Pod env and the private set partition the same
  forwarded map (`podEnvSkipped`, `podEnvIsPrivate`). Keys that must stay literal
  are an exact-name table in `secretenv.go` (`podSpecEnvKeep`); extend it only
  together with a test, and never widen `runtime/envsecret.go` for this adapter.
- **`LINUX_USERNAME`.** `su -` clears the environment, so the payload is read
  inside the login shell and `pre_start` runs there, as that user. An entry
  already defined keeps precedence over the payload only when it is defined
  inside that login shell: Pod-spec entries do not survive `su -`.
- **Token.** The delivered incarnation token lives in tmux's global environment,
  never in the Pod spec. Relaunch respawns with it and does not adopt a newer
  mint. `GetMeta` reads an identity key from the serving pod's spec, then the
  tmux session environment, then, for the capability token key only, tmux's
  global environment: a session value shadows the global one, a session removal
  marker reads empty and is not looked past, and an empty answer means both
  environments report the key unset. Any other failed tmux read is
  `runtime.ErrRuntimeUnavailable`, never empty. Under `LINUX_USERNAME` tmux
  runs as that user, so these reads run through `su - <user>` to reach its
  server, not root's.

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
