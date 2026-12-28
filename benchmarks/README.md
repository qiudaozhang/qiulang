# 秋浪编译器性能基准

基准测量用户调用一次 `ql` 的端到端开销。固定输入包括小程序、多模块应用、编译器自身和 CLI 测试。每组串行启动六个独立进程，第 0 次同时作为首次样本和预热，后五次取中位数。首次样本可能已命中文件系统缓存。

## 复验

从仓库根目录运行。已有 CSV 可以直接用秋浪生成报告。

```sh
./ql run benchmarks/report.qiu -- benchmarks/darwin-arm64.csv
```

采集新样本需要 Git 和 Python 3.9 以上的标准库。采集器仅供开发测量使用，构建、发布、自举和读取报告均可独立运行。请在同一机器、相同电源设置下串行对比，并记录系统版本。完整测量包含多轮编译器自编译，耗时较长。

```sh
./ql build compiler/bootstrap_tool.qiu -o ./ql-bootstrap
./ql-bootstrap selfcheck --out ./ql-stage2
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

## 失败日志内存

在 macOS 26.7.3 arm64 上运行 `python3 -B benchmarks/logs.py <7.2编译器> <7.3编译器>`。两个编译器分别由 `a88017c` 和 7.3 工作树的 `selfcheck --out` 生成。每项运行一次，[原始数据](logs-darwin-arm64.csv) 包含可执行文件摘要和峰值字节数。

| 失败测试的标准输出 | 7.2 峰值 RSS | 7.3 峰值 RSS |
| --- | ---: | ---: |
| 1 MiB | 36.4 MiB | 35.6 MiB |
| 64 MiB | 99.4 MiB | 35.6 MiB |

[测量脚本](logs.py) 生成临时测试文件，重复打印包含换行的 16 KiB 记录，以一次断言失败触发回放，再执行一个通过的测试。脚本使用 `wait4` 记录 `ql test` 的峰值 RSS，并逐条核对输出、缩进、标准错误、后续测试和退出码。磁盘上的临时文件仍随日志量增长。

发布工具的精确比较另设每个输出流 64 KiB 的上限。用输出 1 MiB 和 64 MiB 的临时命令验证时，两次均明确报告超限和实际字节数。此上限不适用于直接运行 `ql test` 时的失败日志回放。

## 分配统计

用本地自检生成的开发版编译器采集。以下命令使用固定的 7.2 输入，省略 `--root` 则检查当前工作树。

```sh
src=$(mktemp -d)
git archive a88017c compiler std runtime tests examples | tar -x -C "$src"
python3 -B benchmarks/allocations.py /path/to/verified --root "$src"
```

脚本先编译 [buckets.qiu](buckets.qiu)，验证默认输出、原统计格式与区间边界，再分别采样三个命令各一次。单独诊断可用 `QIU_MEMORY_TEST=profile /path/to/verified check compiler/cli_dump.qiu`。只给被测命令设置该变量，自举工具要求干净环境。

- `peak` 是同时存活的分配数峰值，`peak_bytes` 是同时存活的请求字节峰值。两者可能在不同时刻出现。请求字节不含分配器头部、取整和空闲缓存。
- `b0_32` 至 `b1025_plus` 是五个互斥区间的累计成功分配次数，包含复用，总和应等于 `allocations`。次数占比不能直接解释为峰值内存占比。
- `peak_rss_bytes` 来自系统的进程峰值常驻内存。统计模式增加运行开销，耗时仅供定位，正式性能比较继续用无统计模式的多轮基准。

[macOS arm64 单次采样](allocations-darwin-arm64.csv) 使用上述固定输入。

| 命令 | ≤64 字节的分配次数占比 | 存活请求峰值 MiB | 峰值 RSS MiB |
| --- | ---: | ---: | ---: |
| `check examples/hello.qiu` | 93.02% | 0.51 | 26.66 |
| `check compiler/cli_dump.qiu` | 90.09% | 78.09 | 2540.25 |
| `test compiler/cli_test.qiu` | 90.36% | 80.12 | 2360.86 |

## 小对象分配与 AMD64 后端

### macOS ARM64 内存

按上节命令在同机使用固定输入 `a88017c`。比较[7.4](allocations-darwin-arm64.csv)和[7.5](slabs-darwin-arm64.csv) 的进程峰值 RSS。两次运行的存活请求字节峰值相同，退出时存活数、存活字节均为零。系统可能延迟分配物理页或压缩内存，RSS 和请求字节是独立指标。

| 命令 | 7.4 MiB | 7.5 MiB |
| --- | ---: | ---: |
| `check examples/hello.qiu` | 26.66 | 2.63 |
| `check compiler/cli_dump.qiu` | 2540.25 | 73.02 |
| `test compiler/cli_test.qiu` | 2360.86 | 90.14 |

### Linux AMD64 耗时和体积

同一台 Apple Silicon 机器，Docker `--platform linux/amd64`，Alpine 3.20，单线程，使用容器内 `time` 的 real 时间。固定 `git archive 15f437e` 作为工作目录，分别执行被测编译器的 `check compiler/cli_dump.qiu` 与 `test compiler/cli_test.qiu`。两项各一次，7 个 CLI 测试均通过。另将 [hot-loop.qiu](hot-loop.qiu) 复制为 `loop.qiu`，各版执行 `build loop.qiu -o /tmp/loop`，再运行产物 5 次，均输出 `195317500032`。完整样本见[原始数据](backend-linux-amd64.csv)。

| 编译器 | ELF 字节 | check 秒 | CLI 测试秒 | 热循环中位秒 |
| --- | ---: | ---: | ---: | ---: |
| 15f437e | 5,994,088 | 126.61 | 128.64 | 0.56 |
| 仅更换 AMD64 后端 | 2,366,296 | 87.27 | 88.57 | 0.15 |
| 后端和小对象分配器 | 2,371,816 | 83.19 | 94.94 | 0.16 |

基准使用转译执行，期间另有自检任务，单次结果受负载影响。新版 CLI 测试比仅更换后端的样本慢，需在独占的原生 AMD64 上重复测量才能判断差异。完整编译器也包含后端自身的源码变化。

[15f437e 的 GitHub Actions](https://github.com/qiudaozhang/qiulang/actions/runs/51908546487) 从构建引导工具开始到自检结束，Linux AMD64 用时约 17 分 39 秒、Linux ARM64 约 5 分 50 秒、macOS ARM64 约 7 分 03 秒。旧版 AMD64 编译器摘要与该次 CI 的第二代摘要相同。新版未更换发布引导文件，CI 初次构建工具及 seed 仍使用旧编译器。

新版在同机 Linux 容器使用各自的开发版 `./tool selfcheck --compiler ./ql`，两代逐字节一致，完整套件通过。AMD64 在 Alpine 容器的临时目录中加 `--out /tmp/stage2`，用时 7 分 19.44 秒，`cmp ql /tmp/stage2` 通过。ARM64 使用本地 scratch 镜像和挂载的源码副本，含 Docker 启动共 2 分 53.20 秒。两个容器的文件系统、执行架构和计时范围有差异。上述耗时不包括从发布引导文件构建工具，不能与 GitHub 托管任务直接对比。

[17131b3 的三平台 CI](https://github.com/qiudaozhang/qiulang/actions/runs/51912396997) 已全部通过。从构建引导工具到自检结束，Linux AMD64 用时 8 分 10 秒、Linux ARM64 用时 5 分 11 秒、macOS ARM64 用时 5 分 44 秒。此处不含排队时间。AMD64 的生成与比对约 267 秒，测试约 126 秒。托管机器的负载会变化，不能将两轮时间差完全归因于代码优化。

## 引用计数对照

按分配统计一节的方法，在同一台 macOS ARM64 机器上使用 `a88017c` 输入。查看 [7.5](slabs-darwin-arm64.csv) 和 [7.6](ownership-darwin-arm64.csv) 的 `retains` 列。两版所有样本的 `live` 和 `live_bytes` 都为零。

| 命令 | 7.5 | 7.6 | 降幅 |
| --- | ---: | ---: | ---: |
| `check examples/hello.qiu` | 61,524 | 49,683 | 19.25% |
| `check compiler/cli_dump.qiu` | 692,229,424 | 641,448,117 | 7.34% |
| `test compiler/cli_test.qiu` | 700,844,395 | 649,490,136 | 7.33% |

[专项程序](ownership.qiu) 在循环中构造含动态字符串的对象，返回后复制并替换原对象的字段，最后只读访问副本。用各版编译器分别执行以下命令。

```sh
/path/to/verified build benchmarks/ownership.qiu -o /tmp/ql-ownership
QIU_MEMORY_TEST=profile /tmp/ql-ownership
```

每轮输出总和为 7890，分配 1,000 次，存活峰值为 1。旧版 retain 7,000 次，仅移交临时值槽位后为 4,000 次，加上只读字符串借用后为 3,000 次。新版的 macOS ARM64 和两个 Linux 目标结果一致。专项程序集中触发可消除的操作，实际编译工作负载仍包含大量集合和对象复制。

同机关闭统计，依次用 7.5、7.6、7.6、7.5 执行 `check compiler/cli_dump.qiu`，分别为 22.90、21.83、21.72、21.42 秒。样本少且区间重叠，暂时只能确认引用计数减少，尚不能确认稳定的耗时改善。

## 标注和作用域开销

在同一台 macOS ARM64 机器上，使用「分配统计」中的固定源码目录 `a88017c`，分别用 7.6、7.7 编译器执行 `check compiler/cli_dump.qiu`。关闭统计，每轮先运行旧版，再运行新版，独立启动进程，用 Python `time.monotonic_ns()` 记录端到端耗时。此处是专项对照，五轮全部计入中位数。期间有其他本地自检任务，结果仅用于同机对比。

| 指标 | 7.6 | 7.7 |
| --- | ---: | ---: |
| check 中位数 | 20.815 秒 | 0.584 秒 |
| 成功分配次数 | 8,840,673 | 872,743 |
| retain 次数 | 641,448,117 | 41,730,876 |
| 存活请求峰值 | 81,880,625 B | 81,880,625 B |

[五轮耗时](check-darwin-arm64.csv)与分配统计分开采集。两个编译器的 SHA-256 和各项计数见 [7.6](ownership-darwin-arm64.csv) 和 [7.7](annotations-darwin-arm64.csv)。对同一输入运行 `emit-ir`，完整输出逐字节一致，SHA-256 均为 `cc5be3fbec7d7340d4aae7d062b2b95bda70d8becc8ed8b830f6f77fc31cf7ad`。

另外在临时源码副本中，于调用 `loadProgram`、`checkModules`、`buildIR`、`verifyProgramIR` 前分别打印一行，宿主进程记录连续两行到达的时间差。启用 profile 时，单次类型检查阶段约为 19.74 秒。改为按模块区间直接写入标注、函数体检查完成后再保存快照，并将 IR 校验作用域改成记录栈偏移后，该阶段约为 0.84 秒。复用模块前缀并跳过不含下划线的名称后约为 0.20 秒。分段数据用于定位热点，正式编译器不输出计时标记。

macOS 使用仓库引导编译器构建的工具自检。Linux ARM64 和 AMD64 使用本地离线 Docker 容器，交叉生成开发版编译器和工具，再运行 `selfcheck --compiler ./cli_dump`。三个目标都通过两代比对、完整测试套件及目标文件和可执行文件确定性检查。Linux 结果不含发布引导编译器的初始构建时间。

## PR 检查耗时

使用同一台 Apple Silicon 机器、同一份含 7.6 和 7.7 优化的源码、同一套发布引导文件。在两个干净的临时副本上使用离线 Linux ARM64 容器逐条运行 [CI](../.github/workflows/ci.yml) 的编译和测试命令。每条命令各启动一次容器，单次实测包含容器启动，不含排队、检出和校验文件耗时。

| 路径 | 分步耗时（秒） | 合计 |
| --- | --- | ---: |
| 完整自检 | 发布编译器构建工具 34.400，执行 selfcheck 49.330 | 83.730 秒 |
| 代码 PR | 构建 seed 37.129，第二代 5.151，第三代 1.856，第二代构建工具 1.065，测试 3.123 | 48.324 秒 |

PR 路径将测试工具的构建移到两代比对之后，用第二代编译器完成。两条路径都通过了 62 个测试、13 个示例、CLI、发布工具与三目标确定性检查。两代编译器的 SHA-256 均为 `3660ee6c3062e231d0844f2fd9e5e0da5a1fbf86ffca7ce5651746bf3fce863e`。主分支保留从发布编译器直接构建工具的验证。以上数据仅反映本地单平台耗时，GitHub 托管运行器需要单独测量。

## 引导构建耗时

7.9 将 CLI 的输出路径保护、原子写入和字节转换移到 [cli_output.qiu](../compiler/cli_output.qiu)，[bootstrap_tool.qiu](../compiler/bootstrap_tool.qiu) 与 CLI 共用同一份规则，但引导工具不再通过 `local.cli` 导入编译器前端和后端。主分支仍先用发布编译器构建引导工具，再由工具执行完整 `selfcheck`：发布编译器构建一次 seed，seed 生成第二代，第二代生成第三代并逐字节比较，随后运行完整测试套件。可信引导文件校验和 `bootstrap/` 内容检查保持不变。

在同一台 Apple M4（macOS 26.7.3 arm64；Linux 为同机离线 `qiu-scratch:test` arm64 容器）上，使用同一组发布引导文件测量 7.8 与 7.9 源码的墙钟时间。各命令在仓库根目录独立启动，Linux 各步均包含容器启动；单轮数据受系统负载影响，仅用于同机对比。

| 平台 | 步骤 | 7.8 | 7.9 |
| --- | --- | ---: | ---: |
| macOS arm64 | 发布编译器构建引导工具 | 35.1 秒 | 2.6 秒 |
| macOS arm64 | 完整 `selfcheck`（seed、两代、测试套件） | 91.4 秒 | 96.2 秒 |
| macOS arm64 | 从构建工具到自检完成 | 126.6 秒 | 98.9 秒 |
| Linux arm64 容器 | 发布编译器构建引导工具 | 34.8 秒 | 2.2 秒 |
| Linux arm64 容器 | 完整 `selfcheck` | 52.5 秒 | 47.0 秒 |
| Linux arm64 容器 | 从构建工具到自检完成 | 87.3 秒 | 49.2 秒 |

Linux 工具构建为两轮热身后样本：7.8 为 33.98、35.52 秒，7.9 为 2.19、2.28 秒。macOS arm64 单轮分阶段耗时（7.8 → 7.9，秒）：发布编译器生成 seed 41.8 → 45.4，seed 生成第二代 15.0 → 15.6，第二代生成第三代 7.7 → 7.8，完整测试套件 23.9 → 27.5。非工具构建阶段没有代码或流程变化，波动来自同机负载。

7.9 的两代编译器逐字节一致：macOS arm64 SHA-256 为 `a304400bbe12689ae9fc512add30246f1c7e98692bacddf9075c305cfd48319c`（1,634,800 字节），Linux arm64 为 `f40495ab0857135a001a5fe97ce8e15c1e9cc2c5b06587ecc5edfa20745943a5`（1,622,504 字节），Linux amd64 为 `e319e0cadc1613d8bc483d07dd0b0064de8e472617ad44b6c36d477fd954a343`（2,232,456 字节）。三个宿主的完整 `selfcheck` 均通过 62 个测试、13 个示例、CLI、发布工具与三目标确定性检查，发布引导文件未被修改。

## 分阶段耗时与缓存评估

为 8.2 评估磁盘缓存，在临时源码副本中给编译器加入阶段标记，由宿主进程记录相邻标记到达时间；正式编译器不输出计时标记。测量使用 macOS 26.7.3 arm64 上的提交 `08d9b2b` 编译器（SHA-256 `a304400bbe12689ae9fc512add30246f1c7e98692bacddf9075c305cfd48319c`），从仓库根目录编译 `compiler/cli_dump.qiu`。下表为预热后单轮阶段耗时（约值，各阶段之和含进程启动误差）：

| 阶段 | `check` | `emit-exe` `darwin/arm64` | `emit-exe` `linux/arm64` | `emit-exe` `linux/amd64` |
| --- | ---: | ---: | ---: | ---: |
| 读取、词法、语法（`loadProgram`） | 95 ms | 95 ms | 104 ms | 98 ms |
| 类型与借用检查（`checkModules`） | 185 ms | 185 ms | 186 ms | 190 ms |
| IR 生成 | 115 ms | 117 ms | 118 ms | 132 ms |
| IR 校验（`verifyProgramIR`） | 133 ms | 135 ms | 147 ms | 139 ms |
| 原生机器码生成 | — | 670 ms | 701 ms | 584 ms |
| 目标链接与写出 | — | 6,109 ms | 98 ms | 67 ms |
| 合计（墙钟） | 537 ms | 约 7.30 秒 | 约 1.38 秒 | 约 1.23 秒 |

读取、词法、语法阶段只占 `check` 的约 18%，在 macOS 原生 `emit-exe` 中只占约 1%；`emit-exe` 的主要耗时是 Mach-O 链接与 ad-hoc 签名（约 83%），Linux 目标则是原生机器码生成（约 0.6–0.7 秒）和检查/IR 阶段。只缓存单模块解析结果最多节省约 95 ms 冷启动时间，对已有的完整检查目标和 `emit-exe` 都没有决定性收益；因此 8.2 不试做磁盘缓存，后续优化应优先处理实测最慢的链接/签名或原生机器码生成。

由于未启用缓存，8.3 决定保留 `--cache-dir`/`--cache-stats` 的兼容解析并始终执行完整检查，不创建缓存目录；`cache` 子命令返回明确的不可用错误，CLI 帮助、README 与完整测试同步。未进行缓存开/关对照测量，按「只有重复构建有稳定收益且资源开销可接受才纳入日常构建」的验收条件，结论为暂不将磁盘缓存纳入日常构建。

## 与 Go 的对比基线

2026-12-28 重新采集：Apple M4（macOS 26.7.3 arm64）上使用 Go 1.27.1，对比当前秋浪编译器（由提交 `3953d8a` 之后含原生代码生成、运行时与集合/字符串优化源码构建的第二代，SHA-256 `500e0c0ac1268bceea98a85840ce5e51fb7b3ad609822adbcde31e8b3e06b306`）。上一轮同日基线编译器 SHA-256 为 `15d3603d6c2105bdf5c8471cb221db846368b91385373a946eaa101a32594a02`；2026-12-26 基线编译器为 `30110ba39d751e949f73991fb0f0ff946a5b25c96dd96561a9a060fa388a9559`；初次基线编译器为 `80e7046207012d2cc069455821afdb50eb149ea05679efa29fce8487cf1faa8b`。同机初次对比的合成项目构建为 5,119 ms，采用纯秋浪 SHA-256 查表与共享哈希表后为 2,651 ms，再采用原生标量槽合并、常量折叠、2 的幂除法/取余强度削减及内联 SHA 轮函数后为 920.93 ms，上一轮为 866.87 ms，本轮为 620.97 ms。等价源码位于 [qiu](go-compare/qiu) 和 [go](go-compare/go)，生成器/采集器为 [compare.py](go-compare/compare.py)，[原始样本](go-compare/darwin-arm64.csv)保存每次耗时、CPU 时间、峰值 RSS、产物字节数和退出状态。

### 方法

- 所有运行用例先核对 Qiu 与 Go 的输出完全一致。`hello` 含中文文本；`loop` 是 5,000 万轮整数数组读写；`fib` 是 `fib(38)` 递归；`strings` 是 10 万轮 `trim`/`split`/`join`/大写/替换/`parseInt`；`collections` 是 50 万元素的 `List` 追加和 `Map` 写入/查找；`objects` 是 200 万轮动态字符串和类复制字段替换；`json` 是 2 万轮 JSON 校验、字段提取、整数解析和字符串解码。
- 新写出的 Mach-O 首次启动可能触发系统检查。每个二进制先校验输出，再做两次不计时预热；运行计时 15 轮，Qiu/Go 每轮交替先后顺序，取中位数；峰值 RSS 为 `wait4` 观测的 15 轮最大值。CSV 另存 CPU 时间。
- 小型程序构建测 5 轮，Go 使用默认热构建缓存；合成源码含 1,500 个等价函数（Qiu 368,757 字节，Go 275,759 字节），其 `emit-obj`/`build` 测 5 轮，空 GOCACHE 测 3 轮。冷构建每轮使用新的空 GOCACHE，包含首次构建 Go 运行时/工具缓存，不代表纯编译器耗时。
- 秋浪当前不使用磁盘缓存，`ql build` 在热/空缓存行使用同一组样本；`go vet` 热缓存会复用分析缓存，仅作参考，其空 GOCACHE 行同样包含首次构建 Go 工具链缓存。
- Qiu 整数运算带溢出检查、下标带边界检查；Go 不做整数溢出检查且编译器可消除部分边界检查。JSON 是 API 级比较：Qiu 的 `std.json` 按设计让每次 `jsonGet`/`jsonAt` 重新扫描和校验文档，每轮 20,000 次迭代调用 1 次 `jsonValid`、5 次 `jsonGet`、2 次 `jsonAt`、2 次 `jsonDecodeString` 和 2 次 `parseInt`（共 12 次标准库 API 调用，其中 10 次属于 `std.json`），Go 用 `encoding/json` 一次 `Unmarshal` 后访问字段；因此 JSON 数字反映当前标准库用法，不是纯代码生成器差异。
- 本轮原生代码生成与运行时新增热标量槽寄存器分配（x19–x27）、相邻结果寄存器转发链与比较/分支融合、AArch64 `LDP` 数组描述符加载、无符号单次边界/字节检查、常量位移、标量/容器/类引用与只读 String 参数寄存器 ABI、内联 `string.byteAt`/`string.byteLength`、类字段直读、`class.new` 临时 String 所有权移动、守卫栈内联 push 与快路径尾调用、运行时 `stringSub`/`stringByteSlice` 无帧化、`appendInt` 保留调用者保存语义的栈槽实现、单受管字段类 keep/retain/drop 尾调用，以及集合运行时内联探测、标量存储快路径和字符串借用别名放宽；这些改动改变了目标指令序列与产物字节数。`emit-ir` 与 IR 不变，运行输出、退出码、诊断、SHA 测试向量、`codesign --verify`、两代编译器逐字节自检和三目标确定性检查均通过。
- 本节只测 macOS arm64。阶段 8.2 显示 Linux 目标链接仅约 67–98 ms，macOS 的链接/签名瓶颈不能直接外推到 Linux。

### 运行速度与资源

| 用例 | 计算量 | Qiu ms | Go ms | Qiu/Go | Qiu 峰值 RSS MiB | Go 峰值 RSS MiB | Qiu 产物 B | Go 产物 B |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `hello` | 启动并输出一行文本（1 次） | 1.94 | 2.81 | 0.69× | 1.34 | 4.00 | 16,624 | 2,429,714 |
| `loop` | 整数数组读写（5,000 万轮） | 48.28 | 29.18 | 1.65× | 1.44 | 4.12 | 16,624 | 2,429,698 |
| `fib` | 递归调用（fib(38)） | 103.74 | 86.26 | 1.20× | 1.34 | 4.09 | 16,624 | 2,429,730 |
| `strings` | trim/split/join/替换/解析整数（10 万轮） | 66.65 | 34.38 | 1.94× | 1.38 | 10.44 | 33,136 | 2,447,874 |
| `collections` | List 追加、Map 写入和查找（50 万元素） | 43.95 | 30.16 | 1.46× | 41.52 | 34.77 | 33,136 | 2,429,826 |
| `objects` | 动态字符串构造与类复制（200 万轮） | 43.34 | 37.04 | 1.17× | 1.36 | 10.17 | 16,624 | 2,429,698 |
| `json` | JSON 校验、字段提取、整数解析（2 万轮） | 73.33 | 20.10 | 3.65× | 1.34 | 9.52 | 33,136 | 3,766,706 |

Qiu/Go 为耗时比，小于 1 表示秋浪更快。与初次基线相比，`loop` 从 12.50× 降到 1.65×、`fib` 从 4.53× 降到 1.20×、`collections` 从 3.65× 降到 1.46×，`strings` 从 12.89× 降到 1.94×，`json` 从 19.25× 降到 3.65×，`objects` 从 2.85× 降到 1.17×，`hello` 为 0.69×。9.2 的全部近期指标（`loop` ≤4×、`fib` ≤2.5×、`strings` ≤6×、`collections` ≤2.5×、`objects` ≤2×、`json` ≤8×、启动 ≤1×）与全部长期指标（`loop` ≤2×、`fib` ≤1.5×、`strings` ≤3×、`collections` ≤1.5×、`objects` ≤1.3×、`json` ≤4×）均已达到；9.3 的长期目标（`strings` ≤3×、`json` ≤4×）也已达到。运行时峰值 RSS 仍有 6/7 个用例低于 Go（简单程序约 1.34–1.44 MiB 对 4.00–4.12 MiB，字符串/对象/JSON 约 1.34–1.38 MiB 对 9.52–10.44 MiB），只有 `collections` 高于 Go（41.52 对 34.77 MiB，约 1.19 倍）。生成产物为 16.6–33.1 KiB（`strings`/`collections`/`json` 为 33,136 B），Go 为 2.43–3.77 MiB。

### 小型程序构建（Go 使用热构建缓存）

| 用例 | Qiu 构建 ms | Go 构建 ms | Qiu/Go | Qiu 产物 B | Go 产物 B |
| --- | ---: | ---: | ---: | ---: | ---: |
| `hello` | 6.14 | 76.76 | 0.08× | 16,624 | 2,429,714 |
| `loop` | 6.50 | 85.45 | 0.08× | 16,624 | 2,429,698 |
| `fib` | 6.40 | 77.30 | 0.08× | 16,624 | 2,429,730 |
| `strings` | 18.35 | 88.46 | 0.21× | 33,136 | 2,447,874 |
| `collections` | 12.42 | 78.92 | 0.16× | 33,136 | 2,429,826 |
| `objects` | 7.17 | 89.30 | 0.08× | 16,624 | 2,429,698 |
| `json` | 34.97 | 99.79 | 0.35× | 33,136 | 3,766,706 |

小型程序上秋浪构建为 Go 热构建的 0.08–0.35 倍（更快）；相比初次基线的约 49–140 ms，现已降到 6.1–35.0 ms。导入字符串/JSON 后仍比最简程序慢，反映前端检查、模块加载和更大的标准库代码。

### 合成源码编译与构建（1,500 个函数）

运行输出一致为 `7898215`。Go 源码使用内置 `println`（写标准错误）以避免 `go tool compile` 需要导入配置。

| 阶段 | Qiu 命令 | Qiu ms | Go 命令 | Go ms | Qiu/Go | Qiu 峰值 RSS MiB | Go 峰值 RSS MiB | Qiu 产物 B | Go 产物 B |
| --- | --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 检查（参考） | `ql check` | 255.35 | `go vet`（热缓存） | 43.46 | 5.88× | 121.45 | 29.59 | — | — |
| 编译到目标文件 | `ql emit-obj` | 531.42 | `go tool compile` | 113.69 | 4.67× | 121.45 | 124.98 | 670,855 | 2,951,942 |
| 热缓存构建 | `ql build` | 620.97 | `go build` | 65.33 | 9.50× | 121.45 | 52.81 | 495,472 | 2,335,330 |
| 空缓存构建 | `ql build` | 620.97 | `go build`（空 GOCACHE） | 1,080.76 | 0.57× | 121.45 | 291.53 | 495,472 | 2,335,330 |
| 冷缓存检查（参考） | `ql check` | 255.35 | `go vet`（空 GOCACHE） | 1,164.97 | 0.22× | 121.45 | 283.48 | — | — |

`ql check` 前端加 IR 校验为 5.88× Go 热缓存 `go vet`，仍慢于 Go 完整 `go tool compile`（255 ms 对 114 ms）；`emit-obj` 为 4.67 倍慢，峰值 RSS 121.45 MiB 低于 Go compile 的 124.98 MiB，但较上一轮的 110.27 MiB 上升。`ql build` 为 620.97 ms，达到 9.1 近期 ≤1,000 ms 目标，距离长期 ≤500 ms 仍有差距；相比 Go 热构建（65.33 ms）仍慢 9.50×，相比 Go 空缓存构建（1,080.76 ms，含工具链首次缓存）为 0.57×。代码生成优化同时把合成产物从 1,172,464 B 缩至 495,472 B，产物运行输出保持一致。

### 9.1 进展：纯秋浪 SHA-256、签名与原生代码生成

[sha256.qiu](../compiler/sha256.qiu) 原实现每次 32 位 XOR 逐半字节循环 8 次，并用 `List<int>` 保存状态与消息表；`native_link.qiu` 还为内容哈希和每个 4 KiB 页分别重建参数与小表。第一阶段改为预先填充 256×256 字节 XOR 表到局部 `byte[]`，每个可执行文件只填一次并传给内容哈希和全部页摘要；消息调度和状态改用直接 `int[]` 数组，32 位 XOR 通过字节查表组合。第二阶段在原生后端加入标量常量折叠、单次使用临时槽和局部变量槽合并、冗余读写消除、常量标量参数直传，以及正 2 的幂除法/取余的移位或算术修正序列；同时把 SHA 轮函数中的旋转、三路 XOR、AND/CH/MAJ 字节查表表达式展开为内联计算，减少调用参数复制和中间值的反复拆分。新增共享表 API 的 SHA 回归向量，并补充负数/大数 2 的幂除法取余与循环局部复制回归断言；Mach-O UUID、页摘要、签名、三目标确定性检查保持有效。实测 1.17 MB 数据的 `sha256Range` 从约 2.2 秒降到约 0.27 秒；合成构建从 5,119 ms 经 2,651 ms、866.87 ms 降到本轮 620.97 ms。剩余瓶颈已分散到检查/对象生成、运行时助手和 SHA 内层字节查表。

### 9.2 进展：原生代码生成优化

本轮在 [native_lower.qiu](../compiler/native_lower.qiu)、[native_asm.qiu](../compiler/native_asm.qiu)、[native_x86.qiu](../compiler/native_x86.qiu)、[native_runtime.qiu](../compiler/native_runtime.qiu)、[native_runtime_ops.qiu](../compiler/native_runtime_ops.qiu)、[native_types.qiu](../compiler/native_types.qiu) 以及 [runtime/collections.qiu](../runtime/collections.qiu)、[std/strings.qiu](../std/strings.qiu) 中继续优化生成代码与运行时，保持 `emit-ir` 不变：

- **标量寄存器分配与值转发**：频繁使用的 `int`/`bool` 槽位分配到 `x19`–`x27`，常见算术、比较、位移、取址和条件直接使用寄存器操作数与结果；比较结果直接驱动 `if`/`unless`/`while` 分支；相邻标量结果可在无槽寄存器中链式转发到算术/比较/数组访问/调用参数/返回/打印。AArch64 新增 `LDP` 双字加载数组描述符（x86-64 翻译为两次加载），无符号单次比较同时覆盖数组/字节数组/字符串越界，常量位移省略范围检查。
- **扩展寄存器参数 ABI**：编译函数最多 8 个 `int`/`bool`、容器/类引用（`passIndirect`）或只读 String 参数直接通过参数寄存器传递；只读 String 传描述符指针，原生声明、平台回调和 bytes 回调保留参数块约定，类返回时才保存 `x8`。容器/类和只读 String 参数槽使用引用形态以省去每次访问的双重间接加载。
- **内联与直连字段/字符串**：`string.byteAt` 内联为单次无符号边界检查与字节加载，`string.byteLength`/`string.isEmpty` 直接读取描述符字段，`class.field` 指针直接驱动紧随的标量加载、字符串长度/字节访问或寄存器参数调用；`class.new` 将只使用一次的临时 String 所有权直接移入字段，省略 retain/drop 和临时清理守卫。
- **清理与运行时助手**：清理守卫 push 内联，栈内守卫（`refs == 0`）走无帧快路径并尾调用 drop 回调/释放；`keepString` 尾调用 retain；单受管字段类的 keep/retain/drop 使用尾调用；`stringSub`/`stringByteSlice` 改用调用者保存寄存器并在 `retain` 前不建立大帧；`appendInt` 使用显式栈槽保存跨 `stringAlloc` 的值并严格保留所有被调用者保存寄存器。
- **集合与字符串运行时**：List 初始容量 8，`_add` 增加容量充足快路径；Map `_put`/`_getOrDefault` 内联探测与标量存储快路径、增长重排消除嵌套 `_probe` 调用、`collection.bucket` 内联 `hashInt`，`_loadStorageField` 对容器槽直接加载，集合边界检查改为无符号单次比较；`std.strings.trim` 内联空白判断；`_planStringRetainAliases` 允许临时 String 借用在其最后一次使用后跨越非控制流指令。
- **回归验证**：保留标量常量折叠、槽合并、冗余 load/store 消除、幂除法/取余强度削减与只读 String 借用复用；`QIU_MEMORY_TEST=1` 在示例和基准程序上保持 `live=0`，`QIU_TEST_LIMIT` 注入下报告 `out of memory` 且 `live=0`。

同机实测（见上方运行表）：`loop` 最终 48.28 ms（1.65×，≤2×）、`fib` 103.74 ms（1.20×，≤1.5×）、`strings` 66.65 ms（1.94×，≤3×）、`collections` 43.95 ms（1.46×，≤1.5×）、`objects` 43.34 ms（1.17×，≤1.3×）、`json` 73.33 ms（3.65×，≤4×）、`hello` 0.69×；9.2 全部近期与长期指标达成。macOS arm64、Linux arm64 和 Linux amd64 容器完整 `selfcheck` 与完整测试套件均通过，三个目标确定性检查通过。

### 9.3 进展：字符串与 JSON 标准库及 String 借用优化

[std.strings](../std/strings.qiu) 的 `split`/`join` 去掉逐字符 `_matches`/`_copy` 调用，缓存长度并直接比较单字节分隔符；`replace` 改为直接两遍（增长时）或单遍（不增长时）扫描，非增长替换在预分配缓冲区中一次写入后用视图截断，避免构造中间 `List<String>` 和 `split`/`join` 链；`trim` 内联 ASCII 空白判断。[std.json](../std/json.qiu) 用无分配的 `_skip` 合并字符串校验、解码长度计算和键比较，转义解码字节保存在整数局部变量中；`_value`/`_number` 缓存文本和位置、内联空白跳过、数字扫描与 `true`/`false`/`null` 比较，仍保持整份文档校验、片段共享、重复键取最后一项、代理对拒绝、128 层嵌套限制及全部错误消息不变。

原生后端 `_planStringRetainAliases` 对结果只在直线代码中被 `byteAt`/`contains`/`substring`/`byteSlice`/`local.retain` 读取、作为安全只读同步调用（参数均为标量/String、返回 `int`/`bool`/`void`）实参，或在其最终使用后仅经过非控制流指令（如字节写入）的临时 `string.retain`，直接复用来源本地槽或类字段位置槽，并省略对应的临时清理守卫和 `temp.drop`；遇到控制流、潜在写入或其它操作时保持原样。该优化不改变 IR（`emit-ir` 逐字节一致），失败清理和引用计数语义保持，`strings` 与 `json` 标准库测试、差分语料和完整测试套件通过。

本轮实测（见上方运行表）`strings` 从 344.61 ms / 10.00× 经 180.65 ms / 4.92×、174.29 ms / 5.04× 降至当前 66.65 ms / 1.94×，`json` 从 279.36 ms / 13.60× 经 146.54 ms / 6.86×、168.74 ms / 6.92× 降至当前 73.33 ms / 3.65×，达到 9.3 长期目标（≤3× / ≤4×）。JSON 产物为 33,136 B（低于 64 KiB），运行峰值 RSS 为 1.34 MiB。完整 `selfcheck` 与 13 个测试文件、74 个测试函数、13 个示例、三目标确定性检查通过。

### 基于基线的候选开发目标

以下目标已写入 [ROADMAP 阶段 9](../ROADMAP.md#9-与-go-对比的性能目标)。耗时目标均按同机、同口径中位数：

| 指标 | 当前 | 近期目标 | 长期目标 |
| --- | ---: | ---: | ---: |
| 运行 `loop` Qiu/Go | 1.65× | ≤4×（已达） | ≤2×（已达） |
| 运行 `fib` Qiu/Go | 1.20× | ≤2.5×（已达） | ≤1.5×（已达） |
| 运行 `strings` Qiu/Go | 1.94× | ≤6×（已达） | ≤3×（已达） |
| 运行 `collections` Qiu/Go | 1.46× | ≤2.5×（已达） | ≤1.5×（已达） |
| 运行 `objects` Qiu/Go | 1.17× | ≤2×（已达） | ≤1.3×（已达） |
| 运行 `json` Qiu/Go | 3.65× | ≤8×（已达） | ≤4×（已达） |
| 运行 `hello` Qiu/Go | 0.69× | 保持 ≤1×（已达） | 保持 ≤1×（已达） |
| 合成 `emit-obj` Qiu/Go | 4.67× | ≤3× | ≤1.5× |
| 合成热构建 | 620.97 ms（9.50×） | ≤1,000 ms（已达） | ≤500 ms（未达） |
| 合成空缓存构建 Qiu/Go | 0.57× | ≤2×（已达） | ≤1.2×（已达） |
| 合成编译峰值 RSS | 121.45 MiB | ≤128 MiB（已达） | ≤96 MiB |
| 运行峰值 RSS | 6/7 低于 Go；`collections` 41.52 MiB | 全部 ≤ Go；简单程序 ≤2 MiB（已达） | `collections` ≤35 MiB |
| 产物大小 | 16.6–33.1 KiB | ≤64 KiB（已达） | ≤64 KiB（已达） |

优先顺序建议如下：

1. **继续降低 macOS 合成构建（奔向长期 ≤500 ms）**：合成构建已达到近期 ≤1,000 ms 并降到 620.97 ms，但热构建仍为 Go 的 9.50×。继续优化编译器自身检查/对象生成、SHA 内层查表与链接签名开销，同时控制编译器峰值 RSS（当前 121.45 MiB，接近 128 MiB 目标，长期目标为 96 MiB）。不得跳过 ad-hoc 签名或改变 UUID/页摘要规则。
2. **继续提升编译吞吐（9.4）**：`emit-obj` 4.67× Go、`check` 255.35 ms 仍高于 200 ms 近期目标；优先减少前端检查、IR 构建和机器码规划中的临时容器与重复扫描，同时关注 121.45 MiB 编译峰值 RSS。
3. **降低 `collections` 峰值 RSS**：运行时所有速度指标已达成，但 50 万元素 Map/List 用例峰值 RSS 为 41.52 MiB（Go 34.77 MiB），长期目标 ≤35 MiB。可研究更紧凑的 Map 表项、扩容/压缩策略和空闲页复用，同时保持正确语义与速度比较。
4. **保持内存和体积优势**：秋浪目前用 16–33 KiB 产物和更低峰值 RSS 换取速度，后续优化需继续约束峰值 RSS，并避免把运行时膨胀成 Go 量级。

复现命令（`--compiler` 指向当前源码构建的编译器；例如用 `selfcheck --out ./ql-stage2` 导出）：

```sh
python3 -B benchmarks/go-compare/compare.py --compiler ./ql-stage2 \
  --csv benchmarks/go-compare/darwin-arm64.csv
```
