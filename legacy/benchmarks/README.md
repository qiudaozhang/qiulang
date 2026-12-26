# 已归档的旧基准

本目录保存旧 Go 工具链使用的 Python 基准脚本和报告数据：

- `bench.py`：旧完整命令的编译耗时基准。
- `bench_cache.py`、`test_bench_cache.py`：旧 Go 编译器磁盘缓存与增量构建基准及回归检查。
- `benchmarks/README.md`、`benchmarks/*.csv`：旧 C 过渡/缓存路径的历史测量结果。

这些脚本依赖已归档的 Go 构建流程、C 生成和缓存实现，只用于查阅历史数据，不再作为当前工具链的测试或发布入口。当前构建与验证请使用 [`bootstrap/README.md`](../../bootstrap/README.md) 和 [`compiler/bootstrap_tool.qiu`](../../compiler/bootstrap_tool.qiu)。
