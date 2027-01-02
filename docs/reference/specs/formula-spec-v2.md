---
title: Gas City Formula Specification — v2
description: Authoritative specification for the formulas v2 contract.
---

| Field | Value |
|---|---|
| Status | Authoritative specification |
| Last verified | 2026-06-12 |
| Contract | `formula_compiler >=2.0.0` (deprecated alias: `contract = "graph.v2"`) |
| Primary implementation | `internal/formula`, `internal/graphv2`, `internal/dispatch`, `internal/molecule` |
| Concept model | [How Gas City Works](/getting-started/how-gas-city-works) — where a formula (the HOW) sits among the six primitives |
| User-facing guide | [Understanding Formulas](/guides/understanding-formulas) |
| Tutorial | [Formulas tutorial](/tutorials/05-formulas) |

This document specifies the **formulas v2** contract: the file format a
formula author writes, how the v2 compiler turns it into a graph of beads,
and what the orchestrator's control dispatcher does with the compiled graph at
runtime. It is self-contained: the authoring surface shared with v1 is
specified here in full, and graph-only constructs state their declaration
requirement where they appear.

v1 and v2 are peer contracts; both are supported. The v1 contract is
specified separately in the
[Formula Specification — v1](/reference/specs/formula-spec-v1). v2 is not a strict
superset of v1 — section 5 specifies the differences that keep v1 the
contract `gc converge` accepts today, and the tracked container-dependency
gap ([#3451](https://github.com/gastownhall/gascity/issues/3451)).

The key words "must", "must not", "required", "shall", "shall not",
"should", "should not", and "may" are to be interpreted as normative
requirements unless the paragraph is explicitly marked as non-normative.

## 0. Concept And Data Model

### 0.1. Concept

A formula is a TOML file specifying *how* work should be carried out — its
steps, their ordering and dependencies, and the control flow around them. A
formula is not the work itself (a bead is a unit of work) nor a grouping of
work (a convoy is a graph of related work); it is the reusable method that
*produces* work when applied. The method is defined independently of how its
work is stored; the data model below is the *current implementation* of that
storage, not part of the definition of a formula.

### 0.2. Data Model

Compilation produces a **recipe**: a flattened, validated list of steps and
dependency edges. Instantiation (`gc formula cook`, `gc sling --formula`, or
the Go API `molecule.Cook` / `molecule.CookOn` / `molecule.Attach` in
`internal/molecule`) materializes the recipe into the bead store.

Under the v2 contract the materialized shape is a **workflow**:

```text
formula (TOML)
  → compiled recipe (flat, topologically ordered)
    → workflow root bead          (type "task", gc.kind = "workflow")
    + step beads                  (independently routable work, blocking deps only)
    + control beads               (orchestrator-owned: check, retry, fanout,
                                   drain, scope-check, workflow-finalize)
```

Execution responsibility is split by bead kind:

- **The orchestrator executes every control bead.** The control dispatcher in
  `internal/dispatch` evaluates check and retry budgets, expands fan-outs,
  scatters drains, enforces scope failure policy, and finalizes the
  workflow. No agent participates in control execution.
- **Agents execute only plain work beads.** Step beads are
  independently Ready-visible and routable, so different steps of one
  workflow may be worked by different agents, pools, or providers.

The execution model is the structural difference from v1:

| | v1 | Formulas v2 |
|---|---|---|
| Compiled shape | Parent-child molecule tree under a `molecule` container root | Flat graph: `task` root plus step beads linked only by blocking dependency edges |
| Runtime engine | None. Conditions and loops resolve at cook time; afterwards the molecule is inert data | The orchestrator's control dispatcher executes every control bead — check and retry evaluation, fan-out, drain, scope checks, workflow-finalize |
| Who advances work | Agents working hooked beads, inside their own sessions | The orchestrator drives orchestration outside any agent session; agents only run plain work beads |
| Agent fan-out | The molecule is typically worked by the one agent it is slung to; spreading steps across agents is manual routing | Step beads are independently routable; per-step routing intent resolves at dispatch, and `drain` / `on_complete` fan out across agents or pools at runtime |
| Root visibility | The container root is the molecule's handle | The root blocks on `workflow-finalize` and only becomes Ready when the workflow completes (section 2) |

A minimal v2 formula:

```toml
formula = "pancakes"
description = "Make pancakes from scratch"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "dry"
title = "Mix dry ingredients"
description = "Combine flour, sugar, baking powder, salt in a large bowl."

[[steps]]
id = "wet"
title = "Mix wet ingredients"
description = "Whisk eggs, milk, and melted butter together."

[[steps]]
id = "combine"
title = "Combine wet and dry"
description = "Fold wet ingredients into dry. Do not overmix."
needs = ["dry", "wet"]

[[steps]]
id = "cook"
title = "Cook the pancakes"
description = "Heat griddle to 375F. Pour 1/4 cup batter per pancake."
needs = ["combine"]

[[steps]]
id = "serve"
title = "Serve"
description = "Stack pancakes on a plate with butter and syrup."
needs = ["cook"]
```

## 1. File Format

This section specifies the full authoring surface. Every construct here is
accepted under the v2 contract. Constructs marked **graph-only** (`check`,
`retry`, `drain`, `on_complete`, `timeout`, and reserved `gc.*`
step metadata) additionally require the explicit contract declaration of
section 5 — they are rejected without it.

### 1.1. File Naming And Layers

Formula files live in `formulas/` directories:

| Filename | Status |
|---|---|
| `formulas/<name>.toml` | Canonical |
| `formulas/<name>.formula.toml` | Accepted deprecated spelling; the `.formula` infix is not part of the formula name |
| `formulas/<name>.formula.json` | Loader-only deprecated fallback; excluded from symlink staging |

Formula directories are collected into layers, ordered lowest to highest
priority:

| Layer | Directory |
|---|---|
| 1 | `formulas/` directories from city packs (imported packs) |
| 2 | The city's own `formulas/` directory |
| 3 | `formulas/` directories from rig packs |
| 4 | The rig's `formulas_dir` (rig-local override declared on `[[rigs]]`; relative paths resolve against the city directory) |

Resolution must be last-wins across layers: the highest-priority layer
containing a formula name wins. Within a single layer, `<name>.toml` beats
`<name>.formula.toml`, which beats `<name>.formula.json`.

At city start, init, rig add, and supervisor start, the resolver symlinks
each winning file into `<scope>/.beads/formulas/` under both `<name>.toml`
and the deprecated `<name>.formula.toml` alias. Real (non-symlink) files
already present in `.beads/formulas/` are never overwritten.

City-level `[formulas].dir` is not valid configuration. Authoring it is a
hard config error:

```text
[formulas].dir is no longer supported; use the well-known formulas/ directory
```

and the `gc doctor` check `v2-formulas-dir` reports any remaining
declaration as an error.

> **Compatibility:** Builds predating the shared last-wins resolver
> (issue #2027, fixed by #2028) resolved `gc formula show`/`cook`/`sling`
> first-wins, letting imported pack formulas shadow same-name city
> overrides. If an override does not take effect, inspect
> `gc formula show <name>` against the layer you expect to win.

### 1.2. Top-Level Keys

| Key | Type | Purpose |
|---|---|---|
| `formula` | string | Required. Unique formula name used by `gc formula cook`, `gc sling --formula`, and `molecule.Cook`/`CookOn` |
| `description` | string | Human-readable description; supports `{{var}}` substitution |
| `requires` | table | Host capability requirements. `formula_compiler` (a semver comparator) is the only axis; unknown axes fail with `formula.requirement_unknown` (section 5) |
| `contract` | string | Deprecated v2 opt-in. Only valid value: `"graph.v2"`; anything else fails validation. Prefer `[requires]` (section 5) |
| `extends` | []string | Parent formulas to compose from (section 1.7) |
| `vars` | table | Template variable declarations (section 1.4) |
| `steps` | []table | Work items to create (section 1.3) |
| `scope` | []table | Scope membership declared by step id, resolved after `extends` (section 3.5) |
| `type` | string | `workflow` (default), `expansion`, or `aspect` |
| `phase` | string | Legacy v1 materialization mechanics, not a v2 authoring choice: `"liquid"` (pour) or `"vapor"`. `phase = "vapor"` without `pour` compiles a root-only recipe — steps are not materialized as beads. This selects how v1 stores a run's work (see the section 0.1 hedge: the storage shape is implementation, not part of the definition of a formula); it is accepted for compatibility and must not be used to design new formulas |
| `pour` | bool | Materialize each step as a bead row (checkpoint recovery). Default `false`. Monotonic through `extends`: any ancestor's `pour = true` sticks |
| `catalog` | table | `{name, description}` opting the formula into workflow-catalog discovery (`gc formula catalog`) |
| `template` | []table | Expansion template steps for `type = "expansion"` formulas (`{target}` / `{target.description}` placeholders) |
| `compose` | table | Advanced composition rules: `bond_points`, `hooks`, `expand`, `map`, `branch`, `gate`, `aspects` (section 1.7) |
| `advice` | []table | Advanced before/after/around step transformations applied during cooking |
| `pointcuts` | []table | Advanced target patterns for `type = "aspect"` formulas |

Unknown top-level keys are silently ignored, with one exception: unknown
keys inside `[requires]` are hard errors (section 5).

### 1.3. Steps

Each `[[steps]]` entry becomes one bead in the instantiated recipe. Rows
marked graph-only require the explicit v2 declaration (section 5); a
formula that uses them without it must fail to compile.

| Key | Type | Declaration | Purpose |
|---|---|---|---|
| `id` | string | — | Required. Unique across the whole formula, including `children` |
| `title` | string | — | Required unless `expand` is set; supports `{{var}}` substitution |
| `description` | string | — | Step instructions shown to the agent; supports `{{var}}` |
| `description_file` | string | — | Path to a file whose contents replace `description` (section 1.8) |
| `notes` | string | — | Additional notes; supports `{{var}}` |
| `type` | string | — | Issue type: `task`, `bug`, `feature`, `epic`, `chore` (conventional vocabulary; not validated) |
| `priority` | int | — | 0–4; out-of-range values are rejected |
| `tags` | []string | — | Labels applied to the created bead. The TOML key is `tags`; deprecated JSON formulas spell it `labels` — a TOML `labels` key is silently ignored |
| `metadata` | table | — | String key/value pairs copied to the cooked bead. `gc.*` keys are reserved for the runtime; several force the v2 declaration (section 2) |
| `depends_on` | []string | — | Step IDs this step blocks on; must reference known IDs |
| `needs` | []string | — | Simpler alias for `depends_on`; both are real and merged during cooking |
| `condition` | string | — | Compile-time include/exclude (section 1.5) |
| `children` | []step | — | Nested sub-steps; IDs share the formula-wide namespace |
| `assignee` | string | — | Default assignee; supports `{{var}}` |
| `expand` | string | — | Inline an expansion formula here (the step is replaced by its template steps) |
| `expand_vars` | table | — | Variable overrides for the inline expansion |
| `loop` | table | — | Iteration container (section 1.6) |
| `waits_for` | string | — | Fanout gate: `all-children`, `any-children`, or `children-of(step-id)`; the referenced step must exist (sections 2 and 4) |
| `gate` | table | — | Async wait condition `{type, id, timeout}` (sections 2 and 4) |
| `check` | table | graph-only | Inline run/check verification loop (section 3.1) |
| `retry` | table | graph-only | Transient retry loop (section 3.2) |
| `drain` | table | graph-only | Scatter the input convoy into unit convoys (section 3.3) |
| `on_complete` | table | graph-only | Runtime fan-out over step output (section 3.4) |
| `tally` | table | graph-only | Removed from the SDK; authored formulas must not use it (section 3.4) |
| `timeout` | duration string | graph-only | Max duration for this step's `check` script; requires `check`; `check.check.timeout` takes precedence |

<Note>
Unknown step keys are silently ignored. A typo like `dependson` produces no
diagnostic — the dependency simply vanishes.
</Note>

### 1.4. Variables

Declare variables in a top-level `[vars]` table. Two forms exist: a string
shorthand that sets only the default, and a table form with validation.

```toml
formula = "deploy"
description = "Deploy {{env}} from {{branch}}"

[requires]
formula_compiler = ">=2.0.0"

[vars]
branch = "main"

[vars.env]
description = "Deployment environment"
required = true
enum = ["dev", "staging", "prod"]

[[steps]]
id = "deploy"
title = "Deploy {{env}}"
```

Table-form fields:

| Field | Type | Purpose |
|---|---|---|
| `description` | string | What the variable is for; shown by `gc formula show` |
| `default` | string | Value used when none is provided. An explicit empty string is a valid default. A default may reference other variables with `{{name}}`: values supplied for the invocation (explicit `--var`, rig `formula_vars`, the routing variables `gc sling` and formula orders inject, and `{{convoy_id}}`) or other defaults. Supplied values are used verbatim and never re-expanded |
| `required` | bool | The variable must be provided at instantiation. Declaring `required = true` together with a `default` fails validation: `vars.<name>: cannot have both required:true and default` |
| `enum` | []string | Allowed values; enforced at instantiation |
| `pattern` | string | Regex the value must match; enforced at instantiation |
| `type` | string | Parsed but not enforced (section 4) |

`{{key}}` placeholders substitute into descriptions, titles, notes,
assignee, and metadata values. Values are supplied as `key=value` pairs at
instantiation:

```bash
gc sling worker deploy --formula --var env=prod
```

**Reserved names.** A v2 formula must not declare vars named `convoy_id` or
`bead_id` — validation fails with
`vars.<name>: formulas v2 reserved variable cannot be declared` — and
callers must not supply them
(`formulas v2 reserved variable "<name>" cannot be supplied by the caller`).
`issue` is tolerated as a deprecated compat alias:

- `{{convoy_id}}` — the input convoy of a targeted invocation. References
  must be spelled exactly `{{convoy_id}}` (any other spelling fails with
  `convoy_id requires a targeted formulas v2 invocation`), and any
  reference forces a targeted invocation (`gc sling --on <formula>` or
  `gc formula cook --attach`); an untargeted invocation fails with
  `v2 formula "<name>" requires a target convoy`. Enforcement happens at
  invocation time (section 3).
- `{{bead_id}}` — forbidden: `bead_id is not available in v2 formulas; use
  convoy_id`.
- `{{issue}}` — deprecated one-release compat alias resolving to the single
  tracked member of the input convoy; cook and sling print warnings:
  `deprecated in formulas v2 and removed next release; migrate to the
  convoy_id work-bead derivation (gastownhall/gascity#2941)`.

### 1.5. Conditions

A step `condition` is a compile-time include/exclude filter evaluated
during compilation, before any beads exist. The grammar is:

| Form | Meaning |
|---|---|
| `{{var}}` | Include when the value is truthy |
| `!{{var}}` | Include when the value is falsy |
| `{{var}} == value` | Include on equality (quotes around `value` are stripped) |
| `{{var}} != value` | Include on inequality |

Falsy values are: empty string, `false`, `0`, `no`, `off`. Everything else
is truthy. Excluded steps are removed from the recipe along with their
dependency edges.

This grammar applies only to step `condition`. Loop `until` conditions use
the runtime condition evaluator's grammar instead (section 1.6).

### 1.6. Loops

A step with a `[steps.loop]` table becomes an iteration container that
expands its `body` steps. Exactly one of `count`, `until`, or `range` is
required, and `body` must be non-empty.

| Mode | Keys | Expansion |
|---|---|---|
| `count` | `count = N` | Compile time: the body is expanded N times, with iteration N+1 chained after iteration N |
| `range` | `range = "start..end"`, optional `var` | Compile time: bounds support integers, `+ - * / ^`, parentheses, and `{var}` substitution; `var` exposes the iteration value as `{var}` in body steps |
| `until` | `until = "<condition>"`, `max = N` (required) | Compile time: one iteration is expanded and its first body step is labeled with the condition and `max` budget for runtime re-execution — which no current runtime performs (section 4) |

A range loop (the same shape works with `count`):

```toml
formula = "hanoi"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "moves"
title = "Tower moves"

[steps.loop]
range = "1..3"
var = "move_num"

[[steps.loop.body]]
id = "move"
title = "Move {move_num}"
```

`gc formula show hanoi` renders the chained iterations (the
`workflow-finalize` step comes from the v2 contract — section 2):

```text
Formula: hanoi

Steps (4):
  ├── hanoi.moves.iter1.move: Move 1
  ├── hanoi.moves.iter2.move: Move 2 [needs: hanoi.moves.iter1.move]
  ├── hanoi.moves.iter3.move: Move 3 [needs: hanoi.moves.iter2.move]
  └── hanoi.workflow-finalize: Finalize workflow [needs: hanoi.moves.iter3.move]
```

An until loop expands a single iteration and records the condition and
`max` budget as a `loop:` label on the first body step:

```toml
formula = "poll-until"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "poll"
title = "Poll for completion"

[steps.loop]
until = "probe.status == 'complete'"
max = 5

[[steps.loop.body]]
id = "probe"
title = "Probe the endpoint"
```

```text
Formula: poll-until

Steps (2):
  ├── poll-until.poll.iter1.probe: Probe the endpoint
  └── poll-until.workflow-finalize: Finalize workflow [needs: poll-until.poll.iter1.probe]
```

<Warning>
Two caveats. First, the re-run never happens in the current release: the
`until` label is written but nothing consumes it, so an `until` loop runs
exactly one iteration (section 4). Prefer `check` (section 3.1) for
orchestrator-driven re-execution. Second, `until` does not use the
`{{var}} == value` step-condition syntax: `until = "{{ready}} == yes"`
fails with `unrecognized condition format`. The grammar is the runtime
condition evaluator's: `probe.status == 'complete'`,
`step.output.field == value`, `children(x).all(status == 'complete')`,
`steps.complete >= 3`.
</Warning>

### 1.7. Composition And Inheritance

`extends` composes a child formula from one or more parents:

- Child steps replace parent steps with the same ID whole-step (no
  field-level merge), preserving the parent's position; new child steps
  append.
- Parent vars are inherited; child declarations override.
- `phase` is taken from the child, else the first parent that declares one.
- `pour` is monotonic: any ancestor's `pour = true` sticks; a child cannot
  opt out.
- `contract` and `requires` come from the child, else the first parent —
  and requirement constraints from *every* parent are still collected and
  validated as a set (section 5).
- Circular `extends` chains must fail
  (`circular extends detected: a -> b -> a`).

Expansion formulas (`type = "expansion"`) declare `template` steps with
`{target}` / `{target.description}` placeholders; a step's `expand` key
inlines an expansion formula in place of the step, with `expand_vars`
overriding variables for that expansion.

<Warning>
The formula resolved through `extends` drops `advice` and `pointcuts`
entirely — including the child's own. And when both parent and child
declare `compose` rules, the merge keeps only `bond_points`, `hooks`,
`expand`, and `map`; `branch`, `gate`, and `aspects` rules from both sides
are dropped. Do not rely on full inheritance of composition rules.
</Warning>

### 1.8. Description Files

Use `description_file` when a step's instructions should live in a separate
Markdown file instead of inline TOML. Non-asset paths resolve relative to
the formula file.

Paths using `../assets/...` resolve through the same low-to-high formula
layer order as the formula itself (section 1.1). A bundled formula can
reference:

```toml
description_file = "../assets/workflows/review/local-review.md"
```

and a city or higher-priority pack can override only that prose by
providing the same asset path next to its formula layer. The formula
structure and step IDs remain inherited from the lower-priority pack; only
the description file content is shadowed. Other relative or absolute paths
that happen to contain an `assets` segment still use normal
formula-relative or absolute resolution. Description file reads use the
same configured source as formula reads, so a parser pinned to a git ref
also reads committed description file content from that ref.

Two behaviors are normative:

- Files larger than 4096 bytes are not inlined. The step's description is
  replaced by a generated pointer that directs the agent to read the file
  at its resolved path.
- A v2 formula must fail fast on an unresolvable `description_file`. (v1
  formulas skip it best-effort and keep any inline `description`.)

### 1.9. Validation

A formula must satisfy these structural rules; violating any is a
validation error:

- `formula` name is required.
- `contract`, if set, must be `"graph.v2"`
  (`contract: invalid value "<value>" (must be graph.v2)`).
- `type` must be `workflow`, `expansion`, or `aspect`.
- A var must not combine `required = true` with a `default`.
- Step `id` is required and globally unique, including `children`.
- Step `title` is required unless `expand` is set.
- `priority` must be 0–4.
- `depends_on` / `needs` entries must reference known step IDs (including
  children).
- `waits_for` must match `all-children`, `any-children`, or
  `children-of(step-id)` with the referenced step present
  (`waits_for has invalid value "<value>" (must be all-children,
  any-children, or children-of(step-id))`).
- `on_complete`: `for_each` and `bond` must be set together; `for_each`
  must start with `output.`; `parallel` and `sequential` are mutually
  exclusive.
- `tally` is removed; formulas that still declare `[steps.tally]` fail with
  `steps.tally was removed from the SDK`.
- `check`: `max_attempts` ≥ 1; the inner `check` table is required with
  `mode = "exec"` (the only supported checker) and a non-empty `path`.
  Unexpected keys fail:
  `step.check: unsupported key "<key>" (expected max_attempts or check)` /
  `step.check.check: unsupported key "<key>" (expected mode, path, or
  timeout)`.
- `retry`: `max_attempts` ≥ 1; `on_exhausted` must be `hard_fail` or
  `soft_fail`; `on_hard_fail` must be `fail` or `hold`
  (`<step>.retry: unsupported on_hard_fail "<v>" (want fail or hold)`).
- `drain`: see section 3.3 for field constraints and incompatibilities.
- `timeout` must be a positive Go duration and requires `check`.
- Loops (validated during control-flow expansion): `body` non-empty;
  exactly one of `count` / `until` / `range`; `max` required with `until`.

Construct-combination restrictions are specified with each construct in
section 3.

## 2. Compilation

Compilation is a fixed pipeline: load → resolve `extends` →
reserved-symbol validation → control-flow expansion (loops, branches,
gates) → advice → inline expansion → compose expand/map → aspects →
condition filtering → standalone expansion → requirement merge and the
explicit-declaration check → retry transform → check transform → host
requirement validation → graph validation → graph control injection →
recipe. Requirement constraints contributed by composed expansion and
aspect formulas are merged before validation (section 5).

The v2 compiler must emit a flat, topologically ordered graph:

- **Blocking dependency edges only.** Step beads carry `blocks` edges from
  `needs` / `depends_on` (and readiness-blocking `waits-for` edges from
  `waits_for`). The compiler creates no parent-child edges between graph
  steps; nesting in `children` affects ID namespacing and validation, not
  runtime hierarchy.
- **`workflow-finalize` is appended.** A control step with ID
  `workflow-finalize` (kind `workflow-finalize`) is added depending on
  every sink step, so it becomes Ready exactly when all other work is
  terminal. Steps carrying `gc.scope_role = "teardown"` are excluded from
  the sink set: teardown runs after the workflow settles (section 3.5), so
  gating settlement on it would deadlock the run.
- **The root tracks the finalize step.** The workflow root reaches
  `workflow-finalize` through an informational `tracks` edge. A blocking edge
  would prevent the finalizer from closing the root while it is still open.
  When a recipe has no finalize step, the root instead depends on every step
  whose `gc.kind` is not one of the generated `run`, `check`, `retry-run`,
  `retry-eval`, or `spec` kinds. The root is controller-owned; step beads are
  the work that wakes agents and pools.
- **Non-blocking `tracks` edges to the root.** Batch instantiation connects
  every non-root node to the root with a `tracks` edge so cascade deletion
  from the root discovers all workflow beads without making the root a
  readiness blocker.
- **Step beads keep routable types.** Non-root graph step beads are not
  coerced to scaffolding types, so `Ready()` surfaces them for worker
  claim and each step is independently routable.
- **Cycles are rejected**: `v2 formula "<name>" contains a dependency
  cycle`.

**Root stamping.** The recipe root is type `task` with
`gc.kind = "workflow"` plus a `gc.formula_contract` marker recording the
contract identifier (the same literal value accepted by the deprecated
`contract` key). Sling additionally stamps the root with
`gc.input_convoy_id` (targeted invocations), `gc.graphv2_root_key` (an
idempotency key deduplicating repeat instantiations of the same workflow),
and `gc.graphv2_vars.v1` (runtime variable snapshot). Non-batch
instantiation stamps `gc.formula_hash` (SHA-256 of the raw formula file
bytes) and `gc.formula_source` on the root; `gc formula version-check
<bead-id>` compares the stored hash against the on-disk recipe to detect
formula drift since spawn.

**`gc.kind` vocabulary.** The compiler and dispatcher reserve these values
of the `gc.kind` step-metadata key (all hyphenated):

| Group | Values | Author may set |
|---|---|---|
| Control kinds (dispatched by the orchestrator) | `retry`, `ralph`, `check`, `retry-eval`, `fanout`, `drain`, `scope-check`, `workflow-finalize` | No — compiler/orchestrator-owned; authored values are not validated and produce unspecified dispatcher behavior |
| Structural kinds (compiled into graphs, never dispatched) | `scope`, `cleanup`, `run`, `retry-run` | `scope` and `cleanup` only (section 3.5) |
| Root kinds | `workflow`, `wisp` | No — stamped by the compiler |
| Sidecar | `spec` | No — generated step-spec sidecars |

A drain step must not set `gc.kind` at all (section 3.3). Authoring any of
the reserved kind values, or any of the scope keys `gc.scope_name`,
`gc.scope_role`, `gc.scope_ref`, `gc.continuation_group`, `gc.on_fail`,
forces the explicit v2 declaration (section 5). The compiler itself writes
`gc.on_fail = "abort_scope"` on check body members and nested retry
children (section 3.5).

**Dispatch routing intent.** A step's `gc.run_target` metadata is
compile-time routing intent: at dispatch the router resolves it into
`gc.routed_to`, the sole persisted routing key, overriding the convoy-wide
default for that step. Per-dispatch provider options ride `opt_<key>` step
metadata, where `<key>` is any key of the provider's options schema (for
example `opt_model`, `opt_effort`). They are validated against that schema,
and invalid values are skipped per key, except in a permission option (see
below). They apply when a session is launched, from the first of these cases
that holds:

1. The session holds claimed (in-progress) beads in the stores it can claim
   from. A suspended rig's store is not one of them and is not read. A claimed
   bead with `opt_*` metadata supplies the options (one of them, when several
   have some); if none has any, the launch keeps its default options. The
   trigger bead is not consulted.
2. Otherwise the session's trigger bead (the bead it was spawned for — the
   routed demand a pool slot starts on) supplies the options while it is still
   the session's step (not closed, and assigned to the session or, while
   unassigned, not held back from dispatch by a label).

An explicit session `template_overrides` value wins per key. Options are
launch flags: a warm session reused for a later step keeps the flags it
launched with, and a pool slot keeps the options it launched with even if it
later claims a different ready bead. `gc.model` is a deprecated spelling that
the `gc doctor` check `work-option-metadata-migration` migrates to
`opt_model`.

A permission option (`opt_permission_mode`, `opt_sandbox`) counts from every
bead the session has claimed, and a launch that cannot honor one is refused
instead of starting without it: when the option does not take the value, when
the provider has no such option, when the value differs from what the city's
configuration writes (a bead may set a permission only where the configuration
leaves it open), and when two claimed beads name different values for it. A bead
that is refused on its own is labeled `human`, with the reason in its
`gc.launch_refused` metadata, and gets no session until somebody corrects the
option and removes the label. Between two beads that disagree none is labeled.

Nobody knows what a bead asks for that cannot be read. A session is not started
while its trigger bead, the city's store, a relocated class store or the store of
its own rig cannot be read; such a start is tried again at the pace of failed
starts. The store of any other rig holds nothing back. While it cannot be read,
the controller logs that a claim the session may hold there was not checked, and
the permission options the session's last launch took from its beads count as if
one more claimed bead named them.

This checks a launch; it does not contain a step. A session that already runs
keeps the flags it was launched with, whichever bead it claims next and whatever
permission that bead asks for. The controller alone reads beads for a launch. A
session that is started again in another way (`gc session attach`, a message, the
API) gets the permission options its last launch took from its beads.

**Role target aliases.** In the *value* of `gc.run_target`, `gc.<role>` is a
semantic role alias used by imported role packs. The resolver first treats the
complete value as an exact configured agent identity; this preserves an agent
actually named or bound as `gc.<role>`. Only when that exact identity is absent
does it retry the bare `<role>` within the workflow's rig context. This value
alias does not change the separate reservation of `gc.*` *metadata keys*.

**Gates and waits_for.** A `[steps.gate]` table synthesizes a sibling gate
bead (type `gate`, title `Gate: <type> <id>`) and a `blocks` edge from the
gated step to it: the step stays blocked until the gate bead is closed. The
declared `type` is stamped verbatim on the gate bead as `gc.gate_type`
metadata. The core pack's human-gate orders mail the addressee of a `human`
gate when it is created and re-nudge it while it stays open; close it with
`gc bd close <id>`. The gate bead is created with the rest of the recipe at
instantiation, so the addressee can be asked before the gated step's `needs`
finish. `waits_for` records a `gate:<value>` label on the cooked
step bead and compiles a `waits-for` dependency edge on the spawner step,
treated as readiness-blocking. Other gate types and the `waits_for` mode
distinction have no runtime consumer (section 4).

**Preview.** `gc formula show <name>` renders the compiled recipe. For the
minimal formula of section 0 (five authored steps render as six):

```text
Formula: pancakes
Description: Make pancakes from scratch

Steps (6):
  ├── pancakes.dry: Mix dry ingredients
  ├── pancakes.wet: Mix wet ingredients
  ├── pancakes.combine: Combine wet and dry [needs: pancakes.dry, pancakes.wet]
  ├── pancakes.cook: Cook the pancakes [needs: pancakes.combine]
  ├── pancakes.serve: Serve [needs: pancakes.cook]
  └── pancakes.workflow-finalize: Finalize workflow [needs: pancakes.serve]
```

`gc formula cook pancakes` materializes the recipe; every step gets an
independent bead ID (not a child-suffix of the root), and the created
count is steps + finalize + root:

```text
Root: mc-79s
Created: 7
pancakes -> mc-79s
pancakes.combine -> mc-265
pancakes.cook -> mc-nia
pancakes.dry -> mc-b8g
pancakes.serve -> mc-k3q
pancakes.wet -> mc-0ez
pancakes.workflow-finalize -> mc-9vb
```

`gc sling <target> <formula> --formula` starts the workflow and routes the
step graph:

```text
Started workflow mc-btj (formula "pancakes") → mayor
```

## 3. Runtime

**Invocation.** `gc sling --formula` / `--on` and `gc formula cook` /
`--attach` normalize a v2 invocation before instantiation. A formula that
references `{{convoy_id}}` (or the deprecated `{{issue}}`) or contains a
drain step requires a target convoy; an untargeted invocation fails with
`v2 formula "<name>" requires a target convoy`. Targeted invocations
inject `convoy_id`, resolve the deprecated `issue` alias to the single
tracked convoy member, and stamp the root as specified in section 2. The
reserved-variable rules of section 1.4 are enforced at this point.

**Attach on a split city.** A city that serves the graph coordination class
from its own `[storage]` binding refuses most of `gc formula cook --attach`
rather than serving it. A graft is graph class whatever the formula's
version — every bead it materializes carries `gc.root_bead_id` — so the
sub-DAG belongs in the binding while the blocking dependency belongs beside
the attach bead, and one store cannot hold both:

| Scope | Attach bead lives in | Formula | Outcome |
|---|---|---|---|
| city | the city's work ledger | v1 or v2 | refused: the sub-DAG would be stranded in the work ledger, or the work store would keep a `blocks` row naming an id it cannot resolve |
| city or rig | the binding | v2 | refused: the invocation mints a work-class input convoy, whose `tracks` edge to a binding-owned target is cross-class |
| city or rig | the binding | v1 | served: the sub-DAG and its blocking dependency are both written to the binding |
| rig | that rig's own store, as a work bead | v1 or v2 | refused: a rig's own store holds only work, so the graft fails as it does in the city's work ledger; `gc sling <target> <bead> --on <formula>` launches the formula against the bead instead |
| rig | that rig's own store, as a graph bead of an older tree | v1 | served: the graft extends that tree where it lives |
| rig | that rig's own store, as a graph bead of an older tree | v2 | refused: the invocation starts a new workflow root, which is created in the binding, so its attach edge would cross stores |

A rig scope — `--rig`, `GC_RIG`, or a cwd inside a rig — follows the same
placement rule as the city: every rig's graph beads live in the binding,
recorded with the rig as their scope (`gc.root_store_ref`), so a rig's own
store holds only work. An older tree, one the rig created before its graph
beads moved to the binding, stays in the rig's own store, and a v1 graft onto
one of its beads extends it there.

Both refusals are lifted by the same missing mechanism, a cross-class
membership edge (`ga-2orlf`). Cities that author no `[storage]` section are
unaffected and `--attach` behaves exactly as it always has.

**Control dispatch.** The orchestrator's control dispatcher processes every
open control bead by `gc.kind`: `retry`, `ralph`, `check`, `retry-eval`,
`fanout`, `drain`, `scope-check`, and `workflow-finalize`. An
unknown control kind is a hard dispatcher error. Structural kinds
(`scope`, `cleanup`, `run`, `retry-run`) are never dispatched. Control
execution requires only the orchestrator; no user-configured agent role
participates.

### 3.1. Check

`[steps.check]` wraps a step in an inline run/check verification loop:
after each iteration closes, the orchestrator runs the configured script.
Exit 0 closes the step; an infrastructure outcome — a run stopped at its
timeout, exit 75, or the narrow stderr fallback described below — re-runs the
script without spending an attempt; exit 78 holds the step open until the
script's environment is fixed; any other nonzero exit is a "not yet" verdict
that spawns the next iteration while budget remains, and exhaustion closes the
step as failed.

| Key | Purpose |
|---|---|
| `max_attempts` | Total run/check attempts including the first (≥ 1); an integer, or a `"{{name}}"` var placeholder resolved at compile time |
| `check.mode` | Checker implementation; only `"exec"` is supported |
| `check.path` | Repo-relative or absolute script path to execute |
| `check.timeout` | Script execution bound (e.g. `"2m"`); takes precedence over the step's `timeout` |

```toml
formula = "checked"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "implement"
title = "Implement the feature"

[steps.check]
max_attempts = 3

[steps.check.check]
mode = "exec"
path = "scripts/verify.sh"
timeout = "2m"
```

`max_attempts` may instead name a formula var, written as a single
`"{{name}}"` placeholder (`max_attempts = "{{attempts}}"`). The compiler
substitutes the var's value (the caller's `--var`, else the declared default)
before materialization, so the control bead and spec sidecar carry a literal
count. In an expansion template the var resolves against the expansion's vars
(its defaults and the rule's or step's overrides) before the invoking
formula's; when one expansion invokes another, the outer expansion's vars come
before the root formula's. The value must be an integer ≥ 1; a missing,
non-integer, or smaller value fails compilation, unless the step's `condition`
(section 1.5) excludes the check. Any other string is a parse error.

Materialization: the compiler emits a spec sidecar (`<step>.spec`, kind
`spec`, carrying the serialized step definition), the first iteration
(`<step>.iteration.1`) as the agent-visible work, and keeps the original
step ID as the control bead (kind `ralph`) blocking on the live iteration:

```text
Formula: checked

Steps (4):
  ├── checked.implement.spec: Step spec for Implement the feature (spec)
  ├── checked.implement.iteration.1: Implement the feature
  ├── checked.implement: Implement the feature [needs: checked.implement.iteration.1]
  └── checked.workflow-finalize: Finalize workflow [needs: checked.implement]
```

The step `timeout` applies as a general bound on the check script; a
`check.timeout` takes precedence when both are set. A check step with
`children` wraps each iteration in a scope bead whose members default to
`gc.on_fail = "abort_scope"` (section 3.5).

**A hard failure ends the loop.** When an iteration closes
`gc.outcome = fail` with `gc.failure_class = hard` — the iteration's own work
bead, or, for a check step with `children`, the member whose hard failure
aborted the iteration scope — the orchestrator closes the check step failed in
that iteration without running the check script: `gc.failure_class = hard`, the
member's `gc.failure_reason`, and `gc.final_disposition = hard_fail`. A
transient or missing class leaves the loop to iterate while attempts remain.

`check` must not be combined with `loop`, `on_complete`, `gate`, `expand`,
`assignee`, or `retry`.

**Infrastructure outcomes — exit 75.** A check script reports two different
things with a nonzero exit: "the thing I verify is not true yet" (a verdict),
and "I could not reach the infrastructure I need in order to tell" (a blind
read). Only the first should cost an attempt. A blind read that is counted as
a verdict spends the step's budget on a question the script never answered.

Exit status **75** is the script's opt-in way to declare the second. It is
`EX_TEMPFAIL` from `sysexits.h` — the same convention
`scripts/push-gate-lock-lib.sh` already uses — and the orchestrator records
that run as an infrastructure outcome rather than a verdict:

| Exit status | Meaning | Consumes a `max_attempts` attempt |
|---|---|---|
| `0` | Pass — the step closes | n/a |
| `75` | Infrastructure unreachable; the check produced no verdict | **No** — re-run attempt-free |
| any other nonzero except `78` carrying a typed infrastructure string on stderr | Infrastructure unreachable, via the stderr fallback below | **No** — re-run attempt-free |
| `78` | The check cannot run on this machine as configured (for example, a module its interpreter needs is missing); the check produced no verdict | **No**, and no infrastructure budget either. The step stays open and the steps that need it stay blocked; the first non-blank stderr line, clipped, is included in `gc.control_pending_reason`. Re-run every sweep until it exits with any other status |
| any other nonzero | Fail — the verdict is "not yet" | Yes |
| none: the script ran past `check.timeout` and was stopped | No verdict | **No** — re-run attempt-free under the same budget |
| none: the script could not start (for example, its working directory is gone) | Graded as a failure | Yes |
| none: the script could not be launched (missing, not a regular file, or not executable) | No verdict. The step stays open and the steps that need it stay blocked; the reason is recorded in `gc.control_pending_reason` | **No**, and no infrastructure budget either. Re-checked every sweep until the script can run |

Attempt-free re-runs are themselves bounded by a separate infrastructure
budget, counted in `gc.check_infra_retry` on the step, so a script that exits
75 or times out forever still terminates; it just does not
burn the semantic budget on the way there. No Go code inspects what the check
was verifying — exit 75 is the signal a script declares deliberately, and the
one to write against. It is not the only route to an infrastructure outcome,
though: the stderr fallback below can reclassify a nonzero exit from a script
that never exits 75.

As a fallback for check scripts that only propagate a `gc`/`bd` failure and
its bare exit status, the orchestrator also recognizes a small fixed set of
typed infrastructure error strings on **stderr**
(`internal/convergence/gate_infra.go`). That table is deliberately narrow, is
matched only against stderr, and is not a stable interface — a script that
needs this behavior should exit 75.

**A check that cannot run here — exit 78.** A third thing a script may need
to say is "I cannot run on this machine as it is configured": the interpreter
it calls is missing a module it imports, or a tool it needs is not on the
`PATH` the orchestrator gives check scripts. That is not a verdict, and
unlike exit 75 it is not transient: re-running the script changes nothing
until an operator changes the machine or the city configuration. Exit status
**78** (`EX_CONFIG` from `sysexits.h`, the code the repository's own scripts
use for missing operator configuration) declares it. The orchestrator treats
such a run exactly like a script it could not launch (below): the step stays
open, the steps that need it stay blocked, the first non-blank line of the
script's stderr (clipped, and with any controller secret it echoed redacted)
is included in `gc.control_pending_reason`, and after the stall budget a
single `control.stalled` event is emitted. Neither a `max_attempts` attempt
nor the infrastructure budget is spent. Once the environment is fixed, the
next sweep re-runs the check and the loop resumes where it was. Exit 78 is
held even when stderr also carries one of the typed infrastructure strings:
the status the script chose wins over the fallback.

Use 78 only when re-running cannot help. A content problem must still exit
with an ordinary nonzero status, or the step waits for an operator who has
nothing to fix. A script that passes a child's exit status through (`cmd ||
exit $?`, or a failing command under `set -e`) can exit 78 without meaning
to, so map child failures to the script's own codes. Put the diagnostic an operator needs on
the first stderr line and keep that line stable across runs: a line that
changes every run is re-recorded on every sweep and keeps the orchestrator
from idling. Since a held check is re-run on every sweep, exit 78 before doing
expensive work.

Scope (non-normative for other lanes): the exit 75 reclassification and the
exit 78 hold are applied by the ralph check lane described in this section,
on both the compiled kind `ralph` control and the legacy kind `check` bead.
The other condition consumers — trigger conditions, hybrid dispatch, and
`gc converge` — still read a nonzero gate as a genuine verdict. Each lane opts
in separately, because "re-run without cost" only means something where there
is an attempt budget to protect.

**A check that cannot be launched.** When `check.path` names a script that is
missing, is not a regular file, or is not executable, the orchestrator never
runs it, so there is no exit status to read. The step stays open rather than
failing: the fix is out of band (ship the script, `chmod +x` it), and closing
the step would release the steps that need it. The orchestrator re-checks the
step every sweep; once the script can run, the step resumes and spends attempts
normally. On the first sweep that cannot launch the script, the orchestrator
emits a `control.check_unlaunchable` event naming the step's bead, its
`check.path`, and the reason. It emits the event again only when the reason
changes, such as a missing script that ships without its execute bit. If the
script is still unlaunchable when the stall budget elapses (15 minutes by
default), the orchestrator emits a single `control.stalled` event with
`error_class = "pending"` and keeps waiting. It records no `order.failed`.
A script that is missing because the step's working directory was removed, and
that exists nowhere else, is held open the same way. Restoring the directory
heals it; shipping a copy under the city or store root does not. The script
always runs inside the step's working directory, so a copy found elsewhere still
cannot start there. A failed start is not held open: it spends an attempt each
time, and the step closes failed once its attempts run out.

A `check.path` refused on safety grounds is not in this lane: one that escapes
the trusted roots, climbs out with `../`, or follows a symlink outside the city
or store. Such a step is refused and closed failed. A symlink whose target does
not exist yet is the exception: where it leads is checked only once the target
exists, so until then it is held open as missing. Once the target appears, a
target outside the city or store is refused.

### 3.2. Retry

`[steps.retry]` wraps a step in a transient-failure retry loop. Where
`check` verifies output with a script, `retry` re-runs attempts the
orchestrator classifies as transient failures.

| Key | Purpose |
|---|---|
| `max_attempts` | Total attempts including the first (≥ 1) |
| `on_exhausted` | Terminal outcome when the budget is exhausted: `hard_fail` (default) or `soft_fail` |
| `on_hard_fail` | What a hard-failed attempt does: `fail` (default) closes the control; `hold` keeps it open for an operator decision |

```toml
formula = "retry-fetch"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "fetch"
title = "Fetch the dataset"

[steps.retry]
max_attempts = 3
on_exhausted = "soft_fail"
```

```text
Formula: retry-fetch

Steps (4):
  ├── retry-fetch.fetch.spec: Step spec for Fetch the dataset (spec)
  ├── retry-fetch.fetch.attempt.1: Fetch the dataset
  ├── retry-fetch.fetch: Fetch the dataset [needs: retry-fetch.fetch.attempt.1]
  └── retry-fetch.workflow-finalize: Finalize workflow [needs: retry-fetch.fetch]
```

The control bead keeps the original step ID (kind `retry`); attempts are
`<step>.attempt.N`. The orchestrator classifies each closed attempt:

- **pass** — the control closes `gc.outcome = pass`, copying the attempt's
  `gc.output_json` and non-`gc.*` metadata upward.
- **hard** — the control closes `gc.outcome = fail` with
  `gc.final_disposition = hard_fail`; no further attempts. With
  `on_hard_fail = "hold"` the control stays open instead (see below).
- **transient** — with budget left, the orchestrator spawns the next
  attempt; at `max_attempts`, exhaustion applies `on_exhausted`:
  `hard_fail` closes the control `gc.outcome = fail` and
  `gc.final_disposition = hard_fail`; `soft_fail` closes it
  `gc.outcome = pass` with `gc.final_disposition = soft_fail` so
  downstream work continues with degraded coverage.

#### Holding a hard failure for an operator

A hard failure usually means a person has to fix something, such as an
approval that no longer matches the work. With `on_hard_fail = "hold"` the
retry control does not close when an attempt fails hard. It stays open, so
the steps that need it stay blocked, the workflow root stays open, and
`workflow-finalize` keeps waiting. The control records the attempt as
`gc.held_attempt = N`, and the control dispatcher reports it as pending with
a reason that names the command that releases it, then the attempt's
`gc.failure_reason`. That reason reaches `gc.control_pending_reason` and the
`control.stalled` event, which both cut it at 512 bytes; a long
`gc.failure_reason` is cut, the command is not.

After fixing the cause, the operator records a decision:

```bash
gc convoy release <control-bead-id> --retry   # spawn attempt N+1
gc convoy release <control-bead-id> --fail    # close the control as a hard failure
```

- `--retry` grants exactly one more attempt, even past `max_attempts`. That
  attempt is classified as usual. If it fails hard, the control holds again.
  If it fails transiently, the next attempt spawns only while the failed
  attempt's number is below `max_attempts`; otherwise `on_exhausted` applies
  as for any retry, and the control does not hold. With `max_attempts = 1`,
  that is every released attempt.
- `--fail` closes the control exactly as without the hold, and the run
  settles through the finalizer.

The command only records the decision, as `gc.hold_release.<N>` for held
attempt N, and prints N (`Released <control-bead-id> attempt <N>: retry`);
the control dispatcher carries it out. A held attempt takes one decision.
The command refuses, and writes nothing, when the control is not
holding its latest attempt, when the held attempt was already released, or
when its workflow root is canceled or settled. Each attempt's decision has a
key of its own and stays on the control, and the dispatcher stops reading it
once a later attempt exists. So a release decides only the attempt it
checked, even when its write lands after a later attempt exists. A held
control under a canceled or closed root closes `canceled` or `skipped` like
any other control. A control in the teardown tail never holds.

Whether two releases of one held attempt issued at the same moment can both
be recorded depends on the bead store's conditional writes
(`[beads] conditional_writes`):

| Bead store | Two releases issued at once | How the decision is written |
|---|---|---|
| Makes conditional writes (`auto` or `require` on a capable store) | The second is refused | In one write that lands only if the control is unchanged since the checks; if it changed, the command checks again, and refuses if the control now holds a later attempt |
| Cannot make them (`off`, an `exec:` store, or a bd without `--if-revision`) | Both can report success; only one is carried out | In one write that lands even if the control changed since the checks |
| `require` on a store that cannot make them | Both are refused, like every release | Not at all |

`retry` must not be combined with `check`, `loop`, `on_complete`, `gate`,
`expand`, or `children`.

### 3.3. Drain

`[steps.drain]` is the canonical v2 fan-out: it scatters the input convoy
into one-member unit convoys and runs an item formula per unit. A drain
step forces a targeted invocation, and the item formula must itself
declare the v2 contract — both at invocation
(`drain item formula "<item>" for v2 formula "<parent>" must declare the
formulas v2 contract ([requires] formula_compiler = ">=2.0.0")`) and again
at runtime.

| Key | Purpose |
|---|---|
| `formula` | Required. Item formula run per unit convoy; `{{templated}}` names are rejected in v0 |
| `context` | `separate` (default — all item roots created in parallel) or `shared` (one single-lane item root at a time) |
| `member_access` | `read` (default) or `exclusive` (records a per-member `gc.exclusive_drain_reservation`; fails if another drain owns it) |
| `max_units` | Cap on expansion: 1–100 in v0; default and hard cap 100. Exceeding the cap closes the drain failed with `gc.failure_reason = limit_exceeded` |
| `on_item_failure` | `skip_remaining` or `continue`; defaults to `continue` for separate drains, `skip_remaining` for shared. A shared skip marks remaining items skipped with reason `previous_item_failed` |
| `continuation_group` | Shared execution group suffix; valid only with `context = "shared"` |
| `item.single_lane` | Must be `true` for shared drains |

The item formula receives the parent's runtime variables as caller values:
the values the parent was invoked with and its resolved defaults, so they
take precedence over the item formula's own defaults. Its `{{convoy_id}}` is
its unit convoy, and the deprecated `{{issue}}` resolves to the unit's member.
A parent default derived from the parent's input convoy (one that references
`{{convoy_id}}` or `{{issue}}`, directly or through another default) is not
passed on: an item formula that needs the value declares the same default and
derives it from its unit convoy.

A `blocks` edge is satisfied by its predecessor's close whatever
`gc.outcome` that close carries, but a drain does not expand when a direct
blocking predecessor in the same workflow closed with a failed outcome: it
reserves no members, creates no unit convoys or item roots, and closes with
`gc.outcome = fail` and `gc.failure_reason = predecessor_failed`, naming the
predecessor in `gc.failure_subject`. The steps that need it and
`workflow-finalize` still run, and they see the failure: a drain chained
behind it does not expand either, and the run finalizes `fail` with its
source bead left open. A drain inside a scope aborts the scope, like any
failed scope member.

```toml
formula = "review-batch"
description = "Run a work formula for each convoy member"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "scatter"
title = "Process every member"

[steps.drain]
formula = "mol-do-work"
context = "separate"
max_units = 20
```

A drain without the v2 declaration fails validation:
`<step>.drain: drain steps must declare the formulas v2 contract
([requires] formula_compiler = ">=2.0.0")`.

`drain` must not be combined with `assignee`, `expand`, `gate`, `loop`,
`on_complete`, `check`, `retry`, `children`, `timeout`, or an authored
`gc.kind` metadata value.

### 3.4. On-Complete And Tally

`[steps.on_complete]` is a runtime for-each fan-out over the step's
structured output: when the step completes, a formula is instantiated for
each element of a collection in its output. The compiler marks such steps
`gc.output_json_required` and injects a `<step>-fanout` control step (kind
`fanout`) carrying `gc.for_each`, `gc.bond`, the fan-out mode
(`parallel` | `sequential`), and any bond variable bindings.

The `<step>-fanout` control converges the spawned children: it blocks on the
source step and closes only after the fan-out work completes. Every downstream
`needs` / `depends_on` reference to the source is rewritten to the fan-out
control (for a scoped source, its minted `<step>-scope-check` also blocks on
the fan-out control), so downstream work waits for the spawned children instead
of racing them.

| Key | Purpose |
|---|---|
| `for_each` | Path to the iterable collection in step output; must start with `output.` |
| `bond` | Formula instantiated per item. `for_each` and `bond` must be set together |
| `vars` | Variable bindings per iteration; `{item}`, `{item.field}`, and `{index}` placeholders |
| `parallel` / `sequential` | Run bonded work concurrently (default) or one at a time; mutually exclusive |

`[steps.tally]` was removed from the SDK. Use pack-level workflow logic to
aggregate fan-out results if you need a synthetic pass/fail decision. Any
formula that still declares `[steps.tally]` fails fast with
`steps.tally was removed from the SDK`.

<Note>
`drain` is the graph-native canonical fan-out. Fan-out via authored
`gc.output_json_required` step metadata is deprecated in v2 formulas:
`gc lint` warns `gc.output_json is deprecated; use drain in v2 formulas
(see: engdocs/drain-fanout.md)`. The runtime keys themselves remain live —
workers write `gc.output_json`, and the compiler still sets
`gc.output_json_required` for `on_complete` steps and check output sinks.
</Note>

### 3.5. Scopes And Failure Policy

A **scope** groups steps under a durable scope body with shared failure
policy. The scope body is an authored step with
`gc.kind = "scope"`, a `gc.scope_name`, and `gc.scope_role = "body"`;
members reference it with `gc.scope_ref = "<body-step-id>"` and a
`gc.scope_role` (`setup`, `member`, `teardown`); cleanup steps use
`gc.kind = "cleanup"`. The compiler injects a `<step>-scope-check` control
(kind `scope-check`, role `control`) for steps carrying a `gc.scope_ref`.

```toml
formula = "scoped"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "body"
title = "Worktree scope"
needs = ["implement"]
metadata = { "gc.kind" = "scope", "gc.scope_name" = "worktree", "gc.scope_role" = "body" }

[[steps]]
id = "implement"
title = "Implement the change"
metadata = { "gc.scope_ref" = "body", "gc.scope_role" = "member", "gc.on_fail" = "abort_scope" }

[[steps]]
id = "cleanup"
title = "Tear down the worktree"
needs = ["body"]
metadata = { "gc.kind" = "cleanup", "gc.scope_ref" = "body", "gc.scope_role" = "teardown" }
```

**Failure policy.** `gc.on_fail = "abort_scope"` is the only specified
value of `gc.on_fail`. When a scoped member fails, the orchestrator skips
all remaining open scope members, propagates non-`gc.*` member metadata
onto the scope body (so diagnostics survive), and closes the body with
`gc.outcome = fail`. When the failing member closed with
`gc.failure_class = hard`, the body also keeps that failure record:
`gc.failure_class = hard`, the member's `gc.failure_reason`, and
`gc.failure_subject` naming the member. The worker-result contract for `abort_scope` members
is **fail-closed**: a member that closes with `gc.outcome = fail` counts
as failed, and so does a member that declared `abort_scope` and closed
with a missing or unknown `gc.outcome` — only `pass` and `skipped` do not
abort the scope. Retry-managed attempt subjects are exempt; their contract
violations are classified by retry evaluation as transient retries instead.
The compiler writes `gc.on_fail = "abort_scope"` by default on check body
members and nested retry children.

**Workflow finalize.** When `workflow-finalize` becomes Ready, the
orchestrator aggregates the outcomes of its blockers into a single
pass/fail, closes the workflow root with that outcome (root first, so a
crash retries finalization), closes generated spec sidecars, and — on pass
only — propagates closure across the `gc.source_bead_id` chain. Failures
intentionally leave parent source beads open for investigation.

**Teardown is post-settlement.** Teardown work
(`gc.scope_role = "teardown"`) is the one part of a workflow that outlives
settlement: it never blocks `workflow-finalize`, and finalize's terminal
close — which skips every other still-open member once the root is
terminal — leaves the teardown step and its retry attempts open so they
still run. A teardown step may therefore read the run's final
`gc.outcome`, which is what makes "clean up on pass, preserve the
workspace on fail" expressible. Its own outcome never re-grades the root;
a teardown that fails after settlement is a relic to sweep, not a failed
run.

**Close-ownership invariant.** A compiled graph never blocks a node on the
control bead that closes it. A scope body is not blocked by any of its
scope-checks (the body's authored `needs` keep naming the raw members), and
a workflow root is not blocked by its `workflow-finalize` (the root reaches
its finalizer through an informational `tracks` edge instead). Such an edge
is a permanent deadlock — the store refuses to close a blocked issue, and
the only bead that could clear the blocker is the one being refused. The
compiler rejects any recipe that contains one. Downstream ordering is
unaffected: the scope-check still blocks on its member, and the finalizer
still blocks on every graph sink including the scope body.

**Scope membership across `extends`.** A step joins a scope through its own
metadata (`gc.scope_ref`, `gc.scope_role`), and `extends` merges steps by ID:
an override replaces the parent's step wholesale, with no per-step metadata
merge, while a step the child never mentions passes through unchanged,
metadata included. Three rules follow.

1. Declare the scope body once, at the common ancestor, and mark its members
   there. Every extending formula inherits the body, and the membership of
   each step it does not override.
2. An override of a scope member redeclares its `gc.scope_ref` and
   `gc.scope_role`, or leaves the scope on purpose by setting
   `gc.scope_ref = ""`. Mentioning the key states the decision; the empty
   value is the explicit opt-out.
3. A terminal or joining step the child adds declares fresh membership,
   pointing at the inherited body. Only members are stopped by
   `abort_scope`: a member's scope-check closes with `gc.outcome = pass`
   however the member ended, and a downstream step's dependency on that
   member is rewritten to the scope-check, so a step outside the scope still
   runs after the scope aborts.

The rules are authoring guidance, and the compiler checks only that every
`gc.scope_ref` resolves. When a formula that uses `extends` is resolved, each
`gc.scope_ref` must name a step with `gc.kind = "scope"` and
`gc.scope_role = "body"`, and every step whose reference does not is reported
at once. A `gc.scope_ref` that holds a `{{variable}}` placeholder is not
checked, because cook substitutes it after the formula is resolved.

The compiler does not yet check rules 2 and 3. An override that drops its
parent's `gc.scope_ref` takes that step out of the scope, and a terminal step
that declares no membership still runs after the scope aborts. Both resolve
without a diagnostic, so apply the rules above when you override or add steps.

A formula that names no scope is unaffected, and so is one without
`extends`: the check guards a merge.

**Declaring membership by step id.** A formula can state a scope once, by step
id, with a `[[scope]]` table instead of per-step metadata:

```toml
[[scope]]
name     = "worktree"
body     = "body"
members  = ["workspace-setup", "implement", "submit"]
teardown = ["cleanup-worktree"]
on_fail  = "abort_scope"
```

Resolution runs after `extends` has produced the final step list, and before
the compiler mints scope-checks. It stamps each member with
`gc.scope_ref = <body>` and `gc.scope_role = member`, each teardown step with
`gc.scope_ref = <body>` and `gc.scope_role = teardown`, each member with `gc.on_fail` when `on_fail` is
set (teardown steps never get it), and the body with `gc.kind = "scope"`,
`gc.scope_name = <name>` and `gc.scope_role = "body"`. Because it reads the
final list, an overridden member and a terminal step the child lists both land
in the scope, with no per-step metadata to redeclare (rules 2 and 3 above).

- A child's `[[scope]]` with the same `name` as an inherited one replaces it
  whole: its lists are not merged with the parent's. A name the child does not
  redeclare is inherited unchanged. With several parents, an earlier parent's
  declaration of a name wins, as for `vars`.
- `body`, `members` and `teardown` name top-level steps. An id that matches no
  step in the final list is a compile-time error, and so is an unknown
  `on_fail` (the only value is `abort_scope`), a missing body or member list, a
  step listed in two scopes, a step that is both body and member or both body
  and teardown, a step that is both member and teardown, and a step listed twice.
  Resolution reports every problem at once.
- A step that already sets a key the declaration stamps to a different value
  (including `gc.scope_ref = ""`) is an error, so a declaration is never
  silently overridden by hand-written metadata. Remove the key from the step.
- A formula that declares no `[[scope]]` resolves exactly as before.

`[requires] formula_compiler` gates compiler capability, not the content of a
base formula that an extender depends on, and a new `[requires]` axis would
not help: a scope body is bundle content, not compiler capability. An
extender whose base lacks the body it names is therefore caught by the
`gc.scope_ref` check above, not by `[requires]`, and should ship only once the
deployed bundle provides that body.

The `mol-polecat-*` formulas have the shape these rules exist for. The base
runs `load-context`, `workspace-setup`, `preflight-tests`, `implement` and
`self-review`; `mol-polecat-commit` overrides only `workspace-setup` and adds
a terminal `commit-and-push`; `mol-polecat-report` overrides four of the base
steps and adds a terminal `write-report`. Marking the base's members once
covers every step a variant leaves alone, and only the overrides and the new
terminal steps restate membership.

## 4. Accepted But Inert

This specification is normative for implemented behavior. The constructs
in this section are accepted by the parser and compiler but have **no
runtime consumer** in the current release. Authors should not rely on
them; they are documented to prevent silent surprise.

- **Until-loop re-execution.** Compiling an `until` loop validates the
  condition and writes a `loop:{"until":...,"max":...}` label on the first
  body step (the loop expander in `internal/formula/controlflow.go`), but
  no component — neither the v1 cook path nor the v2 control dispatcher —
  reads that label. An `until` loop therefore runs exactly one iteration.
  Use `check` (section 3.1) for orchestrator-driven re-execution.
- **Gate `type` vocabulary.** `[steps.gate]` synthesizes a real gate bead
  that blocks its step until the gate bead is closed (manually or by an
  external watcher), and records the declared `type` as `gc.gate_type`
  metadata. The values `gh:run`, `gh:pr`, `timer`, `human`, and `mail` are
  doc-comment vocabulary in `internal/formula/types.go` — the parser never
  validates them. Only `human` has a bundled consumer: the core pack's
  human-gate orders announce and re-nudge it. No bundled watcher resolves any
  gate type. Zero bundled formulas use `gate`.
- **`waits_for` gate modes.** `waits_for` compiles to a readiness-blocking
  `waits-for` dependency edge plus a recorded gate mode, but no current
  dispatcher logic interprets the `all-children` / `any-children`
  distinction. Zero bundled formulas use `waits_for`.
- **`vars.<name>.type`.** The variable `type` field (`string`, `int`,
  `bool`) is parsed into the variable definition
  (`internal/formula/types.go`) but never enforced; only `required`,
  `enum`, and `pattern` are validated at instantiation.

## 5. Conformance And Compatibility

### Opt-in surface

| Declaration | Where | Status |
|---|---|---|
| `[requires] formula_compiler = ">=2.0.0"` | formula TOML | Canonical v2 opt-in |
| `contract = "graph.v2"` | formula TOML | Deprecated opt-in. `gc doctor` warns: `deprecated contract = "graph.v2"; use [requires] formula_compiler = ">=2.0.0"` |
| `[daemon] formula_v2` | city.toml | Host switch, default `true`. When `false` the host compiler capability is 1.0.0 and v2 formulas fail to compile |

The canonical declaration:

```toml
[requires]
formula_compiler = ">=2.0.0"
```

`formula_compiler` is the only `[requires]` axis. The value must be a
semver comparator; violations fail with
`formula.compiler_requirement_invalid: formula_compiler must be a semver
comparator, for example ">=2.0.0"`, and unknown axes fail with
`formula.requirement_unknown: unknown formula requirement "<key>";
supported requirements: formula_compiler`.

### Explicit declaration rule

Graph-only constructs — `check`, `retry`, `drain`, `on_complete`, and
reserved `gc.*` step metadata (the
section 2 kind values, `gc.scope_name`, `gc.scope_role`, `gc.scope_ref`,
`gc.continuation_group`, `gc.on_fail`) — require an explicit declaration.
Compiling without one must fail with:

```text
requires: formulas that use graph-only constructs must declare [requires] formula_compiler = ">=2.0.0" or the deprecated contract = "graph.v2" explicitly
```

This check runs after expansions and aspects materialize, so composed-in
constructs trigger it too.

### Requirement composition

`[requires]` composes through `extends` as a safety constraint. A child
inherits every parent requirement — including requirements implied by the
deprecated `contract = "graph.v2"` — and may only add tighter constraints.
Constraints contributed by composed expansion and aspect formulas are
merged the same way. Non-overlapping constraint sets must fail before any
durable work is written:

```text
formula.compiler_requirement_conflict: formula "<name>" has non-overlapping formula_compiler requirements: <constraint> from <source>; ...
```

An unsatisfied constraint fails as:

```text
formula.compiler_requirement_unsatisfied: formula requires formula_compiler <constraint> from <source>, but this city has formula compiler capability 1.0.0 because [daemon] formula_v2 is disabled
```

and compiling a v2 formula with the host switch off fails as:

```text
formula "<name>" requires formula compiler v2 but formula_v2 is disabled; enable [daemon] formula_v2 or lower the formula requirements
```

### Doctor and lint

The `gc doctor` check `formula-requirements` reports, per city and rig
formula layer: parse failures (error), deprecated `contract = "graph.v2"`
opt-ins (warning, message quoted above), missing explicit v2 requirements
for graph-only constructs (error), and host mismatches including disabled
`formula_v2` (error). Its fix hint is:

```text
replace deprecated contract = "graph.v2" with [requires] formula_compiler = ">=2.0.0"; enable [daemon] formula_v2 or lower requirements; fix invalid requirements and parent/child conflicts
```

`gc lint` warns on the deprecated `gc.output_json` fan-out in v2 formula
steps (section 3.4). Warnings do not fail lint.

### Differences from v1

Both contracts are supported. Two v1-side behaviors have no v2 equivalent
yet; neither is a design commitment:

- **`gc converge` accepts only v1 formulas** and rejects v2:

  ```text
  convergence wisps do not support v2 formula "<name>"; use a v1 formula until convergence has an explicit input convoy target
  ```

  The v2 construct for iterate-until-verified semantics is the check loop
  (section 3.1); `gc converge` is the pre-v2 command for this pattern.

- **Container dependencies do not gate on children.** Under v1, a step that
  `needs` a parent waits for all of that parent's children; the v2 compiler
  creates no parent-child edges, so the same dependency gates only on the
  parent step itself. This is a tracked gap
  ([#3451](https://github.com/gastownhall/gascity/issues/3451)), not a
  contract guarantee — until it lands, enumerate the children explicitly in
  `needs`.

Conversely, routing a formula to a scale-from-zero pool requires a
Ready-visible surface, which the v1 container materialization lacks; `gc sling`
rejects them. The remedy in the error text below is migration to formulas v2;
the `phase="vapor"`/root-only alternative it names is legacy v1 materialization
mechanics (section 1.2), not a v2 authoring choice:

```text
formula "<name>" root is a molecule container, not Ready-visible work; scale-from-zero pools will not wake for this wisp. Convert the formula to phase="vapor"/root-only or formulas v2 before routing it to a pool
```

### Deprecated surfaces

| Surface | Status | Replacement |
|---|---|---|
| `contract = "graph.v2"` | Deprecated opt-in; `gc doctor` warns | `[requires] formula_compiler = ">=2.0.0"` |
| `<name>.formula.toml` / `<name>.formula.json` | Deprecated spellings (section 1.1) | `formulas/<name>.toml` |
| JSON `labels` step key | Deprecated JSON spelling (section 1.3) | TOML `tags` |
| Authored `gc.output_json_required` fan-out | Deprecated; `gc lint` warns (section 3.4) | `drain` (section 3.3) |
| `{{issue}}` variable | Deprecated one-release compat alias (section 1.4) | `{{convoy_id}}` derivation |
| `gc.model` step metadata | Deprecated; `gc doctor` migrates (section 2) | `opt_model` |
