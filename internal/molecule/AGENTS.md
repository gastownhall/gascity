# internal/molecule — change guide

`internal/molecule` materializes formulas as beads: `Instantiate` pours a
compiled recipe, `Attach` grafts a retry/Ralph attempt sub-DAG onto a control
bead, and `InstantiateFragment` expands a fan-out fragment under an existing
workflow root. Every bead any of them creates is claimable work.

## Claimant exclusions survive graph materialization

`gc.exclude_claimants` (see `internal/beadmeta`) names, comma-separated, the
identities that must not claim a bead. The restriction is only as good as its
propagation, so exclusions only grow as work materializes — union, never
intersect, never overwrite:

- Every bead created under a workflow root carries at least the root's set:
  `Instantiate` unions the root's effective set (the formula-authored value
  plus `Options.RootMetadata`) onto every recipe step, on both the per-bead and
  graph-apply paths; `Attach` unions the attach bead's own set onto every
  attempt bead; `InstantiateFragment` unions the `FragmentOptions.RootID`
  bead's set onto every fragment bead.
- Sling stamps the union of its input — the input convoy bead's own value and
  every tracked member's, plus whatever the recipe root already carries — on
  the workflow root before any bead is created. A step-authored exclusion
  stays scoped to its step (a compiled graph.v2 root is synthesized, so
  authored values land on child steps, never the root). A tracked member
  whose stored exclusion cannot be decoded fails the sling; a dangling member
  contributes nothing.
- Store read edges reject a non-string value for the key
  (`beads.ErrMetadataParse`): Get refuses the bead, list reads skip it.

A new materialization entry point must call `inheritExcludedClaimants` (or
stamp the union in the same create call) so the invariant holds for the beads
it creates.
