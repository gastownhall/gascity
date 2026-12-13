# Kubernetes staging symlink containment

Goal: `ga-0iw2cqij`, filed by mayor at P2. Design prerequisite:
`ga-9rabyvg6`, routed to architect after this plan is published.
Source pin: `6ef35bae4953b4247561154f6198bc00d23d54f3`.

A link inside a staged work tree must not make the staging process copy
unrelated host file contents into a worker pod. The fix needs an explicit
containment and compatibility contract before tests or implementation are
admitted. This intake does not select between rejection, skipping,
preserving safe links or an explicit allowlist.

## Evidence and triage

Source reading confirms that `walkTarSkipping` in
`internal/runtime/k8s/staging.go` resolves symlinks, stats the resolved path
and opens that target without checking it against the staged root. The
archive retains the original relative entry name. The directory-copy path
streams that archive to the pod; existing stage errors propagate to Start's
pod cleanup path.

This is a source-confirmed hardening gap. PM ran no reproduction, archive
probe, host-file access, cluster or pod action. There is no claim about an
observed exposure, a working exploit or a shipped fix. The P2 priority is
preserved while architect defines the guarantee and its limits.

History and open-work searches found a classification-only change,
`57c268235fd`, carried by aging refresh `ga-3rkhtqsq`. Its Kubernetes change
adds an exception marker for deliberate resolution and broken-link
skipping; it does not add containment. Related `ga-iawy13.9` owns the
classification CI guard. These are related-only context, not security
prerequisites or duplicate containment scopes.

## Product acceptance to design against

1. An entry inside an authorized staged directory cannot cause unrelated
   outside-root file bytes to enter a successful archive or pod. The design
   defines the authorized root, including a source root that is itself a
   symlink, and the exact treatment of safe and unsafe links.
2. The chosen behavior is measurable for in-tree links, absolute and
   relative escapes, escaping chains, links supplied by checked-out content,
   directory links, broken/looping links and normal files. Shared-prefix
   sibling directories are not mistaken for descendants. Tests use owned
   synthetic fixtures; no host credential path or live secret is required.
3. Refusal or skip behavior is visible as defined by the design. Diagnostics
   identify the offending entry without target contents. A policy error
   follows existing staging-failure propagation and cannot release a
   partially staged worker. Streaming acknowledgements, cleanup, normalized
   archive ownership and exact-subtree omission keep their contracts.
4. The guarantee accounts for the resolve/stat/open boundary and safe tar
   entry/link behavior. Any remaining race or unsupported case is explicit;
   the existing TOCTOU comment alone is not evidence.
5. The change stays within native Kubernetes staging. Architect traces the
   shared walk's callers and identifies explicit single-file sources as a
   boundary check. Broader filesystem policy, new capability flags, provider
   interfaces and blanket allowlists are not presumed necessary.

## Design return and implementation gate

`ga-9rabyvg6` is a source/history-only architecture task. Its complete bead
notes require a selected policy, alternatives, source-root and failure
semantics, compatibility/race limits, a test matrix at existing entry points
and a bounded production Build scope. No tests, probes, code or generated
rule files are authored by architect during that step. ADR-relevant
decisions stay on the bead for maintainers to sync.

Useful existing evidence owners include `staging_test.go`'s tar/archive,
exact-subtree, streaming-failure and acknowledgement tests, plus the
provider's cleanup controls. Architect distinguishes archive-unit evidence,
Start failure propagation and any live proof; this intake authorizes no
live run. An eventual invariant change updates the owning `AGENTS.md` in
the fix PR.

The root has a same-store `blocks` edge to the design child. Implementation
starts only after its ruling is recorded and PM accepts the returned scope.
The expected lane is one `needs-tests` bead through validator, followed by
builder on that same bead, unless the design establishes a separable
prerequisite. PM creates no speculative implementation tree now and never
creates a test predecessor plus a second builder bead for the same scope.

Future tests require meaningful RED/GREEN and actual named PASS evidence
under Bazel, the unfiltered owning target, applicable nogo and required
checks. Resource growth uses the existing policy process; no new external
process, test target or census increase is presumed authorized. Complexity
acceptance is zero growth against the pinned base under the full rule;
the feature never edits `engdocs/complexity-baseline.json`.

## Scope separation and handoff

The origin is the G3 observation from `ga-7h8vbxl4`. That plan, A1's exact
procedure authorization and CH's priority hold are unaffected. External-rig
`ga-61pa5gih.8`, split storage `ga-61pa5gih.15` and staging-volume work remain
separate. They acquire no blocker from this intake.

Publish and verify this plan on its own
`docs/ga-0iw2cqij-staging-symlink-containment` branch, then sling the design
child to architect with `--nudge`. Read back routing and independently query
claimability; a sling receipt alone does not mean queued work. Send verified
context mail to architect and mayor.

Leave the parent open, unassigned, unrouted and `parent-record` while design
returns. Architect restores PM intake on this same parent and notifies PM
after recording the ruling; the design dependency remains until normal
completion. No readiness miss authorizes deleting an edge or changing a
prerequisite outcome. Tracker import is a no-op because no tracker skill is
installed in this session's skill tree.

No public security issue or exploit explanation is requested during intake.
A later public PR can describe containment hardening neutrally, with
synthetic evidence and no sensitive paths. Parent closure requires the
eventual accepted fix/evidence, not this planning artifact.
