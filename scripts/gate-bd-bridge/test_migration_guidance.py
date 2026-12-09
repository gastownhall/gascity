"""Self-test for migration_guidance.py.

The drift checks (GoldenTest) read gc's own golden for the guidance,
wantMigrationGuidanceGolden in cmd/gc/beads_schema_migration_test.go, so a
change of gc's wording fails here instead of turning c-upgrade red at RC time.
The other tests hold the judges' logic on small fixtures in the same wording.

Run: python3 -m unittest discover -s scripts/gate-bd-bridge -p 'test_*.py'
"""

import functools
import io
import json
import os
import re
import tempfile
import unittest
from contextlib import redirect_stdout

import migration_guidance as mg

HERE = os.path.dirname(os.path.abspath(__file__))
GOLDEN_SOURCE = os.path.join(HERE, "..", "..", "cmd", "gc", "beads_schema_migration_test.go")
# The city of TestRenderMigrationGuidanceGolden.
GOLDEN_CITY = "/srv/city"
_GO_LITERAL = re.compile(r'\s*(?:`([^`]*)`|("(?:[^"\\\n]|\\.)*"))\s*(\+)?')


def go_string_const(path, name):
    """A Go string constant: raw and interpreted literals joined with +."""
    with open(path) as f:
        src = f.read()
    m = re.search(rf"^const {name} = ", src, re.M)
    if m is None:
        raise AssertionError(f"{path} no longer defines const {name}")
    pos, parts = m.end(), []
    while True:
        lit = _GO_LITERAL.match(src, pos)
        if lit is None:
            raise AssertionError(f"{path}: const {name} is not string literals joined with +")
        parts.append(lit.group(1) if lit.group(1) is not None else json.loads(lit.group(2)))
        pos = lit.end()
        if not lit.group(3):
            return "".join(parts)


@functools.lru_cache(maxsize=None)
def golden():
    """gc's guidance for a proxied city with a proxied rig, a rig on gc's
    legacy managed Dolt server and an embedded rig, as gc's test pins it."""
    return go_string_const(GOLDEN_SOURCE, "wantMigrationGuidanceGolden")


def row_scope(row):
    """The scope a guidance row names."""
    if row.label == "city":
        return mg.Scope("city", "", row.path)
    return mg.Scope("rig", row.label[len("rig "):], row.path)


CITY, RIG = "/w/city", "/w/gaterig"
CITY_SCOPE, RIG_SCOPE = mg.Scope("city", "", CITY), mg.Scope("rig", "gaterig", RIG)

# gc start's text for the gate's proxied city and rig, in the wording of
# wantMigrationGuidanceGolden: each row's command names its store.
START_LOG = """$ gc start /w/city
gc: bd 1.4.0-rc.4 is installed, and these beads stores still use the bd 1.3 schema.
bd 1.4 refuses every read and write on them until each one is migrated:

  city  /w/city   schema v66 -> v74   cd /w/city && BEADS_DIR=/w/city/.beads bd migrate schema
  rig gaterig  /w/gaterig   schema v66 -> v74   cd /w/gaterig && BEADS_DIR=/w/gaterig/.beads bd migrate schema

  1. gc stop /w/city
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
       BACKUP="$HOME/gc-beads-backup-$(date +%Y%m%d-%H%M%S)" && mkdir -p "$BACKUP"
       cp -a /w/city/.beads/dolt "$BACKUP/city-dolt"
       cp -a /w/gaterig/.beads/dolt "$BACKUP/rig-gaterig-dolt"
  3. Run each store's command shown above. Do not set BD_IGNORE_SCHEMA_SKEW or
     BD_ALLOW_MIGRATE, and migrate every store listed before starting the city.
  4. gc start /w/city

[exit 1]
"""

# The same city on gc's managed Dolt server: both rows go through gc bd.
MANAGED_ROWS = """  city  /w/city   schema v66 -> v74   cd /w/city && gc bd --city /w/city migrate schema
      (gc-managed Dolt server: `gc bd` starts it for the migration; a plain bd cannot reach it)
  rig gaterig  /w/gaterig   schema v66 -> v74   cd /w/city && gc bd --city /w/city --rig gaterig migrate schema
      (gc-managed Dolt server: `gc bd` starts it for the migration; a plain bd cannot reach it)
"""

# Step 1 with the supervisor line #9899 adds: the release notes' upgrade step
# 2 asks for `gc supervisor stop` on a supervisor-managed city, so the
# supervisor does not restart a store's Dolt server during the copy.
STEP1_WITH_SUPERVISOR = """  1. gc stop /w/city
     If a supervisor manages the city, also run `gc supervisor stop` (it stops every city it manages).
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
"""

# Steps 1 and 2 for bd-served stores (`--beads-transport direct`), as
# TestRenderMigrationGuidanceBacksUpEachTopology renders them.
BD_SERVED_STEPS = """  1. gc stop /w/city
     `gc stop` can leave running the Dolt server bd runs for each of these stores; stop it
     ("dolt server is not running" from bd means it is already stopped):
       cd /w/city && BEADS_DIR=/w/city/.beads bd dolt stop
       cd /w/rigs/rig3 && BEADS_DIR=/w/rigs/rig3/.beads bd dolt stop
     Make sure no dolt sql-server is still running for these stores before copying.
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
       BACKUP="$HOME/gc-beads-backup-$(date +%Y%m%d-%H%M%S)" && mkdir -p "$BACKUP"
       cp -a /w/city/.beads/dolt "$BACKUP/city-dolt"
       cp -a /w/rigs/rig3/.beads/dolt "$BACKUP/rig-rig3-dolt"
  3. Run each store's command shown above.
"""

# Step 2 for a rig on gc's legacy managed server, as the golden renders it.
SHARED_DATA_DIR_STEPS = """  1. gc stop /w/city
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
       BACKUP="$HOME/gc-beads-backup-$(date +%Y%m%d-%H%M%S)" && mkdir -p "$BACKUP"
       cp -a /w/city/.beads/dolt "$BACKUP/city-dolt"
       (rig gaterig's database is inside the city copy: gc's managed Dolt server keeps it there)
  3. Run each store's command shown above.
"""


def scope(root, dolt_mode, auto_start_false=False):
    os.makedirs(os.path.join(root, ".beads"))
    with open(os.path.join(root, ".beads", "metadata.json"), "w") as f:
        json.dump({"dolt_mode": dolt_mode}, f)
    if auto_start_false:
        with open(os.path.join(root, ".beads", "config.yaml"), "w") as f:
            f.write("issue-prefix: gt\ndolt.auto-start: false\n")


class CommandTest(unittest.TestCase):
    """problem(): a printed command must migrate exactly its own store."""

    def ok(self, cmd, scope, **kw):
        self.assertEqual(mg.problem(cmd, scope, CITY, **kw), "", cmd)

    def bad(self, cmd, scope, want, **kw):
        self.assertIn(want, mg.problem(cmd, scope, CITY, **kw), cmd)

    def test_bd_in_the_store_names_it_with_beads_dir(self):
        self.ok(f"cd {CITY} && BEADS_DIR={CITY}/.beads bd migrate schema", CITY_SCOPE)
        self.ok(f"cd {RIG} && BEADS_DIR={RIG}/.beads bd migrate schema", RIG_SCOPE)

    def test_the_citys_pinned_bd_runs_by_its_path(self):
        self.ok(f"cd {CITY} && BEADS_DIR={CITY}/.beads /opt/beads/bd migrate schema", CITY_SCOPE)
        self.ok(f"cd {CITY} && BEADS_DIR={CITY}/.beads '/opt/my beads/bd' migrate schema", CITY_SCOPE)
        self.bad(f"cd {CITY} && BEADS_DIR={CITY}/.beads opt/bd migrate schema", CITY_SCOPE, "runs no bd")

    def test_shell_quoted_paths(self):
        scope = mg.Scope("city", "", "/my city")
        self.assertEqual(mg.problem("cd '/my city' && BEADS_DIR='/my city/.beads' bd migrate schema",
                                    scope, "/my city"), "")
        self.assertEqual(mg.problem("cd '/my city' && gc bd --city '/my city' migrate schema",
                                    scope, "/my city"), "")

    def test_gc_bd_from_the_city_names_the_city_and_the_rig(self):
        self.ok(f"cd {CITY} && gc bd --city {CITY} migrate schema", CITY_SCOPE)
        self.ok(f"cd {CITY} && gc bd --city {CITY} --rig gaterig migrate schema", RIG_SCOPE)

    def test_cd_alone_leaves_the_store_to_the_shell(self):
        # #9899's wording before #9892: an agent shell's BEADS_DIR wins.
        self.bad(f"cd {RIG} && bd migrate schema", RIG_SCOPE, "names no store")
        self.bad(f"cd {CITY} && gc bd --rig gaterig migrate schema", RIG_SCOPE, "no --city")

    def test_another_store_is_reported(self):
        self.bad(f"cd {RIG} && BEADS_DIR={CITY}/.beads bd migrate schema", RIG_SCOPE, "is not the store's")
        self.bad(f"cd {CITY} && BEADS_DIR={RIG}/.beads bd migrate schema", RIG_SCOPE, "runs in /w/city")
        self.bad(f"cd {CITY} && gc bd --city /w/other --rig gaterig migrate schema", RIG_SCOPE, "--city /w/other")
        self.bad(f"cd {RIG} && gc bd --city {CITY} --rig gaterig migrate schema", RIG_SCOPE, "not in the city")

    def test_gc_bd_names_exactly_the_scopes_rig(self):
        self.bad(f"cd {CITY} && gc bd --city {CITY} migrate schema", RIG_SCOPE, "no --rig")
        self.bad(f"cd {CITY} && gc bd --city {CITY} --rig other migrate schema", RIG_SCOPE, "--rig other")
        self.bad(f"cd {CITY} && gc bd --city {CITY} --rig gaterig migrate schema", CITY_SCOPE, "city's own store")

    def test_consent_overrides_are_reported(self):
        for env in ("BD_ALLOW_MIGRATE", "BD_ALLOW_REMOTE_MIGRATE", "BD_IGNORE_SCHEMA_SKEW"):
            self.bad(f"cd {CITY} && {env}=1 BEADS_DIR={CITY}/.beads bd migrate schema", CITY_SCOPE, f"sets {env}")
            self.bad(f"cd {CITY} && {env}=1 gc bd --city {CITY} migrate schema", CITY_SCOPE, f"sets {env}")

    def test_only_migrate_schema_runs(self):
        self.bad(f"cd {CITY} && BEADS_DIR={CITY}/.beads bd migrate", CITY_SCOPE, "runs `migrate`")
        self.bad(f"cd {CITY} && BEADS_DIR={CITY}/.beads bd migrate schema; rm -rf {CITY}", CITY_SCOPE,
                 "want `migrate schema`")
        self.bad(f"cd {CITY} && gc bd --city {CITY} migrate schema --yes", CITY_SCOPE, "want `migrate schema`")
        self.bad(f"cd $(pwd) && BEADS_DIR={CITY}/.beads bd migrate schema", CITY_SCOPE, "does not start")
        self.bad(f"BEADS_DIR={CITY}/.beads bd migrate schema", CITY_SCOPE, "does not start")
        self.bad(f"cd '{CITY} && bd migrate schema", CITY_SCOPE, "shell words")

    def test_force_only_for_a_scope_that_syncs_with_a_remote(self):
        self.ok(f"cd {CITY} && BEADS_DIR={CITY}/.beads bd migrate schema --force", CITY_SCOPE, force=True)
        self.ok(f"cd {CITY} && gc bd --city {CITY} --rig gaterig migrate schema --force", RIG_SCOPE, force=True)
        self.bad(f"cd {CITY} && BEADS_DIR={CITY}/.beads bd migrate schema", CITY_SCOPE,
                 "want `migrate schema --force`", force=True)
        self.bad(f"cd {CITY} && BEADS_DIR={CITY}/.beads bd migrate schema --force", CITY_SCOPE,
                 "want `migrate schema`")

    def test_via_gc_wants_gc_bd(self):
        self.ok(f"cd {CITY} && gc bd --city {CITY} migrate schema", CITY_SCOPE, via_gc=True)
        self.bad(f"cd {CITY} && BEADS_DIR={CITY}/.beads bd migrate schema", CITY_SCOPE, "does not run gc bd",
                 via_gc=True)


class StepsTest(unittest.TestCase):
    def test_refusal_is_9899s_line(self):
        self.assertEqual(mg.REFUSAL, "gc start: refusing to start: the beads stores listed above need the operator first")

    def test_lib_sh_refusal_matches(self):
        lib = open(os.path.join(HERE, "lib.sh")).read()
        self.assertIn(': "${GATE_START_REFUSAL:=' + mg.REFUSAL + '}"', lib)

    def test_step1_names_gc_supervisor_stop_when_gc_prints_it(self):
        self.assertEqual(mg.step1_commands(STEP1_WITH_SUPERVISOR), ["gc stop /w/city", "gc supervisor stop"])

    def test_step1_without_the_supervisor_line_is_only_gc_stop(self):
        self.assertEqual(mg.step1_commands(START_LOG), ["gc stop /w/city"])

    def test_step1_stops_each_bd_served_store(self):
        self.assertEqual(mg.step1_commands(BD_SERVED_STEPS),
                         ["gc stop /w/city", "cd /w/city && BEADS_DIR=/w/city/.beads bd dolt stop",
                          "cd /w/rigs/rig3 && BEADS_DIR=/w/rigs/rig3/.beads bd dolt stop"])
        pinned = BD_SERVED_STEPS.replace(" bd dolt stop", " /opt/beads/bd dolt stop")
        self.assertEqual(mg.step1_commands(pinned)[1:],
                         ["cd /w/city && BEADS_DIR=/w/city/.beads /opt/beads/bd dolt stop",
                          "cd /w/rigs/rig3 && BEADS_DIR=/w/rigs/rig3/.beads /opt/beads/bd dolt stop"])

    def test_step2_backup_copies(self):
        self.assertEqual(mg.backup_copies(START_LOG), [
            ("/w/city/.beads/dolt", "city-dolt"), ("/w/gaterig/.beads/dolt", "rig-gaterig-dolt")])
        self.assertEqual(mg.shared_data_dir_rigs(START_LOG), [])

    def test_step2_shared_city_data_dir(self):
        self.assertEqual(mg.backup_copies(SHARED_DATA_DIR_STEPS), [("/w/city/.beads/dolt", "city-dolt")])
        self.assertEqual(mg.shared_data_dir_rigs(SHARED_DATA_DIR_STEPS), ["gaterig"])

    def test_steps_main_prints_one_command_per_line(self):
        d = tempfile.mkdtemp()
        log = os.path.join(d, "start.log")
        with open(log, "w") as f:
            f.write(BD_SERVED_STEPS)
        self.assertEqual(mg.main(["step1", "--log", log]), 0)
        self.assertEqual(mg.main(["backup", "--log", log]), 0)
        with open(log, "w") as f:
            f.write("no guidance here\n")
        self.assertEqual(mg.main(["step1", "--log", log]), 1)
        self.assertEqual(mg.main(["backup", "--log", log]), 1)


class GoldenTest(unittest.TestCase):
    """The judges on gc's own guidance (wantMigrationGuidanceGolden). Only
    what holds for every gc the gate runs against is asserted: the step-1
    supervisor line, for one, is #9899's (StepsTest)."""

    def test_every_row_names_its_own_store(self):
        rows = mg.guidance_rows(golden())
        self.assertIn("city", [r.label for r in rows])
        self.assertEqual(mg.missing_rows(golden(), [row_scope(r) for r in rows], GOLDEN_CITY), [])

    def test_both_command_shapes_are_judged(self):
        shapes = {"gc bd" if " gc bd " in r.command else "bd" for r in mg.guidance_rows(golden())}
        self.assertEqual(shapes, {"bd", "gc bd"})

    def test_step1_stops_the_city_once(self):
        # The way back to bd 1.3.x is a second numbered list; it must not
        # read as more of step 1.
        cmds = mg.step1_commands(golden())
        self.assertEqual(cmds[:1], [f"gc stop {GOLDEN_CITY}"])
        self.assertEqual(cmds.count(f"gc stop {GOLDEN_CITY}"), 1)

    def test_step2_copies_the_citys_store_and_names_a_rig_inside_it(self):
        self.assertIn((f"{GOLDEN_CITY}/.beads/dolt", "city-dolt"), mg.backup_copies(golden()))
        rigs = [r.label[len("rig "):] for r in mg.guidance_rows(golden()) if r.label != "city"]
        shared = mg.shared_data_dir_rigs(golden())
        # The golden's rig on gc's legacy managed server: c-upgrade-managed
        # reads the same note (guidance-backs-up-rig-inside-city-copy).
        self.assertTrue(shared, "no step-2 line reads `(rig <name>'s database is inside the city copy`")
        self.assertLessEqual(set(shared), set(rigs))


class BackupCoverageTest(unittest.TestCase):
    """Step 2 must copy every store, not merely print some copy."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = tmp.name
        self.city = os.path.join(self.dir, "city")
        self.rig = os.path.join(self.dir, "gaterig")
        self.scopes = [mg.parse_scope(f"city:{self.city}"), mg.parse_scope(f"rig:gaterig:{self.rig}")]

    def steps(self, template):
        return template.replace("/w/city", self.city).replace("/w/gaterig", self.rig)

    def shared_rig_database(self, inside_city):
        """A rig whose metadata names database gr, kept inside the city's
        data dir (gc's legacy managed server) or in its own."""
        scope(self.city, "server", auto_start_false=True)
        scope(self.rig, "server", auto_start_false=True)
        with open(os.path.join(self.rig, ".beads", "metadata.json"), "w") as f:
            json.dump({"dolt_mode": "server", "dolt_database": "gr"}, f)
        home = self.city if inside_city else self.rig
        os.makedirs(os.path.join(home, ".beads", "dolt", "gr", ".dolt"))

    def test_proxied_steps_copy_every_store(self):
        self.assertEqual(mg.missing_backups(self.steps(START_LOG), self.scopes), [])

    def test_a_dropped_rig_copy_is_reported(self):
        text = "\n".join(l for l in self.steps(START_LOG).splitlines() if "rig-gaterig-dolt" not in l)
        miss = mg.missing_backups(text, self.scopes)
        self.assertEqual(len(miss), 1)
        self.assertIn("rig gaterig", miss[0])
        self.assertIn(os.path.join(self.rig, ".beads", "dolt"), miss[0])

    def test_a_dropped_city_copy_is_reported(self):
        text = "\n".join(l for l in self.steps(START_LOG).splitlines() if '"$BACKUP/city-dolt"' not in l)
        miss = mg.missing_backups(text, self.scopes)
        self.assertEqual(len(miss), 1)
        self.assertIn("city", miss[0])

    def test_a_copy_outside_step_2_does_not_count(self):
        lines = [l for l in self.steps(START_LOG).splitlines() if "rig-gaterig-dolt" not in l]
        lines.append(f'       cp -a {self.rig}/.beads/dolt "$BACKUP/rig-gaterig-dolt"')
        self.assertEqual(len(mg.missing_backups("\n".join(lines), self.scopes)), 1)

    def test_a_rig_inside_the_city_data_dir_is_covered_by_the_city_copy(self):
        self.shared_rig_database(inside_city=True)
        self.assertEqual(mg.missing_backups(self.steps(SHARED_DATA_DIR_STEPS), self.scopes), [])

    def test_a_shared_claim_for_a_rig_with_its_own_store_is_reported(self):
        self.shared_rig_database(inside_city=False)
        miss = mg.missing_backups(self.steps(SHARED_DATA_DIR_STEPS), self.scopes)
        self.assertEqual(len(miss), 1)
        self.assertIn("rig gaterig", miss[0])

    def test_a_rig_inside_the_city_data_dir_still_needs_the_city_copy(self):
        self.shared_rig_database(inside_city=True)
        text = "\n".join(l for l in self.steps(SHARED_DATA_DIR_STEPS).splitlines() if "cp -a" not in l)
        self.assertEqual(len(mg.missing_backups(text, self.scopes)), 2)

    def test_data_dir_follows_metadata_dolt_data_dir(self):
        scope(self.city, "proxied-server")
        self.assertEqual(mg.data_dir(self.city), os.path.join(self.city, ".beads", "dolt"))
        meta = os.path.join(self.city, ".beads", "metadata.json")
        with open(meta, "w") as f:
            json.dump({"dolt_mode": "proxied-server", "dolt_data_dir": "data"}, f)
        self.assertEqual(mg.data_dir(self.city), os.path.join(self.city, ".beads", "data"))
        with open(meta, "w") as f:
            json.dump({"dolt_mode": "proxied-server", "dolt_data_dir": "/srv/dolt"}, f)
        self.assertEqual(mg.data_dir(self.city), "/srv/dolt")

    def test_backup_covers_exit_codes(self):
        log = os.path.join(self.dir, "start.log")
        args = ["backup-covers", "--log", log, "--scope", f"city:{self.city}", "--scope", f"rig:gaterig:{self.rig}"]
        with open(log, "w") as f:
            f.write(self.steps(START_LOG))
        self.assertEqual(mg.main(args), 0)
        with open(log, "w") as f:
            f.write("\n".join(l for l in self.steps(START_LOG).splitlines() if "rig-gaterig-dolt" not in l))
        self.assertEqual(mg.main(args), 1)


class ViaGCTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()

    def test_via_gc_exit_codes(self):
        managed = os.path.join(self.dir, "managed")
        proxied = os.path.join(self.dir, "proxied")
        scope(managed, "server", auto_start_false=True)
        scope(proxied, "proxied-server")
        self.assertEqual(mg.main(["via-gc", "--root", managed]), 0)
        self.assertEqual(mg.main(["via-gc", "--root", proxied]), 1)


class RowsTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.log = os.path.join(self.dir, "start.log")

    def miss(self, text, scopes=(CITY_SCOPE, RIG_SCOPE), **kw):
        return mg.missing_rows(text, list(scopes), CITY, **kw)

    def test_every_scope_has_its_row(self):
        self.assertEqual(self.miss(START_LOG), [])

    def test_missing_rig_row_is_reported(self):
        miss = self.miss("\n".join(l for l in START_LOG.splitlines() if "rig gaterig" not in l))
        self.assertEqual(miss, ["rig gaterig /w/gaterig: no row"])

    def test_a_command_that_names_no_store_is_reported(self):
        miss = self.miss(START_LOG.replace("BEADS_DIR=/w/gaterig/.beads ", ""))
        self.assertEqual(len(miss), 1)
        self.assertIn("rig gaterig", miss[0])
        self.assertIn("names no store", miss[0])

    def test_a_command_for_another_store_is_reported(self):
        miss = self.miss(START_LOG.replace("cd /w/gaterig && BEADS_DIR=/w/gaterig/.beads",
                                           "cd /w/city && BEADS_DIR=/w/city/.beads"))
        self.assertEqual(len(miss), 1)
        self.assertIn("rig gaterig", miss[0])

    def test_schema_must_move_forward(self):
        miss = self.miss(START_LOG.replace("schema v66 -> v74   cd /w/city", "schema v74 -> v74   cd /w/city"))
        self.assertEqual(len(miss), 1)
        self.assertIn("does not move forward", miss[0])

    def test_resolved_alias_path_is_accepted(self):
        real = mg.Scope("city", "", "/real/w/city")
        self.assertEqual(mg.missing_rows(START_LOG.replace("/w/city", "/real/w/city"), [real], "/real/w/city"), [])

    def test_bd_refusal_quoting_the_command_is_not_a_row(self):
        miss = self.miss("Error: database is at v66, binary expects v74: run `bd migrate schema` in that workspace\n")
        self.assertEqual(miss, ["city /w/city: no row", "rig gaterig /w/gaterig: no row"])

    def test_force_labels_reach_their_scope_only(self):
        forced = START_LOG.replace("/w/gaterig/.beads bd migrate schema", "/w/gaterig/.beads bd migrate schema --force")
        self.assertEqual(self.miss(forced, force_labels=["rig gaterig"]), [])
        self.assertEqual(len(self.miss(forced)), 1)
        self.assertEqual(len(self.miss(START_LOG, force_labels=["rig gaterig"])), 1)

    def test_gc_managed_rows_route_through_gc_bd(self):
        self.assertEqual(self.miss(MANAGED_ROWS, via_gc=True), [])
        self.assertEqual(len(self.miss(START_LOG, via_gc=True)), 2)

    def test_rows_and_command_exit_codes(self):
        with open(self.log, "w") as f:
            f.write(START_LOG)
        rows = ["rows", "--log", self.log, "--city", CITY, "--scope", f"city:{CITY}", "--scope", f"rig:gaterig:{RIG}"]
        self.assertEqual(mg.main(rows), 0)
        self.assertEqual(mg.main(rows + ["--via-gc"]), 1)
        self.assertEqual(mg.main(["command", "--log", self.log, "--city", CITY, "--scope", f"rig:gaterig:{RIG}"]), 0)
        self.assertEqual(mg.main(["command", "--log", self.log, "--city", CITY, "--scope", "rig:other:/w/other"]), 1)

    def test_command_prints_exactly_the_row_it_judged(self):
        with open(self.log, "w") as f:
            f.write(MANAGED_ROWS)
        args = ["command", "--log", self.log, "--city", CITY, "--scope", f"rig:gaterig:{RIG}"]
        out = io.StringIO()
        with redirect_stdout(out):
            self.assertEqual(mg.main(args + ["--via-gc"]), 0)
        self.assertEqual(out.getvalue(), f"cd {CITY} && gc bd --city {CITY} --rig gaterig migrate schema\n")
        out = io.StringIO()
        with redirect_stdout(out):
            self.assertEqual(mg.main(args + ["--force", "rig gaterig"]), 1)
        self.assertEqual(out.getvalue(), "")


class SupervisorTest(unittest.TestCase):
    FIRST = ("gc supervisor: city 'city': beads store migration pending: bd refuses a store still at the "
             "bd 1.3 schema until `bd migrate schema` runs in it, and gc never migrates. Run `gc start /w/city` "
             "or `gc doctor` for every store's steps (back up first; the migration is one-way). "
             "Re-checking every 1m0s.")
    RECHECK = "gc supervisor: city 'city': beads store migration pending, next check in 1m0s"

    def test_pending_and_rechecked_passes(self):
        ok, detail = mg.judge_supervisor("\n".join([self.FIRST, self.RECHECK]))
        self.assertTrue(ok, detail)

    def test_no_recheck_fails(self):
        ok, _ = mg.judge_supervisor(self.FIRST)
        self.assertFalse(ok)

    def test_structural_park_fails(self):
        ok, detail = mg.judge_supervisor("\n".join([
            self.FIRST, self.RECHECK,
            "gc supervisor: city 'city': STRUCTURAL init failure (retrying cannot resolve this — needs an "
            "out-of-band fix), next check in 1h0m0s"]))
        self.assertFalse(ok)
        self.assertIn("STRUCTURAL", detail)

    def test_hour_long_recheck_fails(self):
        ok, _ = mg.judge_supervisor("\n".join([
            self.FIRST.replace("1m0s", "1h0m0s"),
            self.RECHECK.replace("1m0s", "1h0m0s")]))
        self.assertFalse(ok)

    def test_nothing_logged_fails(self):
        ok, _ = mg.judge_supervisor("gc supervisor: city 'city': init failure #1, next retry in 5s")
        self.assertFalse(ok)


if __name__ == "__main__":
    unittest.main()
