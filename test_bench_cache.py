"""Regression checks for the cache benchmark. Run from the repository root."""
import csv
import subprocess
import sys
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

import bench_cache as bench


class CacheBenchmarkTests(unittest.TestCase):
    def test_peak_units(self):
        for platform, raw in (("darwin", 1048576), ("linux", 1024)):
            with patch.object(sys, "platform", platform):
                self.assertEqual(bench.rss_bytes(raw), 1048576)
        with self.assertRaises(RuntimeError):
            bench.rss_bytes(0)

    def test_reject_wrong_cache_state(self):
        hit = b"cache exact=true reused=0 checked=0\n"
        miss = b"cache exact=false reused=0 checked=2\n"
        edit = b"cache exact=false reused=1 checked=1\n"
        for case, message in (("cold", hit), ("edit", hit), ("edit", miss),
                              ("hot", edit), ("cold", miss + b"warning\n")):
            with self.subTest(case=case, message=message), self.assertRaises(RuntimeError):
                bench.validate_stats(case, message, 2)

    def test_same_width_edits(self):
        for name in (*bench.EXAMPLES, "chain"):
            before, after = bench.sources(name)
            self.assertNotEqual(before, after)
            self.assertEqual(len(before.encode()), len(after.encode()))
            self.assertEqual(before.count("\n"), after.count("\n"))

    def test_repeated_builds(self):
        with TemporaryDirectory() as tmp:
            path = Path(tmp) / "sample.csv"
            args = [sys.executable, "bench_cache.py", "--runs", "2", "--cases", "points",
                    "--modes", "build", "--csv", str(path)]
            subprocess.run(args, check=True, stdout=subprocess.DEVNULL)
            with path.open(encoding="utf-8", newline="") as f:
                rows = list(csv.DictReader(f))
            self.assertEqual(len(rows), 8)
            for scenario in bench.SCENARIOS:
                trials = [r for r in rows if r["scenario"] == scenario]
                self.assertEqual([r["trial"] for r in trials], ["1", "2"])
                for r in trials:
                    for field in ("elapsed_ns", "peak_rss_bytes", "executable_bytes"):
                        self.assertGreater(int(r[field]), 0)
                    start, end = int(r["cache_before_bytes"]), int(r["cache_after_bytes"])
                    self.assertEqual(start > 0, scenario in ("hot", "edit"))
                    self.assertEqual(end > start, scenario in ("cold", "edit"))
                    self.assertEqual(r["exact"], str(scenario == "hot"))
                    self.assertEqual(int(r["reused"]), int(scenario == "edit"))
            # Protect the previous run if the same command is issued twice.
            saved = path.read_bytes()
            self.assertNotEqual(subprocess.run(args, capture_output=True).returncode, 0)
            self.assertEqual(saved, path.read_bytes())


if __name__ == "__main__":
    unittest.main()
