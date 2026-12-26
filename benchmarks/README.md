# 秋浪编译器性能基准

基准测量用户调用一次 `ql` 的端到端开销。固定输入包括小程序、多模块应用、编译器自身和 CLI 测试。每组串行启动六个独立进程，第 0 次同时作为首次样本和预热，后五次取中位数。首次样本可能已命中文件系统缓存。

## 复验

从仓库根目录运行。已有 CSV 可以直接用秋浪生成报告。

```sh
./ql run benchmarks/report.qiu -- benchmarks/darwin-arm64.csv
```

采集新样本需要 Git 和 Python 3.9 以上的标准库。采集器仅供开发测量使用，构建、发布、自举和读取报告均可独立运行。请在同一机器、相同电源设置下串行对比，并记录系统版本。完整测量包含多轮编译器自编译，耗时较长。

```sh
./ql build compiler/cli_dump.qiu -o ./ql-stage2
python3 benchmarks/measure.py --compiler ./ql-stage2 > samples.csv
./ql run benchmarks/report.qiu -- samples.csv
python3 -B benchmarks/test_measure.py
```

默认选择当前宿主的 `bootstrap/ql-*`。用 `--compiler ./ql-stage2` 测量候选编译器，用 `--case examples`、`--case compiler` 或 `--case test` 单独采集一组输入。CSV 包含输入源码的 Git HEAD 和实际编译器文件的 SHA-256；若有未提交的源码变更，请另行记录差异。每次运行使用独立临时目录，`emit-exe` 每轮写入新文件。单次运行默认上限为 300 秒，可用 `--timeout 秒数` 调整，0 表示不限时。用例失败时采集器停止，进度和错误写入标准错误。未完成的样本组不能用于统计。

## 指标

- 耗时使用单调时钟，从启动子进程前计到 `wait4` 返回，包含命令本身的文件读写。CSV 保存纳秒，报告以毫秒展示。
- 峰值取六次 `wait4` 返回的 `ru_maxrss` 最大值。macOS 返回字节，Linux 返回 KiB，统一转换为字节后以 MiB 展示。该指标不能代表同时运行的整个进程树的内存总和。
- `emit-ir` 记录标准输出的字节数，含末尾换行；`emit-exe` 记录可执行文件大小。`check` 和 `test` 没有持久产物，CSV 记 0。
- 各命令都包含前端检查。`emit-ir` 还要格式化并写出文本，`emit-exe` 直接从 IR 生成机器码并链接。两者耗时之差不能用来估算后端耗时。

## macOS arm64 基线

两轮均在 macOS 26.7.3 上编译 `193e15e` 的输入。先用发布版采集，再在独立源码副本中修改 `dumpIR` 并构建候选编译器，回到原始输入目录采集第二轮。两个 CSV 的 revision 标明输入版本，compiler_sha256 区分编译器。

- [发布版样本](before-darwin-arm64.csv)共 42 条。编译器自身的 `emit-ir` 首次运行超过 300 秒后手动停止，未完成的测量没有计入统计。该轮未继续测量编译器自身的 `emit-exe` 和 CLI 测试。
- [候选版样本](darwin-arm64.csv)共 60 条。候选编译器 SHA-256 为 `6501458d8f1d1b869bdd1cf000e8345a965d14ec16e02250256a526258f1ee36`。下表由 `report.qiu` 从该文件生成。

| 输入 | 命令 | 首次 ms | 预热后中位数 ms | 峰值 RSS MiB | 产物字节 |
| --- | --- | ---: | ---: | ---: | ---: |
| `examples/hello.qiu` | `check` | 6.843 | 5.439 | 26.7 | — |
| `examples/hello.qiu` | `emit-ir` | 5.253 | 5.431 | 26.6 | 128 |
| `examples/hello.qiu` | `emit-exe` | 51.272 | 51.758 | 27.3 | 16624 |
| `examples/modules/main.qiu` | `check` | 34.454 | 32.349 | 61.9 | — |
| `examples/modules/main.qiu` | `emit-ir` | 33.213 | 35.882 | 61.9 | 29550 |
| `examples/modules/main.qiu` | `emit-exe` | 98.335 | 99.408 | 62.5 | 16624 |
| `compiler/cli_dump.qiu` | `check` | 38593.163 | 30522.909 | 3119.0 | — |
| `compiler/cli_dump.qiu` | `emit-ir` | 30073.891 | 33482.728 | 3040.6 | 3443160 |
| `compiler/cli_dump.qiu` | `emit-exe` | 41122.061 | 40748.643 | 2612.0 | 1750384 |
| `compiler/cli_test.qiu` | `test` | 37028.872 | 34409.024 | 2913.3 | — |

### 如何解读

原来的 `dumpIR` 在每次追加字段时复制已有输出。改为每行单独构造、最后一次合并后，多模块 `emit-ir` 耗时中位数从 86.023 ms 降到 35.882 ms。编译器源码的输出共 83,577 行，与归档 Go 编译器输出逐字节一致。旧版首轮未完成，无法给出这个大用例的中位数加速比。

本轮多模块 `emit-exe` 的中位数由 85.896 ms 升到 99.408 ms。该命令不调用 `dumpIR`，两轮数据不足以确定差异原因。编译器自身的 `check` 在两轮都约 30.5 秒。后续应分别测量源码加载、类型检查和 IR 构建，定位时间与内存开销。

## 测试编译中的模块复用

在 macOS 26.7.3 arm64 上，两个编译器均以 `4a6cc63` 的源码快照为输入，执行 `test compiler/cli_test.qiu`。先测改动前的编译器，再测通过 `selfcheck` 导出的候选编译器。每轮使用 `measure.py --case test --compiler <编译器路径>` 串行采集六次。CSV 中的 revision 对应输入，compiler_sha256 对应各自的编译器。

| 原始样本 | 首次耗时 | 后五次中位数 | 六次峰值 RSS |
| --- | ---: | ---: | ---: |
| [改动前](test-loading/before.csv) | 32.030 s | 32.245 s | 2631.8 MiB |
| [复用依赖后](test-loading/after.csv) | 31.549 s | 30.576 s | 2517.4 MiB |

本轮端到端耗时中位数降低约 5.2%。测试发现后仍需重新解析追加了分发函数的入口，并对完整程序做类型检查、构建 IR、生成机器码和链接。

[逐模块计数](test-loading/modules.csv) 来自单独的临时编译器副本。分别在 `cliExecute` 读取入口处和 `_readModule` 入口记录逻辑读取，在 `_parseModuleData` 入口记录解析，按文件名汇总。缓冲区扩容后的重试计为同一次逻辑读取。计数代码没有参与计时。

- 入口读取一次、解析两次，前后相同。
- 28 个依赖各从读取两次、解析两次变为读取一次、解析一次。总读取次数从 57 降至 29，总解析次数从 58 降至 30。
- 去掉计数行后，两个版本输出的 7 个测试名称、顺序和汇总完全一致。
