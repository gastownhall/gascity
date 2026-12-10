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
gh workflow run rc-gate.yml -R gastownhall/gascity --ref <branch> -f scope=bridge -f bd14-version=v1.4.1-rc.1
```

`bd14-version` is the one knob for the bd 1.4 binary. It sets the bd in every
b-* cell and in c-upgrade, and it is the real bd behind the fake 1.5.0 in the
guard cells. Empty means v1.4.0-rc.4. A new release needs its SHA-256 pins in
`.github/scripts/install-bd-archive.sh` first, or the cells fail at install.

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
| a-control-dolt22 | gc build, bd 1.3.4, Dolt 2.2.0 (input `dolt-floor`) | the proxied drill on the pair v1.5.1 users run today, now that deps.env pins 2.6.0 |
| b-{proxied,direct,embedded,split} | gc build, bd `bd14-version` (v1.4.0-rc.4), Dolt 2.6.0 | init, rig add, doctor, start, create/claim/close, ready, mail, sessions, events, restart and read-back, doctor, stop, sentinel; proxied and split also judge doctor's endpoint payload (below) |
| c-upgrade | gc v1.5.1, then the gc build; bd 1.3.4 + Dolt 2.2.0, then bd 1.4 + Dolt 2.6.0 together | see the upgrade drill below |
| c-upgrade-managed (advisory) | gc v1.3.1, then the gc build; bd 1.3.4 + Dolt 2.2.0, then bd 1.4 + Dolt 2.6.0 together | the gc-managed Dolt upgrade: see below |
| d4-store-ahead | gc build; bd 1.4, then 1.3.4; Dolt 2.6.0 | a store at bd 1.4's schema with bd 1.3.4 back on PATH: `gc start` refuses with `store needs bd >= 1.4`, and bd 1.4 then reads every item back |
| neg-bd-old | bd 1.2.2 | `gc init` and `gc start` refuse with the guard message on a line that names the bd they found (`- bd (found v1.2.2; ...)`), and init writes no store |
| neg-bd-fake-1.5.0 | a bd that reports 1.5.0 and forwards to `bd14-version` | the same as neg-bd-old |
| neg-bd-fake-1.5.0-warn | the same fake bd, `GC_BD_VERSION_GUARD=warn` | init succeeds and `gc init` / `gc start` print the guard warning |

The upgrade drill (`c-upgrade`) runs these phases:

1. Make a city with gc v1.5.1, bd 1.3.4 and Dolt 2.2.0 (`GATE_DOLT_FLOOR`),
   which is what v1.5.1 users run.
2. Swap in the gc build. With the city stopped, take a cold copy of each
   store's `.beads/dolt`: the backup from before bd 1.4 first ran that the
   way back to bd 1.3.x (phase 9) restores.
3. Swap bd and Dolt to 1.4 / 2.6.0 together, as the release notes instruct
   (bd 1.4 refuses Dolt below 2.6.0). From here on Dolt stays on 2.6.0, the
   bd 1.3.4 phases included. Dolt 2.6.0's storage migration is
   forward-only, so 2.6.0 is the Dolt a user who puts bd 1.3.4 back still has.
4. Before any migration, require (WI-4, #9890):
   - `gc start` exits 1 and prints
     `gc start: refusing to start: the beads stores listed above need the operator first`
     (#9899's wording, `GATE_START_REFUSAL`);
   - one guidance row per scope, `city  <path>   schema vN -> vM   <command>`
     and `rig gaterig  <path>   schema vN -> vM   <command>`, whose command
     migrates exactly that scope's store (below);
   - no silent one-way migration (bd 1.4 still reports the store below v74);
   - once registered, the supervisor logs `beads store migration pending`,
     re-checks within about 60s and never logs a STRUCTURAL park.
5. Follow steps 1 and 2 of gc's guidance exactly as printed
   (`migration_guidance.py step1` / `backup`), on the stores gc printed it
   for: phase 4's bd 1.4 checks have opened them, as `gc start`'s check
   opens every operator's store. Step 1 is `gc stop <city>`,
   `gc supervisor stop`, and
   `cd <store> && BEADS_DIR=<store>/.beads bd dolt stop` for each store bd
   serves itself (direct). It must name `gc supervisor stop`: the release
   notes' upgrade step 2 stops a managing supervisor too, so that it does
   not restart a store's Dolt server during the copy. bd's "dolt server is
   not running" counts as stopped. Step 2's `cp -a` cold copies must all
   succeed and must cover every store (`migration_guidance.py
   backup-covers`): each scope's own data dir, or the city's for a rig that
   step 2 says is inside the city copy and whose database really is in the
   city's data dir. Then take the gate's own verified tar backup as a safety
   net. The tar holds every store whatever step 2 printed, so it cannot
   stand in for the coverage check.
6. Run the command gc printed in each scope's row, exactly as printed, with
   the city stopped, or `GATE_MIGRATE_CMD`.
7. Require that every item reads and writes, readers work and doctor is clean.
8. Put bd 1.3.4 back (Dolt 2.6.0 kept) and require that `gc start` refuses
   with `store needs bd >= 1.4` (D4, `GATE_STORE_AHEAD_REGEX`). The old bd's
   own reads and writes after that are recorded, not judged.
9. Go back to bd 1.3.4 the way the v1.5.2 release notes say (#9899): run
   `bd dolt stop` with bd 1.4 in each store's directory, put bd 1.3.4 back,
   and restore each store from the phase 2 copy, the backup taken before the
   upgrade. `gc start` must then start, and every item must read back in the
   state phase 2 left; the restore drops what phases 7 and 8 wrote. The
   release does not promise that bd 1.3.x reads a store bd 1.4 has opened,
   so no phase requires it to without the restore.

Every read-back judges each bead's own `status` and `assignee`, parsed from
bd's JSON (`bead_state.py`), never a grep of the log. The open item must read
open, the closed one closed and the rig's open. The claimed one must read
`in_progress` and assigned to `gate-worker`; in c-upgrade, phase 2 closes it
as its assignee, so from then on it must read closed and still assigned.

`c-upgrade-managed` runs the same upgrade over gc's managed Dolt sql-server
(`dolt_mode: server`, `dolt.auto-start: false`), which only a pre-journal gc
creates. gc v1.3.1 makes the city and the gc build adds the rig, as the
acceptance suite's M5 shape does. Under bd 1.4, `gc start` must refuse and
route both scopes through `gc bd --city <city> [--rig <name>] migrate schema`
(`rows --via-gc`). Step 2 must back the rig up inside the city's data dir
copy (`(rig gaterig's database is inside the city copy ...)`, no copy of the
rig's own `.beads/dolt`), and the rig's `dolt_database` must really be in the
city's data dir. The drill follows steps 1 and 2 as printed, the `gc bd`
commands gc printed migrate the scopes, and every item must read and write
back. The cell is advisory until its legacy fixture has a green run.

The row check (`migration_guidance.py rows`) judges the command gc printed;
it does not re-derive one. `cd` alone does not name a store: an agent's shell
exports `BEADS_DIR`, `GC_CITY` and `GC_RIG`, and bd and `gc bd` rank them above
the working directory (#9892). So a row's command must have one of these
shapes, naming its own scope:

| scope mode | command |
| --- | --- |
| proxied, split, embedded | `cd <root> && BEADS_DIR=<root>/.beads bd migrate schema`, with bd from PATH or the city's pinned bd by its path |
| direct, or gc-managed Dolt | `cd <city> && gc bd --city <city> migrate schema`; a rig adds `--rig <name>` |
| syncs with a Dolt remote | the same plus `--force`, on ONE clone only |

It sets nothing else (no `BD_ALLOW_*`, no `BD_IGNORE_SCHEMA_SKEW`) and runs
`migrate schema`, never bare `bd migrate`, which bd 1.4 refuses in proxied
mode. The drill then runs each row's command as printed
(`migration_guidance.py command`), so it migrates with the text an operator
runs; a row the check rejects is not run.

The sentinel (`handshake_sentinel.py`) watches the loopback interface. It
fails a cell when any connection to a BDPROXY1 data port (a `proxy.pid` with
`control_proto >= 1`) has any of these shapes:

- its first client bytes are not `BDPROXY1 `;
- it sits silent until the proxy closes it, which is how a plain MySQL client
  waits for a greeting;
- it sits silent for at least `--silent-client-secs` (1s) and then the client
  closes it. This is a MySQL client whose own budget is shorter than the
  proxy's 5s, such as gc doctor's 2s probe. A bare TCP liveness dial closes at
  once and is only reported.

A dial the kernel refuses made no connection, so it is only reported
(`refused`): the client's SYN is answered with a RST and no SYN-ACK, because
nothing listens on the port any more. A RST after the proxy's SYN-ACK, or
one whose SYN the capture lacks, still fails the cell.

A connection's client is the side that sent its SYN. The kernel can hand a
retired proxy's data port to a later client as its source port, so a judged
port can sit on either side of a connection. The proxy's replies to such a
client belong to the client's connection, not to a phantom one to the retired
port. Only a connection whose SYN the capture lacks is oriented by its judged
port.

When the kernel reuses a four-tuple, each connection on it is judged on its
own. A client SYN starts a new connection when the previous one closed or
carried data, or when the SYN has a new ISN. So a later valid handshake never
hides an earlier foreign one.

A port's role lasts only as long as the `proxy.pid` record that gave it. The
cell polls every `proxy.pid` about once a second, and the kernel can hand a
freed port to a later proxy as its data or control port. One capture can
therefore hold a port as a bd 1.3 data port, a BDPROXY1 data port and a
control port in turn. Each connection is judged against the record that held
its port at the connection's first packet, which is the record the poll saw
both before and after that packet. When two such records name the port, the
later one holds it, because a killed proxy leaves its `proxy.pid` behind.
Near a hand-over, no record was seen on both sides of the packet. There the
connection is judged when any record seen within `--poll-slack-secs` (5s)
made the port a BDPROXY1 data port, so the check fails closed. Connections no
record covers are counted as `not_judged`.

The wire is not the only witness. On a bd 1.4 proxied or split city,
`doctor_endpoint.py bdproxy1` reads gc doctor's own `beads-store` payload
(`results[].payload.endpoint`) from the running and restart doctor runs. It
requires a live endpoint with `control_proto: 1` and no `probe` field (WI-3).
The bd 1.3.4 proxied controls record the endpoint without judging it.

## Doctor's cold-start order check

Every "doctor is clean" step (`run-cell.sh doctor_clean`) goes through
`lib.sh doctor_with_order_retry`. gc doctor's `order-firing-current` check
goes blocking when an order that has never fired is overdue by 1.5x its
interval. Right after `gc start` the supervisor has not ticked every order
yet. In direct mode (bd serves its own Dolt) a tick is slow, so the check is
red in short windows, seen at about 45s to 115s after start, and then clears.
This is a pre-existing false positive. v1.5.1 behaves the same way.

When doctor exits 1 and `doctor_retry.py classify` finds that
`order-firing-current` is the only blocking failure, the gate does this:

1. Records the attempt as `gc-doctor-<suffix>-stale-order-<n>`
   (`info`/`observe`) and keeps its log.
2. Waits `GATE_DOCTOR_RETRY_PAUSE` seconds and runs the full doctor again.

`gc-doctor-<suffix>` is judged on the last run. These cases fail the step:

- Any other blocking failure, including one next to a stale order.
- A report whose `blocking_failed` count disagrees with its results.
- Any exit code other than 0 or 1.
- `order-firing-current` still stale when the next pause would pass
  `GATE_DOCTOR_RETRY_BUDGET` seconds after the first attempt.

`test_doctor_retry.py` replays real doctor logs from `testdata/doctor`.

## Advisory cells

An advisory cell never blocks the gate. Its matrix entry carries
`advisory: true`, which sets the job's `continue-on-error`, and its
`cells.json` entry carries `"advisory": true`, so the summary ignores its
verdict. `test_summarize.py` fails when the two lists disagree. Today the only
advisory cell is `c-upgrade-managed`.

## Knobs

These are workflow inputs on `bd-bridge-gate.yml`, or env vars for
`run-cell.sh`:

- `GATE_BD_CONTROL`, `GATE_BD_NEXT`, `GATE_BD_OLD`, `GATE_BD_FAKE_VERSION`:
  the bd versions. `GATE_BD_NEXT` is the workflow input `bd-next`, which RC
  Gate fills from `bd14-version`.
- `GATE_DOLT_NEXT`: the Dolt version for the bd 1.4 cells.
- `GATE_DOLT_FLOOR`: the Dolt for `a-control-dolt22` and the Dolt `c-upgrade`
  and `c-upgrade-managed` start on (input `dolt-floor`, default 2.2.0).
- `GATE_GC_LEGACY_VERSION`: the pre-journal gc release that makes the
  `c-upgrade-managed` city. The default is v1.3.1, and each release needs its
  SHA-256s in `lib.sh` `gc_release_sha`.
- `GATE_GUARD_REGEX`: the refusal text the version guard must print. The
  default is WI-1's wording, `this gc supports bd >= 1\.3\.0 and < 1\.5\.0`.
- `GATE_GUARD_WARN_REGEX`: the warning WI-1 prints under
  `GC_BD_VERSION_GUARD=warn`.
- `GATE_MIGRATION_GUIDANCE_REGEX`: the migration guidance gc must print.
- `GATE_STORE_AHEAD_REGEX`: the refusal `gc start` must print over a store
  that is ahead of bd 1.3. The default is `store needs bd >= 1\.4`.
- `GATE_MIGRATE_CMD`: one command, run in the city, that replaces the
  per-scope commands. When it is empty, the drill runs the command gc printed
  in each scope's row.
- `GATE_MIGRATE_FORCE_SCOPES`: comma-separated scope labels (`city`,
  `rig <name>`) whose database syncs with a Dolt remote, so gc's command for
  them must carry `--force`. For example, `city,rig gaterig`. A label holds a
  space, so do not put spaces around the commas. The gate's own scopes have
  no remote, so the default is empty.
- `GATE_SUPERVISOR_WAIT`: how long c-upgrade waits for the supervisor's first
  re-check, in seconds. The default is 150.
- `GATE_DOCTOR_RETRY_PAUSE`, `GATE_DOCTOR_RETRY_BUDGET`: the pause between
  doctor runs and the total budget, in seconds, for the cold-start
  `order-firing-current` retry (see above). The defaults are 20 and 240.

Harness self-test, which needs nothing but python3 and bash. It reads files
outside this directory (gc's pinned refusal line in
`cmd/gc/bd_version_range_test.go`, gc's migration guidance golden in
`cmd/gc/beads_schema_migration_test.go`, the gate workflow), so run it in a
full checkout, from the repository root:

```sh
python3 -m unittest discover -s scripts/gate-bd-bridge -p 'test_*.py'
```
