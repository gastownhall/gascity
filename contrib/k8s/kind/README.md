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

## The mail check

After the smoke stage, the `mail` stage proves mail between two agent pods with
the default provider (mail as beads): the city has no `[mail]` section and the
pods share no volume. `mail-sender` sends `mail-reader` a run-unique nonce;
`mail-reader` reads it with `gc mail` commands and closes its bead with the
message id and nonce. The host's own `gc` then gives the verdict
(`mail-verdict.py`): one message, from the sender to the reader, carrying the
nonce in the reader's close reason.

## What the probe lane does not cover

`SMOKE_AGENT=probe` (the only mode CI runs) needs no credential and covers no
Claude login, trust, inference or rig path. `SMOKE_AGENT=claude` needs
`CLAUDE_CREDENTIALS_JSON` and spends model tokens; it is for a person to run,
and it skips the mail check.
The docker engine path is only exercised on a runner. The namespace is
`gc`, as `contrib/k8s` hard-codes it.

## Failure injection

`INJECT_FAILURE=smoke` dies at the start of the smoke stage;
`before-report` runs and cleans up fully, then exits before writing
`report.json`. The workflow exposes both as the `inject_failure` dispatch
input, to prove the summary job fails closed and writes an incomplete report.

Provenance: ported from the investigator's harness (`ga-61pa5gih`, plan epic
`gm-oq61pu`).
