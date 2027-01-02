# Back up writes made after a rig is suspended

Root: `ga-9wybvdcu` · Priority: P3 · Planned: 2026-12-31
Planning base: last-fetched local `origin/main`, `fcd6c055e8f`

Suspension stops a rig's agents while its store can still receive writes.
The current backup order stops syncing after its backup covers the suspension
instant. The freshness check and bulk-deletion guard then treat that recovery
point as current even when later committed writes are missing. The root
records four affected rigs and scratch restore evidence after manual catchup.

## Acceptance matrix

| Suspended scope | Backup order | Freshness and bulk-deletion safety |
|---|---|---|
| Non-proxied, managed server; newest commit after last_sync | Sync the new committed writes | Stale/unsafe before catchup; current/safe after a backup covers those writes |
| Non-proxied, managed server; no newer committed write | Preserve the existing cold behavior and output | Preserve the existing cold/current verdict |
| Proxied-server rig | No bd call, proxy start, or agent wake | Preserve cold exclusion/reporting without waking the proxy to inspect it |
| Managed suspended scope; latest-commit evidence unreadable or invalid | Visible scope-specific reason; never silently call it unchanged | No false fresh/safe verdict for a configured recovery point |
| Active rig | Existing behavior | Existing age, destination and legacy-pipeline rules |

The existing suspension-catchup behavior remains covered. This plan changes
the root's missed-commit condition; it does not introduce a policy for
uncommitted working sets or choose a new store API.

## Work packages

| Bead | Scope | Intake and route | Prerequisite |
|---|---|---|---|
| `ga-boe576ui` | Test and update backup-order eligibility for committed writes after the last suspended sync | `needs-tests`, gascity/validator, then builder on this same bead | None |
| `ga-33himtql` | Test and align bd-backup-freshness and BulkDeleteSafe with the newer-write rule | `needs-tests`, gascity/validator, then builder on this same bead | None |
| `ga-c4x19xrz` | Prove catchup and scratch restoration across both surfaces; retain reusable coverage where needed | `needs-tests`, gascity/validator, then builder on this same bead | Both preceding scopes |

The backup-order and doctor scopes can proceed independently. Both use the
same acceptance matrix; neither duplicates the other's implementation.
The proof owns validation and any needed coverage, with no second production
fix. Each bead has `Build:` notes, `source:actual-pm` and `plan:ga-9wybvdcu`
labels, and a `discovered-from` edge to the root. Both blocking edges are in
the gascity store and have been read back.

```text
ga-boe576ui  backup order ---------+
                                  +--> ga-c4x19xrz  restore and agreement proof
ga-33himtql  freshness/delete gate-+
```

The distinct scopes can land in separate PRs once publication is permitted;
there is no named ADR or required single-PR rollup. Prefer removing the false
fresh/safe report promptly. The root's full acceptance requires both fixes
and their combined recovery proof, regardless of individual build closure.

## Evidence and safeguards

- Extend the existing `examples/bd/dolt/backup_order_test.go` harness for a
  newer commit, no newer commit, a proxied scope with no bd call, and a
  latest-commit read failure. Run matching doctor/deletion-gate regressions.
- Retain real RED/GREEN evidence for the defect and named Bazel RUN/PASS
  output. Use exact prerequisite commits or verified landed trees for the
  combined proof; closed blocked/abandoned outcomes do not establish success.
- The restore proof uses disposable stores: backup, suspend, commit a
  recognizable change, sync, restore separately, then verify the logical
  record/value. An exit code alone does not prove recovery.
- Keep proxies and agents cold and preserve active-rig behavior. No
  production restoration, journal corruption, or broad process cleanup is
  part of this work. Follow TESTING.md and its resource-policy requirements.
- Run required repo checks and applicable process tiers. Complexity has zero
  growth against the pinned gate base: a green base requires a green merge
  check; otherwise compare both measured check outputs and require no worse
  rows or new/regressed diff rows, or deleted rows for still-live functions.
  Never refresh `engdocs/complexity-baseline.json` in this feature.
- If existing facilities cannot express the rule without a new architecture
  decision, request a bounded architect ruling rather than inventing an API.

The mayor's standing publication pause remains: local work and commits only,
no GitHub/fetch/push/PR/deployment until its authorized exit. Branch freshness
used the normal setup with network budget zero against the last fetched base.
Tracker import was a skip-safe no-op because the documented importer is absent.
