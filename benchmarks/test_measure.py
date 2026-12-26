"""Regression checks for the optional benchmark tools, using only tiny inputs."""
import csv
import io
from pathlib import Path
import subprocess
import tempfile
import unittest

import measure


class Benchmarks(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        work = tempfile.TemporaryDirectory()
        cls.addClassCleanup(work.cleanup)
        cls.work = Path(work.name)
        cls.compiler = measure.default_compiler()
        cls.report = cls.work / "report"
        subprocess.run([cls.compiler, "build", "benchmarks/report.qiu", "-o", cls.report],
                       cwd=measure.ROOT, check=True)

    def test_sample(self):
        elapsed, rss, size = measure.measure(self.compiler, "emit-exe", measure.SOURCES[0], self.work)
        self.assertGreater(elapsed, 0)
        self.assertGreater(rss, 0)
        self.assertEqual(size, (self.work / "program").stat().st_size)

    def test_compile_failure(self):
        with self.assertRaises(RuntimeError):
            measure.measure(self.compiler, "check", str(self.work / "absent.qiu"), self.work)

    def test_timeout(self):
        slow = self.work / "slow"
        slow.write_text("#!/bin/sh\nexec sleep 10\n")
        slow.chmod(0o700)
        with self.assertRaises(TimeoutError):
            measure.measure(slow, "check", "unused", self.work, timeout=1)

    def setUp(self):
        self.rows = [["rev", "host", "digest", "check", "hello.qiu", n, ms * 1000000,
                      (n + 1) * 1048576, 0] for n, ms in enumerate([99, 4, 1, 5, 2, 3])]

    def summarize(self):
        data = io.StringIO()
        writer = csv.writer(data, lineterminator="\n")
        writer.writerow(measure.HEADER)
        writer.writerows(self.rows)
        samples = self.work / "samples.csv"
        samples.write_text(data.getvalue())
        return subprocess.run([self.report, samples], capture_output=True, text=True)

    def test_summary(self):
        result = self.summarize()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("| 99.000 | 3.000 | 6.0 | — |", result.stdout)

    def test_reject_invalid_samples(self):
        for index, value in [(0, "other"), (2, "other"), (5, 3), (6, -1), (7, "bad"), (8, 1)]:
            with self.subTest(index=index):
                old = self.rows[4][index]
                self.rows[4][index] = value
                self.assertNotEqual(self.summarize().returncode, 0)
                self.rows[4][index] = old
        self.rows.pop()
        self.assertNotEqual(self.summarize().returncode, 0)


if __name__ == "__main__":
    unittest.main()
