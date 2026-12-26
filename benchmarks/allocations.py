"""Profile a development compiler on a fixed source tree."""
import argparse
import csv
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

from measure import ROOT, host_name

BUCKETS = ["b0_32", "b33_64", "b65_256", "b257_1024", "b1025_plus"]
FIELDS = ["allocations", "retains", "live", "peak", "live_bytes", "peak_bytes", *BUCKETS]


def sample(compiler, root, mode, source):
    env = dict(os.environ, QIU_MEMORY_TEST="profile")
    with tempfile.TemporaryFile() as err:
        start = time.monotonic_ns()
        with subprocess.Popen([compiler, mode, source], cwd=root, env=env,
                              stdout=subprocess.DEVNULL, stderr=err) as proc:
            _, status, usage = os.wait4(proc.pid, 0)
            proc.returncode = os.waitstatus_to_exitcode(status)
        elapsed = time.monotonic_ns() - start
        err.seek(0)
        line = err.read().decode()
    if proc.returncode or len(line.splitlines()) != 1:
        raise RuntimeError(f"{source} exited {proc.returncode}: {line}")
    stats = dict(item.split("=") for item in line.split())
    if list(stats) != FIELDS:
        raise RuntimeError(f"unexpected profile: {line}")
    counts = {key: int(value) for key, value in stats.items()}
    if (counts["live"] or counts["live_bytes"] or
            sum(counts[key] for key in BUCKETS) != counts["allocations"]):
        raise RuntimeError(f"inconsistent profile: {line}")
    rss = usage.ru_maxrss * (1024 if sys.platform == "linux" else 1)
    return [elapsed, rss, *counts.values()]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("compiler", type=Path)
    parser.add_argument("--root", type=Path, default=ROOT)
    opts = parser.parse_args()
    compiler = opts.compiler.resolve()
    with tempfile.TemporaryDirectory() as folder:
        exe = Path(folder) / "buckets"
        subprocess.run([compiler, "build", ROOT / "benchmarks/buckets.qiu", "-o", exe],
                       check=True, cwd=ROOT)
        for mode, suffix in [(None, None), ("1", ""), ("profile",
                " live_bytes=0 peak_bytes=32768 b0_32=1 b33_64=2 b65_256=2 b257_1024=2 b1025_plus=2")]:
            env = os.environ.copy()
            env.pop("QIU_MEMORY_TEST", None)
            if mode:
                env["QIU_MEMORY_TEST"] = mode
            result = subprocess.run([exe], env=env, text=True, capture_output=True, check=True)
            expected = "" if suffix is None else f"allocations=9 retains=0 live=0 peak=1{suffix}\n"
            if result.stderr != expected or result.stdout != "4\n5\n8\n9\n32\n33\n128\n129\n4096\n":
                raise RuntimeError(f"bucket regression: {result}")
    digest = hashlib.sha256(compiler.read_bytes()).hexdigest()
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["host", "compiler_sha256", "mode", "source", "elapsed_ns",
                     "peak_rss_bytes", *FIELDS])
    for mode, source in [("check", "examples/hello.qiu"), ("check", "compiler/cli_dump.qiu"),
                         ("test", "compiler/cli_test.qiu")]:
        writer.writerow([host_name(), digest, mode, source,
                         *sample(compiler, opts.root, mode, source)])
        sys.stdout.flush()


if __name__ == "__main__":
    main()
