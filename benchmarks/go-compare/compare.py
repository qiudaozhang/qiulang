#!/usr/bin/env python3
"""Compare Qiu and Go on compile, build, runtime speed and runtime resources.

Measures equivalent single-file programs from benchmarks/go-compare/{qiu,go}
on the host machine. Run from anywhere; paths are resolved from this file.
Requires Python 3.9+, a Go toolchain, and a Qiu compiler.
"""
import argparse
import csv
import hashlib
import os
import platform
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
HERE = Path(__file__).resolve().parent
QIU_SRC = HERE / "qiu"
GO_SRC = HERE / "go"

# (name, description, scale)
WORKLOADS = [
    ("hello", "启动并输出一行文本", "1 次"),
    ("loop", "整数数组读写", "5,000 万轮"),
    ("fib", "递归调用", "fib(38)"),
    ("strings", "trim/split/join/替换/解析整数", "10 万轮"),
    ("collections", "List 追加、Map 写入和查找", "50 万元素"),
    ("objects", "动态字符串构造与类复制", "200 万轮"),
    ("json", "JSON 校验、字段提取、整数解析", "2 万轮"),
]

HEADER = [
    "revision", "host", "go_version", "compiler_sha256",
    "kind", "workload", "tool", "round", "elapsed_ns", "cpu_ns",
    "peak_rss_bytes", "artifact_bytes", "status",
]

CLEAN_ENV_KEYS = (
    "QIU_MEMORY_TEST", "QIU_TEST_LIMIT", "QIU_IO_FAULT",
    "GOGC", "GOMEMLIMIT", "GOMAXPROCS", "GOFLAGS",
)

RUNTIME_ROUNDS = 15
BUILD_ROUNDS = 5
SYNTH_ROUNDS = 5
COLD_ROUNDS = 3


def host_name():
    arch = {"aarch64": "arm64", "x86_64": "amd64"}.get(platform.machine(), platform.machine())
    return f"{sys.platform}-{arch}"


def default_compiler():
    return ROOT / "bootstrap" / f"ql-{host_name()}"


def base_env():
    env = os.environ.copy()
    for key in CLEAN_ENV_KEYS:
        env.pop(key, None)
    return env


def sha256(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def git_revision():
    try:
        return subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=ROOT, text=True, stderr=subprocess.DEVNULL
        ).strip()
    except (OSError, subprocess.CalledProcessError):
        return "unknown"


class Sample:
    __slots__ = ("elapsed_ns", "cpu_ns", "rss_bytes", "code", "stdout", "stderr")

    def __init__(self, elapsed_ns, cpu_ns, rss_bytes, code, stdout, stderr):
        self.elapsed_ns = elapsed_ns
        self.cpu_ns = cpu_ns
        self.rss_bytes = rss_bytes
        self.code = code
        self.stdout = stdout
        self.stderr = stderr


def run_measured(args, cwd=ROOT, env=None, capture=False):
    """Run one child; measure wall time and wait4 rusage without pipes."""
    if capture:
        out_file = tempfile.TemporaryFile()
        err_file = tempfile.TemporaryFile()
    else:
        out_file = subprocess.DEVNULL
        err_file = subprocess.DEVNULL
    start = time.monotonic_ns()
    try:
        proc = subprocess.Popen(
            [str(arg) for arg in args], cwd=str(cwd), env=env,
            stdout=out_file, stderr=err_file,
        )
        _, status, usage = os.wait4(proc.pid, 0)
        elapsed = time.monotonic_ns() - start
        code = os.waitstatus_to_exitcode(status)
        proc.returncode = code
        if capture:
            out_file.seek(0)
            err_file.seek(0)
            stdout = out_file.read()
            stderr = err_file.read()
        else:
            stdout = stderr = b""
    finally:
        if capture:
            out_file.close()
            err_file.close()
    rss = usage.ru_maxrss * (1024 if sys.platform.startswith("linux") else 1)
    cpu = int((usage.ru_utime + usage.ru_stime) * 1_000_000_000)
    return Sample(elapsed, cpu, rss, code, stdout, stderr)


def fmt_ms(ns):
    return f"{ns / 1_000_000:.2f}"


def fmt_mib(value):
    return f"{value / 1048576:.2f}"


def fmt_ratio(qiu, go):
    if go <= 0:
        return "—"
    return f"{qiu / go:.2f}×"


class Recorder:
    def __init__(self, metadata):
        self.metadata = metadata
        self.rows = []

    def add(self, kind, workload, tool, round_index, sample, artifact_bytes=0):
        row = dict(self.metadata)
        row.update({
            "kind": kind,
            "workload": workload,
            "tool": tool,
            "round": round_index,
            "elapsed_ns": sample.elapsed_ns,
            "cpu_ns": sample.cpu_ns,
            "peak_rss_bytes": sample.rss_bytes,
            "artifact_bytes": artifact_bytes,
            "status": sample.code,
        })
        self.rows.append(row)

    def write(self, path):
        with Path(path).open("w", newline="") as handle:
            writer = csv.DictWriter(handle, fieldnames=HEADER, lineterminator="\n")
            writer.writeheader()
            writer.writerows(self.rows)


def require_ok(sample, args, context):
    if sample.code != 0:
        raise RuntimeError(
            f"{context}: {' '.join(str(a) for a in args)} exited {sample.code}\n"
            f"{sample.stderr.decode(errors='replace')}"
        )


def build_runtime_binaries(compiler, go_bin, work, env, rec):
    """Build the initial runtime binaries and measure small-program build times."""
    bin_dir = work / "bin"
    build_dir = work / "builds"
    bin_dir.mkdir()
    build_dir.mkdir()
    artifacts = {}
    build_rows = {name: {"qiu": [], "go": []} for name, _, _ in WORKLOADS}

    def qiu_cmd(name, out):
        return [compiler, "build", QIU_SRC / f"{name}.qiu", "-o", out]

    def go_cmd(name, out):
        return [go_bin, "build", "-o", out, f"{name}.go"]

    for name, _, _ in WORKLOADS:
        q_exe = bin_dir / f"{name}-qiu"
        g_exe = bin_dir / f"{name}-go"
        sample = run_measured(qiu_cmd(name, q_exe), cwd=ROOT, env=env, capture=True)
        require_ok(sample, qiu_cmd(name, q_exe), "build qiu runtime program")
        sample = run_measured(go_cmd(name, g_exe), cwd=GO_SRC, env=env, capture=True)
        require_ok(sample, go_cmd(name, g_exe), "build go runtime program")
        artifacts[name] = {
            "qiu": (q_exe, q_exe.stat().st_size),
            "go": (g_exe, g_exe.stat().st_size),
        }

        # Build speed: fresh output path each round; Go keeps its build cache warm.
        for impl in ("qiu", "go"):
            if impl == "qiu":
                make_cmd = qiu_cmd
                cwd = ROOT
            else:
                make_cmd = go_cmd
                cwd = GO_SRC
            warm_out = build_dir / f"{name}-{impl}-warm"
            sample = run_measured(make_cmd(name, warm_out), cwd=cwd, env=env, capture=True)
            require_ok(sample, make_cmd(name, warm_out), f"{impl} build warmup")
            warm_out.unlink(missing_ok=True)
            for r in range(1, BUILD_ROUNDS + 1):
                out = build_dir / f"{name}-{impl}-{r}"
                out.unlink(missing_ok=True)
                sample = run_measured(make_cmd(name, out), cwd=cwd, env=env, capture=True)
                require_ok(sample, make_cmd(name, out), f"{impl} build {name}")
                size = out.stat().st_size
                if size <= 0:
                    raise RuntimeError(f"empty build artifact for {impl}/{name}")
                rec.add("build", name, f"{impl}-build-warm", r, sample, size)
                build_rows[name][impl].append((sample, size))
                out.unlink(missing_ok=True)
    return artifacts, build_rows


def measure_runtime(artifacts, env, rec):
    """Verify outputs, discard warmup runs, then time interleaved rounds."""
    runtime = {}
    for name, _, _ in WORKLOADS:
        q_exe, q_size = artifacts[name]["qiu"]
        g_exe, g_size = artifacts[name]["go"]

        q_check = run_measured([q_exe], cwd=ROOT, env=env, capture=True)
        g_check = run_measured([g_exe], cwd=ROOT, env=env, capture=True)
        require_ok(q_check, [q_exe], "run qiu program")
        require_ok(g_check, [g_exe], "run go program")
        if q_check.stderr or g_check.stderr:
            raise RuntimeError(f"{name}: unexpected stderr output")
        if q_check.stdout != g_check.stdout:
            raise RuntimeError(
                f"{name}: output mismatch\nQiu: {q_check.stdout!r}\nGo:  {g_check.stdout!r}"
            )

        # First invocation on a freshly written Mach-O may incur system
        # verification; both implementations get two untimed warmups.
        for exe in (q_exe, g_exe):
            for _ in range(2):
                warm = run_measured([exe], cwd=ROOT, env=env, capture=False)
                require_ok(warm, [exe], f"warmup {name}")

        samples = {"qiu": [], "go": []}
        for r in range(1, RUNTIME_ROUNDS + 1):
            order = ("qiu", "go") if r % 2 == 1 else ("go", "qiu")
            for impl in order:
                exe, size = artifacts[name][impl]
                sample = run_measured([exe], cwd=ROOT, env=env, capture=False)
                require_ok(sample, [exe], f"runtime {impl}/{name}")
                rec.add("runtime", name, impl, r, sample, size)
                samples[impl].append(sample)
        runtime[name] = {
            "qiu_ms": statistics.median(s.elapsed_ns for s in samples["qiu"]) / 1_000_000,
            "go_ms": statistics.median(s.elapsed_ns for s in samples["go"]) / 1_000_000,
            "qiu_rss": max(s.rss_bytes for s in samples["qiu"]),
            "go_rss": max(s.rss_bytes for s in samples["go"]),
            "qiu_size": q_size,
            "go_size": g_size,
            "output": q_check.stdout.decode().strip(),
        }
    return runtime


def generate_synthetic(directory, functions):
    qiu = ["// Synthetic compiler benchmark\n"]
    go = ["// Synthetic compiler benchmark\npackage main\n"]
    for k in range(functions):
        qiu.append(f"""int f{k}(int x) {{
    int a = x + {k};
    int b = a * 3;
    int i = 0;
    while (i < 4) {{
        b = b + a - i;
        if (b > 100000) {{ b = b / 2; }} else {{ b = b + 1; }}
        i = i + 1;
    }}
    return b;
}}
""")
        go.append(f"""func f{k}(x int) int {{
\ta := x + {k}
\tb := a * 3
\tfor i := 0; i < 4; i++ {{
\t\tb = b + a - i
\t\tif b > 100000 {{
\t\t\tb = b / 2
\t\t}} else {{
\t\t\tb = b + 1
\t\t}}
\t}}
\treturn b
}}
""")
    qiu.append("void main() {\n    int total = 0;\n")
    go.append("func main() {\n\ttotal := 0\n")
    for k in range(functions):
        qiu.append(f"    total = total + f{k}({k % 7});\n")
        go.append(f"\ttotal += f{k}({k % 7})\n")
    qiu.append("    println(total);\n}\n")
    # Go builtin println writes to stderr, which lets `go tool compile` run
    # without an import configuration for fmt.
    go.append("\tprintln(total)\n}\n")
    qiu_path = directory / "synth.qiu"
    go_path = directory / "synth.go"
    qiu_path.write_text("".join(qiu))
    go_path.write_text("".join(go))
    return qiu_path, go_path


def measure_synthetic(compiler, go_bin, work, env, rec, functions):
    """Measure front-end, compilation to object, warm build and empty-cache build."""
    synth_dir = work / "synth"
    synth_dir.mkdir()
    qiu_path, go_path = generate_synthetic(synth_dir, functions)
    out_dir = synth_dir / "out"
    out_dir.mkdir()
    result = {
        "functions": functions,
        "qiu_source": qiu_path.stat().st_size,
        "go_source": go_path.stat().st_size,
        "build_artifact": {},
    }
    phases = {
        "qiu-check": {"tool": "qiu-check", "rounds": SYNTH_ROUNDS, "samples": [], "sizes": []},
        "qiu-emit-obj": {"tool": "qiu-emit-obj", "rounds": SYNTH_ROUNDS, "samples": [], "sizes": []},
        "qiu-build": {"tool": "qiu-build", "rounds": SYNTH_ROUNDS, "samples": [], "sizes": []},
        "go-vet": {"tool": "go-vet", "rounds": SYNTH_ROUNDS, "samples": [], "sizes": []},
        "go-compile": {"tool": "go-compile", "rounds": SYNTH_ROUNDS, "samples": [], "sizes": []},
        "go-build-warm": {"tool": "go-build-warm", "rounds": SYNTH_ROUNDS, "samples": [], "sizes": []},
        "go-vet-cold": {"tool": "go-vet-cold", "rounds": COLD_ROUNDS, "samples": [], "sizes": [], "cold": True},
        "go-build-cold": {"tool": "go-build-cold", "rounds": COLD_ROUNDS, "samples": [], "sizes": [], "cold": True},
    }

    def make_cmd(key, out):
        if key == "qiu-check":
            return [compiler, "check", qiu_path], ROOT
        if key == "qiu-emit-obj":
            return [compiler, "emit-obj", qiu_path, "-o", out], ROOT
        if key == "qiu-build":
            return [compiler, "build", qiu_path, "-o", out], ROOT
        if key in ("go-vet", "go-vet-cold"):
            return [go_bin, "vet", "synth.go"], synth_dir
        if key == "go-compile":
            return [go_bin, "tool", "compile", "-o", out, "synth.go"], synth_dir
        if key in ("go-build-warm", "go-build-cold"):
            return [go_bin, "build", "-o", out, "synth.go"], synth_dir
        raise AssertionError(key)

    # Build and verify both executables once before timing.
    q_verify = out_dir / "verify-qiu"
    g_verify = out_dir / "verify-go"
    args, cwd = make_cmd("qiu-build", q_verify)
    sample = run_measured(args, cwd=cwd, env=env, capture=True)
    require_ok(sample, args, "build synthetic qiu")
    args, cwd = make_cmd("go-build-warm", g_verify)
    sample = run_measured(args, cwd=cwd, env=env, capture=True)
    require_ok(sample, args, "build synthetic go")
    q_run = run_measured([q_verify], cwd=ROOT, env=env, capture=True)
    g_run = run_measured([g_verify], cwd=ROOT, env=env, capture=True)
    require_ok(q_run, [q_verify], "run synthetic qiu")
    require_ok(g_run, [g_verify], "run synthetic go")
    if q_run.stderr or g_run.stdout or q_run.stdout != g_run.stderr:
        raise RuntimeError(
            "synthetic output mismatch\n"
            f"Qiu stdout={q_run.stdout!r} stderr={q_run.stderr!r}\n"
            f"Go stdout={g_run.stdout!r} stderr={g_run.stderr!r}"
        )
    result["output"] = q_run.stdout.decode().strip()
    q_verify.unlink(missing_ok=True)
    g_verify.unlink(missing_ok=True)

    for key, info in phases.items():
        # Warmup for everything except cold-cache phases.
        if not info.get("cold"):
            warm_out = out_dir / f"warm-{key}"
            args, cwd = make_cmd(key, warm_out)
            sample = run_measured(args, cwd=cwd, env=env, capture=True)
            require_ok(sample, args, f"warmup {key}")
            if warm_out.exists():
                warm_out.unlink()
        for r in range(1, info["rounds"] + 1):
            out = out_dir / f"{key}-{r}"
            out.unlink(missing_ok=True)
            run_env = env
            cache_dir = None
            if info.get("cold"):
                cache_dir = synth_dir / f"gocache-{key}-{r}"
                run_env = dict(env)
                run_env["GOCACHE"] = str(cache_dir)
            args, cwd = make_cmd(key, out)
            sample = run_measured(args, cwd=cwd, env=run_env, capture=True)
            require_ok(sample, args, key)
            artifact = 0
            if key in ("qiu-emit-obj", "qiu-build", "go-compile", "go-build-warm", "go-build-cold"):
                if not out.exists():
                    raise RuntimeError(f"{key}: missing artifact {out}")
                artifact = out.stat().st_size
            if key in ("qiu-build", "go-build-warm"):
                result["build_artifact"][key] = artifact
            rec.add("synth", f"{functions}-functions", info["tool"], r, sample, artifact)
            info["samples"].append(sample)
            info["sizes"].append(artifact)
            out.unlink(missing_ok=True)
            if cache_dir is not None:
                shutil.rmtree(cache_dir, ignore_errors=True)
    for key, info in phases.items():
        samples = info["samples"]
        result[key] = {
            "ms": statistics.median(s.elapsed_ns for s in samples) / 1_000_000,
            "rss": max(s.rss_bytes for s in samples),
            "size": max(info["sizes"]) if info["sizes"] else 0,
        }
    return result


def print_report(meta, runtime, build_rows, synth):
    print(f"主机: {meta['host']}  Go: {meta['go_version']}  "
          f"Qiu 编译器 SHA-256: {meta['compiler_sha256'][:16]}…  "
          f"源码: {meta['revision'][:12]}")
    print(f"计时: 运行中位数取 {RUNTIME_ROUNDS} 轮（丢弃 1 次校验和 2 次预热）；"
          f"构建取 {BUILD_ROUNDS} 轮；合成源码取 {SYNTH_ROUNDS} 轮，冷缓存取 {COLD_ROUNDS} 轮。")
    print()

    print("## 运行速度与资源")
    print()
    print("| 用例 | 计算量 | Qiu ms | Go ms | Qiu/Go | Qiu 峰值 RSS MiB | Go 峰值 RSS MiB | Qiu 产物 B | Go 产物 B |")
    print("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for name, desc, scale in WORKLOADS:
        item = runtime[name]
        print(
            f"| `{name}` | {desc}（{scale}） | {item['qiu_ms']:.2f} | {item['go_ms']:.2f} | "
            f"{fmt_ratio(item['qiu_ms'], item['go_ms'])} | {fmt_mib(item['qiu_rss'])} | "
            f"{fmt_mib(item['go_rss'])} | {item['qiu_size']:,} | {item['go_size']:,} |"
        )
    print()

    print("## 小型程序构建（Go 使用热构建缓存）")
    print()
    print("| 用例 | Qiu 构建 ms | Go 构建 ms | Qiu/Go | Qiu 产物 B | Go 产物 B |")
    print("| --- | ---: | ---: | ---: | ---: | ---: |")
    for name, _, _ in WORKLOADS:
        qiu_samples = build_rows[name]["qiu"]
        go_samples = build_rows[name]["go"]
        qiu_ms = statistics.median(s.elapsed_ns for s, _ in qiu_samples) / 1_000_000
        go_ms = statistics.median(s.elapsed_ns for s, _ in go_samples) / 1_000_000
        qiu_size = qiu_samples[-1][1]
        go_size = go_samples[-1][1]
        print(
            f"| `{name}` | {qiu_ms:.2f} | {go_ms:.2f} | {fmt_ratio(qiu_ms, go_ms)} | "
            f"{qiu_size:,} | {go_size:,} |"
        )
    print()

    print(f"## 合成源码编译与构建（{synth['functions']} 个函数）")
    print()
    print(f"源码大小: Qiu {synth['qiu_source']:,} 字节，Go {synth['go_source']:,} 字节；"
          f"运行输出: `{synth['output']}`。")
    print()
    print("| 阶段 | Qiu 命令 | Qiu ms | Go 命令 | Go ms | Qiu/Go | Qiu 峰值 RSS MiB | Go 峰值 RSS MiB | Qiu 产物 B | Go 产物 B |")
    print("| --- | --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |")
    rows = [
        ("检查（参考）", "qiu-check", "`ql check`", "go-vet", "`go vet`（热缓存）"),
        ("编译到目标文件", "qiu-emit-obj", "`ql emit-obj`", "go-compile", "`go tool compile`"),
        ("热缓存构建", "qiu-build", "`ql build`", "go-build-warm", "`go build`"),
        ("空缓存构建", "qiu-build", "`ql build`", "go-build-cold", "`go build`（空 GOCACHE）"),
        ("冷缓存检查（参考）", "qiu-check", "`ql check`", "go-vet-cold", "`go vet`（空 GOCACHE）"),
    ]
    for label, qkey, qcmd, gkey, gcmd in rows:
        q = synth[qkey]
        g = synth[gkey]
        print(
            f"| {label} | {qcmd} | {q['ms']:.2f} | {gcmd} | {g['ms']:.2f} | "
            f"{fmt_ratio(q['ms'], g['ms'])} | {fmt_mib(q['rss'])} | {fmt_mib(g['rss'])} | "
            f"{q['size'] or '—'} | {g['size'] or '—'} |"
        )
    print()
    print("注: `go vet` 热缓存会复用分析缓存，不能代表完整前端速度；"
          "它的空 GOCACHE 版本通常还包含首次构建标准库和工具链缓存。"
          "`ql build` 不使用缓存，所以 Qiu 在热/空缓存两行是同一组样本。")


def main():
    global RUNTIME_ROUNDS, BUILD_ROUNDS, SYNTH_ROUNDS, COLD_ROUNDS
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, help="Qiu compiler (default: bootstrap/ql-<host>)")
    parser.add_argument("--go", default="go", help="Go executable (default: go)")
    parser.add_argument("--rounds", type=int, default=15, help="runtime rounds (default: 15)")
    parser.add_argument("--build-rounds", type=int, default=5, help="small build rounds (default: 5)")
    parser.add_argument("--synth-rounds", type=int, default=5, help="synthetic timed rounds (default: 5)")
    parser.add_argument("--cold-rounds", type=int, default=3, help="empty GOCACHE rounds (default: 3)")
    parser.add_argument("--synth-functions", type=int, default=1500,
                        help="number of generated functions (default: 1500)")
    parser.add_argument("--csv", type=Path, help="write raw samples to this CSV path")
    opts = parser.parse_args()
    for name in ("rounds", "build_rounds", "synth_rounds", "cold_rounds", "synth_functions"):
        if getattr(opts, name) < 1:
            parser.error(f"--{name.replace('_', '-')} must be positive")
    RUNTIME_ROUNDS = opts.rounds
    BUILD_ROUNDS = opts.build_rounds
    SYNTH_ROUNDS = opts.synth_rounds
    COLD_ROUNDS = opts.cold_rounds

    compiler = (opts.compiler or default_compiler()).resolve()
    if not compiler.is_file() or not os.access(compiler, os.X_OK):
        parser.error(f"Qiu compiler not found or not executable: {compiler}")
    go_bin = opts.go
    if shutil.which(go_bin) is None:
        parser.error(f"Go executable not found: {go_bin}")
    env = base_env()
    go_version = subprocess.check_output([go_bin, "version"], text=True, env=env).strip()
    meta = {
        "revision": git_revision(),
        "host": host_name(),
        "go_version": go_version,
        "compiler_sha256": sha256(compiler),
    }
    rec = Recorder(meta)

    with tempfile.TemporaryDirectory(prefix="qiu-go-compare-") as tmp:
        work = Path(tmp)
        artifacts, build_rows = build_runtime_binaries(compiler, go_bin, work, env, rec)
        runtime = measure_runtime(artifacts, env, rec)
        synth = measure_synthetic(compiler, go_bin, work, env, rec, opts.synth_functions)

    print_report(meta, runtime, build_rows, synth)
    if opts.csv:
        opts.csv.parent.mkdir(parents=True, exist_ok=True)
        rec.write(opts.csv)
        print(f"\n原始样本: {opts.csv}")


if __name__ == "__main__":
    main()
