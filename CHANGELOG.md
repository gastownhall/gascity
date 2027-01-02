# Changelog

All notable changes to Gas City will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- **gc commands keep using the controller's storage containment check while a
  Beads Cloud work store is refusing or timing out reads.** When the
  controller's recheck fails only because the work store answered 503 or 429,
  or did not answer in time, a gc command still accepts the controller's last
  serving check, for up to the same ten minutes from when that check ran.
  When gc retried the read until it gave up, the last failure decides, not
  the time spent retrying. Before, such a command ran the whole check itself
  against the same struggling store. Any other recheck failure (for example a
  refused or reset connection, a cut-off reply, an unreachable host or a
  failed name lookup, retried or not), a local work store, and
  `GC_STORAGE_CONTAINMENT_LEASE=off` behave as before.

- **The v2 reconciler's orphan release and stranded-claim detection keep
  running while a store's Ready read fails.** When the only reads that failed
  in a pass were the assigned-work Ready probes, which name no session holders,
  the pass's summary was partial and orphan release and the stranded-claim
  detector skipped it, so work assigned to a dead session stayed assigned for
  as long as the store's Ready kept failing. They now run over such a summary
  when the session census is complete and every other read behind the release
  (the in-progress, raw open and cached open lists of every store the
  collection reads) answered cleanly. The work ladder, nudges, scaling and
  holds still treat the summary as partial.

- **The v2 demand repairs keep repairing routes while a store's Ready read
  fails.** The external-reads lane skipped its whole demand repairs step while
  any work store's demand read was failing, so a store whose unfiltered Ready
  kept failing (a long dependency check under load) also stopped the
  legacy-route and slot-suffix migrations and the control-dispatcher route
  repair, with its `control.dispatcher_scope_gap` events, though those read
  only the open lists. The step now waits only on the open lists, and its
  assigned-work half, which also reads Ready, runs only while every demand read
  answers. The step takes the reads of a store the lane reads from the lane's
  latest recording when that read started after the step's last run, and never
  re-reads such a store's Ready itself; a store served from an exact cache
  (SQLite) is read as before.

- **A full scan of a Dolt store gc reads itself leaves closed beads out
  again.** The bead cache's prime and reconcile, the order dispatcher's
  open-work index, the worktree reaper and several `gc doctor` checks scan a
  store for every bead that is not closed. gc 1.5.3 left the closed ones out
  in the query. Since the native store moved to the beads library's read role,
  gc read the whole ledger and dropped them itself, so each scan grew with the
  store's closed history. The query names the exclusion again, on a store gc
  opens itself through the linked beads library. The beads and their order are
  unchanged. Beside 16,000 closed beads, a scan of 500 active ones takes about
  18 ms instead of 340 ms (Dolt 2.6.0). Listings that filter by a key, name a
  status or carry a limit read as before, and so do stores read through the bd
  CLI, DoltLite and SQLite stores.

- **Each v2 demand repairs run reads a store's open list once.** Its two
  collections each read the live open list of every store they share, so a
  store both of them read was read twice per run. The second collection now
  reuses the first one's good read when the repairs between them wrote nothing,
  and reads live again after any write.

## [1.6.2] - 2027-01-01

Gas City 1.6.2 is a patch release on 1.6.1. Its main fix is for Claude Code
2.1.340 and later: gc took an open permission prompt, question or plan
approval for an idle session and typed its next message into it, so a
permission prompt could run the command it was holding back. gc now
detects those dialogs, shows them as pending and does not type into them
(see Security). It also fixes a Linux Homebrew upgrade refusal, a wait of up
to an hour after a schema migration, a `gc start` that left a rig unserved
without saying so, and build workflows that closed as skipped right after
their drain (see Fixed). The store schema is unchanged, and bd 1.5.1 stays
the pinned bd.

### Upgrading Notes

- **Linux Homebrew: run `gc supervisor install --force` once after this
  upgrade.** If the supervisor service was written by gc 1.6.1 or earlier,
  the first `gc start` after upgrading to 1.6.2 still refuses with "refusing
  to hand the city to a supervisor running a different gc installation",
  because the service names the old keg. Run `gc supervisor install --force`,
  then `gc start`. The service then runs Homebrew's `opt/gascity/bin/gc` link,
  and later upgrades need no extra step (see Fixed).

### Fixed

- **On Linux the supervisor service runs a Homebrew gc through Homebrew's
  stable link, so `gc start` no longer refuses after `brew upgrade gascity`.**
  On Linux gc sees the resolved path of the binary it runs, so the service
  recorded a Homebrew gc's versioned keg,
  `<prefix>/Cellar/gascity/<version>/bin/gc`, and after every upgrade
  `gc start` refused with "refusing to hand the city to a supervisor running
  a different gc installation" until you ran `gc supervisor install --force`.
  After `~/.local/bin/gc` and `$GOPATH/bin/gc`, as before, the service now
  records the formula's `<prefix>/opt/gascity/bin/gc` link, or else the
  prefix's `bin/gc` link, when it leads to the running gc. A gc that runs
  from outside every `PATH` directory, reached through some other link, is
  recorded as the first `gc` on `PATH` that leads to it; the resolved path
  is kept only when nothing does. After an upgrade the recorded link leads to
  the new gc, so `gc start` restarts the supervisor on it, as for any
  in-place upgrade. A service written by an earlier gc still names the old
  keg, so the first `gc start` after upgrading refuses once more: the fix it
  names (`gc supervisor install --force`, or `gc supervisor stop --wait` then
  `gc start` when the upgrade removed the old keg) rewrites the service with
  the stable link (#10488).

- **`gc hook --claim` no longer retires a workflow as skipped right after the
  workflow's own drain.** A drain works the members of the convoy its
  workflow root's `gc.input_convoy_id` names, so after a successful drain
  every member of that convoy is closed. The claim-time check added in 1.6.0
  (#6475) read that as input work finished elsewhere: the next claim closed
  the root and its open steps with `gc.outcome=skipped` and the close reason
  "hook --claim: input convoy work already terminal; nothing to do" before the
  stages after the drain ran, and the source bead stayed open. Every
  `build-basic` run stopped this way after its implementation drain, as did
  the other builds that extend `build-base`, whose decompose stage points
  `gc.input_convoy_id` at the implementation convoy it creates, and
  `implement`, which drains the convoy it was launched on. A convoy that one
  of the workflow's own drains took no longer counts as finished input, nor as
  purged input (#8954) when the city later deletes it or its members. A drain
  takes its convoy when it starts expanding it, and still counts if it then
  fails or finds every member already closed. Input that none of the
  workflow's drains took still retires the workflow: input another workflow
  drained, and input already terminal at a claim made before the workflow's
  own drain started.

- **`gc start` and `gc doctor` name a rig whose database bd refuses.** After
  an upgrade, a rig behind bd's proxy (the default) whose database the pinned
  bd refused to open (one that bd 1.3 left at v66, under bd 1.5) was left
  unserved while the city started, as documented, but `gc start` exited 0 with
  no `bd schema:` line for it, and the `bd-schema` check of `gc doctor` warned
  that the pinned bd had reported nothing about the database. Only the
  supervisor log said that the rig was left unserved, with its steps. bd's
  refusal is now recorded as its warnings are, so `gc start`, `gc reload` and
  the `bd-schema` check of `gc doctor` print the rig's `bd schema:` line with
  the steps that migrate it. The start still succeeds and leaves the rig
  unserved until it is migrated. The upgrade page says so (#10456).

- **The supervisor re-checks a city every minute again while bd refuses a
  database that waits for a migration.** After `bd migrate schema`, a
  server-mode city whose start bd had refused kept failing with the old
  `schema version mismatch` error for up to an hour: since 1.6.0 the
  supervisor parked every such failure as a structural init failure, because
  the 60-second re-check of gc 1.5.2 (#9890, #9897) was never carried into
  1.6. It is back, and reads bd 1.5's words as well as bd 1.4's: a city whose
  database bd refuses until an operator migrates it (the read refusal, the
  consent refusal, and the remote-migrate gate's refusal to auto-apply a
  migration to a shared server or remote-backed database), or whose bd 1.4
  refuses a database a bd 1.5 migrated, is re-checked every 60 seconds, so a
  migrated city starts at the first check after its migration. The supervisor
  log names the pending migration once, then each next check. A schema a
  gateway server owns, a database past the beads library gc links, and an
  older skew still wait an hour, and a changed bd binary still retries the
  city at once. The server-mode steps in "Upgrading an Existing City" say so
  (#10461).

### Security

- **Text gc sends to a session on Claude Code 2.1.340 or later no longer
  answers its permission prompt, question or plan approval.** Claude Code
  2.1.340 reordered the key hints in its dialog footers, later releases draw
  them in lower case, and a narrow pane wraps them or cuts them down to "esc
  to cancel". gc no longer recognized these dialogs, so it took the session
  for idle and typed the next message into the open dialog: a permission
  prompt took the Enter as "1. Yes" and ran the command it was holding back,
  and a question took the message as its answer. The session showed no
  pending interaction, and gc reported the message as delivered. gc now reads
  the new footers and question pages whose options have scrolled out of view.
  A plan approval, and any other dialog gc still cannot read whose footer
  offers "esc to cancel", is reported as a question to answer in the
  terminal; dialogs that offer "enter to confirm" are left to gc's
  dismissers, as before. The dialog shows as the session's pending
  interaction again, an immediate nudge is refused, and a wait-idle nudge
  waits until the dialog is answered. A permission prompt too tall for its
  pane can only be denied, and a question whose free-text field has focus
  must be answered in the terminal (#10190, #10425).

## [1.6.1] - 2026-12-30

Gas City 1.6.1 is a patch release on 1.6.0. It fixes the root-password race
that bd 1.5.1 fixes: a proxied-server workspace that bd opened under two HOMEs
at once could lose its Dolt root password, after which every bd command on it
failed. gc now links the beads 1.5.1 library and pins bd v1.5.1, and
convergence gate, trigger and check scripts run with the supervisor's `HOME`,
so the bd processes a city runs share one root binding key. Everything else is
as in 1.6.0, and the store schema is unchanged.

### Upgrading Notes

- **Upgrade gc and every bd that opens the city's stores together.** gc 1.6.0
  builds in beads 1.5.0 and opens stores in process, so, like any bd from
  1.4.1 through 1.5.0, it does not take bd 1.5.1's new lock and can still
  replace the password while a bd 1.5.1 uses the store. Until every
  participant runs gc 1.6.1 or bd 1.5.1, run them all under the same `HOME`,
  or give them one root binding key as bd's
  [1.5.1 upgrade notes](https://github.com/gastownhall/beads/blob/v1.5.1/CHANGELOG.md#upgrade-notes)
  describe. Make sure the supervisor's `PATH` finds the new gc and bd first,
  as the 1.6.0 notes describe. Coming from 1.6.0, no store migration is
  needed.

- **A workspace that is already locked out needs bd's manual recovery.** Every
  bd command on it fails with "the server refuses root both with the password
  stored in root_password and with an empty one". Run `gc stop`, then the
  steps in bd's
  [1.5.1 upgrade notes](https://github.com/gastownhall/beads/blob/v1.5.1/CHANGELOG.md#upgrade-notes):
  `bd dolt stop`, move `.beads/dolt/.doltcfg/privileges.db` aside, then run
  `bd dolt secure-root` and one bd command, both under the supervisor's
  `HOME`. Start the city again only once gc and every bd that opens the store
  are upgraded, or share one key.

- **A bd 1.5 build you accepted with `gc storage vouch-bd --override` must
  now report bd 1.5.1 or later.** The pinned bd 1.5 build is now bd 1.5.1
  (inventory `bd-1.5.1`, which replaces `bd-1.5.0`). An override record still
  admits its build when the build reports 1.5.1 or later: gc judges it
  against bd 1.5.1, and the record needs no change. A build that reports a
  version below 1.5.1 and whose commands differ from bd 1.5.1's is refused,
  and no override can admit it: rebuild it from bd 1.5.1 or later, then run
  `gc storage vouch-bd --override` for the new build. bd 1.5.0, 1.5.0-rc.3
  and 1.5.0-rc.2 are still admitted as exact matches of the pinned bd 1.5.1
  command tree. Overrides are new in 1.6.0.

- **A gate, trigger or check script that used `$HOME` to find the city must
  use `$GC_CITY_PATH`** (see Fixed). Scripts now see the files under the
  supervisor's `HOME`, as agents and orders do, so a token command a gate runs
  can read `~` too.

### Fixed

- **gc links the beads 1.5.1 library and pins bd v1.5.1** (the installer, the
  k8s agent image and the integration lanes), which fixes a race in how bd
  re-binds a proxied-server workspace's Dolt root password (beads#9063). bd
  1.5.1 changes no command, flag or help text, so a split city's `gc bd`
  judges it against the same command tree, now pinned as inventory
  `bd-1.5.1`, and bd 1.5.0, 1.5.0-rc.3 and 1.5.0-rc.2 are still admitted as
  exact matches of the pinned bd 1.5.1 command tree.

- **Convergence gate, trigger and check scripts run with the supervisor's
  `HOME` instead of the city directory, so a proxied store no longer gets a
  second bd binding key.** A script now gets the `HOME` of the process that
  runs it, the same `HOME` gc gives agents: the supervisor's for gates and
  triggers, the control dispatcher's for ralph check scripts, and your shell's
  for `gc converge test-gate`, `gc converge test-trigger` and the `gc doctor`
  gate probe. With `HOME` set to the city, a `bd` or `gc` the script ran kept
  bd's per-user state under the city, including a second root binding key in
  `<city>/.beads/private/` beside the supervisor's in `~/.beads/private/`. bd
  then re-bound the store's `root_password` between the two keys, and with bd
  1.5.0 two re-binds at once could lose it: every `bd` call on that store then
  failed with "the server refuses root both with the password stored in
  root_password and with an empty one" until it was recovered by hand. The rest
  of the script's environment is still an explicit whitelist, but the script
  now sees the files under that `HOME` (git, ssh and other tool
  configuration), as agents and orders already do. A script that used `$HOME`
  to find the city should use `$GC_CITY_PATH`. Only a supervisor with no
  `HOME` at all still gives scripts the city directory.

- **Convergence gate, trigger and check scripts inherit the supervisor's
  telemetry opt-outs and XDG directories.** A script now gets
  `BD_DISABLE_METRICS`, `BD_DISABLE_EVENT_FLUSH`, `DO_NOT_TRACK`,
  `DOLT_DISABLE_EVENT_FLUSH`, `GC_DISABLE_USAGE_METRICS`, `XDG_CONFIG_HOME`
  and `XDG_STATE_HOME` when the process that runs it sets them, and so does the
  `gc doctor` gate probe. The `bd`, `dolt` and `gc` a script runs no longer
  send usage metrics the supervisor opted out of, and its `bd` does not
  write bd's metrics defaults into the supervisor's `~/.config/bd/config.yaml`
  when the supervisor opted out in its environment or in a bd user config under
  `XDG_CONFIG_HOME`.

## [1.6.0] - 2026-12-30

### Upgrading Notes

- **After upgrading, make sure the supervisor's `PATH` finds the new gc and bd
  first.** The supervisor service puts `~/.local/bin` and `~/bin` ahead of
  your shell's `PATH`, and `gc start` rewrites the service unit, so editing
  the unit's `PATH` does not last. If an older gc binary comes earlier there
  (for example a `~/.local/bin/gc` symlink), the orders this release runs
  call that older binary. They then fail with errors such as `unknown flag:
  --check-budget`, and split-city `gc bd` commands are refused. If an older
  bd comes earlier there (for example one an earlier install script put in
  `~/.local/bin`), `gc start` fails with `bd (found v1.3.4; this gc supports
  bd >= 1.4.0 and < 1.6.0)`. Upgrade or remove the older binary, or point
  the symlink at the new one. Sessions that kept running across the upgrade
  keep the `GC_BIN` and `BD_BIN` they started with until they respawn.

- **If `gc start` refuses with "refusing to hand the city to a supervisor
  running a different gc installation", run `gc supervisor install --force`
  with the new gc, then `gc start`.** The supervisor keeps running across
  `gc stop`, and its service runs the gc it was installed from. On Linux that
  is usually the binary's resolved path, so an upgrade that puts the new gc at a
  different path, such as a Homebrew upgrade, whose path names the version,
  leaves the service on the old binary. `gc supervisor install --force`
  repoints the service at the new gc and restarts it; it serves every city
  registered on the machine.

- **`dolt-remotes-patrol` now fails on proxied scopes whose remote had already
  diverged.** `gc dolt sync`, which the `dolt-remotes-patrol` order runs, now
  checks bd-owned proxied scopes instead of skipping them. Earlier builds
  printed "nothing to do" for those scopes and reported success while their
  remotes went stale. A database whose remote had already diverged now fails
  the patrol with `diverged (N ahead / M behind) — manual reconcile`, on each
  run until it is reconciled. This is existing divergence that is now visible,
  not a regression. Decide which side to keep and reconcile it by hand; gc
  never pushes a diverged database without `--force`.

- **A config that writes both the unrestricted mode and a restriction no longer
  loads, and a restriction written alone replaces the unrestricted default.**
  This covers the claude, codex, gemini, grok and antigravity harnesses
  (antigravity's mode, not its `sandbox`), and a setting written as an option or
  as a CLI flag, for a provider or an agent. Two that cannot both hold are now a
  config error that names both and where each is written:
  `permission_mode = "unrestricted"` (or its flag) beside a `sandbox` or an
  approval policy that asks, or a codex `sandbox` beside a mode that passes
  another one, such as `auto-edit`. Before, such a session ran unrestricted or
  did not start.
  An agent's permission option that has no effect, because the option does not
  take the value or the provider does not have it, is a config error too, for
  every provider. Before, the agent launched without it after a warning, and a
  mistyped `sandbox` ran unrestricted. Only a value that restricts nothing, such
  as `permission_mode = "unrestricted"` on a provider without modes, still
  launches with the warning. A permission default in a config's own
  `options_schema` counts as written: a copy of claude's built-in
  `permission_mode` block, whose default is `auto-edit`, now launches that mode
  instead of the unrestricted one, and asks for what it does not cover. A
  `start_command`, and an agent's own `resume_command`, still run exactly as
  written, but one that leaves out a restriction written for the agent, such as
  `--sandbox read-only`, is a config error; before, the restriction was dropped.
  So is a provider's `resume_command` that names another permission than the
  options do, with which a session resumed with other access than it started
  with, and a restriction beside a command line that gc does not read (see the
  next entry). The error refuses the whole config,
  not one agent: a running city keeps the config it has, and `gc` commands that
  read the file fail until it is fixed, so run `gc config show --validate` with
  the new binary before you restart a city on it. To keep the restriction,
  remove the unrestricted mode: `option_defaults = { sandbox = "read-only" }`
  alone launches `codex --ask-for-approval never --sandbox read-only`. To run
  unrestricted, remove the restriction, or lift a sandbox that a base provider
  writes with `sandbox = ""`. Session options follow the same rule: the API
  refuses a create or a mode change that contradicts the config, and a session
  whose stored options contradict it, ask for a permission the provider no
  longer offers or cannot be read does not start again until that is corrected.
  A restriction that the built-in default used to override now holds, and its
  sessions restart once after the upgrade: check that the agent can still do its
  work under it. With the T3 bridge, which runs every session with full access,
  such an agent no longer starts.

- **A restriction beside a command line that gc does not read is a config
  error.** gc reads a `command`, `acp_command`, `resume_command` or
  `start_command` of plain words: one command, or several joined by `;` or `&&`
  of which only the last runs the harness, in bare words, `'...'` and `"..."`,
  with `$NAME` at most. A launch adds its flags there and leaves the rest of the
  text alone; before, `gc session new` and the API put `&&` and `$HOME` in
  quotes, and `cd src && codex` did not start. A line with anything else in it
  (a pipe, a redirect, a comment, a line break, `$(...)`), one with a `--` behind
  a launcher (`aimux run codex -- ...`) and a script for `sh -c` run as written
  with the added flags behind them, as before. New is that
  nobody can restrict a session beside such a line, with an option, in `args` or
  on the agent, because gc cannot tell whether the harness would get the flag.
  The error says what in the line it does not read. Write a plain line, such as
  `cd src && codex` for `sh -c 'cd src && codex "$@"' codex`, or write the
  restriction into the line and nowhere else:
  `command = "codex -s read-only -a never 2>>log"`, and the same flags in the
  `resume_command` and the `acp_command`. gc then adds no permission flag of its
  own, so without `-a never` codex would stop to ask. Neither does it take a flag
  out of such a line: one with a `--model` of its own gets a second one behind it
  from a `model` option, which a CLI may refuse. In `claude -- hello` the flags
  now go in front of the `--`, behind which they were part of the prompt, and a
  line break at the end of a `command` no longer cuts them off. The unrestricted
  default is one of them: a session that had the CLI's own mode because of either
  now runs unrestricted, unless somebody restricts it.

- **A step's permission option no longer changes what the config writes, and a
  mistyped one no longer starts an unrestricted session.**
  `opt_permission_mode` and `opt_sandbox` metadata on a bead may set a
  permission only where the config writes none. A bead whose value differs
  from what the config writes, or has no effect (the option does not take it,
  or the provider has no such option), gets no session: it is labeled `human`,
  with the reason in `gc.launch_refused`, and leaves dispatch until somebody
  corrects it and removes the label. Before, the bead's value won over the
  config, and one without effect was skipped. Other `opt_*` values are skipped
  as before. The options are read when a session launches, so a session that
  already runs keeps its flags whichever bead it claims. A session that the
  controller starts again now takes the permission options of every bead it has
  claimed, in a rig's store as in the city's (its other options come from one of
  them, as before), and does not start while two of them name different values
  for one permission, or while its trigger bead, the city's store or the store
  of its own rig cannot be read. Before, it started without them. Another rig's
  store that does not answer is logged by name and stops no start; the
  permission options of the session's last launch then hold on. A session that
  is started again in another way (`gc session attach`, a message, the API)
  keeps the permission options of its last launch too, where it used to come
  back without them.

- **gc links the beads 1.5 library (release/1.5.0, v1.5.0), and CI,
  the k8s agent image and the pinned installer move to bd v1.5.0.** The
  linked library's schema is v75/32 (main and ignored migration lanes), up
  from v74/31 for beads 1.4 and v66/26 for the beads 1.3 library gc 1.5.x
  linked. Beads 1.5's new migrations (main 0075 and ignored 0032) add no
  table or column: they record, then run, a one-time recompute of
  `is_blocked` (gastownhall/beads#7037). bd 1.5 never migrates an existing
  store without explicit consent: on a store a bd 1.4.x or 1.3.x left behind,
  a bd 1.5 write refuses until an operator consents with bd 1.5. Reads keep
  working on server-mode and proxied stores while the store has every column
  bd reads; an embedded store refuses reads too. What bd prints depends on the
  store: an embedded store says bd "no longer migrates a database without
  explicit consent", while gc's server-mode and proxied stores print bd's
  shared-server or remote-migrate gate. Upgrade every bd that shares a store
  together, then consent once per store with `bd migrate schema`, or with
  the form bd asks for: a proxied-server store, gc's default, needs
  `bd migrate schema --force` with its clients stopped (`gc stop`, the
  command, then `gc start`). That is one-way: back up first with the bd you
  have now, and afterwards a bd 1.4.x refuses the store. See bd's
  [upgrade guide](https://github.com/gastownhall/beads/blob/v1.5.0/docs/getting-started/upgrading.md#database-migrations)
  and the [v1.5.0 upgrade notes](https://github.com/gastownhall/beads/blob/v1.5.0/CHANGELOG.md#upgrade-notes)
  for every consent form and for stores shared by several clients. gc does
  not migrate such a store itself: a store a bd 1.4.x created stays at
  v74/31, and gc's native store declines it and serves it through the city's
  bd. The one consent gc's own store open can carry, under
  `beads.allow_schema_behind_migrate`, never crosses a beads series. Do not
  export `BD_ALLOW_MIGRATE` or `BD_ALLOW_REMOTE_MIGRATE` where gc runs. The
  library also refuses a server-mode open of any `dolt sql-server` older than
  2.6.0, including external servers gc does not manage: upgrade such a server
  to Dolt 2.6.0 or newer and restart it. A gc-managed server started by an
  older Dolt keeps running it until `gc stop` and `gc start`. A split city's
  `gc bd` now also runs bd 1.4.0, 1.4.1, 1.4.2 and 1.5.0, and later
  bd 1.5.x and 1.4.x builds as described below. Until they are
  vetted it refuses there bd 1.4's `versions`, 1.4.1's `dolt secure-root`,
  bd 1.5's new `auth`, `bdp`, `call`, `pull`, `reflect`, `asbuilt`, `stdlib`,
  `remote` and `disconnect` commands, and both ways bd 1.5 sends one command
  to a named service: the global `-R`/`--remote` wherever it appears, and a
  qualified `//NAME/ID` operand of `show`, `update`, `close` or `delete`.
  `auth login` and `remote login` are also refused because they can wait on
  terminal input (a credential helper's prompt, a token on stdin) that no
  agent session answers. bd 1.4.1 and later set a Dolt root password on each
  proxied-server workspace they create, and a bd older than 1.4.1 cannot open
  such a workspace; an existing one keeps its passwordless root.
  In bd 1.5.0-rc.3, beads#9033 rewrote the adopt stop's remedy (the stop for
  a remote another clone already migrated) to name the pull that adopts the
  migration. gc's adopt notice now defers to the pull bd names, and keeps its
  `bd bootstrap` caveat only for builds whose message still names it.

- **Split cities admit later bd 1.5.x builds (1.5.0 or later) and
  1.4.x builds (1.4.2 or later) that keep every command and flag `gc bd`
  forwards, and every word and flag bd's
  command lookup uses to reach them, unchanged.** Each command must answer
  its own help, and additions must stay where they can't take over an
  argument gc forwards. `gc bd` still refuses anything gc hasn't vetted, and
  `gc doctor` warns about the additions. A build whose new flags or commands
  look like store or remote selectors, or whose cobra or pflag version
  differs, needs a gc update. An Enterprise build, and any bd 1.3.x, is
  admitted on an exact match only. Every split city now also requires the
  bd binary's cobra and pflag to be the released modules with their go.sum
  checksums: a bd built with vendored or replaced cobra or pflag (which
  some packaged builds are) is refused.
  A build in the pinned series that gc can't admit can be accepted for its
  exact digest with `gc storage vouch-bd --override`, from a terminal: gc
  then also refuses the commands and flags that build changed (help too,
  for an argv that carries a quarantined flag or route-node name), and
  `gc doctor` keeps warning about it.

- **`beads.allow_schema_behind_migrate` never migrates a database across a
  beads series, and gc's own store opens never carry bd's
  `BD_ALLOW_MIGRATE`.** The opt-in now lets gc's own store migrate only a
  database already in the linked beads series (main schema cursor at or
  above the series' first release, v75 for beads 1.5) and only while the
  pinned bd is not of an older series; anything else fails the native-store
  preflight and stays on bd, with the `bd migrate schema` an operator runs.
  An opted-in scope on an external Dolt endpoint whose schema the preflight
  cannot read (a TLS or credential-command gateway) stays on bd as well,
  since the opt-in cannot be checked there; with the opt-in off, such a
  scope opens natively as before and the library's own migrate gate decides.
  As with beads 1.4, the linked beads 1.5 library migrates a store whenever
  `BD_ALLOW_MIGRATE` or `BD_ALLOW_REMOTE_MIGRATE` is in gc's environment, so
  gc's direct store opens now always run with `BD_ALLOW_MIGRATE` unset, as
  they already did `BD_ALLOW_REMOTE_MIGRATE` outside the opt-in. As beads
  advises, do not export either variable where gc runs. (PHASE3 P3-03)
- **gc no longer migrates an existing bd database's schema; an operator
  does.** `bd migrate schema` is bd's consent to a one-way schema change for
  every client of a database (gastownhall/beads#5920 on a shared server,
  gastownhall/beads#5764 for any existing database). The bd pack's init ran it
  on every scope whose database already had a schema, on every `gc start` and
  `gc reload`, so whenever the pinned bd was newer than a database, gc
  consented on the operator's behalf and could lock out every older bd that
  shares it. Init now runs it only on a database it is
  bootstrapping: one this init created, or an interrupted bootstrap it has
  just reset. Every other database keeps its schema, and init still reports
  the scope ready instead of failing it. `gc start`, `gc reload` (as reply
  warnings) and the new `bd-schema` check of `gc doctor` print a
  `bd schema:` line for each database whose schema differs from the beads
  library linked into gc, naming both schemas, what the pinned bd reports and
  the command an operator runs once every client of the database is ready
  (`gc bd --city <city> [--rig <rig>] migrate schema`, or the pinned bd with
  `BEADS_DIR` pinned on a split city, whose `gc bd` refuses `migrate`). A rig
  whose database the pinned bd then cannot open because of that difference is
  left unserved, with a line in the city's log saying so, instead of failing
  the whole start or reload; the city's own database still has to open. Upgrade bd, then migrate
  each database yourself (see "Databases Gas City leaves to you" in "Upgrading
  an Existing City"); `beads.allow_schema_behind_migrate = true` still lets
  gc's own store migrate a database that is behind. A database whose
  bootstrap an earlier init left clean but unfinished is no longer completed
  on the next start; its `bd schema:` line names the command. Embedded scopes
  are unaffected: init never ran the step on them, and bd decides whether
  they migrate. gc measures against its linked beads library, which an OSS
  city's pinned bd can differ from; a newer bd can refuse writes to a
  database gc reports as current, and its own message names the schema it
  needs.

- **A store whose Dolt remote other clones also use needs one designated
  migrator.** bd 1.5's consented migration must run on exactly one clone of a
  database that has a Dolt remote: migrate there, then publish with `bd dolt
  push`. Every other clone of that remote, including another city's or a
  developer's checkout, takes the migrated database by pulling instead of
  migrating its own: run `bd dolt pull` there with its current bd before
  installing 1.5, or adopt with bd 1.5's `bd dolt pull`. Migrating more than
  one clone independently forks the schema. See bd's upgrade guide,
  "Remote-backed databases and multiple clones".

- **gc init and gc start refuse a bd outside >= 1.4.0, < 1.6.0; gc 1.6.0
  needs bd 1.4.0 or newer and is tested with bd 1.5 (v1.5.0).** gc now
  links the beads 1.5 library, so the supported bd is the 1.5 series and the
  1.4 series before it: a bd 1.3.x cannot serve a store a bd 1.4 migrated,
  and gc has not been qualified against bd 1.6. Linking 1.5 does not raise
  the floor: a store a bd 1.4.x created stays at v74/31, where bd 1.4.x keeps
  serving it, until an operator migrates it with bd 1.5. Until then gc serves
  that store through bd rather than its native store, so work that needs the
  native store waits for the migration: on such a city every
  `gc storage split` and `gc storage migrate --from-work` refuses, with
  nothing written, until the city runs bd 1.5 and its work store is
  migrated. The check judges the bd the city's stores run (its
  `workspace.env` `BD_BIN` or `PATH` pin, else `bd` on `PATH`), reads it once
  per run, and refuses with `bd (found v1.3.4; this gc supports bd >= 1.4.0
  and < 1.6.0)` and the remedy: below the range, install
  a bd 1.4.x or 1.5.x release, backing up each store with the bd you have now
  first (after the upgrade `gc start` and `gc doctor` list each store that
  needs `bd migrate schema`, which is one-way); at or above it, install a bd
  1.4.x or 1.5.x release or a Gas City release that supports bd 1.6. A
  prerelease counts as its release (`1.5.0-rc.1` is accepted, `1.6.0-rc.1`
  is refused), and a bd whose version is not a release version (`dev`) is
  allowed with a warning.
  The floor applies to every bd, bd-enterprise builds included (they report
  1.3.4 and are refused like any other bd below the range). The same range
  now also governs the supervisor's city start and `gc doctor`'s
  `bd-version-range` check. `GC_BD_VERSION_GUARD=warn` (exactly that value, the v1.5.2 name) turns the
  refusal into a warning. A city with no bd provider never runs bd. The bd
  pack's `check-bd` doctor check and the minimum-supported bd
  (`BD_PREV_VERSION`) move to 1.4.0 with it.

- **With bd 1.5, gc's own `bd init` never adopts a remote derived from
  `git origin`.**
  Given no remote, bd 1.5's `bd init` derives one from `git origin`, and when
  that origin carries Dolt history (`refs/dolt/data`) it adopts it only with
  consent: a run that cannot ask exits 1 (gastownhall/beads#8353). A rig is
  often a clone of a project whose origin has Dolt history, so gc runs every
  `bd init` it starts itself (the bd pack's scope init behind `gc init` and
  `gc rig add`, the default rig store, and the k8s beads and controller
  scripts) with `BD_NO_REMOTE_ADOPT=1`, and such a scope still gets a fresh
  store. With bd 1.5 that store no longer gets `origin` wired as its Dolt
  remote or written as `sync.remote`; add a remote yourself if you want one.
  bd 1.4.x has no such check and ignores the variable, so it behaves as
  before. A `bd init` you run yourself, or `gc bd init` on a single-store
  city, follows bd 1.5's rule: at a terminal it asks, and elsewhere it needs
  `--yes` to adopt, or `--no-adopt` or `BD_NO_REMOTE_ADOPT=1` to start fresh.
  A split city's `gc bd init` refuses both flags, so set
  `BD_NO_REMOTE_ADOPT=1` there to start fresh.

- **New cities are born split.** `gc init` now writes a `[storage]` section
  that keeps work in the work ledger and puts the five infrastructure classes
  (graph, sessions, messaging, orders, nudges) in one SQLite store under
  `.gc/store`, created on first start; nothing is migrated. Existing cities do
  not change. For a new city:
  - It runs conversation lanes and, unless a v2 gap is configured
    (`depends_on`, `max_session_age`, `[chat_sessions] idle_timeout`, a
    session provider other than tmux, acp or subprocess), the v2 session
    reconciler.
  - Its mail, session, workflow and order rows live in the infrastructure
    store, with ids that start `gcg-`; queued nudges live there too, as
    conversation-lane operations (`gc nudge status` lists them). Work beads
    keep the city prefix.
  - Raw `bd` shows only the work ledger. Use `gc session list`, `gc mail`,
    `gc ready`, and `gc bd show` or `gc bd dep tree` on an infrastructure id
    for the rest; `gc bd ready` refuses.
  - `gc sling` routes work beads only. A v2 workflow that `gc formula cook`
    creates lives in the infrastructure store, so `gc sling <target> <root>`
    refuses it and names the launch to use instead: `gc sling <target>
    <formula> --formula`, or `--on <formula>` against a work bead.
  - Its bd must be one a split city's `gc bd` runs, reached directly rather
    than through a shim or wrapper script: bd 1.4.0, 1.4.1, 1.4.2 or 1.5.0,
    whose command trees gc pins, or a later 1.4 or 1.5 release that keeps
    every command and flag `gc bd` forwards. With a bd gc cannot match to a
    pinned command tree, `gc init` starts the city single-store and says why.
  - Its bead prefix may not be one its infrastructure store mints ids under
    (`gcg`, `gcm`, `gcs`, `gco`, `gcn`, `gcnq`), and a name derives its
    prefix from its initials (`gas-city-ops` derives `gco`). A plain
    `gc init` starts a city whose name derives one single-store with a
    notice; for a split city, pass a non-reserved `--prefix`. The HTTP city
    create, which names a city after its directory and takes no prefix,
    starts such a city single-store without a notice; for a split city,
    create it in a directory with another name. A reserved `--prefix` is
    refused, and so is `--storage=split` for such a name. A split source
    given to `gc init --file`, or to `gc init --from` where the copy keeps
    the split, is refused for such a name: pass another `--name`.
    `gc rig add` refuses a rig whose prefix is reserved (the directory
    `graphql-code-generator` derives `gcg`): pass `gc rig add --prefix`, or
    the `prefix` field of an HTTP rig create.

  How each path behaves:
  - `gc init --storage=single` opts out; `--storage=split` asks for the split
    explicitly. `gc init --json` reports `"storage": "split"` or `"single"`.
  - A city with a remote session runtime (k8s, hybrid, `ssh:`, or an exec
    runtime that does not declare `locality=local`) starts single-store with a
    notice until worker-site transport exists; `--storage=split` is refused
    there.
  - `gc init --from` copies its source's `[storage]`, except where a plain
    `gc init` would start the city single-store (the bd or remote-runtime cases
    above): there the copy leaves the section out and prints the same notice.
    It can leave out only the `[storage]` of the source's `city.toml`, so
    there a source that declares part of it in an include fragment, as
    `examples/storage` does, is refused instead, and nothing is copied.
    A remote stage (`--remote-stage`, or a K8S pod) copies it as it is.
    `gc init --file` copies its source's `[storage]` as it is. `--storage` and
    `--prefix` are refused with either. To keep a copy single-store on
    purpose, make it with `--no-start`, delete the whole `[storage]` section
    from its `city.toml` and from any include fragment that declares part of
    it (`[storage]` and every `[storage.*]` table), then run `gc start`.
    Without `--no-start` the copy starts split, and once it has served its
    infrastructure classes from `.gc/store`, taking the section out is a
    rollback (`docs/runbooks/split-storage-classes.md`, "Rolling back").
  - The `gastown`, `swarm` and `lifecycle` examples now carry the split;
    `hyperscale` (k8s) stays single-store, and so does `t3bridge-gastown`:
    the t3bridge runtime reads the beads behind a T3 thread's activity with
    plain `bd`, which sees only a split city's work store, so keep a city on
    that runtime single-store (`gc init --storage=single`). A city run in
    place from one of the split example directories
    (`gc start examples/gastown`) picks up the section with this release; if
    it has run before, its next start refuses until it is migrated
    (`gc storage migrate --from-work --fleet-stopped`) or the section is
    removed.
  - The HTTP city create shares `gc init`'s default, so API-created cities are
    born split wherever a plain `gc init` would split them.

  A pre-1.5 `gc` on an agent's `PATH` writes infrastructure rows into a
  born-split city's work store; keep every `gc` a city's agents run current.
  To split an existing city, see
  `docs/runbooks/split-storage-classes.md`.
- **A stranded split-store city serves degraded instead of refusing.** A
  converged city whose work store holds infrastructure beads the binding
  does not serve (for example ordinary work that a plain `bd create`
  stamped with `gc.root_bead_id`) used to refuse every infrastructure class
  in every `gc` process until it was repaired. It now serves degraded: the
  stranded rows stay invisible to their class readers, every process prints
  one `WARNING: serving degraded` line, `gc storage status` still exits 1
  and prints `serving: degraded`, `gc doctor` reports an error, and the
  controller publishes the new `storage.binding.stranded` event at boot and
  from a read-only recheck every 10 minutes. A stranded id the binding holds
  for a different bead, or retained copies of binding-owned beads (or an
  unfinished clear) beside the strand, still refuse the city. Alerting that
  relied on a refused boot must subscribe to `storage.binding.stranded`; the
  `stranded` outcome no longer arrives as `storage.binding.unconverged`. A
  boot gate's `storage.binding.*` event now carries `serving` (absent on
  operator-command and recheck events, and on older events); recheck events
  carry `recheck: true`.
- **`gc storage recover-stranded` no longer carries work-shaped rows into the
  binding by default.** A stranded row whose only class key is
  `gc.root_bead_id` (no `gc.step_id`, no class-deciding type or label; typically
  a task or bug) is listed apart with its in-place repair, `gc bd update <id>
  --unset-metadata gc.root_bead_id`, and left in the work store; the command
  exits 1 while any is left. Name one with `--move <id>` to copy it into the
  binding as before. A row an older build's copy manifest lists by id alone
  keeps its earlier handling whatever its metadata: a closed one is moved.
- **`gc bd comment`, `comments`, `comments add` and the other by-id verbs
  that fell through to bd now route through the binding check.** On a bead
  the infrastructure binding holds they are refused with a routing message
  (the binding stores no comments; record a note under a new metadata key
  with `gc bd update <id> --set-metadata <new-key>=<text>`, never with
  `--description`, which replaces the description) instead of bd's "no issue
  found". For work-prefixed ids these verbs (`comment`, `comments`,
  `comments add`, `note`, `assign`, `priority`, `promote`, `unclaim`,
  `defer`, `undefer`, `dep remove` (source id only), `dep unrelate`,
  `gate resolve`, `label add|remove|list|propagate`, `tag`, `state`,
  `state list`, `history`, `children`) now read the binding first unless the
  per-id census shows it holds no copy, and a failed binding read now fails
  the command (exit 1) instead of running bd.

- **Read commands print one JSON document whichever route serves them
  (#8453).** In 1.5.1 a supervisor-hosted city (the default shape, with no
  `[api]` port) read these commands locally, except `gc status`, which has
  used the supervisor API since 1.5.0. In this release (#8331, and #8712 for
  `gc session list`) it reads `gc session list`, `gc session peek`,
  `gc rig list`, `gc rig status`, `gc beads list` and `show`,
  `gc convoy list` and `status`, `gc mail count`, `check` and `peek`,
  `gc order history`, and `gc wait list` and `inspect` through the
  supervisor API too, unless the supervisor requires read grants
  (`gc session list --state closed` and `--state all` still read locally on
  a local target; see below). Each of them now prints the same document on that route as its local read, in the
  shape its published schema (`gc <command> --json-schema=result`) has
  always declared. Data only the server has appears as optional keys the
  schema declares, which a consumer must ignore when it does not know them:
  `_cache_age_s` on `gc session list`, `gc status` and `gc rig list` (and on
  the remote bead envelope below), and `running`, `reason`, `last_output`
  and `program_status` on API-served session rows; do not read a missing
  `running` as false. On the API route `gc mail peek` also prints
  `message.rig`, the city name, which the local read leaves out.
  `GC_NO_API=1`, `--city-url`, `--city-name`,
  `GC_CITY_URL` and contexts still choose the route, but no longer change
  the shape, except for the bead envelope below. A few known value
  differences remain between the routes; they are listed in
  [Using JSON from gc](docs/guides/using-json-from-gc.md). What changes, by
  command:
  - **`gc session list`.** Closed rows carry `"state": "closed"` (the 1.5.1
    local read printed `""`) and `"closed": true` on every route, and a
    session that never recorded activity prints `"last_active": ""`
    (was `0001-01-01T00:00:00Z`). `created_at`, `last_active` and
    `last_nudge_delivered_at` are RFC 3339 UTC at whole-second precision on
    every route. `--state all` and `--state closed` now list the full closed
    history on the local read too, so the output grows with the city's
    history. On a local target a filter that can keep a closed session
    always reads locally, even where the API would serve an open-only
    listing (`route=fallback reason=session-list-closed-history` under
    `GC_DEBUG`); only a remote target lists closed history through the API.
    On one supervisor-hosted city the field set therefore depends on the
    filter: the default open listing is served by the API and carries
    `running` and `_cache_age_s`, while `--state closed|all` prints the local
    document, with the local-only `command`, `session_key` and `resume_*`
    fields and no `running` or `_cache_age_s`. A script that builds an identity-to-state map from
    `--state all` (for example a liveness map keyed on `alias`, `name` or
    `agent_name`) must not let a closed row overwrite a live row for the
    same identifier: build it from `--state open`, or set a key only when it
    is missing or currently `"closed"`. The gastown pack's witness patrol
    builds such a map; its fix ships in gastown 0.1.13, which this build
    bundles (see Changed). `gc doctor --fix` (next note) moves a city on an
    earlier bundled pin to it; a city that pins gastown itself must move to
    0.1.13 (`gc import upgrade gastown`) before it runs this build. The API
    route still leaves out `command`, `session_key` and the `resume_*`
    fields; a script that reads them from an open-only listing must set
    `GC_NO_API=1`. In the text
    table, the REASON column on the API route shows the same wake reasons
    as a local read (`session`, `config`, `create`, `attached`, `keep-warm`,
    `wait`, `pending`, `pin`), so `session,config`, `session,attached` and
    `create` appear where the 1.5.1 API rendering (`--city-url`, or a
    standalone `[api]` port) printed `-`. When the supervisor can read only
    part of the session store, `gc session list` now exits 1 and prints
    `gc session list: listing sessions: <errors>` (under `--json`, the
    `session_list_failed` error document), as a local read does, instead of
    printing the rows it had with `ok: true`.
  - **Consumers of the 1.5.1 API rendering of `gc session list`**
    (`--city-url`, or a standalone `[api]` port). The document gains
    `filters` and `summary`, so do not use them to tell the routes apart,
    and rows gain `name`, `rig`, `closed`, `provider`, `agent_name`,
    `transport`, `worker_dir` and `last_nudge_delivered_at`. Row keys that
    are empty (`reason`, `title`, `alias`, `work_dir`, `session_name`,
    `last_output`) are left out; treat an absent key as empty. The document
    prints on one line, and a malformed server timestamp is now an error.
    `running` and `_cache_age_s` remain.
  - **`gc beads list` and `gc beads show --format=json`.** For a local city
    they print a bare JSON array or object on every route, including when
    the supervisor answers. In 1.5.1 a city whose API answered got
    `{"beads"|"bead", "_cache_age_s"}`; that envelope is now printed only
    for a remote target (`--context`, `--city-url`, `--city-name`,
    `GC_CITY_URL`, `GC_CITY_CONTEXT`, or the context `gc context use`
    selected). A script that reads `.beads` or `.bead` from a local city
    must read the top-level value instead;
    `jq 'if type == "array" then . else .beads end'` works on old and new
    builds. A bare document is no longer evidence of an uncached read: when
    the supervisor answers for a local city, the rows come from its bead
    cache and carry no `_cache_age_s`. A consumer that bounds staleness must
    read with `GC_NO_API=1` (a direct read of the stores) or address the
    city with `--city-url` and `--city-name` (the envelope with its
    `_cache_age_s`). `gc beads list` now exits 1, prints nothing on stdout
    and names the store when any city or rig bead store cannot be opened or
    read, on every route, instead of printing a shortened list. Both routes
    still read suspended rigs' stores. For a local city the error ends with
    a remedy hint: `GC_NO_API=1 gc beads list` reads every store directly
    and names the one it cannot read, and `gc doctor` checks the stores of
    active rigs. `gc beads show` still skips a store it cannot open.
  - **`gc convoy list` and `gc convoy status`.** The API route prints the
    local schema (`convoys`, `summary.total`, `summary.hidden_synthetic`),
    returns every convoy rather than the first 100, sorts rows by convoy ID
    (they used to come newest first), and fills `child_ids` and
    `progress.dangling_tracks`; `gc convoy status` on the API route reports
    `progress.dangling_tracks` and the dangling-track count. When a store
    that the city or an awake rig reads cannot be opened or read,
    `gc convoy list` now fails on every route: it exits 1, prints nothing on
    stdout, and names the store on stderr. The local read used to skip such
    a store without a word, and the API route printed the partial list with
    exit 0. A suspended rig's convoys are now left out on both routes until
    it resumes, unless the city or an awake rig reads the same store; the
    direct read names each such rig on stderr. `gc convoy status` and
    `stranded` still skip a store they cannot open. Synthetic convoys are
    hidden by default (see Changed).
  - **`gc rig status --json`.** API-served agent rows carry `session_id`. A
    pool instance's `name` is the agent's configured name (`builder`), as
    the local route has always printed; use `qualified_name` to tell
    instances apart. `city_name` and `city_path` are the CLI's own name and
    path for the city. `rig.suspended` reports only the rig's own
    suspension. On both routes an agent in a suspended rig now reports
    `"suspended": true`, and `"status": "suspended"` when it is not running
    (the local route used to print `false` and `"stopped"`), and a rig with
    no agents prints `"agents": []` instead of `null`.
  - **`gc mail count` and `gc mail check`.** On the API route `recipient`,
    `recipients` and the "for <mailbox>" text name the mailbox the CLI
    resolved (`gc mail count gc-12` prints `"recipient": "lead"`), and the
    counts are that mailbox's. With no argument, a `GC_SESSION_ID` that
    names no session falls back to `GC_ALIAS`. A recipient the CLI cannot
    resolve, or that is ambiguous, fails with the local error and exit 1
    instead of printing zero counts; a no-argument `gc mail check` from a
    session whose own bead is closed refuses on every route; and
    `gc mail check` counts every unread message rather than the first 100.
  - **`gc session peek`.** On the API route it peeks every open session that
    is not suspended (draining, creating, start-pending and asleep sessions
    included). A suspended or closed session, or a failed capture, exits 1
    as it does locally, instead of printing nothing with exit 0; a closed
    session resolves only by its bead ID; `--lines 0` asks for the full
    capture; and `--lines` above 10000 is capped at 10000. The human output
    is only the pane output on every route, with no cache-age footer: the
    supervisor reads pane output live.
  - **`gc status --json`.** Its schema now declares five keys the command
    already printed: `_cache_age_s` and `conditional_writes` (API route),
    `summary.store_health`, `rigs[].default_sling_targets` and
    `beads.proxied`. If you validate against a saved copy of the schema,
    re-fetch it with `gc status --json-schema=result`. The API route now
    fills `prefix`, `default_sling_target` and `default_sling_targets` on rig
    rows from the city's config, and prints the controller's
    `beads.proxied` account when it reports one.
  - **`gc rig list --json`.** Its schema now declares
    `rigs[].default_sling_targets`, which both routes already printed. Both
    routes take the HQ row's `running` from a ping on the city's controller
    socket, which the supervisor serves for each city it runs; the local
    route (including `GC_NO_API=1`) never calls the supervisor's HTTP API.
  - **`gc order history`.** On the API route `--json` keeps `created_at`'s
    sub-second precision, as the local read prints it (see Changed). A
    consumer that compared exact strings, or expected no fraction, now sees
    one. The human table still prints EXECUTED in whole seconds on both
    routes; a gc older than this build prints the wire value as it arrives,
    so against an updated supervisor its API-route table shows the fraction.
  - `schema_version` stays `"1"` for every command above: no key was
    removed or renamed, and the one widened value is `gc session list`'s
    `last_active`, which may now be `""`.
  - **`_cache_age_s` now reports the server cache's real age.** It is the
    seconds since the server's bead cache (the city cache, or the
    sessions-class cache for sessions and waits) last took in fresh data
    from its store, not each row's age; a rig-scoped read reports the city
    cache's age. It climbs to the re-scan interval (30, 60 or 120 s) in a
    healthy idle city and keeps climbing while the city is suspended, so a
    script that gates on it must allow for those values. A read whose body
    is not read from the cache reports no age (0): `gc rig list`,
    `gc maintenance status`, and `gc status` and `gc rig status` on a
    suspended city; a stale-while-revalidate `/status` serve still reports
    how long ago its response was built. That serve still applies to other
    clients, such as the dashboard; `gc status` and `gc rig status`
    against this build get a saved response only when the build they wait
    for runs past about 10 s (see the footer note below). In 1.5.1 (and
    since 1.3.0) the supervisor reported the cache's age as 0, so the
    `(cache age: ...)` footer printed only on `gc status` and
    `gc rig status`, when a stale-while-revalidate `/status` serve (added
    in 1.5.0) was more than 30 s old.
  - **The `(cache age: ...)` footer moved to stderr and names its cause.**
    It used to print on stdout after human output, over 15 s on
    `gc session list` and over 30 s on other API-served reads, saying
    "reconciler may be lagging". It now prints on stderr, and only once
    the age passes twice the re-scan interval the server reports in
    `X-GC-Cache-Refresh-Interval-S` (over 60, 120 or 240 s), so a healthy
    idle city prints none on reads served from the cache. `gc status` and
    `gc rig status` now ask the server to build the status for the read
    (`?fresh=true`), so against a supervisor running this build they get a
    saved response only when that build runs past about 10 s, and
    otherwise print the footer only when the bead cache itself is behind.
    A supervisor that predates the parameter ignores it and serves its
    saved response. A stale-while-revalidate serve reports that response's
    age in `_cache_age_s`, and since such a supervisor sends neither
    `X-GC-Cache-Refresh` nor `X-GC-Cache-Refresh-Interval-S`, the footer
    prints only past the 240 s fallback, without a cause. These two reads
    now wait for a server build of the status, where they used to answer
    in milliseconds with a saved response. #8801 removed the per-pool
    runtime listing that was most of that build on large cities (about
    11 s of a 676-pool city's 11–13 s); its hermetic benchmark of such a
    city, at 1 ms per listing, builds `/status` in under 2 ms. The build
    time on a production city since #8801 has not been measured. The wait
    is bounded: a build not done within 10 s of the read, as on a runtime
    that stops answering (tmux waits up to 30 s a call), finishes in the
    background, and the read gets the saved response with its age; only a
    supervisor with nothing saved yet makes the read wait for the build. A
    read never takes a build that started before it: one that arrives
    while a build runs waits for the build queued behind it, which every
    read that arrives meanwhile shares, so concurrent and retried
    `gc status` runs never stack builds. Each build saves its body, which
    also refreshes the saved response the dashboard reads. The footer says
    what the server reports bounds the age: the cache's re-scans are not
    landing on schedule, they are paused while the city is suspended, they
    are failing, or the answer is a saved `gc status` / `gc rig status`
    response the server is rebuilding. Against a supervisor that reports
    no interval it prints only past 240 s, without a cause. The 15 s
    `gc session list` footer ("STATE may lag the runtime") is gone, and
    `gc rig list` and `gc maintenance status`, whose output is not read
    from the cache, print no footer. A script that read the footer from
    stdout must read stderr instead; stdout now carries only the result,
    byte-identical to the local route's.
  - **Restart the supervisor after you install this build**
    (`gc supervisor stop --wait`, then `gc start`). A supervisor still
    running an earlier gc serves the old rows: it ignores
    `gc session peek`'s new request option and keeps the old best-effort
    preview, ignores `gc status`'s and `gc rig status`'s fresh request and
    answers them with its saved status response, leaves out `session_id` on
    `gc rig status` rows and `agent_name`, `transport`, `worker_dir` and
    wake reasons on session rows, does not report convoy member IDs, still
    reads suspended rigs' convoy stores, and reports a cache age of 0
    except on a stale-while-revalidate `/status` serve, which reports its
    saved response's age. Until it restarts: a supervisor-hosted city's open-session listing reads the city's store
    directly (`route=fallback reason=session-list-predates-agent-name`
    under `GC_DEBUG`), without `running` or `_cache_age_s`; `gc convoy list`
    on a local city reads the stores directly
    (`reason=convoy-check-predates-child-ids`); a suspended rig whose store
    cannot be read makes `gc convoy list` exit 1; and a `--city-url` target
    served by an older supervisor prints its session and convoy rows
    without the fields it lacks and says so on stderr. A remote target's
    `--state closed` against a supervisor running 1.5.0 or older lists no
    closed sessions, because an empty answer has no rows to tell the
    version by; a local target reads closed history locally.

- **SQLite cities deliver messages, interrupts and responds on the
  conversation lane by default.** With `[ops] authoritative` unset, a city
  whose sessions store is SQLite with guarded batches (a SQLite storage
  split) now runs `message`, `interrupt` and `respond` on the controller's
  lane host, as if all three were listed. `gc session nudge`, `gc session
  submit`, mail `--notify`, sling `--nudge`, the hook-claim continuation,
  planner notices, wait nudges and the API's submit, messages, stop and
  respond routes then write lane ops instead of nudge-queue items. Lanes
  need a split store: any other city (bd-served, DoltLite, an exec provider,
  native Dolt, the file provider) keeps legacy delivery, and `gc doctor`'s
  `legacy-delivery` check says which one a city runs. A city whose sessions
  store cannot host lanes (bd-served, DoltLite, exec) gets a warning to split
  its storage (`docs/runbooks/split-storage-classes.md`, `gc storage
  migrate`); an unsplit native-Dolt city gets a note that splitting moves
  lane records to SQLite, which is cheaper. To roll a SQLite city back, set
  `[ops] authoritative = []` and restart the controller; the rollback is
  warned, and it goes away when legacy delivery is removed. Queue items
  written before the upgrade still drain through the legacy deliverers. On
  such a city with the list unset, this release also changes:
  - **Messages over 16 KiB are refused.** `gc session nudge` and `gc session
    submit` refuse them, and the API's submit and messages routes and a
    provider `POST .../sessions` initial message answer 422
    `payload_too_large`. Earlier releases delivered them on the legacy path.
  - **Lane delivery semantics apply now.** An `interrupt_now` submit
    interrupts the running turn and never restarts the session; a Codex
    default submit waits for the turn boundary; `--delivery immediate`
    steers into a running turn only where the runtime can steer, and
    otherwise delivers at the next boundary.
  - **Queued notices and prompts wait for the controller.** The lane host
    runs in the controller, so while it is down they are delivered when it
    returns; the legacy pollers used to deliver them meanwhile.
  - **Downgrade floor.** This is the first release that runs lanes on these
    cities, and v1.5.1 has no lane host, so open lane ops stranded by a
    downgrade are never delivered. Before downgrading, let them drain or
    drop them (`gc nudge status`, `gc nudge drop`).

- **Run `gc doctor --fix` in each existing gastown or gascity city after you
  install this build.** gc now pins gastown 0.1.13 and gascity 0.1.7 (see
  Changed) and serves only those pins from the packs it embeds. A city still
  pinned to an earlier release, which is every city gc 1.3.0 through 1.5.1
  made from the `gastown` or `gascity` template, does not load its config
  until then: gc reports the import as "locked but not cached" and names the
  fix. `gc doctor --fix` re-pins it, offline, to the release this build
  embeds.

- **Session shells no longer receive a trigger bead id.** A session's
  environment no longer carries `GC_TRIGGER_BEAD_ID`,
  `GC_TRIGGER_WORK_BEAD_ID`, `GC_TRIGGER_BEAD_STORE_REF`, or
  `GC_TRIGGER_WORK_STORE_REF` (#5738). The trigger id stays on the
  session bead as controller bookkeeping. A script or prompt that read one of
  these variables to name its own bead must use `gc hook current --id-only`
  instead, for example `BEAD_ID="${GC_BEAD_ID:-$(gc hook current --id-only)}"`.
  To tell whether a session was demand-spawned, check
  `GC_SPAWN_ORIGIN=demand`, which names no bead. A session no longer
  inherits these variables, or `GC_SPAWN_ORIGIN`, from the controller's own
  environment either: a supervisor started from inside a session used to
  pass that session's values on to the sessions it started.
- **Stop a split city whose storage check refuses before you deploy, and
  repair it with the new `gc`: `gc hook` now stops claiming there.** Before
  `gc hook` claims work for a session, it reads that session's drain state
  from the binding. When the city's storage check refuses (`gc storage
  status` exits non-zero, for example because the work store holds
  infrastructure beads the binding cannot read), the hook now fails closed:
  it claims nothing, prints `GC_HOOK_STORE_UNAVAILABLE` on stderr, and exits
  2. Earlier builds failed open and went on claiming from the work store, so
  a city can have been refused for a long time while every session kept
  working; deploying onto it stops every session's claims at its next hook.
  A store that only timed out still fails open. Run the repair with this
  build, not the one it replaces: an earlier `gc storage migrate` refuses a
  converged city over infrastructure beads that rig scopes still hold, an
  earlier `recover-stranded` has no per-id choices, and an earlier clear
  matches the copy manifest by bare id, so it can delete a bead the copy
  never carried. A stopped city runs no `gc hook`, so installing this build
  while the city is stopped stops no claims.
  1. Before you install this build, run its `gc storage status` in each
     split city's directory, by the new binary's path. It is read-only, so
     it is safe on a running city. Where it exits 0, deploy as usual: there
     is nothing else to do.
  2. Run `gc stop` in every city where it does not, then install the new
     `gc`. Run every step below with it, in each stopped city.
  3. Run `gc storage recover-stranded --from-work --dry-run --dump <file>`
     and read the dump. Recovery copies each stranded bead into the binding
     as it is, so an open message there is delivered: close any that must
     not be, such as stale handoff mail, with `bd close <id>` from the city
     directory.
  4. Run `gc storage recover-stranded --from-work --fleet-stopped`. If it
     names an id the binding holds for a different bead, decide per id with
     `--replace-binding-row <id>` or `--drop-work-row <id>`. If it names a
     row the copy manifest lists by id alone, decide per id with `--move
     <id>` or `--record-carried <id>`.
  5. Run `gc storage migrate --from-work --fleet-stopped`. On a converged
     city it copies nothing and clears the retained copies, so
     infrastructure beads left in rig scopes do not stop it.
  6. Check that `gc storage status` exits 0, then `gc start`.

  The split-storage runbook walks through it under "Upgrading a city whose
  storage check refuses".

- **Before you deploy, give a split city an explicit bead prefix if its
  prefix, or a rig's, is in a reserved class namespace: this build refuses
  such a city, so its `gc hook` stops claiming.** A split city's binding
  mints ids under the reserved prefixes `gcg`, `gcm`, `gcs`, `gco`, `gcn`
  and `gcnq`. A work store whose prefix is one of them, or starts with one
  before its first hyphen (`gcg-alpha`), shares the binding's id namespace,
  so their ids collide. Ordinary names derive such a prefix: a city named
  `gas-city-ops` derives `gco`. Earlier builds only warned. This build
  refuses `gc start`, boot, a config reload and `gc storage migrate` for
  such a city. The refusal is standing, so from deploy on every `gc hook`
  in the city fails closed, as in the note above, and the repair steps
  there do not clear it. Run the new `gc storage status` in each split city
  before you install it: it exits 1 with `boot plan: REFUSED` and names the
  prefix. Then set a prefix whose first segment is outside the reserved
  set: `workspace_prefix = "<prefix>"` in the city's `.gc/site.toml`, or
  `prefix = "<prefix>"` on the rig's `[[rigs]]` entry. The new prefix
  applies to beads minted from then on. Work beads already minted under the
  reserved prefix keep their ids, which the split city looks up in the
  binding: the new prefix does not move them. The split-storage runbook
  covers it under "A bead prefix in a reserved namespace".

- **The op journal now records session requests by default on a SQLite
  sessions store.** The three `[ops]` rollout gates, `content` (submit,
  messages, nudge, mail notify), `control` (interrupt, respond) and
  `lifecycle` (wake, suspend, reset, kill, close), now default to `auto`
  instead of `off`. Left unset, `auto` records only when the city's sessions
  store writes to SQLite: a city whose sessions class is bound to a
  `sqlite-beads` storage binding, such as a split city whose work stays on
  Dolt. There each request is recorded as an op beside its unchanged legacy
  execution, so a same-key retry is deduplicated across restarts and each
  request gets one typed outcome. Delivered text is unchanged.
  - **Natively served Dolt cities stop recording by default.** This
    reverses the earlier unreleased default (#8325), under which a city
    whose sessions store a Dolt server serves natively recorded every
    request. A Dolt-served sessions store, native or through bd, now records
    nothing under the default, whatever the bd on `PATH` supports, so a bd
    that gains `--if-revision` does not start recording either. The check is
    an allowlist of SQLite, so any other store (file, exec, memory) records
    nothing too. Under the default such a store is treated as `off`: no CLI
    warning, no `ops.recording_degraded` event, a `gc doctor` OK ("auto
    (default) records nothing on a Dolt-served sessions store", and whether
    an explicit gate could record there: a released bd cannot), one line in
    the controller log, and no `bd update --help` capability probe on the
    commands it would record. A run with `--key` still warns that it ran
    unrecorded. The controller's op sweeper still closes expired ops an
    earlier recording left behind, then goes idle.
  - **Opting in on Dolt.** Set `content`, `control` and `lifecycle` to
    `"auto"` (or `"require"`) in `[ops]`, or through `GC_OPS_CONTENT`,
    `GC_OPS_CONTROL` and `GC_OPS_LIFECYCLE`. An explicit gate records over
    any sessions store that can record ops (conditional writes and an id
    prefix), Dolt included, and warns where the store cannot.
  - **What recording costs on Dolt.** Recording adds two store writes per
    request (open and close). In the X12 load test the added p50 latency on
    the API's 202 path was about 8 ms on SQLite, and on a bd-provisioned
    Dolt server read natively it went from about 145 ms with `off` to 313 to
    318 ms (about +170 ms, 2.1x). Most of that is the beads
    library's per-write cost on Dolt: an op create runs 38 SQL statements,
    about half its time in two no-op `is_blocked` recomputes. Op rows are
    already no-history: they land in bd's `dolt_ignore`d wisps table and
    make no Dolt commits. The 208 KB per op the X12 Dolt arm reported is
    chunk-journal garbage from a harness that turned Dolt auto-GC off; after
    a GC about 1.4 to 3 KB per op is retained, and gc's managed Dolt server
    runs auto-GC.
  - **Opting out.** Set `content`, `control` and `lifecycle` to `"off"` in
    `[ops]`. `GC_OPS_CONTENT`, `GC_OPS_CONTROL` and `GC_OPS_LIFECYCLE` set
    to `off` also work, but they are break-glass overrides, which
    `gc doctor` reports as a warning per gate. `require`, which refuses a
    request it cannot record, stays opt-in.

- **Beads (`bd`) v1.5.0 is the pinned and tested bd.** `deps.env`
  (`BD_VERSION`, `BD_CURRENT_VERSION`, `BD_CURRENT_REF`), the go.mod library,
  the CI workflows' `BD_VERSION` pins, the Bazel test bd (`bd_bin_v1_5_0`)
  and the agent image move from bd v1.3.2 to
  [v1.5.0](https://github.com/gastownhall/beads/releases/tag/v1.5.0). bd v1.3.3 and later
  change what some commands accept: `.beads/.env` keys outside the allowlist
  (`BEADS_*`, `BD_*`, `GT_ROOT`, `DOLT_REMOTE_USER`, `DOLT_REMOTE_PASSWORD`)
  are ignored with a warning on stderr; `mail.delegate` is read only from the
  environment and user config; option-shaped remote URLs are refused;
  `bd rules compact` previews unless given `--force`; and `bd delete` needs
  full ids. v1.3.4 admits the `GT_ROOT` line `gc rig add` writes to a rig's
  `.beads/.env`, so bd no longer prints `beads: ignoring GT_ROOT from
  .beads/.env` there, as v1.3.3 did. A split city's `gc bd` runs bd 1.4.0,
  1.4.1, 1.4.2 or 1.5.0, or a later 1.4 or 1.5 release that keeps every
  command and flag `gc bd` forwards unchanged.

- **Dolt 2.6.0 or newer is now required.** `gc init` and `gc start` readiness,
  `gc doctor`'s `dolt-version` check and the dolt pack's `check-dolt` doctor
  now refuse a final Dolt below 2.6.0 (the floor was 2.1.0) and still refuse
  every pre-release, naming the version found and the 2.6.0 they need. 2.6.0
  is the first Dolt built with a Go toolchain that distrusts the compromised
  eMudhra CA intermediates (https://emudhra.we-have-a-problem.com/), and the
  Dolt that CI, the images and the rbe-west workers run. Upgrade with
  `brew upgrade dolt` or from the
  [Dolt releases](https://github.com/dolthub/dolt/releases), and upgrade a
  shared Dolt server before the `gc` that uses it, backing it up first
  (below).

- **Dolt 2.6.0 is the pinned Dolt.** `deps.env`, the CI workflows'
  `DOLT_VERSION` pins (macOS regression, nightly, RC Gate, Ollama,
  fork-verify), the Bazel test Dolt (`dolt_bin_v2_6_0`), the agent base image
  (`contrib/k8s/Dockerfile.base`, now built with Go 1.27.5; Dolt 2.6.0 needs
  Go 1.27.3 or newer) and `contrib/k8s/dolt-statefulset.yaml` move from Dolt 2.2.0 to
  2.6.0, the first Dolt release patched for the eMudhra CA distrust. Moving
  from 2.2.0 to 2.6.0 crosses several behaviour changes (release notes for
  [2.3.3](https://github.com/dolthub/dolt/releases/tag/v2.3.3),
  [2.4.0](https://github.com/dolthub/dolt/releases/tag/v2.4.0),
  [2.5.0](https://github.com/dolthub/dolt/releases/tag/v2.5.0) and
  [2.6.0](https://github.com/dolthub/dolt/releases/tag/v2.6.0)):
  - Since 2.3.3, the default `sql_mode` is MySQL 8.0 strict: it adds
    NO_ZERO_IN_DATE, NO_ZERO_DATE and ERROR_FOR_DIVISION_BY_ZERO.
  - Since 2.4.0, `INSERT ... ON DUPLICATE KEY UPDATE` needs the UPDATE
    privilege, and several error codes match MySQL's.
  - Since 2.5.0, one transaction may commit to several branches.
  - In 2.6.0, `dolt_merge()` changes only for histories with more than one
    merge base (criss-cross merges): like git, it now merges against a
    virtual base built from them. Such a merge can report conflicts that
    earlier releases resolved silently, and some spurious conflicts go away.

  Rollback is not a downgrade. Once Dolt 2.3.3 or newer creates or alters a
  schema with a descending index column (bd's schema has them), a Dolt below
  2.3.3 can no longer write to that database (`table has unknown fields`).
  Treat the upgrade as one-way: back up the data directory first; going back
  means restoring that backup, not reverting the image.

- **gc is now built with Go 1.27.5.** On macOS and Windows, a set
  `SSL_CERT_FILE` or `SSL_CERT_DIR` now replaces the system trust store
  (the keychain, the Windows certificate store) for gc's HTTPS connections,
  as it already did on Linux. If you export either variable for other tools
  and rely on a root that only the system store holds (a corporate or MDM
  root, for example), add that root to the bundle or unset the variable for
  `gc`. gc on macOS now needs macOS 13 (Ventura) or newer.

- **An agent now starts without a shared MCP server its provider cannot
  receive.** A server from the city's `mcp/` directory, a pack, or an
  import reaches every agent in its scope. An agent whose provider cannot
  receive it (an HTTP server for a `cursor` agent, any server for an agent
  on a harness without MCP support, such as `copilot`) now starts without
  it, with a warning. This changes #6661 for agents whose servers all come
  from shared layers: such a `copilot` agent used to fail every session
  start, and now starts without MCP. A server in the agent's own
  `agents/<name>/mcp/` directory still keeps that agent from starting.
  `gc start`, `gc reload`, `gc doctor` (`mcp-config`) and `gc mcp list
  --agent <name>` ("Not projected") show which agents start without which
  servers.

- **An agent whose provider does not resolve no longer stops a city's MCP
  projection.** With MCP servers in scope, an agent whose provider is not
  installed, is not in the provider catalog (a typo), or is not set at all
  failed `gc start` and the supervisor's city start for the whole city.
  Stage 1 now skips that agent with a warning (`agent "x" cannot start:
  ...`) and projects the rest of the city, which is how a city without MCP
  servers already behaves. The agent's own session start still fails, and
  `gc doctor` still reports it as an error. After installing a missing
  provider, restart the city (`gc restart`).

- **gc no longer takes over a provider-native MCP file that holds servers
  its catalog does not define.** Such a file (a `.mcp.json`,
  `.codex/config.toml`, `.gemini/settings.json`, `.cursor/mcp.json`,
  `opencode.json` or `mimocode.json` at the city root, a rig root, or an
  agent work dir) used to have its servers replaced the first time gc
  projected MCP there, as did a file defining a server differently from the
  catalog and an unparseable `.mcp.json`. Such a file is now left as it is,
  with a warning, and the agents that read it start without gc's servers.
  So are a file gc cannot read, a symlinked one, and another provider's file
  gc cannot parse, which used to fail the start instead, and a file that is
  not a regular file (a named pipe, a device) or is larger than 4 MiB, which
  gc no longer reads at all. To let gc manage the file, define the servers
  you still need in an `mcp/` catalog that reaches every agent reading it,
  and remove the file's own entries. Files gc already manages are
  unaffected.
  - This includes the work dirs of pool and worktree sessions: sessions in
    a checkout of a repository that commits its own `.mcp.json` (or another
    provider file with servers of its own) now start without gc's servers.
    The warning is in the controller log (`gc supervisor logs`) once gc
    resolves a session whose work dir holds the file, once per agent, and
    again when the file's content changes or the file comes back after gc
    saw it gone.
    `gc mcp list --session <id>` shows it as "Not delivered". The session's
    own pre-start prints it too, but a runtime does not keep a successful
    pre-start's output.
  - The servers in a `.mcp.json` gc leaves alone now run in its Claude
    agents, which gc starts with project MCP servers pre-approved, as they
    already did in cities without an MCP catalog. Review a repository's MCP
    config before adding it as a rig.
  - gc's `.gitignore` entries now name only the files it projects, anchored
    to the root that holds them (`/.mcp.json`), so a file of the same name
    deeper in the repository is no longer ignored. Entries an earlier gc
    wrote stay as they are and count as present, so an existing
    `.gitignore` does not change.

- **Restart agent sessions after upgrading gc so their `gc nudge poll`
  sidecars run the new binary.** The file nudge queue's lock now covers only
  its `state.json`: shadow-bead writes run after the lock is released, as
  debts recorded in the queue (`retired` items and per-item `shadow`
  records) that the verb, or later the controller, pays. A sidecar started by
  an earlier gc keeps doing bead-store I/O while it holds the lock, so it can
  still time out other queue users on a slow store, and every queue rewrite it
  makes drops the `retired` and `shadow` records, leaving those shadow beads
  for the stale-shadow sweep instead of their own outcome. Restarting the
  sessions (or the city) replaces the sidecars; nothing else needs to change.
  `gc nudge status --json` output is unchanged.

- **An unset `[daemon] session_reconciler` now runs the v2 reconciler where
  the city can run it, and `[beads] conditional_writes` now defaults to
  `"auto"`.** With the key unset, the controller resolves v2 at boot from
  config alone when no feature v2 lacks is configured (agent `depends_on` or
  `max_session_age`, `[chat_sessions] idle_timeout`, a session provider other
  than tmux, acp or subprocess), conditional writes resolve on, and the
  sessions and graph classes sit on a `sqlite-beads` `[storage]` binding.
  Otherwise it runs legacy, as before, and logs a warning naming each reason;
  `gc doctor` (`daemon-session-reconciler`) reports the same. Set
  `session_reconciler = "legacy"` to keep legacy and silence the warning.
  An explicit `"v2"` still refuses to start over those features. Under v2,
  `[daemon] session_circuit_breaker`, `[session] progress_stall_timeout` and
  `[session] claim_holder_stall_timeout` are deprecated and ignored (the work
  ladder replaces them), with a boot and doctor warning; legacy still honors
  them. Unset conditional writes now take compare-and-swap wherever the store
  supports it, under legacy too; a store that cannot (an exec store, or a bd
  without `--if-revision`) runs as before, quietly, with no degraded event or
  status warning. Set `conditional_writes = "off"` (or
  `GC_BEADS_CONDITIONAL_WRITES=off`) to keep unconditional writes. The mode
  stays boot-latched, and `gc runtime drain`, `drain-ack` (including
  `gc hook`'s drain-ack) and `undrain` follow the running controller's mode
  until it restarts. A controller started by an earlier gc does not report
  its mode, so these commands treat it as legacy unless city.toml sets
  `session_reconciler = "v2"`: restart the controller after upgrading gc to
  pick up the new default. The messages that said to remove
  `session_reconciler` to run legacy now say to set it to `"legacy"`.
  Rolling back: after rolling back the gc binary, restart the controller, so
  the controller and the CLI resolve the mode under the same build.

- **An exec session provider's `start` or `provision` that exits 2 now fails
  the start.** Exit 2 meant "unknown operation, treat as success" on `start`
  and `provision` too, so a `set -e` wrapper whose `grep` or `jq` exited 2 during `start`
  counted as started and the half-created box was never cleaned up. Neither op
  can be unknown, so exit 2 from them is now a failure, and a failed `start`
  runs `stop` to tear the box down unless the name was already in use. Wrapper authors: return 0 from `start` and
  `provision` on success. Exit 2 keeps meaning "unknown operation" for other
  undeclared operations.
- **Never move a city that sets `[[rigs]] federation = "rig"` to an older
  build.** Builds without the setting ignore the key with an unknown-field
  warning and act on every row of the rig's bead store, including rows another
  city that shares the store owns. Detach the rig first.

- **Gas City now requires bd 1.4.0 or newer (gc 1.5.3 required 1.3.0).** `gc init` and
  `gc start` refuse an older `bd` with `bd (found vX; this gc supports bd >= 1.4.0 and < 1.6.0)`, and the
  bd pack's `gc doctor` check `check-bd` now fails with `bd X is too old (need
  >= 1.4.0)`. bd 1.3.0 is the first tested release with `bd update
  --if-assignee/--if-status`, which `ReleaseIfCurrent` (the orphan-sweep
  release of a stale work assignment) requires. A 1.2.x version is not enough:
  bd 1.2.0 and 1.2.1 were accidental, untested releases, and bd 1.2.2
  re-released the 1.1.2 code without the flags. The raw-SQL fallback (`bd sql`,
  and the `dolt sql` CLI on embedded Dolt) that served older bd is deleted, so
  gc no longer bypasses bd with direct SQL for old-bd compatibility. A bd
  without the flags now gets a typed "conditional assignment release
  unsupported" error, and gc releases no stale assignment through it: the
  fenced fallback cannot guard its write on that bd either, so it refuses,
  and orphaned work stays assigned to its dead session until bd is upgraded.
  The default `beads.bd_compatibility` (`bd-1.0.4` semantics) is unchanged.
  Upgrade with `brew upgrade beads` or from
  https://github.com/gastownhall/beads/releases.

- **The generic bead API no longer writes session rows, startup-health
  episodes or convergence roots.** `POST /beads`, `PATCH /bead/{id}`,
  `POST /bead/{id}/update`, `/close`, `/reopen`, `/assign`, `DELETE
  /bead/{id}`, `POST /sling` naming one, and convoy create, add and remove
  tracking one return 422, writing nothing. Workflow delete, graph convoy
  delete, run cancel, sling `force` and wisp autoclose leave one alone
  whatever links it to the workflow. Type and label match in any case and
  spacing. A row is a session row by type `session` or by the `gc:session`
  label. Use the owner's routes instead:
  - client metadata: the new `metadata` map (`real_world_app_*` keys only)
    on `POST /v0/city/{cityName}/sessions` and `PATCH /session/{id}`;
  - pinning: the new `POST /session/{id}/pin` and `/unpin` (`gc session
    pin|unpin`);
  - title and alias: `PATCH /session/{id}`; lifecycle: the session verbs.

  **Deliberately removed, with no replacement route:** setting a session
  row's labels, description, priority, assignee or parent, or any other
  metadata key, over HTTP. A typed work bead carrying the `gc:session`
  label is written only by `bd`. `bd update` stays the operator escape
  hatch for all of these.

- **The generic bead API no longer writes coordination beads either.** Mail
  messages, session waits (the `gc:wait` label, or a `gate` carrying its
  `session:<id>`), queued nudges (`gc:nudge`, `gc:nudge-queue`), order run
  records (`order-tracking`, `order-run:*`) and external-messaging rows
  (`gc:extmsg-*`) get the same 422, on a class-split city too, whatever rig
  the body names; `POST /beads` no longer creates them, and neither a formula
  (`PUT /formulas`, its pour, `POST /sling`) nor a sling batch makes or routes
  one. Use their routes: `/mail`, `gc session wait`, `gc nudge`,
  `gc order run`, `/extmsg/*`. One generic write remains on an order's run
  root (the wisp or molecule root a run poured): close (`POST
  /bead/{id}/close`, `DELETE /bead/{id}`); for anything else use `bd` or the
  workflow's teardown. Wisps stay generic. `POST /mail` and its reply now
  send only as a configured identity: the operator (`human`, or the
  dashboard's `DASHBOARD_OPERATOR_WIRE_ALIAS`), a configured agent, a named
  session or a live session of a configured agent; any other `from`, or none,
  is a 422. And an `order-run:` label, or an `order:` and `seq:` pair, counts
  toward an order's cooldown, event cursor and single-flight (in dispatch,
  `gc order check` and `GET /orders/check`) only on its tracking bead or the
  root its run poured.

- **`gc runtime drain-check` has a third exit code, 3 ("unknown").** It now
  reads the session row's state as well as the runtime's `GC_DRAIN`, and
  exits 1 ("not draining") only when both sources answered. When a source
  cannot be read and none says draining, it exits 3 with one stderr line
  naming the source that failed. `if gc runtime drain-check` still treats 3
  as false. Under `--json`, that case is now the error envelope with code
  `drain_state_unknown` and `exit_code` 3, where it used to be
  `command_failed` with exit 1; a successful result adds a `source` field.
  Cases that move from exit 1 to exit 3: a `[name]` target that cannot be
  resolved because the city, its config or its store cannot be read, or
  that is ambiguous (a name a store that opened does not know still exits
  1); a session row that cannot be read or found (for example a
  `GC_SESSION_ID` that names no session row) while `GC_DRAIN` is clear; a
  session provider that cannot be constructed; a runtime error that is not
  a typed "session not found", including a local city whose tmux server is
  not running and an exec adapter whose `get-meta` fails for any reason.

- **New proxied scopes retire their proxy and Dolt child after 30 minutes
  idle.** Before this release every scope gc created was pinned to never, so a
  pair started by a stray read after `gc stop`, by `gc init --no-start`, or by
  `gc rig add` on an unstarted city stayed resident for good (about 300 MB RSS
  per scope). New scopes are now created with `[beads] proxied_idle_timeout`,
  default `30m`. The next bd command restarts a retired pair transparently
  (about half a second). One that arrives while the old pair is still shutting
  down can wait several seconds. **Existing cities do not change.** bd cannot
  yet change an initialized scope's idle timeout and gc does not edit bd's
  sidecar, so scopes created before this release keep never. `gc doctor`'s
  `proxied-idle-timeout` check reports the drift. Set `proxied_idle_timeout =
  "0"` to keep new scopes resident. With a finite timeout the opt-in
  `GC_BEADS_PROXIED_NATIVE` lane still serves short-lived reads natively, but
  the controller's long-lived handles read through bd (verdict
  `idle_policy_finite`) (#6561).

- **The first restart after upgrading reaps pre-upgrade ACP agents whose owner
  is gone.** Any city routing a session to ACP had process-table orphan
  reaping off — for its ACP sessions, and in a city that mixes ACP with a
  tmux or subprocess default, for every session including the tmux and
  subprocess ones. It is on again. An ACP agent started by the previous binary
  carries no `GC_ACP_CONTROL_SOCKET` marker, and once its supervisor has
  restarted no connection to it survives, so it reads untracked and the
  pre-start orphan sweep terminates it. That is the intended verdict — its
  owner's control socket died with the owner, so the agent could no longer be
  driven — and it happens once, on the first restart, not on every one
  (#6543).

- **`[daemon] session_reconciler` is now a known key.** A city that still sets
  the gc-enterprise spelling `"off"`, `"auto"` or `"require"` boots on the
  legacy reconciler with a deprecation warning, including under strict mode;
  set `session_reconciler = "legacy"` instead. `"v2"` runs the v2 reconciler
  or refuses to start over a feature v2 lacks, and an unset key runs v2 where
  the city can run it (see the default change above). An unknown value
  refuses controller start. Remove the key before rolling back to an older
  gc, which rejects it under strict mode.

- **`[beads] native_transport = "off"` and `GC_BEADS_FORCE_FALLBACK=1` refuse
  a `[storage]` binding served by `beads-workspace`.** That provider opens the
  native Dolt store, which "off" forbids. `gc start` refuses the binding before
  it opens anything or records an outcome, and the error names the cause: the
  city's setting or the process-wide variable. A deployment that sets
  `GC_BEADS_FORCE_FALLBACK=1`, for example to keep `.beads/hooks` scripts
  running, and binds a class to a beads workspace stops starting after the
  upgrade. Unset the variable and set `native_transport = "off"` only in the
  cities that need it, or remove the binding. `sqlite-beads` and the other
  providers that never open the native store are unaffected (#7036).

- **A command that opens a city's bead store fails when `city.toml` exists but
  does not load.** It used to open the store with default settings, which would
  ignore a `native_transport = "off"` in the file it failed to read. Fix the
  reported error to proceed; setting `GC_BEADS_FORCE_FALLBACK=1` does not
  bypass it. A directory with no `city.toml` is unaffected. A running
  controller keeps the stores it holds open on the value it read at boot, but
  the stores it opens for a single tick fail the same way. The `file` provider
  and `exec:` providers other than the bundled `gc-beads-bd` script are
  unaffected too, unless gc has to read the provider from a `city.toml` that
  cannot be parsed: it then falls back to `bd`, and the command fails (#7036).

- **An out-of-enum `[beads] conditional_writes`, `guarded_release` or
  `native_transport` value fails config load.** These keys are now checked on
  the composed config, so a bad value in `city.toml`, or in a fragment it
  includes, fails the load with an error naming the key. Before, a city
  with a bad `conditional_writes` or `guarded_release` value loaded, and its
  controller warned and ran with that gate off. Correct the value before
  upgrading (#7036).

- **An exec runtime that declares `report-activity`, `report-attachment` and
  `proc.exec` now reports `sleep_capability = full`, and its sleep is
  `stop`.** Before, every exec runtime reported `timed_only`. With all three
  declared, an interactive `[session_sleep]` policy applies: an idle
  interactive session is stopped and started again on wake, so anything kept
  only inside the box, such as the agent's conversation, is lost unless
  `stop` preserves it. Interrupts, nudges and restarts on such a runtime wait
  for the agent's ready prompt in the in-box tmux session `main`. For any
  runtime that declares `report-attachment`, an `is-attached` op that fails
  (any non-zero exit, 2 included) used to read as "not attached"; it now
  keeps the session awake and holds destructive actions. No runtime shipped
  with gc declares these capabilities (#7533).

- **A convoy sling through the API that routes some children and fails others
  answers 200 with `status: "partial"`.** The routed children have already
  changed state, so `POST /sling` returns the per-child outcomes instead of an
  error; a child refused because its source bead already has a live workflow
  also names the blocking workflows and the cleanup command. `gc sling`
  against a remote city prints the same per-child lines as a local sling and
  exits 1, or 3 when a child was refused that way. A gc built before this
  release, slinging a convoy through an upgraded supervisor, prints
  `"success": true` and exits 0 for such a result, though its `status` reads
  `partial`: upgrade gc with the supervisor, or have scripts check `status`
  (#7083).

- **`session.pending` and `session.pending_cleared` now carry actor
  `controller` instead of `api`.** The controller records them whether or not
  a client watches the event stream; a consumer that matches these events on
  actor `api` must match `controller` (#7083).

- **An ACP agent's permission request now waits for an answer through `/pending`
  and `/respond`.** gc used to drop the agent's `session/request_permission`, so
  the turn hung. It now holds the request, and `POST .../respond` answers it
  with 202 where it used to return 501. Echo the `request_id` from `/pending`;
  ACP ids have the form `acp-<nonce>-<id>`, so do not construct one. A stale id,
  an unknown `action` or an option kind the agent did not offer gets `409
  invalid_interaction`, and the request stays pending. An `action` equal to an
  offered option id selects that option, even an id that reads like `approve` or
  `cancel`. While a request is outstanding, a submit or nudge is refused with
  `409 pending_interaction`, including one already waiting on the busy turn,
  which used to wait out `nudge_busy_timeout`. Queued nudges stay queued,
  without spending retry attempts, until the request is answered or the nudge
  expires. The reconciler treats such a session as waiting on a human: it stays
  awake, and it is exempt from idle kill, max-age restart and config-drift
  drain. An unattended agent that asks therefore waits until an API client
  answers, so configure unattended pools not to ask, through the agent's
  permission mode or a permission timeout in the agent. A pool slot that
  holds a claimed bead is the exception, as before: the pool-slot backstop
  still drains it once it goes quiet, and the request goes with it. Every
  other agent-to-client request, such as `fs/read_text_file`, now gets
  JSON-RPC `-32601` instead of hanging the turn (#6598).

- **The core pack now runs `gc convoy check` every hour.** The new
  `convoy-autoclose-backstop` order closes any open convoy whose members are
  all closed and that is not labeled `owned`, catching closes the controller
  never acted on (made while it was down, before its autoclose sweep
  shipped, or in a store it does not cache). Its first run in an existing
  city can close many old convoys at once, each with a `convoy.closed`
  event. Label a convoy `owned` to keep it open, or turn the order off with
  `[orders] skip = ["convoy-autoclose-backstop"]` or an
  `[[orders.overrides]]` entry for it with `enabled = false`; the same
  entry's `interval` and `timeout` retune it (keep the timeout shorter than
  the interval). `gc convoy check` itself now skips suspended rigs (naming
  them on stderr), re-reads each convoy before closing it, goes on past a
  store it cannot open or list and a convoy it cannot read or close, and
  exits 1 when any convoy or store went unchecked; a convoy that changed or
  disappeared after the list is left for the next run and does not fail the
  check. Before, it stopped at the first error and skipped a store it could
  not open without saying so (#6614).

- **Builtin `codex` agents no longer default to `gpt-5.5` at `xhigh`
  reasoning effort.** Unless the city, agent or session chooses a `model` or
  `effort`, Gas City passes no `--model` or `model_reasoning_effort` flag, and
  codex runs on the model and effort from the user's own
  `~/.codex/config.toml`, which is often a different model and a lower effort.
  The builtin pin broke every turn for logins that cannot use that model. The
  launch command of every unpinned `builtin:codex` session changes, so each
  such session restarts once after the upgrade. To keep the old behavior, pin
  it for every agent on the harness in `city.toml` (`[providers.codex]` with
  `option_defaults = { model = "gpt-5.5", effort = "xhigh" }`), or for one
  agent with the same `option_defaults` line in its `agent.toml` (#7944).
- **Restart claude sessions started under gc 1.4.x once.** gc 1.5.0 gives
  every new claude session a `session_key` (#5396) and accepts the id
  claude's SessionStart hook reports (#3954, #5421), so `gc session logs`
  resolves sessions that share a `work_dir`. A claude session still running
  from 1.4.x has no key, and gc no longer mints one for a session whose
  process may be running, since that key would name no transcript: restart
  each such session once (`gc session reset <id>` or `gc restart`) and its
  next start gets a key (#5439).

- **`gc runtime request-restart` and a self `gc handoff` record a restart
  only for the caller's own incarnation, and their exit codes change.** The
  request is written to the session row first, and only while the row or the
  session's live runtime carries the caller's `GC_INSTANCE_TOKEN`, so a
  process left over from an earlier incarnation can no longer restart its
  successor; a self `gc handoff` checks this before its mail and, refused
  then, sends none. Both commands now exit 1 and record nothing when
  `GC_INSTANCE_TOKEN` is not set. An agent CLI that scrubs `*TOKEN*`
  variables from the shells it spawns (for example Claude Code with
  `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`) removes it, so keep that variable in
  the agent's subprocess environment. They also exit 1 and record nothing
  when the session store cannot compare-and-swap and the request needs it:
  in a v2 city, and under `[beads] conditional_writes = "require"`.
  `gc runtime request-restart` also exits 1 when the session store does not
  open, where it used to set only the runtime's restart flag. Once the
  request is recorded, a failed controller poke exits 0 with the warning
  `restart recorded; controller not notified, it will act on its next pass`,
  where it used to exit 1: the controller acts on the recorded request at
  its next pass, so a script need not retry. An operator on the controller
  host can still restart any session with `gc session reset <session>`.

- **gc no longer restarts the supervisor where it would lose its tmux
  sessions, and may refuse the first `gc start` after the upgrade.** tmux
  places its sockets under `TMUX_TMPDIR` (it never reads `TMPDIR`), and a
  supervisor reaches its sessions' tmux servers only under its own. The
  supervisor's systemd unit and launchd plist now always set
  `TMUX_TMPDIR`, to the value the installing shell has (a relative one made
  absolute from the shell's working directory) or to empty (which tmux
  reads as unset), so a restart by the service manager (a crash
  restart, `systemctl --user restart`, a reboot) keeps the directory the
  file records instead of taking whatever the service manager's
  environment holds. Before `gc start`, `gc supervisor start` or
  `gc supervisor install` replaces or starts the supervisor, it compares
  the socket directory the new one would use with where the sessions are:
  the running supervisor's, or with none running, the installed
  service's, while a tmux server there still answers. When they differ it
  refuses, names both directories, and leaves the sessions alone. To keep
  them where they are, run `gc supervisor install` with `TMUX_TMPDIR` set
  as the refusal reports their supervisor has it (for one an earlier `gc`
  installed, often unset: `env -u TMUX_TMPDIR gc supervisor install`),
  then run `gc start` with that same `TMUX_TMPDIR`. The install writes the
  value into the service file, which a restart onto the new `gc` then
  keeps; running only `gc start` that way is not enough after the upgrade,
  because its restart onto the new `gc` runs from the old service file,
  which takes the service manager's `TMUX_TMPDIR`. To move the sessions
  instead, run `gc supervisor stop --wait`, then `gc start`. Expect the
  refusal after the upgrade when your shell or your desktop session's
  service manager exports a `TMUX_TMPDIR` the running supervisor does not
  have, and later from a shell (cron, an IDE task) whose `TMUX_TMPDIR`
  differs from the one the service file records. Where `systemctl --user`
  cannot reach the user manager (cron, `sudo -u`, `su`), `gc start` still
  falls back to a supervisor outside the service, as before; for a unit an
  earlier `gc` installed, which takes the manager's `TMUX_TMPDIR`, the
  check then assumes the manager's default (unset). A relative
  `TMUX_TMPDIR` is resolved in the working directory of the process whose
  tmux reads it: the running supervisor's own, or the shell's for a
  supervisor started from it; the check refuses one a service gives its
  supervisor, whose directory it cannot tell.

- **Delete any `[[orders.overrides]]` entry that names `wisp-compact`.** The
  core pack no longer ships that order (see Fixed). An override naming an
  order that no longer exists is a config error: `gc order` commands exit 1,
  and the controller logs the error and applies every other override.
  `[orders] skip` entries that name `wisp-compact` stay valid; the order
  scanner ignores names it does not find.

- **Run `gc order list` on a city with `[[orders.overrides]]` before you
  upgrade.** If it fails with `order "<name>" not found`, the controller has
  been ignoring every override listed after that entry; this build applies
  them (see Fixed). Correct or delete the entry, and check that the overrides
  below it, such as an `enabled = false`, still say what you want.

- **`gc dolt sync` needs a second opt-in to push to a non-local remote through
  `GC_DOLT_REMOTE_<DB>`.** Naming a non-`file://` remote in
  `GC_DOLT_REMOTE_<DB>` used to be enough on its own; `gc dolt pull` has
  always also required `GC_DOLT_PULL_ALLOW_REMOTE_<DB>=1` for the same remote,
  so the write direction was gated more weakly than the read. Sync now fails
  that database with an error naming `GC_DOLT_SYNC_ALLOW_REMOTE_<DB>=1`, and
  pushes nothing, unless it is set to exactly `1`. A `file://` remote named in
  `GC_DOLT_REMOTE_<DB>` is unaffected. If you push to a network remote this
  way, add `GC_DOLT_SYNC_ALLOW_REMOTE_<DB>=1` next to the existing
  `GC_DOLT_REMOTE_<DB>`.

- **A Kubernetes agent image whose `USER` is a name now fails to start until
  you rebuild it or set `run_as_user`.** Agent pods now run with
  `runAsNonRoot`, and Kubernetes cannot check a named user against it, so a
  pod from an image that ends in `USER gcagent` (any older Gas City agent
  image does) stays in `CreateContainerConfigError` and never starts. Before
  you upgrade, either rebuild the image with a numeric `USER` (`gc build-image`
  now writes `USER 1001:0`), or set `run_as_user` under `[session.k8s]` (or
  `GC_K8S_RUN_AS_USER`) to the image's UID. `run_as_group` and `fs_group` are
  new beside it, for clusters that require specific non-root UIDs, GIDs and
  filesystem groups. `LINUX_USERNAME` still works for a deployment that allows
  root initialization, but pod creation now refuses it together with
  `run_as_user`, `run_as_group` or `fs_group` (or their `GC_K8S_*`
  overrides) (#7568; thanks @chris-sanders).

- **http (Beads Cloud) scopes are supported with sessions on the
  controller's host (tmux, subprocess, and exec runtimes whose `protocol`
  handshake declares `"locality": "local"`); k8s, ssh and other exec session
  providers with http scopes are untested in 1.6.0.** Those providers no
  longer receive the controller's http credential inputs (see Fixed): an
  agent in a pod, a container or on an ssh box gets neither the controller's
  credentials file, token helper, CA file, plain-http consent and proxy
  settings, nor a raw `BEADS_HTTP_TOKEN`, not even one set in config.
  Authenticate `bd` there from a credentials file or token helper on that
  box, named in the agent, provider or `[workspace.env]` config. Pods,
  containers and boxes created before the upgrade keep the environment they
  started with until they are recreated.

- **Proxy and Beads credential settings from the controller's environment no
  longer reach k8s, ssh or remote exec sessions, in every city.** Those
  providers now forward `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` (either
  case), `BEADS_CREDENTIALS_FILE`, `BEADS_HTTP_TOKEN_COMMAND`,
  `BEADS_HTTP_CA_FILE` and `BEADS_HTTP_ALLOW_INSECURE` only when the city's
  `[workspace.env]`, a provider's or an agent's env sets them, because a value
  from the controller's environment describes the controller's host. That
  covers values passed through `GC_SUPERVISOR_ENV` and the
  `BEADS_CREDENTIALS_FILE` gc copies into a Dolt city's sessions; the
  `GC_DOLT_PASSWORD` gc resolves from that file still reaches them. A remote
  exec session is one whose runtime's `protocol` handshake does not declare
  `"locality": "local"`: the bundled `gc-session-k8s` and `gc-session-docker`
  (a container on the controller's host included), and any script without a
  `protocol` op. A local script without one must implement `protocol` and
  declare `"locality": "local"` (for example
  `{"version":0,"locality":"local"}`) to keep receiving these keys. If agents
  in pods, containers or on ssh boxes need a proxy, move it to
  `[workspace.env]` or the agent env. Sessions on the controller's host (tmux,
  subprocess, and exec runtimes that declare `"locality": "local"`) are
  unchanged.

- **`gc bd` no longer takes bd's store- and workspace-selecting root flags or
  its connection commands, on every city.** It refuses `-C`/`--directory`,
  `--db`, `--database`, `--global` and `-R`/`--remote` in every form (`-C dir`,
  `-Cdir`, `-C=dir`, `--db=x`, a short-flag cluster such as `-qC dir`, before
  or after the verb), `--scope` wherever a command declares it, and the
  `connect`, `disconnect` and `remote` commands, because the city's
  configuration manages which store `gc bd` works on and how it connects. A
  script or alias that passed one of these to `gc bd` now fails: drop it, pick
  a rig's store with `gc bd --rig <rig>`, and set where a city's or rig's store
  lives in the city's configuration (`city.toml`, see the configuration
  reference). The commands' own flags of the same names that still work are
  listed in the matching entry under Changed.

### Added

- **gc recognizes a workspace connected to `bd serve` (backend `http`).** A
  city or rig whose `.beads/metadata.json` names backend `http` (a workspace
  `bd connect` converted) failed every env projection with an unknown-backend
  error. gc now registers the beads library's http backend at startup, so such
  a scope is a library extension: gc projects no backend env for it and bd
  reads its own metadata and credentials. With `[beads] native_transport` at
  its default (`auto`), gc opens the store in process through that backend,
  and a failed open is an error rather than a fallback to the bd CLI; set
  `native_transport = "off"` to send every store operation through bd. A
  batched dep-edge read the in-process store fails as a request (refused, a
  server error, unreachable, a failed credential) is reported as a refused
  batch, as it already is for bd, rather than retried one anchor at a time.

- **gc refuses to start a second live city on a bead store.** Two cities on
  one bead store (a Beads Cloud project or a Dolt database) take each
  other's work: each adopts the other's sessions and claims the other's
  tasks, and nothing warned. A running city now keeps a presence record in
  every store it uses (a bead of type `agent` labeled `gc:city-presence`,
  which no agent sees as work), rewrites it every two minutes and retires it
  at `gc stop`; a record not rewritten for ten minutes stops counting.
  `gc start` and the supervisor refuse a city while another live city uses
  one of its stores as the same rig, or either city uses it as its city
  store (city-scoped agents collide whatever the rig names), and
  `gc rig add` and the API's rig create refuse such a rig before `city.toml`
  changes. The message names the other city, its host and directory, when it
  was last seen, when its record expires, and the fix. A rig shared under a
  different rig name is a warning. `gc init` warns, `gc doctor` reports it
  as `shared-bead-store`, and a running city logs a warning when another
  city appears on one of its stores. A check that cannot read a store warns
  and goes on. A supervised city that is refused is retried on the usual
  init-failure backoff, so it starts once the other city stops.
  `GC_SHARED_STORE_GUARD=warn` turns the refusals into warnings; `gc start`
  and `gc supervisor install` copy it into the supervisor's service file.
  The city's identity lives in `.gc/city-id`, and a record an earlier run
  left from the same host and directory counts as the city's own even when
  `.gc/` was recreated, so a restart never refuses itself; a copy of the
  city directory that brings `.gc/` along shares the identity, and gc warns
  when both copies run. Both cities need this gc; an older one writes no
  record. See
  [One live city per store](docs/guides/sharing-a-rig-store.md#one-live-city-per-store).

- **`gc doctor` reports the city's bd against the supported bd range
  (`bd-version-range`).** For a city whose stores run bd, the check reads
  the bd the city runs (its `[workspace.env]` `BD_BIN`/`PATH` pin, else bd on
  PATH) and reports an ERROR when that version is outside the range this gc
  supports, with the same message and fix `gc init` and `gc start` use; a
  pinned bd's fix names the pin. `GC_BD_VERSION_GUARD=warn` (exactly that
  value) turns the ERROR into a WARNING. A bd version that cannot be read or
  parsed (a dev build) is a WARNING, since the range was not checked. gc
  never installs or changes bd, so the check has no `--fix`.

- **Config: `[beads] migrate_command` names the migrator in `bd schema:`
  notices.** When a city's pinned bd is not the binary an operator migrates
  with, `migrate_command` (a one-line Go template over the database's city,
  rig, scope and `.beads` directories, database name, server address and
  pinned bd, with `shq` for shell quoting) replaces the command that
  `gc start`, `gc reload` and `gc doctor`'s `bd-schema` check print. gc never
  runs it. A template that does not parse, or does not render a single line
  for a sample city and rig database, fails config load. Every behind notice now also says
  the migrator must move both migration lanes (main and ignored) and that
  `gc doctor --check bd-schema` reads both afterwards. See "Databases Gas
  City leaves to you" in "Upgrading an Existing City".
- **Events: `session.created` and `session.closed`.** The city event
  stream announces each session joining or leaving the open set, with
  typed payloads (`SessionCreatedPayload`, `SessionClosedPayload`), so a
  client can follow the session list without polling. See "Session List
  Changes" in the API reference.
- **API: optional fields so the CLI can print its local schema on the
  supervisor route (#8453).** All are optional, so existing clients are
  unaffected:
  - session responses (`GET /v0/city/{cityName}/sessions` and
    `/session/{id}`) carry `agent_name` (always present, `""` when the
    session records none), `transport` and `worker_dir`;
  - `GET /v0/city/{cityName}/sessions` takes `wake_reasons=true`, which
    adds `wake_reasons` to each open row: why the controller keeps the
    session awake, as `gc session list`'s REASON column shows them;
  - `GET /v0/city/{cityName}/status` `agent_details[]` rows carry
    `session_id`, the bead ID of the row's session, omitted when no open
    session bead records the row's runtime session and while the city is
    suspended;
  - `GET /v0/city/{cityName}/convoy/{id}/check` reports the convoy's member
    IDs and its dangling tracks;
  - `GET /v0/city/{cityName}/session/{id}` takes `peek_strict`, which
    implies `peek` and applies `gc session peek`'s contract: a closed
    session resolves only by its bead ID, every open session that is not
    suspended is peeked, `peek_lines` passes through (0 is the full
    capture), a suspended or closed session is refused with `409` and the
    new problem type `urn:gascity:error:session-inactive`, and a failed peek
    fails the request. `peek=true` without it keeps the best-effort preview.

- **API: `X-GC-Cache-Refresh-Interval-S` and `X-GC-Cache-Refresh` response
  headers (#8453).** Every read that sends `X-GC-Cache-Age-S` also sends,
  when its body is read from a primed bead cache, the cache's current
  re-scan interval in seconds and what bounds the age: `scheduled` (the
  cache re-scans its store every interval), `paused` (the server has paused
  those re-scans while the city is suspended with no session running),
  `failing` (the cache's last re-scan of its store failed; it retries with
  backoff) or `rebuilding` (the body is a response the server saved
  `X-GC-Cache-Age-S` seconds ago, served while it builds a fresh one). Both
  are optional and declared in the OpenAPI spec; the interval is 0 and the
  state is omitted when the body was not read from a primed cache, except
  `rebuilding`: a saved `/status` response reports `rebuilding` whatever it
  was built from, and its interval is then 0. The CLI uses them to decide
  when to print its cache-age footer.

- **API: `GET /v0/city/{cityName}/status` accepts `fresh` (#8453).** When
  true, the server skips the response cache's time-bucket and TTL-floor
  reuse and waits for a build of the body that starts no earlier than the
  read: one the read starts, or, while another build of that view runs, the
  one queued behind it, which every fresh read that arrives meanwhile
  shares. A build not done within 10 s of the read finishes in the
  background, and the read is answered with the saved body as a
  stale-while-revalidate serve is (`X-GC-Cache-Refresh` is `rebuilding`
  when that body is older than the bead cache); with no saved body the read
  waits for the build. Every build saves its body for later readers.
  Default false keeps stale-while-revalidate for pollers; the dashboard
  does not send it. `gc status` and `gc rig status` send it. #8801 made the
  build much cheaper on cities with many unlimited pools.

- **The work ladder nudges a step only daily while its seat waits on a
  person, and hourly when the seat's turns say its answer's turn may have
  died.** With `[daemon] work_ladder` on (the default), a claimed step whose
  metadata `gc.awaiting_human` names the session holding it (the seat asked a
  person and waits on their decision, such as an approval asked by mail) is
  never recycled or released, however long the person takes, and raises none
  of the `work.escalated` alerts its pacing would (`started_recycled`,
  `started_unanswered`, `release_unfinished`). While the seat's own turns show
  its newest turn completed, the step is nudged only a day after the ladder
  sees the wait or after its last nudge, so a wait costs a turn a day, not one
  an hour. That daily nudge takes up an answer that started no turn of the
  seat, which leaves the asking turn the newest: a reply from the dashboard's
  Mail page or `POST /v0/city/{cityName}/mail/{id}/reply`, which requests no
  recipient turn, or a `gc mail reply --notify` whose wake failed (the command
  still exits 0). Any other reading (a turn open, the newest turn failed, was
  canceled or ended with no status, no turn at all, turns that cannot be read)
  keeps an hourly nudge: an hour after the ladder sees the wait or after its
  last nudge, at once when that is already past. That nudge takes up an answer
  whose turn died before the seat could clear the key, even one whose end was
  never recorded: the ladder reads only a quiet seat's turns, so a turn open
  there may have died with its CLI or stopped at a dialog the idle check
  cannot read.
  A seat restarted while it waits gets its agent's startup prompt or hint nudge
  only when the agent has one, and that delivery is best effort. Nudges the
  seat cannot take still count toward `nudge_refused`, and a release already in
  flight that raced the step's start still raises `release_raced_start`. The
  ladder checks the key in the planner's snapshot (on the claim's own bead,
  never another store's bead with the same ID) and again in every live
  re-read before it acts (a nudge, a release, pacing carried under an
  incomplete snapshot): a wait written after the snapshot holds the step until
  a snapshot shows it. Once the seat clears the key, the ladder takes the step
  up on a fresh grace. The key names the seat, not the step: a step released
  and re-claimed by another seat is paced as usual. Pack formulas write and
  clear the key; gc only reads it.

- **The work ladder restarts a rate-limited seat on a fresh conversation, once
  per episode, and reports every move as `work.rate_limited`.** With
  `[daemon] work_ladder` on, a seat whose provider refused its last two turns
  with a rate limit (as the agent CLI's own transcript classifies them: HTTP
  429, Claude Code's `rate_limit`, Codex's `usage_limit_exceeded`), the newer
  ending after a nudge the seat took, opens a rate-limit episode, kept on the
  seat's `work_ladder` cell. While it stands the seat is paced as on a
  degraded provider: nudges every 10 minutes that count toward nothing (a
  step waiting on a person is nudged hourly while its turns are refused), and
  no drain, release or
  escalation. Once a nudge the seat took after the episode opened is refused
  too, at least 10 minutes after the first refusal, the seat is restarted in
  place on a fresh conversation (`gc session reset`'s request), keeping its
  claims. The restart waits while another seat on the same provider was
  restarted fresh in the last 30 minutes, a claim cannot be re-read, or the
  planner's snapshot of the work is incomplete (the work it lacks may be
  waiting on a person), and while a person is attached to the seat or its
  work awaits a person; it lands once nothing holds it. If the fresh
  conversation is refused too, the refusal is a spent usage quota, or the
  seat was restarted fresh within the hour, the seat is not restarted again
  and stays paced until the provider serves it. An episode raises one
  `work.escalated` alert at most, naming the provider and quoting its
  refusal: for the first of those outcomes, or for a restart a person holds
  (at once) or a block holds (after 70 minutes). Every move (`opened`,
  `restarted`, `held`, `exhausted`, `closed`) is a typed `work.rate_limited`
  event carrying the provider, the conversation, the CLI's error class and
  text, and the seat's started claims, so a pack can decide whether a pool is
  refusing every seat and hold the provider through `provider-health.json`,
  which pauses its seats and their respawns. Every `work.*` event now names
  the seat's provider. Seats whose turns cannot be read are judged on their
  activity alone, as before. Cells written by the per-claim-flag builds decode
  as they stand; their flags drop on the first rewrite.

- **`[events.mirror]` writes a copy of the city's event log outside `.gc`**
  for a log shipper that may not enter `.gc` (which gc keeps at `0700`). The
  city's controller tails `.gc/events.jsonl` and appends every event line to
  `path` (absolute, in an operator-provisioned directory gc never creates or
  changes), with `mode` (default `0640`), renaming it to `<path>.1` at
  `max_size_bytes` (default 100 MiB; `0` for external logrotate). It resumes
  after the last event the mirror holds, and a failing mirror is reported at a
  bounded rate and never blocks event recording. Unset, nothing changes. See
  the "Ship the Event Log" runbook.

- **`[[rigs]] federation` and `namespace` declare a rig whose bead store
  another city also attaches. They are validated but not enforced yet.**
  `federation = "rig"` names the rig's namespace (`<rig>/`, compared under the
  bead store's actor fold) as the only identities this city should act on in
  the rig's store; `namespace = "exclusive"` declares that no other city
  serves that namespace. Loading a city refuses an unknown value,
  `"exclusive"` without `federation = "rig"`, a guarded rig name that is not
  one segment, two rigs whose names fold to one namespace once case is also
  ignored (for example `my-rig` and `My_Rig`), and either key in
  `[[patches.rigs]]`. `gc start`, the supervisor, `gc reload`, `gc rig add`
  and config edits also refuse a guarded rig that shares its directory, an
  agent attached to it by path, an agent, pool slot, name-pool name or named
  session elsewhere whose identity folds into its namespace, and a qualified
  `default_sling_target` outside it; `gc config show --validate`, `gc doctor`
  and the config validation API report the same as errors.
  `gc rig list` shows both settings when they are not the default. This build
  does **not** enforce the setting on the store: a guarded rig is not
  protected. `gc start`, `gc reload`, `gc config show`, `gc doctor` and the
  config validation API warn about each one, and `gc rig list` marks it "not
  enforced by this build". A city that sets neither key is unchanged, except
  that `gc config show --json` lists both fields, empty, on every rig.
- **`[beads] proxied_idle_timeout` sets how long a bd-owned proxied scope's
  proxy and Dolt child stay up with no connections.** bd retires the pair
  after that much quiet and the next bd command restarts it. The value is a Go
  duration; `"0"` means never, and a finite value must be at least `1m`. A rig
  can override it with `beads_proxied_idle_timeout`, except a rig that shares
  the city's proxy root, which always uses the city's value. The
  `GC_BEADS_PROXIED_IDLE_TIMEOUT` environment variable overrides both, for
  tests. gc applies the value where bd lets it: `gc init`, `gc rig add` and
  `gc beads city migrate-proxied`. bd has no way yet to change the value of a
  scope that already exists (#6561).

- **`[beads] native_transport` chooses whether a city's bead stores may open
  the native Dolt store.** `"auto"`, the default, keeps the current behavior:
  native when preflight-eligible, the bd subprocess otherwise. `"off"` keeps
  every store of the city on the bd subprocess, which a city needs while it
  still depends on `.beads/hooks` scripts. A `[beads]` fragment that
  `city.toml` includes keeps the city's value unless the fragment sets
  `native_transport` itself. A running controller keeps the stores it holds
  open on the value it read at boot until it restarts; `gc` commands, and the
  stores it opens for a single tick, read the current value.
  `GC_BEADS_FORCE_FALLBACK=1` still works as a deprecated alias for
  `"off"`; it overrides every city in the process and logs a deprecation
  warning once (#7036).

- **`gc rig add --include <binding>=<source>` chooses the rig import's
  binding.** Without it the binding is still the pack's name (its `[packs]` key
  or the source's last path segment); `--include gc=<source>` writes
  `[rigs.imports.gc]` instead. The left side must be letters, digits, `-` and
  `_`, so a URL or path is never split. A binding that two `--include` flags
  claim for different packs fails the add.

- **`control.stalled` now fires for a second disposition, `error_class`
  `"pending"`, so a subscriber must branch on `error_class` before it treats
  the event as terminal.** Through 1.5.1 the event carried one value,
  `"semantic"`: a refusal the control dispatcher quarantined, which closes the
  control bead and fails its order, so `order.failed` follows. It now also
  fires with `"pending"` when a drift-pending wait (a rig removed from
  `city.toml`, a city renamed mid-flight, or a sibling workflow store that
  cannot be opened) outlasts its loudness horizon. A pending bead stays open
  and keeps retrying, completes the moment the drift is healed, and emits no
  `order.failed`. A subscriber that reads every `control.stalled` as "this
  workflow is dead" now mistakes a healable wait for a dead one: treat only
  `"semantic"` as terminal, and read `"pending"` as a wait that needs the
  drift fixed, not the workflow restarted. A subscriber should also ignore an
  `error_class` it does not know (#6528).

### Changed

- gc bd refuses bd's store- and workspace-selecting flags (-C, --db,
  --database, --scope, --global, -R/--remote): it always works on the city's
  own store. Use `gc bd --rig <rig>` to pick a scope. A command's own flag of
  the same name still works: the `--remote` of `dolt push`, `dolt pull`,
  `init` and `sync`, `setup --global` and `db-proxy-child --database`. gc bd
  also refuses `connect`, `disconnect` and `remote`: the city's
  configuration manages where its store lives.
- gc bd refuses a qualified //NAME/ID operand on every city; it acts on the
  city's own store only. It also refuses a value of `--id`, `--of`,
  `--with`, `--parent` or `--blocks`, or an id of a write or of
  `release-if-current`, that starts with `//` or `-`. On a split city it also
  refuses an operand that starts with `//` or `-` wherever an allowlisted
  command reads a bead id. The core pack's scripts pass bead ids to `gc bd`
  after `--`, so bd never reads one as a flag, and `gc bd` reads no `--city`
  or `--rig` after `--`.
- **API: list responses read each work store once for active beads, and
  back off a store whose read fails.** `GET /sessions`, `GET /v0/sessions`
  and `GET /agents` read each work store's in_progress work once per
  response and resolve every row's `active_bead` from it, instead of one
  read per row, identity and store. A store whose live read fails is then
  skipped for 2s, doubling per consecutive failure up to 30s and cleared by
  a successful read; meanwhile rows its cache cannot answer carry no
  `active_bead`, and the response names the backoff in
  `active_work_errors` (session lists) or `partial_errors` (agent list).
  A read that returns a partial result is reported but no longer hides the
  active beads its decoded rows hold.
- **The controller's live read of a hosted (http) work store's open work is
  one request.** Every demand pass lists each work store's open beads live.
  On a hosted HTTP bead store (Beads Cloud) opened in process, that listing
  was fetched in 200-row pages, and a server that re-reads every open bead to
  answer each page read the whole open set about once per 200 open beads, on
  every pass. gc now asks for up to 4,001 rows at once, which a server
  advertising `issues.list.sort` answers with one request and one read; the
  rows and their order are unchanged. The bound keeps one response well under
  the 32 MiB response cap. A store with more than 4,000 open beads is read in
  pages as before, and for the next 10 minutes reads in pages without asking
  for the large page first. A large-page read that fails is not followed by a
  paged read in the same pass, and gc does not retry it unless it failed to
  connect at all: the read fails, and the controller backs off from it like
  any failed demand read. If the
  failure was the request's own (a dropped connection, a response cut off, a
  timeout) or the server refused the request's shape (400, 422, 501), the
  store reads in pages for the next 10 minutes; a 429 or other 5xx, a failure
  to connect, or the read's own budget running out changes nothing. A server
  without `issues.list.sort` is read in pages as before. Only that listing
  shape on an http store changes; local Dolt, DoltLite, SQLite and bd CLI
  stores read as before. `GC_REMOTE_LIST_ONE_READ=off` restores the paged
  read: for a supervised city, run `GC_REMOTE_LIST_ONE_READ=off gc start`,
  which writes it into the supervisor's service file, and restart the
  supervisor; unset it the same way. In delegated supervisor mode, where the
  operator owns the unit and gc writes no service file, set it in that unit.
- **A full scan of a hosted (http) work store is one request.** The storage
  containment census, the storage commands' infrastructure snapshot and the
  bead cache's prime and reconcile each read a work store's whole ledger,
  closed beads included. On a hosted HTTP bead store opened in process, that
  read was fetched in 200-row pages, and a server that re-reads the whole
  ledger to answer each page read it about once per 200 beads. gc now asks for
  up to 7,501 rows at once, which a server advertising `issues.list.sort`
  answers with one request; the rows and their order are unchanged. At the
  measured 3.17 KB a bead that response stays near 23.8 MB, 1.41x under the
  32 MiB response cap. A ledger of more than 7,500 beads is read in pages as
  before, and every full scan of that ledger in the process then reads in
  pages for the next 10 minutes; a ledger whose beads are heavier can reach
  the cap first, and then fails that one read and reads in pages for the next
  10 minutes, never answering from part of the ledger. The open-work listing
  keeps its own 4,001-row bound and its own 10 minutes, so one overflowing
  does not send the other to pages. A large-page full scan that fails follows
  the open-work listing's rules: it is not followed by a paged read in the
  same call and gc does not retry it unless it failed to connect.
  `GC_REMOTE_LIST_ONE_READ=off` restores the paged read for both. From 6,000
  beads, or 80% of the response cap, a full scan logs a warning at most once
  an hour, and the `work-store-full-scan` check of `gc doctor` counts the city
  work store's ledger with one request and warns from the same point.
- **The bead cache's scan of a hosted (http) work store reads active beads
  only.** The cache's prime and reconcile ask for every bead that is not
  closed, and gc dropped the closed ones itself after the server had read and
  sent the whole ledger. On a hosted HTTP bead store gc now asks the server to
  leave closed beads out (`exclude_status=closed`, which a server offering
  `issues.list.filters` serves), so those reads, in one request or in pages,
  carry only the active beads: on a measured 4,867-bead ledger, 2,111 beads
  and 5.16 MB instead of 15.44 MB. The cache holds the same beads as before,
  and the containment census still reads the whole ledger. A server that
  does not offer the parameter is read as before, after one warning.
  `GC_REMOTE_LIST_ONE_READ=off` restores the whole-ledger read.
- **The supervisor refuses to start a city on an unsupported bd.** Before
  anything runs bd, a supervised city whose stores run bd is checked against
  the supported bd range (bd >= 1.4.0 and < 1.6.0), judging the bd the city
  runs (its `[workspace.env]` `BD_BIN` or `PATH` pin, or `BD_BIN` in the
  supervisor's environment, else bd on PATH). A bd outside the range fails
  the city start with
  `bd (found vX; this gc supports bd >= 1.4.0 and < 1.6.0); ...` and parks it
  as a structural init failure (retried hourly, or when `city.toml`
  changes), with a line naming `GC_BD_VERSION_GUARD=warn` as the override.
  Exactly `GC_BD_VERSION_GUARD=warn` in the supervisor's environment turns
  the refusal into one warning per bd binary; `gc start` and
  `gc supervisor install` now copy it from the calling shell into the
  launchd or systemd service file, as gc 1.5.2 did. A city whose stores do
  not run bd (the `file` provider) never reads bd.
- **Implicit provider agents' workers start with the core pack's builtin
  worker prompt chosen by `formula_v2`: graph-worker by default, pool-worker
  with `formula_v2 = false`.** The choice now holds at launch, on resume and
  from `gc prime`; implicit agents used to be stamped with the pool-worker
  prompt, whose bare `gc bd close <id>` fails retry-managed and abort-scope
  steps and cost one cold session per step. Under the default a worker runs
  one session across a workflow's steps. Under the default `formula_v2`,
  `[workspace] global_fragments` and `[agent_defaults] append_fragments` no
  longer reach implicit agents (graph-worker.md is plain markdown; explicit
  prompt-less agents already do not receive them). `formula_v2 = false`
  cities keep the pool-worker prompt, fragments included, at launch and
  resume. A city that needs fragments on a provider worker declares an
  explicit `[[agent]]` with a `prompt_template`.

- **API: `GET /v0/city/{cityName}/orders/history` and
  `GET /v0/city/{cityName}/order/history/{bead_id}` report `created_at` with
  sub-second precision (RFC 3339 with nanoseconds) (#8453).** They used to
  truncate to whole seconds, so `gc order history --json` printed different
  values on the API route than on the local read. A run's list entry and
  its detail now carry one time.

- **The core orphan-sweep order records why it reset a claim in the bead's
  `gc.orphan_sweep_reason` metadata instead of its notes.** On a
  split-storage city a graph step is updated in process, where notes have no
  representation and `--append-notes` is refused, so the sweep logged
  `failed to record cause note` and recorded nothing. Every store serves the
  metadata write. The text is unchanged; read it with `gc bd show <id>
  --json`. A later reset overwrites it.

- **`gc nudge status` and `gc nudge drop` cover conversation-lane ops.**
  `gc nudge status` lists a session's open lane messages beside its queue
  items, pending until the lane takes them and in flight while it delivers,
  and lane messages that closed failed or skipped in the last hour as dead,
  in the same schema-v1 JSON; when it cannot read them all it says so and
  exits 1. Dead messages are looked up among the session's 50 most recently
  created closed lane messages, so an older one is not listed even when it
  closed last. `gc nudge drop <op id>` cancels a lane message as the
  operator: `dropped` before the lane takes it, `cancel_requested` while it
  is delivered. `gc doctor` gains a `legacy-delivery` check (queue depth,
  live `gc nudge poll` sidecars, deprecated keys in use), and its
  `conversation-lanes` check reports the default kinds and why a city keeps
  legacy delivery.

- **Protocol-mode sessions take lane notices.** A t3bridge session, whose
  runtime records its turn starts, is now served by the conversation lane
  for every notice producer (mail `--notify`, sling `--nudge`, the
  hook-claim continuation, planner notices, the work ladder and wait
  nudges) wherever `[ops] authoritative` lists message, not only for the
  ops route. Producers and the lane host decide with one rule, so a notice
  never waits for a lane that cannot deliver it. `gc session nudge` to a
  t3bridge session goes through the lane too: a wait-idle or immediate nudge
  is delivered inline at the turn boundary, and an immediate nudge into a
  running turn is not steered; it waits for that boundary and is reported
  queued (`queued: true`).

- **Go toolchain 1.27.5 and `golang.org/x/net` v0.64.0.** The `go.mod` floor,
  the Bazel `go_sdk`, the nogo analyzers' module and the `contrib/k8s` Go
  build images move to Go 1.27.5, the first release that fixes the Go
  standard-library advisories GO-2026-7037, GO-2026-7038, GO-2026-7039,
  GO-2026-7049, GO-2026-7051 and GO-2026-7052 (Go 1.27.4 left the Go module
  vulnerabilities check red on every pull request, and GO-2026-7051 stays
  reachable through `golang.org/x/net/idna` until x/net is at v0.64.0, which
  also moves `golang.org/x/crypto` to v0.60.0 and clears GO-2026-5932). Dolt
  2.6.0 and beads `main` build with Go 1.27.3 or newer. Building from source
  now needs Go 1.27.5 or newer. The rbe-west worker host moves with it: its
  workers install `go.mod`'s Go and, from rbe-worker `80d70774`, Dolt 2.6.0.
  Contributors: a golangci-lint built with Go 1.26 refuses this module, which
  breaks the pre-commit formatter. Rebuild it with Go 1.27.5:
  `rm "$(go env GOPATH)/bin/golangci-lint" && make install-tools`.

- **`gc init` pins the gastown pack to registry release 0.1.13 and the
  gascity pack to 0.1.7.** Their role prompts, workflow pages and check
  scripts run bead commands through `gc bd` instead of raw `bd`
  (gascity-packs `9b4df3e`, backported to gastown 0.1.12), so on a split
  city they resolve graph steps in the city binding rather than the work
  store. Gastown 0.1.13 also keeps the witness patrol's liveness map from
  letting a closed session row displace a live owner, now that
  `gc session list --state=all` returns closed rows on every route (#8453).
  Fresh cities, `examples/gastown`, and the pinned-import examples in
  the docs now use gastown `sha:66897e7132c9d1160509ee47dd1b935bbd3b9664`
  and gascity `sha:5bf643ca55bd20f080994cc31414ee4596015a0c`. The gastown
  0.1.12, 0.1.11 and 0.1.10 pins (`sha:cb6a612882b8`, `sha:66c672b5ed00`,
  `sha:33d3a430a67d`) and the gascity 0.1.6 pin (`sha:3b3b89f2011e`) are
  recorded as superseded, so
  `gc doctor --fix` migrates cities still pinned to them.

- **`gc convoy list` hides synthetic convoys by default.** The convoys gc
  mints for a formula launch on a single bead and for each drained work unit
  (metadata `gc.synthetic=true`) are left out of the table and of `--json`
  output, which a busy city filled with thousands of them. The output says how
  many were hidden (`summary.hidden_synthetic` in `--json`);
  `--include-synthetic` lists them again. Convoys you create and the
  auto-convoy `gc sling` wraps a bead in are listed as before.

- **A suspended rig or city is left cold.** gc's background work no longer
  starts reads or writes against the bead store of a suspended rig, or of any
  scope of a suspended city, apart from one catch-up backup of a non-proxied
  rig suspended after its last backup. That covers cache scans, demand,
  order-tracking sweeps, the completions sweep, convergence, `beads-health`,
  `/status` counts, the dashboard rig probe, and the rig list each core
  maintenance order (reaper, jsonl-export, orphan-sweep, gate-sweep, renudge)
  takes when its run starts. An order run already in flight when a rig or city
  is suspended can still visit it until the run ends (see Known Issues), so
  suspension is not a maintenance fence: run `gc stop` before a backup,
  restore or migration. Once a suspended scope's sessions have drained, gc
  stops its bd proxy and Dolt child with `bd dolt stop`, the same step `gc
  stop` runs last, so a suspended scope holds no memory. A suspended city with
  no running session runs no controller tick and no order pass at all. `gc
  resume` / `gc rig resume` let the next command restart the pair; if
  something restarts a suspended scope's pair in the meantime, gc stops it
  again on its next tick.
  `/status` work counts no longer include suspended rigs, and report how many
  they left out in `work.suspended_rigs_excluded`. On a suspended city
  `/status` reads no bead store at all and sets `stores_not_read`, so an open
  dashboard does not restart the city's pair (#6561).

- **`gc doctor`, `beads-health` and the dashboard understand a finite proxied
  idle timeout.** A scope whose proxy retired on its idle timeout is idle, not
  down. On a running city, doctor reads it, which wakes it for one more idle
  period, instead of warning "store not running". `beads-health` and the
  dashboard's per-rig probe count it as healthy and do not ping it. A stopped
  city is still never started. A suspended rig or city is never woken: doctor
  reports its store checks as "not checked: suspended", and `gc start` and
  health leave it alone. The `proxied-idle-timeout` doctor check now compares
  the configured value with the scope's sidecar and with the running proxy,
  and reports drift as an advisory (#6561).

- **`gc rig add --include` resolves a remote pack's version like
  `gc import add`.** A non-bundled remote include used to be written with no
  version and no `packs.lock` entry, so `gc import check` reported a missing
  lock entry and the import floated. It now gets the constraint
  `gc import add` would write (the constraint the city already holds for that
  source, else the newest registry release, else the newest semver tag, else
  the remote HEAD commit) and a `packs.lock` entry in the same add. That needs
  network access to the source; if resolution fails, the add fails and
  `city.toml` and `packs.lock` are untouched. Only explicit `--include` flags
  changed: bundled packs, local paths, sources with an embedded `#ref`, and the
  imports a new rig gets from `[defaults.rig.imports]` or `default_rig_includes`
  are written as before.

- **`gc import add` without `--version` keeps the constraint the city already
  holds for a source.** `packs.lock` has one entry per source, so adding a
  source the city already imports (in any scope) or locks now writes the
  existing import's constraint, else one matching the source's `packs.lock`
  entry, instead of the newest release's, which could conflict with the
  existing constraint or move the lock entry every importer shares. A local
  path inside a git worktree is still locked to its current commit. Adding a
  pack with `POST /v0/city/{cityName}/packs` and no `version` changes the
  same way. Pass `--version` to choose another constraint.

### Deprecated

- **Legacy delivery.** The nudge queue (`.gc/runtime/nudges/state.json`),
  its `gc nudge poll` sidecars and the supervisor's nudge dispatcher are
  removed in a future release: one release after `gc init` creates split
  cities by default. From then on a city whose sessions store cannot host
  conversation lanes must split its storage (`gc storage migrate`) before
  it can start; split now with `docs/runbooks/split-storage-classes.md`.
  Where the lane runs, the controller warns once at start about each of
  `[daemon] nudge_dispatcher`, `[session] nudge_poll_interval`, `[ops]
  content` and `[ops] control` still set, and about `[ops] authoritative =
  []`. Leave those keys set until legacy delivery is removed: they still
  govern the legacy deliverers that drain queue items written before the
  upgrade and serve sessions without a row, and removing `nudge_dispatcher
  = "supervisor"` now would restart the per-session pollers. `gc nudge
  drain` without `--inject` is deprecated; the prompt hook's `gc nudge drain
  --inject` stays.

### Fixed

- **`gc rig add` no longer registers a rig with no store in a Beads Cloud
  city.** In a city whose work store is a Beads Cloud project (a `bd
  connect`ed directory), `gc rig add` printed "Rig added." but created no
  store. The rig's census and every read of its store then failed with "no
  beads database found", and work slung to it failed. `gc rig add` now
  refuses, writing nothing, unless the directory is connected to a Beads Cloud
  project of its own, added with `gc rig add <dir> --adopt`. That project must
  not be the city's own, must have an issue prefix other than the city
  project's, and must be readable with the city's credentials. A Beads Cloud
  city takes only rigs on Beads Cloud projects. The API's rig create cannot
  adopt a directory, so in such a city it refuses every rig and names the
  `gc rig add --adopt` steps. See "Rigs in a Beads Cloud city" in the Beads
  Cloud credentials guide.

- **A rig with no bead store no longer stops new pool sessions across the
  whole city.** Before gc creates a pool session, it checks the store of every
  registered, unsuspended rig for a session that already holds the new
  session's name. It used to refuse every create while any of those stores
  could not be read, and at boot the v2 controller waited on the same read. A
  rig whose directory holds no initialized store, such as one an earlier gc
  added to a Beads Cloud city, holds no session, so gc now leaves it out of
  both checks. The work queries leave it out too: `gc ready`, which the
  generated work query `gc hook` runs and which already left out a rig with no
  path, and the per-rig search a city seat's custom `work_query` runs. Before,
  every claim on the generated work query failed on it, and a city seat on a
  custom work query could never report no work. Only that rig's own templates wait, and the controller logs the
  rig. Remove such a rig promptly: while it stays registered, the controller
  reads its session view as partial on every tick, so city-wide housekeeping
  (retiring unwanted sessions, rolling back stale pending creates, draining and
  parking seats, releasing orphaned work) waits. A rig whose store exists but
  cannot be read still stops every pool create, as before.

- **New agent sessions no longer wait on Claude Code 2.1.358's workspace-trust
  dialog.** In a folder Claude had not trusted yet, gc did not recognize
  2.1.358's trust dialog and sent no keys, so the session waited on it. gc now
  confirms "Yes, I trust this folder" in that layout too; older Claude layouts
  and Codex get the same keys as before.

- **gc recognizes Claude Code's resume dialog with a lowercase footer.**
  Claude Code 2.1.358 draws its key hints in lowercase ("enter to confirm").
  gc matched the resume dialog's "Enter to confirm" footer case-sensitively,
  so a resumed session could have waited on the dialog. The resume labels gc
  looks for and the keys it sends are unchanged.

- **`gc bd` reads the `--assignee`, `--set-metadata` and `--metadata` values
  bd's command parses wherever they are written.** bd's command parses flags
  written before the verb as well as after it, so `gc bd --assignee cairn/
  update <id>` sets the same assignee as `gc bd update <id> --assignee
  cairn/`. The assignee-shape, rig-qualified metadata and dropped-pair checks
  now read those values in either position, and refuse the pre-verb spelling
  exactly as the post-verb one. With the pinned inventory of the bd about to
  run, its resolution of the argv decides; without one, a flag gc does not
  know is read both ways. A `--metadata @file` written before the verb is
  read once and handed to bd as a copy, as one written after it is. The
  write guard and the close gate also read a
  single-dash token of several letters as bd does, as shorthand letters:
  `close <a> -reason <b>` sets the reason to `eason` and closes both, and the
  write guard reads both.

- **`gc bd` on a split city reads a leading `-h` or `--help` as bd's command
  lookup does.** bd adds its help flag only to the command its lookup found,
  so during the lookup a leading `-h` or `--help` takes the next word:
  `bd -h dep list` prints `list`'s help. gc now resolves the argv the same
  way, so it forwards and refuses the same command bd runs. `gc bd help`
  takes command names only on a split city: any flag on it other than a bare
  `-h` or `--help` is refused. Single-store cities are unchanged.

- **A short-lived gc process no longer starts a storage containment check it
  cannot finish on a Beads Cloud work store.** A process whose parent handed it
  a deadline under a minute away (`GC_HOOK_DEADLINE` or
  `GC_STORE_OPEN_DEADLINE`, as `gc hook run` and an order's condition check
  do) waits for the controller's check or one another process left, until
  just before its deadline, and otherwise refuses with the same "retry
  shortly" error. Before, such a process took the check over, was killed
  partway through it, and left nothing for the next process. After a failed
  check of a Beads Cloud work store, the controller retries on its normal
  schedule instead of waiting ten times as long as the failed check took.
  Both of these apply only to Beads Cloud work stores. On every work store, a
  command waiting on another process's check now picks up the controller's
  check as soon as the controller publishes it, instead of waiting out 45
  seconds and refusing. A command that already waited 45 seconds for another
  process's check no longer waits again each time it resolves its storage:
  it accepts a check that has landed meanwhile, takes the check over if the
  other process has finished without leaving one, or refuses at once.

- **A work bead whose blocker is open in another store is no longer served as
  ready when its work store is served over http.** The controller's cache took
  that store's rows, which carry no dependency edges, as each bead's whole edge
  set, so `gc ready`, pool demand and the API's ready read could serve such a
  bead, and the API's ready read could serve one whose blocker closed with
  `gc.work_outcome=blocked`. The cache now reads those edges and readiness from
  the store, and the cross-store check judges a ready row by the edges the
  store's own ready read already fetched, so it sends no extra request.

- **`gc hook --claim` no longer claims work whose blocker closed with
  `gc.work_outcome=blocked` when its work query reads through bd**, as the
  default query on a single-store city does: it judges each candidate just
  before claiming it, and a candidate it cannot judge is not claimed. Where
  withheld beads fill the default query's windows, the claim reads the store
  again past them, in at most three bounded reads, so the work the controller
  counts behind them is claimed. A custom `work_query` is not read again, so
  the controller can still count work behind withheld beads that such a query
  never serves. Scope: the veto applies to gc hook claims and gc dispatch;
  explicit sling and raw bd claims are operator-directed and not vetoed.

- **gc's ready read applies the `gc.work_outcome=blocked` check from its first
  read of a bd store.** It skipped the check until a listed row carried a
  `blocks` edge, so on a store whose blocking edges were all `waits-for` or
  `conditional-blocks`, `gc ready` served, and the controller counted, a
  dependent whose blocker closed blocked. Each candidate is now judged with the
  dependencies its own row carries where bd serves the store from its own Dolt
  engine, and with a dependency read elsewhere, by the same rule `gc hook
  --claim` applies. A candidate whose check cannot be read is withheld on its
  own, and the read returns the rest as a partial result.

- **A pending bd schema migration is named on proxied scopes too.** gc start,
  gc reload and gc doctor's bd-schema check now cover proxied-server scopes
  (the default for a new city) and scopes bd owns in direct mode. A proxy
  from bd 1.4 or later serves only bd's own handshake, so for those scopes
  the notice comes from the warning bd prints when gc's own `bd ping` reads
  through a pending migration; gc never starts a proxy to check. A scope bd
  owns in direct mode is read at bd's own server, with the credentials bd
  would use, never gc's. gc doctor warns about a scope it could not check
  rather than calling it current. When bd refuses a database for its schema,
  gc's error keeps bd's text and adds the scope, its directory and the steps;
  a pull-first or forked-schema stop gets bd's own remedy, and an adopt stop
  gets `bd dolt pull`, which adopts another clone's migration. The
  command every notice names is now the pinned bd's own
  `bd migrate schema`, run in the scope's directory with `BEADS_DIR` set,
  instead of `gc bd ... migrate schema`, with the steps the Beads upgrade
  guide gives for the topology: once for a server-mode database; from one
  machine, with `--force` only if bd names it and a `bd dolt push`, for one
  with a Dolt remote (every other clone takes it with `bd dolt pull`); and `gc stop`, `bd migrate schema --force`, `gc start`
  behind bd's proxy. gc's own text names no `BD_ALLOW_*` variable.
  `beads.migrate_command` replaces only the migrate step, and its template
  gains `{{.Force}}`.

- **The native-store preflight no longer tells a city to set
  `beads.allow_schema_behind_migrate` for a database the setting cannot
  migrate.** For a database below the linked beads series' first schema
  (every Beads 1.4 database, at v74, once `gc` links Beads 1.5), or one whose
  pinned `bd` is of an older series, the reason `gc` records when it keeps the
  scope off its native store suggested the opt-in, which never migrates across
  a series. It now says why the opt-in does not apply and names bd's consent
  step, `bd migrate schema` (with `--force` on a proxied workspace or where bd
  names it), and `gc doctor --check bd-schema` for the exact command.

- **Session lookup by a rig-qualified name works again on a bead store that
  runs bd as a subprocess, with bd 1.5.** bd 1.5's `bd show` reads a selector
  holding `/` as a BDP path id, refused on a workspace not connected over BDP,
  and `ID@REV` as a revision pin, refused for a bd ID, instead of answering
  not found, so looking up a session by a name such as `rig/agent.name` failed
  instead of falling back to its session name and alias (#10354). bd and gc
  never mint an id holding `/` or `@`, or one starting with `-`, which bd
  reads as a flag, and the subprocess-backed store no longer addresses such a
  string as a bead id: a read answers it not found, as bd 1.4 did for a name,
  without running bd, and a write (update, close, delete, dependency, metadata
  and the conditional writes) refuses it as not a bead id, an error that also
  reads as not found. A batch write refuses only that id and writes the rest.
  A children read that meets such an id fails rather than leaving it out, so
  wisp garbage collection keeps a closure it cannot read in full. The store
  now passes bead ids to bd after `--`, and the workflow delete sweep refuses
  such an id the same way. A blocks edge to a target holding `/` or `@` no longer
  fails the work-outcome check of the store's ready read. Cities on gc's
  in-process store were unaffected.

- **A custom sling_query is checked on every OS, not only on Windows, for a
  bead ID gc does not address as one.** The sling_query receives the bead ID
  for `{}` as one quoted word, but bd reads a word starting with `-` as flags:
  `bd update {}` takes such an ID as its options. gc sling and the API's sling
  now refuse such an ID, an empty one, and one holding `/` or `@`, before
  running the sling_query, as they already did on Windows. These are the IDs
  gc's bd store never addresses as bead IDs, since `bd show` reads `/` as a
  path and `@` as a revision. In a convoy only that child fails and its
  siblings still route. bd and gc never mint an ID of these shapes. The
  Windows rule is unchanged.

- **`gc ready` reads a store as empty, with a warning, when it refuses a
  metadata-filtered read.** A Beads Cloud gateway in front of a cell that drops
  metadata filters answers a filtered ready read 501 (`unsupported`, naming the
  `metadata_field` or `has_metadata_key` parameter) unless the lane's matches
  fill the first page. `gc ready` failed the whole federated read on it, so
  every routed claim tier whose lane in that store was sparse or empty failed
  on every tick, and the rows the city's other stores held, a split city's
  local graph steps among them, were hidden. Now that store answers empty for
  that read and the other stores answer as usual. The store is not retried and
  is never read again without the filter. Only a read that pushed a metadata
  filter is answered this way: a 503, a 429, any other 5xx, a 501 that names no
  metadata parameter, a transport error, and the same refusal of a plain read,
  a claim or a write still fail. `gc ready` writes one
  `gc ready: warning: <store> store refused a metadata-filtered read
  (unsupported); ...` line to stderr, never stdout, and `gc hook` forwards it
  once per run. The controller relays the notice to `gc ready` through GET
  `/work/ready`'s new `notices` member and counts it in
  `gc.ready.leg_notices.total`.
  Known issue: on Beads Cloud with the gateway's metadata stopgap, a routed lane
  the server refuses reads as empty until the cell honors metadata filters, so
  a sparse but non-empty lane's work is not picked up from that store
  meanwhile. Local rig stores are unaffected. The single-store path
  (`bd ready --metadata-field` in the generated work query) still fails loud.

- **gc no longer acts on rows that a bead store returns outside a requested
  metadata filter.** A Beads Cloud cell (a `bd connect` / http scope) ignored
  `--metadata-field` on ready, list and count and returned unfiltered rows. The
  generated work query's routed tier then served other agents' routed rows.
  `gc hook --claim` already refused them, but a full window of them drained
  the seat while its own routed bead waited behind the window. An agent running
  the query from its prompt could claim one. The reconciler's pool-demand count
  counted them as this pool's demand. The default `on_boot` hook could reopen
  in-progress work routed to another template. Every generated single-store
  read that pushes `--metadata-field` or `--unassigned` / `--no-assignee` now
  re-applies those predicates with jq before anything uses the rows. That
  covers the routed, workflow-root migration and graph-anchor tiers, the
  pool-demand count, and `on_boot`'s two reads. The re-check matches what the
  server matches: a value bd stored as typed JSON (a route `42`, `true` or
  `null`) still matches `42`, `true` or `null`. Output jq cannot parse fails
  the query instead of being served. When rows are dropped the query writes a
  `gc work query: warning:` line naming the ignored flag, which `gc hook`
  forwards. The bd and native bead stores re-apply a read's metadata and
  unassigned predicates too, and log the first drop once per scope. Federated
  cities, which read through `gc ready`, already filtered client-side; their
  work queries are unchanged, and only their `on_boot` hook, which always reads
  through `bd list`, gains the re-check.
  A server that ignores the metadata filter but honors `--limit` can thin a
  routed tier to a false "no work" (a liveness cost, never a wrong claim) until
  the server is fixed.

- **Opening a hosted (http) bead store now rides out a brief overload.** When
  the store or a gateway in front of it answered the open with a 503 ("busy",
  "unavailable", the request was not sent), and that outlasted the beads
  library's own short retry, a one-shot command (`gc ready`, `gc bd`, an order
  or hook script) exited 1 and the order dispatcher skipped the order for the
  tick. gc now makes one more attempt after 1-2s, or after the server's
  Retry-After when that is longer, but only when that attempt, taking as long
  as the first, would end within 15s of the open's start, inside the caller's
  deadline, and inside the deadline `gc hook run` or an order's condition
  check hands its command (`GC_STORE_OPEN_DEADLINE`). A process makes one
  such attempt at a time, and after one is refused again it makes none for
  that store for 30s. A 4xx, any other error, and a local Dolt open are not
  retried.

- **gc commands on a split city no longer each re-read the whole work store
  when the controller's containment lease is unavailable.** A one-shot command
  (a hook, `gc ready`, `gc prime`, an order) that could not use the lease, for
  example after the first boot following an upgrade, after the lease lapsed,
  or after a recheck failed, re-ran the stranded-bead check itself. That check
  reads every bead in the work store. With dozens of sessions on a hosted
  (http) bead store, these concurrent scans overloaded the store, and the
  commands whose scans failed refused to run. Now only one command per binding
  runs the check at a time. The others wait up to 45 seconds and use the
  verdict it leaves beside the convergence marker. A command still waiting
  after that fails with a retryable "check in progress" error instead of
  starting a second check. A verdict is used only under the lease's own rules:
  the same binding files, work-store identity and build; serving or
  degraded-serving; and no older than the lease would allow for a check that
  slow, 10 minutes at most. A newer lease about the same state, or
  `GC_STORAGE_CONTAINMENT_LEASE=off`, still sends a command to its own check,
  and a build without a commit stamp shares no verdicts. The first boot after
  an upgrade now publishes a lease when it records the work-store identity in
  an older convergence marker. On a hosted (http) work store, the containment
  check and the priming and periodic refresh of the controller's bead cache
  may now run for up to 10 minutes instead of failing after 90 seconds. A
  store that keeps failing is still given up on after 90 seconds. The
  controller also rechecks a hosted store early enough that its lease does not
  lapse between rechecks, as long as a recheck takes under about three
  minutes. The bead cache no longer refreshes a store while a prime of that
  store is still running, or the other way round.

- **The controller no longer repeats a live demand read that just failed.**
  Every demand pass reads each work store live, its open work and its ready
  set. A store that cannot answer those reads within the read budget, such as
  a hosted HTTP bead store (Beads Cloud) under load, failed them after spending
  the budget, and the next pass, often already queued behind the failed one,
  started them again, which kept the store's server busy for every other
  client. Now a live demand read that fails, other than with a partial result,
  is skipped for that store for one patrol interval (at least 2 seconds), or
  for twice as long as the failed read ran, up to 5 minutes, when that is
  longer. Each further consecutive failure doubles the wait, up to 5 minutes,
  or one patrol interval when that is longer, and a successful read clears it.
  While both of a store's reads are failing, each waits for the longer of the
  two; a read that has not failed is never held, so a store whose other read
  still answers keeps serving it. A store that keeps failing still gets one
  read per wait, so the controller loads it less but does not leave it idle.
  Meanwhile each reconciler serves what it serves when the read fails: the v2
  reconciler keeps serving the store's last good read, as complete, while it
  is fresh (three patrol intervals from that read), the legacy reconciler
  counts the store's cached rows where it has them, and past that the store's
  demand is reported partial, which keeps sessions rather than draining them.
  The skip is logged once per wait, not once per assignee.

- **The v2 reconciler's once-a-minute demand repairs no longer re-read a store
  whose live demand read just failed.** This closes a gap in the backoff above
  for v2 cities: the repairs re-read every work store's open work and ready set
  live without it, so a store that kept failing was still read at least once a
  minute. Their reads now share the store's wait with the v2 reconciler's other
  live demand reads: a failed repairs read holds those too, which keep serving
  the store's last good read while it is fresh, and a successful read clears
  the wait. A process that runs no controller reads as before.

- **The v2 controller says when a store's live Ready read keeps failing, and
  what that stops.** Before, only the backoff's skip line, whose count kept
  rising, showed it. Once the read has failed three times in a row, the
  controller logs a warning: no new pool sessions start for templates whose
  demand comes from that store, and, across the city, work held by exited
  sessions is not released and demand repairs are skipped; `gc doctor --check
  v2-demand-migrations --check-timeout 15m --fix` applies the migration
  repairs meanwhile. The warning repeats at most every 15 minutes while the
  read keeps failing, and one line says when it succeeds again. The new
  `gc doctor` check `v2-demand-ready` reports the same state, with the count
  and how long it has lasted, from the running controller over its socket; it
  opens no store, and reports the state unknown when no controller answers.
  What the controller reads and does is unchanged.

- **The v2 reconciler no longer re-reads a slow store's demand back to back.**
  When a store's live demand read ran past the 10-second source deadline and
  answered, the read's late end started the next one at once, so a store slower
  than that, such as a loaded hosted http store, always had one demand read in
  flight. Such a store's next read now waits one patrol interval after the slow
  read ended, or as long as that read ran when that is longer, while the v2
  reconciler keeps serving the read it has. A gc sling or other controller poke
  may start it sooner, once as long as the slow read ran has passed since it
  ended. The wait is cut short where it would let the served read go stale
  before the next read could end, even if the next read ran twice as long, so
  the served demand stays fresh; reads that take most of the freshness window
  (from about 85 seconds at a 60-second patrol) are not paced and run back to
  back as before. A read that fails takes the existing backoff instead, never
  both. When the backoff skips one of a store's two demand reads while the
  other answers slowly, the answering read is paced, and the skipped read is
  still tried again when its backoff window ends, as before. A change to a
  paced store's demand is served at worst three patrol intervals, plus the slow
  read's run time, plus 10 seconds after it is written. A read that ends
  inside the deadline is read as before. With
  `GC_DEBUG` set, each paced read is logged with its run time and when the next
  may start.

- **gc sends no revision-fenced writes to a `bd connect` (http) scope through
  the bd CLI.** bd parses `--if-revision` on such a scope too, so gc treated the
  store as offering conditional writes. A Beads Cloud cell does not serve the
  revision check, and the hosted gateway reports its refusal as an unknown
  outcome (a 502), so a refused fenced write read the same as one that might
  have committed. A bd CLI store whose scope's `.beads/metadata.json` names the
  http backend now reports conditional writes as not offered, without running
  bd's `--help` probe: under `[beads] conditional_writes = "auto"`, the default,
  writes take the same unfenced path as a store without conditional writes, and
  under `"require"` they are refused with that reason.

- **Agent sessions and gc's bd calls ignore an exported `BD_REMOTE`.** From
  Beads 1.5, `BD_REMOTE` selects a saved remote for a `bd` call that does not
  name its workspace in the environment (`BEADS_DIR`, `BEADS_DB` or `BD_DB`).
  A city-scoped agent's session starts with `BEADS_DIR` unset, so its `bd`
  finds the workspace from its directory, and a `BD_REMOTE` exported in the
  shell that ran `gc start` would have sent that agent's reads and writes to
  another service. Agent sessions now start with it unset and keep it unset
  across a warm relaunch. Rig agents and gc's own `bd` calls name their store
  in `BEADS_DIR`, which bd puts ahead of `BD_REMOTE`; they run without it too:
  gc's store, lifecycle, probe, order and order-condition `bd` calls, the
  API's sling queries and the bd provider script. An order's `[order.env]` may
  not set it. An explicit `bd -R <remote>` is unchanged. A `[workspace.env]`,
  provider or agent `BD_REMOTE` still reaches that city's sessions, but gc's
  own `bd` ignores it. On Windows, this scrub and the existing migrate-consent
  scrub now match variable names regardless of case.

- **gc's bd calls, agent sessions, orders and gates never use a personal bd
  remote or a saved bd login.** From Beads 1.5 (named remotes), bd sends the
  login a user saved with `bd remote login <url>` for a workspace connected to
  that URL, instead of the `BEADS_HTTP_TOKEN`, token command or credentials
  file gc projects, while gc's own in-process store never reads saved logins.
  One `bd remote login` for a city's Beads Cloud URL, by an operator or by an
  agent, therefore made the city's bd processes authenticate as that login
  while gc's store kept the city's credentials. gc now sets bd's opt-out,
  `BD_NO_PERSONAL_REMOTES=1`, for every bd it starts, the bd provider script,
  order conditions and gates, and pins it for agent sessions; with it set, bd
  also ignores `BD_REMOTE`, `bd connect NAME` directory bindings and the
  user's default remote. An order's `[order.env]` may not set it; a
  `[workspace.env]`, provider or agent value still applies to that city's
  sessions. A bd older than 1.5 ignores the variable. The supervisor
  dashboard's bd probes and T3 threads carry it too. Sessions created before
  the upgrade keep the environment they started with until they are recreated
  (`gc stop`, then `gc start`). Outside gc, a personal `bd remote login` keeps
  working in your own shell.

- **gc refuses a bd too old to read a Beads Cloud city's credential method.**
  From Beads 1.5, a credentials-file section can select a method
  (`method = client_credentials` or `method = helper`). gc's in-process store
  reads it, but a bd older than 1.5.0 reads only `password` and sends no
  credential, so gc's own bd commands and agents' bd were refused while the
  store worked. gc start, the supervisor's city start and gc doctor's
  `bd-version-range` check now refuse that pairing, naming the scope, the
  section and the fix. A section that keeps a `password` beside its method
  still works with an older bd and is not refused. `GC_BD_VERSION_GUARD=warn`
  turns the refusal into a warning, as it does for an out-of-range bd.

- **Opening a `bd connect` (http) store no longer stalls the process's other
  store opens.** gc opened such a store, and read its issue prefix from the
  server, inside the one process-wide window it uses to project a Dolt store's
  environment. The supervisor runs every city in one process, so a slow server
  or a slow credential exchange held up every native store open in it, local
  Dolt cities included, for up to the 120-second command budget. An http
  store now opens outside that window, reading the same credential environment
  its later requests read.

- **A bd request that never reached the store is not "bead not found".** A
  missing credential helper fails with the shell's `...: not found`, an
  expired helper session with `session not found`, and a refused key with
  `api key not found`; gc's not-found classifiers, for bd subprocesses and
  for the in-process store, read those as a missing bead, so a lookup that
  never got an answer could "prove" a live bead absent. Credential-command,
  credential-refresh, authorization and connection failures, and any
  request-level refusal, are no longer misses. gc also stops a batched
  `bd dep list` on the same failures bd's own batch stops on (any 5xx, an
  unreachable server, a failed credential command, a canceled or expired
  command) instead of retrying it with one `bd dep list` per bead.

- **A refused batched dep list is an error, not "no edges".** A multi-id
  `bd dep list` that bd serve refuses part way through (a 401, 403, 407 or
  429) exits with the refusal as its `--json` envelope after warning about
  the ids it skipped. gc read the skip warnings as "not found", so the batch
  answered an empty map: close announcements dropped their blockers and the
  wisp GC closure walk stopped early. The batch now fails, a credential or
  rate-limit refusal is reported as such, and close announcements leave the
  edges unconfirmed instead of retrying with one `bd dep list` per bead
  against the refusing store.

- **`gc bd heartbeat` works on a server that keeps no claim leases.** A Beads
  Cloud project does not serve `issues.heartbeat`, so bd refused every
  heartbeat there, and `mol-do-work`, which tells an agent to stop when a
  heartbeat fails, stopped every agent right after its first one. When bd
  refuses a heartbeat only because the server lacks that capability, gc now
  checks the claim instead: the bead must be `in_progress` and assigned to the
  caller's actor (`BEADS_ACTOR`, or `BD_ACTOR`). The heartbeat succeeds while
  the claim is held, and fails, naming why, when the bead is closed, released,
  gone or held by someone else, so the formula's stop rule still means the
  claim is lost. The check only reads; it never takes a claim back. Without an
  explicit actor, or for any other heartbeat failure, bd's own error is
  reported as before.

- **The control dispatcher starts on Windows.** The core pack's
  `control-dispatcher` ran a `sh -c` script, which a Windows session refuses,
  so graph workflow control beads were never processed there. Its
  `start_command` is now `{{.GCBin}} convoy control --serve --follow
  '{{.Agent}}'`: the new `{{.GCBin}}` template variable runs the gc binary
  `GC_BIN` names, or `gc` from `PATH`, in the platform's shell (a `sh -c`
  exec wrapper on Unix, a PowerShell call on Windows).
  `gc convoy control --serve --follow` now picks the workflow trace itself,
  with the same precedence (`GC_WORKFLOW_TRACE`, then
  `GC_CONTROL_DISPATCHER_TRACE_DEFAULT`, then
  `.gc/runtime/control-dispatcher-trace.log`), and creates its directory.
  Each running control dispatcher restarts once after the upgrade, because
  its start command changed.
- **A session start that dies at once is retried with the options it had.** For
  a provider with a `resume_command`, gc went back to the command stored on the
  session, which carries neither the `opt_*` options of the work bead nor the
  session's own: the retry could run another model, or without the sandbox the
  bead asked for.

- **A claim whose answer was lost is no longer abandoned.** A Beads Cloud
  gateway that loses a cell's answer replies `502 outcome_unknown` ("it may
  have been applied"), and bd reports the claim as failed. `gc hook --claim`
  then skipped the bead (or drained) and `gc bd update <id> --claim` exited 1,
  so a bead that was now `in_progress` and assigned to the caller was left
  with nobody working it; a cell serves no reclaim or sweep to hand it back.
  A failed claim is now settled by reading the bead back; the settle never
  replays the claim:
  in progress and assigned to the claim's actor, it is handed out as claimed
  (`gc bd update --claim` answers as a successful claim and says why on
  stderr); in progress for someone else, or closed, it is a lost race; still
  unclaimed, it is a failed claim, as before. When the bead cannot be read
  back either, `gc hook --claim` stops with exit 1 instead of claiming other
  work or draining, and `gc bd update --claim` says the claim may still have
  landed.

- **A claim bd 1.5 refuses as blocked is a claim not won, not a failure.**
  From bd 1.5, `bd update <id> --claim` refuses an issue that still has an
  open local blocker ("cannot claim blocked issue: ..."), and writes nothing.
  gc's bd-backed store did not know that refusal, so `gc hook --claim`
  recorded a failed claim for a routed bead and stopped with exit 1 on a
  ready assignment. It is now treated like bd's other refusals by the bead's
  own state: the hook moves on to other work, and `gc bd update --claim`
  replays bd's refusal without reading the bead back. bd 1.4 never prints it.

- **The supervisor retries a parked city as soon as its bd binary changes.**
  A city whose init failed waited out its backoff even after the operator
  replaced bd, and a structural failure (a bd schema gate) parked it for an
  hour. The supervisor now remembers the city's bd binary (its workspace
  pin, else `bd` on `PATH`) at each init failure; when the binary differs at
  the next start attempt (upgraded, downgraded, replaced, installed or
  removed), it clears the backoff, structural included, logs
  `bd binary changed since the last init failure; retrying now` and retries
  the city at once. A bd that stays missing or unreadable is no change.

- **gc no longer opens a plain MySQL session on a bd 1.4 proxy's data port,
  and the Dolt cleanup reaper keeps bd 1.4's Dolt child (forward-port of
  #9882).** A bd 1.4 proxy accepts only bd's BDPROXY1 handshake there and
  marks its `proxy.pid` with `control_proto`. For a marked proxy, the
  `beads-store` doctor check now reports it as not probed instead of
  stalling for the probe budget, and the proxied lane's guard tick never
  re-reads cursors behind a marked record. Provider-owned project-identity
  reconcile (`gc init` and new rigs on the proxied topology) no longer
  dials a marked proxy either: it leaves the identity bd wrote at init in
  place, says the database layer was not reconciled, and lets init finish
  instead of timing out on every retry. The reaper now recognises a Dolt child launched from
  `proxy-child.launch-config.yaml` beside a live bd proxy, as it already did
  for `config.yaml` and `proxy-child.runtime-config.yaml`.
- **gc no longer sends a typed dependency literal stored as a blocks target
  to a store.** bd before v1.4 stored `bd dep add <row> discovered-from:<id>`
  (or `related:<id>`) as a blocks edge to that whole string. bd files such a
  target as an external reference, since its bd id prefix (`discovered-`) is
  not its dependent's, and never blocks on it. gc now gives an edge of
  exactly that shape, a target that holds a ':' and that bd files as
  external, the answer it gives a target no store holds, without reading it:
  on a split city the ready gate holds the row and the in-progress tier
  reports the blocker unresolved, a drain holds its item behind a
  cross-store gate the release pass keeps open as unresolved, and the
  `dangling-blocking-edges` doctor scan reports the edge; on a city with no
  class binding the in-progress tier omits it, as bd does; the work-outcome
  veto of bd Ready and of the native store's Ready (the path a `bd connect`
  scope takes by default) ignores it; and `gc storage migrate`, the city
  copy and `--from-rigs` alike, does not look for it in the city's other
  stores, dropping and recording the edge as one whose blocker no store
  holds. A store that refuses such an id (a ':' in a URL path) no longer
  fails the whole read, the drain or the migration, on every pass.
  `gc doctor --fix` re-reads the id with a live read of its own in every
  store before it removes the edge: it keeps the edge when a store returns
  the bead, and keeps it and reports the row while a store cannot be asked
  (unreachable, a failed credential command, a 401, 403, 407 or 429, a 5xx,
  a deadline). Every other id is read as before, including an id holding a
  ':' with its dependent's prefix (bd accepts `bd create --id gc-a:b`) and
  every drain-control, manifest and row id.
- **The opt-in proxied native lane declines a bd 1.4 proxy cleanly.** With
  `GC_BEADS_PROXIED_NATIVE=1`, or inside the `gc storage migrate` window
  that forces the lane on, a proxy whose `proxy.pid` carries bd 1.4's
  `control_proto` marker is now declined from the record, before any dial
  and without a bd verb, with the terminal verdict `data_auth_required`, and
  reads take the bd front door. The lane used to probe that data port anyway
  and report the healthy proxy as `backend_unreachable`, a misleading
  verdict that a long-lived open retried on every pass.
- **gc's managed Dolt server confines SQL file access on main too (#9902).**
  The `secure_file_priv` hardening that shipped in 1.5.2 is now on main:
  the managed `dolt-config.yaml` (from both gc and the `gc-beads-bd.sh`
  fallback) sets `secure_file_priv` to a verified private directory beside
  the config, and a managed start fails closed when that directory cannot be
  verified. See the 1.5.2 entry for the directory checks and remedies.
- **`gc stop` stops asking a bead store that refused (#9903).** When no
  controller serves the city and the store refuses the stop's first read
  (bd 1.4 over stores still at the bd 1.3 schema, for example), `gc stop`
  prints the refusal once, says it is stopping sessions without bead
  bookkeeping, and stops the sessions the runtime reports without reading
  the store again. It used to read the refusing store once per configured
  agent and pool, each read through gc's bd transport also running a
  provider health and recover cycle, and could run past five minutes. The
  sweeps that need the store (recorded sessions an unattested runtime
  cannot list, starts left creating) are still reported unread, so such a
  stop finishes its work but is not confirmed.
- **`gc hook --claim` no longer panics on Windows.** mvdan.cc/sh v3.13.1
  translated the glob `*[![:space:]]*` in the generated work query into a
  regexp with no closing bracket, so the work query's identity loop
  panicked in `regexp.MustCompile`. mvdan.cc/sh is now v3.14.1, which fixes
  bracket expressions holding character classes.
- **`gc convoy create` ignored an explicit `--rig` (#8696).** The convoy
  landed in the first issue's store, or in the city store when no issues
  were given, so an empty convoy created with `--rig <rig>` could never
  track that rig's beads: every later `gc convoy add` failed with
  `bead not found`. The convoy now lands in the named rig's store. The
  value is a rig name, matched as `gc bd` and `gc formula` match it. A
  non-empty `--rig` that names no rig (including the city name and
  path-looking values such as `./dir`, `dir/` or an absolute directory,
  which convoy create used to accept by ignoring the flag), a rig with no
  path binding, or an issue whose prefix routes to another store now
  fails before anything is written. An empty `--rig` and runs without
  `--rig` keep the old placement.

- **`gc reload --json` no longer drops the controller's warnings (ga-bbhl94).**
  The text output printed each warning to stderr, but the JSON result
  carried none, so an automation operator reading only the document could
  not tell a clean reload from a degraded one. The result now has an
  optional `warnings` array of strings, verbatim and in encounter order,
  omitted when there are none (`schemas/reload/result.schema.json`).
  `schema_version` stays `"1"`; in JSON mode the controller's warnings now
  appear in the document, where before they were dropped (stage-1 MCP skip
  notices may still print to stderr after the document), and the failed,
  busy and timeout outcomes and `gc supervisor reload` are unchanged. A consumer must ignore keys it does not know.

- **Adopting or restarting with a bd store bound to a loopback Dolt server
  gc does not run works.** A store `bd init --server --external` bound to a
  dolt sql-server on `127.0.0.1`/`localhost`/`::1` was classified as gc's own
  managed server by its host spelling alone: `gc rig add --adopt` ran gc's
  init op over it and failed (`managed Dolt server unreachable while
  inspecting existing store`), and in a city on that server the
  `gc.endpoint_origin` stamp made every later `gc start` fail. A loopback
  binding is now gc's only when its port is one gc's managed-Dolt runtime
  record for the city names (`.gc/runtime/packs/dolt/dolt-state.json` or
  `dolt-provider-state.json`); a record gc cannot parse is an error naming
  the file. One rule still answers first: in a city gc has run Dolt for, a
  store whose database already has a directory in the city's data dir
  (`.beads/dolt/<database>`, which `gc rig remove` leaves in place) is gc's
  whatever its port, so give a store you adopt from your own server a
  database name gc does not keep there. The boot port sync (and the
  publication and `gc rig add` paths that share it) no longer stamps
  endpoint keys into, writes, or removes the port file of a bd-owned store,
  hosted or loopback; and `gc doctor`'s `dolt-drift` check no longer reports
  such a store's own port file as drift. Like every store gc does not serve,
  such a store does not get gc's bead types on start: after adopting one,
  run `gc doctor --fix --check custom-types:<rig>` once. A store an earlier
  gc already stamped needs a one-time repair: restore its pre-adopt
  `.beads/config.yaml` (or drop the `gc.*` keys adopt appended), then adopt
  again.

- **`gc bd release-if-current` exits 1 for a bead its store does not hold.**
  It printed `skipped` with exit 0 whenever nothing was released, including
  when the store it ran against held no such bead, and the core orphan-sweep
  order reads `skipped` as "someone else holds it". The bead is now read back
  from that store before the verdict: a bead the store does not hold exits 1,
  as does a failed read-back, and a bead it holds under another assignee or
  status still prints `skipped` with exit 0.

- **`gc lint` no longer flags bd's hidden flag aliases as unknown.** The bd
  flag tables now list `bd create`'s `--label`, `--body`, `-m`/`--message`
  and `--description-file`, `bd update`'s `--body`, `-m`/`--message`,
  `--description-file` and `--acceptance-criteria`, and `bd close`'s
  `--resolution`, `-m`/`--message` and `--comment`, which bd accepts without
  listing them in its help. A prompt or script using one of them no longer
  gets an unknown-flag finding.
- **`gc bd` passes bd's hidden flag aliases through.** `gc bd close` with
  `-m`/`--message`, `--resolution` or `--comment`, and `gc bd update` with
  `--body`, `-m`/`--message`, `--description-file` or
  `--acceptance-criteria`, used to stop with "cannot safely verify bead IDs
  (unrecognized flag ...)"; they now run. `gc bd create` reads the token
  after a valueless `--description-file` as that flag's value, as bd does,
  so a `--metadata` there is no longer checked as a flag of its own.
- **`gc agent-script`'s `bd_claim` and `bd_update` fail when the city config
  cannot be loaded.** They used to run the write in the agent's default
  store, so a city-scoped agent's claim of a rig bead could land in the
  wrong store. The action now fails with the load error and runs no `bd`.

- **The orphan sweep protects malformed claim rows and keeps sweeping.** A
  claim whose bead id or assignee contains a tab, newline or carriage return
  is protected and named, never asked about or released, since it could
  forge a row of its own. A scope whose in-progress listing cannot be read is
  dropped for the pass (its claims kept) while the other scopes are still
  swept; one unreadable listing used to empty the whole pass.
- **The orphan sweep releases a dead pool session's claim in a rig.** Its
  release named no store, and `gc bd release-if-current` picked one from its
  arguments, trying the assignee too: a pool session's bead id carries the
  city's prefix and exists in the city store, so the release of a rig bead
  went there and was skipped. `gc bd release-if-current` now routes by the
  bead alone, and the sweep names the rig (`--rig`) for a rig claim.

- **The supervisor built `/status`, `/agents` and `/rigs` slowly on cities
  with many unlimited pools (#8453).** Each unlimited pool listed the
  runtime's sessions on its own, so on tmux every pool forked
  `tmux list-sessions`: a 676-pool city paid 676 forks per `/status` build
  (about 11 s of an 11-13 s build), 676 per `/agents` and 1,344 per
  `/rigs`. Each request now lists the runtime once and answers every pool
  from that listing; a failed or partial listing still falls back to one
  listing per pool. In a benchmark shaped like that city, at 1 ms per
  listing, a `/status` build drops from about 717 ms to under 2 ms and
  `/agents` from 2.99 s to 2.25 s. A StoreHealth measurement whose
  closed-history list fallback outlasts its 1 s read budget is also kept for
  the store-health cache TTL (3 minutes) instead of being retried on every
  full `/status` build, saving about 1 s per build on cities whose remote
  bead backend cannot count closed history. Every other StoreHealth failure
  is still retried on the next build, so a transient store error clears as
  soon as the store recovers. The response bodies are unchanged.

- **`gc status` and `gc rig status` showed the state the previous run saw
  (#8453).** The supervisor answered `/status` from a response it had saved,
  however old, and rebuilt it in the background for the next caller, so a
  run more than about 3 s after the previous one printed that run's state,
  often minutes old. Both commands now ask the server for a body built for
  the read (`?fresh=true`), which it waits up to about 10 s for before
  answering with the saved response and its age; the dashboard and other
  pollers keep the saved response and its background refresh.

- **The supervisor API route printed different JSON from the local route
  for the commands supervisor-hosted cities read through it (#8453).**
  `gc session list` printed a different document and dropped
  `agent_name`, `transport` and `worker_dir`; `gc beads list`/`show`
  wrapped a local city's output in an envelope; `gc convoy list` and
  `status` used another schema and left `child_ids` and `dangling_tracks`
  empty; `gc rig status` lacked `session_id` and named pool instances
  differently; `gc mail count`/`check` echoed the raw recipient and stopped
  counting at 100; `gc session peek` printed nothing with exit 0 for
  sessions the local route peeks or refuses; and `gc status` lacked rig
  `prefix` and default sling targets and dropped `beads.proxied`. Each now
  prints its local schema on both routes (see Upgrading Notes), and a test
  in `cmd/gc` fails for any routed read without a same-state local/API
  comparison.

- **`gc status --json` and `gc rig list --json` validate against their own
  published schemas (#8453).** Both closed schemas left out keys the
  commands print, so a strict validator rejected every status read from a
  supervisor or controller and any city whose rig sets
  `default_sling_targets`.

- **`gc beads list` and `gc convoy list` no longer print a shortened list
  when a bead store cannot be read (#8453).** Both now fail with exit 1 and
  name the store on every route. `gc convoy list` leaves out a store only
  suspended rigs read, on both routes.

- **A bead with `no_history` prints that field the same way on the API
  route as on the direct read** (#8453).

- **`_cache_age_s` and `X-GC-Cache-Age-S` report the bead cache's real age
  (#8453).** The supervisor wrapped its bead cache in a policy store that
  hid the cache's age, so every API read reported 0. A read whose body
  comes from the cache reports its real age now; `GET /rigs`,
  `GET /maintenance/status` and a suspended city's `GET /status`, whose
  bodies do not, report 0. See Upgrading Notes for the cache-age footers.

- **A stop during a workflow finalizer now ends the control dispatcher.**
  `gc convoy control --serve` installed a signal handler for each
  workflow-finalize control, so a SIGTERM or Ctrl-C that landed while the
  finalizer waited on the source-workflow lock was caught instead of ending
  the process: the dispatcher kept serving until the stop's grace ran out, and
  the canceled lock wait quarantined the finalizer and left its source bead
  open. The dispatcher now keeps the default signal disposition, as it does
  for every other control kind: a stop ends it at once and leaves the
  finalizer open for the next dispatcher to retry. The one-shot
  `gc convoy control <id>` behaves the same way.

- **Formula human gates are now announced and re-nudged.** A `[steps.gate]`
  with `type = "human"` used to create a gate bead with no machine-readable
  type, so the core `notify-on-human-gate-creation` and
  `renudge-stale-human-gates` orders, which selected only bd's `await_type`,
  never mailed anyone about it. The declared gate type is now stamped on the
  gate bead as `gc.gate_type`, and both orders select on it as well as on
  `await_type`. On a split city the re-nudge sweep now finds these gates in
  the class binding, and both orders' hint now reads `gc bd close <id>`,
  which a split city serves for a binding-held gate (`gc bd gate resolve` is
  refused there). A formula gate is created, and announced, when the formula
  is instantiated, which can be before the gated step's `needs` finish. When
  the re-nudge sweep cannot list formula gates (one store is unreadable), it
  says so and records the run as partial (`order.skipped`) instead of reading
  the failure as no gates. Gates created before this change carry no stamp and
  stay unannounced; close or re-pour them.

- **Split cities seat a released graph step on the next controller pass.**
  On a city whose `[storage.classes]` serves the graph class from a
  binding, the v2 reconciler read the binding's ready work only from the
  external-reads lane's recording, which refreshes about every 20 seconds at
  the 15-second patrol, so a step released by a blocker in the binding waited
  for that recording before it got a seat. A step whose every blocker lives in
  the binding's own namespace needs no other store, and the controller now
  judges it from the binding's cache in the pass; a step with a blocker
  anywhere else is still served from the gated recording.

- **The core orphan-sweep order judges claims on graph steps in a
  split-storage city.** On a city whose `[storage.classes]` serves the graph
  class from a binding, `gc bd list` answers from a work store only, so the
  order never listed a molecule step's claim: a step held by a dead session
  stayed `in_progress`, and a claim it should keep was never named. It now
  also reads claims with `gc ready --status in_progress` (the city store,
  serving rigs and every class binding, across both storage tiers, so
  wisp-plane claims too), judges each claim once, and declares a federated
  read it could not complete as a partial outcome.

- **Split cities now start sessions for binding-resident steps that carry
  worktree evidence.** On a split-storage city, a rig-rooted graph step lives
  in the relocated class binding, which the pool demand probe reads under the
  city key. The pool-trigger worktree evidence guard compared the step's
  owner (`gc.root_store_ref`, e.g. `rig:alpha`) with that city key and
  refused the step on every tick, silently, so no session ever started for a
  step stamped by `gc worktree ensure`. Rows read from the class binding now
  take their owner from their own `gc.root_store_ref`, which
  `worktree.Verify` still checks against the on-disk provenance; work-ledger,
  rig-store and cross-rig rows keep the strict store comparison (ga-8tpvb).

- **A pool session no longer claims routed work bound to another session's
  managed worktree.** When several ready beads for one pool each carried a
  managed worktree (`gc.work_dir` with complete gc worktree ownership
  metadata), the controller started a session inside each bead's worktree,
  but `gc hook --claim` handed each session the first unassigned bead in the
  routed window, so work ran in one checkout and on one branch while the bead
  named another. The fresh-claim tier now skips, for a pool session, any
  unassigned bead whose managed worktree is a different directory than the
  session's own; that bead is left to the session started inside it. A pool
  session running inside a managed worktree also leaves unassigned work that
  names no managed worktree, which would otherwise run on another bead's
  checkout and branch; the controller starts a session in the pool's own
  directory for it, and a session already there takes it, even when that
  directory is inside a managed worktree. Plain `gc hook` leaves the same
  beads out of that session's listing and, like the claim, moves on to a
  later store when a store holds only such beads, so a prompt that lists work
  and then claims it by id cannot take them either. When these checks leave
  a session nothing to claim from any store, `gc hook --claim` names each
  such bead on stderr. A worktree probe that cannot tell (git timed out, or a
  provenance record that cannot be read) is named on stderr by both commands
  and counts as no managed worktree. A user-created session row from before
  manual sessions were marked as such counts as manual here, as it does for
  the controller. Named, manual and session-less claimants and assigned work
  claim as before.

- **The legacy session reconciler no longer re-points a running pool session
  at work in another directory.** The legacy reconciler (the default when
  the v2 allocator is unavailable, for example a single-store city on the
  `bd` CLI store) reused a running pool session for new work and rewrote its
  recorded `gc.work_dir` to the new bead's directory without restarting it.
  `gc hook --claim` read that as the session's own directory, so a session
  running inside one managed worktree claimed work bound to another worktree,
  or to none, and ran it in the wrong checkout. Such work now gets a fresh
  session in its own directory. When the pool is full, work bound to a
  managed worktree waits while one idle session running elsewhere is
  retired to free its slot, even at a `min_active_sessions` floor: the
  controller drains it and closes its session bead, and the work then gets
  its fresh session. Work bound to no worktree may still go to such a
  session when no fresh session can start; it then keeps its directory, and
  its claim decides whether it runs that work there. A session whose agent is
  not alive (stopped, or a pane whose agent process died) moves as before,
  and the v2 allocator is unchanged.

- **Pool demand across stores names work in the order sessions claim it.**
  In a city whose routed work spans more than one bead store, the
  controller listed pool demand store by store, while `gc hook --claim`
  reads the merged stores in the canonical ready order (priority, then
  creation time, then id) through a bounded window. A new session could be
  started for a bead its window served last or not at all. Demand is now
  named in the same canonical order, so the session started for a bead finds
  it at the head of its window. Single-store cities are unaffected.

- **The core pack no longer ships the `wisp-compact` order, which never
  selected a wisp.** The order's script picked its targets from `gc bd list
  --json --all -n 0`, but every bd release gc supports (1.4.0 and later) omits
  ephemeral rows from `bd list` unless `--include-infra` (or, from bd 1.3.1,
  `--include-ephemeral`) is passed. Every hourly run therefore listed every
  durable bead, found no wisp, and was recorded as a successful run that
  changed nothing. Repairing the read would have deleted read mail after 24
  hours and moved live wisps out of the ephemeral tier that agents query.
  Closed and stale wisps are already handled elsewhere: on bd 1.3.1 and later,
  the `reaper` order purges closed wisps-plane rows after its retention window
  and keeps any a live bead still depends on, and reports stale open wisps;
  `[mail]` retention covers read mail; and the controller wisp GC (`[daemon]
  wisp_gc_interval` and `wisp_ttl`) collects expired wisps, including on
  split-storage cities, where `gc bd` refuses the script's writes. (#4937)

- **An `[[orders.overrides]]` entry that matches no order no longer cancels
  the overrides listed after it.** The controller and the API's order views
  applied overrides in config order and stopped at the first one naming an
  order the scan did not find: a retired or renamed order, a typo, an order
  its own file disables, or one `[orders] skip` removes. They logged that
  error and ran with every later override ignored: an `enabled = false`
  listed below such an entry no longer kept its order from running, and
  disabling an order through the API, which appends its override, had no
  effect. Every override that matches an order now applies. `gc order`
  commands still exit 1 on a bad override, and now name every bad override at
  once.

- **The v2 reconciler alerts when it refuses a work item for unusable
  worktree evidence.** A ready pool work item whose `gc.work_dir` /
  `gc.worktree_*` metadata is incomplete or conflicting, or names another
  bead or store, gets no session. Under v2, the default reconciler, the pool
  refused it on every pass and reported nothing, so the item starved
  silently while the legacy reconciler printed a skip line every tick. v2 now
  alerts once per work item and cause while the refusal lasts: a
  `v2 planner: alert worktree-refused: ...` line on controller stderr naming
  the work bead, the pool and the problem, a `reconciler.alert` event whose
  subject is the work bead, and a `worktree-refused` count in the
  `reconcile.pass` record's `alerts`. A refusal while a failed worktree
  verification backs off is not re-alerted; the create attempt already
  logged it.

- **Sessions no longer inherit a native store open's temporary environment.**
  While gc opens a native Dolt store it briefly rewrites its own process
  environment: it clears the `BEADS_*` and `BD_*` variables and sets the
  store's server, database and git-author variables. A session started in
  that window (subprocess, acp, tmux and herdr setup commands, runtime
  capability ops, and the nudge and submit pollers) copied those values for
  its whole life. A rig worker could then read the city's database name on
  the rig's server, see no work, and stall while demand kept rising; it
  also lost `BD_BIN` and ran with `GIT_AUTHOR_NAME=gc`. These spawns now read
  the process environment under the same lock the open holds, so a session
  start waits for an in-flight open to restore the environment first.

- **A pool seat waiting on a pre-assigned step that is still blocked is no
  longer reported stranded, and the same seat resumes to run it.** A graph
  claim pre-assigns its continuation group's later steps to the claiming
  session. When that session finished its step and drained while such a step
  was blocked, the controller emitted `session.stranded` and, 2 minutes later,
  released the step and closed the seat, so the step ran in a fresh seat
  without the conversation. The seat now stays parked (asleep, holding the
  step) until the step is ready, then wakes in place and resumes its
  conversation in the work dir it ran in, even when the step's binding would
  derive another (a managed per-bead worktree, pack metadata, a changed
  `work_dir`); a recorded dir that is gone or in another rig is re-derived,
  and the seat starts fresh there. A parked seat takes no pool cap headroom; a
  slot-bounded pool unparks its oldest seats while its slots are full (a seat
  it unparks parks again, unrepaired, if a slot frees first); and a seat
  parked for 24 hours falls back to the stranded repair. When the step turns
  ready at a full rig or city cap, the seat competes with the other existing
  seats by bead priority. If it loses while the controller keeps no other seat
  of its agent, it is closed and the step returned to the pool, so the step
  runs in a fresh seat as before; otherwise it still wakes, past the cap.
  `session.stranded` now fires only for seats that do not park: a seat holding
  started work, a crashed seat, a seat its idle timeout stopped, a fresh-wake
  seat, a seat a full slot-bounded pool unparks, or a parked seat past its
  bound. The core pack's `cascade-nudge-on-blocker-close` order no longer
  nudges (and so wakes) the assignee of a dependent that another open blocker
  still holds.

- **`gc prime --strict` fails on a `prompt_template` that does not render.**
  A `.template.md` (or `.md.tmpl`) prompt_template that failed to parse or
  execute, such as one calling an undefined function `{{base_branch}}`, was
  reported on stderr while `gc prime --strict` printed the raw template text
  and exited 0, so lint wrappers saw success. It now exits non-zero, prints
  the render warnings and
  `gc prime: prompt_template "<path>" for agent "<agent>": <error>` on
  stderr, writes nothing to stdout, and in hook mode leaves the session's
  `session_key` unset. Strict checks only the templates gc prime renders,
  and stops at the agent whose prompt it prints, so a fallback agent from
  `GC_TEMPLATE` that is never reached cannot fail it. Fragments appended to
  the prompt (`global_fragments`, `inject_fragments`, `append_fragments`)
  still only warn when missing or broken. Without `--strict` the raw-text
  fallback is unchanged. (#8149)

- **A rotation that stops after renaming the event log no longer hides its
  events from the log's head or from a resuming watcher.** A rotation renames
  `.gc/events.jsonl` to an `events.jsonl.rotating-*` file and then writes the
  fresh log's first event; when that write fails (a full disk), the fresh log
  stays empty until the next event. Meanwhile `gc events --seq` reported a
  head below the rotated events, and a watcher resuming from a seq among
  them, such as `gc events --follow --after <seq>`, skipped the rest. The
  head now counts the rotating file, and a resume replays it, with or without
  an active log.

- **An MCP server one agent's provider cannot receive no longer stops the
  city.** Servers from the city's `mcp/` directory, a rig pack, or an import
  reach every agent in that scope. When one agent's provider could not
  receive one of them, such as an HTTP server for a `cursor` agent (whose MCP
  config carries only stdio servers), `gc start` and the supervisor failed the
  whole city with `cursor MCP projection does not support http server`, and an
  agent on a harness without MCP support, such as `copilot`, never started.
  Gas City now leaves such a server out of that agent's MCP config, starts
  the agent without it, and warns once, naming the agents, the servers and
  the reason. A server in the agent's own `agents/<name>/mcp/` directory is
  still an error for that agent, which does not start, while the rest of the
  city does. Agents whose sessions use ACP receive every server in-band, as
  `gc session new` already gave them. `gc mcp list` lists skipped servers
  under "Not projected" (`skipped` in `--json`) instead of as projected, and
  `gc start`, `gc reload`, `gc doctor`, `gc config show` and `gc import add`
  warn about skipped servers and agents that cannot start. Under a
  supervisor, `gc start` and `gc reload` work the warnings out on the
  invoking shell's `PATH`, which can differ from the supervisor's; the
  supervisor log is authoritative.

- **A config reload now projects MCP config.** Stage-1 MCP projection ran
  only when a city started, so a server added or changed in a running city
  drained the agents it reached and restarted them against their old
  scope-root config. It now also runs on every applied config reload,
  before that tick's restarts.

- **An agent whose provider does not resolve no longer stops the city when
  MCP servers are in scope.** Every provider a city declares has an implicit
  agent, and that agent inherits the city's MCP servers. When one declared
  provider's binary was missing, such as one `gc init` wrote to `city.toml`
  that was never installed, `gc start` and the supervisor failed the whole
  city with `agent "codex": provider not found in PATH`; so did an agent
  whose provider is not in the catalog or not set. Stage 1 now skips that
  agent with a warning and projects the rest of the city; the agent's own
  session start still reports the provider. Stage-1 warnings now name their
  city, and name an implicit agent with its provider.

- **gc no longer replaces a project's own MCP servers.** With any MCP server
  in scope, gc took over each provider-native MCP file it projected into:
  at the city root and every rig root when the city started, and in an
  agent's own work dir when its session started. It replaced the file's
  servers with the catalog's, so a rig repository's committed `.mcp.json`
  lost its team servers (the original was saved under `.gc/mcp-adopted/`),
  and they silently stopped working. gc now leaves a file alone when
  adopting it would drop content it does not manage, as listed under
  Upgrading Notes. It warns which agents start without gc's servers there,
  once until the file's content changes or the refusal clears; for a
  session's own work dir, the warning comes from the controller, since a
  session's pre-start output is not kept. A parse error names the line and
  column only, never the file's text, which can hold a secret.
  `gc start --dry-run`, `gc mcp list` ("Not delivered"), and the new
  `mcp-adoption` doctor check show these files. The doctor check also lists
  files an earlier gc took over while they held servers the catalog still
  does not define, and where their definitions are saved. A provider MCP
  file that is a symlink, such as a `.cursor/mcp.json` linked to
  `.mcp.json`, no longer fails the start of a city whose agents use that
  provider, with or without MCP servers in scope, and an empty Gemini,
  Cursor, OpenCode, or MiMo Code settings file no longer fails projection.

- **`gc start --dry-run` no longer rewrites MCP config, skill links, or
  `.gitignore` in the city and its rigs.** The preview ran the stage-1
  passes for real while printing "No side effects executed": it adopted
  provider-native MCP files (a rig's own `.mcp.json` was rewritten to hold
  only gc's servers, its old content saved to a snapshot under
  `.gc/mcp-adopted/`), linked skills into `.claude/skills/` and the other
  provider sinks, added MCP entries to `.gitignore`, created agents' work
  dirs and installed provider hooks into them, refreshed formula links, and
  opened the event log. It now computes the same stage-1 changes without
  applying them and lists them under "Would change in the city and its
  rigs" (adopt, create, update, or remove each MCP file; links and legacy
  stubs per skill sink; `.gitignore` additions), resolves the agents it
  lists read-only, and skips the warm-up doctor scan, which can send mail.
  A preview still fails where the start would, for example on conflicting
  MCP targets. As before, it still writes gc's own state: it runs the
  bead-store lifecycle to read pool demand (the store is started, and a rig
  whose store is not yet initialized is initialized), fills the pack cache
  with what it takes to load the config, and creates the city's runtime
  directories under `.gc/` (`cache`, `system`, `runtime`, and an empty
  `events.jsonl`) when they are missing. Its footer now says so, in place of
  "No side effects executed".

- **`jsonl-export` no longer stops every export when the archive's loose-object
  backlog is too large to pack within the order's timeout (#6573).** The run
  now exports, commits and pushes first, then packs the archive, so a pack
  that fails or times out can no longer hold back snapshots. The pass is an
  incremental `git repack --geometric=2` (Git 2.32 or newer) that packs the
  backlog and postpones rewriting a large existing pack, instead of a `git gc`
  that rewrote the whole archive. It also runs on the "no changes" and
  pending-push exits, keeps the largest pack when free space is short, stops
  Git's own auto-maintenance from running during the archive commit, and
  prints a one-line `archive maintenance:` summary. Geometric packing
  postpones the full rewrite; run `git gc` on the archive by hand when
  `packs_after` or `pack_kb_after` keeps growing. See the troubleshooting
  guide's "Archive object maintenance".

- **The core `orphan-sweep` order times out a minute before its next run is
  due.** The order declared no timeout, so it ran under the 300s exec
  default, equal to its 5m interval. The cooldown counts from when a run
  starts, so a sweep killed at its timeout was due again at once, and on a
  slow store the sweep ran continuously. The order now sets `timeout = "4m"`,
  which leaves at most two minutes after the 120s foreign-identity gate
  budget, less the claim collection that precedes it. A city whose sweep
  needs longer can raise it with `[[orders.overrides]]`,
  `name = "orphan-sweep"` and a `timeout` (plus `rig = "*"` if a rig's own
  pack also carries the order).

- **The reaper's session prune no longer escalates a stale or missing backup
  when it has nothing to delete.** The pattern path
  (`GC_REAPER_SESSION_BEAD_PATTERN`, default `gm-*`) checked the city store's
  backup age before anything else, so a city without a fresh bd backup of its
  city store raised a MEDIUM "Reaper anomalies detected" escalation ("bulk
  prune skipped: backup stale or absent") for a prune that, in most cities,
  would delete nothing. The reaper now first counts the prune's candidates
  (closed beads that match the pattern and closed more than
  `GC_REAPER_SESSION_PURGE_AGE` ago) and, when there are none, skips the
  backup check and the prune without an anomaly. When there are candidates,
  the backup-age and type-scope gates apply as before. A count that fails is
  reported as its own anomaly (`session prune candidate count failed for
  <db>`), and the gates still apply. An invalid pattern is now reported before
  the backup is checked (#6284).

- **The work ladder and the execution backstop read a rig seat's started
  graph steps as started.** On a city that relocates its coordination classes
  (`[beads] infra = "local"`), a rig-scoped seat's `gc hook --claim` recorded
  a graph step it claimed in the session's `work_started` cell under the
  rig's work store (`rig:<rig>`), while the step lives in the city-scope
  class binding, where the ladder and the backstop look it up (`city`). The
  ladder then treated the seat's started claim as unstarted and nudged it as
  claimed (a release was still refused by the bead's `gc.session_id`), and
  the backstop missed the record. The hook now records the store the claim
  resides in, the spelling every reader uses, and marks the entry
  `resident`. An unmarked entry (one an older `gc` wrote, or an adoption
  whose store the hook could not prove) is read by bead alone, and only at
  the session generation it was recorded in; the hook rewrites an entry of
  the current generation to the resident spelling the next time it proves the
  claim's store. A rollback still reads the new entries.

- **A run the controller deletes no longer stays `pending` in the run
  census.** When the controller's wisp GC deleted a run whose rows its bead
  cache did not hold (closed rows, a restarted controller, an evicted entry),
  or the read just before a delete failed, no `bead.deleted` event was
  recorded. The run view drops a run only on that event and replays the
  retained event log on every restart, so the run stayed listed as `pending`,
  and canceling it returned `run-not-found`. Every delete made through the
  controller's bead cache now records `bead.deleted`, carrying just the bead
  id when no copy of the row is at hand, and a bead listed twice in one batch
  records it once. Deletes made outside the controller, such as a script's
  `bd purge` or `gc bd delete`, are not covered, and runs stranded before this
  fix stay listed (#5934).

- **`gc convoy list` no longer stops at 100 convoys when the controller
  serves it.** The API lane read only the first page of `/convoys` and dropped
  the rest without a word; it now follows `next_cursor` to the end. The
  commands that open every convoy store but tolerate a store that will not
  open (`gc convoy stranded`, and `gc beads show` when served locally) or
  resolve a convoy by id (`gc convoy status`, `add`, `close`, `target`,
  `land`) also stop reloading the whole city config once per bead store they
  open.

- **A config reload no longer creates or rebinds a city's bead store.** When a
  city's `.beads/metadata.json` went missing (for example, a `git` checkout
  deleted a file an older commit had tracked), the next reload fell back to
  the default `hq` database, created it with `bd init`, and rebound the live
  city to that empty store. Reload, including a plain `gc reload` with no
  config change, now holds the city to the store binding it booted on. If
  metadata.json is missing or unusable, or names a different store, the
  reload fails and keeps the old config. The error says whether to restore
  the file (do not restart first: boot treats a missing binding as a new
  city) or to restart to adopt a deliberate rebinding. Switching a city from
  a non-bd beads provider (such as `file`) to bd now also takes a restart; a
  reload refuses it. Rig scopes and boot are unchanged.

- **Codex structured history keeps every turn's model and token usage.**
  Usage was read only from the rollout tail, so older turns (and older
  history pages) lost it once the session grew (thanks @csells).

- **The run API lists a formula-v1 run's steps and reports the run active once
  a step starts.** Formula-v1 instantiation types each untyped or `task`-typed
  non-root step `step`, and the run projection dropped that type. For a v1
  run, `GET /v0/city/{city}/runs/{id}/steps` returned no steps, and the run
  list, `GET /runs/{id}` and the run census kept the run `pending` while its
  steps were claimed and closed.

- **`GET /v0/city/{city}/sessions?state=closed` and `?state=all` list closed
  sessions.** The session list read only open sessions, whatever the filter,
  so a filter naming `closed` matched nothing. A filter that can match a
  closed session (`all`, or a list naming `closed`) now reads closed sessions
  too, reported with state `closed`; they come from the bead store rather than
  the cache. The default and every other filter still read open sessions from
  the cache. `gc session list --state closed` and `--state all` list them too
  when the city's supervisor answers the command.

- **Stopping a Claude turn that is waiting on a permission prompt now cancels
  the prompt.** The tmux interrupt sent Ctrl-C, which leaves Claude's prompt
  up; it now sends Escape (the prompt's own cancel key) when a prompt is on
  screen, never a numbered option. When it cannot read the pane it logs a
  warning and sends Ctrl-C as before. (thanks @csells)

- **A Claude API failure now shows as a provider error in structured session
  history, not as an assistant reply.** Entries Claude flags with
  `isApiErrorMessage` carry a `provider_error` system event (with Claude's
  error code) and are projected as system messages; refusals and text that
  merely quotes an API error stay replies. (thanks @csells)

- **A Claude turn interrupted while a tool was running now reads as idle.**
  Claude writes `[Request interrupted by user for tool use]` for that case,
  which the transcript activity check did not recognize, so the session kept
  reporting `in-turn`. The marker counts only as the whole message, not inside
  ordinary prose. (thanks @csells)

- **Claude transcripts are found again for work directories with underscores,
  spaces or other punctuation.** Current Claude Code names a project
  directory by replacing every UTF-16 code unit outside `[A-Za-z0-9]` with
  `-`; Gas City only replaced `/` and `.`, so history, resume-key probes and activity missed
  the transcript. Both spellings are now searched. (thanks @csells)

- **Codex `suggest` sessions start on current codex-cli and ask before
  acting.** `permission_mode = "suggest"` passed `--ask-for-approval
  untrusted`, a policy codex-cli 0.149.0 retired, so suggest sessions exited
  at launch. Suggest now passes `--ask-for-approval on-request --sandbox
  read-only`. Provider or agent `args` that spell the retired `untrusted`
  policy, or name `--ask-for-approval on-request` alone or beside `--sandbox
  workspace-write`, select suggest. Before, depending on the shape and the
  start path, they launched with the unrestricted
  `--dangerously-bypass-approvals-and-sandbox` default or failed to start.
  Agent `args` are now normalized like provider `args` when every
  schema-managed flag in them belongs to an option the `args` select: the
  options they select beat the agent's own `option_defaults` for those keys.
  Before, `gc session new` and API-created sessions dropped such flags and
  launched the provider's default mode, so an agent that asked for approvals
  through `args` could run with the bypass flag. Agent `args` with a flag that
  belongs to no option they select, such as a lone `--sandbox workspace-write`,
  are kept as written, as before, and every start path passes them in place of
  the default mode. A lone `--ask-for-approval never` restricts nothing, so the
  default mode stays, without that flag: codex refuses the two together. A
  provider `resume_command` that names an `--ask-for-approval` policy no longer
  gets the bypass flag added beside it, which codex rejected. Suggest sessions,
  and sessions of agents whose `args` are now normalized, restart once after
  the upgrade because their launch command changes (#7671).

- **A queued nudge starved by a session that never goes quiet is delivered
  after two minutes, except to Codex, which waits for the session to go
  quiet.** The legacy poller's bypass for such a starved nudge could type it
  into a running Codex turn on the default config, which aborts the turn. A
  provider that declares `hold_mid_turn`, as Codex does, no longer takes that
  bypass on its pane's look: the nudge goes out once the session reads quiet,
  or, under `[session] program_status = "on"`, once the program's own record
  shows no working turn. Set
  `[providers.codex.program_status] hold_mid_turn = false` for the two-minute
  delivery there too (#10380).

- **The OpenCode and MiMo Code plugins keep the stable prime at the head of
  the system prompt and drain queued nudges once per turn, per session.**
  `experimental.chat.system.transform` fires once per model generation, and
  on every generation of every session in the directory it ran the
  consumptive `gc nudge drain --inject` and `gc mail check --inject` and
  prepended their output, with the cached `gc prime --hook` output, to
  `system[0]` as one block. The drain emits a `Current time: ...` line on
  every call, even with an empty queue, so the bytes right after the prime
  changed every generation and the provider's prompt-cache prefix ended at
  the prime; everything after it, including OpenCode's own system text, was
  re-prefilled each time (#5732). Every tool call in a turn also emptied the
  queue again, into whichever generation won the race (#5552). The plugins
  now prepend only the prime to `system[0]` and append the per-turn text as
  a trailing system entry, after every stable entry, and they stop injecting
  from `chat.message`: OpenCode persists that hook's `output.message.system`
  on the user message and joins it into the tail of `system[0]` on every
  generation of the turn, which put the prime and the clock line back into
  the header. They run the two commands once per turn per session and repeat
  the drained text verbatim for every later generation of that turn, so a
  turn's system messages are identical across generations; with no known
  session or turn they drain every time as before. A turn opens on a user
  message the session has not reported before (its `message.updated`, which
  OpenCode publishes before the turn's first generation), so the background
  diff-summary update to an earlier user message, which can land several
  turns later, does not rewind the turn. Message ids are not compared: their
  encoded creation time wrapped on 2026-08-14 and follows the wall clock, so
  a newer message can sort below an older one. Each session remembers its
  last 64 user-message ids, so an update that arrives after its id has aged
  out of that window opens a turn and costs at most one extra drain. Child
  sessions no longer refresh the shared prime on `session.created` /
  `session.compacted`, which re-baked the beacon time into the parent's
  `system[0]` mid-turn and handed the child id to `gc prime --hook` as a
  candidate resume key. The MiMo Code plugin now also closes the `gc`
  child's stdin, as the OpenCode plugin already did (#5562); without that,
  `gc nudge drain --inject` waited for input until the 30-second timeout and
  the drain returned nothing. Turn state is per session, but the nudge queue
  is not: a child or human session in the same directory still drains the
  agent's queue, once per its own turn. OpenCode hook version 8, MiMo Code
  hook version 4; `gc` upgrades installed plugins below those or without the
  new transform and turn handling. (#5552, #5732, #6629)

- **An attached session is no longer idle-slept.** Under a `[session_sleep]`
  policy or an agent's `sleep_after_idle`, interactive sessions on local tmux
  and on exec runtimes that declare `report-activity`, `report-attachment` and
  `proc.exec` were drained "idle" once their pane had been quiet for the
  window, while someone was reading them in a terminal. On any runtime that
  reports attachment (tmux, k8s, ssh, exec with `report-attachment`), so were
  non-interactive sessions someone had attached to. An attached session now
  stays awake, and an attach overrides an idle drain the reconciler had
  already begun. For the interactive sessions above, the idle window starts at
  detach; a non-interactive session's window still runs from its pane's last
  activity, so a quiet one can sleep as soon as it is detached. A user hold or
  another explicit sleep request still wins over the attachment. Both the
  legacy reconciler and the v2 allocator apply the rule (#7594, follow-up to
  #7533).

- **A message sent after stopping a Claude turn early is no longer merged
  into the stopped prompt.** When `POST .../stop` (or `interrupt_now`) lands
  before Claude's first response chunk, Claude Code puts the interrupted
  prompt back into its input box. gc cleared the input box with one Ctrl-U,
  which on Claude Code 2.1.288 deletes only one wrapped row, so the next
  message was pasted behind the rest of the old prompt and both went out as
  one. On the tmux runtime gc now presses Ctrl-U Ctrl-K until the input box
  reads empty, wherever the cursor is, and fails the delivery if it will not
  empty; `stop` clears the restored prompt too (see 1.5.1 Security). A
  submit whose input box still holds any text is no longer reported as
  delivered.

- **A new scope directory over an existing current-era managed Dolt database
  initializes instead of being refused as a legacy Dolt server workspace.**
  `gc-beads-bd init` now stamps bd's version witness on a store that already
  existed only when its `schema_migrations` table proves it current-era (an
  adopted pre-1.0 store is still refused, #5294), never forces a reinit when
  a schema probe does not answer, and resets a bootstrap that was interrupted
  between a migration's DDL and its commit, only while it holds the
  database's init lock exclusively. Behavior change: with bd 1.0.5 or later,
  init on a database it is bootstrapping now runs `bd migrate schema`, and fails
  with bd's message when that fails for any reason other than bd's
  remote-migrate refusal (which is reported as a warning). An older bd has no
  `bd migrate schema`, so init skips the step with a warning and bd applies
  any pending migrations on its next write. With bd 1.3.0 or later the step is
  also bd's consent to promote the schema of a database on a shared server
  (gastownhall/beads#5920), which can lock out an older bd that uses the same
  database; init writes what the step reports to its standard error, which gc
  shows only when init fails. Init's migration steps also wait up to
  `GC_DOLT_INIT_LOCK_TIMEOUT_MS` for a concurrent initializer's reset or
  forced reinit to finish, and fail closed if it does not. That lock lives in
  a per-user `gc-beads-bd-init-locks-<uid>` directory under `/tmp`, not
  `$TMPDIR`, unless `GC_DOLT_INIT_LOCK_DIR` names another; where `flock` is
  installed, init fails naming the lock file when it cannot create it.
  Without `flock`, init refuses to reset an interrupted bootstrap and says
  how to install it (#5926).

- **The controller no longer wakes an on-demand named session for a
  deferred molecule or wisp root it cannot claim.** An assigned, open,
  ephemeral/no-history/workflow molecule root counts as ready wake demand
  (`appendOpenAssignedMoleculeWorkUnique`) so an on-demand session gets
  woken for its actual next turn — but the check never looked at
  `defer_until` or an indefinite defer, even though the hook
  (`isFutureDeferredHookCandidate`) already refuses the same row while its
  `defer_until` is in the future. The session woke, found nothing
  claimable, and drained; the next pass counted the same root again. Deferring a molecule or wisp
  root now actually pauses the session it would otherwise wake, the same
  way deferring a plain task already does.

- **`passthroughEnv` now honors `GC_SUPERVISOR_ENV` when deciding which
  non-`GC_`-prefixed variables reach a spawned agent session, not only which
  ones survive into the persisted service file.** The two allowlists used to
  be independent: opting a variable into `GC_SUPERVISOR_ENV` widened the
  systemd/launchd unit's environment, but `passthroughEnv`'s sweep still only
  forwarded `GC_`-prefixed keys into sessions, so a variable could be fully
  persisted into the supervisor's own process and still never reach an agent.
  One opt-in list now governs both, so declaring a variable once is enough.
  Behavior change: variables already listed in `GC_SUPERVISOR_ENV` will now
  also be forwarded into agent sessions.

- **`gc mail send --from` can no longer forge another live session's
  identity.** A session could previously claim `--from <name>` for any
  other live, named session in the city with zero authentication — mail
  would display as coming from a privileged coordinator role even though
  it was actually sent by an unrelated worker. `--from` is now checked
  against the calling session's own identity. A live agent session may only
  send as itself — it can no longer claim another live session, the
  operator's `human` identity, or `controller`. A caller with no
  `GC_SESSION_ID`/`GC_ALIAS`/`GC_AGENT` set (an interactive terminal, or an
  exec order running under the supervisor's environment) may still claim
  any sender, which keeps scripted `--from controller` automation such as
  the dolt compact quarantine alert working. A caller whose identity
  variables are set but resolve to no live session is refused. This is a
  spoofing guard, not authentication: those variables are caller-controlled.

  **Upgrading:** scripts that pass `--from human` or `--from controller`
  while running inside an agent session (or under a supervisor that
  inherited one's `GC_*` session variables) now exit 1 with "does not match
  this session's own identity".

- **The reaper's stale workflow-root sweep works on large stores again.**
  Step 2 checked every candidate workflow root for live descendants in one
  recursive query, which on a large store ran past bd's 10s read timeout, so
  no stale root ever closed. It now checks
  `GC_REAPER_WORKFLOW_ROOT_BATCH_SIZE` candidates per query (a positive
  integer, default 1) in id order, and stamps and closes each page's stale
  roots before it reads the next. Keep the batch small: one query walks the
  subtrees of a whole page, so a batch as large as the candidate set brings
  back the single query that timed out. `GC_REAPER_WORKFLOW_ROOT_BUDGET_SECS`
  (default 300s, inside `GC_REAPER_RUN_BUDGET_SECS`) is a window that opens at
  the run's first census and runs on through the purge, the later steps and
  the later scopes; once it has closed, each census checks one page. Each
  census starts at a random candidate and wraps around, so roots it keeps
  cannot hold back the roots behind them run after run. A census cut short is
  reported as a partial outcome. The summary's new
  `workflow_root_census:<checked>/<candidates>` field shows how many of the
  counted candidates a run checked; a root that becomes a candidate during a
  census can wait for the next run. Outside the city scope, workflow issue
  roots are only counted: `skipped_non_city_workflow_issue_roots` is now a
  candidate count (#6050).

- **Suspending a session shortly after it woke keeps its conversation.** An
  operator, idle or `gc stop` suspend no longer counts as a rapid crash or
  churn that cleared `session_key`, so the next wake resumes. (thanks @csells)
- **Formulas run on a bead store that does not offer a batch apply.** gc
  creates a formula's beads in one all-or-nothing `bd create --graph`, which
  needs the server's `issues.batchApply` capability. A Beads Cloud project does
  not advertise it, so the write was refused, and `mol-do-work` (the default
  sling formula) and every other formula failed there; `--no-formula` was the
  only way to sling. When the graph is refused for that reason, gc now creates
  the same beads one at a time and wires the edges the graph apply would have
  written. It still tries the batch apply first, so a store that offers it
  keeps the atomic write. A server that offers `issues.batchApply` but caps a
  batch at 100 items (no `issues.batchApplyLarge`) refused a larger plan
  outright before; such a plan is now also created one bead at a time.
  - If creating the beads one at a time fails part way, gc removes what it
    created: it deletes the beads where the server serves deletes, and
    otherwise closes them as a failed workflow (`molecule_failed`,
    `gc.outcome=skipped`). A bead a worker claimed in the meantime, or one gc
    can neither delete nor close, is left in place and marked
    `molecule_failed`.
  - A refusal that follows a timed-out graph apply is still reported rather
    than answered, because the timed-out attempt may have committed.
  - Fan-out fragments fall back the same way; a fragment bead the rollback
    closes is marked as a partial fragment, so the retry builds it afresh. A
    Ralph retry falls back to the append gc uses for stores without a graph
    apply, which copies blocking edges only; one that fails part way is
    discarded and redone on the next pass, as before.

- **gc-spawned bd keeps `BEADS_HTTP_TOKEN_COMMAND`.** gc strips every
  inherited variable whose name contains `TOKEN` before it runs bd, and
  passed back only the Dolt credential keys, so `gc bd`, hooks, pool scale
  checks, sling, order exec and cross-store claims reached an HTTP beads
  store with no credential. The HTTP credential command (a helper reference,
  not a secret) now passes through like `BEADS_DOLT_CREDENTIAL_COMMAND`, and
  exec orders and their condition checks get the controller's value unless
  `[order.env]` sets their own. The raw `BEADS_HTTP_TOKEN` stays filtered.
- **The execution backstop asks a pool seat with no `nudge` before it drains
  it.** On the legacy reconciler (the default for a city with no `[storage]`
  section, which includes every city created before this release, and for a
  city that configures a feature v2 defers) and on v2 with `[daemon]
  work_ladder = "off"`, a quiet seat holding a claim it was not seen to start
  was drained as `execution-stalled`, with no nudge, about 3 minutes after
  its pane went quiet whenever its template sets no `nudge` (the field is
  optional and often unset). A seat waiting out a long silent command was
  drained before the command could finish, and so was the seat that took the
  claim next (#6748). Such a seat now gets the built-in claim line (`gc hook
  --claim --json`, with no `--drain-ack`), as a seat whose template sets a
  `nudge` does: three nudges a backoff apart, and the drain only once the
  last one's backoff has passed, about 12 minutes after its pane went quiet.
  A seat that answers by running its claim hook is then not drained wherever
  the hook records the claim as started: a graph step on any store, and any
  claim on a session store with conditional writes. A `lifecycle =
  "one_shot"` agent with no `nudge` still gets no text, as before. A seat
  seen started whose start record failed to save, which was held at once
  with nothing sent, now gets up to three claim lines first and is then
  held; the line carries no `--drain-ack`, and the hook hands back the
  existing assignment.


- **Release and `make` builds run with the Green Tea garbage collector off.** A
  long-running supervisor built with Go's default Green Tea collector hit
  `fatal error: found pointer to free object` (#9156). The release, RC and
  edge builds (GoReleaser) now set `GOEXPERIMENT=nogreenteagc` for every
  binary, and the GoReleaser config check fails if a build entry drops it.
  `make build` and `make install` set it too (override with
  `GC_GOEXPERIMENT=`). A gc built straight from source with `go build`
  (including a Homebrew source build) does not get this setting unless its
  build sets `GOEXPERIMENT=nogreenteagc` itself.

- **`gc bd` on a rig of a born-split city runs the pinned bd.** `gc rig add`
  in a born-split city creates a proxied-server rig, whose metadata names a
  backend of its own. `gc bd` therefore resolved that rig's bd with a bare
  `PATH` lookup, while gc's own bd calls for the same rig ran the pinned bd
  (`BD_BIN` or the `[workspace.env]` pin). With a wrapper script or a mise or
  asdf shim first on `PATH`, the split-city inventory guard refused it ("bd
  has no pinned gc bd inventory"), even though the pinned bd was a vetted
  build. A proxied-server rig now resolves the pin, as the city does
  (#9262).

- **An in-process store degrades one missing server operation, not the whole
  store.** A Beads Cloud cell does not serve batch apply, metadata
  compare-and-set or delete. gc's in-process store sent every assignee or
  status edit as a one-item batch apply, so on a cell `gc sling` and every
  status change failed, and the only way out was `native_transport = "off"`,
  which runs a bd process for every controller read. Now, when the server
  refuses one of those operations as not offered, gc warns once and degrades
  that operation alone for the store's lifetime: an assignee or status edit
  takes the plain update (the one `bd update` sends, so the server's own
  assignee and close guards apply), a `Store.Tx` applies its writes one at a
  time and reports itself non-atomic, `CloseAll` closes bead by bead, and a
  metadata compare-and-set, a delete or a guarded batch is refused by name
  (nothing is written, and no revision-fenced write is sent in its place,
  since a cell refuses those too). Every other
  operation stays in process. A server that starts offering an operation
  serves it after the city's next restart, as the client's own capability
  cache does.

- **gc sends no revision-fenced write to a `bd connect`ed store it opens in
  process.** A Beads Cloud cell keeps no row revisions it can fence on, and
  the Beads Cloud gateway reports the cell's refusal of a fenced write as
  `502 outcome_unknown`, so every conditional write gc sent there (the
  default `conditional_writes = "auto"`) came back "maybe committed". An http
  scope's in-process store now offers no conditional writes: under `auto`
  gc takes its unfenced write path and logs the degrade once per store, and
  under `require` the write is refused rather than sent unfenced. A caller
  that calls a fenced write directly (an update, close or delete fenced on a
  revision, a metadata compare-and-set, a guarded batch) is refused the same
  way, before anything is sent. Such a store also reports its transactions
  as non-atomic until a batch apply has succeeded on it, so a caller that
  checks first is never promised an atomic transaction the store then
  applies one write at a time.

- **A Beads Cloud (`bd connect`) city authenticates under the supervisor, in
  agent sessions and in gates.** gc opens an http store in process from the
  controller's own `BEADS_HTTP_TOKEN` / `BEADS_HTTP_TOKEN_COMMAND` /
  credentials file, but the systemd/launchd unit `gc start` writes left all
  three out, agent sessions received them only when named in
  `GC_SUPERVISOR_ENV`, and gates never received the token command, so the
  supervisor's controller, agents' own `bd` and gate checks reached the server
  with no credential. The unit now carries `BEADS_CREDENTIALS_FILE`,
  `BEADS_HTTP_TOKEN_COMMAND`, `BEADS_HTTP_CA_FILE`,
  `BEADS_HTTP_ALLOW_INSECURE` and the `HTTP(S)_PROXY` / `NO_PROXY` keys (upper
  and lower case) when they are set in the shell that regenerates it (`gc
  start` with a service manager, or `gc supervisor install`); an existing unit
  keeps its old environment until then. The unit file stays 0600, since a
  proxy URL can hold credentials, and every `%` in it is now written as `%%`,
  so systemd no longer drops a percent-encoded proxy password or a path
  containing `%`. Sessions of a city with an http scope (the city or any rig)
  get the same keys plus `BEADS_HTTP_TOKEN` when the controller itself holds
  one, and every credential key the controller does not hold is pinned empty
  (in sessions on the controller's host; remote sessions get neither, see
  below), so a session started after this change does not pick up a stale copy
  from tmux's global environment or from the process that spawned it, which
  would otherwise outrank the controller's credential. An explicit
  `[workspace.env]` or agent value still wins, except for
  `BEADS_CREDENTIALS_FILE`: the in-process client reads only the controller's,
  so sessions on the controller's host use it too and gc warns once per city
  that sets its own (k8s, ssh and remote exec sessions use the value you set;
  see below). Gates get the token command and CA value, plus the proxy keys
  and `BEADS_HTTP_ALLOW_INSECURE` on an http store; a gate runs the token
  command with `HOME=<city>` and a narrow `PATH`, and bd stops at a configured
  credential that fails, so name the helper by an absolute path that does not
  read `$HOME` or `~`. `BEADS_CREDENTIALS_FILE` is always absolute, with bd's
  default file named only when it exists, for sessions, gates, orders, hooks
  and the bd gc runs for an http scope, so they all name the same file and
  bd's token cache beside it works. A rig with no store config of its own in
  an http city whose managed Dolt runtime does not resolve gets no file named;
  bd then falls back to its default under the same HOME, as before. The
  absolute path also now applies to the credentials file gc passes for a Dolt
  scope, which forwarded a relative value as written. `BEADS_HTTP_CA_FILE` is
  passed through as set (bd refuses a relative CA path) and reaches gc-spawned
  bd and the token request only: the in-process data plane trusts the CA that
  `bd connect --ca-file` recorded, so a private CA on that lane goes through
  `bd connect --ca-file`. The raw `BEADS_HTTP_TOKEN` is never written to the
  unit file; persisting it stays the `GC_SUPERVISOR_ENV` opt-in.

- **k8s, ssh and remote exec sessions no longer receive the controller's
  Beads Cloud credential inputs.** The http credential projection above also
  reached pods, containers and ssh boxes: `BEADS_CREDENTIALS_FILE`,
  `BEADS_HTTP_TOKEN_COMMAND`, `BEADS_HTTP_CA_FILE`,
  `BEADS_HTTP_ALLOW_INSECURE` and the proxy keys named the controller host's
  files, helpers and network there, and a held raw `BEADS_HTTP_TOKEN` became
  a plain pod-spec env entry (stored in etcd, readable with pod read access),
  a `docker run -e` argument that any user on the host could read, or was
  staged on the box. The k8s and ssh providers, and the exec provider for a
  runtime whose `protocol` handshake does not declare `"locality": "local"`
  (the bundled `gc-session-k8s` and `gc-session-docker` among them), now keep
  the pointer keys only when the agent, provider or workspace env sets them,
  and drop `BEADS_HTTP_TOKEN` always, with a warning. `gc-session-k8s` and
  `gc-session-docker` also drop `BEADS_HTTP_TOKEN` themselves. Sessions on the
  controller's host (tmux, subprocess, and exec runtimes that declare
  `"locality": "local"`, such as `gc-session-screen`) are unchanged.

- **A `bd connect`ed city or rig gets gc's custom bead types at init.** A
  fresh Beads Cloud project (or any `bd serve` project) has none of gc's
  custom types, and the server validates types, so the first `gc sling` with
  a formula failed creating its convoy (`answered 400 invalid_argument`) and
  every list warned `invalid issue type "session"` until `gc doctor --fix`
  ran. With the http backend registered, `gc init`, `gc start` and
  `gc rig add` now register the types through bd in each such scope, under
  that scope's own binding (an http rig under a Dolt city does not inherit
  the city's Dolt env), and still never run `bd init` in a connected folder.
  It is best-effort; a failure names `gc doctor --fix`, as before.

- **`gc doctor` no longer fails the store check on a `bd connect`ed city.**
  With the http backend registered, gc opens such a city's store in process,
  but the `beads-store` and rig store checks still tried to resolve a Dolt
  endpoint for it and failed with `resolve dolt target: read dolt runtime
  state: ... dolt-state.json: no such file or directory` on every Beads Cloud
  city. They now treat a scope whose own metadata names the registered http
  backend as having no Dolt target, and check it by opening and pinging the
  store, so an unreachable server or a refused credential is still an error.

### Known Issues

- **A new split city refuses to start on a bead store that already holds
  another city's sessions, mail or workflow steps, and there is no "start
  fresh" option.** A city with no convergence marker in `.gc/store` starts
  only over a work store that holds no infrastructure bead; over work beads
  alone its first start creates `.gc/store` and serves. Rows that an earlier
  single-store city (any 1.5.x city, or one made with `--storage=single`)
  left in a Beads Cloud project or Dolt database make the first start refuse.
  The refusal counts them by class and type, names up to five ids, and names
  `gc storage migrate --from-work`. Run the migration only when this city is
  that city, or replaces it and it will never run again on any machine: it
  copies the rows into this city's `.gc/store` and then deletes them from the
  store, and it cannot see a city on another machine. Otherwise use a store
  without them. Separately, a split city rebuilt after losing `.gc/store`
  starts with an empty one: its sessions, mail, workflows in flight, order
  history and queued nudges are gone unless an off-machine backup of the
  whole `.gc/store` is restored before its first start. See "Starting a split
  city on a store that already has beads" in
  `docs/runbooks/split-storage-classes.md`.

- **A rig needs a Beads Cloud project whose issue prefix differs from the city
  project's and every other rig's.** `bd connect` prints a project's prefix.
  Projects created before the Beads Cloud service update all share `bdp`, so
  at most one of a city's projects can be such a project; projects created
  after the update get their own prefix. gc refuses a rig whose prefix matches
  the city project's or another rig's, because it routes a bead to its store by
  the prefix of its ID.

- **A rig whose store exists but cannot be read stops new pool sessions across
  the whole city.** Before gc creates a pool session, it checks the store of
  every registered, unsuspended rig for a session that already holds the new
  session's name, and it refuses while any of those stores cannot be read. A
  store that exists may hold a session with that name. This covers a Dolt
  server that is down and a Beads Cloud project the city's key no longer
  reaches. `gc rig add` checks a Beads Cloud rig's store when it adds the rig,
  but a rig that reaches `city.toml` another way is not checked: through
  `gc init --from`, an include fragment, a hand edit, or a new path set by the
  API's rig update (`PATCH /v0/rig/{name}`). Bring the store back, or take the
  rig out of the check with `gc rig suspend <rig>` (undo with `gc rig resume
  <rig>`), or remove it with `gc rig remove <rig>`.

- **On a busy Beads Cloud cell, an order or a one-shot gc command can fail to
  open the work store.** When the cell turns an open away with a 503, gc makes
  one more attempt only when the wait the cell asks for (its `Retry-After`)
  and the attempt fit in a 15-second budget; otherwise the open fails with
  the 503. A skipped order runs again on its next tick; rerun a failed
  command.

- **A suspended rig or city can still take reads and writes from gc's
  maintenance orders for up to 15 minutes (30 on a large city) after `gc rig
  suspend` or `gc suspend`.** An order run already in flight when the rig or
  city was suspended can still visit it: the run picked its rigs when it
  started, and goes on until it finishes or times out. That is usually
  `reaper`, which purges old closed wisps; it can also be `jsonl-export`,
  `orphan-sweep`, `gate-sweep`, the hourly `convoy-autoclose-backstop`, or on
  a Dolt-backed city `mol-dog-backup`, for up to 30 minutes. `mol-dog-backup`
  also syncs a suspended rig once on its next run, which can be hours later,
  if the rig's last backup predates the suspension or cannot be read; a
  proxied rig is left cold. A visit restarts the rig's stopped bd proxy and
  Dolt server; once the rig's sessions have stopped, the controller stops them
  again on its next tick. The controller also stops a suspended rig's proxy
  and Dolt that you started yourself, within one tick (30 s by default). The
  supervisor API's by-id convoy routes (`GET` and
  `DELETE /v0/city/<city>/convoy/<id>`, and its `add`, `remove` and `close`
  actions) can still read a suspended rig's store while they look for the
  convoy (#9206). Suspension is not a
  maintenance fence: for a backup, restore, `bd migrate schema` or moving a
  rig's Dolt data, run `gc stop` first, as the runbooks say. If the city must
  keep running, wait until every order that fired before the suspension has
  finished: compare `gc events --type order.fired --since 1h` with
  `order.completed` and `order.failed`; an order whose latest `order.fired`
  has neither after it is still running (#10362, #10364).

- **A pool seat waiting at the prompt can be drained on a single-store Beads
  Cloud city.** On a city whose sessions live in its Beads Cloud project
  (typically one created before 1.6; a new city keeps its sessions in a local
  SQLite store), `gc hook --claim` cannot record a non-graph pool claim as
  started, so the execution backstop treats it as unstarted. A seat that idles
  at the prompt while it waits on detached background work is therefore
  drained after three claim nudges, about 12 minutes after it goes quiet.
  Graph steps (graph.v2 formula steps) are not affected. Before a long wait,
  run `gc runtime heartbeat --duration <d>`; a foreground wait also holds a
  claude or codex seat on tmux while its busy indicator shows (#6748).

- **A Beads Cloud project's read load can saturate today's smallest cell,
  whatever the session count.** On a city whose work store is a Beads Cloud
  project, the read load on today's smallest cell is dominated by gc's
  controller re-reading the open set and by pack orders' unfiltered metadata
  walks, not by the number of sessions. With the gastownhall/workflows pack's
  PR and bug orders enabled, expect sustained 503s and slow hooks at every
  session count we tested (20 to 40), and some operations failing outright,
  such as an order whose store cannot open while the cell answers 503, or a gc
  command refused by the 45 s containment wait (next item). Pausing those
  orders with `[orders] skip` removed most of the refusals in our test. Keep
  `[daemon] max_wakes_per_tick` at its default of 5 or lower to spread session
  starts; do not raise it. Since that test, the controller reads a hosted
  store's open set in one request (#10337); further reductions in the
  controller's reads, metadata filtering in the cell, and cell capacity work
  are planned.

- **On Beads Cloud, a gc command or order can be refused by the 45 s
  containment wait.** On a split city, a gc CLI command that touches the
  infrastructure classes (for example `gc session suspend`) and cannot use the
  controller's containment lease waits for another gc process's storage
  containment check, and refuses when it does not finish within 45 s: "a
  storage containment check of binding ... is already in progress in another gc
  process and did not finish within 45s; retry shortly". This is not limited to
  overload or startup: on a CPU-bound cell, refusals can recur in steady state,
  including from pack orders that touch the infrastructure classes (for example
  `spawn-storm-detect`). An order run refused this way fails, and the order
  runs again on its next scheduled run. To reduce it, you can disable the
  redundant `nudge-mail-sweep` order with `[[orders.overrides]]` (the
  controller already runs that sweep); do not turn the containment lease off or
  raise hook timeouts. Retry, or manage sessions through the supervisor API
  instead: `POST /v0/city/<city>/session/<id>/suspend` or `.../wake`, with an
  `X-GC-Request` header (any non-empty value).

- **Pack orders that walk `gc bd list` by metadata read the whole store on
  Beads Cloud.** Today's Beads Cloud cells do not apply metadata filters, so an
  order that runs `gc bd list --status open --metadata-field ...` reads every
  open bead each time, and one that runs `--all --metadata-field ...` reads
  every bead, closed ones included. The gastownhall/workflows pack's PR and bug
  orders are the main example (gastownhall/workflows#196). Metadata filtering
  in the cell is planned.

- **On Beads Cloud, a city with a large ready set can stop starting new pool
  sessions and releasing orphaned work.** On a split city whose work store is
  a Beads Cloud project, the controller's ready read also checks the blockers
  of every ready bead, in batches of 100 beads, one request per batch. On
  today's smallest cell under load each batch can take 10–15 s, so with more
  than about 500–700 ready beads the read does not finish within its 90 s
  budget. While it keeps failing, the controller starts no new pool sessions
  for templates whose demand comes from that store, does not release work held
  by sessions that have exited, and skips its demand repairs. After three
  failures in a row the controller logs a warning that names these
  consequences, and `gc doctor --check v2-demand-ready` reports the state.
  Broad `gc ready` queries fail the same way; queries filtered by assignee or
  metadata still complete. To apply the demand repairs by hand, run `gc doctor
  --check v2-demand-migrations --check-timeout 15m --fix`; on Beads Cloud the
  check can take several minutes, past doctor's default 60 s per-check
  timeout. Fixes are planned.

- **A direct metadata-filtered read can return rows outside its filter on
  Beads Cloud.** Today's Beads Cloud cells do not apply metadata filters, so a
  pack script or agent that runs `bd list`, `bd ready` or `gc bd list` with
  `--metadata-field` itself gets every row the rest of its query matches, not
  only the matching ones. gc's own reads drop the extra rows (#10334), though
  a limited read can still come back short and report no work. bd re-applies
  the filter on the client from 1.5.0-rc.2 (gastownhall/beads#8993), but the
  bd 1.4 releases this release supports do not, so such a script must check
  the metadata it filtered on.

- **A sparse routed lane on Beads Cloud can read as empty if the gateway's
  metadata stopgap rolls before the cell fix.** On a split city, when the
  hosted gateway refuses a metadata-filtered ready read on a Beads Cloud store
  gc opens in process (the default), which it does when a routed lane's
  matches do not fill its first page, gc reads that store's routed lane as
  empty for the read, with a warning on the hook's stderr, and serves the
  other stores' rows as usual, until the cell honors metadata filters. Work
  routed to a sparse lane there is not picked up from that store in the
  meantime. gc never falls back to an unfiltered read, and a claim or write
  that meets the refusal still fails. Local rig stores are unaffected; on a
  city without split storage, or with `native_transport = "off"`, the hook's
  routed read still fails loudly (#10340).

- **Without a usable controller lease on a Beads Cloud work store, hooks and
  order condition checks wait for a containment verdict instead of producing
  one.** This happens when no controller is running, or its lease is rejected.
  On a split city whose work store is a Beads Cloud project, a `gc hook run`
  child or an order's condition check whose deadline is less than 60 s away no
  longer runs the storage containment check itself. It waits for the
  controller's check or a shared verdict, and otherwise returns a transient
  "retry shortly" refusal. Hooks fail open, so nothing is injected that
  prompt, and the order is evaluated again on its next tick. Starting the
  controller, or running another gc command that reads the city's work store,
  produces the verdict they then use.

- **Beads Cloud: prerelease projects only, as in 1.5.3.** On a project whose
  gateway stamps the actor with the token's subject, as Beads Cloud production
  does, gc's claims (`gc hook --claim`, an agent's `bd update --claim`) are not
  supported yet. That holds for gc's in-process Beads Cloud store, which this
  release uses by default, and for commands gc runs through bd. Use a
  prerelease project, where stamping is off.

## [1.5.3] - 2026-12-16

Gas City 1.5.3 is a hotfix release on the 1.5.2 line. It fixes the five
vulnerabilities that govulncheck reports for 1.5.2, and it lets a city use a
Beads Cloud project, attached with `bd connect`, through bd 1.4.0 or newer:
**on prerelease projects only**, since claims on a project that stamps the
actor are not supported yet. It still links the beads v1.3.2 library, and
every 1.5.2 rule for bd 1.3.x and 1.4.x stores is unchanged.

### Upgrading Notes

- **From 1.5.2, upgrade gc and nothing else.** A city on Dolt starts as it
  did on 1.5.2, with bd 1.3.x or bd 1.4.x, and no store changes. From 1.5.1
  or earlier, follow the 1.5.2 notes: moving to bd 1.4 is a one-way store
  migration that you run.
- **The release archives are built with Go 1.26.12** (1.5.2: Go 1.26.11).
  The k8s agent image (`contrib/k8s/Dockerfile.agent`) builds bd with Go
  1.26.12 and golang.org/x/net 0.64.0, and the base image
  (`contrib/k8s/Dockerfile.base`) builds its tools with Go 1.27.5: rebuild
  both to pick up the fixes (#10064).

### Added

- **A city can use a Beads Cloud project through bd >= 1.4.0, on prerelease
  projects only.** Attach the city folder to the project with bd 1.4's
  `bd connect` (metadata backend `"http"`) before `gc init`; 1.5.2 refused
  such a folder with `unsupported backend "http"`. gc never opens an http
  scope in process, since the linked beads v1.3.2 library has no http
  client: every store operation runs bd, which reads the project from the
  scope's `.beads/http_target.json`. For an http scope gc starts no managed
  Dolt, never runs `bd init` (it would disconnect the folder), writes no
  `config.yaml` or Dolt port file and adds no `city.toml` keys. It registers
  the city's custom bead types through bd, as a fresh project has none and
  refuses convoys without them. The bd schema check skips http scopes, and
  `gc start` and `gc doctor` skip the city's `dolt-server` check. A scope is
  http only when its own `.beads/metadata.json` says so: a rig never
  inherits its city's project. Claims on a project that stamps the actor
  are not supported yet (see Known Issues) (#10065, #10067).
- **gc passes your Beads Cloud credentials to bd for http scopes.** 1.5.2
  stripped them, with every `*TOKEN*` and `*CREDENTIAL*` variable, from the
  bd processes, agent sessions and gates it runs, so an authenticated
  project answered 401. gc now carries bd's own credential settings from its
  environment, in bd's order: `BEADS_HTTP_TOKEN`, only when you set it (gc
  never makes, resolves or caches a token); `BEADS_HTTP_TOKEN_COMMAND`;
  `BEADS_CREDENTIALS_FILE`, or, when that is unset, bd's default
  `~/.config/beads/credentials` under gc's own HOME, as an absolute path,
  if that file exists; and `BEADS_HTTP_CA_FILE`. They reach `gc bd`, the
  controller's store operations, exec orders, agent sessions, the
  supervisor's systemd or launchd unit and gate commands, and a value
  already set for a process wins. Every session of a city with an http
  scope gets them; a city without one gets none, and bd processes for Dolt
  scopes still have every inherited token stripped. bd uses a `host=...`
  value only for the host in the scope's `.beads/http_target.json` and
  refuses one without a host; a host without a port covers every port.
  Each bd process runs the token command afresh, so a rotated token needs
  no restart. Gates run with `HOME` set to the city, so a token command
  must use absolute paths (#10067).

### Security

- **Go 1.26.12 and golang.org/x/net 0.64.0 fix the five vulnerabilities
  reachable from gc 1.5.2**: GO-2026-7052 and GO-2026-7051 (standard
  library and x/net), and GO-2026-7049, GO-2026-7039 and GO-2026-7037
  (standard library). All five were published on 2026-12-08, after 1.5.2's
  release scan. x/crypto, x/mod, x/sync, x/sys, x/term, x/text, x/tools and
  x/telemetry move with x/net; beads stays on v1.3.2 (#10064).
- **Beads Cloud credentials reach agent sessions, the supervisor's unit
  file (mode 0600) and gate commands.** Any agent of a city with an http
  scope can run the token command, or read a `BEADS_HTTP_TOKEN` you set,
  and act as the identity it names, which is inherent in agents running bd.
  Prefer a token command that mints short-lived tokens with only the scopes
  the city needs, or the credentials file, to a static `BEADS_HTTP_TOKEN`
  (#10067).

### Known Issues

- **Beads Cloud: prerelease projects only.** On a project whose gateway
  stamps the actor with the token's subject, as Beads Cloud production
  does, gc's claims (`gc hook --claim`, an agent's `bd update --claim`) are
  not supported yet. Use a prerelease project, where stamping is off.
- **One city per Beads Cloud project, and one project per rig.** Two cities
  on one project adopt each other's sessions. A rig does not inherit its
  city's project: attach each rig's folder to its own project with
  `bd connect`.
- **Dolt orders still fire on an http city, and fail.** The Dolt pack's
  orders do not apply to a hosted project; ignore their failures. Reaper,
  jsonl-export and backup do not apply either, so nothing cleans up the
  project's closed wisps, and gc cannot delete or sweep beads on it.
- **gc does not check for bd >= 1.4.0 on an http scope.** bd 1.3.x cannot
  open a `bd connect` folder: install bd 1.4.0 or newer.
- **The bd CLI lane is chatty.** Every store operation is a bd process, and
  each runs the token command once: an idle city makes several hundred
  HTTP requests a minute to its project.
- **Convoy autoclose can miss a bead closed with a raw `bd close` before
  the controller saw it open.** This is not new in 1.5.3.

## [1.5.2] - 2026-12-10

Gas City 1.5.2 is a bridge release on the 1.5.1 line. It keeps linking the
beads v1.3.2 library and runs with **either bd 1.3.x or bd 1.4.x**. It never
migrates a beads store itself. When bd 1.4 is installed and a store still has
the bd 1.3 schema, gc refuses to start the city and prints the steps for every
store; when bd 1.3.x is installed and a store was already migrated, gc
refuses to start it too.

### Upgrading Notes

- **gc now requires bd >= 1.3.0 and < 1.5.0.** gc checks the bd the city
  runs: the one pinned by `BD_BIN` or `PATH` in its `[workspace.env]`, or by
  `BD_BIN` in gc's environment, else bd on PATH. `gc init` and `gc start`
  refuse a bd outside that range with
  `bd (found vX; this gc supports bd >= 1.3.0 and < 1.5.0)`. The supervisor
  refuses to start the city with
  `bd vX is not supported: this gc supports bd >= 1.3.0 and < 1.5.0; ...`,
  names `GC_BD_VERSION_GUARD` in that line, and logs it as a structural init
  failure. `gc doctor` reports it as the `bd-version-range` error. The floor
  for an existing store rises from 1.0.4 to 1.3.0, so a city that 1.5.1
  accepted on bd 1.0.4-1.2.x is refused until bd is upgraded. A prerelease
  counts as its release (`1.5.0-rc.1` is refused, `1.4.0-rc.4` is
  accepted). An unrecognized version (a `dev` build) is still allowed, with
  a doctor warning. So is a bd whose `bd version` does not answer: gc reads
  it once per run and bd binary and warns once that it skipped the bd
  version range check and the beads store schema check. A supervisor that
  refused a city on an unsupported bd retries as soon as the bd binary
  changes (#9884, #9892, #9896, #9900).
- **`GC_BD_VERSION_GUARD=warn` is the escape hatch for an unsupported bd.**
  Only that exact value counts; any other value (`WARN`, ` warn`, `off`) is
  ignored with one warning. It turns the bd range refusal of `gc init`,
  `gc start` and the supervisor into a warning
  (`gc: warning: bd v1.5.0 is outside the supported range ...; continuing
  because GC_BD_VERSION_GUARD=warn`). The supervisor reads it from its own
  environment: `gc start` and `gc supervisor install` copy it from the
  calling shell into the launchd or systemd service file they write. It
  skips nothing else: the Dolt >= 2.6.0 floor for bd >= 1.4 still applies,
  gc still never opens a store natively with a newer bd series, and the
  store schema check still runs, in both directions, and still refuses a
  start. That combination is untested and unsupported (#9884, #9892, #9899,
  #9900).
- **Upgrading to bd 1.4 is a one-way store migration that you run.** bd 1.4
  moves every beads store from the bd 1.3 schema (v66) to v74 and refuses
  every read and write on a store until `bd migrate schema` has run in it.
  Never use bd 1.3.x, or a Gas City release before 1.5.2, on a migrated
  store: bd 1.3.x does not reliably refuse one (it reads and writes a
  migrated proxied store), and going back means restoring the backup taken
  before the upgrade. gc never runs the migration and never sets
  `BD_ALLOW_MIGRATE` or `BD_ALLOW_REMOTE_MIGRATE`; tests keep any shipped
  code path from doing either, directly or indirectly (#9881, #9900). With
  bd 1.4 installed, `gc start` checks the city and every rig store and, if
  one is still at v66, prints the steps and exits 1 before registering the
  city. `--dry-run` reads no stopped store: it prints the steps for the
  stores it read, names each stopped store as not checked, and continues.
  The procedure, in one sitting for every store of the city:
  1. Upgrade gc to 1.5.2 first and keep bd 1.3.x and your Dolt until step 4.
     `gc start <city>` restarts a supervisor that runs another gc build.
     On Homebrew, `brew upgrade gascity` can also upgrade beads (to bd 1.4,
     once Homebrew has it) and dolt: do steps 2 and 3 with the gc you have
     before you run it, then continue at step 4.
  2. Stop the city, as the first step gc prints: `gc stop <city>`, and for
     a supervisor-managed city also `gc supervisor stop` (it stops every
     city it manages), so the supervisor does not restart a store's Dolt
     server during the copy. `gc stop` can leave running the Dolt server bd
     runs for a `--beads-transport direct` store: run
     `cd <store> && BEADS_DIR=<store>/.beads bd dolt stop` for each (bd's
     "dolt server is not running" means it is already stopped), then check
     that no `dolt sql-server` still runs for the city's stores.
  3. Back up every store while the city is stopped: a cold copy, outside
     `.beads/`, of each store's Dolt data directory. That is `.beads/dolt`
     (`.beads/embeddeddolt` for an embedded store) unless the store's
     `metadata.json` sets `dolt_data_dir` or bd runs with
     `BEADS_DOLT_DATA_DIR` or in shared-server mode; a rig on the legacy
     gc-managed Dolt server lives in the city's copy. Check that every
     database is in the copy: it is the only way back to bd 1.3.x and
     Dolt 2.2. Do not run `gc start`, even with `--dry-run`, before the copy
     is done: it starts the city's stores.
  4. Install bd 1.4 and Dolt 2.6.0 or newer.
  5. `gc start <city>`. It refuses and prints one row per store with its
     command, then four steps: stop the city (as in step 2), back up every
     store listed, run each store's command, `gc start <city>`. Follow
     them: the check ran bd 1.4 in every store, so the city has to be
     stopped again, and the second backup can only undo a failed migration;
     keep the step-3 copy as the way back to bd 1.3.x and Dolt 2.2. The
     command printed for each store is
     `cd <store> && BEADS_DIR=<store>/.beads bd migrate schema` for a
     proxied, embedded or split-storage store, or
     `cd <city> && gc bd --city <city> migrate schema` (for a rig,
     `gc bd --city <city> --rig <name> migrate schema`) for a
     `--beads-transport direct` store or one on the legacy gc-managed Dolt
     server. Each names its store, so it migrates the store listed even
     from a shell that exports `BEADS_DIR` or gc's city and rig variables,
     as an agent's does. In a city that pins its bd, every printed command
     runs the pin (`... BEADS_DIR=<store>/.beads <pin> migrate schema`); a
     `gc bd` row that would run another bd puts the pin's directory first
     (`cd <city> && PATH=<pin dir>:"$PATH" gc bd --city <city> --rig <name>
     migrate schema`), or, for a pin PATH cannot select, carries a note on
     running it. A store whose database syncs with a Dolt remote takes
     `--force`, on ONE clone of that remote only. A gateway-owned schema is
     migrated by the gateway's administrator.
  6. `gc start <city>`.

  If bd 1.4 is already installed, still follow every step, the gc upgrade in
  step 1 included: the backup then postdates bd 1.4 and cannot take the
  stores back to bd 1.3.x. Do not set `BD_IGNORE_SCHEMA_SKEW`,
  `BD_ALLOW_MIGRATE` or `BD_ALLOW_REMOTE_MIGRATE` to get past a refusal
  (#9890, #9892, #9899).
- **A store that is already migrated refuses to start under bd 1.3.x.**
  `gc start` and `gc doctor` now read every store on bd 1.3.x cities too:
  one read per store, `bd count --json`, or for a proxied store a `bd sql`
  read of its schema cursor (about 0.7s for a small city). A store ahead of
  bd 1.3 refuses the start, naming each such store:
  `store needs bd >= 1.4; install bd 1.4.x (and Dolt >= 2.6.0) — gc 1.5.2
  supports migrated stores` (in a city that pins its bd, the fix names the
  pin). `gc doctor` reports it as a `beads-schema-migration` error. A
  proxied store that bd 1.3.x cannot open because a newer bd already opened
  it is reported the same way. The supervisor runs the same check before it
  starts a bd 1.3.x city and re-checks such a city every 60 seconds (#9897,
  #9899).
- **Staying on bd 1.3.x means never running bd 1.4 against the city.** Do
  not run bd 1.4, or `gc start` with bd 1.4 installed (its check runs bd 1.4
  in every store), against a city you mean to keep on bd 1.3.x: bd 1.3.x may
  refuse a store that any bd 1.4.x has opened. If that has happened,
  restore each store from a backup taken before bd 1.4 first ran, in the
  order gc prints: while bd 1.4 is still installed, `gc stop <city>` (and
  `gc supervisor stop` for a supervisor-managed city) and, for each
  `--beads-transport direct` store,
  `cd <store> && BEADS_DIR=<store>/.beads bd dolt stop`; then install bd
  1.3.x (or point the city's bd pin at it), restore every store, and
  `gc start <city>`. A bd 1.3 cannot replace a proxy that bd 1.4 started
  (#9899).
- **With bd 1.4.x, every store goes through the bd CLI.** gc no longer
  opens a direct-mode store natively while bd 1.4 is installed (the new
  `bd_series` preflight gate), nor a store whose schema is ahead of the
  linked beads v1.3.2 library (`schema_compat`), nor any store while
  `BD_IGNORE_SCHEMA_SKEW` is set in gc's environment. A `bd version` that
  fails for any reason other than no bd executable being found also keeps
  the store on the bd CLI. A direct-mode city is slower on the bd CLI but
  correct; proxied cities, the default since 1.5.0, already used it.
  `gc doctor` reports the expected cases as `beads-store` OK
  (`beads store on the bd CLI (expected: <reason>)`). A `beads-workspace`
  storage binding, which has no bd fallback, refuses to open in these
  cases: move it to the bd provider, or stay on bd 1.3.x (#9883, #9893).
- **With bd 1.4.x, gc requires Dolt >= 2.6.0**, the floor bd 1.4 enforces
  outside embedded mode (`dolt (found v2.2.0, need v2.6.0+)`). With bd
  1.3.x the Dolt floor (2.1.0) is unchanged (#9884).
- **Dolt 2.6.0 is the pinned Dolt.** `deps.env`, CI, the devcontainer, the
  agent base image (`contrib/k8s/Dockerfile.base`, whose Dolt build stage
  now uses Go 1.27, as Dolt 2.6.0 needs Go 1.27.3 or newer) and
  `contrib/k8s/dolt-statefulset.yaml` move from Dolt 2.2.0 to 2.6.0, the
  first Dolt release patched for the eMudhra CA distrust. bd 1.3.x keeps
  working on it; `main` has run bd 1.3.x on Dolt 2.6.0 since late October
  (bd 1.3.4 since November). `BD_VERSION` stays v1.3.2, so the k8s images
  still ship bd 1.3.2. Treat the move from 2.2 to 2.6 as one-way: back up
  each Dolt data directory (for `dolt-statefulset.yaml`, the data volume)
  first, and roll back by restoring that backup, not by reinstalling an
  older Dolt or reverting the image. A 2.6.0 server may migrate its on-disk
  storage on first start, and an older Dolt reads some data that newer
  releases write incorrectly. The releases in between change behaviour:
  - 2.3.3: the default `sql_mode` is MySQL's strict default.
  - 2.4.0: `INSERT ... ON DUPLICATE KEY UPDATE` needs the `UPDATE`
    privilege, not only `INSERT`, and several error codes now match MySQL's.
  - 2.5.0: a transaction or `dolt_commit()` can commit to several branches
    at once, where it used to fail.
  - 2.6.0: `dolt_merge()` walks the full commit graph, so merging
    criss-cross histories can now report conflicts that 2.2.0 resolved
    silently. Pull and push through a single remote are unaffected.

  (#9885)
- **gc's managed Dolt server refuses to start when gc cannot verify its
  `dolt-sql-files` directory** (see Security). gc creates that directory
  and its child `files` beside the managed `dolt-config.yaml` (by default
  `.gc/runtime/packs/dolt/dolt-sql-files`) and checks them before every
  managed start, whether from `gc start` or the supervisor. The start fails
  with `refusing secure_file_priv directory <dir>: <reason>` when either
  directory is a symlink or not a directory, is owned by another user or
  lies inside the Dolt data directory, or when an ancestor is writable by
  group or other without the sticky bit (`ancestor <ancestor> is writable
  by group or other without the sticky bit (mode <mode>)`). Fix the path
  the error names and start again. Ancestors below a directory private to
  you are not checked. The check reads permission bits, not owners: an
  ancestor that another user owns is not refused, and that user can still
  rename what is in it, so keep the city below directories that you or root
  own. Group write is accepted on your own directories whose group is your
  user-private group: the group named after you, with you as its only
  member, that Debian, Ubuntu and Fedora create for each user together with
  umask 002. So the 0775 directories, and the 0750 home, of such a layout
  pass. gc reads that group from `/etc/passwd` and `/etc/group` only, so a
  group defined in LDAP or sssd does not count. Group permission does not
  count on a directory with a POSIX ACL either (`ls -l` prints a `+` after
  its mode): its group bits are then the ACL mask, which can extend to other
  users. Nor does it count where gc cannot read the ACL: on every system but
  Linux, and on filesystems without POSIX ACL support. gc-beads-bd's shell
  writer reads the ACL with `getfattr` from the attr package, so where
  `getfattr` is not installed, group permission does not count there either.
  To clear an ancestor refusal, remove group and other write from the named
  directory (`chmod go-w <ancestor>`), or make a directory above it that you
  own private (`chmod 700 <dir>`). For a directory shared with a team on
  purpose, set its sticky bit (`chmod +t <ancestor>`) instead: members keep
  write access, but can no longer rename entries they do not own. That
  protects the city only when you or root own the sticky directory, since
  its owner can still rename anything in it (#9902, #9931).
- **Homebrew cannot hold bd back for you.** The `gascity` formula's
  `depends_on "beads"` carries no version, so `brew upgrade` moves bd to 1.4
  as soon as Homebrew has it, whether or not gc is ready, and
  `brew upgrade gascity` can upgrade beads and dolt along with gc. Run steps
  2 and 3 above (stop the city, back up every store) before either command.
  To stay on bd 1.3.x, run `brew pin beads` once gascity is on 1.5.2 and bd
  is still on 1.3.x. While the pinned beads is older than Homebrew's,
  `brew upgrade gascity` fails until you run `brew unpin beads`.
- **Do not mix bd 1.3 and bd 1.4 clients on one store.** A bd 1.3 (an agent
  shell with an old PATH, or the k8s agent image's bd 1.3.2) cannot use a
  proxy that bd 1.4 started, and must never be used on a migrated store.
  Upgrade every client of a store before you migrate it.

### Added

- **`gc doctor` check `bd-version-range`**: ERROR outside bd >= 1.3.0,
  < 1.5.0; WARNING for an unrecognized version, a failed read or a
  `GC_BD_VERSION_GUARD=warn` override; OK `bd 1.4.x (supported; uses the bd
  CLI for all stores)` (#9884).
- **`gc doctor` check `beads-schema-migration`**: ERROR when a store needs
  `bd migrate schema` (the hint carries the steps) or is ahead of the bd the
  city runs (bd 1.3.x and 1.4.x alike); OK when every store matches bd. It
  never migrates (`--fix` does nothing) and never starts a store: a stopped
  proxied store, or a store on the gc-managed Dolt server of a stopped city,
  is reported `not checked` (#9890, #9897, #9899).
- **`gc doctor` check `beads-native-standdown`**: WARNING while the running
  controller has stood a scope down from its native store (see Fixed), with
  the scope, the reason, the capabilities lost and the restart procedure
  (#9893).
- **City event `beads.schema.migration_pending`**: a supervisor-run city
  whose store bd 1.4 refuses until `bd migrate schema` runs records it once
  for each store bd refuses: when it enters that state, and again when bd
  refuses the next store after a migration, not on every re-check. The
  payload carries `db_schema`, `binary_schema`, the store's `scope` (`city`
  or `rig/<name>`; empty when the failure names no store) and the `command`
  `gc start` prints for that store, pinned-bd and `PATH=` forms included. A
  failure that names no store, or a store gc no longer lists, gets the bare
  migration verb (`bd migrate schema`, with `--force` for a store that syncs
  with a Dolt remote; a city that pins its bd gets the pin's path in place
  of `bd`), which names no store. So does a `gc bd` row that would run
  another bd while PATH cannot select the city's pin, which `gc start`
  prints with a note on running the pin. gc never runs it (#9892, #9901).
- **Log event `beads.store.native_stood_down`**, recorded once per scope when
  the controller stands a native store down. It is not in the API's known
  event types (#9893).
- **`gc doctor` `beads-store` payload field `control_proto`** for a bd 1.4
  proxied store (#9882).

### Changed

- **The supervisor re-checks a city every 60 seconds while a store waits for
  the operator**, a pending migration under bd 1.4 or a store ahead of bd
  1.3.x, instead of parking it for an hour as a structural init failure, so
  the city starts within a minute of the fix. It logs the pointer to
  `gc start` / `gc doctor` once per transition. A store ahead of bd 1.4, or a
  gateway-owned schema, stays structural (1h). Any change to the bd binary
  (`brew upgrade beads`, a downgrade, a reinstall) clears any init backoff at
  once (#9890, #9897).
- **A hung `bd version` no longer stalls `gc start`.** gc reads it once per
  run and bd binary, remembers a failed read for the unchanged binary (and
  retries it after 10 minutes), warns once, and treats the bd like an
  unrecognized one. Each store's schema read is stopped at a 60-second
  deadline, long enough for a stopped store to start: bd is killed, and gc
  starts no managed-Dolt recovery or retry for that read after it. A store
  whose schema `gc start` could not read, one past the deadline included,
  does not block the start: it prints a warning naming the store and the
  failure, and `gc doctor` checks the store once the city is up. The
  exception is a proxied store under bd 1.3.x, whose schema cursor gc must
  read: `gc start` refuses until it can. `gc start` prints
  `gc start: checking beads stores...` when the reads take more than 2
  seconds (#9900).
- **Dependencies:** Go 1.26.11, OpenTelemetry v1.47.0,
  `klauspost/compress` v1.20.2, `golang.org/x/net` v0.62.0 and
  `go-jose/v4` v4.1.6 (#9889, #9891).

### Fixed

- **`gc stop` no longer loops on a store bd refuses.** With bd 1.4 installed
  and a store still at the bd 1.3 schema, `gc stop` asked the refusing store
  again for every agent and pool, each refusal restarting the scope's Dolt
  server, and a `--beads-transport direct` city's stop ran past five
  minutes. When no controller is running, it now prints the refusal once
  and then `gc stop: bead store unavailable, stopping sessions without bead
  bookkeeping (session sleep reasons are not recorded)`, stops sessions from
  the runtime's own inventory, and then retires the scopes' bd-owned Dolt
  servers (#9903).
- **`gc doctor` no longer stalls about 2s per live bd 1.4 proxied store.** bd
  1.4's proxy data port accepts only bd's `BDPROXY1` handshake, and doctor
  used to open a plain MySQL session to it, wait out its probe budget and
  report `probe: "unknown"`. A bd 1.4 proxy is no longer probed; the
  `beads-store` detail reads `bd 1.4 proxy: the data port accepts only bd's
  BDPROXY1 handshake; not probed` (#9882).
- **`gc dolt-cleanup` no longer treats bd's own Dolt child as an orphan.** It
  recognized bd's child only by a `config.yaml` config file; bd 1.3.3+ and
  1.4 launch it with `proxy-child.runtime-config.yaml` or
  `proxy-child.launch-config.yaml`, so a live child could be reaped (#9882).
- **A direct-mode city no longer half-works after bd moves to 1.4.** On 1.5.1
  gc kept reading and writing a v66 store natively while bd 1.4 refused every
  agent's call, and kept writing v66-shaped rows into a store migrated under
  it. Now, when the controller sees the bd binary change to a newer series,
  or a store's schema move ahead of the linked library, it fences the native
  handles (in-flight operations finish, later ones fail without touching
  storage), reopens the city and rig stores on the bd CLI, and does not go
  back to the native store until both checks pass again. A schema-skew error
  on a native read or reconnect is terminal, not retried. When no bd is
  installed at all, a scope whose only failed checks need bd may still open
  natively, but only when gc itself verified the store's identity and schema
  over SQL; any other failed `bd version` read keeps it on the bd CLI
  (#9893).

### Security

- **gc's managed Dolt server confines SQL file access.** Its
  `secure_file_priv` now names `dolt-sql-files/files` beside the managed
  `dolt-config.yaml` (both directories mode 0700), so `LOAD_FILE`,
  `LOAD DATA INFILE` and `SELECT ... INTO OUTFILE`/`DUMPFILE` cannot reach
  any path outside `dolt-sql-files`. (Dolt matches the paths of the last
  three by string prefix, which is why the confinement directory sits inside
  a private parent.) A running server picks it up at its next managed start,
  and that start fails closed when gc cannot verify the directories (see
  Upgrading Notes). gc-beads-bd's shell writer, which it uses when no gc
  binary is available, applies the same checks and reads POSIX ACLs with
  `getfattr` (#9902, #9931).

### Known Issues

- **A native store stood down mid-run loses native-only capabilities until
  gc restarts.** Dependency edge-payload reads refuse (the bd CLI has no
  equivalent); atomic conditional close and multi-write transactions run as
  separate bd writes, as on proxied cities; counts fall back to list scans.
  This applies to every direct-mode city that runs on the bd CLI under bd
  1.4. The stand-down log and `beads-native-standdown` name them (#9893).
- **Upgrading and migrating within one controller tick can still slip a
  write past the stand-down.** `gc stop` before `bd migrate schema` is the
  supported procedure; the stand-down bounds the damage when it is skipped.
- **A `gc stop` that a running controller carries out can still ask a
  refusing store again for each agent and pool.** The single-notice fix
  above covers `gc stop` when no controller is running.
- **`gc doctor` cannot tell whether a stopped city's stores need migrating.**
  It reports them `not checked` rather than start them. `gc start` checks
  them.
- **`gc start`'s store check starts each stopped proxied store's bd proxy**,
  even when it then refuses. With `--dry-run` the check reads no stopped
  store, but the rest of the dry run still starts the city's stores. Under
  bd 1.4 that counts as running bd 1.4 against the store (see "Staying on
  bd 1.3.x").
- **A restart of gc's managed Dolt server that bd's transport-error recovery
  began during a store's schema read runs to completion before `gc start`
  goes on**, even past the read's 60-second deadline. Its own timeout
  bounds it at 2 minutes.
- **`gc bd` rejects flags that only bd 1.4 has.** Its flag table comes from bd
  1.3.2; run `bd` directly for those.
- **Builds of `main` (edge, `brew install --HEAD`) from 2026-10-07 to
  2026-11-18 ran `bd migrate schema` on every start and reload**, with
  whatever bd was on PATH. A store such a build started with a bd 1.4
  prerelease is already at v74 and needs bd 1.4.
- **The 1.5.1 known issue about `gc doctor` marking a proxied store
  `not checked: store not running` as passing when it cannot read the
  proxy's process details is not fixed in 1.5.2.**

## [1.5.1] - 2026-10-24

### Upgrading Notes

- **Exec adapters and setup commands are now cancelled with SIGTERM, not
  SIGINT.** When gc cancels an exec session adapter, or a `session_setup`,
  `session_setup_script`, `session_live` or `pre_start` command run by the
  tmux or herdr provider, it sends SIGTERM to the command's process group,
  then SIGKILL after the grace period: 2s, or 10s for setup commands when
  `[session] setup_max_timeout` is set (#7018, backported in #7953). Under
  SIGINT a rollback trap could be skipped, leaving behind whatever the script
  created: a shell that inherits SIGINT ignored (as a background job of a
  non-interactive shell does) cannot trap it, and a SIGINT that lands during
  a command substitution can wedge bash 5.2. If your script traps only `INT`,
  add `TERM` (e.g. `trap rollback INT TERM`). Non-shell adapters that relied
  on SIGINT's default action (e.g. Python `KeyboardInterrupt`/`finally`) must
  handle SIGTERM explicitly. The bundled `scripts/gc-session-docker` already
  traps `TERM`.
- **Upgrade Beads (`bd`) to v1.3.2.** gc 1.5.1 pins and is tested against bd
  v1.3.2 (`deps.env` `BD_VERSION` and the go.mod library), a stable release
  that keeps bd v1.3.1's schema: v1.3.1 plus the `bd purge` live-dependent fix
  (beads#7031), the backup watermark fix (beads#7032), the blocked-state
  recheck publication fix (beads#6876, backported in beads#7146), the skipped
  no-op `DOLT_CHECKOUT` on fresh connections, so a least-privilege Dolt user
  works with the native store (beads#7322), batched bulk ID reads, so
  `bd export` and gc's `jsonl-export` order no longer stall on very large
  wisp sets (beads#7603), `bd purge` keeping `--limit` in its confirmation
  hint (beads#7540), and a Go 1.26.10 / x/net / grpc / thrift security
  rebuild. Install it with `brew upgrade beads` (or `brew install beads`),
  from the
  [v1.3.2 release assets](https://github.com/gastownhall/beads/releases/tag/v1.3.2),
  or with `go install github.com/steveyegge/beads/cmd/bd@v1.3.2`. Read beads'
  [v1.3.2 upgrade notes](https://github.com/gastownhall/beads/blob/v1.3.2/CHANGELOG.md#132---2026-10-23)
  before upgrading scripts that call bd directly. A city that stays on bd
  v1.3.1 keeps working: a proxied city or rig (the default for new cities)
  always uses the bd CLI, and `gc doctor` does not flag bd v1.3.1 there; one
  that connects to its Dolt server directly falls back from its native store
  to the bd CLI (`version_compat` preflight gate), with a `gc doctor`
  `beads-store` warning.
- **A city's first start after a bd upgrade runs `bd recompute-blocked` once
  per scope.** beads migration 0059 wrongly marks some beads blocked across
  relates-to, discovered-from and other non-blocking edges (beads#7037). It
  hits any store that crossed 0059: one upgraded from bd v1.2.x or older, or
  one that ever ran bd v1.3.0 or v1.3.1. Those beads drop out of `bd ready`
  and gc stops dispatching them. gc repairs the city and each Dolt-backed bd
  scope it owns, records the bd version in that scope's bd config
  (`custom.gascity.blocked_repair_bd_version`) so later starts skip it, logs
  `recomputed is_blocked for <scope> under bd <version>: N rows corrected`,
  and emits `beads.blocked.recomputed` (a fresh city records one 0-row event
  per scope). The supervisor does the same, and `gc rig add` repairs the rig
  it adds. It does not touch external Dolt servers, complete storage bindings
  or non-bd providers: run `bd recompute-blocked` in those scopes yourself.
  Scopes are repaired four at a time before agents start: a city with three
  rigs and 5,000 beads per scope took about 1.5s. A failed repair only warns,
  and gc retries it on the next start. The repair runs only when a city
  starts: if you upgrade bd while a city is running, run `gc restart` for it
  (or `gc stop`, then `gc start`), or restart the supervisor and every city it
  hosts with `gc supervisor stop --wait`, then `gc start`. `gc start` on a
  city that is already running does not repair it (#7087).
- **A city migrated by `gc storage migrate` in gc 1.5.0 refuses to start
  until you repair it.** 1.5.0's migration kept the work store's copy of every
  bead it moved, and any reader that reached the work store first was served
  the frozen copy, so finished workflow steps were dispatched again and again
  (#5987). `gc storage migrate` now clears those copies after the copy is
  proven: it writes every row the copy manifest names, with its edges and
  payloads, to `<binding root>/infra.retained-source.jsonl`, re-reads the
  backup and checks it against the source, and only then removes the rows.
  Rows the manifest never proved block the clear and name
  `gc storage recover-stranded`. Boot refuses a converged city that still
  holds copies (`storage.binding.unconverged`, outcome `retained-copies`)
  and prints the repair: `gc stop`, then
  `gc storage migrate --from-work --fleet-stopped`, then `gc start`. The same
  run resumes an interrupted clear. `gc storage status` reports the backup
  and the retained copies and exits non-zero while copies remain. After a
  clear, pointing `[storage.classes]` back at `work` (or deleting
  `[storage]`) is refused, because the work store no longer holds that
  state; rolling back now needs the backup. The backup holds the bead fields
  the copy carried, not bd-only fields (notes, comments, close reason,
  history). On bd and native Dolt work stores, a blocking edge from a work
  bead into a still-open moved bead, and `tracks`/`related` edges into moved
  beads, cannot be kept: migrate lists each one before it deletes anything,
  records it in `gc storage status` and on the `storage.binding.*` event
  (`lost_cross_edges`), and keeps it in the backup. Of the six split-city
  issues that 1.5.0's "`gc storage migrate` is experimental" note listed as
  open, #5987 is fixed by this change, and #5974, #6015 and #6129 are fixed in
  this release (see Fixed). #6242 was already fixed in 1.5.0:
  `gc convoy delete-source` and `reopen-source` read the relocated graph
  binding (#5633). #6348 applies only to a city that relocates nudges alone,
  which boot refuses: this build serves either no relocated class or all five
  infrastructure classes on one binding. `gc storage migrate` is still
  experimental: run `gc storage preflight` first, back up every store
  involved, and do not migrate a production city you cannot restore. See the
  "Upgrading a city migrated by gc 1.5.0" section of
  `docs/runbooks/split-storage-classes.md` (#7074).
- **`gc init` and `gc start` refuse to register a city with a supervisor
  from a different gc installation.** When the running supervisor's
  executable is a different file from the invoking `gc` (for example a
  Homebrew launchd supervisor and a tarball `gc`), registering would hand the
  city to the other binary. Both commands now refuse and print both
  identities and the fix: `<this gc> supervisor install --force` for a
  launchd or systemd supervisor, or stop a directly started one. `gc init`
  has already written the city and tells you to run `gc start` afterwards.
  Pass `--allow-supervisor-mismatch` to keep a deliberate mixed setup; `gc
  start` then also skips the build-drift restart, which could only relaunch
  the other binary. An in-place upgrade of the same executable never refuses:
  `gc start` restarts the supervisor on build drift, now also after a
  Homebrew upgrade, where both build ids read `unknown` and the release
  version decides. `gc status` only warns, on stderr. The check adds one
  `/health` call (2s bound) when a supervisor is running and is silent when
  none answers (#7046).
- **Restart the supervisor on the new binary before running
  `gc doctor --fix`.** gc 1.5.1 moves the pin `gc init` writes for the
  bundled `[imports.core]` and `[imports.bd]` packs to a commit whose trees
  match the content this binary embeds. The June 2026 pin every gc through
  1.5.0 wrote is now always served from the embedded packs and never fetched
  (fetching it would install the June core pack), so an upgraded city keeps
  loading unchanged.
  `gc doctor` now reports the old pin as a `packv2-import-state` warning, and
  `--fix` re-pins it offline. A 1.5.0 supervisor that is still running does
  not know the new pin and fails with "locked but not cached" until
  `gc import install` fetches it, so run `gc supervisor stop --wait`, then
  `gc start`, on the new binary first. Stopping the supervisor stops every
  city it hosts until `gc start` runs. Each superseded pin gets its own
  synthetic cache directory until `gc doctor --fix`. Downgrading a city
  initialized or re-pinned by 1.5.1 to gc 1.5.0 needs one `gc import install`
  with network (#7070).
- **Dolt 2.2.0 is the pinned Dolt.** `deps.env`, the installers, CI, the
  container images and the Kubernetes manifests move from Dolt 2.1.7 to 2.2.0,
  the Dolt the pinned beads release is tested on. Do not move a city to Dolt
  2.3.x: 2.3.0 and 2.3.1 break `CALL DOLT_RESET('--hard')` on some fresh
  databases, and later releases have not been measured by beads (#7070).
- **`gc stop` exits non-zero when it cannot confirm that every session
  stopped.** When listing sessions fails completely or in part, the orphan
  sweep's listing fails, or checking a target session returns an error,
  `gc stop` no longer prints `City stopped.` and exits 0. It still stops
  every session it did see and shuts down servers and the bead store as
  before, names the sessions it could not verify, prints
  `gc stop: stop not confirmed: ...` and exits 1; on the supervisor path the
  registration is restored. An absent runtime server still counts as a
  complete, empty inventory, so stopping a stopped city still succeeds, except
  on the herdr runtime, which cannot tell a missing server from a failing one:
  a repeated `gc stop` of a herdr city whose server is already gone reports
  `stop not confirmed` and exits 1. Scripts that treat a non-zero `gc stop` as
  fatal should resolve the reported runtime error and run `gc stop` again; on
  herdr, once you have confirmed the herdr server is not running, treat that
  exit as stopped (#6764).
- **An exec session provider's `start` or `provision` that exits 2 now fails
  the start.** Exit 2 meant "unknown operation, treat as success" on `start`
  and `provision` too, so a `set -e` wrapper whose `grep` or `jq` exited 2 during `start`
  counted as started and the half-created box was never cleaned up. Neither op
  can be unknown, so exit 2 from them is now a failure, and a failed `start`
  runs `stop` to tear the box down unless the name was already in use. Wrapper authors: return 0 from `start` and
  `provision` on success. Exit 2 keeps meaning "unknown operation" for other
  undeclared operations.
- **A SQLite bead store holding wrapped ids refuses to mint until you run
  `gc storage repair-sequence`.** Older builds could wrap a SQLite store's id
  sequence past 9223372036854775807 into `<prefix>--<n>` ids and then re-issue
  ids. gc now keeps a persisted, fsynced floor per prefix and never re-issues
  an id: on a store where a negative `<prefix>--<n>` id ranks above the floor,
  creates fail with an error naming `gc storage repair-sequence`. Run it
  without `--floor` to see the floor and the highest id; the command help
  explains whether to delete stray rows or raise the floor (a negative floor
  on a wrapped store cannot be undone). Stop every process running an older
  build before repairing. Builds without this fix refuse to open a store whose
  floor is negative (#6834).
- **`gc doctor --json` reports `"ok": false` when a blocking check fails.**
  The JSON envelope always said `"ok": true`. It now matches the exit code:
  `false` only when `blocking_failed` is non-zero, `true` for advisory-only
  failures. Automation that read `ok` alone was missing real failures
  (#5950, #6006).
- **`gc import add --version <semver>` resolves registry packs against the
  registry's releases.** A pack published in a configured registry, such as
  the gascity-packs catalog, is versioned by its `[[pack.release]]` entries,
  not by git tags, so the "Exactly this version" command
  `gc pack registry show` prints failed with `no tags ... match constraint`.
  Worse, a range such as `--version '>=0.1.1'`, a plain `gc import add`, and
  `gc import install`/`upgrade` of a semver constraint resolved against the
  gascity-packs repository's own tags and could lock the wrong content (for
  bmad, `0.4.0`, a repository tag that is no pack release). Every lock sync
  (add, install, upgrade, `gc rig add`, doctor repairs, init) now resolves
  those sources against the registry's non-withdrawn releases, records the
  release version and commit, and verifies the fetched content against the
  release hash; a mismatch fails without writing `pack.toml` or
  `packs.lock`. A plain 1.5.0 `gc import add` of a registry pack recorded a
  range built from the repository tag it locked (for bmad,
  `version = "^0.4"`), and that range matches none of the pack's releases:
  `gc import upgrade` fails with
  `registry pack main:bmad has no release matching "^0.4" (available: ...)`,
  and once that run has cached the registry catalog, `gc import install` fails
  the same way. Set `version` in every such `[imports.<name>]` entry to a
  range of the listed releases (for example `^0.1`), then run
  `gc import upgrade`; one import left unedited fails the whole sync. For a
  city with a single such import, `gc import remove <name>` followed by
  `gc import add <source>` also works (#7071).
- **A formula step that means "blocked, stop the graph" must close with
  `gc.outcome=fail`.** A formula step bead (one carrying `gc.step_ref`) that
  closes with `gc.outcome=pass` now satisfies its dependents even when it also
  records `gc.work_outcome=blocked`, so workflows no longer stall after such
  a step. Plain work beads are unchanged: a blocked work outcome still
  withholds their dependents.
- **`bead.closed` is emitted for every close gc observes.** A
  `Update(status=closed)` now emits `bead.closed` instead of `bead.updated`,
  re-closing an already-closed bead no longer re-emits, and orders and
  autoclose now fire for closes made with `bd` or `gc bd` (#6860).
- **`nudge-on-route` no longer retries a failed nudge on a repeated, unchanged
  `bead.updated`.** The controller now drops a `bead.updated` that repeats the
  last one recorded for the bead within 20 minutes (see Fixed). The order
  nudges a routed bead's target once, and it used to retry a failed nudge each
  time the unchanged bead was announced again; it now retries when the bead
  changes, or when the unchanged bead is recorded again after 20 minutes.
  Other orders and scripts that trigger on `bead.updated` likewise no longer
  see those repeats (#7023, backported in #8228).
- **API session creates for a demand-only singleton are refused.** `POST
  /sessions` with `kind: "agent"` for a pool agent with
  `max_active_sessions = 1`, `min_active_sessions = 0` and no
  `[[named_session]]` now returns 400 `demand-only-singleton` instead of 202
  and a session that never started. An API wake of such a session records the
  wake (clearing holds) and returns the same error unless the session is
  running or its start is already in flight (#6858).
- **A partially routed convoy sling answers 200 with status `partial`.**
  `POST /v0/city/{city}/sling` reports a convoy whose children were routed
  only in part as 200 with `status: "partial"` and the failed children in
  `batch.failures`, so API clients must check `status`, not only the HTTP
  code. A convoy where nothing routed is still an error. A remote `gc sling`
  older than 1.5.1 does not check `status`: it exits 0, and its `--json`
  output reports `success: true`. Upgrade remote `gc` clients alongside the
  server.
- **Supervisor API status codes and payload shapes changed for several
  edits and reads.** API clients that branch on the old codes or on `null`
  fields need updating:
  - Edits to a rig-qualified agent served by a generic `scope = "rig"`
    template (`PATCH`, `suspend`, `resume` on `/agent/{rig}/{name}`) now
    apply to the template, and so to that agent in every rig the template
    serves, and return 200 instead of 404; `DELETE` on such an agent returns
    409; delete the template instead (ga-l24lrx, #7076).
  - A config edit whose `[patches]` entry names a target missing from the
    merged config returns 400 instead of 500.
  - Closed sessions report `state: "closed"` instead of an empty state, on
    `GET /session/{id}` and in the session list, which returns them for
    `?state=closed` or `?state=all`.
  - Unset optional fields are omitted instead of sent as `null`: the map and
    struct fields of agent, rig and provider patches (`Env`,
    `OptionDefaults`, `Pool`, `ContextAdvisory`, `FormulaVars`), and the
    absent records and `Metadata` of external-messaging inbound/outbound
    results. The OpenAPI spec no longer lists them as required.
- **The reaper's age gates use UTC on non-UTC Dolt servers.** Bead
  timestamps are stored in UTC, but the reaper compared them with the
  server-local `NOW()`. It now uses `UTC_TIMESTAMP()`. On a UTC server
  nothing changes. West of UTC, the first run after upgrading catches up on
  the closes, stale-issue closes and session prunes the old gates delayed by
  the server's offset; east of UTC, rows the old gates handled early now wait
  the full configured age. The session-prune guard now counts candidates on
  the same UTC cutoff `bd prune` uses, so it can no longer miss non-session
  beads `bd prune` would delete (#7136, backported in #7498).
- **An unchanged reaper or Dolt backup escalation mails once a day, not on
  every run.** The `reaper` order (every 30m) and the `mol-dog-backup` order
  now raise their failures as incidents. `escalate.sh` records each delivered
  incident under `GC_ESCALATE_INCIDENT_DIR` (default `<city>/.gc/incidents`)
  and, while its fingerprint is unchanged, sends nothing until
  `GC_ESCALATE_REMINDER_SECONDS` (default 86400) have passed; a changed
  fingerprint mails at once, and a clean run resolves the incident so the
  next failure mails at once too. A suppressed run says so on stdout and
  exits 0. To have the next run mail an incident at once, delete its
  `.gc/incidents/*.state` file. A pack that overrides `escalate.sh` now
  receives `--incident-key KEY --fingerprint F` on an alert and
  `--resolve-incident KEY` on a clean run: the override must accept or
  ignore those flags and must send nothing for `--resolve-incident`. An
  override written for 1.5.0, which rejects the flags as a usage error (exit
  2, or an error that names the flag), keeps alerting: the order sends the
  alert again without them, so it mails on every run, without
  deduplication, and the order's output names the override as predating
  incident keys. See "Why a maintenance alert did not repeat" in
  `docs/getting-started/troubleshooting.md` (#6363 and #8231, backported
  in #8218 and #8232).

### Added

- **`gc storage repair-sequence`** inspects a SQLite bead store's id-sequence
  floor and, with `--floor`, raises it (`--dir` for a store other than the
  city's SQLite infrastructure binding, `--prefix`, default `gcg`). See
  Upgrading Notes (#6834).
- **`gc storage migrate --from-backup`** re-copies a cleared city's binding
  whose database is gone from the retained-source backup, with edges and
  payloads. It runs only in that state; `--from-work` refuses there, since the
  work store no longer holds the slice (#7074).
- **`--allow-supervisor-mismatch` on `gc init` and `gc start`** registers or
  starts a city even when the running supervisor is a different gc
  installation (#7046).
- **`gc agent is-foreign <identity>` reports whether this city can vouch for
  a claim's assignee.** It exits 0 (`local`) when the identity resolves
  against this city's roster, or when one of this city's own session records,
  open or closed, answers to it under its bead ID, session name, alias,
  configured named identity or sole alias-history entry; 1 (`foreign`) when
  neither does; and 2 (`unknown`) when it cannot answer (no roster, a failed
  lookup, an unresolvable city, bad usage). `--json` adds the reason
  (`roster`, `session_record`, `foreign_binding`, `absent_from_roster`,
  `no_config`, `lookup_failed`) and its detail. `local` is not a liveness
  claim. Scripts and formulas that reap claims should ask it instead of
  re-deriving identity rules, and treat anything but exit 0 as "protect"
  (#5955, #7895, backported in #8230).

### Changed

- **Ready work in a SQLite infra ledger is ordered priority-first.** On a city
  that relocates classes to a `sqlite-beads` binding, that ledger's ready read
  returned rows oldest-first (`created_at, id`). It now returns the canonical
  `(priority, created_at, id)` order that `bd ready` and gc's cached ready
  reads already use, and applies `Limit` after sorting. When several ready
  beads in the ledger route to one pool template, the bead a new session takes
  its trigger, worktree and pack from is now the highest-priority one, oldest
  first within a priority; the order in which sessions claim work does not
  change. `GET /v0/beads/ready` also returns the relocated graph leg's rows in
  this order (#6863).
- **`gc supervisor start` on macOS starts the installed launchd job.** When
  the supervisor LaunchAgent is installed and launches this `gc`, `gc
  supervisor start` loads and kickstarts it instead of forking a detached
  supervisor that ran outside launchd's KeepAlive and passed every provider
  credential in your shell to agent sessions, even with
  `GC_SUPERVISOR_OMIT_PROVIDER_CREDS=1`. Where launchctl cannot start the job
  (no GUI session over SSH, CI) it warns and forks as before. A plist that
  launches a different gc installation is never started; `gc` forks and names
  `<gc> supervisor install --force` (#6966, #7048).
- **A slow Dolt identity probe is retried instead of failing `gc init` and
  `gc start`.** The `dolt config` identity probes (`user.name` and
  `user.email`) ran once with a fixed 2s deadline, so a loaded host stopped
  startup with `dolt config probe timed out after 2s`. They now get a 5s
  budget, then retries at 10s and 20s with a stderr notice per retry, and
  share a 60s total. The `dolt version` and `bd version` probes, whose timeout
  only skipped the minimum-version check, get the same retries. A probe that
  exits on its own still reports its result at once (#7044).
- **The `gascity/roles` rig pack is served from the gascity pack's embedded
  copy.** `gc init` with the default gascity template and `gc rig add` no
  longer clone the whole gascity-packs repository for it, so they work
  offline. Existing cities need no migration; once the old clone has not been
  modified for `--keep-days` days (default 7), `gc import prune --apply`
  reclaims it (ga-73eoo, #7005).
- **Tutorial 01's sample `city.toml` matches what `gc init` writes,** and it
  explains that `sha:<pinned commit>` on the `core` and `bd` imports names the
  copy of each pack bundled with `gc` (#7045).
- **Config, exec-provider, agent, orders and API reference docs now match the
  code.** The `wisp_ttl` example was `"7d"`, which does not parse (Go
  durations have no day unit) and leaves wisp GC off; it is now `"168h"`.
  `idle_timeout` and `max_session_age` say they do not apply to
  `mode = "always"` named sessions, the Gastown recipes stop setting
  `idle_timeout` on the always-on mayor and show how to suspend `boot`, and an
  exec order's default `timeout` reads 300s, not 60s. The exec session
  provider page lists every field `start` receives, the per-operation
  deadlines, the `stop` after a failed start and what the session `env`
  carries, and no longer calls `start` fire-and-forget, says gc sends the
  startup `nudge` through the `nudge` operation, or says the start config
  leaves out `ready_prompt_prefix` and `ready_delay_ms`. The agent guide covers
  Claude's builtin `permission_mode = "unrestricted"` and `effort = "max"`
  defaults and how to override them; the orders tutorial covers `rig = "*"`
  and not pairing an override with `skip`; the API reference says what each
  endpoint's agent count counts and that the supervisor serves its
  spec at `/openapi.json`, `/openapi.yaml` and `/docs`; the events reference
  says the `cache-reconcile` actor names the cache, not whoever closed the
  bead; the one-controller rule in the hardened-city runbook now covers every
  city and Kubernetes rollouts; and the `contrib/` scripts link to pages that
  exist (#8212).

### Fixed

- **Split storage: `gc bd show` and `gc bd dep list`/`dep tree` no longer
  answer a relocated bead from the work store's pre-migration copy.**
  `gc bd show --long <id>`, `gc bd show <id1> <id2>` and
  `gc bd dep list`/`dep tree` of a relocated bead fell through to bd on the
  work store and answered from the retained copy; unserved by-id reads now go
  through the same residence check as writes (#6015, #7066).
- **Split storage: `gc sling <target> <formula> --formula` works on a city
  whose graph class is relocated.** It failed with `setting gc.routed_to on
  gcg-1: ... bead not found` and leaked an open, unrouted wisp per attempt;
  the root is now routed through the store that minted it (#6054, #7059).
- **Split storage: `gc sling` refuses a reserved coordination-class id**
  (`gcg-`, `gcm-`, `gcs-`, `gco-`, `gcn-`, `gcnq-`) that no store holds,
  instead of creating a new task bead titled with it (#5974, #5975).
- **Split storage: `gc workflow delete` and `gc convoy delete-source` reach
  ephemeral steps in a relocated binding.** Wisp-tier steps, ephemeral roots
  and nested workflows launched from a wisp step were left open and rootless
  (#6129).
- **Split storage: pools demand-spawn for routed work in the city work
  ledger.** On a converged split city the pool-demand probe read only the
  class binding, so a routed bead in the work ledger was claimable but never
  counted; demand now counts over the work ledger then the binding, as
  `gc ready` reads them. Single-store cities are unchanged (#6019).
- **Fenced writes to relocated classes honor `[beads] conditional_writes` on
  split cities.** On a city that relocates sessions, graph, messaging, orders
  or nudges to a storage binding, nothing stamped the conditional-writes mode
  onto the binding engine, and the one-shot CLI's emitting wrapper hid the
  stamp again. Under `auto` and `require` every fenced write to a relocated
  class (session wake/kill fences, pending-create rollback, molecule attach,
  control epoch, drain reservations) silently took the unconditional legacy
  path. The binding engine is now stamped, the SQLite engine reports whether it
  can fence, the `require` boot preflight probes the binding once per engine,
  and `gc status` reports the binding engine's mode (#6917, #7194).
- **A control row only wakes the control dispatcher of its own root scope on a
  split city.** The default `scale_check` probe re-read the durable route of a
  control bead whose route repair had been suppressed or deferred, and on a
  class-binding city every dispatcher reads the binding, so the dispatcher the
  stale route named was demand-spawned for a row it must not serve (#7206).
- **Split-storage cities no longer close seats that still hold work-store
  claims.** On a city whose sessions live on a class binding, the pool-slot
  close gate, the drain-ack escalation, the pool-slot retire and the stranded
  repair read the sessions binding as the work leg and never saw claims on the
  city work store, so seats closed while holding claims and the stranded
  branch never ran. Every close gate now reads the census's leg set (the city
  work store, the serving rigs, the bindings) for every seat, from a per-tick
  seat work index that reads each leg once per tick. A rig-bound seat's
  city-store claim now holds the seat, and rig stores `city.toml` does not
  declare are no longer read (#7480).
- **The close cascade releases a closed seat's work on every leg.** On a split
  city a dead or closed seat's claims on the city work store and the rigs
  stayed on the closed row until the orphan sweep reset them. The cascade now
  releases on the gates' legs and under the gates' identities (a claim made
  under an old alias is left to the orphan sweep), fencing each release on the
  row's status and assignee (#7487).
- **A claim made after a tick's read stops the close.** Before a gate-decided
  close, and before an idle-timeout kill, gc re-reads the seat's claims and
  keeps the seat when it finds one; a close that releases anyway releases the
  late claim too. The re-read is live on local stores and answers from the
  cache only on the work store and bd rigs: when the cache cannot answer, the
  close or kill goes ahead on the tick's read, and a late claim there stays on
  the seat (#7525).
- **`gc bd show <id>` works again on a refused split city whose binding holds
  migrated beads.** The by-id relic refusal now applies per id: only an id the
  class binding holds, or that the migration's copy manifest records
  delivering, is refused as a frozen pre-migration copy. Every other work bead
  reaches bd. Without a readable manifest the old city-wide refusal still
  applies whenever the binding holds any id outside its reserved prefixes
  (#7430).
- **`gc storage status` reports a boot-plan refusal and exits non-zero.** Two
  of its three paths, including a served split city, returned 0 without
  resolving the boot plan; the refusal is now reported in the readout and in
  the exit code. An unsupported `[storage.classes]` arrangement is still
  reported only by `gc start`: status prints `binding: none` for it and exits
  0 (#5219, #5233).
- **Large graph cooks into a SQLite store no longer fail with
  `database is locked (517)`.** The id allocator no longer overflows into a
  walk over occupied ids, the graph transaction starts `BEGIN IMMEDIATE`
  (also when the store path does not parse as a URL), and busy retries back
  off with jittered exponential backoff. MemStore's pinned-id sequence lift
  uses the same strict suffix parse as SQLite, so an overflowed pinned id
  cannot wrap the sequence (#6827, #6833).
- **Releasing a dead session's claim no longer erases a newer claim on the
  same bead.** With `[beads].conditional_writes` at `auto` or `require` on a
  capable store, the retired-session and orphaned-pool release paths clear the
  assignment and affinity metadata in one write guarded by the snapshot's
  revision, so a successor that re-claimed the bead after the controller's
  `List` (even under a reused assignee name) is left alone. Native-store list
  rows carry that revision. The guard cannot tell a newer claim from any other
  write, so a status, assignee or metadata change since the `List` is reported
  as a conflict, the bead is left as it is, and the next tick decides again.
  `require` refuses a store without the capability, `auto` degrades to the
  legacy release, and `off` (the builtin default) is unchanged. A snapshot
  without a revision (a row not rewritten since its store began recording
  revisions) keeps the legacy status-and-assignee fence (#7384, backported in
  #7581).
- **The core `orphan-sweep` order no longer releases claims it cannot vouch
  for.** On a rig store shared with another city it used to release that
  city's live claims as dead, in every shape they take: `<rig>/<name>` crew,
  foreign-binding pool instances (`<rig>/<binding>.<name>-<n>`), runtime
  session names and bare session bead IDs, with a false cause note and a mail
  for each sweep (#5955). The order now asks `gc agent is-foreign` about every
  claimant that is neither configured nor live, in HQ and in every rig, before
  any revalidation or session probe, and keeps the claim unless the verb
  answers `local`. Each sweep that keeps claims prints `protected K
  foreign/unknown claims` in its summary and a line naming every kept identity
  and its claims, and declares a `partial` outcome, which the controller
  records as an `order.skipped` event with one scope per identity; the run
  still exits 0, and a sweep that only protects sends no mail. The verb is
  asked at most once per distinct identity per sweep, within a gate budget of
  `GC_ORPHAN_SWEEP_GATE_BUDGET_SECONDS` (default 120, under the order's 4m
  timeout); past it, the remaining claimants are not asked, their claims are
  kept and named with a "gate budget … exhausted" reason, and the sweep says
  how many identities it did not ask. Where `timeout` is installed, an ask
  still running when the budget runs out is abandoned and its claim kept and
  named too, so one stalled store cannot run the sweep into the order's
  timeout. Identities are asked from a random starting point each sweep, so a
  large set of foreign claimants delays, but does not starve, release of a
  dead local claim. Unlike the Go
  pool sweep, the order has no route filter, so it gives bare identities no
  shape exemption: a dead local ephemeral or bead-ID claim stays releasable
  through its own session record. Migration notes: a person's claim, or a
  local agent's claim whose config and session records are both gone, is now
  kept and named every sweep instead of released; release it by hand with
  `gc bd release-if-current <id> <assignee>` (#7895, backported in #8230).
- **The pool orphan sweep treats a claim it cannot observe as unobservable,
  not dead.** On a shared store, an assignee in `<rig>/<name>` form that this
  city's config does not mint — another city's identity, a binding this city
  imports only on another rig, or an agent, binding or namepool name since
  REMOVED from local config — used to be judged by local session evidence
  alone and silently stripped (`in_progress` → `open`, assignee cleared).
  The dead-assignee sweep now keeps such a claim unless one of this city's
  own session beads, open or closed, answers to the identity under its alias,
  its configured named identity or its sole alias-history entry (looked up per
  identity, at most once per pass), and logs one
  `protected N foreign/unknown identities` summary per pass naming each
  identity it kept and its claims. A namepool seat whose name was trimmed
  therefore stays reapable after it closes; claims under the earlier aliases
  of a seat renamed more than once are kept and named. The orphan-close
  release of a confirmed orphaned session is unchanged. The core `orphan-sweep`
  order now applies the same gate through `gc agent is-foreign`; see the entry
  above. Migration notes: a `<rig>/<name>` identity moved to another city on
  the shared rig store keeps being released here until this city's closed
  session records for it are purged or re-aliased.
  The session record of a removed agent, binding or namepool name lasts until
  closed session beads are purged, which happens only after
  `GC_INFRA_SESSION_PURGE_AGE` (default 72h) on a relocated SQLite sessions
  ledger with `wisp_ttl` set, or after `GC_REAPER_SESSION_PURGE_AGE` (default
  720h) in the city store when the reaper's `GC_REAPER_SESSION_BEAD_PATTERN`
  (default `gm-*`) matches the city's session bead IDs or is set to `""`.
  Anywhere else closed session beads are kept indefinitely. Once the record is
  purged, the sweep protects the identity's outstanding claims, so release them
  explicitly (`gc bd release-if-current <id> <assignee>`/reassign) when
  retiring one, and watch the summary line for claims held back (#5959,
  #7763, backported in #8210).
- **Closed session rows no longer read as live.** On file-backed and SQLite
  stores, closing a session wrote its terminal metadata and its closed status
  as two writes, so a concurrent wake could leave a row `status=closed
  state=awake` that the reconciler and `gc session list` treated as running.
  Session closes, controller closes and pending-create rollbacks now use one
  revision-fenced write; a stale status heal no longer reverts a concurrent
  `gc session suspend`, `kill` or close; a terminal provider error during a
  pending create closes the row as `failed-create`; and ACP startup and
  rollback are fenced so a completed start is not closed as failed (#6109,
  #6114, #6583, #6745, #6747, #6756, #6784, #6802).
- **The tmux runtime stops, reads and types into sessions by exact name.**
  tmux resolves a bare `-t name` by unique prefix, so stopping an
  already-exited `worker-1` killed a live `worker-10`, and metadata reads,
  `send-keys` and `capture-pane` could land on another agent. The tmux
  runtime's stop and liveness checks, metadata reads and writes, `send-keys`,
  `paste-buffer`, `capture-pane`, rename and respawn now use an exact target,
  and a tmux metadata read error is no longer reported as an unset key. Still
  matched by prefix in this release: every session-targeted command of the ssh
  runtime, whose stop and relaunch can still kill or replace a prefix-matching
  remote session (fixed on main by #7682), and the tmux runtime's
  `set-option`, `set-hook`, `resize-pane`, `attach-session`, `switch-client`,
  `select-window`, `list-windows` and `display-message -d` (#6876).
- **tmux session state no longer reads every session as absent on a busy
  city.** Steady invalidation could keep the state cache from publishing any
  fetch until it went stale, so healthy sessions were drained, restarted or
  reaped (#6800).
- **`gc stop` holds the controller lock through bead-store shutdown, and
  `gc start --foreground` takes it before starting the bead-store
  provider,** so a racing start or supervisor restart can no longer run a
  controller against a provider that `gc stop` is retiring, and a racing
  `gc start --foreground` no longer starts or restarts that provider. A
  supervisor-hosted `gc start` or `gc register` that races a `gc stop` still
  runs the bead-store start before it takes the lock, then waits for the stop
  and starts the city again (#6742, #6789).
- `gc stop` stops the city's nudge pollers and never reopens a stopped city's
  store (#6857).
- **Event log rotation no longer loses events.** A short-lived `gc` command
  could rotate `events.jsonl` from a stale file handle, after which the
  supervisor appended to a deleted file; one city lost about 225,000 events.
  Only the supervisor's recorder (or a standalone controller holding the
  controller lock) rotates now, every writer locks a stable
  `events.jsonl.lock` sidecar and reopens a replaced handle, sequence numbers
  stay monotonic across rotation, and watchers no longer hold a rotated file
  open. The on-disk format and archive names are unchanged (#7022).
- **A run the controller deletes no longer stays `pending` in the run
  census.** When the controller's wisp GC deleted a run whose rows its bead
  cache did not hold (closed rows, a restarted controller, an evicted entry),
  or the read just before a delete failed, no `bead.deleted` event was
  recorded. The run view drops a run only on that event and replays the
  retained event log on every restart, so the run stayed listed as `pending`,
  and canceling it returned `run-not-found`. Every delete made through the
  controller's bead cache now records `bead.deleted`, carrying just the bead
  id when no copy of the row is at hand, and a bead listed twice in one batch
  records it once. Deletes made outside the controller, such as a script's
  `bd purge` or `gc bd delete`, are not covered, and runs stranded before this
  fix stay listed (#5934).
- The supervisor event stream includes cities started after the client
  connected (#6861). Delivery is at-least-once when a city's watcher is
  re-attached mid-connection, for example after the city stops and starts
  again: events already buffered for that city can be delivered again, and
  its seq in the composite SSE id can move back. Dedupe on city and seq.
- **The controller no longer records an unchanged bead as a new
  `bead.updated` event on every reconcile pass.** Its bead caches announced
  rows whose state had not changed, so on a busy city most `bead.updated`
  events were byte-identical repeats, and each one fed every event consumer,
  from the controller's own cache and wake path to orders that trigger on
  `bead.updated`. A cache now drops a `bead.updated` whose payload is
  identical to the last create or update the event log acknowledged for that
  bead within 20 minutes; after that an unchanged bead is recorded again.
  Creates, closes and deletes are never dropped, and a close or delete resets
  the bead. A failed append is logged and not remembered, so the next copy is
  recorded. See Upgrading Notes for `nudge-on-route` (#7023, backported in
  #8228).
- **Concurrent `gc init` runs sharing a Dolt database no longer force a
  second initialization over an active migration,** and a verified-empty
  store is initialized with plain `bd init` instead of a forced reinit that
  could stop partway through the schema on a loaded host (#6658, #6709).
- **`gc dolt compact` no longer looks for a pinned rig's database on the
  city's managed Dolt server.** A rig pinned to another Dolt endpoint
  (`gc rig set-endpoint --external`, a rig-local `--self` server,
  `[[rigs]] dolt_host`/`dolt_port`, or a bd binding to a remote host) keeps its
  database there, but the compactor queried the managed server for it. The
  `mol-dog-compactor` order failed every two hours with `Error 1049 (HY000):
  database not found`, or, when the managed server still held a same-named
  copy, flattened that copy and reported the rig's database as compacted.
  Compact now skips such a rig with a log line naming its endpoint, and skips
  a same-named copy on the managed server with a warning; `--only-db` cannot
  reach either. A rig whose `.beads/config.yaml` cannot be read is skipped
  too, with a warning naming the file. Rigs that inherit the city endpoint are
  compacted as before (#7994, #7997, backported in #8215).
- **The Dolt compactor docs no longer claim it only rewrites history this
  city grew.** The `gc-compact-base` watermark is a position, not an author:
  a database several cities write to is flattened for all of them when the
  city whose managed server holds it, or any city that reaches it over
  loopback, compacts it. A city skips an external endpoint on a non-loopback
  (for example cloud-hosted) Dolt host with exit 0, so it never compacts that
  database. "Shared and non-local databases" in
  `docs/troubleshooting/dolt-bloat-recovery.md` covers keeping a shared
  database out of `mol-dog-compactor` and a stop-everything `gc bd compact`
  procedure (#7896, #7993, backported in #8215).
- **One agent on a harness that cannot receive MCP no longer fails the whole
  city's start.** gc skips that agent's MCP projection with a warning naming
  the harness and the fix; that agent's own session start still fails with the
  same error (#6661).
- **The codex, copilot and antigravity managed hooks use the launcher's
  `gc`** (`${GC_BIN:-gc}`, with user bin directories appended to `PATH`), so
  an older `gc` in `~/go/bin` no longer rewrites a fresh city's bd shim
  (#6579).
- **Terminal steps of the core commit, report and prompt-synthesis formulas
  close themselves before `gc runtime drain-ack`,** so another session can no
  longer re-run a step the drain released. After three failed pushes the
  commit formula closes its step as a hard failure and leaves the work bead
  open with the commits in the checkout (#6992).
- **Drained on-demand named sessions wake for routed demand** aimed at their
  identity (#6692).
- **Namepool and other stable-alias seats are no longer retired while they
  hold a claim.** The awake, drain and reuse guards now match claims recorded
  under a session's stable alias (#6413, #6766).
- **The execution backstop's stall latch is bound to the session incarnation
  and expires after 30 minutes,** so a supervisor restart mid-drain no longer
  silences it for the rest of the seat's life. The session bead records the
  current hold in `execution_claim_hold` as `<reason> <time>` (#5701).
- **The reaper's session prune no longer escalates a stale or missing backup
  when it has nothing to delete.** The pattern path
  (`GC_REAPER_SESSION_BEAD_PATTERN`, default `gm-*`) checked the city store's
  backup age before anything else, so a city without a fresh bd backup of its
  city store raised a MEDIUM "Reaper anomalies detected" escalation ("bulk
  prune skipped: backup stale or absent") for a prune that, in most cities,
  would delete nothing. The reaper now first counts the prune's candidates
  (closed beads that match the pattern and closed more than
  `GC_REAPER_SESSION_PURGE_AGE` ago) and, when there are none, skips the
  backup check and the prune without an anomaly. When there are candidates,
  the backup-age and type-scope gates apply as before. A count that fails is
  reported as its own anomaly (`session prune candidate count failed for
  <db>`), and the gates still apply. An invalid pattern is now reported before
  the backup is checked (#6284).
- The core `orphan-sweep` order no longer misses live sessions when the
  session list exceeds the pipe buffer (#6714, #6728).
- **Unchanged Dolt backup sync failures and reaper anomalies no longer mail
  on every run.** `escalate.sh` takes `--incident-key` and `--fingerprint`:
  an alert whose fingerprint matches its last delivered one stays quiet for
  `GC_ESCALATE_REMINDER_SECONDS` (default one day), a changed fingerprint
  alerts at once, and both orders pass `--resolve-incident` on a clean run so
  the next failure alerts at once too. Deduplication is best-effort: when the
  state under `.gc/incidents/` cannot be read or written the alert is sent
  anyway, and a failed send is retried on the next run. The reaper's
  fingerprint ignores only a measured backup age, so a backup that goes
  missing alerts at once. The backup order's escalation reports each
  database's first failed attempt instead of its last, with common credential
  shapes redacted from every diagnostic. When `GC_ESCALATE_SEND_TIMEOUT_SECS`
  cuts a send off before `gc mail send` reports the mail written,
  `escalate.sh` now exits non-zero so callers that check the exit status can
  retry it; keyed incidents also retry, because a failed send records no
  incident state. A send cut off only after that report still counts as
  delivered. The backup order's missing-`flock` and offsite-publication
  alerts still mail on every run, and an `escalate.sh` override must accept
  or ignore the new flags. One that rejects them as a usage error, as one
  written for 1.5.0 does, is sent the alert again without them, so it keeps
  alerting, undeduplicated (#6363 and #8231, backported in #8218 and
  #8232).
- **The core `orphan-sweep` order times out a minute before its next run is
  due.** The order declared no timeout, so it ran under the 300s exec
  default, equal to its 5m interval. The cooldown counts from when a run
  starts, so a sweep killed at its timeout was due again at once, and on a
  slow store the sweep ran continuously. The order now sets `timeout = "4m"`,
  which leaves at most two minutes after the 120s foreign-identity gate
  budget, less the claim collection that precedes it. A city whose sweep
  needs longer can raise it with `[[orders.overrides]]`,
  `name = "orphan-sweep"` and a `timeout` (plus `rig = "*"` if a rig's own
  pack also carries the order).
- herdr agent starts retry when a fresh pane reports `agent_pane_busy` on a
  non-zero exit (#6637).
- A nudge that races an ACP agent's exit is dropped with a stderr line instead
  of failing with `file already closed` (#6540).
- Claude Code's feedback-survey dismissal no longer submits a stray `0` into
  the session (#6859, #7013).
- **Cost estimates price the Claude 5 family and Claude Opus 5.5.** The
  shipped default price table stopped at the Claude 4.x models, so every
  invocation on `claude-opus-5`, `claude-opus-5-5`, `claude-sonnet-5`,
  `claude-fable-5` or `claude-fable-5-1` was recorded unpriced and left out
  of `gc costs`' `EST_USD`, which read $0 for a city running those models.
  The table now carries Anthropic's list prices for all five. A price is
  found only for an exact provider and model match (ignoring case), so
  another spelling of the same model, such as a Bedrock model id, still needs
  its own `[[pricing]]` entry in `city.toml` or `pack.toml`; an existing
  `[[pricing]]` entry still outranks the defaults (#6384, #7713, backported
  in #8213).
- A gateway login reaches the Claude provider readiness probe.
- `POST /v0/city/{city}/sling` routes and cooks formulas exactly like
  `gc sling`: a rig bead's default formula is cooked in the rig store, title
  and vars reach the default formula, and a convoy's children are routed one
  by one. `gc sling` against a remote city reports a partial convoy failure
  like a local one: it prints the failed children, `--json` reports
  `success: false`, and it exits 1. `gc sling --on` stays refused for a
  remote city.
- **Order history reports `has_output` only for a run that recorded output,
  and an order that runs out of time says so.** Order history
  (`GET /v0/city/{city}/orders/history`) set `has_output` on every run of an
  exec order, because exec orders capture output, so a run that recorded
  nothing advertised output its history detail then served empty;
  `capture_output` still describes the order. An order stopped by its
  `timeout` (or the `[orders] max_timeout` cap) failed with a bare
  `context deadline exceeded` or `signal: killed` in its `order.failed`
  event, in the controller log for an exec order, and in `gc order run`'s
  error; the message now leads with the timeout it ran out of, for example
  `order timeout of 5m0s exceeded`.
- A session can close a bead it claimed under its session bead id without
  `--force`; `gc bd close` runs bd as that id. Claims recorded under a session
  name or alias still need `--force` (#6324). The close's audit actor is the
  assignee string.
- `gc session pin` and `gc session wake` report a demand-only singleton's pool
  session honestly instead of succeeding: pin is refused, and wake records the
  wake but exits non-zero unless the session is running or its start is
  already in flight (#6858).
- An API config edit is no longer lost when it lands while the controller is
  reloading config: a load hashes the city's convention trees before reading
  them, and a runtime reload can no longer publish an older config over a
  concurrent API mutation (ga-opn27h; backport of #7084).
- `GET /v0/city/{city}/patches/...` returns the patches declared in
  `city.toml` instead of 404/empty after they were applied (ga-8hk1fe).
- **The run API lists a formula-v1 run's steps and reports the run active once
  a step starts.** Formula-v1 instantiation types each untyped or `task`-typed
  non-root step `step`, and the run projection dropped that type. For a v1
  run, `GET /v0/city/{city}/runs/{id}/steps` returned no steps, and the run
  list, `GET /runs/{id}` and the run census kept the run `pending` while its
  steps were claimed and closed.
- **`GET /v0/city/{city}/sessions?state=closed` and `?state=all` list closed
  sessions.** The session list read only open sessions, whatever the filter,
  so a filter naming `closed` matched nothing. A filter that can match a
  closed session (`all`, or a list naming `closed`) now reads closed sessions
  too, reported with state `closed`; they come from the bead store rather than
  the cache. The default and every other filter still read open sessions from
  the cache. `gc session list --state closed` and `--state all` list them too
  when the city's supervisor answers the command.
- `GET /v0/city/{city}/agents` reflects a config change right away instead of
  serving a cached list keyed only on session state (ga-79peco).
- **`GET /v0/city/{city}/agents` reports a live bounded-pool worker as
  running, and no provider for the control dispatcher.** The agent list, the
  agent read and the rig counts probed a pool slot (`<pool>-1`) on a session
  name derived from the slot, but the controller runs an unaliased pool
  session under a name carrying its session bead id (`<template>-<beadID>`).
  Every worker of a pool with `max_active_sessions` set read `stopped` while
  `/sessions` showed it active, `?running=true` listed none of them, and a
  rig's `running_count` left them out. When a slot's derived name is not
  live, these endpoints now find the slot's session the way `/status` does
  and probe that one. A session whose bead still says active but whose
  runtime is gone still reads stopped, and a session store that cannot be
  read makes the list partial. The SDK's control dispatcher, which runs
  `gc convoy control --serve` and has no provider, was reported under the
  workspace provider, marked unavailable when that provider's binary was not
  on `PATH`, and could take its session's model and context from another
  agent's transcript in a shared work dir. It now reports no provider, its
  session reads no transcript, and a Claude agent sharing its work dir no
  longer loses its model and context on its account. (#4703, backport of
  #8211; thanks @remuscazacu)
- **The test suite's startup Dolt orphan sweep no longer deletes a live Dolt
  data directory when its `lsof` scan fails.** A scan that hit its 30-second
  deadline returned partial output with no error, so directories a running
  Dolt server held open looked orphaned and were removed. The sweep now
  refuses to delete anything when the scan times out, is killed by a signal,
  exits with an unexpected status, or prints no output (#7138, backported in
  #7507). This affects only people running the gascity test suite; no `gc`
  command runs this sweep.

### Security

- **Text sent to a Claude session no longer answers its permission prompt.**
  On Claude Code 2.1.28x gc missed the permission dialog, so
  `GET .../pending` stayed empty, `respond` returned `409 no_pending`, and an
  ordinary `submit` or nudge typed into the prompt, where its Enter approved
  the pending tool call. gc now recognizes the dialog by its "Do you want to
  …?" question and numbered menu (also when the question wraps), and
  `respond` picks the option by its label, so `deny` can no longer select
  "Yes, and switch to auto mode"; when no single option matches it sends
  nothing and returns 409 `invalid_interaction`. While a prompt is pending,
  `POST /v0/session/{id}/submit` and `.../messages` answer 409
  `session-conflict` instead of 202, `submit` with intent `interrupt_now` is
  refused, `gc session nudge --delivery=immediate` exits non-zero and
  `--delivery=wait-idle` queues behind the prompt; the tmux runtime looks
  again under the nudge lock, right before it pastes and right before Enter,
  and refuses when it cannot look. A Claude session on a permission prompt no
  longer reads as idle. Stopping a Claude turn on the tmux runtime (`stop` or
  `interrupt_now`) now also clears the prompt Claude puts back into the input
  box, which can add up to 2 s, and leaves the box alone when a client is
  attached. The exec, k8s, ssh and herdr runtimes do not look for the prompt
  yet. Thanks to Chris Sells (@csells) (#2892, #6832, backported in #8046).
- **Go toolchain 1.26.10.** Go 1.26.10 fixes GO-2026-6809: `crypto/x509`
  now refuses the eight compromised eMudhra intermediate CAs (EM DV/OV/EV TLS
  CA - G3B/G3C and their Sectigo cross-signs) even where the host trust store
  still lists them. The `go.mod` floor, the Bazel `go_sdk` and the
  `contrib/k8s` Go build images move to 1.26.10, and the `gc-mcp-mail` image
  takes certifi 2026.10.19 for the same distrust. Building from source now
  needs Go 1.26.10 or newer (#8165).
- **Go toolchain 1.26.9 and `golang.org/x/net` v0.60.0.** Go 1.26.9 fixes
  the 2026-10-08 standard library advisories GO-2026-6599, 6600, 6603, 6604,
  6605, 6607, 6608, 6609, 6610, 6611, 6612, 6613 and 6617 in `net/http`
  (HTTP/1 and HTTP/2), `html/template`, `crypto/tls`, `net/textproto`,
  `mime/multipart` and `os`. x/net v0.60.0 fixes the HTTP/2 ones among them
  (GO-2026-6603, 6610, 6611, 6612 and 6617) in the `golang.org/x/net/http2`
  package the `gc` binary links. The `go.mod` floor, the Bazel `go_sdk` and
  the `contrib/k8s` Go build images all move to 1.26.9; building from source
  now needs Go 1.26.9 or newer (#7387).
- **OpenTelemetry log modules v0.21.0** fix GO-2026-6615 (the log
  `BatchProcessor` could busy-spin when its export buffer was full) (#7056).
- **The `gc` binary links `apache/thrift` v0.24.0** (CVE-2026-43871), the
  version the container images already forced into the `dolt` and `bd` they
  rebuild (#7510, backported in #7621).
- **`gc-mcp-mail` image: PyJWT 2.14.0, urllib3 2.8.0 and GitPython 3.1.60.**
  Fixes CVE-2026-102268 (CRITICAL) and CVE-2026-102266, -102267, -102271,
  -102272 and -102273 in PyJWT, CVE-2026-97687 and CVE-2026-97689 in urllib3,
  and CVE-2026-87817 and CVE-2026-87819 in GitPython (all HIGH unless noted)
  (#7058).
- **`gc-mcp-mail` image: `fsspec` 2026.6.0.** Fixes CVE-2026-104851 (HIGH,
  arbitrary code execution via a crafted URL) in the transitive `fsspec`
  dependency (#7388).
- **Container images rebuild `gh`, `dolt` and `bd` with `golang.org/x/net`
  v0.60.0** (CVE-2026-78669). The `kubectl` prebuilt in the controller image
  still carries CVE-2026-78669, CVE-2026-78667 and CVE-2026-97031, which no
  kubectl release fixes yet; they are waived for that path only, through
  2026-11-07 (#7579, backported in #7621).
- CodeQL, govulncheck, container-scan, complexity and macOS regression checks
  now also run on pull requests to `hotfix/**` and `release/**` branches
  (#7055, backported in #7494).

### Known Issues

- **On a city using the default bd-owned proxied Dolt, the proxy and its Dolt
  server can keep running after `gc stop`.** Read-only commands on a stopped
  city, such as `gc session list` and `gc bd list`, can also start them again.
  Retiring idle proxied scopes is tracked in #6561.
- **`gc doctor` can skip a proxied store's checks without saying the store
  might be running.** When gc cannot read the proxy's process details (for
  example under `hidepid`, or with a proxy owned by another user), the store
  checks of a stopped city report `not checked: store not running` as passing
  (on a running city they warn that the store's proxy is not running). Planned
  for 1.5.2.
- **The Dolt compactor still flattens a database that several cities write
  to.** The `mol-dog-compactor` order squashes every commit after its
  watermark, whoever wrote it, so the city whose managed Dolt server holds a
  shared database, and every city that reaches it over loopback (including a
  relay or tunnel on a loopback port), flattens the other cities' history
  too. Making compaction safe for shared and cloud-hosted databases is
  tracked in #7896 and is not in 1.5.1. On those cities, keep the shared
  database out of the order with `GC_DOLT_COMPACT_ONLY_DBS`, or disable it
  (`[[orders.overrides]]` with `name = "mol-dog-compactor"` and
  `enabled = false`), and compact the shared database by hand with every
  writer stopped, as "Shared and non-local databases" in
  `docs/troubleshooting/dolt-bloat-recovery.md` describes.
- **The reaper reports `partial` on every run while a subtree is held.** On a
  city with a permanently held subtree, every reaper run (every 30 minutes)
  emits an `order.skipped` event with outcome `partial`. This is expected and
  not a failure. Under `GC_REAPER_DRY_RUN`, the summary reports the prune
  preview as `sessions-pruned:N`, although nothing was pruned. Planned for
  1.5.2.
- **Two cities sharing one rig store can still disturb each other's claims
  when their agent identities overlap.** The controller's pool orphan sweep
  and the core `orphan-sweep` order no longer release a claim this city
  cannot vouch for (#5959, #5955; see Fixed), but two cities that import the
  same agent pack share one identity space: neither sweep can tell a foreign
  claim whose assignee matches a local identity byte for byte from a local
  one (ga-dk24ao). And when one city runs an agent under an import binding
  and the other runs the same agent unbound, each controller's legacy-binding
  canonicalization rewrites the other city's `gc.routed_to` and assignee back
  and forth (#5846). Avoid running agents with the same name in two cities
  that share a rig store.

## [1.5.0] - 2026-10-05

### Upgrading Notes

- **Upgrade Beads (`bd`) to v1.3.1.** v1.5.0 pins and is tested against bd
  v1.3.1 (`deps.env` `BD_VERSION` and the go.mod library), a stable release
  that keeps bd v1.3.0's schema. Install it with `brew upgrade beads` (or
  `brew install beads`), from the
  [v1.3.1 release assets](https://github.com/gastownhall/beads/releases/tag/v1.3.1),
  or with `go install github.com/steveyegge/beads/cmd/bd@v1.3.1`. A city
  that stays on bd v1.3.0 keeps working through the bd CLI, but gc refuses
  that bd for its native store (it is older than the linked library), and the
  proxied `bd backup` and closed-wisp `bd purge` steps of `mol-dog-backup` and
  `reaper` are reported as skipped. Read beads'
  [v1.3.1 upgrade notes](https://github.com/gastownhall/beads/blob/v1.3.1/CHANGELOG.md#131---2026-09-30)
  before upgrading scripts that call bd directly. Do not move a city to a
  newer `bd` until a gc release pins it.
- **`gc storage migrate` is experimental.** The command is new in v1.5.0 and
  still has open correctness issues on split cities (#5987, #6015, #5974,
  #6129, #6242, #6348). Run `gc storage preflight` first, back up every store
  involved, and do not migrate a production city you cannot restore.
- **Run `gc doctor` after upgrading a city whose beads store gc does not
  own.** gc now registers its required bead types (including the new
  `startup-health-episode`) on start for gc-managed and provider-owned stores.
  It never writes to external Dolt servers, complete storage bindings, hosted
  gateways or legacy proxied opt-in scopes: on those, run `gc doctor` and, if
  `custom-types` fails, `gc doctor --fix` (#6495).
- **Unaliased pool and ephemeral sessions now act as their session bead id.**
  `GC_AGENT` and `BEADS_ACTOR` (and the event actor and telemetry `gc.agent`)
  are the session bead id instead of the session name; restart running
  sessions to pick it up. `gc hook --claim` re-stamps a bead still held under
  the old spelling when it adopts it; if that fails it prints the exact
  `bd update <id> --if-assignee <old> --if-status in_progress --assignee <new>`
  command to recover (#5716).
- **Pool rows from a pre-release build keep their old names, and a failed
  pool start can now stall its slot.** Open pool rows created by an RC or main
  build named bare `claude` or `claude-N-pool` keep those names until they
  close, and each can leave at most one orphan runtime, once; new workers use
  `<template>-<beadID>`. When a pool worker fails to start, gc stops its
  runtime before the slot retries; if that stop fails, the slot stalls with a
  `holding pool session <id> open` log line instead of starting another box
  (#6549).
- **The Dolt compactor never flattens a database that has a Dolt remote.**
  Such databases (including bd `refs/dolt/data` and backup-only `file://`
  remotes) get a bare `CALL DOLT_GC()` and their history grows, and a leftover
  `compact-pending-push` marker is held for review instead of pushed. To
  flatten one on purpose, announce a window to every clone, then run
  `GC_DOLT_COMPACT_ALLOW_FEDERATED=1 gc dolt compact --only-db <db>`. On first
  sight the compactor tags each database `gc-compact-base`: at its root if the
  compactor already flattened it or it is marked `.compact-full-history`,
  otherwise at HEAD, keeping its pre-upgrade history. Only commits after the
  tag are squashed. If you roll a database back to before its tag, compaction
  of it fails with instructions until you delete the tag
  (`CALL DOLT_TAG('-d', 'gc-compact-base')`) (#5958).
- **`secrets.env` keys must be shell identifiers.** Any other key (optionally
  after `export `) is rejected as `line N: invalid key`, and an unclosed quote
  skips through its closing line as one block reported by key and line range;
  the rest of the file still applies. Check the supervisor's stderr after
  `gc start` for skipped lines (#5982, #6022).
- **Child processes now see `BD_BIN=` (empty) when no `bd` pin is
  configured,** instead of an inherited ambient value. A relative or
  non-executable ambient `BD_BIN` is ignored with a warning; a `BD_BIN` pinned
  in `workspace.env` still fails closed (#6550).
- **Formula steps and the agent-script `notes:` key now append to work-bead
  notes** (`bd update --append-notes`) instead of replacing them. A retried
  step can append the same text twice (#6412).
- **A retry step's own counter moved to `gc.retry_attempt`.** Inside a ralph
  or review loop, `gc.attempt` names the loop iteration on every bead of the
  iteration body again (the v1.4.2 contract), and `gc.retry_attempt` counts a
  step's retries from 1 in each iteration. Packs that read `gc.attempt` as a
  retry counter should read `gc.retry_attempt`, falling back to `gc.attempt`;
  beads created before the upgrade have no `gc.retry_attempt` (#6548).
- **Main and nightly builds only: the seat-claim and named-seat execution
  backstops are removed.** Named always-on seats again have no controller
  claim or execution backstop, so an agent must claim its work at startup or
  be nudged. The pool-slot backstop stays, without #6287's changes: a slot with
  no `nudge` is drained after the 90s grace instead of nudged first, a slot is
  nudged or drained even while a human is attached, and activity no longer
  re-arms it. The `execution.claim_stalled` event type is gone; leftover
  `seat_claim_*` and `execution_claim_nudge_*` session metadata is inert
  (#6524).
- **New cities import the Gas City pack as `[imports.gc]`.** `gc init`
  (default or `--template gascity`) used to write `[imports.gascity]`; the new
  key matches the binding the pack documents, so the pack's skill now shows as
  `gc.mayor` instead of `gascity.mayor`. Cities with `[imports.gascity]` are
  not rewritten and keep working. Before moving a city past Gas City pack
  0.1.6, whose role prompts run `gc gc claim`, rename the key to `gc`;
  `gc doctor --fix` offers the rename (#6683). Do not add a second `gc` import
  next to the old key: that imports the pack twice (#4508).
- **The `reaper`, `jsonl-export` and dolt `mol-dog-backup` orders now work
  through bd on every city topology.** Each bead scope (the city and every
  rig) is reached with `gc bd`, so bd-owned proxied, gc-managed and mixed
  cities are all maintained; the orders no longer dial Dolt themselves.
  - **Unbound databases are no longer maintained.** Databases on a gc-managed
    Dolt server that no city or rig binds are no longer reaped, exported or
    backed up. Drop orphaned databases, or bind them to a rig.
  - **The JSONL archive switches to `bd export` format** (one issue per line,
    with labels, dependencies and comments), which restores with
    `bd import <file>`. The first run moves each database's old
    `{"rows":[...]}` snapshot files into `<db>/legacy/` with `git mv`; nothing
    is deleted.
  - **Backups use `bd backup`.** `mol-dog-backup` registers
    `<city>/.dolt-backup/<db>` as each scope's `bd backup` destination when it
    has none, then runs `bd backup sync`; the reaper's session-prune backup gate
    reads `bd backup status`. A bd older than v1.3.1 refuses backup on proxied
    scopes: those are reported as skipped (an `order.skipped` event) and their
    session-bead prune waits for a backup it can see.
  - **Closed-wisp purge uses `bd purge`.** It needs a bd whose `bd purge`
    selects the whole wisps plane (`--wisps-plane`), keeps closed wisps a live
    wisp depends on, and purges in bounded batches (`--limit`); a backlog is
    cleared across runs within `GC_REAPER_PURGE_BUDGET_SECS` (default 300s).
    With a bd older than v1.3.1 the purge step is reported as skipped. A run
    that uses up `GC_REAPER_RUN_BUDGET_SECS` (default 780s, below the 900s
    order timeout) stops starting new work, reports a partial outcome, and the
    next run continues.
  - Both orders now run with a 900s timeout.

### Added

- **`order.skipped` event.** An exec order that exits 0 but could not do all
  of its work (an unreachable bead scope, a safety gate that held a step back)
  now says so: the controller records a typed `order.skipped` event, with
  outcome `skipped` or `partial` and the scopes that did not run, next to
  `order.completed`. `gc order run` prints the same declaration.

- **`gc doctor` offers to rebind the Gas City pack import as `gc`.** The new
  `gascity-pack-binding` check warns when a city imports the public Gas City
  pack under another key, and `gc doctor --fix` renames it to `[imports.gc]`
  in place; `packs.lock` is unchanged. The fix refuses and explains when `gc`
  is already bound to a different pack, when the pack is imported twice with
  different settings, or when `pack.toml` or `city.toml` still reference
  `gascity.`-qualified names (#6683).

- **`gc storage preflight` reports everything the infra-class cutover would
  refuse, from outside the window.** `gc storage migrate --from-work` runs its
  refusals with the fleet stopped, so an operator learned that a rig scope
  holds an infrastructure bead this binary carries no importer for only after
  spending the window on it. The new verb runs the same checks — every one of
  them the migration's own function, not a copy — against a LIVE city, while
  copying nothing, creating nothing, taking no migration guard, and publishing
  no event. A live controller is reported by PID rather than refused, because
  it names the window itself rather than something to go and fix.

- **`storage.binding.not_configured` makes "this city has no split" a verdict
  a subscriber can see.** A city that relocates nothing used to leave the boot
  gate having published nothing at all, and nothing reads the same as a gate
  that crashed before deciding or a build too old to have one. The fifth
  `storage.binding.*` type carries the same `StorageBindingOutcomePayload` as
  the other four, so a deploy gated on these events can tell an absent split
  apart from an absent answer.

- **`storage.binding.*` events now carry `proven_beads`, the size of the
  proven-copy manifest a serving verdict rests on.** "Converged" alone did not
  distinguish a city serving its whole infrastructure slice from the binding
  from one whose copy carried nothing, and those are the two situations an
  operator watching a cutover most needs to tell apart. Every path that
  reaches a serving verdict has already read the manifest, so the number costs
  nothing. Every other outcome leaves it zero, and zero there means the copy's
  size is not something the verdict established — not that the copy is empty.

### Changed

- **Closed session beads in a SQLite infra ledger are purged after
  `GC_INFRA_SESSION_PURGE_AGE` (default 72h).** This applies only when a city
  relocates sessions to a SQLite infra ledger and `wisp_ttl` is greater than
  zero; an invalid value logs one warning and falls back to 72h. A named
  session closed for more than 3 days loses its bead and reopens fresh. The
  Dolt reaper keeps `GC_REAPER_SESSION_PURGE_AGE` (default 720h) (#6689).

- **`gc pack registry publish` now refuses an unscoped pack name unless you
  pass `--allow-unscoped-name`.** Registry pack names are scoped as
  `<github-owner>/<pack>`, and the registry has always reserved bare names for
  packs it already holds a claim for — but the CLI submitted one anyway, so the
  refusal arrived only after the request had been created and parked in the
  review queue as an unapprovable pending row. Publish now checks the name
  locally, before any credential or publish traffic, and names the exact
  `[pack].name` edit that fixes it. It also refuses a scope that is not the
  lowercased GitHub owner of the source repository, which the registry rejects
  with no override.

  Upgrading: a publisher of a grandfathered bare name must add
  `--allow-unscoped-name` to keep publishing under it — the registry still
  accepts a bare name it already holds a claim for, and a local preflight
  cannot see the claim table. New packs must set
  `[pack].name = "<github-owner>/<pack>"` in `pack.toml`. `--name` no longer
  stands in for a missing `[pack].name`, and it can no longer rename a pack at
  publish time: the registry byte-compares it with `[pack].name`, so it can
  only restate the name `pack.toml` already declares.

- **`gc bd` now refuses a `--metadata` body it cannot validate before the
  write, on `new` as well as `create` and `update`.** `gc bd` validates
  rig-qualified metadata (`lease_owner`, `routed_to`) ahead of the write so a
  create naming a rig this city does not configure is stopped before it mints a
  stranded bead. That guard admitted `create` and `update` but not `new` — the
  alias `bd` itself registers for `create` — so the same command spelled `gc bd
  new` skipped validation entirely. It now normalizes the alias and applies the
  identical check.

  Upgrading: `gc bd new --metadata @file.json` now exits 1, on every city,
  split or not. The `@file.json` spelling states its object in a file rather
  than in argv, so `gc bd` cannot read the rig qualification before `bd`
  resolves the file and mints from it — the one spelling where a refusal is the
  only fail-closed answer. Pass the JSON inline (`--metadata '{"routed_to":
  "rig/agent"}'`) instead. A malformed inline body is likewise refused by name
  rather than forwarded. No in-repo caller uses the `@file.json` spelling.

- **`gc bd` on a split city now decides ownership by RESIDENCE, so a
  reserved-prefix id the relocated class binding does not hold falls through to
  the work ledger instead of being refused on its prefix.** The binding is the
  authority for its reserved namespaces, not their only lawful holder:
  `config.ValidateRigs` deliberately admits a rig prefix inside a reserved
  namespace (`ReservedPrefixWarnings` only advises) and `gc storage migrate`
  preserved ids in the other direction, so such a rig mints work beads carrying
  ids the binding has never held. Every read and every write addressed at one —
  including the step-completion write a worked bead ends with — died at this one
  door, while the HTTP API and `classRoutedStoreForID` already served the same
  rows. `gc bd create --deps <reserved-id>` and `--parent <reserved-id>` now
  execute against the work ledger on a clean binding miss, where they were
  previously refused; a subject the binding actually holds is still refused with
  the routing diagnostic, and every addressed id is probed, so an unserved
  `dep add <miss> <resident>` is refused in either argv order. A binding that
  cannot ANSWER — unopenable, refusing, or faulting — is still a hard error and
  never read as absence.

  One diagnostic is lost, by design: a truncated `gcg-…` id no longer gets the
  "class stores resolve ids exactly (no substring match)" hint and instead falls
  through to `bd`'s own substring not-found. Distinguishing a typo from a
  shadow-prefixed rig's real bead requires knowing the namespace has one lawful
  minter, which is the premise this change retires (ga-8w5c7).

### Fixed

- **The reaper's stale-issue auto-close works again when an open bead
  depends on a wisp or external bead.** Such a dependency has no
  `depends_on_issue_id`, and that NULL emptied the active-dependency exclusion,
  so no stale issue in the store was ever closed.

- **The Dolt compactor no longer rewrites adopted or shared history.** The
  default-on `mol-dog-compactor` (`gc dolt compact`) flattened any managed
  database over 2000 commits back to its root commit and, if the database had
  a remote, force-pushed the result. History adopted with `gc rig add
  --adopt`, `bd bootstrap` or a `dolt clone` of a team remote was squashed
  beyond recovery, and every other clone of that remote was rewritten with it.
  See the Upgrading Notes above and "History protection" in
  `docs/troubleshooting/dolt-bloat-recovery.md` (#5958, #6554).

- **Native Dolt store metadata writes no longer silently undo concurrent
  updates.** `SetMetadata` and `SetMetadataBatch` read, merged and wrote back
  the whole metadata map outside a transaction, so a concurrent update to other
  keys was lost; separately, route recovery could stamp an unclaimable bare
  route over a fenced graph step. Metadata writes now compare-and-swap on the
  row version and re-merge on conflict. Under sustained contention on one bead
  (3 refused swaps in about 75 ms) they return an error wrapping
  `beads.ErrVersionMismatch` instead of reporting success after overwriting the
  other writer. Route recovery skips fenced beads and sets `gc.routed_to` with a
  key-level compare-and-set. Known residual: two reconciler writes that ignore
  their error after stopping a runtime can now more often leave a hot session
  bead marked awake or draining with no runtime until a later tick repairs it
  (ga-l03ij). The `bd`-subprocess store path is unchanged (#6222, #6221,
  #6233).

- **Claude sessions in untrusted directories start again instead of
  answering the trust dialog "No, exit".** Current Claude Code builds put the
  cursor on "No, exit", and v1.4.2 confirmed it with a bare Enter, killing
  every managed Claude session that started in an untrusted directory. gc now
  sends movement keys, re-reads the screen, and presses Enter only after two
  consecutive frames show the cursor on "Yes, I trust this folder". If it
  cannot get there it leaves the dialog up and warns on stderr rather than
  guessing (#6531, #5796, #6121, #6547).

- **Unaliased pool workers no longer loop on claim and close.** A pre-release
  regression claimed work under one identity and closed it under another, so
  `bd` rejected every close with "assignee mismatch" and the worker retried
  forever. Claim, close and the runtime actor now agree on the session bead
  id. `gc hook --claim` re-stamps a bead held under the old spelling, the bd
  pack's stale-DB dog closes its wisp under the claim identity, and `gc sling`
  recognises a pool's bead-id claims (#5716, #6324, #6597, #6632, #6640).

- **Unaliased pool workers are named `<template>-<beadID>` again.**
  Pre-release builds named the first worker with the bare template name (for
  example `claude`), so a runtime name no longer led to its session bead. The
  fix for the Kubernetes pod leak that caused this change is kept: a failed
  create now stops its runtime before the bead closes (#6549).

- **`Ready` on a remote native Dolt store is fast again.** A pre-release
  regression read each candidate's dependencies in its own transaction, so
  controller ticks on remote stores took minutes. The blocker check is now one
  batched read (#6491, #6497).

- **Retries inside ralph/review loops get the right attempt numbers and a
  full retry budget in every iteration.** Pre-release builds carried a retry's
  own number in `gc.attempt` from iteration 2 on, so reviewer prompts and
  `attempt-{attempt}` artifact paths pointed at the wrong or stale
  `attempt-N` directory. v1.4.2 started a retry reached in a later iteration
  at the iteration number, so it could be out of budget before its first
  retry. `gc.iteration` and `{iteration}` are unchanged, and the new
  `{retry_attempt}` placeholder names a step's own retry. In-flight molecules
  keep working across the upgrade (#6548).

- **Upgraded cities register `startup-health-episode` again, so crash-loop
  protection works.** An upgraded store kept its old type list in bd's
  `custom_types` table, so creating the new bead type failed with `invalid
  issue type: startup-health-episode` and startup-health protection was
  silently off. gc now merges its required types into both the config row and
  the table on start without removing custom types, and `gc doctor --fix`
  preserves types that exist only in the table (#6495, #6557).

- **A nudge no longer closes the shared store on a city that relocates the
  `nudges` class.** The first nudge maintenance pass closed the storage
  routes' shared engine, and every later class read in the controller failed
  with `sqlite store: bead store closed` until restart; a 7.6-hour outage was
  seen (#5979, #5980).

- **Managed Dolt is no longer killed about 15 seconds after the session that
  restarted it closes.** `gc dolt restart` from an agent shell stamped the
  Dolt watchdog with that session's id, so the orphan sweep killed it when the
  session ended. Managed Dolt and the detached supervisor no longer inherit
  session identity, and the sweep skips city infrastructure (#6316, #6546).

- **A single bad line in `secrets.env` no longer drops every credential.** A
  multi-line JSON or PEM paste made the parser reject the whole file, and a
  quoted multi-line script value leaked its inner lines as stray variables.
  Parsing now skips only the bad line or quoted block and names it by line
  number (#5982, #6022, #6043).

- **Formula steps no longer erase notes on the work bead.** Closing,
  committing and reporting steps in the core formulas replaced the work bead's
  notes, losing coordinator, human and orphan-sweep notes; they now append
  (#6412).

- **The stale-issue reaper no longer closes active Slack room groups.**
  Durable external-messaging records looked stale to the reaper and were
  closed, freezing inbound transcripts for live Slack rooms; they are now
  excluded (#6380, #6385).

- **A stale or relative ambient `BD_BIN` no longer takes every `gc bd`
  offline.** A pre-release regression made an ambient `BD_BIN` that was
  relative or not executable a hard error for every `gc bd` and bd-backed
  command; it is now ignored with a warning (#6550).

- **`gc bd show --watch` works on proxied cities.** bd v1.3.0 refuses watch
  mode under the default proxied beads transport, so `gc bd show <id> --watch`
  (also `view` and `--current`) now polls the bead every 2 seconds and redraws
  it when it changes. With the pinned bd v1.3.1, plain `bd show --watch` works
  on proxied cities too (#6681).

- **The tutorials match the `gc` pack binding.** Tutorial 01 and the
  quickstart now show `[imports.gc]`, as `gc init` writes it (#6676).

- **`gc init` works again below a directory that holds a bd workspace.** A
  city, or a `gc rig add` rig that is not a git repo, created anywhere under a
  beads repo or a home with `~/.beads` failed with
  `workspace already initialized as database "ws00"`. gc now pins bd to the
  new scope's own `.beads` before `bd init` (#6701).

- **gc-owned proxied city and rig stores no longer move into bd's host-wide
  shared server.** When the user-level bd config set
  `dolt.shared-server: true`, gc-owned proxied stores were silently moved into
  `~/.beads/shared-server`, which could merge two cities' `hq` databases. gc
  now pins the mode off for every bd it spawns, for agent sessions, and in
  each gc-owned scope's `.beads/config.yaml` (written at init and on every
  `gc start`). A new `gc doctor` check, `proxied-shared-server`, reports and
  fixes scopes that are unpinned or bound to the shared server. Beads a scope
  wrote while bound to the shared server stay there and are not migrated;
  `gc doctor` warns while that database exists (#6697).

- **Retry attempts that pass no longer abort their scope or fail their
  workflow.** A spawned retry or ralph attempt was not recognised as
  retry-managed, and an attempt's `gc.outcome=fail` was read as a terminal
  `on_fail=abort_scope` failure before the retry controller could act, so
  retries on such steps were inert (#6534).

- **Secret session metadata no longer appears in process argv.** The local
  tmux `SetMeta` backend (`tmux set-environment`) and the ssh provider's
  `SetMeta` put the value on the command line, visible in `ps` and
  `/proc/*/cmdline` on shared hosts. Secret values now go through a private
  0600 command file (tmux) or are staged over stdin (ssh); if staging fails,
  the write is refused instead of falling back to argv (#6537).

- **Session-bead cleanup no longer stops a running session.** Closing the
  unassigned session bead of a reconfigured, suspended or orphaned session
  used to stop its runtime first; the bead now stays open until the runtime
  has stopped (#6596).

- **The orphan sweep no longer kills a live worker on one transient read.**
  The process-table sweep terminated any untracked runtime whose single store
  read said closed or not found, and `BdStore.Get` reported not found for
  transient bd or Dolt errors. A kill now needs the store and the tick's
  session snapshot to agree, and only bead-level misses count as not found
  (#6649).

- **A new pool worker that holds a live claim is no longer drained as
  orphaned.** On a fresh city the first pool worker was often drained seconds
  after claiming its first step, because the claim hid its demand from the
  reconciler. The reconciler now reads the session's current claim live before
  an orphaned or idle drain, and cancels an in-flight orphaned drain once the
  claim is visible (#6665, #6666).

- **The controller no longer crashes on a tmux state-cache race.** Evicting a
  stopped session deleted it from the published tmux snapshot in place while
  status readers could still be reading that map, a fatal concurrent map read
  and write that `recover()` cannot catch. Eviction now publishes a copy
  (#6735).

- **A pending create whose command drifted no longer holds its alias
  forever.** When the command a start was prepared with differed from the
  persisted one and a retry could not converge, the row stayed in `creating`
  and retried every tick, so no replacement could be built. It is now rolled
  back (the bead closes as `failed-create`, releasing its claim and alias) and
  recreated on the next tick. The stale-create bound no longer renews on each
  retry, and `gc session reset` rolls back a stuck create that is past its
  start lease with no running runtime; `--json` now reports
  `mode: restart|rollback` (#6744).

- **A codex prompt swallowed during a large paste is submitted again.** A busy
  codex TUI still ingesting a large pasted prompt ate every submit in the
  confirm window, leaving the draft staged and the seat idle while holding its
  claim. gc now re-sends the submit, at most 8 times and only while the live
  composer still shows the staged draft and the pane is idle; it never sends
  into an attached session (#6739).

- **`gc session kill` no longer races the reconciler.** The kill stopped the
  runtime before marking the session asleep, so a controller tick in between
  could treat it as a crash: resetting the conversation instead of resuming
  it, closing the bead, or reaping it as a `dead-runtime` corpse. The kill now
  writes a kill-pending marker first; while it is fresh the reconciler and the
  corpse cleaner leave the row alone, queued nudges stay pending, and
  attach/send return HTTP 409 (#6749).

- **Killed and dormant sessions are no longer closed as `dead-runtime`.** The
  corpse cleaner closed any open row whose tmux pane had died, so a session
  stopped with `gc session kill` (or drained, suspended, quarantined or
  archived) could never be woken again. Only rows that claim a live runtime
  are closed now, and only when the dead pane belongs to the row's current
  incarnation, so a mid-restart row is left alone (#6752).

- **A condition-triggered order whose check passes now dispatches on the tick
  that observes it, instead of queueing behind the per-tick dispatch budget.**
  `orders.max_dispatches_per_tick` (default 4) capped every trigger type and
  advanced a rotation cursor only when it spent a slot, so on a city with ~40
  orders and a tick period longer than every sweep's interval the cooldown
  sweeps were due at every tick and spent the whole budget before the rotation
  reached anything else — each order got a turn roughly every ten ticks. A
  condition order is a wake demand rather than a request for a turn: its check
  reports that work is pending right now, and it is true only for as long as
  that work waits. On maintainer-city the merge-queue order went 11 h without a
  dispatch while merge beads sat ready, with no gate error, no suppression
  event and nothing in the journal to show for it. Due condition orders now
  fire outside the budget (still single-flighted by the open-tracking and
  open-work gates, and still bounded by their own check), the budget and its
  rotation are unchanged for cooldown, cron and event orders, and a tick that
  spends its budget logs one line naming the orders it did not reach.

- **A closed binding row now supersedes its retained frozen twin in the
  one-live-workflow-per-source-bead guard, so a converged city stops refusing a
  sling whose only live root is gone.** A storage migration copies rows into the
  class binding with ids preserved and deletes nothing, so a workflow root
  relocated into the binding and later closed there still exists as an OPEN copy
  in the retained work ledger. The guard unioned every leg's live roots, reported
  that copy as live, named it in `blocking_workflow_ids`, and refused. The
  collector now lets the binding's row win on a shared root id — live or closed —
  asking the binding directly about the ids the work legs reported, with a
  bounded per-id probe rather than a full closed scan. Only a row that is really
  the same root supersedes: ids are unique within a store and store-prefixed ids
  collide across stores, so the binding's row must be a workflow root, for the
  same source bead, naming the same source store whenever both sides name one. A
  probe that faults refuses the sling: a binding fault is an error, never
  absence. A binding row that predates the `gc.source_store_ref` stamp
  supersedes its twin only once it is closed, because a live one is invisible to
  the guard's own scan and dropping its twin would leave the sling unguarded. A
  city that relocates nothing has no binding leg, runs no probe, and enumerates
  exactly what it did before.

- **The one-live-workflow-per-source-bead guard reads the graph binding, so a
  split city stops admitting a second live workflow.** A workflow root is graph
  class, so on a city that relocates the graph class every live root is in the
  binding — and neither sling door enumerated it. The API walked the city store
  plus each rig store; the CLI walked the city and rig *directories*, which a
  binding is not. Both then answered "no conflict" out of stores that
  structurally could not hold the answer, and a second launch was admitted for a
  source bead that already had one (the batch path instead rolled its launch
  back, because the same blindness hid the root it had just created). Both
  enumerators now lead with the relocated binding, under the same
  `graph:<city>` store ref the workflow snapshot scan already mints and parses,
  and the CLI gets it from the one class-binding front door rather than a second
  enumerator. A scan fault on that leg refuses the sling instead of degrading to
  the tolerated non-source-store warning: a binding fault is an error, never
  absence. A city that relocates nothing enumerates exactly what it did before,
  and one root reached through two legs is named once.

- **The work-record close gate asks the repository the bead's OWNER points at,
  not the store it was read through.** A rig's work step that a relocated class
  binding holds has its commits on the rig's checkout, and both close doors
  asked the city's instead — the CLI class door hands its gate the city path,
  and the HTTP door matched the store that answered against the configured rigs,
  which a binding is not. With `GC_WORK_RECORD_ENFORCE` on, a compliant
  `gc.work_outcome=shipped` close of such a bead was refused with "commit is not
  reachable" against a repository that was never the bead's. Both doors now
  resolve the repository through one rule (`workrecord.RepoDirFor`): the bead's
  own `gc.work_dir`, else the scope `gc.root_store_ref` records — a rig owner to
  that rig's checkout, a city or binding owner to the city's. An owner no
  checkout is configured for is "unknown" rather than the city, and the
  reachability clause degrades to a warning there on both doors instead of
  refusing a close neither can judge; a bead with no outcome at all is still
  refused. A bead that records no owner keeps the answer its door already gave,
  so single-store cities are unchanged.

- **The infra-class cutover now carries dependency-edge payloads.** Every
  within-infra edge the copy re-added went in through a writer that clears the
  pair's metadata sidecar, so the binding received those edges with their
  endpoints and type intact and their payloads gone. In production the
  payload-carrying edges are the `waits_for` fanout gates between formula step
  beads, whose payload records the gate kind; an absent payload reads as the
  default, `all-children`, so a gate the formula asked to release on the first
  child waited for every one of them instead. The copy and the recovery path
  now share one edge writer, a destination that cannot carry a payload is
  refused rather than written to without it, and the equality witness compares
  the payload rather than only the edge.

  **Upgrading:** this does not repair a city that already cut over. Its binding
  still holds the payloadless edges, and no command yet detects or repairs
  them. See "If this city cut over before edge payloads were carried" in
  `docs/runbooks/split-storage-classes.md` for what is affected, what is not
  lost, and the destructive re-converge procedure.
- **`gc workflow delete-source` and `gc workflow reopen-source` write the copy
  of the source bead the residency contract owns, not the one the selector
  named.** An explicit `--rig` / `--store-ref` pins the store the sweep works
  in, and both commands were writing the source bead's metadata through that
  same store. On a converged city — infrastructure classes relocated into the
  class binding with ids preserved, the pre-migration copies retained and
  frozen at cutover — an operator naming the city cleared `workflow_id` on the
  frozen twin while the binding's live row went on pointing at the workflow
  that had just been swept. The next resolve answers from the binding, still
  sees a workflow, and refuses the re-sling as already-running against a tree
  that no longer exists; `reopen-source` had the same defect one verb over,
  reopening the twin and leaving the row the city actually reads closed and
  still bound. Both now resolve the owning copy through the by-id residency
  walk (binding-first, a binding fault is an error and never absence), then
  clear any other resident copy's stale `workflow_id` best-effort so the two
  cannot disagree. A city that relocates nothing, and any `--rig` run, writes
  exactly the store it wrote before.

- **A control bead served by a relocated class binding is routed to the
  dispatcher its own `gc.root_store_ref` names.** On a split city every rig's
  control beads live in one class binding. The reconciler dropped rig-rooted
  rows from control-dispatcher demand entirely, because a binding's ref reads
  as city scope and the candidate filter required a rig match; and it
  suppressed city-rooted rows from that same demand, because the route repair
  read the binding's ref (`class:gmnos`) as a rig name, found no dispatcher
  for that pseudo-scope, and logged `no configured control-dispatcher for its
  store scope` once per tick. The binding is now collected for every row it
  serves, and the repair keys the dispatcher on the row's root scope, so rig
  rows keep (or are repaired toward) their rig dispatcher and city rows their
  city dispatcher. The diagnostic names the binding and the owning scope.
  Supersedes #5548 and #5588; fixes #5547 and #5587.

- **Mail archive and delete now expand whitespace-joined message IDs.** Each
  positional argument is split into individual IDs before single-versus-batch
  dispatch, so shell variables containing multiple IDs no longer look like one
  already-handled message.
- **graphv2 retry re-attempts for rig-scoped `lifecycle=one_shot` steps now
  keep their rig qualifier and drop stale session pinning.** A retry
  control that is nested/runtime-minted (as opposed to one decorated at
  compile time by graphroute) never gets `gc.execution_routed_to` stamped,
  only `gc.execution_rig_context` backfilled. `spawnNextAttempt`'s
  `qualifyAttemptTargetWithSourceRoute` derived a rig prefix only from
  `gc.execution_routed_to`, so a re-attempt for a step whose
  `gc.run_target` was a bare rig-template agent name lost its rig
  qualifier — `gc.routed_to` landed unscoped and no pool ever claimed the
  re-attempt. Separately, `applyAttemptStepRoute`'s metadata-only pool
  branch never cleared `gc.session_affinity`/`gc.continuation_group` the
  way `graphroute.ApplyGraphRouteBinding`'s pool-branch affinity clear
  does, so a re-attempt for a one_shot lifecycle agent stayed pinned to
  session affinity for a runtime that had already exited after its
  bounded invocation. Both are fixed: the target qualifier now falls back
  to the step's own execution rig context, and metadata-only pool
  attempts for one_shot agents now clear the stale continuation/affinity
  keys, mirroring `graphroute.ApplyGraphRouteBinding`'s pool branch.

- **A `lifecycle=one_shot` pool session that exits into a freeable sleep
  reason no longer blocks its own runtime name forever.** The session's
  bounded-work exit lands its bead in `state=asleep` via the generic heal
  path, same as any other dead session, but `reusablePoolSessionInfo`
  excluded every asleep session from reuse on the assumption that "the
  reconciler closes orphaned asleep beads" — no such closing exists. The
  bead stayed open holding the identity's `session_name`, and the next
  tick's fresh create failed closed on that same name ("pool session name
  unavailable ... session name already exists") until an operator ran
  `gc session close` by hand. The asleep exclusion is now scoped: a
  `one_shot` session whose sleep reason is already in the freeable
  allow-list (idle, idle-timeout, city-stop, failed-create, runtime-missing,
  provider-terminal-error, max-session-age) is reused through the ordinary
  wake path instead. A `one_shot` exit that still holds an open or
  in-progress assigned work bead under any of its identities is not treated
  as a clean exit — it falls through to fresh-identity creation rather than
  being reused, so the unfinished step is claimed properly instead of being
  pinned `in_progress` on a dead name. Persistent (non-`one_shot`) pools
  are unaffected — a genuine crash still gets a fresh identity.

- **`model` and `effort` pins are no longer silently discarded on launch.**
  Provider model ids were modelled as a closed enum, so any id the builtin
  catalog had not caught up to produced no flag args and the launch path
  emitted no `--model` at all — leaving the agent on whatever the CLI
  defaulted to, with no error. Named-session resolution meanwhile hard-errored
  on the same value, so the two paths disagreed and the launch path failed
  open. `gasburger.refinery` and `gasburger.gorkcats` ran unpinned this way for
  months (ga-fyh); Claude hit the same hole in ra-jbbv0.

  `model` and `effort` are now **open** options across the catalog: the
  declared choices remain the curated suggestion list, and any other value is
  honored by rendering the option's flag template. An unreleased id or a newer
  effort tier reaches the provider CLI to accept or reject, instead of being
  dropped. Specifically:

  - grok gained `grok-4.6` and `grok-4.7` as curated ids.
  - `effort = "max"` on codex and `effort = "xhigh"` / `"max"` on antigravity
    are honored; those enums previously stopped short, so a tier blessed by
    claude's own defaults was not portable.
  - cursor gained a model option; it had none, so every cursor model pin was
    dropped as an unknown key.
  - Effort tiers now come from one canonical vocabulary shared by every
    provider rather than a hand-copied per-provider list.

  A pin that still cannot be honored — an unrecognized value for a genuinely
  closed option such as `permission_mode`, or an option the provider has no
  concept of (13 of 20 providers have no effort flag) — prints a loud startup
  warning naming the agent, the rejected value, and the valid set.

- **`gc import add` of a local in-git pack now locks to HEAD, not the repo's
  latest tag.** Per `gc import add --help`, a local path inside a git
  worktree is documented to be "locked to the current commit," but the
  default version resolution (absent an explicit `--version`) preferred the
  repo's latest semver tag whenever one existed. A pack added to the
  worktree after the last tag was cut resolved to a checkout whose tree
  predates the pack, failing with a misleading "missing pack.toml" error
  even though the pack exists at HEAD. A local-worktree-promoted source now
  always locks to `sha:<HEAD commit>`, matching the documented behavior;
  registry/remote sources are unaffected. Fixes #3659.

- **`gc doctor`'s `order-firing-current` check no longer hard-fails
  `gc doctor` (exit code, `BlockingFailed`) when its own order-history
  lookup times out.** The check races a Dolt-backed order-history query
  against a 15s budget; on timeout it returned `StatusError` with no
  `Severity` set, silently defaulting to `SeverityBlocking` (the zero
  value of `CheckSeverity`) — turning a slow-but-healthy city's doctor run
  red even when scheduled orders were firing normally, since a timed-out
  lookup proves nothing about actual order staleness. The timeout branch
  now explicitly sets `Severity: SeverityAdvisory` and `TimedOut: true`,
  matching how `Doctor.boundedRun`'s own per-check timeout is already
  reported, so callers (including `--json` output) can distinguish
  "confirmed stale" from "the query didn't finish in time." (#4895)

- **Wisp GC now reaps rootless leaf plain-task wisps.** The orphan reaper
  (`reapOrphanedClosedWisps`) previously skipped any closed wisp-tier row
  with no `gc.root_bead_id` pointer outright, and the root-rooted closure
  purge never enumerated it either (it matches none of the root selectors:
  not a molecule, not `gc.kind=wisp`, not a graph.v2 workflow). A closed
  plain-task wisp that never had an owning root therefore accumulated
  uncollected in the wisp tier indefinitely. Such a row now reaps on its
  own closed status when it is a leaf — no parent and no children — since
  it then has no root to check for collectibility and the single-bead
  delete strands nothing. Leaf-ness is tested over both ownership links a
  bead can carry — the `parent_id` column and a `parent-child` dep row —
  since some step beads are joined to their parent by the dep row alone.
  A rootless row that owns a subtree, is itself a subtree member, or is
  not a plain task, remains out of scope, preserving the original safety
  boundary. The leaf-ness probes are bounded per sweep (including in the
  dry-run default, where they are the only backend cost) so the scan never
  does unbounded reads per tick. Fixes #3780.

- **The legacy workspace-identity deprecation warning now caveats that
  following it can silently break packs pinned to an older revision.**
  `city.toml`'s `workspace.name`/`workspace.prefix` deprecation hint told
  operators to move those fields to `.gc/site.toml`, but any installed pack
  still pinned to a revision that reads `workspace.name` directly (rather
  than the newer site-binding-aware resolution) would silently lose its
  identity/routing once the field was removed — reported after one
  deployment lost inbound Discord messages for ~2 days with zero alarms
  before anyone checked delivery receipts. The warning now says so
  explicitly, naming `gc doctor --fix` (which performs the removal) so
  operators check pack compatibility before running it. (#3887)

- **The dashboard's bead dependency graph preserves relation type on inverse
  ("Blocks") edges instead of collapsing every downstream relation to a
  plain, untyped blocker.** `buildBeadGraph`'s inverse-edge pass previously
  stored only the raw dependent bead, discarding the `dependencies[].type`
  (or `needs`) that produced the forward edge; the `BeadDependencies` detail
  view then rendered every downstream relation — `tracks`, `parent-child`,
  or a genuine `blocks` need alike — under the same unlabeled "Blocks"
  heading. A `tracks` relation (e.g. a workflow root tracking a finalizer)
  could therefore read as a second hard dependency. The inverse edge now
  carries the same `kind` as its forward counterpart, and the detail view
  labels it the same way the "Needs" section already labels non-`needs`
  forward edges. (gascity#4365)

- **A named (on-demand) session no longer replays a trigger stamp for a work
  bead that has since been parked.** The pool session path already clears
  `gc.trigger_bead_id` when there is no ready work to route
  (`bindPoolSessionTriggerBead`), but the named path only ever read and
  replayed whatever was already stamped, with no equivalent check. A
  singleton tier re-materializing after its dispatched bead was parked kept
  re-aiming every new seat at the same stale target — one reported case
  produced 16 seats on a single parked bead over ~19 hours, each re-deriving
  the same dead-end analysis. The named path now checks the stamped target's
  live state before resolving its template and clears the stamp (and its
  dependent `gc.brain_parent_sid`) when the target is no longer workable,
  mirroring the pool path's clear semantics. "No longer workable" means
  closed, absent, or dependency-blocked; the blocked case is read off bd's
  `is_blocked` ready-work projection, because every production store folds
  bd's raw `blocked` status into `open`. A target in a store that does not
  publish that projection is left stamped rather than risk a wrong clear, as
  are cross-store targets this reconciler tick cannot reach. (gascity#4373)

- **The work-record close gate now resolves `gc.work_branch` against its
  remote-tracking ref, not the local branch alone.** `gitCommitReachableOnBranch`
  passed the bare branch name (e.g. `main`) straight to
  `git merge-base --is-ancestor`; gitrevisions precedence resolves a bare name
  to the local `refs/heads/<branch>` ahead of any remote-tracking ref. In a
  refinery/polecat topology, merges land via a push from a *different*
  worktree — advancing `refs/remotes/origin/<branch>` but never the local ref
  checked out elsewhere — so a genuinely-landed commit read as unreachable
  until something happened to fast-forward the local branch, which in that
  topology may be never. The gate now checks `refs/remotes/origin/<branch>`
  first when it resolves, and still falls back to the bare branch name — so a
  commit is reachable if it is on either ref. Purely local repos with no
  `origin` remote are unaffected, and a commit that has been committed locally
  but not yet pushed continues to satisfy the gate as it did before.
  (gascity#5037)

- **The dolt pack's `run_bounded` python3 fallback now sends SIGTERM before
  SIGKILL, matching its documented contract.** The fallback (used when
  neither `timeout` nor `gtimeout` is on `PATH`, the default on stock macOS)
  previously called `subprocess.run(..., timeout=...)`, which kills the
  child with SIGKILL immediately on expiry — giving it no chance to run its
  own signal handler, unlike the `timeout --kill-after=2` path it's meant to
  match. `mol-dog-backup.sh` wraps `dolt backup sync` in this helper, and
  `dolt` publishes a backup archive under its final name before writing the
  manifest that references it; a SIGKILL mid-sync left the archive
  permanently unreferenced (`dolt backup` has no prune verb). The fallback
  now uses `Popen` + `terminate()` + a 2s grace `wait()` + `kill()`,
  streaming output instead of buffering it. (gascity#4823)

- **`GET /runs/{id}/steps` returns steps in topological (pipeline) order, not
  arbitrary fold order.** No level of the read chain — the handler, the
  member-bead projection, or the run projection fold — applied any sort, so
  the Runs dashboard's Formula Graph rendered a run's steps in whatever order
  the projection happened to yield, unreadable as a pipeline. Steps are now
  topologically sorted on each member's real dependency edges (`Dependencies`
  and `Needs`), with a deterministic bead-ID tiebreak for independent steps
  and steps carrying no dependency data. (gascity#4699)

- **`check-core-boundary.sh` no longer false-positives on an in-tree Go
  build cache.** The `org_` boundary scan walked the whole working tree
  (`grep -r --exclude-dir=vendor --exclude-dir=testdata`), so any untracked
  in-tree Go module cache tripped false violations on third-party module
  sources — the common case is GitLab CI's canonical
  `$CI_PROJECT_DIR/.cache/go-mod` layout. The scan now runs over
  `git ls-files` instead, so an untracked cache or build-artifact directory
  is invisible to it regardless of name, while vendor/testdata (tracked or
  not) stay excluded as before. (gascity#4479)

- **`gc status` no longer pays a full event-log scan for a cosmetic field.**
  `storehealth.LastMaintenance` now prefers the `TailProvider` backward-scan
  fast path over an unbounded forward `List` when the provider supports it,
  and a new `Filter.MaxScanBytes` bounds that backward scan so a rare or
  never-emitted event type (the common case: a city that has never run store
  maintenance) can no longer force a full-file walk just to populate the
  `Last GC:` status line. Previously this cost two full scans of
  `events.jsonl` on every `gc status` call, dominating latency on large event
  logs and surfacing as a spurious "runtime status probe timed out" warning.

  Operator note: `Last GC:` may now be absent on a busy city even though
  maintenance has run. The tail scan looks back a bounded 8 MiB, and it reads
  only the active `events.jsonl` — never the rotated `.gz` archives — so a
  maintenance event that has aged out of the window, or out of the active file
  entirely, is reported as absent rather than stale. The field is display-only
  and nothing gates on it. `gc maintenance status` is the fallback, with one
  caveat: it reads the supervisor's in-memory run history, so it requires a
  running supervisor and resets when the supervisor restarts. It is a live
  view, not an equivalent durable source; for durable history, query the event
  log for `store.maintenance.*` directly. (gascity#4418)

- **`gc formula cook --attach`'s help text no longer claims a parent-child
  relationship it never creates.** `--attach=<bead-id>` has only ever added
  a `blocks` dependency from the attached bead to the sub-DAG root
  (`ensureFormulaCookAttachDep` / `molecule.Attach` both call
  `store.DepAdd(..., "blocks")`, never setting `ParentID`), but the long
  help described it as creating the sub-DAG "as children of the given
  bead." Since convoy auto-close watches parent-child children, not
  `blocks` dependents, a user following the old description would wrongly
  expect an attached sub-DAG's completion to trigger the attached convoy's
  auto-close — it never does. Help text now describes the actual `blocks`
  -only relationship and says so explicitly (gastownhall/gascity#2392).

- **`gc stop --help` and `gc stop --json` now state what actually happens to
  a supervisor-managed city's registration.** `gc stop` has always
  unregistered a supervisor-managed city as part of stopping it, but neither
  the CLI help nor the `--json` output said so — a user reading "Stop all
  agent sessions in the city" reasonably expected `gc start` to find the
  city again later. Help text now documents the unregister behavior and
  points at `gc register`/`gc unregister` for the split operations; the
  `--json` envelope gained an `unregistered` field reporting whether this
  stop also removed the supervisor registration (gastownhall/gascity#4366).

- **`gc bd` no longer lets bd's own error message steer operators into a
  Dolt-server conflict.** When the managed Dolt server is unreachable, bd
  (with `dolt.auto-start: false`, which gc always sets) tells the operator
  to run `bd dolt start` — but that starts a second, unmanaged Dolt server
  that fights gc's own managed server for the same data directory. `gc bd`
  now detects that suggestion in bd's stderr and appends a corrective hint
  pointing at the actual remedy (`gc start` / `gc dolt restart`) alongside
  bd's original output, without altering bd's own exit code. The hint fires
  only for gc-managed Dolt endpoints, whose lifecycle gc owns; externally
  bound or explicitly configured endpoints keep bd's own output unchanged
  (gastownhall/gascity#1374).

- **`gc init` provider readiness now finds Nix-installed CLIs.** Provider
  readiness probes (`gc init --default-provider gemini` and friends) search a
  deterministic, user-aware set of install directories rather than the
  ambient `$PATH`, so a CLI installed via Nix (`~/.nix-profile/bin` for
  classic `nix-env`, `~/.local/state/nix/profiles/profile/bin` for the newer
  `nix profile install`) was reported as "not installed" even when it was on
  the shell's `PATH`. Both locations are now included, matching the existing
  npm/pnpm/yarn/cargo/nvm handling in `internal/searchpath`. Fixes #3962.

- **ACP activity is now available across process boundaries.** ACP
  `session/update` timestamps are published through an atomic, coalesced
  sidecar, allowing a process other than the session owner to report
  `last_active`. Sidecar I/O runs off the JSON-RPC dispatch loop, and transient
  publication failures are reported and retried. ACP now declares the matching
  activity capability, enabling timed idle policies and the existing opt-in
  `[session] progress_stall_timeout` policy. The declaration also engages two
  paths that are on by default for ACP: a configured named ACP session whose
  config has drifted is no longer deferred as `activity_unknown`, so a
  config-drift tick can now reset it once its last observed activity is older
  than the two-minute named-session activity threshold; and nudge delivery now
  applies the configured quiescence window to ACP instead of taking the
  deliver-without-an-activity-signal fast path. Activity age records only the last
  observed protocol update; it does not by itself diagnose why updates stopped
  or prove that a session is dead. `progress_stall_timeout` remains disabled by
  default.

## [1.4.2] - 2026-09-18

### Fixed

- Restore the 1.4 release line's compatibility with Beads 1.3.0: initialize
  fresh managed workspace version witnesses, align native library and CLI
  pins, and decode decimal-string revision tokens without losing precision.
- Allow graph containers to close without depending on their own finalizer,
  and explicitly close skipped scope members while preserving cleanup.

### Upgrading Notes

- Coordinate clients sharing a Beads 1.2.2 database before running
  `bd migrate schema`. The verified migration moves schema 53 to 66;
  older clients cannot read the migrated schema.
- Workflow dependency fixes apply to newly instantiated graphs and do not
  rewrite already-persisted workflow dependencies.

## [1.4.1] - 2026-08-15

### Changed

- **beads pinned to v1.2.2 everywhere** (go.mod library, `deps.env`
  `BD_VERSION`, CI matrix, SHA-verified archive installer). beads v1.2.2 is
  the recovery re-release of the tested 1.1 line that superseded the
  accidental, untested v1.2.0/v1.2.1. With the library and the Homebrew
  `beads` formula both at 1.2.2, the native store preflight's version-match
  check passes again for `brew install gascity` users, re-activating the
  in-process NativeDoltStore (it had silently fallen back to the per-call
  `bd` CLI store since bd 1.1.2 replaced 1.1.0 as the released version).
  The module bump is code-identical to the previously pinned 1.1 line
  (v1.2.2 is the v1.1.2 tree; no transitive dependency changes).

## [1.4.0] - 2026-07-24

### Upgrading Notes

- **Configure one store-scoped `control-dispatcher` for every graph-owning
  scope.** Formula control beads now route to the dispatcher whose `Dir`
  matches the city or rig store that owns the graph. A rig-owned graph with no
  matching dispatcher fails before instantiation instead of falling back to a
  dispatcher that cannot read its work.
- **Run `gc doctor --fix` after upgrading an existing city.** The current
  doctor converges pack imports, provider catalogs, project identity, retired
  hold labels, and managed beads/Dolt metadata before the orchestrator starts.
- **Upgrading over an older install at a different path may need a manual
  reseed.** If a machine already ran an older `gc` (for example a Homebrew
  binary now replaced by a source build at a new path), `gc start` can keep the
  stale supervisor running and can fail closed on a present-but-invalid
  bundled-pack cache — only an *absent* cache self-heals. Run `gc import
  install` to repopulate the cache, then let `gc start` auto-restart the
  supervisor (or on Linux `systemctl --user restart gascity-supervisor`).
- **An unrelated stale registered city can block `gc start`; fix or unregister
  that city — not the one you are starting.** A pre-1.3 city still registered
  with un-migrated provider config (for example `workspace.provider = "claude"`
  with no `[providers.claude]` block) can fail the registry scan and abort
  startup, with a misleading hint to `gc init` the healthy city you were
  actually starting. Run `gc doctor --fix` inside the offending stale city, or
  `gc unregister <stale-city>` to drop it.
- **macOS: a supervisor left running from a prior version may need a manual
  restart.** macOS cannot resolve a direct (non-launchd) supervisor's
  executable for binary-drift detection, so the automatic post-upgrade restart
  may not complete. Run `gc supervisor stop --wait`, then `gc start`.

### Added

- **A run-centered dashboard and API.** Run detail now combines the formula
  stage ladder, structured transcripts, token rate, and estimated burn rate.
  Session and run reads use typed, paginated API surfaces backed by warm
  projections instead of ad hoc wire shapes.
- **Durable usage and lifecycle observability.** Model, compute, and lifecycle
  facts feed local usage history and OpenTelemetry metrics. End-of-interval
  transcript sweeps keep live pool sessions' token and cost rates current even
  when agents self-drive after their initial claim.
- **Privacy-scoped command-usage metrics in release artifacts.** Before the
  first eligible interactive command is recorded, `gc` shows the complete
  disclosure. Events contain only a canonical command ID, the `gc` release,
  operating system, and an anonymous installation ID—never arguments, paths,
  file contents, or environment values. `gc metrics status`, `example`, `on`,
  and `off` expose the local controls; `DO_NOT_TRACK=1` and
  `GC_DISABLE_USAGE_METRICS=1` provide environment-level opt-outs.
- **Broader runtime composition.** Provider routing, ACP/automatic runtime
  selection, Herdr-backed sessions, and Kubernetes/subprocess/tmux execution
  share the same session lifecycle and worker boundary.
- **Production workflow controls.** Formulas v2 gained stronger retry,
  fan-out, drain, scope, artifact, and finalization behavior, plus better live
  status and event evidence for operators.
- **An experimental OpenClaw bridge proof of concept.** The private package
  under `contrib/openclaw-bridge` explores iMessage and Telegram connectors; it
  is not a supported provider pack or a shipped connector artifact.

### Changed

- **Session lifecycle operations converge through the worker boundary.** Pool
  demand, wake, resume, drain, close, and orphan recovery now reason from
  persisted session/work identity rather than provider-specific shortcuts.
- **Beads remains the persistence boundary while storage becomes more
  resilient.** Native and CLI-backed stores share transactional lifecycle
  semantics, bounded cached reads, store-aware routing, and explicit degraded
  results across city and rig scopes.
- **CI and local verification are sharded and event-driven.** The release gate
  includes fast units, process tests, integration packages, tutorials, real
  inference acceptance, and macOS regressions without one monolithic test
  process.

### Fixed

- **Pool sessions no longer lose or strand work while draining, restarting, or
  reusing capacity.** Claim ownership, wake budgets, slot selection, and
  confirmed-dead cleanup are now fenced against stale or partial observations.
- **Formula control routing retries transient configuration reads.** Attempt
  spawn and fan-out no longer quarantine an in-flight run because of a
  momentary config/include read failure; a successfully loaded configuration
  that lacks the required scoped dispatcher still fails closed.
- **Managed beads and Dolt paths fail more honestly.** Provider health,
  endpoint ownership, lock release, compaction, reindexing, stale data-dir
  cleanup, and partial-store reads now preserve errors instead of silently
  reporting complete state.
- **Events, nudges, waits, and session output remain bounded under load.** The
  CLI drains paginated event windows, request paths avoid unbounded scans, tmux
  sessions keep their shared server, and structured transcripts preserve tool
  and error frames.
- **Live run cost fields populate for long-lived pool sessions.**
  End-of-interval model-usage sweeps account for each transcript window once,
  restoring `tokens/min` and `burn/hr` in run detail (PR #4436).
- **Customer Zero dashboard and claim regressions are closed.** Cross-city
  attention reads now cancel stale requests and recover after startup; Health
  reports per-metric availability with cross-platform sampling instead of
  false zero/NaN values; and hook claims no longer fuzzy-update a vanished
  session record (#4354, #4356, #4361).
- **Release-candidate gates are portable and reproducible.** Bash 3 scripts,
  deep metrics fixtures, reusable pool slots, Tier C pack compatibility, and
  container-tool vulnerability checks now exercise the same bounded behavior
  expected from the shipped artifacts.

## [1.3.0] - 2026-06-18

### Upgrading Notes

- **Run `gc doctor --fix` once per existing city after upgrading.** The 1.3
  doctor owns the breaking migrations for explicit provider catalogs and
  explicit pack imports/locks. The relevant checks are `provider-catalog`,
  `builtin-pack-imports`, and `packv2-import-state`.
- **Provider references must be declared in `[providers]`.** Cities that set
  `workspace.provider` or agent-level `provider` values now need matching
  `[providers.<name>]` entries. `gc doctor --fix` appends missing built-in
  aliases such as `[providers.claude] base = "builtin:claude"`; custom
  providers still require hand-authored provider tables.
- **Built-in and gastown pack composition changed.** Gas City no longer
  relies on implicit built-ins or per-city `.gc/system/packs` materialization.
  Existing `workspace.includes = [".gc/system/packs/..."]`, legacy public
  `gastown`/`maintenance` import sources, superseded bundled pins, and stale
  locks are migrated to explicit pinned imports in `pack.toml` plus
  `packs.lock`.
- **No control-dispatcher named session is generated.** The control dispatcher
  serves entirely via demand-scaling of the core pack's `core.control-dispatcher`
  agent template (controller work routed through `gc.routed_to =
  "core.control-dispatcher"`), so the on-demand `[[named_session]]` alias older
  builds wrote is redundant. `gc init` no longer creates it, and `gc doctor
  --fix` (during a pack-layout migration) drops the stale alias from upgraded
  cities so its "backing template not found … disabled" warning stops firing.
- **Generated configs no longer pin `formula_v2`.** Formula v2 is on by
  default, so `gc init` omits the `[daemon] formula_v2` line instead of writing
  the default value. An explicit `formula_v2 = false` (or the deprecated
  `graph_workflows = false` alias) is still honored and preserved on round-trip.
- **`gc session logs --tail N` no longer renders blank.** Every transcript
  entry that occupies a tail window now prints at least one line — a non-error
  `tool_result` shows `tool_result: ok`, and any otherwise non-rendering entry
  (empty text, thinking, or an unrecognized block) shows `(no displayable
  content)` — so a tail landing on such entries can no longer produce empty
  output.
- **The built-in Claude provider no longer declares a fresh-start
  `session_id_flag`.** Claude remains resume-capable, but Gas City now records
  the provider-created session key after startup instead of passing a
  preselected fresh-session ID.
- **The `gastown` pack is now consumed from
  `github.com/gastownhall/gascity-packs`.** The old checked-in
  `examples/gastown/packs/gastown` tree is gone. Move local customizations
  into an explicitly imported pack instead of editing `.gc/system/packs` or
  the retired vendored example path.
- **Fallback agents were removed.** Packs that previously depended on a
  fallback dog/worker must ship their own worker pool and formulas. Cross-pack
  agent name collisions are now hard errors.
- **Public imports are intentionally small.** Authored `[imports.<binding>]`
  tables expose `source` and optional `version`; older `export`,
  `transitive`, and `shadow` keys remain compatibility-only loader behavior,
  not public schema.
- **Formula v2 targeted executions use `convoy_id`, not `bead_id`.**
  Graph/formula v2 templates no longer receive `{{bead_id}}`; update them to
  use the reserved `{{convoy_id}}` variable for the input convoy. Formula v2
  rejects authored inputs named `convoy_id` or `bead_id`, and `{{issue}}`
  remains only a temporary compatibility alias that should be migrated too.

### Changed

- **Version pins on builtin packs are honored: the binary only pre-seeds
  its embedded content at each pack's canonical pin.** Previously the
  bundled synthetic cache served the running binary's embedded bytes for
  ANY commit pinned on a bundled source — editing the pin changed nothing.
  Now only the canonical pin (the one `gc init` writes) resolves from the
  embedded copy; a bundled source pinned at any other commit behaves
  exactly like a regular remote import: `gc import install` fetches that
  exact commit from git, validation uses the git checkout, and the cache
  slot uses the plain remote key. Cities on canonical pins keep working
  fully offline, including across binary upgrades that keep the pin
  constants; releases that bump a canonical pin migrate existing cities
  via `gc doctor --fix` (superseded canonical pins are rewritten to the
  current one).

- **Builtin packs are no longer materialized into cities; they compose via
  pinned imports resolved from the user-global pack cache.** The per-city
  `.gc/system/packs` tree is retired (and pruned on sight): `gc init` now
  writes pinned `[imports.core]`/`[imports.bd]` entries into pack.toml plus
  a matching packs.lock, and the gc binary self-heals the GC_HOME cache
  (`$GC_HOME/cache/repos`) with its own embedded content so the pins resolve
  offline. The `builtin-pack-includes` doctor check became
  `builtin-pack-imports`: it migrates legacy `workspace.includes =
  [".gc/system/packs/..."]` cities by stripping the includes, upserting the
  pinned imports (creating a minimal pack.toml for legacy cities), and
  refreshing packs.lock and the cache. The bd lifecycle script moved behind
  a stable per-city shim at `.gc/scripts/gc-beads-bd.sh` that execs the
  cache-resolved bundled script; provider normalization still recognizes
  the legacy materialized path. All repo-cache roots (packman install,
  config resolution, doctor) now uniformly resolve via GC_HOME instead of
  mixing `$HOME/.gc` and GC_HOME. `gc rig add --include <builtin>`
  canonicalizes to the bundled remote source and locks it. **Migration:**
  run `gc doctor --fix` once per existing city.

- **The registry `gascity` planning pack is bundled and offered by the init
  wizard.** `gc init` now offers `gascity` as a config template alongside
  minimal/gastown (also via `--template gascity`), wiring the pinned public
  import from gascity-packs the same way the gastown template does. The
  pack is embedded from the `github.com/gastownhall/gascity-packs` module
  root, so the pin resolves offline from the bundled synthetic cache.

- **The bundled gastown pack is now a Go module dependency, not a checked-in
  copy.** `examples/gastown/packs/gastown` is gone; the gc binary embeds the
  pack from `github.com/gastownhall/gascity-packs` (pinned in go.mod to the
  registry release commit), and the example city composes gastown through
  the pinned public registry import plus a committed `packs.lock` — the same
  shape `gc init` writes — resolved offline from the bundled synthetic
  cache. `scripts/update-bundled-gastown-pack` no longer writes a vendored
  tree; it bumps the go.mod pin, the `PublicGastownPack*` constants, and the
  example pins from the latest registry release, and `--check` verifies the
  pinned module content against the registry hash. The gastown integration
  tests in `examples/gastown` now run against the module-embedded bytes, so
  a runtime/pack mismatch fails in gascity CI.

- **The bundled maintenance pack was folded into the core pack, and builtin
  packs compose only through explicit pinned imports.** The bundled `core`
  pack carries the gc-* skills, default worker prompts, core formulas, the
  mechanical housekeeping orders that used to ship in the maintenance pack
  (gate-sweep, orphan-sweep, cross-rig-deps, order-tracking-sweep,
  spawn-storm-detect, prune-branches, wisp-compact, nudge-mail-sweep,
  nudge-on-route, cascade-nudge-on-blocker-close), the check-binaries doctor
  check, and the per-provider hook overlays. Config load no longer splices
  builtin packs into composition: `gc init` writes explicit `[imports.core]`
  and, for default bd-provider cities, `[imports.bd]` entries into
  `pack.toml`, plus a matching `packs.lock`. The fixable
  `builtin-pack-imports` doctor check repairs missing imports and migrates
  legacy `workspace.includes = [".gc/system/packs/..."]` cities by stripping
  those includes, adding the pinned imports, and pruning stale
  `.gc/system/packs` materialization. **Migration:** run `gc doctor --fix`
  once per existing city.
- **The implicit fallback dog is gone, and the `fallback` agent field was
  removed.** The gastown pack now owns its dog pool outright
  (`agents/dog/`, themed, with `mol-shutdown-dance`), and the dolt pack
  keeps its own dolt dog for Dolt maintenance formulas. The
  fallback-agent resolution mechanism (`fallback = true`, non-fallback
  wins, first-loaded wins) was removed: cross-pack agent name collisions
  are now hard errors, and a stale `fallback` key in a V2
  `agents/<name>/agent.toml` is ignored while a V1 inline `[[agent]]`
  entry fails the pack's unknown-key gate. External packs that relied on
  the bundled fallback dog must define their own worker pool (or route
  work to a pool they ship themselves).

### Added

- **Early access: the public `gascity-packs` collection.** v1.3.0 ships the
  first early-access release of
  [`gascity-packs`](https://github.com/gastownhall/gascity-packs) — an opt-in
  collection of Gas City packs composed via `pack.toml` `[imports]`. Add one
  with e.g.
  `gc import add --name gc https://github.com/gastownhall/gascity-packs.git//gascity`.
  Featured packs:
  - **`gascity`** — planning & implementation workflow pack; bundled in the
    release and the default `gc init` template (also `--template gascity`).
  - **`gastown`** — multi-agent orchestration / default coding workflow pack;
    bundled and offered by `gc init` (`--template gastown`).
  - **`compound-engineering`** (`compound-build`) — Every Inc.'s Compound
    Engineering methodology as a build factory: brainstorm/plan → persona-panel
    plan review → implement → wide reviewer-persona fanout → resolution.
  - **`gstack`** (`gstack-build`) — garrytan/gstack founder-style sprint:
    office-hours intake → multi-perspective plan review → staff review → QA →
    security → release readiness.
  - **`superpowers`** (`superpowers-build`) — Jesse Vincent's Superpowers skill
    library as a build factory: brainstorm → written-spec approval → per-task
    TDD → spec-compliance then code-quality review.
  `gascity` and `gastown` are in the supported registry; the three
  build-methodology packs (`compound-engineering`, `gstack`, `superpowers`) are
  early access and each import `gascity` as `gc`. See the gascity-packs README
  for the full list and import instructions.

- **Formulas v2 and `drain` are the supported path for new graph
  workflows.** The v2 compiler emits flat workflow graphs with
  controller-owned control/finalize beads, and `drain` is now the canonical
  fan-out primitive for scattering convoy members into per-item formula runs.
  The bundled `gascity` planning pack ships graph.v2 build and implementation
  formulas, including the mayor skill's documented `gc sling ... --on
  <formula>` launch flow and drain-based `implement` workflow, so new Gas City
  methodology workflows no longer need the legacy `gc.output_json`/tally fan-out
  pattern.

- Proxy-process workspace services now receive `GC_SERVICE_SECRETS_DIR`
  (`<GC_SERVICE_STATE_ROOT>/secrets`) in their environment, alongside the
  existing `GC_SERVICE_*` variables. The directory is scaffolded at `0700`
  by the service state-root setup and is the sanctioned home for
  pack-managed credentials (bot tokens etc.), so pack services can rely on
  the explicit contract instead of deriving the path from
  `GC_SERVICE_STATE_ROOT`. See #3429.
- `gc nudge drain --inject` now prepends a one-line current-time stamp
  (operator-local + UTC + epoch) to its `UserPromptSubmit` hook output, giving
  agents a live clock in context every turn. The local zone follows the host
  (`time.Local`/`$TZ`) or the `GC_OPERATOR_TZ` override; disable with
  `GC_INJECT_CLOCK=0`. Folded into the existing nudge inject, so it adds zero
  extra hook subprocesses per turn. See #3036.
- The supervisor now merges a machine-local secrets file
  (`${GC_HOME}/secrets.env`, dotenv syntax) into the launchd plist / systemd
  unit environment on every service-file regeneration. This fixes provider
  credentials being dropped when `gc start` runs from a shell that did not
  export them (e.g. at login or after a reboot), which previously caused
  silent provider auth failures. Only keys already eligible for the supervisor
  environment are merged (provider credentials plus `GC_SUPERVISOR_ENV`
  opt-ins); a value exported in the calling shell still takes precedence, and
  `GC_SUPERVISOR_OMIT_PROVIDER_CREDS=1` suppresses provider credentials from
  both sources.
- `GC_DOLT_SYNC_PUSH_TIMEOUT_SECS` configures the SQL-mode push wall-clock
  ceiling for `gc dolt sync` (default 1800s, replacing the prior fixed 120s
  that SIGKILLed large first pushes). Metadata queries keep their own 120s
  bound.
- **ENOSPC pre-flight for managed Dolt** (`GC_DOLT_MIN_FREE_BYTES`,
  `GC_DOLT_WARN_FREE_BYTES`): managed-Dolt startup and the store-maintenance
  compaction loop now check container free space via `statvfs(2)` before
  performing disk-growing operations. Below the critical floor (default
  500 MiB) startup is refused and compaction is skipped; below the soft floor
  (default 2 GiB) a `gc.store.disk_warn` event is emitted and operations
  proceed. Fails open on probe error and is disabled entirely when
  `GC_DOLT_MIN_FREE_BYTES=0`. Uses `f_bavail` (APFS-safe — excludes purgeable
  space). Addresses the root trigger of the 2026-06-01 fleet-drain incident.

### Fixed

- The synthetic bundled-pack cache key now folds in the running binary's
  embedded-pack content hash, so two `gc` binaries with different bundled-pack
  content resolve to different cache directories instead of fighting over one.
  Previously the cache directory was keyed only on namespace+source+commit, so a
  version-skewed deploy (controller and agents on different `gc` builds) left
  both binaries materializing one shared directory in turn: each `gc import
  install` was promptly clobbered by the other binary, re-wedging every `gc bd`
  citywide with "bundled pack cache content hash does not match current binary"
  roughly hourly. With the content hash in the key, `gc import install` for a
  given binary sticks for that binary regardless of other versions running.
  Note: deploying a binary with changed bundled-pack content still requires a
  one-time `gc import install` (or bootstrap materialize) to populate the new
  cache directory; that install is now durable rather than transient (ga-s9p).

- Pool respawn after `gc runtime drain-ack` no longer waits up to a full patrol
  interval (default 60 s) before the replacement session starts. The async kill
  goroutine now pokes the controller once after the session is gone so Phase 2
  (finalize bead + spawn replacement) runs on the next event tick. Fixes the
  `TestLifecycle_DrainAckResponsiveRespawn/prequeued_respawn_2364` Tier B
  nightly regression (ga-ryhnhd, #2364, #2251).

- `gc dolt sync` now emits per-mode diagnostics on push failure instead of a
  generic "push failed": a TIMEOUT message naming the ceiling and
  `GC_DOLT_SYNC_PUSH_TIMEOUT_SECS` on exit 124, the underlying exit code on
  other failures, and the underlying dolt stderr. The replayed stderr cannot
  leak `GC_DOLT_PASSWORD`: the password reaches dolt via the `DOLT_CLI_PASSWORD`
  environment variable, never as an argv flag. `GC_DOLT_SYNC_PUSH_TIMEOUT_SECS`
  rejects every numeric-zero form (`0`, `00`, `000`, ...) -- not just the
  literal `0` -- because GNU `timeout` treats a zero duration as "disable the
  timeout", which would push unbounded. A failure to create the stderr-capture
  temp file now degrades to a per-database error rather than aborting the whole
  run.
- Interactive `gc session new` tmux sessions now scroll tmux scrollback on the
  mouse wheel instead of leaking the wheel to the focused TUI (Claude Code's own
  history, a pager, or the shell). The gastown pack binds `WheelUpPane`→copy-mode
  and `WheelDownPane`→passthrough, and the runtime resolves interactive sessions
  to mouse-on across every create seam so tmux preserves the `mouse on` set at
  session create: the `gc session new` CLI — both the managed-deferred reconciler
  start (`templateParamsToConfig`, for `session_origin=manual` sessions) and the
  unmanaged direct start (`workerSessionCreateHints`) — plus the API
  provider/named paths (`sessionCreateHints`). Resume keeps mouse-on too
  (`sessionResumeHints`), so the wheel survives suspend/restart. Headless agent
  sessions stay mouse-off (controller-poll safety) — they resolve `MouseOn` from
  the agent template path (`cfgAgent.MouseModeOn()`), which is unchanged and has
  neither the `manual`/`named` interactive marker. Replaces the portharbour
  po-vtg2 city-local `set-hook` stopgap with the in-source fix. Refs: ga-c4w.

### Troubleshooting (packs, imports, registry)

v1.3.0 changed pack composition: built-in/gastown packs are now consumed via
explicit pinned `[imports]` in `pack.toml` + `packs.lock`, served from a
content-hashed cache under `~/.gc/cache/repos/` (nothing is materialized into
`.gc/system/packs` anymore). Most upgrade issues are fixed by one command — run
it once per existing city after upgrading:

```
gc doctor --fix
```

It owns the mechanical migrations (`provider-catalog`, `builtin-pack-imports`,
`packv2-import-state`): it adds missing pinned imports, strips legacy
`workspace.includes` / `[packs]` surfaces, re-pins superseded canonical
versions, refreshes `packs.lock` + cache, and prunes leftover `.gc/system/packs`.

| Symptom | Cause | Fix |
| --- | --- | --- |
| `does not import required builtin pack(s) core; run "gc doctor --fix"` | City predates explicit `[imports]`. | `gc doctor --fix` |
| `workspace.includes is deprecated in v2; use [imports]` / `[packs] is deprecated` / `unsupported PackV1` | Legacy v1 composition surfaces. | `gc doctor --fix` (a fragment-authored `[packs]` may need a manual edit) |
| `remote import <src> is not installed (missing packs.lock); run "gc import install"` | Declared import lacks a lock pin, or its cache checkout is absent. | `gc import install` (diagnose with `gc import check` / `gc import status`) |
| `synthetic cache is invalid at <dir>: missing bundled pack cache marker` | Bundled synthetic cache present but invalid (an *absent* cache self-heals offline). | `gc import install` |
| `N bundled import(s) pinned at a superseded canonical version` | Stale `packs.lock` from an older `gc`. | `gc doctor --fix` (offline re-pin) |
| `durable import(s) use command-time registry selectors` | A `registry:` selector was written into `pack.toml`. | Manual edit — replace with the concrete source (`gc pack registry show <pack>`) |
| `gc start` prints `FATAL: pack schema 2 not supported` | A stale supervisor still on the old binary. | let `gc start` auto-restart, or `systemctl --user restart gascity-supervisor` |

**See also:** `docs/getting-started/troubleshooting.md`,
`docs/reference/system-packs.md`, `docs/guides/understanding-packs.md`,
`docs/guides/shareable-packs.md`, `docs/guides/registry-showcase.md`,
`docs/troubleshooting/gc-start-walkthrough.mdx`, and the `gc doctor` /
`gc import` / `gc pack registry` references in `docs/reference/cli.md`.

## [1.2.1] - 2026-05-31

### Fixed

- Built-in pack auto-includes now skip packs already reachable from rig pack
  graphs, preventing duplicate maintenance agents when a rig pack imports a
  built-in pack transitively.
- CI, docs, the managed minimum check, and install helpers now pin Dolt 2.1.0
  so hotfix validation and runtime dependency checks use the same Dolt floor.

## [1.2.0] - 2026-05-25

### Added

- Claude Opus 4.8 is now listed in built-in Claude model choices and default
  pricing. The `opus` model choice targets `claude-opus-4-8`; `opus-4-7`
  remains available for cities that need the prior Opus target. Anthropic's
  published regular-usage pricing is unchanged from Opus 4.7: $5/MTok input
  and $25/MTok output.
- `[daemon].dolt_start_address_in_use_retry_window` configures how long the
  managed dolt start path waits on the originally requested port when bind
  fails with "address already in use" before falling back to a higher port.
  Defaults to `30s`, which roughly covers half of Linux's default TCP
  TIME_WAIT and prevents an external `kill -TERM` / supervisor restart / OOM
  kill of the dolt subprocess from perpetuating a rebound orphan on a
  non-canonical port. Each port gets at most one wait per
  `startManagedDoltProcessWithOptions` invocation, so the worst-case wall
  time per startup is bounded by `(retry_window + per-attempt-startup) ×
  min(5, distinct-ports-tried)` rather than `retry_window × 5`. Set to `0s`
  to disable the retry (legacy fall-back-immediately behavior). Operators
  with a recovery-latency monitor may want to raise their alert threshold
  by ~30s to absorb the new wait under contended port conditions; the
  worst-case per startup remains well under one minute at defaults.
  During a same-port retry the managed-dolt state file briefly reports
  `Running:false, PID:0` for up to `retry_window` while the wait elapses;
  state-readers (`gc dolt-state status`, rig endpoint port projection,
  order routing) treat this as transient not-running and recover on the
  next successful bind. The provider-op timeout for `start` remains `120s`;
  an operator who raises `dolt_start_address_in_use_retry_window` materially
  above the default should also raise that timeout to keep headroom for the
  5-attempt cap.
- `[daemon].dolt_stop_timeout` typos are now caught by `ValidateDurations`
  at config load (previously only `ValidateNonNegativeDurations` covered it,
  so an invalid string like `"30sec"` silently collapsed to zero).

### Fixed

- `gc mail reply` and `gc handoff` now store created mail in the wisp tier,
  matching `gc mail send`. Operators should use `gc mail` commands or
  explicit both-tier/wisp-aware bead queries for mail visibility; default
  issue-tier `bd list` output and git sync do not include wisp-tier messages.
- Built-in pack auto-include graph traversal now avoids redundant pack reads
  while preserving non-transitive import boundaries and later transitive
  expansion of shallow-seen packs.

## [1.2.0] - 2026-05-25

### Added

- `gc mail inbox`, `gc mail read`, `gc mail peek`, `gc mail thread`,
  and `gc mail count` now accept `--json` and emit schema-versioned result
  envelopes for script and dashboard consumers. `gc mail inbox --json` and
  `gc mail count --json` always include the resolved `recipients` array,
  including single-recipient targets.
- Native `bd` store selection now links the upstream Beads/Dolt Go library
  stack into `gc` when the default beads provider is built. This intentionally
  increases binary size and supply-chain surface through the Dolt/Vitess and
  cloud-provider SDK dependency closure; deployments that do not want that
  path can keep using `GC_BEADS_FORCE_FALLBACK=1` or `GC_BEADS=file`. CI now
  runs `make check-native-dependency-surface` to fail on unreviewed native
  dependency-family growth or `gc` binary-size growth.

### Fixed

- `gc runtime drain-ack` now pokes the city controller socket after setting
  the drain-ack flag, so the reconciler stops and respawns a drained pool
  worker on the current patrol tick instead of waiting up to four ticks
  (~120 s/step → ~30–90 s/step). Closes #2364 (pre-queued work) and #2251
  (cold-pool arrival after drain-ack), which shared the same missing-poke
  root cause.
- `gc --json-schema` manifest output no longer includes the removed
  `transport` field. Consumers should use each role schema's `x-gc-jsonl`
  extension, when present, to determine JSONL record-count behavior.
- `gc session attach` now re-applies `session_live` hooks (status-bar theme,
  keybindings) when it recreates a session whose tmux runtime had exited.
  Previously the resume path in `resolvedWorkerRuntimeWithConfigAndMetadata`
  built the runtime `Hints` without `SessionLive`, so `runSessionLive`
  early-returned on the empty list and attach-recreated sessions came up
  unthemed while reconciler-started sessions did not. The setup context is
  built via the reconciler's own `sessionSetupContextForAgent` so
  `session_live` templates referencing `{{.Rig}}`/`{{.RigRoot}}`/`{{.AgentBase}}`
  expand correctly on the resume path.
- Managed bd provider startup now detects a bd-standalone dolt server running
  against the same `.beads/dolt` database before invoking the managed-bd
  lifecycle script, and refuses with a message naming `bd dolt stop` as the
  unblock. This covers `gc start`, `gc init`, and `gc rig add` provider
  convergence paths. Previously, running `bd dolt start` while a city was
  registered at the same path would leave the standalone dolt holding the
  exclusive write lock; the city-managed dolt could not acquire it and startup
  failed with a generic "dolt server could not start via gc helper" error that
  did not point at the lock holder. Stale `.beads/dolt-server.pid` files and
  live PIDs that do not look like `dolt sql-server` are ignored so leftover
  files and PID reuse do not block startup.
- Default bead-backed pool-demand counts now use the same routed target
  resolution as worker claim queries and exclude epic-routed beads, matching
  the default worker `work_query` behavior. Custom `scale_check` overrides are
  unchanged.
- Empty JSON result collections for `gc mail thread`, `gc trace status`, and
  `gc trace show` now encode as `[]` instead of `null`; `gc trace show` also
  reports a concise no-records message in the default text mode.
- `events.FileRecorder.Record` no longer blocks indefinitely on `flock` when
  a prior `gc event emit` process died holding the lock. Acquisition now
  uses non-blocking `LOCK_EX|LOCK_NB` retried at a 5 ms cadence for up to
  250 ms total, then logs `events: lock: timed out after 250ms waiting on
  flock at <path>` to stderr and returns without recording. The deferred
  `LOCK_UN` still runs after a successful acquire; the happy path and
  non-`EWOULDBLOCK` flock-error path are unchanged. Operators previously
  saw hundreds of stuck `gc event emit` processes after a `SIGKILL` of the
  holder; the new bounded wait drops the stuck event recorder instead of
  stacking processes.
- Kiro provider launch behavior is now explicit in release notes and provider
  docs: the built-in Kiro provider starts `kiro-cli` with `chat`,
  `--no-interactive`, `--agent gascity`, and `--trust-all-tools` by default.
  Operators who do not want unrestricted tool trust can replace the full
  default argv with an explicit `[providers.kiro].args` list in `city.toml`.
- Tmux and runtime provider-overlay staging now surface nonfatal preservation
  warnings on stderr, including the Kiro `AGENTS.md` preservation notice when
  project instructions already exist.
- `jsonl-export.sh` no longer mis-classifies a bead database with an empty
  `issues` table as a failed export. `dolt sql -r json` returns `{}` (not
  `{"rows":[]}`) when a queried table is empty; `validate_exported_issues` now
  treats the bare-object form as zero rows so the database lands in the
  success path with an `issues.jsonl` committed to the archive instead of
  appearing in the `failed:` summary.
- The built-in `control-dispatcher` trace now defaults to
  `${GC_CITY_RUNTIME_DIR}/control-dispatcher-trace.log` (falling back to
  `${GC_CITY}/.gc/runtime/control-dispatcher-trace.log`) instead of writing at
  city root. This keeps workflow-trace appends inside the controller's
  watcher-excluded runtime subtree, avoiding continuous `config-changed`
  reconciliations. After upgrading, operators tailing the default trace should
  switch to `.gc/runtime/control-dispatcher-trace.log`; the old
  `${GC_CITY}/control-dispatcher-trace.log` file becomes stale and can be
  removed. After upgrading, restart or recycle existing `control-dispatcher`
  sessions so they pick up the new trace path; otherwise they keep their
  previous trace target and can continue retriggering reconciles. Validation
  currently covers watcher exclusion, dispatcher warning routing, and the
  graph-workflow integration shard; there is not yet a dedicated patrol-cadence
  stress test.
- `proxy_process` services now receive a `GC_SERVICE_URL_PREFIX` that the
  supervisor's public listener actually routes. Previously the prefix was
  the per-city-relative `/svc/<name>`, so any service that composed
  `CallbackURL = $GC_API_BASE_URL + $GC_SERVICE_URL_PREFIX` (the documented
  shape for adapter self-registration) would 404 on inbound calls. The
  prefix is now the full `/v0/city/<cityName>/svc/<svcName>` path. The
  per-city router contract (`config.Service.MountPathOrDefault`) is
  unchanged.
- `gc session reset` now documents its named-session circuit-breaker behavior:
  when the target is a named session, reset clears a tripped respawn breaker
  before requesting a fresh restart.

### Changed

- `gc converge status --json` returns the convergence metadata object with
  `ok: true` injected. `gc converge list --json` returns an object with
  `ok: true` and `entries`. These converge JSON outputs do not include a
  `schema_version` field.
- `gc runtime drain-check --json` now emits a JSON result when the target
  session is not draining, with `ok: true`, `draining: false`, and the
  existing shell-condition exit code of 1.
- `gc sling --json` now emits one JSONL result record, matching its checked-in
  result schema; earlier JSON support emitted an indented multi-line object.
- `gc trace status` and `gc trace show` now default to human-readable output;
  scripts that need machine-readable trace data should pass `--json`. The
  `--json` result shapes are also envelope objects now: `gc trace status
  --json` uses `active_arms` instead of `arms` and includes
  `schema_version`, `as_of`, `controller_running`, and `controller_pid`;
  `gc trace show --json` returns `schema_version`, `city_path`, `count`, and
  `records` instead of a bare record array. See
  `schemas/trace/status/result.schema.json` and
  `schemas/trace/show/result.schema.json` for the exact contracts.
  During rolling upgrades, trace controller socket status replies include the
  legacy `arms` alias and upgraded CLIs still accept `arms` from older
  controllers.
- Pack import cache validation now requires commit abbreviations in
  `packs.lock` to be at least seven characters long. Shorter abbreviations
  should be refreshed with `gc import install`.
- City discovery now treats a `city.toml` at `$HOME` or an explicit
  `GC_CEILING_DIRECTORIES` entry as a valid city. The ceiling directory is
  searched but never crossed, so existing stray `$HOME/city.toml` files may now
  be discovered from subdirectories where they were previously ignored.
- `gc import migrate` is now a hidden, deprecated guidance shim that exits
  non-zero after pointing operators to `gc doctor` and `gc doctor --fix`.
  Update any scripts that treated `gc import migrate` as a successful
  compatibility migration step.
- `gc rig add --include` now writes canonical `rig.Imports`, which are
  processed alphabetically by binding rather than in legacy declaration order.
- `examples/swarm` now inherits the system-maintenance `dog` agent, so the
  example city has the same fallback agent as other maintenance-enabled
  cities.
- ACP, subprocess, and Kubernetes session staging now apply pack and agent
  overlays through the provider-aware `per-provider/<provider>/` contract.
  Custom ACP overlays that previously expected a literal `per-provider/`
  subtree in the session workdir should move provider-specific files under the
  matching provider slot so they are flattened at launch.
- The review-quorum durable contract now documents that synthesized
  `findings_count` is deduplicated, top-level `mutations_delta` is reserved for
  synthesis-created changes, lane mutation deltas remain under their lane
  records, lane-scoped finalizer failures use
  `lane=<lane_id> reason=<stable_reason>` entries, and unknown lane verdict
  values are hard contract failures. Reviewer lane prompts now require durable
  `lane_id`, `provider`, and `model` fields, and the finalizer rejects blank
  lane IDs without merging contract-invalid lane findings, evidence, or usage
  into the synthesized summary.
- `[[orders.overrides]]` rig matching is stricter and clearer. A rigless
  override (`rig` unset) still matches **only** city-level orders; if the
  named order exists only as per-rig instances, the error now names every
  matching rig so it's obvious what to type. `rig = "*"` is a new wildcard
  that targets every instance of the named order (city-level + per-rig).
  The literal `"*"` is reserved and rejected as a real rig name by config
  validation.
- Managed Dolt config now emits listener backlog and connection-timeout keys.
  Existing managed cities may see a `dolt-config` doctor warning until
  `gc dolt restart` or the next managed server start regenerates
  `dolt-config.yaml`.
- In bead-backed pool reconciliation, `scale_check` output is now documented
  and enforced as additive new-session demand. Assigned work is resumed
  separately; custom checks that previously returned total desired sessions
  should return only new unassigned demand.
- Session bead reconciliation now stops suspended and orphaned runtimes before
  closing their beads; resuming one of those sessions starts a fresh lifecycle
  instead of continuing the previous runtime process.
- `gc hook --inject` is now silent legacy compatibility for already-installed
  Stop/session-end hooks. Fresh managed hook configs no longer install it;
  routed work pickup should happen through the SessionStart claim protocol or
  an explicit non-inject `gc hook` call.
- The built-in Claude provider's `model = "opus"` option now emits
  `claude-opus-4-7`. Cities that rely on the `opus` alias should expect the
  new model target after upgrading.

### Fixed

- Linux systemd supervisor service restarts now preserve managed tmux sessions
  for re-adoption. Linux users should rerun `gc supervisor install` after
  upgrading so the user unit is regenerated with `KillMode=process` and the
  preserve-on-signal environment. If the currently active Linux supervisor
  predates the preserve-on-signal environment, `gc supervisor install` now
  refuses the warm refresh before sending a signal and tells operators to stop
  or drain agents intentionally with `gc supervisor stop --wait`, then rerun the
  install. Once the active supervisor already supports preserve mode, Linux warm
  refresh sends the main supervisor PID `SIGTERM` first so preserve-mode
  shutdown can close workspace services and flush traces, with a bounded
  `SIGKILL` fallback if the process does not exit. The Linux refresh also stops
  orphan-prone workspace service process groups owned by registered cities
  before starting the replacement supervisor; supervisor startup repeats the
  same owned-service cleanup after crashes. Service-managed `SIGTERM` preserves
  sessions for re-adoption, while `SIGINT` remains a destructive escalation
  path. Preserve mode intentionally leaves the beads provider running so
  preserved sessions can keep using the store; the bundled managed-Dolt start
  path is idempotent when it finds an already-running server, but custom exec
  providers must make `start` reattach or no-op safely after preserve-mode
  restarts. macOS launchd upgrades still use launchd unload/load rather than the
  Linux main-PID refresh path; macOS supervisor startup now warns that automatic
  orphaned workspace-service cleanup is Linux-only, lists the registered
  `GC_SERVICE_STATE_ROOT` roots to inspect, and tells operators to stop stale
  workspace-service processes before restarting affected cities after
  non-graceful exits.

## [1.0.0] - 2026-04-21

First stable release. Between `v0.15.1` and `v1.0.0` the project received 610
commits across 1,273 files (+303,902 / −46,437) from the core team and 12
community contributors. See the GitHub release page for the full narrative.

### Added

- `gc reload [path]` — structured live config reload. Failures keep the previous
  runtime config active instead of silently degrading.
- `gc prime --strict` — turns silent prompt/agent fallback paths into explicit
  CLI failures for debugging.
- `rig adopt` — adopt existing rigs without a full rebuild.
- Provider-native MCP projection for Claude, Codex, and Gemini, with multi-layer
  catalog resolution and projected-only `gc mcp list`.
- Per-agent `append_fragments` so prompt layering is configurable through the
  supported config and migration paths.
- Wave 1 pass over orders and dispatch runtime — store resolution, dispatch
  surfaces, rig-aware execution, and verifier coverage.

### Changed

- **Session model unified.** Declarative `[[agent]]` policy/config is now
  cleanly separated from runtime session identity; session beads are the
  canonical runtime projection.
- **Pack V2 is the active layout.** Bundled packs use `[imports.<name>]`;
  builtin formulas, prompts, hooks, and orders come from the builtin `core`
  pack. V1-era city-local seeding is retired.
- `gc init` is back on the pack-first scaffold contract. Agent and named
  sessions belong in `pack.toml`; machine-local identity stays in
  `.gc/site.toml`; `city.toml` keeps workspace/provider state.
- `gc import install` is now the explicit bootstrap path for importable packs.
- `gc session logs --tail N` returns the last `N` entries (matches Unix `tail`
  convention) instead of the old compaction-oriented behavior.
- Supervisor API migrated to Huma/OpenAPI; Go client regenerated; dashboard SPA
  restored.
- Order "gates" renamed to **triggers**.

### Fixed

- Startup proofs for hook-enabled providers — correct startup prompt delivery,
  no duplicate `SessionStart` hook context, no replay of startup prompts on
  resumed sessions.
- Managed Dolt hardening: recovery, transient failures, health probes,
  runtime-state validation, and late-cycle macOS portability fixes (start-lock
  FD inheritance, path canonicalization, `lsof` reachability, PID confirmation,
  portable `sed` parsing).
- Pack V2 tmux startup regression where large prompt launches could silently
  fall back to the known-broken inline path.
- Custom provider option defaults now fail early instead of silently degrading.
- Beads storage core quality pass — cache recovery, close-all fallback
  semantics, watchdog reconciliation cadence, dirty-cache fallback reads.
- Long tail of session lifecycle, wake-budget, and pool identity fixes.

[Unreleased]: https://github.com/gastownhall/gascity/compare/v1.4.0...HEAD
[1.4.0]: https://github.com/gastownhall/gascity/releases/tag/v1.4.0
[1.3.0]: https://github.com/gastownhall/gascity/compare/v1.2.1...v1.3.0
[1.2.1]: https://github.com/gastownhall/gascity/compare/v1.2.0...v1.2.1
[1.2.0]: https://github.com/gastownhall/gascity/releases/tag/v1.2.0
[1.0.0]: https://github.com/gastownhall/gascity/releases/tag/v1.0.0
