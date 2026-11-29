# Restrict the shipped Dolt ingress policy

Work item: ga-02j7rgwp, P2, scope B of architect design ga-1s0osmz7.
Related issue: #9522. The existing bead remains the one test-first scope
through validator and builder. Preserve its full architecture description.

An operator applying the shipped Kubernetes manifests needs a bounded
Dolt ingress rule for the two supported pod sources. Account convergence
is scope A; this scope supplies the second layer's manifest and shape
tests. It neither authenticates SQL clients nor proves live isolation.

## PM disposition and source baseline

PM approves scope B as written by the architect for a manifest and tests.
Keep the existing controller pod label `app: gc-controller` (design
decision 4). The only pod source selectors are `app: gc-agent` and
`app: gc-controller`, in namespace `gc`. The legacy
`gc-beads-k8s` runner is excluded from this policy and remains unsupported
for the proposed authenticated topology; do not add a credential route
for it (design decision 3). Maintenance pods, mcp-mail and event-cleanup
receive no added rule. A newly found shipped Dolt client outside the two
source sets returns to the architect before scope expands.

This disposition authorizes implementation and review of B, not a live
cluster apply, Secret access, credential convergence, an authentication
claim or the other A-F scopes. Other product decisions remain with their
own scope intake. B has no dependency on A, C, D, S2 or slice .7 landing;
its independent shape is deliberate. Do not turn related links into
blocking edges.

Pinned PM source main: `20dfdcfb68ef307b35eebd161492edb78b453975`.
After a fresh fetch, `git grep -l -F 'kind: NetworkPolicy' origin/main --
contrib/k8s` returns no match. The Dolt StatefulSet pod template has
`app: dolt`, the Service/container expose TCP 3307, `buildPod` supplies
`app: gc-agent`, and the controller script's pod template supplies
`app: "gc-controller"`. The mcp-mail pod template has `app: mcp-mail`.
Object metadata's `app.kubernetes.io/part-of: gas-city` is not a pod label
and cannot substitute for these sources or target.

Before execution and handoff, fetch and inspect current main again. If
another policy now selects Dolt, stop and report to PM. A policy selecting
other pods does not block B; mirror its layout without editing it. Read
the latest pod labels and helper shape rather than relying on old line
numbers. A later label change is an architecture reopen.

## Build:

Add one separate manifest under `contrib/k8s/`, proposed path
`contrib/k8s/dolt-networkpolicy.yaml`, and one in-package test file under
`internal/runtime/k8s/`. The validator chooses final test names and
records them. Do not edit or rename existing manifests or the controller
script/test. `BUILD.bazel` changes are mechanical synchronization only.

The manifest has one `networking.k8s.io/v1` NetworkPolicy in namespace
`gc`, targeting pod label `app: dolt`. It declares Ingress only, one
ingress rule, only TCP 3307, and exactly two nonempty podSelector peers:
`app: gc-agent` and `app: gc-controller`. No namespaceSelector,
ipBlock, additional source, namespace-wide rule or egress policy.

Tests read and decode shipped files and construct the agent pod through
the existing package entry point/fake operations. Use no shell or live
Kubernetes API. If slice .7's shipped-manifest helpers landed, reuse them;
otherwise choose distinct helper names so its readShippedK8sFile,
decodeShippedK8sFile, shippedContainer, readShippedK8sApplyPath and
decodeShippedObject can land without duplicate definitions. The Bazel
target already carries `//contrib:all_files`; verify the new manifest
and tests are included after synchronization.

## Acceptance criteria

1. The new file decodes to exactly one object, a NetworkPolicy with
   apiVersion `networking.k8s.io/v1` and namespace `gc`, equal to the
   decoded Dolt StatefulSet and Service namespaces. Missing files,
   malformed YAML, extra objects and failed fixture reads fail the
   tests; no skips or vacuous success.
2. The destination podSelector is exactly matchLabels `app: dolt`.
   Verify it selects the decoded Dolt StatefulSet pod template and
   selects neither an agent pod built through the package entry point
   nor the decoded mcp-mail template. Object metadata labels cannot
   accidentally supply a target or source label.
3. policyTypes is exactly Ingress; there is exactly one ingress rule.
   That rule allows exactly TCP 3307, matching the declared Dolt
   container port and Service port. It adds no egress restriction or
   alternate port/protocol. Do not add node addresses or guessed
   port-forward exceptions.
4. The from list contains exactly two entries, each only a nonempty
   podSelector: matchLabels `app: gc-agent` and
   `app: gc-controller`. Assert no namespaceSelector, ipBlock,
   match-all selector or empty/missing from. The two entries form
   alternate allowed pod sources, not a combined selector.
5. An agent pod built with existing `buildPod` and fake operations
   matches exactly one source entry. Verify the controller label from
   the existing deploy helper if it exposes labels by execution time;
   otherwise pin the `app: "gc-controller"` literal in the script's
   pod template as the architect specifies. Do not execute a new shell
   harness or change `controller_script_test.go`. Source fixtures with
   the actual mcp-mail labels, legacy-runner labels and neither allowed
   label match no entry. This is label/manifest evidence, not proof of
   a client's identity or runtime reachability.
6. Test-first RED: new named tests fail because the policy file is
   absent on the pinned source. Compile-only scaffolding is permitted;
   preserve actual assertion failure output and normal hooks. GREEN:
   add the manifest and run the same tests successfully. Capture exact
   test owner/subcase names and final SHA. Validator hands this same
   bead to builder with its test branch/commit and Build scope; do not
   create a second implementation bead.
7. Controlled temporary mutations must fail the relevant named tests:
   empty/remove from; add namespaceSelector: {} to a peer; change the
   port; add an Egress type; rename the agent source label; target
   `app: mcp-mail`. Keep mutation diffs/logs and named failures,
   restore every mutation and capture final GREEN. Commit none of
   these mutations and weaken no assertions to admit the manifest.
8. Use Bazel only. Verify the source/test/data listings; run
   `make bazel-sync` after adding the files or changing imports and
   commit its output. Run focused `//internal/runtime/k8s:k8s_test`
   with the final exact test filter,
   `--test_env=GO_TEST_WRAP_TESTV=1` and `--test_output=all`;
   inspect actual named PASS/FAIL lines rather than zero exit alone.
   These file/label tests run in the default tier. Include the full
   package/default-config nogo build and `make check`, active
   `make check-hooks`, staged pre-commit and normal pre-push gates.
   If .7 has landed, run its unchanged directory-wide install-order
   test too; do not edit it to exempt this file.
9. No production export, interface, Option, provider method or Go
   behavior change. Add no os.Setenv, exec.Command or time.Sleep
   sites, listeners, cluster calls or process resources. Reuse
   existing fake operations and file readers. No live Secret or
   credential read, cluster apply, altered resource ceiling or
   baseline. Do not create k8s AGENTS.md/CLAUDE.md, touch envArgvSafe,
   edit another policy, alter S2 or contributor PR #7568, or change
   the mcp-mail policy proposal #475.
10. Complexity has zero growth against the gate's pinned base. If the
    base's check passes, the canonical merge's check must pass.
    Otherwise capture base/merge check output with no worse merge row
    and measured
    `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` output
    with no new, regressed or deleted-still-existing function lines.
    Judge measured output, not exit zero alone; outside a gate use
    the merge base with the target. Never edit
    `engdocs/complexity-baseline.json`.
11. The PR says `Refs #9522`, never `Closes #9522`, cites design
    ga-1s0osmz7, lists exact Bazel proof and says no cluster or credential
    was touched. It states that shape tests do not establish isolation:
    enforcement depends on the CNI, labels are selectable by pod
    creators, other policies combine additively, and node/local traffic
    has Kubernetes-defined exceptions. Do not call Dolt hardened or
    isolated, or promise containment of the controller, which can
    create/exec pods. Under an enforcing CNI this rule narrows ordinary
    pod sources, including excluding legacy/maintenance pods without
    the labels; scope F must prove actual network behavior, probes
    and port-forward on an owned cluster.
12. Retain the original architecture description, related-only links
    and exact Build/criteria in notes as well as acceptance_criteria.
    Reopen to the architect for a newly found excluded shipped client,
    a changed controller label, a required production test interface,
    an incompatible #475 layout, or scope F evidence requiring a rule
    change. Another policy selecting Dolt returns to PM before work
    proceeds. Do not silently broaden peers or add dependencies on
    credential scopes.

## Meaning and limits of the evidence

The [Kubernetes NetworkPolicy reference](https://kubernetes.io/docs/concepts/services-networking/network-policies/)
documents the semantics used here: pod-only peers select within the policy's
namespace; enforcement requires a supporting network plugin; allow rules
combine across policies; node/local traffic has exceptions. Those documented
semantics are not results from this deployment. Scope F's enforcing-CNI
canary and remaining checks retain ownership of runtime claims.

PM supplies this work package without changing a manifest, test, cluster or
credential. Plan validation is separate from the future RED/GREEN,
mutation and cluster evidence. Publication and target-query receipts are
appended to ga-02j7rgwp only after verification.
