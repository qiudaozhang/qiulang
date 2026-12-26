"""Compare end-to-end ql test peak RSS with byte-exact 1 and 64 MiB logs."""
import argparse
import csv
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile

from measure import ROOT, host_name


def sample(compiler, work, mib):
    # One 16 KiB record per println including the newline.
    lines = mib * 64
    source = work / "volume_test.qiu"
    source.write_text(f'''import std.test;
void testVolume() {{
    String x = "x";
    while (x.byteLength < 16384) {{ x = x + x; }}
    String line = x.byteSlice(0, 16383);
    int i = 0;
    while (i < {lines}) {{ println(line); i = i + 1; }}
    fail("end");
}}
void testNext() {{}}
''')
    with tempfile.TemporaryFile() as log, tempfile.TemporaryFile() as err:
        with subprocess.Popen([compiler, "test", source], cwd=ROOT, stdout=log, stderr=err) as proc:
            _, status, usage = os.wait4(proc.pid, 0)
            proc.returncode = os.waitstatus_to_exitcode(status)
        err.seek(0)
        if proc.returncode != 1 or err.read(1):
            err.seek(0)
            raise RuntimeError(f"unexpected status {proc.returncode}: {err.read(1024)!r}")
        log.seek(0)
        if log.readline(64) != b"FAIL testVolume\n":
            raise RuntimeError("incorrect header")
        record = b"  " + b"x" * 16383 + b"\n"
        for i in range(lines):
            if log.read(len(record)) != record:
                raise RuntimeError(f"incorrect record {i}")
        if log.read(128) != b"  end\nPASS testNext\n1 passed, 1 failed\n":
            raise RuntimeError("incorrect trailer")
    return usage.ru_maxrss * (1024 if sys.platform == "linux" else 1)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("compiler", type=Path, nargs="+")
    args = parser.parse_args()
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["host", "compiler_sha256", "log_mib", "peak_rss_bytes"])
    with tempfile.TemporaryDirectory(prefix="qiu-logs-") as tmp:
        for compiler in args.compiler:
            digest = hashlib.sha256(compiler.read_bytes()).hexdigest()
            for mib in (1, 64):
                writer.writerow([host_name(), digest, mib, sample(compiler.resolve(), Path(tmp), mib)])
                sys.stdout.flush()


if __name__ == "__main__":
    main()
