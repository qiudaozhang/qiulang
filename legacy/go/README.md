# 已归档的 Go 工具链

本目录保存最后一版 Go 实现的秋浪编译器、C 过渡后端、差分测试和缓存/基准工具，仅用于审计历史实现和复验首次引导产物的来源，不参与当前构建、测试或发布流程。

当前工具链全部使用秋浪实现，首次启动只需要 [`bootstrap/`](../../bootstrap/README.md) 中已发布的可信引导二进制。当前构建和测试命令见根目录 [README.md](../../README.md) 和 [ROADMAP.md](../../ROADMAP.md)。

## 归档内容

- 根目录移入的 `*.go` 和 `go.mod`：Go 编译器、词法器/语法器/检查器/IR/机器码/链接器、C 过渡后端、缓存与增量编译、CLI、测试运行器和全部 Go 测试。
- `std/*.h` 与 `runtime/*.h`：仅由旧 Go C 过渡后端使用的 C 头文件。当前 `std/*.qiu` 和 `runtime/collections.qiu` 中的原生声明由秋浪原生后端直接生成 Darwin/Linux 机器码。
- `../benchmarks/` 中的 Python 基准和 `benchmarks/` 数据：旧 Go 编译器及其 C/缓存路径的历史记录；当前秋浪编译器不实现磁盘缓存和 `emit-c`。

## 来源与复验

最后使用 Go 的提交为 `63f60f4`（“Generate the first Qiu compiler and verify stage 2/3 determinism”），当时 Go 语言版本为 `1.27.1`，宿主为 `darwin/arm64`。已发布引导二进制由该提交的 Go 编译器生成；之后秋浪编译器源码未改变生成结果。

归档文件保留了原目录布局中的文件名，但 `go:embed` 需要同目录的 `std`/`runtime` 源文件与测试输入，因此这个目录不是独立的可构建 Go 模块。需要重建最后一版 Go 编译器时，请从其 git 提交检出完整源码树：

```sh
git worktree add /tmp/qiulang-go 63f60f4
(cd /tmp/qiulang-go && go build -o /tmp/ql-go .)
```

这需要在受信任且安装 Go 1.22 或更高版本的机器上执行。用该编译器运行原自举测试可以复验：

```sh
(cd /tmp/qiulang-go && go test -count=1 -run '^TestBootstrapSelfHost' ./...)
```

旧 Go 测试还覆盖了 C 过渡后端差分、缓存键、检查结果序列化、模块缓存、增量构建、逐分配点失败注入、内存统计、跨目标链接和容器验证；这些测试记录保留在 git 历史和本目录源码中，不再作为当前工具链的验收入口。当前完整测试入口是 [`compiler/bootstrap_tool.qiu`](../../compiler/bootstrap_tool.qiu) 的 `test` 或 `all` 子命令。

## 已归档的基准工具

`legacy/benchmarks/` 保存旧 Go 工具链的 `bench.py`、`bench_cache.py`、`test_bench_cache.py` 和报告数据。它们依赖已移除的 Go 构建流程、C 生成和缓存实现，只用于查阅历史数据。当前 Qiu 工具链不复现旧缓存命令行。
