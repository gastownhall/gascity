# Plan: effective doctor size policies for varied rigs and databases

Root: `ga-bovrryum` · Priority: P3 · Goal class: feature

Public issue: [#10198](https://github.com/gastownhall/gascity/issues/10198)

## User outcome and evidence

One large rig must not remove useful worktree warnings for smaller rigs.
The sum of individually healthy databases needs a separate capacity policy,
and an explicit invalid size must produce a visible diagnostic.

The source report describes a 90.6 GiB rig and 28.75 GB across eleven
databases. The city's current 150GB/250GB worktree workaround remains valid.
PM has not repeated those measurements or changed a running city. The source
baseline and architecture ruling are based on
`72ea1ccb9349d1be71a5c1b73c8f8bc6f5f5ecf1`.

Clarification report `ga-d4i5s1zs` closed after writing the ruling and its
correction into the original root. PM resumed the existing native molecule
`ga-95fg2yql` at decomposition; it did not create another planning root.

## Work package and dependencies

| Bead | User story | Initial route | Scope |
| --- | --- | --- | --- |
| `ga-chs7jtif` | As an operator, doctor applies effective per-rig and Dolt size limits with visible configuration diagnostics | `needs-tests` → validator | Shared parser/resolver, configuration and patch contract, both doctor consumers, diagnostics, generated artifacts and documentation. |

The child includes the **full corrected architecture ruling**, its AC1–AC8,
and `Build:` notes. These shared configuration semantics ship atomically in
one coherent scope; separately routed pieces would expose partially updated
defaults or diagnostics and require additional landing gates. The formula
permits one to ten children. There is no duplicate implementation successor,
inter-child dependency or rollup-ship bead.

The root's same-store `blocks` prerequisite is the closed clarification
report. The child carries nonblocking `discovered-from:ga-bovrryum`
provenance and has no unresolved prerequisite. Supported `bd graph` and
exact dependency readers show an acyclic graph.

## Architecture decisions

The architect chooses per-rig overrides, separate database/total judgments
and one shared size resolver. PM chooses no alternative technical mechanism.

### Worktree limits

`[rigs.doctor]` may override either `worktree_rig_warn_size` or
`worktree_rig_error_size`. Each effective key resolves from the patched rig
entry, then root city.toml `[doctor]`, then built-in 10GB/50GB defaults.
Both `worktree-disk-size` and `rig:<rig>:worktrees` use it; unmatched
directories use the city pair, suspended rigs retain their overrides and
`nested_worktree_prune` stays city-wide.

`Rig.Doctor`, `RigPatch.Doctor`, fresh key-by-key patch overlay and writer
round-trip must follow the owning config contract. Rig fragments carry their
own settings. Root `[doctor]` remains root-city-only; the change does not
start merging fragment doctor tables or their scripts.

### Database and aggregate limits

| Root `[doctor]` key | Default | Judgment |
| --- | --- | --- |
| `dolt_database_warn_size` | 2GB | Individual database |
| `dolt_database_error_size` | 20GB | Individual database |
| `dolt_total_warn_size` | 2GB | Sum of databases |
| `dolt_total_error_size` | Unset | Opt-in aggregate error |

Overall status is the worse judgment; ties name the database finding.
Details show offending databases and the crossed total limit. A total-only
finding says no database is over its limit and points at `dolt_total_*`
configuration. Database findings use the published recovery URL. This last
distinction is the architect's explicit correction to its initial hint text.

The intentional default change is total >=20GB with no database >=20GB:
Error becomes Warning. Individual database errors remain blocking.

### Size grammar and diagnostics

All six city size keys and the two rig keys accept positive digits with an
optional leading `+`, fractional digits, space and a case-insensitive unit
`B`, `KB`, `KiB`, `MB`, `MiB`, `GB` or `GiB`. Surrounding whitespace is
ignored; absent units mean bytes. Existing GB/MB/KB remain binary, and
fractions truncate to bytes. Negative values, zero-byte results, overflow
and other syntax are invalid. Omitted/empty values retain defaults without
a diagnostic.

Explicit invalid values fall through to the next level with a diagnostic
naming file, key path, raw value, reason and effective fallback. Inverted
pairs raise the effective error to warn and name both sources. Checks and
validation share resolution. Warnings reach `config-semantics` and load
Provenance, and remain **nonfatal under strict startup and reload**.

## Acceptance and verification

1. Parser cases cover valid legacy values, IEC and decimal spellings,
   truncation, signs, malformed units, zero and overflow. The ruling's
   correction requires `-5GB` to become invalid. Existing byte-accessor
   tests remain green unchanged.
2. Prove per-key inheritance, partial overrides, invalid rig fallback,
   inverted effective pairs, unmatched directories, fragment loading,
   patch non-aliasing and city.toml writer round-trip.
3. One diagnostic per bad setting or inverted pair carries its source and
   effective result; omitted values produce none. Prove semantic/load
   warnings and strict nonfatal command behavior.
4. With a compliant large rig and a small rig above its limit, the Warning
   summary names the violating small rig. Details, under-warn wording and
   hints use effective values and identify rig overrides.
5. Eleven databases over20GiB in total but each below20GiB yield Warning
   with zero blocking failures. A21GiB database yields Error naming it and
   one blocking failure. An opted-in aggregate error names total and key;
   raised warn limits can yield OK. Preserve both findings when both fire,
   fallback defaults on missing/broken config and existing check cases.
6. Database recovery findings link
   `https://docs.gascity.com/troubleshooting/dolt-bloat-recovery`.
   Aggregate-only hints explain configuration rather than implying an
   individually oversized database needs recovery.
7. Regenerate configuration reference, city schema, OpenAPI and dashboard
   types from their sources. `RigPatch` is a wire type; do not broaden the
   existing PUT body. Update the Dolt runbook and recovery page according
   to the Gas City docs skill, including units and invalid-value behavior.
8. Validator authors real RED tests, then hands **this same bead** to
   builder. Require actual named Bazel PASS evidence, full `make check`,
   applicable acceptance/integration tiers, `make dashboard-check`, active
   normal hooks, and a local dashboard preview smoke for schema changes.
   Read the owning config/API guidance and its linked references first.
9. Complexity is **zero growth against the pinned target/gate base**.
   Never edit `engdocs/complexity-baseline.json`. With a red base compare
   base/merge rows and real diff output: no new/regressed row or deleted
   function still existing elsewhere. A green base requires a green merge.

## Rollout, exclusions and completion

Older strict binaries reject the new fields. Deploy the supporting binary
before configuring them and remove the fields before rollback. Migrating
the city's current workaround and its pinning test is later city work.
This scope changes no timeout, disk-relative policy or `bd-backup-size`
hint; one timeout under host load is insufficient evidence for a timeout
policy change.

PM commits/publishes this plan and verifies its exact path is tracked and
clean before closing the root for completed planning. PM then slings the
child to validator with `--nudge`, reads the route and target-own ready
visibility, and mails the observed receipt. The implementation PR closes
#10198; this plan PR references it. Planning completion does not establish
implemented behavior, a passed release gate, a migration or shipment.
