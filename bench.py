"""Run after go build -o ql . from repository root."""
from pathlib import Path
from statistics import median
from subprocess import run, DEVNULL, check_output
from tempfile import TemporaryDirectory
from time import perf_counter_ns


def measure(args):
    times = []
    for _ in range(11):
        start = perf_counter_ns()
        run(args, check=True, stdout=DEVNULL)
        times.append((perf_counter_ns() - start) / 1e6)
    print(args[1:], f"{median(times[1:]):.2f} ms")


with TemporaryDirectory() as tmp:
    exe = Path(tmp) / "points"
    src = "examples/points.qiu"
    measure(["./ql", "check", src])
    build = ["./ql", "build", src, "-o", str(exe)]
    measure(build)
    measure(build + ["--release"])
    print(exe.stat().st_size, "bytes")
    assert check_output([exe]).decode() == "原点保持不变\n10\n"
