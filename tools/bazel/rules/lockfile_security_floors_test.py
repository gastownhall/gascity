"""Lockfiles must not resolve a package below the version that fixes its advisories.

The weekly Security Scan (osv-scanner, .github/workflows/security-scan.yml)
finds these only once a week and a lockfile-only PR never triggers it, so this
test pins each lockfile-fixable advisory in `make test`: one row per package, the
first version that fixes every advisory GitHub lists for it, and every resolved
copy in every committed lockfile must be at or above that floor.

A package absent from a lockfile passes, so removing a dependency never breaks
this test, and an upgrade keeps passing because a floor is a minimum. npm
bundleDependencies copies (`inBundle`) are skipped: osv-scanner skips them too
and no override reaches them.

Usage: lockfile_security_floors_test.py (run from the repo root, as the Bazel
test does). When a floor is raised, say which advisories force it in FLOORS.
"""

from __future__ import annotations

import json
import os
import re
import sys
import unittest

from pnpm_lock_in_sync_test import npm_packages, pnpm_packages

# package -> (first fixed version, the advisories that force it).
FLOORS: dict[str, tuple[str, str]] = {
    # GHSA-ghv9-86vm-4v8m and GHSA-m6qr-m48x-3xhh are fixed in 7.1.0.
    "cross-spawn": ("7.1.1", "GHSA-w3gc-668g-rf8f (7.1.1), GHSA-ghv9-86vm-4v8m, GHSA-m6qr-m48x-3xhh"),
    # Eighteen tar advisories are fixed only in 8.0.0; no 7.x release fixes them all.
    "tar": ("8.0.2", "GHSA-7c32-79xj-j3jp (8.0.2) and 19 more, fixed in 8.0.0 or 7.5.24"),
    "ws": ("8.23.0", "GHSA-37g9-w4hg-h9qr"),
    "react-router": ("7.18.5", "GHSA-2rq8-3rm6-2w8f, GHSA-qhgm-jj2j-75wj"),
    # The 7.x fix; vite 8 is fixed in 8.1.7, 8.2.5 and 8.3.7.
    "vite": ("7.3.8", "GHSA-p4f5-76q4-ffq7"),
    # HIGH (8.7); jsdom pulls it into the dashboard's dev tree. Fixed in 8.1.1.
    "parse5": ("8.1.1", "GHSA-wp8c-jm64-5g84"),
    # HIGH (7.5, both); fixed only in 4.1.0, so htmlparser2 10 (domutils ^3.2.2) needs an override.
    "domutils": ("4.1.0", "GHSA-42h4-gpjh-8xhf, GHSA-67qx-9g9r-35qr"),
    # HIGH (8.1); ink pulls it into mayor-chat. Fixed in 1.53.1.
    "es-toolkit": ("1.53.1", "GHSA-mc5p-3gj7-h877"),
}

# Every committed lockfile of an npm tree. mayor-chat has no pnpm-lock.yaml.
NPM_LOCKS = (
    "contrib/mayor-chat/package-lock.json",
    "contrib/openclaw-bridge/package-lock.json",
    "internal/api/dashboardspa/web/package-lock.json",
)
PNPM_LOCKS = (
    "contrib/openclaw-bridge/pnpm-lock.yaml",
    "internal/api/dashboardspa/web/pnpm-lock.yaml",
)


def version_key(version: str) -> tuple[tuple[int, ...], int]:
    """Sort key for a semver: numeric core, a prerelease below its release."""
    match = re.match(r"^(\d+)\.(\d+)\.(\d+)(-.*)?(\+.*)?$", version)
    if not match:
        raise ValueError(f"not a semver: {version!r}")
    core = tuple(int(part) for part in match.groups()[:3])
    return core, 0 if match.group(4) else 1


def below_floor(packages: set[tuple[str, str]]) -> list[str]:
    """`name@version (floor ...)` for each copy under its package's floor."""
    low = []
    for name, version in sorted(packages):
        if name in FLOORS and version_key(version) < version_key(FLOORS[name][0]):
            low.append(f"{name}@{version} < {FLOORS[name][0]} ({FLOORS[name][1]})")
    return low


def _read(path: str) -> str:
    with open(path, encoding="utf-8") as handle:
        return handle.read()


class LockfileSecurityFloorsTest(unittest.TestCase):
    def test_version_key_orders_semver(self) -> None:
        self.assertLess(version_key("7.0.6"), version_key("7.1.1"))
        self.assertLess(version_key("7.5.22"), version_key("8.0.2"))
        self.assertLess(version_key("7.18.4"), version_key("7.18.5"))
        self.assertLess(version_key("8.0.2-rc.1"), version_key("8.0.2"))
        self.assertGreaterEqual(version_key("8.1.4"), version_key("8.0.2"))

    def test_below_floor_flags_only_low_copies(self) -> None:
        self.assertEqual(below_floor({("ws", "8.23.1"), ("left-pad", "1.0.0")}), [])
        self.assertEqual(len(below_floor({("ws", "8.22.0"), ("ws", "8.23.1")})), 1)

    def test_package_lock_floors(self) -> None:
        for path in NPM_LOCKS:
            with self.subTest(lockfile=path):
                packages = npm_packages(json.loads(_read(path)))
                self.assertGreater(len(packages), 0)
                self.assertEqual(below_floor(packages), [], f"{path} resolves a package below its security floor; refresh or override it")

    def test_pnpm_lock_floors(self) -> None:
        for path in PNPM_LOCKS:
            with self.subTest(lockfile=path):
                packages = pnpm_packages(_read(path))
                self.assertGreater(len(packages), 0)
                self.assertEqual(below_floor(packages), [], f"{path} resolves a package below its security floor; re-run pnpm import")

    def test_every_listed_lockfile_exists(self) -> None:
        for path in NPM_LOCKS + PNPM_LOCKS:
            self.assertTrue(os.path.exists(path), path)


if __name__ == "__main__":
    unittest.main(argv=sys.argv[:1])
