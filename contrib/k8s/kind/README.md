# Kubernetes kind smoke

An optional, bounded, advisory smoke of the `contrib/k8s` deployment on a real
[kind](https://kind.sigs.k8s.io/) cluster. It builds the images, applies the
manifests, runs a city whose sessions are pods, slings one bead to an LLM-free
probe agent, and checks on the host that **that bead** closed. Refs #9522.

One entry point, the same locally and in CI
(`.github/workflows/k8s-kind-smoke.yml`):

```bash
bash contrib/k8s/kind/harness.sh all
```

It needs Go, git, python3, kind and kubectl (installed under `$HARNESS_STATE/bin`
when absent), and docker or podman (`ENGINE`, default follows
`KIND_EXPERIMENTAL_PROVIDER`). Stage subcommands (`up build push deploy city
smoke down status report`) exist for debugging.

## Results

`$HARNESS_REPORT_DIR/report.json` (`gascity.k8s-kind-smoke.report/v1`) is
written from an exit/TERM/INT trap, so a failed or cancelled run still leaves
one. It records the run identity, mode, engine, tool versions, per-stage
timings, the slung bead and how its closure was verified, the cleanup result,
and the workaround accounting. `diagnostics/` holds redacted controller, pod
and event logs. The kubeconfig and credentials are never published.

Exit status is zero only when the slung bead is verified closed **and** every
resource this run created was removed. `down` removes only what
`created.list` records for this run; a cluster or registry that already
existed is refused, never adopted. An invocation that is refused (an earlier
run's `created.list` is still non-empty, a bad setting) owns nothing and tears
nothing down; `harness.sh down` is how an earlier run is cleaned up.

## Bounds

Every external command has its own cap, and a command never runs past the time
that is left. `HARNESS_DEADLINE` (default 1500 s) is the budget for all stages;
`HARNESS_TEARDOWN_BUDGET` (default 240 s, one third for diagnostics, the rest
for teardown) is what a failed or hung run gets afterwards, so the report,
diagnostics and cleanup still happen inside the workflow step's 30 minutes.
A stage that would start after the deadline fails instead.

## Host state

`$HARNESS_STATE` (default `/var/tmp/gc-k8s-harness-$USER`) holds the kubeconfig
and the city's runtime files, so it is created `0700` and refused when it is
a symlink, owned by someone else, or writable by group or other. `bd` and `dolt`
are installed by the repo's checksum-pinned installers and the hash of what was
installed is recorded beside them; a copy whose record does not verify is
replaced, never reused. That is trust on first install: the installer's own
archive check is the root of trust, and the record only detects a later swap.

## Images

Every image this run builds or uses carries the run-unique tag `r<run id>`, and
`down` removes exactly those tags with a plain `rmi` (never forced, never by an
ID inferred from a listing). What it does not remove is listed in the report as
"left in place on purpose": the pulled node and registry images, the `:latest`
names `make docker-*` creates or that `SKIP_BUILD=1` reuses, and, with
`KEEP_IMAGES=1`, the run's own tags. Intermediate build-stage layers are the
engine's own cache; reclaim them with `docker image prune` or `podman image
prune` if you want them gone.

## Workarounds

Each accommodation for a gascity defect is a `WORKAROUND(<id>, <source>)`
marker in `harness.sh`. `workaround-inventory.json` holds one entry per marker
(defect, owner beads, per-mode status, the evidence it is still needed, the
removal condition); `derive-markers.py` lists the markers and `report.py`
refuses a harness and inventory that disagree. The report counts them per
mode, and never calls one "verified needed" without a removal experiment:

```bash
HARNESS_WORKAROUNDS_OFF=apply-order bash contrib/k8s/kind/harness.sh all
```

A run that still passes with a block off, and that reached the block, is the
removal proof the report records (`removed_with_proof`). A run that fails with
a block off, after reaching it, at one of the stages the inventory entry names,
is the evidence the report records as `verified_needed`; a failure at any other
stage says nothing about that block. A run with no block off (every CI run)
measured nothing about necessity, so its report and job summary print
"verified needed: not measured" and `verified_needed_measured` is `false`; a
zero there would read as "none needed".

## What the probe lane does not cover

`SMOKE_AGENT=probe` (the only mode CI runs) needs no credential and covers no
Claude login, trust, inference, mail or rig path. `SMOKE_AGENT=claude` needs
`CLAUDE_CREDENTIALS_JSON` and spends model tokens; it is for a person to run.
The docker engine path is only exercised on a runner. The namespace is
`gc`, as `contrib/k8s` hard-codes it.

## Runtime-channel lane (opt-in)

`RUNTIME_CHANNEL=on` runs the same city with the product runtime channel: the
host controller listens on this host's current default-route IPv4 address at a
per-run port (picked fresh, never a fixed one), and pods dial it. The switch is
exactly `on` or `off`, default `off`; anything else, an empty value included, is
refused before the run creates anything, and every stage of a staged run must
carry the same value. `off` writes no channel key. The channel's auth and
per-launch Secret are always on; there is no switch for either.

The lane changes nothing host-wide: no firewall, route, sysctl or Podman
setting, no wildcard bind, no persistent listener. If a pod cannot dial the
address, the host has no IPv4 default route, `ss` cannot be read, something
else owns the port, or a listener outlives the controller, the run fails and
says why; nothing is "fixed" for it. Stop and ask the architect before adding
a firewall rule, a wildcard bind, a persistent listener, or running auth off.

| Setting | Meaning |
|---|---|
| `RUNTIME_CHANNEL` | `on` or `off` (default `off`). |
| `CHANNEL_ENDPOINT_HOST` | Host or address the pods dial (default: the listen address). The port is always the per-run one. |
| `CHANNEL_CENSUS_MS` | Process-census cadence, whole milliseconds (default 100). |

What an `on` run records under `$HARNESS_STATE/run/channel/` (and the report's
`runtime_channel` section judges, `final_acceptance` always `pending`):

- `listener.env`, `ss.before|during|after[.rc]`: the listen address, the pod
  endpoint, the `ss` table before the controller starts, while it runs and after
  it stops, the pid that owns the listener (it must be this run's controller),
  and the throwaway-pod dial result (`bash` `/dev/tcp`, no agent, no credential).
- `source.env`, `image.env`, `commands.jsonl`: run id, exact source SHA, the
  pod image's config id and manifest digest, and every lane command with its cwd
  and return code.
- `census.jsonl`: the controller process, its descendants and every other
  process running the controller's own binary (a gc CLI is not a child of the
  controller), sampled from `/proc` every `CHANNEL_CENSUS_MS`
  (`channel_census.py`). A sampler gap of two cadences or more makes the census
  incomplete. Any process of the controller's binary other than the controller
  makes the run DIRTY; a process of another binary (a shell, `sleep`) is kept in
  the raw samples and is not a helper. The counted smoke therefore runs no gc
  CLI: it creates, routes and polls the smoke bead through the controller's own
  HTTP API on loopback. The city skips the orders that spawn helper processes
  (`[orders] skip`).
- `audit.jsonl`, `audit.env`: the API server's Metadata audit log, read back
  from the control-plane node, for the counted smoke window; the report counts
  the B1/B2/B3 requests and keeps `pods/exec` apart.
- `mhol.json`: optional, see below.

Limits of what this records, stated so nobody reads more into it:

- `hub_execs` is `0` as an unmeasured placeholder (the product exports no
  hub-exec counter) and is labelled so in `probe.env`.
- Auth and the Secret are recorded as the structural basis (the product has no
  unauthenticated mode), not as a wire capture.
- When the engine will not report an image digest, the lane records the sha256
  of `<engine> save` and says so in `image_source`, which the report prints.
  When `kubectl auth whoami` is unavailable, the audit user is the kubeconfig's
  user name, labelled unverified, and the run cannot pass: an unverified user,
  or a window whose only requests belong to other identities, is incomplete.
  The report prints the user, its source and the `other_identity` count.
- The kind audit-log configuration (a kubeadm `v1beta4` patch plus a mounted
  policy) has been exercised against fixtures only, not a live cluster.
- There is one counted block, the smoke window; no steady-state block.

### M-hol

M-hol is how long one control frame waits at the single connection writer while
bulk chunks are queued, over a real TLS websocket loopback. `bash
contrib/k8s/kind/channel_mhol.sh` runs the driver
(`internal/runtime/boxchannel/mhol_integration_test.go`) on this host through
Bazel, with the remote executor, the cache and cached results off, and writes
`$HARNESS_STATE/mhol.json`: N=200 raw samples for `unloaded`, `saturated` and
`throttled_reader`, with the load average and CPU count of each case. The
saturated p95 target is the architect's fixed 50 ms: the report judges against
that number itself, a record carrying another `target_ms` is invalid, and the
report prints the target. Each sample is the time from enqueue of a control
frame to its receipt, a lower bound on a full round trip. The result is
recorded on the host that ran it and is never gated in CI. CI runs the same test for a count only: a control frame waits
behind at most one bulk chunk. Run it on the commit the harness run reports and
before the smoke stage ends, when the harness copies `mhol.json` into the run;
the report refuses a verdict recorded for another commit. Without `mhol.json` the report says `NOT_RUN`.

## Failure injection

`INJECT_FAILURE=smoke` dies at the start of the smoke stage;
`before-report` runs and cleans up fully, then exits before writing
`report.json`. The workflow exposes both as the `inject_failure` dispatch
input, to prove the summary job fails closed and writes an incomplete report.

Provenance: ported from the investigator's harness (`ga-61pa5gih`, plan epic
`gm-oq61pu`).
