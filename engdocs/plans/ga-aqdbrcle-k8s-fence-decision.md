# Kubernetes incarnation fencing: recorded product direction

Decision task: ga-aqdbrcle, P2. Architecture: ga-0mlx4gtu.
Pinned intake base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.

PM and the mayor selected **ENFORCE**, with **E-read** as the route. Mayor
concurrence is recorded on ga-aqdbrcle and in gcg-19237889. ACCEPT was not
agreed. This records direction only; research and actual-main prerequisites
still prevent code dispatch. Preserve the architect's full source contract
and its unresolved questions on the original decision task.

Provider.GetMeta currently reads the tmux session environment. The delivered
incarnation token is in the global environment, so this read returns empty.
The consumers then apply different rules: some proceed, adoption can mint a
new token, and failed-Start recovery can reject the runtime as someone else's.
A generic statement that the fence is active would misdescribe that behavior.
Read-side visibility is the smallest proposed repair, but enabling it before
checking row-versus-pod identity could strand a warm-relaunched session.

## Decision and bounded reconsideration

| Direction | Product result | Required disposition |
| --- | --- | --- |
| ENFORCE, concurred | Kubernetes participates in incarnation checks with deliberate match, mismatch, empty and error behavior | Trace identity first; reconcile any mismatch with the architect; use E-read, separate error-policy work and owned synthetic proof |
| ACCEPT, not agreed | Kubernetes would remain an explicit exception to the metadata-token convention | Reconsider with the mayor only if the architect finds no route satisfying I1 without widening envArgvSafe; then record each consumer's behavior in this decision, merged RUNTIME-CONTRACT-025 and slice ga-61pa5gih.4's acceptance record |

ENFORCE was selected because absence currently allows kill-by-name and other
checks to proceed, while other providers seed identity metadata for immediate
read-back. The platform already treats this token as a capability distinct
from argv-safe identifiers. The direction restores the convention without
placing the private value into a new argument vector. It does not select a
new token owner, blanket error policy or unmeasured launcher mechanism.

ACCEPT is not authorized. If its sole reconsideration condition is met, the
exception must distinguish kill, dead-runtime attribution, nudge, adoption, Start-error
recovery and startup/input paths rather than calling them uniformly fenced
or unfenced. The architecture's amended row, including its Not proven clause,
is retained. No public page was found claiming this Kubernetes GetMeta
guarantee; do not invent a support claim or edit generated public references.
Any later user-facing caveat follows gascity-docs at its actual owning page.

A row-versus-pod mismatch returns to the architect to decide comparison
identity; the product direction remains ENFORCE. It does not by itself
reopen ACCEPT. No operator question or approval of a Kubernetes v2 design
is part of this decision.

## Evidence already available

The following is the architecture's source-based snapshot, not live-pod
evidence. GetMeta's session read and empty-on-exec-error behavior, the
kill-by-name verdict and adoption's SetMeta path were also read during PM
intake. The research task must resolve reachability and identity rather than
treating comments as proof.

| Consumer | Current empty-read behavior or open question |
| --- | --- |
| Kill by name | Empty is runtimeTokenAbsent and permits the kill |
| Dead-runtime attribution | Empty counts as a match; the separate dead-runtime check decides |
| Nudge liveness | Empty session ID or continuation epoch supplies no objection |
| Adoption | An empty read can mint and stamp; Kubernetes reachability and session shadowing need a trace |
| Recovery after Start error | Empty identity reads can classify the live runtime as not ours; not measured live |
| Launch/input/startup reads | Empty produces no launch/input identity; known handback implementations exclude Kubernetes, but other startup sources remain untraced |

Track these keys explicitly: GC_INSTANCE_TOKEN, GC_SESSION_ID,
GC_RUNTIME_EPOCH, GC_CONTINUATION_EPOCH and BEADS_HOLDER_TOKEN. Their
classification, writers, readers and required visibility are evidence to
collect, not permission for a general private-value read API.

## Executable work and start gates

A. Existing child ga-aqdbrcle.1 is the sole research scope. It has been
created and read back with needs-investigation for the investigator. It
traces Q2/Q3/Q5/Q6: every warm Relaunch caller; persisted row token versus
pod/global/config/session-shadow identity; a per-key consumer matrix;
adoption reachability and its argv/respawn consequences; all startup-turn
sources. Output names exact source SHA and locations, separates observed
facts from assumptions and marks each question ANSWERED or UNKNOWN.

This initial assignment is read-only and independent of slice 4b landing.
The recorded direction does not expand it. No cluster, live credential, private token,
tmux experiment or production/test-code edit is authorized by that research
assignment. Unknowns return the smallest proposed characterization to PM and
architect; closure of a research bead is not evidence that the questions
are settled. If row and pod tokens can differ, the architect decides the
comparison identity before a read-side implementation is scoped.

F1. Existing ga-7taf853r corrects the two-environment integration double,
renames its read-back test and pins today's amended contract. It remains
unclaimed because freshly fetched main lacks
internal/runtime/k8s/secretenv_integration_test.go. No builder handoff or plan
work begins before the actual file lands. Then read the merged file and row;
a fix-merge may change names or text. Do not build on provenance-only builder
or deploy branches. Its answer does not depend on ENFORCE versus ACCEPT.

B. E-read is the selected route and a future single test-first scope, not a
dispatched code task. Product concurrence is recorded. It starts only after
A settles the required identity/adoption/startup questions and key inventory, any
architecture reopen is resolved, and F1's corrected double is actually on
main. Revalidate findings against the merged 4b source. A closed bead or a
reviewed branch does not substitute for those landed/source witnesses.

The proposed architecture reads a missing named capability from tmux's
global environment over exec stdout, with no private value in argv. Preserve
other-key behavior and existing exec-failure semantics in this scope; Q1 is
separate. The eligible-key predicate comes from the architect and A's real
consumer inventory, beside the owning classification rather than a drifting
private list. No widening envArgvSafe or new general secret read-back.

The future same-ID validator -> builder scope covers the source contract's
consumer rows with match, mismatch and empty cases, plus a non-capability
global sentinel that must not fall back. Flip F1's empty-read assertion and
update RUNTIME-CONTRACT-025 together with the actual behavior change. If a
row is unreachable or needs a new test-only interface, return the concrete
gap to the architect rather than silently dropping proof. No B task is
created now merely to look ready while these facts are missing.

C. Q1 is separate consumer-policy work: distinguish unset from lookup/exec
failure only with explicit rules and tests for each affected behavior.
Prepare one bounded scope per behavior after the evidence identifies it;
do not fold a blanket error-policy change into B. Record adoption's existing
stop-on-error rule and each current consumer branch before choosing a new one.

D. Owned-cluster synthetic proof follows the approved implementation. Compare
hashes of the delivered sentinel and GetMeta before/after warm Relaunch; show
the non-capability sentinel does not read back; identify the pod image's tmux
version. Report what ran on a real pod versus the double. No live token,
operator login token or value in diagnostics, logs, errors, events or notes.
This plan performs no cluster run and makes no runtime guarantee by itself.

E. E-stamp requires a new PM and mayor review before any task is cut, even
if A proves a consumer or respawn needs the session environment. E-read
remains the selected route. The mayor notes a draft Kubernetes runtime v2
direction, still pending the operator, that would move session metadata
reads from pod exec to an in-pod agent channel. Weigh a launcher investment
against that direction at the time; this decision approves no v2 work.

Any later command-file or update-environment candidate still requires
evidence on an owned tmux socket for argv exposure, inheritance, removal
and shadowing. A launcher change requires repeating 4b's
live proof. Existing SetMeta with a private value in exec argv is not an
acceptable shortcut. Do not select or implement either candidate here.

## Scope, ownership and verification

This P2 decision/research creates no blocker on 4b, other Kubernetes P1 work
or Windows work. Preserve the current related-only links. F1 and B have
actual-main witnesses; no dependency closure or planning artifact certifies
delivery. Keep the existing tasks and one scope per bead; avoid duplicate
test and implementation children for the same work.

Future code obeys the owning session/worker/runtime boundaries, the source
reopen rules, resource ratchets and Bazel gates. No new Kubernetes export,
interface, Option or provider method only for tests. Any genuinely new
exported platform surface requires the Primitive Test and architecture
review. Do not create k8s AGENTS.md/CLAUDE.md, bypass a build-budget deferral,
weaken the private-env suite, reduce coverage/shards or comment on a
contributor's PR. New os.Setenv, exec.Command and time.Sleep sites are not
authorized; use existing pure seams and the source's declared evidence flow.

Future implementation acceptance requires zero complexity growth against
the gate's pinned base: a green base requires a green canonical merge check;
otherwise compare base/merge diagnostics with no worse row and measured
complexity-diff output with no new/regressed row or deleted function that
still exists elsewhere. Inspect the output, not just exit zero, and never
edit the complexity baseline in these scopes.

This document is PM prose only. Publish it on its own
docs/ga-aqdbrcle-k8s-fence-decision branch after bazel-sync, active staged
pre-commit, check-hooks and make check; verify exact remote SHA, tracked file
and clean scope. Append the recorded direction and work gates to the same
decision task. The research child was explicitly routed and independently verified
held by the investigator. Notify the mayor, architect and investigator of
the recorded direction and narrower E-stamp gate with verified receipts.

Keep ga-aqdbrcle open, unassigned, labeled parent-record and unrouted while
its research child and implementation prerequisites remain open. Remove
needs-pm and the route/claim stamps atomically with releasing PM's own claim;
do not close it as implemented or use a pending-decision hold for this
settled direction. Investigator reports return through notified PM mail,
not a sling of the tracking record. A's unresolved facts and F1's actual-main
gate continue to prevent code dispatch. No status or metadata may turn an
unknown identity relationship into a verified fence.
