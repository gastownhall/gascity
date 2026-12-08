import json
import os
import tempfile
import unittest

import migration_guidance as mg

# The gc start text for a proxied city with one proxied rig, as WI-4 (#9890)
# renders it after #9899 (TestRenderMigrationGuidanceGolden's
# wantMigrationGuidanceGolden, gate paths), then gc start's refusal line.
START_LOG = """$ gc start /w/city
gc: bd 1.4.0-rc.4 is installed, and these beads stores still use the bd 1.3 schema.
bd 1.4 refuses every read and write on them until each one is migrated:

  city  /w/city   schema v66 -> v74   cd /w/city && bd migrate schema
  rig gaterig  /w/gaterig   schema v66 -> v74   cd /w/gaterig && bd migrate schema

The migration is ONE-WAY. Never use bd 1.3.x, or a Gas City release before 1.5.2,
on a migrated store: going back means restoring the backup from step 2. Gas City
1.5.2 supports migrated stores (it uses the bd CLI for them).

  1. gc stop /w/city
     If a supervisor manages the city, also run `gc supervisor stop` (it stops every city it manages).
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
       BACKUP="$HOME/gc-beads-backup-$(date +%Y%m%d-%H%M%S)" && mkdir -p "$BACKUP"
       cp -a /w/city/.beads/dolt "$BACKUP/city-dolt"
       cp -a /w/gaterig/.beads/dolt "$BACKUP/rig-gaterig-dolt"
  3. Run each store's command shown above. Do not set BD_IGNORE_SCHEMA_SKEW or
     BD_ALLOW_MIGRATE, and migrate every store listed before starting the city.
  4. gc start /w/city

To stay on bd 1.3.x instead: do not run bd 1.4, or gc start with bd 1.4
installed, against this city at all. bd 1.3.x may refuse a store that any bd
1.4.x has opened, this check included. If that has happened: run `bd dolt stop`
with bd 1.4 in each store's directory, install bd 1.3.4, and restore each store
from a backup taken before bd 1.4 first ran.
gc start: refusing to start: the beads stores listed above need the operator first

[exit 1]
"""

# Step 1 for bd-served stores (`--beads-transport direct`), as
# TestMigrationGuidanceStopsBdServedStoresBeforeTheBackup renders it.
BD_SERVED_STEPS = """  1. gc stop /w/city
     If a supervisor manages the city, also run `gc supervisor stop` (it stops every city it manages).
     `gc stop` can leave running the Dolt server bd runs for each of these stores; stop it
     ("dolt server is not running" from bd means it is already stopped):
       cd /w/city && bd dolt stop
       cd /w/rigs/rig3 && bd dolt stop
     Make sure no dolt sql-server is still running for these stores before copying.
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
       BACKUP="$HOME/gc-beads-backup-$(date +%Y%m%d-%H%M%S)" && mkdir -p "$BACKUP"
       cp -a /w/city/.beads/dolt "$BACKUP/city-dolt"
       cp -a /w/rigs/rig3/.beads/dolt "$BACKUP/rig-rig3-dolt"
  3. Run each store's command shown above.
"""

# Step 2 for a rig on gc's legacy managed server
# (TestMigrationGuidanceBacksUpASharedCityDataDirOnce).
SHARED_DATA_DIR_STEPS = """  1. gc stop /w/city
     If a supervisor manages the city, also run `gc supervisor stop` (it stops every city it manages).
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
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.city = os.path.join(self.dir, "city")
        self.rig = os.path.join(self.dir, "gaterig")

    def test_proxied_runs_bd_in_the_scope(self):
        scope(self.city, "proxied-server")
        scope(self.rig, "proxied-server")
        self.assertEqual(mg.command("city", "", self.city, self.city),
                         f"cd {self.city} && bd migrate schema")
        self.assertEqual(mg.command("rig", "gaterig", self.rig, self.city),
                         f"cd {self.rig} && bd migrate schema")

    def test_embedded_runs_bd_in_the_scope(self):
        scope(self.city, "embedded")
        self.assertEqual(mg.command("city", "", self.city, self.city),
                         f"cd {self.city} && bd migrate schema")

    def test_gc_managed_server_goes_through_gc_bd_from_the_city(self):
        scope(self.city, "server", auto_start_false=True)
        scope(self.rig, "server", auto_start_false=True)
        self.assertEqual(mg.command("city", "", self.city, self.city),
                         f"cd {self.city} && gc bd migrate schema")
        self.assertEqual(mg.command("rig", "gaterig", self.rig, self.city),
                         f"cd {self.city} && gc bd --rig gaterig migrate schema")

    def test_nested_auto_start_key_counts(self):
        scope(self.city, "server")
        with open(os.path.join(self.city, ".beads", "config.yaml"), "w") as f:
            f.write("dolt:\n  auto-start: false\n")
        self.assertEqual(mg.command("city", "", self.city, self.city),
                         f"cd {self.city} && gc bd migrate schema")

    def test_bd_owned_server_runs_bd_in_the_scope(self):
        scope(self.city, "server")
        self.assertEqual(mg.command("city", "", self.city, self.city),
                         f"cd {self.city} && bd migrate schema")

    def test_remote_backed_adds_force(self):
        scope(self.city, "proxied-server")
        scope(self.rig, "server", auto_start_false=True)
        self.assertEqual(mg.command("city", "", self.city, self.city, force=True),
                         f"cd {self.city} && bd migrate schema --force")
        self.assertEqual(mg.command("rig", "gaterig", self.rig, self.city, force=True),
                         f"cd {self.city} && gc bd --rig gaterig migrate schema --force")

    def test_never_bare_bd_migrate(self):
        for mode in ("proxied-server", "embedded", "server"):
            d = tempfile.mkdtemp()
            scope(os.path.join(d, "c"), mode)
            cmd = mg.command("city", "", os.path.join(d, "c"), os.path.join(d, "c"))
            self.assertTrue(cmd.endswith("migrate schema"), cmd)


class StepsTest(unittest.TestCase):
    def test_refusal_is_9899s_line(self):
        self.assertEqual(mg.REFUSAL, "gc start: refusing to start: the beads stores listed above need the operator first")
        self.assertIn(mg.REFUSAL, START_LOG)
        self.assertNotIn("bd would refuse", START_LOG)

    def test_lib_sh_refusal_matches(self):
        lib = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "lib.sh")).read()
        self.assertIn(': "${GATE_START_REFUSAL:=' + mg.REFUSAL + '}"', lib)

    def test_step1_proxied_is_gc_stop_and_supervisor_stop(self):
        self.assertEqual(mg.step1_commands(START_LOG),
                         ["gc stop /w/city", "gc supervisor stop"])

    def test_step1_stops_each_bd_served_store(self):
        self.assertEqual(mg.step1_commands(BD_SERVED_STEPS),
                         ["gc stop /w/city", "gc supervisor stop",
                          "cd /w/city && bd dolt stop", "cd /w/rigs/rig3 && bd dolt stop"])

    def test_step1_without_supervisor_line_is_incomplete(self):
        text = "\n".join(l for l in START_LOG.splitlines() if "gc supervisor stop" not in l)
        self.assertEqual(mg.step1_commands(text), ["gc stop /w/city"])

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

    def write(self, text):
        with open(self.log, "w") as f:
            f.write(text)

    def expect(self):
        return [
            mg.Expected("city", ["/w/city"], lambda root: f"cd {root} && bd migrate schema"),
            mg.Expected("rig gaterig", ["/w/gaterig"], lambda root: f"cd {root} && bd migrate schema"),
        ]

    def test_every_scope_has_its_row(self):
        self.write(START_LOG)
        self.assertEqual(mg.missing_rows(open(self.log).read(), self.expect()), [])

    def test_missing_rig_row_is_reported(self):
        self.write("\n".join(l for l in START_LOG.splitlines() if "rig gaterig" not in l))
        self.assertEqual(len(mg.missing_rows(open(self.log).read(), self.expect())), 1)

    def test_wrong_command_is_reported(self):
        self.write(START_LOG.replace("cd /w/gaterig && bd migrate schema",
                                     "cd /w/city && gc bd --rig gaterig migrate schema"))
        miss = mg.missing_rows(open(self.log).read(), self.expect())
        self.assertEqual(len(miss), 1)
        self.assertIn("rig gaterig", miss[0])

    def test_schema_must_move_forward(self):
        self.write(START_LOG.replace("schema v66 -> v74   cd /w/city", "schema v74 -> v74   cd /w/city"))
        self.assertEqual(len(mg.missing_rows(open(self.log).read(), self.expect())), 1)

    def test_resolved_alias_path_is_accepted(self):
        self.write(START_LOG.replace("/w/city", "/real/w/city"))
        exp = [mg.Expected("city", ["/w/city", "/real/w/city"], lambda root: f"cd {root} && bd migrate schema")]
        self.assertEqual(mg.missing_rows(open(self.log).read(), exp), [])

    def test_bd_refusal_quoting_the_command_is_not_a_row(self):
        self.write("Error: database is at v66, binary expects v74: run `bd migrate schema` in that workspace\n")
        self.assertEqual(len(mg.missing_rows(open(self.log).read(), self.expect())), 2)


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
