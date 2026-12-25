"""End-to-end Qiu cache benchmark. Run from the repository root on macOS/Linux."""
import argparse
import csv
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path
from statistics import median
from tempfile import TemporaryDirectory, TemporaryFile
from time import perf_counter_ns


SCENARIOS = ("off", "cold", "hot", "edit")
STATS = re.compile(rb"cache exact=(true|false) reused=(\d+) checked=(\d+)\n")
EXAMPLES = {
    "points": ("println(p.x);", "println(p.y);"),
    "collections": ('"秋浪": 90', '"秋浪": 91'),
    "stdlib": ('"root": String', '"sqrt": String'),
}


def sources(case):
    if case == "chain":
        funcs = [f"int add{i}(int x) {{ return x+1; }}" for i in range(128)]
        calls = [f"v=add{i}(v);" for i in range(128)]
        before = "\n".join(funcs + ["void main(){int v=0;"] + calls + ["println(v);}"])
        old, new = "add64(int x) { return x+1;", "add64(int x) { return x+2;"
    else:
        before = Path(f"examples/{case}.qiu").read_text(encoding="utf-8")
        old, new = EXAMPLES[case]
    if before.count(old) != 1 or len(old.encode()) != len(new.encode()):
        raise ValueError(f"{case}: expected one same-width edit")
    return before, before.replace(old, new)


def rss_bytes(value):
    if value <= 0:
        raise RuntimeError("wait4 did not report peak RSS")
    return value if sys.platform == "darwin" else value * 1024


def measure(command):
    # wait4 returns rusage for this run, unlike cumulative RUSAGE_CHILDREN.
    with TemporaryFile() as log:
        actions = [(os.POSIX_SPAWN_DUP2, log.fileno(), 2)]
        start = perf_counter_ns()
        pid = os.posix_spawn(command[0], command, os.environ, file_actions=actions)
        _, status, usage = os.wait4(pid, 0)
        elapsed = perf_counter_ns() - start
        log.seek(0)
        stderr = log.read()
    code = os.waitstatus_to_exitcode(status)
    if code:
        raise subprocess.CalledProcessError(code, command, stderr=stderr)
    return elapsed, rss_bytes(usage.ru_maxrss), stderr


def validate_stats(scenario, stderr, functions):
    expected = {
        "off": b"",
        "cold": f"cache exact=false reused=0 checked={functions}\n".encode(),
        "hot": b"cache exact=true reused=0 checked=0\n",
        "edit": f"cache exact=false reused={functions-1} checked=1\n".encode(),
    }
    if stderr != expected[scenario]:
        raise RuntimeError(f"{scenario}: expected {expected[scenario]!r}, got {stderr!r}")
    if scenario == "off":
        return False, 0, functions
    exact, reused, checked = STATS.fullmatch(stderr).groups()
    return exact == b"true", int(reused), int(checked)


def cache_bytes(directory):
    return sum(f.stat().st_size for f in directory.rglob("*") if f.is_file())


def reference(ql, src, before, after):
    src.write_text(before, encoding="utf-8")
    original = subprocess.check_output([ql, "run", src])
    src.write_text(after, encoding="utf-8")
    output = subprocess.check_output([ql, "run", src])
    if original == output:
        raise RuntimeError(f"{src}: edit did not change output")
    texts = {mode: subprocess.check_output([ql, mode, src]) for mode in ("emit-ir", "emit-c")}
    return output, texts


def sample(ql, src, seeds, expected, texts, functions, mode, scenario, work):
    cache = work / "cache"
    exe = work / "program"
    if scenario in seeds:
        shutil.copytree(seeds[scenario], cache)
    initial = cache_bytes(cache)
    cmd = [ql, "check" if mode == "check" else "build", str(src)]
    if mode != "check":
        cmd.extend(["-o", str(exe)])
    if mode == "release":
        cmd.append("--release")
    flags = [] if scenario == "off" else ["--cache-dir", str(cache), "--cache-stats"]
    elapsed, rss, stderr = measure(cmd + flags)
    exact, reused, checked = validate_stats(scenario, stderr, functions)
    final = cache_bytes(cache)
    if scenario == "hot" and initial != final:
        raise RuntimeError("hot cache changed size")
    # Verify after timing. Require exact hits so a fallback cannot hide a bad write.
    if flags:
        for emit, baseline in texts.items():
            result = subprocess.run([ql, emit, src, *flags], capture_output=True, check=True)
            validate_stats("hot", result.stderr, functions)
            if result.stdout != baseline:
                raise RuntimeError(f"{src}: {emit} differs from uncached output")
    if mode != "check" and subprocess.check_output([exe]) != expected:
        raise RuntimeError(f"{src}: executable output differs from uncached output")
    return dict(elapsed_ns=elapsed, peak_rss_bytes=rss, exact=exact, reused=reused,
                checked=checked, executable_bytes=exe.stat().st_size if exe.exists() else 0,
                cache_before_bytes=initial, cache_after_bytes=final)


def benchmark(ql, root, case, modes, runs):
    before, after = sources(case)
    src = root / (case + ".qiu")
    expected, texts = reference(ql, src, before, after)
    # Seed once per input. Every trial gets a private copy so an edit
    # can never become an exact hit from a previous iteration.
    seeds = {}
    for scenario, source in (("edit", before), ("hot", after)):
        src.write_text(source, encoding="utf-8")
        seeds[scenario] = root / f"{case}-{scenario}"
        subprocess.run([ql, "cache", "store", seeds[scenario], src], check=True)
    functions = sum(line.startswith(b"func ") for line in texts["emit-ir"].splitlines())
    if functions < 2:
        raise RuntimeError("missing IR functions")
    for mode in modes:
        rows = []
        for i in range(runs + 1):
            shift = i % len(SCENARIOS)
            for scenario in SCENARIOS[shift:] + SCENARIOS[:shift]:
                with TemporaryDirectory(dir=root) as tmp:
                    data = sample(ql, src, seeds, expected, texts, functions,
                                  mode, scenario, Path(tmp))
                if i:  # discard a full warmup cycle
                    rows.append(dict(case=case, mode=mode, scenario=scenario, trial=i, **data))
        for scenario in SCENARIOS:
            group = [row for row in rows if row["scenario"] == scenario]
            ms = median(row["elapsed_ns"] for row in group) / 1e6
            peak = max(row["peak_rss_bytes"] for row in group) / 2**20
            exe = median(row["executable_bytes"] for row in group)
            disk = median(row["cache_after_bytes"] for row in group)
            print(f"{case:12} {mode:8} {scenario:5} {ms:9.2f} {peak:9.2f} {exe:10.0f} {disk:10.0f}",
                  flush=True)
        yield from rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--runs", type=int, default=7)
    parser.add_argument("--cases", nargs="+", choices=[*EXAMPLES, "chain"],
                        default=[*EXAMPLES, "chain"])
    parser.add_argument("--modes", nargs="+", choices=["check", "build", "release"],
                        default=["check", "build"])
    parser.add_argument("--csv", type=Path, help="write all measured trials to a new file")
    args = parser.parse_args()
    if sys.platform not in ("darwin", "linux") or args.runs < 1:
        parser.error("requires macOS or Linux and --runs >= 1")
    if args.csv and args.csv.exists():
        parser.error("CSV already exists, choose a new path")
    with TemporaryDirectory() as tmp:
        root = Path(tmp)
        ql = str(root / "ql")
        subprocess.run(["go", "build", "-o", ql, "."], check=True)
        print("case         mode     cache median_ms   max_MiB  exe_bytes cache_bytes")
        rows = [r for case in args.cases for r in benchmark(ql, root, case, args.modes, args.runs)]
    if args.csv:
        with args.csv.open("x", newline="", encoding="utf-8") as f:
            writer = csv.DictWriter(f, fieldnames=rows[0].keys(), lineterminator="\n")
            writer.writeheader()
            writer.writerows(rows)


if __name__ == "__main__":
    main()
