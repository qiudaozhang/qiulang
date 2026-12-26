"""Optional host-side measurements for the self-hosted Qiu compiler."""
import argparse
import csv
import hashlib
import os
from pathlib import Path
import platform
import signal
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
SOURCES = ("examples/hello.qiu", "examples/modules/main.qiu", "compiler/cli_dump.qiu")
CASES = [(mode, src) for src in SOURCES for mode in ("check", "emit-ir", "emit-exe")]
CASES.append(("test", "compiler/cli_test.qiu"))


HEADER = ["revision", "host", "compiler_sha256", "mode", "source", "run",
          "elapsed_ns", "peak_rss_bytes", "artifact_bytes"]


def host_name():
    arch = {"aarch64": "arm64", "x86_64": "amd64"}.get(platform.machine(), platform.machine())
    return f"{sys.platform}-{arch}"


def default_compiler():
    return ROOT / "bootstrap" / f"ql-{host_name()}"


def timed_out(signum, frame):
    raise TimeoutError("sample exceeded the time limit")


def measure(compiler, mode, source, work, timeout=0):
    stdout, stderr, exe = (work / name for name in ("stdout", "stderr", "program"))
    args = [str(compiler), mode, source]
    if mode == "emit-exe":
        if exe.exists():
            exe.unlink()
        args += ["-o", str(exe)]
    with stdout.open("wb") as out, stderr.open("wb") as err:
        start = time.monotonic_ns()
        with subprocess.Popen(args, cwd=ROOT, stdout=out, stderr=err) as proc:
            if timeout:
                previous = signal.signal(signal.SIGALRM, timed_out)
            try:
                signal.alarm(timeout)
                _, status, usage = os.wait4(proc.pid, 0)
            except TimeoutError:
                proc.kill()
                raise
            finally:
                signal.alarm(0)
                if timeout:
                    signal.signal(signal.SIGALRM, previous)
            elapsed = time.monotonic_ns() - start
            proc.returncode = os.waitstatus_to_exitcode(status)
    if proc.returncode or stderr.stat().st_size:
        raise RuntimeError(f"{args} exited {proc.returncode}: {stderr.read_text(errors='replace')}")
    if mode == "test":
        lines = stdout.read_bytes().splitlines()
        if len(lines) < 2 or lines[-1] != f"{len(lines) - 1} passed, 0 failed".encode():
            raise RuntimeError("unexpected CLI test summary")
    artifact = exe if mode == "emit-exe" else stdout
    size = artifact.stat().st_size
    if mode in ("emit-exe", "emit-ir") and not size:
        raise RuntimeError(f"empty output for {args}")
    rss = usage.ru_maxrss * (1024 if sys.platform == "linux" else 1)
    return elapsed, rss, size if mode in ("emit-exe", "emit-ir") else 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path)
    parser.add_argument("--case", choices=["all", "examples", "compiler", "test"], default="all")
    parser.add_argument("--timeout", type=int, default=300, help="seconds per sample, 0 disables")
    opts = parser.parse_args()
    if not 0 <= opts.timeout <= 2147483647:
        parser.error("timeout out of range")
    host = host_name()
    if host not in ("darwin-arm64", "linux-arm64", "linux-amd64"):
        parser.error(f"unsupported host: {host}")
    compiler = (opts.compiler or default_compiler()).resolve()
    digest = hashlib.sha256(compiler.read_bytes()).hexdigest()
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(HEADER)
    with tempfile.TemporaryDirectory(prefix="qiu-bench-") as tmp:
        for mode, src in CASES:
            group = "test" if mode == "test" else src.split("/")[0]
            if opts.case not in ("all", group):
                continue
            for run in range(6):
                print(mode, src, run, file=sys.stderr, flush=True)
                result = measure(compiler, mode, src, Path(tmp), opts.timeout)
                writer.writerow([revision, host, digest, mode, src, run, *result])
                sys.stdout.flush()


if __name__ == "__main__":
    main()
