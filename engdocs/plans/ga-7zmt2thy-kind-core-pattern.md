# Preserve the host core-dump destination during kind boot

Work bead: `ga-7zmt2thy`. Origin: HQ `gm-iog30g`, requested by mayor
`gcg-20996097` on December 1, 2026. This is P3 machinery under the normal
weekly budget. It has no Windows priority or quota exemption.

## Problem and current source

The HQ investigation reports that booting the pinned kind node image
replaces the host's `kernel.core_pattern` with `core`. It attributes the
write to the node's vendor `10-coredump-debian.conf`, applied by its
systemd-sysctl. Reported effects are missing coredumpctl evidence and large
core files written into process working directories. PM has not reproduced
the runtime effect.

At fetched main `01731ae2a48bcea6617fe1ad9929b87e3a56a548`,
`contrib/k8s/kind/harness.sh` generates `$RUN/kind.yaml` in two branches
around lines 351 and 360, then passes it to `kind create cluster`. Neither
branch supplies the proposed mask. Existing coverage lives in
`scripts/k8s_kind_smoke_workflow_test.go` and
`scripts/k8s_kind_smoke_report_test.go`.

The bounded candidate from pack-author is a run-owned empty regular file,
bound read-only into every generated node at
`/etc/sysctl.d/10-coredump-debian.conf`.
The [systemd sysctl.d specification](https://www.freedesktop.org/software/systemd/man/latest/sysctl.d.html)
gives same-name files in /etc priority over vendor files in /usr/lib.
The [kind configuration reference](https://kind.sigs.k8s.io/docs/user/configuration/#extra-mounts)
supports per-node host-file mounts with a read-only flag. These documented
mechanisms support the candidate; they do not replace a real boot proof.

## One scope and one handoff

Validator first authors the failing fixture-driven tests on `ga-7zmt2thy`,
then hands that same bead to builder. No separate implementation child is
created. The bead retains its exact `Build:` scope and acceptance cases.

Builder fixes the two existing generation branches and the backing-file
lifetime within the current harness ownership, deadline, cleanup and
report rules. Registry/containerd configuration, the pinned image and
default topology retain their behavior. Do not disable systemd-sysctl or
unrelated sysctls, write the host setting, or modify the HQ host guard.
A broader mechanism returns for architecture.

## Acceptance and evidence

| Requirement | Evidence |
|---|---|
| Both generated-config branches | RED against current main, then GREEN through actual config generation/create invocation; each node has the exact read-only empty-file mount. |
| Serialization and setup failure | A state path with spaces remains valid; a setup failure prevents cluster creation. |
| Ownership and lifetime | Pre-existing cluster/registry refusal remains; the backing file survives for the owned node lifetime and cleanup touches only this run. |
| Real boot | Changed canonical harness boots an owned disposable node; node becomes Ready and its read-only empty mask is inspected. |
| Host destination | Record the initial pipe-style value, observations through boot, post-ready and post-teardown values; each equals the baseline. An initially bare core value is not a prevention proof. |
| Guard independence | If the host guard is active, retain run-bounded logs with zero RESTORED entries attributable to this run. A rewrite followed by repair fails, even if the final value matches. If absent, record that fact. |
| Result integrity | Missing/unreadable observation is UNPROVEN. Record commands, timestamps, source/image/tool versions and cleanup under city-root artifacts for this bead. |
| Existing behavior | Existing kind workflow/report checks and required Bazel gates pass; normal hook and generated-file discipline applies. |

Use the bounded boot/teardown needed for the proof, without an LLM agent or
live-city credentials. Do not disable the host guard or change
core_pattern to make the check pass. The proposed mask remains unproven
until the real-kind acceptance passes.

The test handoff follows `scripts/AGENTS.md` and `TESTING.md`.
Run named tests with verbose Bazel evidence, `make check`, and
`make bazel-sync` when adding files/imports. Complexity is zero growth
against the pinned base; never refresh the feature's complexity baseline.

## Provenance and boundaries

The supported bulk dependency command recorded
`ga-7zmt2thy discovered-from gm-iog30g`; the raw two-ID dependency reader
verified it. The foreign edge is provenance, not a scheduling blocker.
The HQ record is for mayor to close as routed after receiving this Gas City
ID. PM does not close the implementation bead on packaging completion.

The separate host-side guard `gm-pyly5l` / `gm-8s6heh` is context,
not a required landing before this source change. Other repositories'
kind callers are outside this scope. If found, report them without
expanding this P3 fix or creating duplicate work.

