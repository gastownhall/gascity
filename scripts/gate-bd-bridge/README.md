# bd bridge gate (gc v1.5.2)

The release gate for a gc that links beads 1.3.x but has to run under the bd
CLI 1.3.x and 1.4.x. The cells are black-box drills over real, SHA-256-pinned
binaries. They start real Dolt servers and bd proxies, so run them in CI only.
Never run them on a shared host.

## Running it

Dispatch RC Gate on the ref under test:

```sh
gh workflow run rc-gate.yml -R gastownhall/gascity --ref <branch> -f scope=bridge
gh workflow run rc-gate.yml -R gastownhall/gascity --ref <branch> -f scope=full -f bd-version=v1.3.4
```

- `scope=bridge` runs only the cells below.
- `scope=full` runs the legacy RC Gate plus the cells. Acceptance B always
  installs bd v1.3.1 for the split-storage rc1 half
  (`GC_ACCEPTANCE_SPLIT_RC1_BD_BIN`, required once the pinned bd is 1.4). Cell A, the full existing
  suite on bd 1.3.4, is the legacy jobs with `bd-version=v1.3.4`. `ci_parity`
  keeps ci.yml's own pin.
- `scope=legacy` runs the old gate unchanged.

Each cell uploads `bridge-cell-<id>`, which holds:

- `cell.json`, the verdict
- `steps.jsonl`, one line per step
- `logs/NN-<step>.log`, the full command output
- `loopback.pcap` and `sentinel.json`

The summary job uploads `bridge-matrix-summary`, which holds
`matrix-summary.{md,json}`.

## Cells

| id | binaries | covers |
| --- | --- | --- |
| a-drill-{proxied,split,direct,embedded} | gc build, bd 1.3.4, Dolt from deps.env | the drill's control |
| b-{proxied,direct,embedded,split} | gc build, bd 1.4.0-rc.4, Dolt 2.6.0 | init, rig add, doctor, start, create/claim/close, ready, mail, sessions, events, restart and read-back, doctor, stop, sentinel |
| b-dolt-pinned (advisory) | bd 1.4 on deps.env Dolt | shows whether the Dolt pin must move (bd 1.4 needs 2.6.0+ outside embedded mode) |
| c-upgrade | gc v1.5.1, then the gc build; bd 1.3.4, then 1.4 | see the upgrade drill below |
| neg-bd-old | bd 1.2.2 | `gc init` and `gc start` refuse with the guard message, and init writes no store |
| neg-bd-fake-1.5.0 | a bd that reports 1.5.0 and forwards to rc.4 | the same as neg-bd-old |
| neg-bd-fake-1.5.0-warn | the same fake bd, `GC_BD_VERSION_GUARD=warn` | init succeeds and `gc init` / `gc start` print the guard warning |

The upgrade drill (`c-upgrade`) runs these phases:

1. Make a city with gc v1.5.1 and bd 1.3.4.
2. Swap in the gc build.
3. Swap bd and Dolt to 1.4 / 2.6.0.
4. Before any migration, require:
   - gc guidance that names the migration for every scope;
   - no silent one-way migration (bd 1.4 still reports the store below v74);
   - bd 1.3.4 still reads every item.
5. Take a verified tar backup.
6. Run `bd migrate schema` for each scope, or `GATE_MIGRATE_CMD`.
7. Require that every item reads and writes, readers work and doctor is clean.

The sentinel (`handshake_sentinel.py`) watches the loopback interface. It
fails a cell when any connection to a BDPROXY1 data port (a `proxy.pid` with
`control_proto >= 1`) has either of these shapes:

- its first client bytes are not `BDPROXY1 `;
- it sits silent until the proxy closes it, which is how a plain MySQL client
  waits for a greeting.

## Knobs

These are workflow inputs on `bd-bridge-gate.yml`, or env vars for
`run-cell.sh`:

- `GATE_BD_CONTROL`, `GATE_BD_NEXT`, `GATE_BD_OLD`, `GATE_BD_FAKE_VERSION`:
  the bd versions.
- `GATE_DOLT_NEXT`: the Dolt version for the bd 1.4 cells.
- `GATE_GUARD_REGEX`: the refusal text the version guard must print. The
  default is WI-1's wording, `this gc supports bd >= 1\.3\.0 and < 1\.5\.0`.
- `GATE_GUARD_WARN_REGEX`: the warning WI-1 prints under
  `GC_BD_VERSION_GUARD=warn`.
- `GATE_MIGRATION_GUIDANCE_REGEX`: the migration guidance gc must print.
- `GATE_MIGRATE_CMD`: the hotfix's own migration command. For example,
  `gc beads migrate --all --yes`. When it is empty, the drill runs the
  documented bd steps.

Harness self-test, which needs nothing but python3:

```sh
python3 -m unittest discover -s scripts/gate-bd-bridge -p 'test_*.py'
```
