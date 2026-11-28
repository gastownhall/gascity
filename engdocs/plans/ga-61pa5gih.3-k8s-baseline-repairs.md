# Repair the Kubernetes baseline and unblock the supported guide

Container: `ga-61pa5gih` · Authoring bead: `ga-61pa5gih.3`.
Intake base: `ef23c881d38ba5b11a5d4b68909b9d62a90e3452`.

The baseline demonstrated a host-orchestrated city completing work with
workarounds, while the shipped in-cluster path failed. This plan places the
four P1 bugs and three remaining guide prerequisites with their next owners.
It reuses the original bug IDs, preserving their evidence and operator lineage.

Mayor handoff `gcg-18606081` asks for this plan, P1 first, with Windows still
highest priority. Mayor's explicit decision keeps `ga-61pa5gih` open as the
container until its remaining child bugs close. Do not force-close it.

## Evidence and boundaries

The investigator's durable evidence lives under
`/home/jaword/projects/gc-management/.gc/artifacts/gascity/ga-61pa5gih/`:
`FINDINGS.md`, `journal.md` and `k8s-kind-harness.sh`. Its original measured
tree was `c2027dae0ac5`, with later cold harness runs on `da3ef53b010`.
Those measurements establish the failures and reproduction, not the result
of any future repair.

The Omnigent measurements are now delivered and `.14` is closed. Do not
repeat that investigation. The supported guide may select host orchestration
and single-store storage. In-cluster orchestration and split-storage/CN-2
remain separate capabilities; neither becomes a blanket prerequisite for
documenting the supported path.

The existing quick-fix plan `ga-0rxe5040` owns settings, pull policy, example
configuration, the mail-image build target, resources and the guide. Its
scopes stay intact. Contributor Secret projection (#7306), numeric security
(#7568) and the rest of chris-sanders' stack stay with their existing owners.
The same-store contributor landing record is `ga-1rvfjlfb`.

## Work graph and routes

| Existing bead | Priority | Next owner | Deliverable |
|---|---|---|---|
| `ga-61pa5gih.3` | P1 | Validator, then builder on this same bead | Correct pod-local city/bootstrap against the projected ledger identity |
| `ga-61pa5gih.4` | P1 | Architect | Decide the host/pod environment and credential boundary, preserving worker identity and existing Secret projection |
| `ga-61pa5gih.5` | P1 | Architect | Decide the smallest supported in-cluster bootstrap and worker-ledger contract |
| `ga-61pa5gih.6` | P1 | Validator, then builder on this same bead | Provider trust preparation for the actual pod work directory |
| `ga-61pa5gih.7` | P2 | Validator, then builder on this same bead | Installable manifests, non-root mail image, available cleanup image and authenticated readiness |
| `ga-61pa5gih.11` | P2 | Validator, then builder on this same bead | Correct first-start identity against an empty external ledger |
| `ga-61pa5gih.12` | P2 | Validator, then builder on this same bead | Refresh-free credential sync and its missing credentials README |
| `ga-8uhvrzs1` | P2 | Unassigned, unrouted standing record | Confirm actual landing of the five baseline repairs the supported guide requires |

All seven bugs already descend from the baseline container. No duplicate
test/build scopes are created. The five test-first bugs receive `needs-tests`;
their validators hand the same IDs to builder. The two decision scopes receive
`needs-architecture`; decided implementation scopes return through PM.

There is no invented build dependency between independent fixes merely
because they share a file. A harness run removes only its matching workaround
and identifies every retained one. `.4` and `.12` have a nonblocking `related`
edge to coordinate their distinct credential consumers/producers; `.5` and
`.3` have one for their distinct bootstrap contexts.

Guide `ga-9wlr4xcu` keeps every existing prerequisite and adds a `blocks`
edge to `ga-8uhvrzs1`. The record remains open until the actual repairs for
`.3`, `.4`, `.7`, `.11` and `.12` reach freshly fetched main. Record real
merge SHAs, ancestry/content evidence, shipped work records where present,
and check time before closing it. Follow implementation descendants when an
original bug passes through architecture. Design completion, a closed build
or a deploy awaiting merge does not satisfy this record.

The guide must not advertise Claude rig/per-bead startup as working before
`.6` lands. `.5` and `.15` remain explicit unsupported-path limitations, not
new blocking edges on the host/single-store guide.

## Measurable outcomes

Detailed Build/Acceptance sections are appended to each existing bug.

- **Pod initialization (`.3`):** named RED/GREEN tests observe effective
  bootstrap input and identity for managed-local and external endpoints.
  Removing `pod-init-no-database` from an owned harness copy still closes a
  bead against the intended ledger. Preserve prebaked behavior and do not
  report a failed required init as a usable session. Keep the separate
  identity workaround until `.11` lands if it remains necessary.
- **Environment boundary (`.4`):** architect classifies host context,
  deliberate pod settings, provider credentials and host-local lease tokens.
  The decision preserves remote-stage fences and the contributor Secret
  contract, defines positive cases, and supplies bounded implementation/test
  scope. A future smoke must work without `env-leak`; Pod JSON must contain
  neither inherited host paths nor literal controller/provider credentials.
- **In-cluster path (`.5`):** architect owns the bootstrap/ledger choice.
  Address fresh staging, copied initialized host state, persistent restarts,
  provider-aware ledger initialization, worker access and intended API
  configuration. Return slices that demonstrate an in-cluster smoke and PVC
  restart, or name the precise missing dependency rather than inventing a
  replacement transport.
- **Trust preparation (`.6`):** city, rig and per-bead paths launch without
  the dialog or a user-authored trust script. Tests cover effective pod paths,
  existing config preservation and restart. A real Claude rig worker closes
  its bead with the trust workaround removed, without modifying host config.
- **Manifests (`.7`):** one documented install on a fresh cluster succeeds;
  mail starts with verifiable non-root identity; a cleanup job completes;
  Dolt readiness authenticates without a password prompt or disclosure.
  Prove each defect with named tests and remove the corresponding harness
  workarounds. Preserve CVE pins and the separate mail-image target.
- **Fresh-ledger identity (`.11`):** init and first start against an empty
  owned external server work without copying IDs by hand. Existing matching
  stores work; true mismatches remain rejected without rewriting the store.
  Remove `identity-mismatch` for the relevant harness smoke.
- **Credential sync (`.12`):** both secret creation and deploy-time sync
  exclude refresh material, preserve the host source and supported access
  material, and reject invalid input without destroying a good Secret.
  Tests inspect actual prepared Secret input without printing real tokens.
  Claude authenticates and closes a bead with the refresh workaround removed.
  Add `contrib/k8s/README-credentials.md` with the supported expiry/replacement
  lifecycle; do not promise an in-pod credential broker.

`.4` and `.5` require decisions rather than PM-selected mechanisms. The
ledger channel belongs to `gm-oq61pu.8` (existing bd serve/connect work,
including draft #7540). The separate P2 runtime channel RFC is
`gm-oq61pu.5` / GitHub #9522. Neither handoff authorizes building the entire
runtime-v2 or CN-2 design as a shortcut for these P1 failures. If a real
cross-store prerequisite emerges, represent it with a same-store tracker;
a foreign `blocks` reference does not gate readiness.

## Verification and handoff

Use existing provider seams and real boundary behavior for named RED/GREEN
tests. Synchronize Bazel source/data inputs and run the owning tests,
`make check`, and the matching integration/acceptance tier for behavior
changed. Follow `TESTING.md` and the owning `AGENTS.md`. A refused command,
skipped test or empty filter is not a pass. Never lower resource floors.

Complexity is zero growth against the pinned base; never edit
`engdocs/complexity-baseline.json`. Apply the complete Actual pack
`complexity-zero-growth.md.tmpl` rule: a green base requires a green merge
check; otherwise compare base/merge output with no worse row and require
`COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` to show no new or
regressed row, or deleted function that still exists.

Publish and verify this plan before handing off. For each existing bug,
replace `needs-pm` with the target intake label, sling with `--nudge`, release
the PM claim and check the target's own `ready-visibility` result. Report
routing/admission separately from claimability or a held claim. Never keep
an in-progress PM claim merely to track a downstream chain.

The remaining baseline children `.8`, `.9`, `.10`, `.13` and `.15` stay as
separate future work; this plan does not silently absorb their path staging,
latency, diagnostics, bulk staging or split-storage scope. No tracker skill
is installed, so tracker import is a no-op. PM authored no implementation
or tests, and publication of this plan is not a product shipment.
