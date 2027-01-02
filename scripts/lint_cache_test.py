"""Tests for scripts/lint-with-cache: slot reuse, exclusivity and the size bound."""

from concurrent.futures import ThreadPoolExecutor
import contextlib
import fcntl
import importlib.machinery
import importlib.util
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

SCRIPT = Path(__file__).with_name("lint-with-cache")

loader = importlib.machinery.SourceFileLoader("lint_with_cache", str(SCRIPT))
spec = importlib.util.spec_from_loader(loader.name, loader)
cache = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
loader.exec_module(cache)

FAKE_GO = """#!/bin/sh
printf '{"GOVERSION":"go1.27.5","GOFLAGS":"%s","GOCACHE":"%s"}\\n' "${GOFLAGS-}" "${GOCACHE-}"
"""

# Records what lint sees, then runs the test's own script as the lint itself.
FAKE_LINT = """#!/bin/sh
case "$1" in
  version) echo "golangci-lint has version ${FAKE_VERSION:-2.14.0} built with go1.27.3" ;;
  config) echo .golangci.yml ;;
  run)
    echo "$GOCACHE|$GOLANGCI_LINT_CACHE|$GOFLAGS" >> "$FAKE_LOG"
    eval "${FAKE_RUN:-:}" ;;
esac
"""


def is_held(slot):
    fd = cache.try_lock(slot)
    if fd is None:
        return True
    os.close(fd)
    return False


class LintCacheTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.store = self.root / "store"
        self.log = self.root / "calls.log"
        quiet = patch.object(cache, "log")
        quiet.start()
        self.addCleanup(quiet.stop)

    def run_cached(self, key, lint, max_bytes=1024):
        return cache.run_cached(self.store, key, True, "", [], {}, lint, max_bytes)

    def make_cache(self, name, size, age_seconds):
        path = self.store / name
        path.mkdir(parents=True)
        (path / "entry").write_bytes(b"x" * size)
        used = time.time() - age_seconds
        os.utime(path, (used, used))
        return path

    # --- the real script, run as make runs it, with fake go and golangci-lint

    def checkout(self, name):
        path = self.root / name
        path.mkdir()
        for file in ("go.mod", "go.sum", ".golangci.yml"):
            (path / file).write_text(file)
        return path

    def start(self, checkout, **env):
        tools = self.root / "tools"
        if not tools.exists():
            tools.mkdir()
            for name, body in (("go", FAKE_GO), ("golangci-lint", FAKE_LINT)):
                (tools / name).write_text(body)
                (tools / name).chmod(0o755)
        full = {"PATH": f"{tools}:{os.environ['PATH']}", "FAKE_LOG": str(self.log),
                "GOCACHE": "/caller/go", "GOLANGCI_LINT_CACHE": "/caller/lint",
                "GOFLAGS": "-tags=x -mod=readonly", "LINT_CACHE_ROOT": str(self.store), **env}
        return subprocess.Popen(
            [sys.executable, str(SCRIPT), str(tools / "golangci-lint"), "run", "./..."],
            cwd=checkout, env=full, stderr=subprocess.PIPE, text=True)

    def lint(self, checkout, **env):
        process = self.start(checkout, **env)
        _, stderr = process.communicate()
        return process.returncode, stderr

    def calls(self):
        return [line.split("|") for line in self.log.read_text().splitlines()]

    def test_second_checkout_reuses_the_same_paths_and_contents(self):
        first = self.checkout("first")
        code, stderr = self.lint(first, FAKE_RUN='echo a > "$GOCACHE/obj"; echo b > "$GOLANGCI_LINT_CACHE/res"')
        self.assertEqual(code, 0, stderr)
        shutil.rmtree(first)
        code, stderr = self.lint(self.checkout("second"),
                                 FAKE_RUN='test -f "$GOCACHE/obj" && test -f "$GOLANGCI_LINT_CACHE/res"')
        self.assertEqual(code, 0, stderr)
        before, after = self.calls()
        self.assertEqual(before, after)
        self.assertTrue(before[0].startswith(f"{self.store}/slots/"), before)
        self.assertEqual(before[2], "-tags=x -mod=readonly -trimpath")

    def test_unaudited_version_reuses_go_objects_but_no_lint_results(self):
        self.lint(self.checkout("first"), FAKE_VERSION="2.12.0",
                  FAKE_RUN='echo a > "$GOCACHE/obj"; echo /first/x.go > "$GOLANGCI_LINT_CACHE/res"')
        code, stderr = self.lint(self.checkout("second"), FAKE_VERSION="2.12.0",
                                 FAKE_RUN='test -f "$GOCACHE/obj" && test ! -e "$GOLANGCI_LINT_CACHE/res"')
        self.assertEqual(code, 0, stderr)

    def test_exit_codes_pass_through(self):
        checkout = self.checkout("first")
        for want in (0, 1, 3):
            code, stderr = self.lint(checkout, FAKE_RUN=f"exit {want}")
            self.assertEqual(code, want, stderr)

    def test_unusable_cache_root_runs_lint_with_the_callers_caches(self):
        checkout = self.checkout("first")
        blocked = self.root / "file"
        blocked.write_text("not a directory")
        for configured in ("", "relative", str(blocked / "store")):
            code, stderr = self.lint(checkout, LINT_CACHE_ROOT=configured, FAKE_RUN="exit 1")
            self.assertEqual(code, 1, stderr)
        self.assertEqual(self.calls(), [["/caller/go", "/caller/lint", "-tags=x -mod=readonly"]] * 3)
        self.assertFalse((checkout / "relative").exists())

    def blocked_run(self):
        """Start a lint that has claimed its slot and blocks on a FIFO forever."""
        ready, never = self.root / "ready", self.root / "never"
        os.mkfifo(ready)
        os.mkfifo(never)
        process = self.start(self.checkout("blocked"),
                             FAKE_RUN=f"echo $$ > {ready}; read line < {never}")
        self.addCleanup(process.stderr.close)
        pid = int(ready.read_text())
        self.addCleanup(self.kill_if_running, pid)
        slot = Path(self.calls()[0][0]).parent
        self.assertTrue(is_held(slot))
        return process, pid, slot

    @staticmethod
    def kill_if_running(pid):
        with contextlib.suppress(ProcessLookupError):
            os.kill(pid, signal.SIGKILL)

    def test_terminated_run_stops_lint_and_frees_its_slot(self):
        process, _, slot = self.blocked_run()
        process.send_signal(signal.SIGTERM)
        self.assertEqual(process.wait(), 128 + signal.SIGTERM)
        self.assertFalse(is_held(slot))

    def test_killed_wrapper_frees_its_slot_once_lint_is_gone(self):
        process, pid, slot = self.blocked_run()
        process.kill()
        process.wait()
        self.assertTrue(is_held(slot), "the orphaned lint still writes to the slot")
        os.kill(pid, signal.SIGKILL)
        fd = os.open(slot, os.O_RDONLY)
        self.addCleanup(os.close, fd)
        fcntl.flock(fd, fcntl.LOCK_EX)  # returns when the orphan is gone

    # --- slots and the size bound, in process

    def test_concurrent_runs_hold_different_slots(self):
        barrier = threading.Barrier(2, timeout=10)
        used = []

        def lint(command, env, pass_fds):
            used.append(env["GOCACHE"])
            barrier.wait()
            return 0

        with ThreadPoolExecutor(max_workers=2) as workers:
            jobs = [workers.submit(self.run_cached, "key", lint) for _ in range(2)]
            self.assertEqual([job.result() for job in jobs], [0, 0])
        self.assertEqual(sorted(used), [f"{self.store}/slots/key/{n}/go" for n in (0, 1)])

    def test_root_fits_after_concurrent_runs_that_each_fit_alone(self):
        barrier = threading.Barrier(3, timeout=10)

        def lint(command, env, pass_fds):
            Path(env["GOCACHE"], "entry").write_bytes(b"x" * 80)
            barrier.wait()  # every slot is full and held before any run trims
            return 0

        with ThreadPoolExecutor(max_workers=3) as workers:
            jobs = [workers.submit(self.run_cached, "key", lint, 100) for _ in range(3)]
            self.assertEqual([job.result() for job in jobs], [0, 0, 0])
        self.assertEqual(cache.tree_size(self.store), 80)

    def test_oversized_slot_is_not_retained(self):
        def lint(command, env, pass_fds):
            Path(env["GOCACHE"], "entry").write_bytes(b"x" * 80)
            return 1

        self.assertEqual(self.run_cached("key", lint, 50), 1)
        self.assertEqual(cache.tree_size(self.store), 0)

    def test_trim_evicts_the_least_recently_used_unlocked_caches(self):
        held = self.make_cache("slots/a/0", 40, age_seconds=9000)
        old_seed = self.make_cache("seeds/b", 40, age_seconds=8000)
        old_slot = self.make_cache("slots/c/0", 40, age_seconds=7000)
        recent = self.make_cache("slots/d/0", 40, age_seconds=10)
        fd = cache.try_lock(held)
        self.addCleanup(os.close, fd)
        cache.trim(self.store, 80)
        self.assertEqual([path.exists() for path in (held, old_seed, old_slot, recent)],
                         [True, False, False, True])
        self.assertFalse(old_slot.parent.exists())

    def test_trim_drops_leftover_private_copies_but_not_one_that_may_be_in_use(self):
        leftover = self.make_cache("runs/gate-old", 40, age_seconds=7 * 3600)
        live = self.make_cache("runs/gate-live", 40, age_seconds=3600)
        slot = self.make_cache("slots/a/0", 40, age_seconds=10)
        cache.trim(self.store, 40)
        self.assertEqual([path.exists() for path in (leftover, live, slot)], [False, True, False])

    def test_trim_never_deletes_files_it_does_not_own(self):
        foreign = self.make_cache("documents", 80, age_seconds=9000)
        slot = self.make_cache("slots/a/0", 40, age_seconds=10)
        cache.trim(self.store, 50)
        self.assertEqual([path.exists() for path in (foreign, slot)], [True, False])

    # --- keys and flags

    def test_trimpath_is_added_once_and_caller_flags_survive(self):
        for given, want in (
            ("", "-trimpath"),
            ("-mod=readonly -tags=a,b", "-mod=readonly -tags=a,b -trimpath"),
            ("-trimpath -mod=readonly", "-trimpath -mod=readonly"),
            ("--trimpath=false", "--trimpath=false"),
        ):
            self.assertEqual(cache.lint_goflags(given), want)

    def test_key_changes_with_every_declared_input_but_not_checkout_path(self):
        lint = self.root / "golangci-lint"
        lint.write_text("binary")
        checkout = self.checkout("checkout")
        version = ["golangci-lint has version 2.14.0 built with go1.27.3"]
        goenv = {"GOVERSION": "go1.27.5", "GOOS": "linux", "GOCACHE": "private"}

        def output(command, **kwargs):
            if command[0] == "go":
                return json.dumps(goenv)
            return version[0] if command[1] == "version" else ".golangci.yml"

        def key(*args):
            return cache.cache_identity(str(lint), ["run", *args, "./..."], {}, checkout)[0]

        with patch.object(cache.subprocess, "check_output", side_effect=output):
            base = key()
            for path in (lint, *(checkout / name for name in ("go.mod", "go.sum", ".golangci.yml"))):
                original = path.read_text()
                path.write_text(original + " changed")
                self.assertNotEqual(base, key(), path)
                path.write_text(original)
            self.assertNotEqual(base, key("--build-tags=other"))
            goenv["GOVERSION"] = "go1.28.0"
            self.assertNotEqual(base, key())
            # Go puts a fresh go-build directory in GOGCCFLAGS on every query.
            goenv.update(GOVERSION="go1.27.5", GOCACHE="other",
                         GOGCCFLAGS="-ffile-prefix-map=/tmp/go-build123=/tmp/go-build")
            checkout = checkout.rename(self.root / "elsewhere")
            self.assertEqual(base, key())
            version[0] = "golangci-lint has version 2.12.0 built with go1.27.3"
            self.assertNotEqual(base, key())


if __name__ == "__main__":
    unittest.main()
