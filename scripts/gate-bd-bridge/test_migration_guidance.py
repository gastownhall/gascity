import json
import os
import tempfile
import unittest

import migration_guidance as mg

# The gc start text for a proxied city with one proxied rig, as WI-4 (#9890)
# renders it (TestRenderMigrationGuidanceGolden's layout, gate paths).
START_LOG = """$ gc start /w/city
gc: bd 1.4.0-rc.4 is installed, and these beads stores still use the bd 1.3 schema.
bd 1.4 refuses every read and write on them until each one is migrated:

  city  /w/city   schema v66 -> v74   cd /w/city && bd migrate schema
  rig gaterig  /w/gaterig   schema v66 -> v74   cd /w/gaterig && bd migrate schema

The migration is ONE-WAY: afterwards bd 1.3.x, and Gas City releases before 1.5.2,
cannot use these stores.

  1. gc stop /w/city
gc start: refusing to start: bd would refuse the beads stores listed above

[exit 1]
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
