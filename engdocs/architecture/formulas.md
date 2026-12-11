---
title: "Formulas & Molecules"
---


> Last verified against code: 2026-03-17

## Summary

Formula files are reusable workflow definitions stored as
`*.formula.toml`. Gas City resolves those files through ordered formula
layers, stages the active winners into `.beads/formulas/`, and asks the
configured beads backend to instantiate molecules from them.

Current merge-wave status:

- The in-flight Pack/City v2 merge still uses `*.formula.toml` and
  `orders/*.order.toml`.
- We decided to remove the `.formula.` / `.order.` infix after the
  merge, not during it.
- That follow-up is tracked in
  [gastownhall/gascity#586](https://github.com/gastownhall/gascity/issues/586).

The important current-state boundary is this:

- Gas City owns formula discovery and layer resolution.
- The beads backend owns formula materialization.
- `bd` is the full-featured backend for real formula execution today.

## Key Concepts

- **Formula file**: A `*.formula.toml` file selected through formula
  layers. This is the current on-disk naming; simplification is tracked
  separately in `#586`.
- **Formula layers**: Ordered directories computed from packs, city config,
  and rig config. Higher-priority layers shadow lower-priority files by name.
- **Molecule**: A runtime instance created from a formula.
- **Wisp**: An ephemeral molecule created for dispatch or order
  execution.
- **Attached molecule**: A formula instantiated onto an existing bead via
  `Store.MolCookOn`.
- **Convergence formula subset**: The subset of formula metadata used by the
  convergence subsystem, validated in
  [`internal/convergence/formula.go`](https://github.com/gastownhall/gascity/blob/main/internal/convergence/formula.go).

## Architecture

```
formula layers
  from config + packs
        |
        v
ResolveFormulas()
cmd/gc/formula_resolve.go
        |
        v
.beads/formulas/*.formula.toml
        |
        v
Store.MolCook / Store.MolCookOn
        |
        +--> BdStore     -> bd mol wisp / bd mol bond
        +--> exec.Store  -> script mol-cook / mol-cook-on
        \--> Mem/File    -> simplified molecule root for tests/tutorials
```

### Review Quorum Formula

`internal/bootstrap/packs/core/formulas/mol-review-quorum.toml` declares
`formula_compiler = ">=2.0.0"` and dispatches two independent read-only
review lanes. Instantiate it with full commit IDs in `base_ref` and
`head_ref` and the complete changed path set as a JSON array in
`review_paths`. The lane variables configure each ID, provider family,
model, and dispatch target. Select targets with read-only repository access.

Each lane has a three-attempt retry budget for transient execution failures.
Soft failure at retry exhaustion lets synthesis run and record incomplete
coverage. The lane publishes the reviewed scope, identity, verdict, findings,
evidence, usage, and read-only report in `gc.output_json` on its attempt.

The controller uses `reviewquorum.FinalizeReview` to validate both outputs
and publish the durable `review-quorum.summary.v1` result on the synthesis
step. The result retains verified findings with lane provenance. Incomplete
coverage blocks the workflow. Human approval remains a separate gate.
The summary `findings_count` is deduplicated, top-level `mutations_delta` is
reserved for synthesis-created changes, and reviewer mutation deltas stay under
the corresponding lane. Go finalizer lane failures use
`lane=<lane_id> reason=<stable_reason>` entries joined by `; `; unknown lane
verdict values are hard contract failures.

Read-only enforcement is defined as a mutation baseline delta. A reviewer must
record the workspace state before review with `git status --porcelain=v1 -z`
and compare after review against that baseline; pre-existing tracked changes and
untracked files do not count as reviewer-created mutations.

### Resolution

`ComputeFormulaLayers()` in `internal/config/pack.go` computes the ordered
layer set for the city and each rig. `ResolveFormulas()` in
[`cmd/gc/formula_resolve.go`](https://github.com/gastownhall/gascity/blob/main/cmd/gc/formula_resolve.go) then:

1. Scans each layer for `*.formula.toml`
2. Keeps the highest-priority winner for each filename
3. Symlinks winners into `<target>/.beads/formulas/`
4. Removes stale formula symlinks without touching real files

This keeps the active formula set visible to backend tools such as `bd`.

### Instantiation

The store interface is the runtime seam:

- `Store.MolCook(formula, title, vars)` creates a new molecule or wisp
- `Store.MolCookOn(formula, beadID, title, vars)` attaches a molecule to an
  existing bead

Current implementations behave as follows:

- **`BdStore`** in [`internal/beads/bdstore.go`](https://github.com/gastownhall/gascity/blob/main/internal/beads/bdstore.go)
  delegates to `bd mol wisp` and `bd mol bond`, then parses the returned root
  bead ID.
- **`exec.Store`** in [`internal/beads/exec/exec.go`](https://github.com/gastownhall/gascity/blob/main/internal/beads/exec/exec.go)
  forwards `mol-cook` and `mol-cook-on` to a user script.
- **`MemStore`** and **`FileStore`** create a simplified molecule root bead.
  They are suitable for tests and tutorials, not full formula execution.

### Dispatch and Orders

Formulas are consumed in two main places:

- [`cmd/gc/cmd_sling.go`](https://github.com/gastownhall/gascity/blob/main/cmd/gc/cmd_sling.go) creates wisps during
  `gc sling --formula` and attached molecules via `--on`.
- [`cmd/gc/order_dispatch.go`](https://github.com/gastownhall/gascity/blob/main/cmd/gc/order_dispatch.go) creates wisps
  when formula-backed orders fire. In the current merge wave, orders are
  discovered from `orders/*.order.toml`; removal of the `.order.`
  infix is deferred to `#586`.

### Garbage Collection

Closed wisps are purged by the controller's wisp GC in
[`cmd/gc/wisp_gc.go`](https://github.com/gastownhall/gascity/blob/main/cmd/gc/wisp_gc.go). The interval and TTL come from
`[daemon].wisp_gc_interval` and `[daemon].wisp_ttl`.

## Invariants

- Formula resolution is last-wins by filename across ordered layers.
- `ResolveFormulas()` only mutates symlinks under `.beads/formulas/`; it never
  overwrites real files.
- Molecule creation always goes through the configured `beads.Store`.
- Full multi-step formula execution is backend-dependent today; `BdStore` is
  the production path.
- Wisp garbage collection only targets closed molecules past the configured
  TTL.

## Interactions

| Depends on | How |
|---|---|
| `internal/config` | Computes formula layers from city, packs, and rigs |
| `internal/beads` | Instantiates formulas via `MolCook` and `MolCookOn` |
| `internal/convergence` | Validates convergence-specific formula metadata |

| Depended on by | How |
|---|---|
| `cmd/gc/cmd_sling.go` | Creates wisps and attached molecules from formulas |
| `cmd/gc/order_dispatch.go` | Fires formula-backed orders |
| `cmd/gc/wisp_gc.go` | Purges expired closed molecules |
| Contributor docs | Reference formula layout and resolution behavior |

## Code Map

| Path | Responsibility |
|---|---|
| `cmd/gc/formula_resolve.go` | Layer winner selection and symlink staging |
| `cmd/gc/cmd_sling.go` | Formula-backed sling and attached-molecule flows |
| `cmd/gc/order_dispatch.go` | Formula-backed order dispatch |
| `cmd/gc/wisp_gc.go` | TTL-based cleanup for closed molecules |
| `internal/config/config.go` | `FormulaLayers` data shape |
| `internal/config/pack.go` | `ComputeFormulaLayers()` |
| `internal/beads/beads.go` | `MolCook` / `MolCookOn` store interface |
| `internal/beads/bdstore.go` | Production formula instantiation via `bd` |
| `internal/beads/exec/exec.go` | Script-backed formula instantiation |
| `internal/beads/memstore.go` | Simplified in-memory molecule creation |
| `internal/beads/filestore.go` | Persistent wrapper over `MemStore` |
| `internal/convergence/formula.go` | Convergence-specific formula validation |
| `internal/bootstrap/packs/core/formulas/mol-review-quorum.toml` | Core one-pass review quorum formula |

## Configuration

Formula layers are assembled from:

- city packs
- `[formulas].dir` in `city.toml`
- rig packs
- `[[rigs]].formulas_dir`

Rig-scoped formula var defaults live on the rig entry itself:

```toml
[[rigs]]
name = "mo"
path = "/home/me/projects/mo"

[rigs.formula_vars]
test_command = "make test-fast"
lint_command = "golangci-lint run"
```

When a formula runs with an agent bound to a rig (via `dir = "mo"` or an
absolute filesystem path), `BuildSlingFormulaVars` folds these entries into
the final var map. Precedence (highest wins):

1. Explicit `--var key=value` on the CLI
2. `rigs.<name>.formula_vars[key]`
3. Routing-injected defaults (`issue`, `rig_name`, `base_branch`, `target_branch`, ...)
4. Formula-declared `[vars.<name>].default`

Formula orders take the same route: `orderFormulaVars`
(`cmd/gc/order_dispatch.go`) merges the order's dispatch args, the
`formula_vars` of the order's rig, and `rig_name` / `binding_name` /
`binding_prefix` with the same precedence, both on the controller path
(`dispatchWisp`) and in `gc order run`. The binding is the declaring
pack's, set only when that pack has exactly one import binding.

`gc formula show --rig <name>` surfaces active rig defaults as
`(rig default="...")` next to the var description so operators can verify
what will actually substitute before dispatch.

Wisp cleanup is configured in `city.toml`:

```toml
[daemon]
wisp_gc_interval = "5m"
wisp_ttl = "24h"
```

See [the formula specs](../../docs/reference/specs/formula-spec-v2.md) for the file format itself.

## Testing

- `cmd/gc/formula_resolve_test.go` verifies winner selection, stale cleanup,
  and real-file preservation
- `internal/beads/bdstore_test.go` verifies `bd mol wisp` / `bd mol bond`
  wiring and root ID parsing
- `internal/beads/memstore_test.go` and `internal/beads/filestore_test.go`
  verify simplified molecule creation for test-oriented stores
- `cmd/gc/order_dispatch_test.go` and `cmd/gc/cmd_sling_test.go` cover the
  higher-level formula dispatch paths

## Known Limitations

- Gas City does not currently own a general in-process formula parser for the
  main runtime path.
- Step-bead materialization is backend-dependent; production behavior comes
  from `bd`.
- Tutorial and in-memory stores intentionally implement a smaller molecule
  model than the production backend.

## See Also

- [the formula specs](../../docs/reference/specs/formula-spec-v2.md) for the file layout
- [Dispatch](dispatch.md) for sling-based formula routing
- [Orders](orders.md) for formula-backed scheduled work
- [Bead Store](beads.md) for the `MolCook` interface boundary
