#!/usr/bin/env python3
"""Exercise the SpiceDB Renovate configuration against isolated, offline fixtures.

Requires a Renovate executable on PATH, or --renovate-bin. No GitHub token,
container runtime, or Python dependencies are required.
"""

import argparse
import copy
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parent.parent
CONFIG = json.loads((ROOT / ".github/renovate.json").read_text())
SOURCE_PATH = Path("internal/data/spicedb_container.go")
SOURCE = (ROOT / SOURCE_PATH).read_text()
DATASOURCE = "kessel-spicedb-sync"
RENOVATE = None


class SpiceDBSyncTests(unittest.TestCase):
    """Use Renovate itself to test extraction, transformation, and upgrade lookup."""

    def test_source_and_update_policy(self):
        datasource = CONFIG["customDatasources"][DATASOURCE]
        self.assertEqual(
            datasource["defaultRegistryUrlTemplate"],
            "https://raw.githubusercontent.com/project-kessel/spicedb/main/SYNC.md",
        )
        rule = next(
            rule for rule in CONFIG["packageRules"]
            if f"custom.{DATASOURCE}" in rule.get("matchDatasources", [])
        )
        self.assertFalse(rule["automerge"])
        self.assertFalse(rule["rollbackPrs"])
        self.assertEqual(rule["schedule"], CONFIG["gomod"]["schedule"])

    def test_version_lookup(self):
        valid = "# VERSIONS SYNCED\n\nTAG: v1.56.2\nCOMMIT_SHA: deadbeef\n"
        cases = [
            ("upgrade", "v1.55.0", valid, "v1.56.2", None),
            ("already current", "v1.56.2", valid, None, None),
            ("no rollback", "v1.57.0", valid, None, None),
            ("major upgrade", "v1.56.2", "TAG: v2.0.0\n", "v2.0.0", None),
            ("CRLF and whitespace", "v1.55.0", "# SYNC\r\n  TAG:   v1.56.2  \r\n", "v1.56.2", None),
            ("missing TAG", "v1.55.0", "COMMIT_SHA: deadbeef\n", None, "Expected exactly one TAG"),
            ("duplicate TAG", "v1.55.0", "TAG: v1.56.2\nTAG: v1.57.0\n", None, "Expected exactly one TAG"),
            ("invalid TAG", "v1.55.0", "TAG: latest\n", None, "Expected a stable"),
            ("prerelease TAG", "v1.55.0", "TAG: v1.56.2-rc.1\n", None, "Expected a stable"),
        ]
        for name, current, sync, expected, warning in cases:
            with self.subTest(name=name), tempfile.TemporaryDirectory(prefix="spicedb-renovate-") as directory:
                workspace = Path(directory)
                (workspace / ".github").mkdir()
                source_path = workspace / SOURCE_PATH
                source_path.parent.mkdir(parents=True)
                config = copy.deepcopy(CONFIG)
                # Only replace the remote source; use the real manager, parser,
                # package rules, and Renovate upgrade selection unchanged.
                config["customDatasources"][DATASOURCE]["defaultRegistryUrlTemplate"] = "file://SYNC.md"
                (workspace / ".github/renovate.json").write_text(json.dumps(config))
                (workspace / "SYNC.md").write_bytes(sync.encode())
                source, count = re.subn(
                    r'(SpicedbVersion\s*=\s*")[^"]+',
                    lambda match: match[1] + current,
                    SOURCE,
                    count=1,
                )
                self.assertEqual(count, 1, "fixture must replace the actual version constant")
                source_path.write_text(source)
                # This decoy must not be treated as another image dependency.
                (source_path.parent / "unrelated.go").write_text(source)
                environment = {
                    **os.environ,
                    "LOG_LEVEL": "debug",
                    "LOG_FORMAT": "json",
                    "RENOVATE_BASE_DIR": str(workspace / "work"),
                    "RENOVATE_CACHE_DIR": str(workspace / "cache"),
                }
                result = subprocess.run(
                    [RENOVATE, "--platform=local", "--dry-run=lookup",
                     "--enabled-managers=custom.regex", "--onboarding=false",
                     "--require-config=required", "--repository-cache=disabled"],
                    cwd=workspace,
                    env=environment,
                    capture_output=True,
                    text=True,
                    timeout=60,
                    check=False,
                )
                output = result.stdout + result.stderr
                self.assertEqual(result.returncode, 0, output)
                records = [json.loads(line) for line in result.stdout.splitlines() if line.startswith("{")]
                lookup = next((record for record in records if record.get("msg") == "packageFiles with updates"), None)
                self.assertIsNotNone(lookup, output)
                dependencies = [
                    dependency
                    for packages in lookup["config"].values()
                    for package in packages
                    for dependency in package["deps"]
                ]
                self.assertEqual(len(dependencies), 1, output)
                dependency = dependencies[0]
                self.assertEqual(dependency["depName"], "project-kessel/spicedb")
                self.assertEqual(dependency["currentValue"], current)
                self.assertEqual(
                    [update["newValue"] for update in dependency["updates"]],
                    [expected] if expected else [],
                    output,
                )
                if warning:
                    self.assertIn(warning, output)
                self.assertEqual(source_path.read_text(), source, "lookup must not modify the pin")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--renovate-bin", default="renovate")
    arguments = parser.parse_args()
    executable = shutil.which(arguments.renovate_bin)
    if executable is None:
        parser.error("Renovate not found; provide --renovate-bin or run through npm exec (see docs/dev-guides/spicedb-test-image-updates.md)")
    RENOVATE = str(Path(executable).resolve())
    unittest.main(argv=[__file__], verbosity=2)
