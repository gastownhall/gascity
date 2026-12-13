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

## Staged directory walks are confined to their root

Every directory walk that fills a pod (workdir, city template, directory
`copy_files`, `CopyTo`, the overlay temp dir) archives only content that
resolves inside the canonical form of that walk's configured root. The
operator naming a root authorizes following it once; a link found beneath it
is never authority.

- A link whose final target is inside the root is archived as a regular entry
  carrying the target's content, never as a tar link entry.
- A link whose target is outside is skipped and logged by relative name only,
  never by target path or content. Broken and looping links are skipped
  silently.
- File bytes are read through `os.Root` on the canonical root, and the tar
  header is written only after the open succeeds.
- An explicit single-file source is followed because the operator named that
  file.
- Out of scope: provider overlay sources (dereferenced by `internal/overlay`
  before the walk) and scoped-store file names.
