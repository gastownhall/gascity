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
existed is refused, never adopted.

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
removal proof the report records (`removed_with_proof`).

## What the probe lane does not cover

`SMOKE_AGENT=probe` (the only mode CI runs) needs no credential and covers no
Claude login, trust, inference, mail or rig path. `SMOKE_AGENT=claude` needs
`CLAUDE_CREDENTIALS_JSON` and spends model tokens; it is for a person to run.
The docker engine path is only exercised on a runner. The namespace is
`gc`, as `contrib/k8s` hard-codes it.

## Failure injection

`INJECT_FAILURE=smoke` dies at the start of the smoke stage;
`before-report` runs and cleans up fully, then exits before writing
`report.json`. The workflow exposes both as the `inject_failure` dispatch
input, to prove the summary job fails closed and writes an incomplete report.

Provenance: ported from the investigator's harness (`ga-61pa5gih`, plan epic
`gm-oq61pu`).
