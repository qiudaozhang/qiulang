# 秋浪独立工具链路线图

目标是在没有 Go、C 编译器和 C 开发包的机器上，用已发布的 `ql` 编译、测试、调试和分发秋浪应用、标准库、第三方包和下一版 `ql`。优先保留简单语法、无追踪式 GC、值语义、快速构建和可预测的资源开销。以下阶段按验收结果推进，暂不承诺日期。

阶段 1–6 已完成首次独立自举、日常开发自检、发布工具回归测试和三平台复验。[阶段 7](#7-构建性能与资源开销) 已完成 7.1–7.9 的本地开发和验证。PR 采用分级检查，主分支保留三平台自检，引导工具不再重复加载编译器前端和后端。[阶段 8](#8-多模块项目与增量构建探索) 已固定多模块加载行为并完成缓存收益评估，暂不启用磁盘缓存。[阶段 9](#9-与-go-对比的性能目标) 依据与 Go 的同机对比基线确定了构建、编译、运行和资源目标，正在按优先级优化。

**阶段 10–18 是按主流语言差距审计重新定制的“非玩具”路线**：把秋浪从“能自举、能生成原生程序的实验原型”推进到能独立开发、测试、调试、发布和维护真实项目的通用语言，重点补齐语言表达力、内存与错误模型、标准库、并发与网络、包管理与构建、开发工具、互操作/平台和稳定发布。性能目标（阶段 9）继续保留并并行推进，但不再作为唯一主线。未勾选的命令和功能尚未实现。

## 当前进度

| 依赖 | 第一阶段开始时 | 当前 | 最终目标 |
| --- | --- | --- | --- |
| 标准库以 C 实现的函数声明 | 23 | 0（旧 C 头文件已归档；16 个平台原生声明由三个原生后端直接生成系统调用） | 0 |
| 编译器和构建驱动 | Go | 秋浪；词法分析、语法分析、类型与借用检查、中间表示、机器码生成、链接、CLI、引导校验/重建和完整测试驱动均已用秋浪实现；可信引导二进制、校验值和重建说明已发布，旧 Go 工具链已归档 | 秋浪 |
| 代码生成和链接 | 生成 C，调用 cc | 所有秋浪函数均生成并验证 IR，按 `main` 可达性裁剪；机器码生成（指令选择、类型/运行时/平台助手、AArch64/x86-64 编码与分支解析）和链接（Mach-O/ELF 布局、符号/重定位、字符串地址修补与 ad-hoc 签名）已有秋浪独立实现并与 Go 逐字节对照；macOS arm64 直接写出带 ad-hoc 签名的 Mach-O 可执行文件，Linux x86-64 和 arm64 直接写出静态 ELF 目标文件/可执行文件并覆盖完整语言与平台声明，均不调用 C 编译器、汇编器或链接器 | 直接生成目标平台可执行文件 |
| 运行时 | C | 秋浪集合算法，macOS arm64 和 Linux x86-64 和 arm64 原生运行时代替 C 存储和基础操作，分别直接使用 Darwin/Linux 系统调用 | 秋浪和少量平台专用机器指令 |
| 操作系统接口 | C 系统库 | macOS 原生平台声明由编译器生成，直接使用 Darwin 系统调用；Linux x86-64 和 arm64 平台声明直接使用 Linux 系统调用 | 明确列出每个平台的系统依赖 |

当前 16 个原生声明包括文件操作 `_withFile`、`_withBytes`、`_withLog`、`_read`、`_write`、`_writeBytes`，时钟 `now`、启动参数 `argCount`、`arg`、诊断输出 `@diagnostics_report`，以及编译器 CLI 的宿主接口 `_string`、`_info`、`_fileKind`、`_sameFile`、`_fs`、`_run`（[std/host.qiu](std/host.qiu)）。二进制接口使用独立的回调签名和只读字节写入参数，保留 `String` 的 UTF-8 约束和数组的借用规则。启动参数来自进程入口。诊断复用标准错误写入，程序清理后返回累计错误状态；测试断言失败复用同一诊断通道和退出状态，不增加原生声明。三个原生目标均复用现有平台能力。宿主接口只提供无便携秋浪等价物的系统设施：可执行文件路径与环境变量查询、宿主目标/进程号/退出状态、文件类型与同文件判断、`mkdir`/`chmod`/`rename`/`unlink`/`rmdir`，以及带参数和可选重定向的子进程启动与等待；这些平台接口集中在 [std/host.qiu](std/host.qiu)，由三个原生后端直接生成系统调用；过渡 C 头文件已随旧 Go 工具链归档到 [legacy/go](legacy/go/README.md)，不再参与构建。

这里只统计 `std/*.qiu` 中直接交给原生实现的函数；旧 C 头文件已不再存在，这些声明由目标原生代码生成器直接实现。

当前构建 `ql` 不需要 Go：用 [`bootstrap/`](bootstrap/README.md) 发布的任一宿主可信引导二进制，仅凭秋浪编译器源码即可重建下一代和运行完整测试。`ql check` 做完整前端与 IR 检查，`emit-ir` 输出 IR；`darwin/arm64` 直接写出带 ad-hoc 签名的 Mach-O，`linux/arm64` 和 `linux/amd64` 直接写出静态 ELF 目标文件或可执行文件，均覆盖完整语言与平台声明、不需要 Go 或 C 工具链。生成的程序无需安装 Go 或 C 编译器；macOS 运行时由 dyld 启动，生成代码不绑定 libSystem 符号而直接使用 Darwin 系统调用，但系统 dyld 仍会加载 OS 自带的 libSystem 体系，作为系统依赖单列；Linux arm64 和 x86-64 完整原生静态程序不依赖 libc 或加载器，直接使用 Linux 系统调用。`emit-c`、磁盘缓存和 `cache` 子命令只存在于归档的 Go 工具链。

## 1. 用秋浪编写标准库

- [x] 提供紧凑的 `byte[]`、借用参数、UTF-8 安全切片与字符串构造。局部动态数组直接返回字符串时复用存储。
- [x] 将整数数学、字符串算法、UTC 解析和格式化迁入秋浪。保留 `now()` 接入系统时钟。
- [x] 通过 [TestNativeInventory](legacy/go/migration_test.go) 明确跟踪剩余原生函数。新增原生依赖需要同步说明理由及退出条件。
- [x] 用秋浪实现 [JSON](std/json.qiu) 的全部 7 个 API，删除 `std/json.h`。校验、查询与组装共用解析器，解码与键匹配共用转义逻辑。保留 128 层上限、代理对检查和重复键取最后一项的规则。
- [x] 将[文件读写](std/files.qiu)的缓冲扩容、UTF-8 校验、部分读写循环和错误映射迁入秋浪。[平台适配层](legacy/go/std/files.h)在打开后立即注册清理，正常返回、提前返回和运行时失败均通过同一清理栈关闭文件。
- [x] 用[秋浪泛型](runtime/collections.qiu)实现 List 和 Map 的扩容、写时复制、查找和删除策略、探测与重建。编译器按使用的操作生成实例，存储接口仅供嵌入的运行时代码使用。

### 第一阶段结束时仍需替换的 C 实现

| 位置 | 剩余职责 | 退出条件 |
| --- | --- | --- |
| [List](legacy/go/runtime/list.h)、[Map](legacy/go/runtime/map.h) | 分配连续存储、槽位访问、元素移动与析构、长度及引用计数维护 | 原生后端能表达类型布局、受检访问、所有权和清理 |
| [字符串](legacy/go/runtime/strings.h) | UTF-8 校验、计数、切片、查找、拼接、转换、比较及键哈希 | 原生运行时支持字节存储和哈希所需的无符号运算 |
| [基础运行时](legacy/go/runtime.go) | 分配、数组调整、检查算术、清理栈、输出和故障注入 | 原生后端与分配器通过相同的内存和错误路径测试 |
| [文件](legacy/go/std/files.h)、[时钟](legacy/go/std/time.h)、[结果宏](legacy/go/std/errors.h) | 打开和关闭文件、传输、读取系统时间、构造平台返回值 | 目标平台有对应的系统调用或系统库接入层 |
| [生成器](legacy/go/codegen.go)、[泛型](legacy/go/generics.go)、[集合](legacy/go/collections.go)、[内存](legacy/go/memory.go) | C 表达式和控制流、类型布局、调用、保留和释放 | 类型化中间表示及原生后端覆盖现有程序 |

**验收** 所有平台无关标准库算法均由秋浪实现。逐项审查运行时原语清单。原生绑定只涉及系统接口或必要的存储操作。每次迁移保持现有 API 和错误行为，运行故障注入与内存测试。

## 2. 独立中间表示和模块构建

- [x] 让符合条件的非泛型标量函数生成[带类型的指令](legacy/go/ir.go)。支持 int、bool、void、局部读写、受检算术、短路表达式、分支、循环、递归和按值调用。记录行列，运行[校验器](legacy/go/ir_verify.go)，由 [C 后端](legacy/go/ir_c.go)消费同一份指令。用 `ql emit-ir` 检查迁移范围。
- [x] 用[对照测试](legacy/go/ir_test.go)比较新旧路径的输出、退出码、错误行和内存计数，覆盖两个方向的跨路径调用。保留原有解析器和类型诊断。
- [x] 支持非泛型标量与数组函数中的 `int[]`、`byte[]` 和整个 [std.arrays](std/arrays.qiu)。覆盖栈数组、借用权限、受检读写、堆分配、字节数组调整大小、提前返回和失败清理。校验器跟踪下标所属数组、调整大小后的有效性和各作用域清理数量。见[专项测试](legacy/go/ir_arrays_test.go)。
- [x] 迁移 `int`、`bool`、`String` 泛型函数实例和字符串操作。显式记录引用保留、替换、临时值清理及 `String(byte[])` 的复制与存储复用。校验器拒绝释放后读取临时值、遗漏清理和复用字节存储后继续写入。见[专项测试](legacy/go/ir_strings_test.go)。
- [x] 支持普通类和泛型类的构造、嵌套字段、值复制、替换、返回和借用。通过 [类测试](legacy/go/ir_classes_test.go) 验证临时字段生命周期、同一对象的冲突借用及失败清理。`Result<T>`、JSON 读取器和日期解析中符合条件的函数已使用 IR。
- [x] 迁移 List 和 Map 及其泛型运行时。用[集合 IR 测试](legacy/go/ir_collections_test.go)验证含集合字段的类、嵌套写时复制、元素生命周期和失败清理。校验器限制内部存储操作的调用范围，检查键值类型和可写权限。
- [x] 迁移 shared 共享对象，校验只读访问、引用计数和失败清理。`shared.new` 把类值复制到引用计数盒，`shared.alias` 增加已有盒的引用，来源临时值在 `shared.guard` 登记前释放。共享绑定及其字段保持只读。见[专项测试](legacy/go/ir_shared_test.go)。
- [x] 让过渡期 C 后端覆盖所有 IR 指令并支持原生函数调用。所有具有秋浪函数体的函数都经过 IR 校验和 C 后端；原生声明继续由 C 平台适配层实现，原生调用追加源码行号参数，普通调用不追加。`emit-ir` 不再输出 `legacy`，旧生成器仅保留用于差分测试。见[原生调用测试](legacy/go/ir_native_test.go)。
- [x] 完成函数级可达性分析。对全部函数实例生成并验证 IR 后，从 `main` 沿 `call` 指令和显式原生回调表计算传递闭包；按完整内部名称裁剪 C 原型、定义、具体泛型实例和未使用的原生 C 模块。`emit-ir` 保留完整已验证 IR 与原生声明，`check` 仍检查全部函数，`legacyC` 保留完整旧输出用于差分。见[可达性测试](legacy/go/ir_reachability_test.go)。
- [x] 在第二阶段单列模块建模：每次编译独立记录有序模块、源码与原生头文件资源、token 区间、声明及实例归属和按类别去重的直接依赖（显式导入、标准库隐式依赖、集合运行时、原生实现依赖）。加载、声明收集和原生输出均使用该结构；用户路径与来源分离，泛型实例继承模板归属，原生实现按声明归属和原生依赖选择。见[模块测试](legacy/go/modules_test.go)。
- [x] 缓存键与失效规则：单列输入建模和计划对比。计算模块输入键（构建上下文、源码与头文件原始资源、按类别去重的直接依赖及目标完整键）、整次检查键（实际加载顺序、全部模块键、全局运行时资源与保守回调表）和旧新快照的失效计划；只建模键和原因，不存储或复用检查结果。见[缓存键测试](legacy/go/cache_keys_test.go)。
- [x] 整次检查结果的内存序列化与往返验证：在正式检查路径提取独立 `CheckedProgram`，以独立结果格式版本、完整 `CheckKey`、确定性载荷和内容校验编码声明、类型、类型定义顺序、全部已验证 IR 与位置；只从当前 `lex`/`imports` 模块环境恢复，重建索引、校验结构并重新运行校验器与可达性，再与正常路径共享 IR/C 输出。普通编译仍完整检查且不编码解码。见 [checked_program_test.go](legacy/go/checked_program_test.go) 和 [checked_codec_test.go](legacy/go/checked_codec_test.go)。
- [x] 为新检查和恢复的程序构建符号与类型布局依赖图。区分签名、函数体、模板实例和跨模块布局的影响，按 C 输出范围比较运行时及原生资源。见[符号依赖测试](legacy/go/symbol_dependencies_test.go)。
- [x] 按模块持久化声明、实例、布局和已验证 IR。通过 `ql cache store|verify|clean` 写入、恢复验证和离线清理。按内容共享模块对象，完整检查键绑定清单，格式升级按版本隔离并重建。见[磁盘缓存测试](legacy/go/module_cache_test.go)。
- [x] 使用 `--cache-dir` 启用整次检查结果复用和函数级增量编译。按函数输入、声明签名与类型依赖复用模块内的 IR，重放实例请求并重新验证。通过 `--cache-stats` 查看命中情况。见[增量编译测试](legacy/go/incremental_test.go)。
- [x] 对照无缓存、冷构建、热构建和单函数增量构建，记录耗时、峰值 RSS、可执行文件与缓存大小，核对命中状态、IR、C 和运行输出。见[基准报告](legacy/benchmarks/benchmarks/README.md)。初测发现单模块压力样例存在大量索引改写。
- [x] 按模块批量发布函数索引，跳过未变化的索引文件，保留内容校验、文件同步和原子替换。见[增量编译测试](legacy/go/incremental_test.go)和[优化前后对照](legacy/benchmarks/benchmarks/README.md)。

**验收** 同一组程序在迁移前后输出、退出码和错误位置一致。修改一个模块只重建受影响的模块。记录冷构建、热构建、峰值内存和产物大小。

## 3. 原生代码生成和运行时

- [x] 首个目标为 macOS arm64。建立 AArch64 编码与 Mach-O 目标文件写出，直接从可达 IR 降低标量整数/布尔函数、值调用（含栈参数）和控制流，保留受检算术、除零/溢出诊断与源码行号。平台层使用 Darwin 系统调用输出和退出，目标文件没有未定义符号；`emit-obj` 输出目标文件并经系统链接器与 C 路径对照。见[原生测试](legacy/go/native_test.go)。
- [x] 将机器码生成扩展到数组、字节数组、类、字符串、集合和共享对象等聚合类型及托管清理。原生运行时用 Darwin `mmap`/`munmap` 分配，统一维护引用计数、清理栈、字符串字节存储和 List/Map 存储；保留借用与写时复制、逐分配点失败注入、边界/UTF-8/集合诊断和分配/保留/峰值计数。可达原生声明仍明确拒绝。见[聚合原生测试](legacy/go/native_aggregate_test.go)。
- [x] 用最小平台层完成时钟、文件句柄等剩余原生声明（`now`、`_withFile`、`_read`、`_write` 等）：`now` 直接使用 `gettimeofday`，文件适配层使用 `open`/`read`/`write`/`close` 系统和同步回调，保留路径缓冲、关闭守卫、分块读写、UTF-8/文件错误和失败清理。全量示例和跨模块标准库程序已切到原生后端，标准库与集合算法保持秋浪实现，底层运行时辅助由原生运行时替代；目标文件仍零未定义符号且不依赖项目 C 运行时。见[平台层原生测试](legacy/go/native_platform_test.go)。
- [x] 用相同输入对照 C 后端与原生后端。保留原生分配计数、失败注入、边界检查与回归样例；已覆盖全部示例、跨模块标准库、时钟与文件故障、UTF-8 边界、逐分配点失败清理，以及标量/聚合/集合压力和分配/保留/存活/峰值计数一致。

**验收** 原生路径不生成 C，不启动 C 编译器，不链接项目的 C 运行时。全量示例、错误路径、容器压力和跨模块程序通过。此时构建编译器本身仍需要 Go。

## 4. 独立链接与跨平台

- [x] 直接写入 Mach-O 可执行文件：在最终布局中解析本地字符串 `ADRP`/`ADD` 重定位，写出 `__PAGEZERO`、`__TEXT`（`__text`/`__const`）与 `__LINKEDIT`，用 `LC_MAIN` 指定入口、`LC_LOAD_DYLINKER` 指定系统 dyld、`LC_BUILD_VERSION`/确定性 `LC_UUID` 描述目标，并嵌入按页 SHA-256 校验的 ad-hoc `LC_CODE_SIGNATURE`。`emit-exe`、`build`、`run` 在 macOS arm64 直接生成并运行，不调用 C 编译器、汇编器、链接器或签名工具；伪造 `CC` 与空 `PATH` 回归确认构建无外部进程。产物无 `LC_LOAD_DYLIB`、无未定义符号；系统 dyld 仍加载 OS 自带 libSystem 栈，单列系统依赖。见[独立可执行文件测试](legacy/go/native_exec_test.go)。
- [x] 增加 Linux x86-64 的 ELF 输出和系统调用层，验证无需 libc 的最小静态程序：自行编码 x86-64 指令并写出 `ET_EXEC`（单个 `RX` `PT_LOAD`、不可执行 `PT_GNU_STACK`、`.text`/`.rodata`/`.shstrtab`，无 `PT_INTERP`/`PT_DYNAMIC`/动态段/符号表，RIP 相对地址直接回填）和 `ET_REL` 目标文件（`R_X86_64_PC32` 重定位、已定义 `_start`、无未定义符号、`.note.GNU-stack`，可由 `ld -static` 链接）。该步运行时仅使用 Linux `write`/`exit_group` 系统调用，覆盖标量 `int`/`bool` 值、栈参数块、递归/互递归、泛型标量实例、条件/循环/短路、受检算术与行号诊断以及字符串字面量输出；后续扩展见下一项。已在 linux/amd64 容器和只含生成二进制的空 chroot 中运行，`emit-*` 支持 `--target linux/amd64` 且产物确定。见[独立可执行文件测试](legacy/go/native_exec_test.go)和 [ELF 与 Linux 测试](legacy/go/native_elf_test.go)。
- [x] 将 Linux x86-64 原生覆盖从标量最小静态程序扩展到完整语言与平台声明：复用共享原生降级，经内部 AArch64 形态指令翻译到 x86-64（内存寄存器文件与 Linux 系统调用桥），支持字符串运行时、`int[]`/`byte[]`、类和泛型实例、`List`/`Map` 写时复制、`shared` 共享对象、逐分配点失败注入与内存统计，以及 `now`/文件读写追加平台声明。未知可达原生声明返回明确错误，Linux 宿主 `build`/`run` 直接生成并运行静态 ELF。无 libc 静态 ELF 验收、确定性、目标文件重定位与 `ld -static` 链接、完整聚合/集合/共享/平台执行、与 C 基线的输出/诊断/退出码/计数差分均通过。见[ELF 与 Linux 测试](legacy/go/native_elf_test.go)。
- [x] 扩展到 [Linux arm64](legacy/go/native_linux_aarch64.go)。共享 AArch64 编码器和 ELF 布局，支持静态可执行文件、目标文件、宿主构建与运行。[ELF 测试](legacy/go/native_elf_test.go)检查无动态依赖、缓存前后产物一致和成对重定位。在无 libc 的 Linux arm64 空白容器中验证标准库示例及 LLD 静态链接产物，与 macOS C 基线对照输出、诊断、退出码及内存计数，集合样例覆盖全部五个分配失败点。
- [x] 检查产物的动态依赖和构建时调用的外部进程，按平台公布结果。macOS arm64：构建命令不启动外部进程（`run` 仅启动产物），产物无声明动态库和未定义符号，运行依赖系统 `/usr/lib/dyld` 及其加载的 libSystem 体系，暂不标记为无系统库目标。Linux x86-64 完整原生覆盖：`emit-obj`/`emit-exe`/`build`/`run` 不启动外部进程（伪造 `CC` 与空 `PATH` 的聚合/集合/平台程序回归通过），`ET_EXEC` 无 `PT_INTERP`/`PT_DYNAMIC`/动态段/未定义符号，不依赖 libc 或加载器，直接使用 `mmap`/`munmap`、`open`/`read`/`write`/`close`、`gettimeofday`、`exit_group`，已在 linux/amd64 容器和空 chroot 中运行完整程序，`readelf -d` 无动态段，完整目标文件经 `ld -static` 链接后可运行。Linux arm64：无解释器或动态段，直接使用 Linux 系统调用，文件打开使用 `openat`。空 `PATH` 下的构建和运行通过。

**验收** 使用发布的 `ql` 在无 C 开发工具的干净环境完成构建和运行。macOS 仍可能需要系统提供的 libSystem，必须单列。无 libc 的目标单独验收，只有通过动态依赖检查的平台才标记为无 libc。macOS arm64 已通过空 `PATH`/伪造 `CC` 构建与运行检查；Linux x86-64 完整原生覆盖已通过无动态依赖检查、空 `PATH`/伪造 `CC` 构建和空 chroot 运行检查，标记为无 libc。Linux arm64 已通过静态依赖检查和空白容器执行，标记为无 libc。

## 5. 编译器自举与移除 Go

- [x] 支持[多文件程序](examples/modules/main.qiu)。`import local.report.summary;` 从入口目录加载本地源码，支持嵌套导入、共享依赖去重、私有名称、循环诊断、跨文件泛型和增量构建。见[模块加载器](legacy/go/local_modules.go)和[回归测试](legacy/go/local_modules_test.go)。
- [x] 用 [std.args](std/args.qiu) 提供 `argCount()`、`arg(i)` 和 `args()`，通过 `ql run 文件.qiu -- 参数...` 转发参数。macOS arm64、Linux arm64、Linux amd64 和 C 后端共用从 0 开始且不含程序名的语义。见[示例](examples/args.qiu)和[参数测试](legacy/go/args_test.go)。
- [x] 在 [std.files](std/files.qiu) 实现 `readBytes`、`writeBytes`、`appendBytes`，支持任意字节、缓冲区不足时返回所需长度及重试。文本接口继续验证 UTF-8。见[二进制复制示例](examples/binary.qiu)和[回归测试](legacy/go/binary_files_test.go)。
- [x] 补齐[编译器诊断](legacy/go/diagnostics.go)。命令行显示源码行、列指示和关联位置。[std.diagnostics](std/diagnostics.qiu) 支持连续报告错误，程序完成清理后以状态码 1 退出。见[诊断测试](legacy/go/diagnostics_test.go)。
- [x] 实现测试运行器。`ql test 文件.qiu` 加载入口及本地用户模块，收集以 `test` 开头且后续字符不小写的无参数非泛型 `void` 函数，在源码末尾追加按测试名分发的 `main`（保持原行列不变），编译一次后为每个测试启动独立进程。新增 [std.test](std/test.qiu) 提供 `expect`、`expectInt`、`expectBool`、`expectString` 和 `fail`，通过 `std.diagnostics` 连续报告失败并复用退出状态，不新增原生声明；`std.test` 隐式依赖 `std.args` 和 `std.diagnostics`。运行器输出逐测试的 `PASS`/`FAIL`、缩进失败输出和汇总，支持 `--release`、`--cache-dir`、`--cache-stats`；原生宿主不启动外部进程，其他宿主过渡使用 C 后端。见[测试运行器测试](legacy/go/test_runner_test.go)和[测试示例](examples/tests/strings_test.qiu)。
- [x] 用秋浪重写词法分析器。[compiler/lexer.qiu](compiler/lexer.qiu) 提供 `Token`、`LexResult`、`lexBytes` 和 `lexSource`，镜像 Go 前端 `text/scanner` 配置：Unicode 标识符、Go 风格字符串转义、跳过行/块注释、连续十进制数字合并、双字符运算符、首字符 BOM、CRLF、按码点计数的列，以及非法 UTF-8、NUL、未终止字符串/注释和转义错误的准确位置。Unicode 字母与数字分类使用由 Go 1.27.1（Unicode 17.0.0）生成的完整区间表。见[秋浪词法测试](compiler/lexer_test.qiu)和[Go 差分测试](legacy/go/lexer_rewrite_test.go)。
- [x] 用秋浪重写语法分析器。[compiler/ast.qiu](compiler/ast.qiu) 定义节点数组与子节点下标形式的 AST，保留每个节点的文件名、行列和字节偏移；[compiler/parser.qiu](compiler/parser.qiu) 递归下降解析导入、类与泛型参数、函数和标准库原生声明、参数 `mut`/数组、局部变量、`shared`、`if`/`else`、`while`、`return`、`println`、赋值、调用、方法调用、字段与下标、全部运算符优先级、泛型调用、集合字面量、`List()`/`Map()`、`String(...)` 和 `new` 数组。语法阶段检查重复导入、重复声明、重复字段/参数/类型参数、局部变量重复、不可达语句、`byte` 非数组声明、数组字面量/`new` 元素匹配和 `return` 形态；类型、借用、入口签名和缺失返回路径留给后续阶段。见[秋浪语法测试](compiler/parser_test.qiu)和[Go 差分测试](legacy/go/parser_rewrite_test.go)。
- [x] 用秋浪重写类型与借用检查。[compiler/checker.qiu](compiler/checker.qiu) 提供 `checkModules`、`checkSource`、`checkBytes`、`CheckResult` 和 `CheckedProgram`，在扁平 AST 上完成类型模式与参数数量、值类型循环和展开限制、入口和缺失返回路径、类字段/构造、数组与 `String()`/整数/字符串字面量校验、泛型推断和具体实例检查、集合字面量/方法/下标及运行时泛型实例化、容器存储操作、`shared` 仅类类型和只读别名，以及持续到调用后续实参求值结束的根借用冲突检查。成功结果保存每模块节点表达式类型、解析目标、借用根和标志，以及已检查函数、具体类型定义、受管类型和原生声明。`ModuleInput.prefix` 限定模块私有名称，诊断保留关联位置。Go 对照验证有效程序的函数/类型/受管类型顺序，并对错误位置、消息、关联位置和诊断行逐项比较；差分工具还加载本地、标准和集合运行时模块，并自检检查器自身。见[秋浪检查测试](compiler/checker_test.qiu)和[Go 差分测试](legacy/go/checker_rewrite_test.go)。
- [x] 用秋浪重写中间表示。[compiler/ir.qiu](compiler/ir.qiu) 从秋浪检查结果构造结构化 IR（函数、类、指令、参数与清理信息），`buildIR` 为全部已检查函数（含不可达函数和具体泛型实例）按 Go 前端相同的求值顺序、临时槽和源码位置生成指令，`verifyFunctionIR`/`verifyProgramIR` 按 Go 校验器检查槽位类型、借用、临时值顺序、清理栈、数组下标来源、集合存储操作、字符串字面量和控制流，`reachableIR` 沿 `call` 与显式原生回调表计算可达闭包并保留缺失声明/回调错误，`dumpIR` 输出与 `emit-ir` 逐字节一致的文本。为精确记录结束、括号、条件右括号和 `else` 位置扩展了 [AST](compiler/ast.qiu) 与[语法分析器](compiler/parser.qiu)，并让[检查器](compiler/checker.qiu) 导出每函数实例独立的类型/目标/根/标志快照和结构化声明。见[秋浪中间表示测试](compiler/ir_test.qiu)、[Go 差分测试](legacy/go/ir_rewrite_test.go) 和[差分工具](compiler/ir_dump.qiu)。
- [x] 用秋浪重写机器码生成。[compiler/native_codegen.qiu](compiler/native_codegen.qiu) 消费已验证 IR，从 `main` 沿 `call` 与原生回调裁剪可达函数，为 `darwin/arm64`、`linux/arm64` 和 `linux/amd64` 生成已解析机器码镜像；[compiler/native_state.qiu](compiler/native_state.qiu)、[compiler/native_asm.qiu](compiler/native_asm.qiu) 和 [compiler/native_x86.qiu](compiler/native_x86.qiu) 编码 AArch64、解析分支与 ADRP/ADD 标签地址、驻留字符串并记录重定位，同时把同一 AArch64 形态指令翻译到 x86-64（内存寄存器文件、Linux 系统调用桥和物理入口）；[compiler/native_runtime.qiu](compiler/native_runtime.qiu)、[compiler/native_runtime_ops.qiu](compiler/native_runtime_ops.qiu) 和 [compiler/native_platform.qiu](compiler/native_platform.qiu) 生成系统调用、带单页空闲链表复用的分配器、清理栈、统计、字符串、数组、哈希、环境变量和平台声明助手；[compiler/native_types.qiu](compiler/native_types.qiu) 实现类型布局与 keep/retain/drop/release/集合清理；[compiler/native_lower.qiu](compiler/native_lower.qiu) 规划栈帧并降低全部 IR 指令。镜像输出、字流/代码、只读字符串、符号地址、字符串修正和入口与 Go `nativeImage`/`amd64Image` 逐字节一致。见[秋浪机器码测试](compiler/native_test.qiu)、[Go 差分测试](legacy/go/native_rewrite_test.go) 和[差分工具](compiler/native_dump.qiu)。
- [x] 用秋浪重写链接。[compiler/native_link.qiu](compiler/native_link.qiu) 消费已解析机器码镜像，生成 `darwin/arm64` Mach-O 目标文件和可执行文件（段/节、加载命令、符号表、ADRP/ADD 重定位、字符串地址修补、`LC_UUID` 与按 4 KiB 页计算 SHA-256 CodeDirectory 的 ad-hoc 签名及 SuperBlob）以及 `linux/arm64`/`linux/amd64` 静态 ELF 可执行文件和可重定位目标文件（程序头、节头、`.rela.text`、`.symtab`/`.strtab`、GNU 栈标记、ARM64 ADRP/ADD 与 x86-64 PC32 重定位及最终地址修补），ARM64 文本段按 4 KiB 对齐；[compiler/sha256.qiu](compiler/sha256.qiu) 以纯秋浪实现 SHA-256，支持任意输入切片。秋浪产出的对象/可执行文件与 Go `ObjectForTarget`/`ExecutableForTarget` 逐字节一致。见[秋浪链接测试](compiler/link_test.qiu)、[Go 差分测试](legacy/go/link_rewrite_test.go) 和[差分工具](compiler/link_dump.qiu)。
- [x] 用秋浪重写 CLI。[compiler/cli.qiu](compiler/cli.qiu) 实现参数解析与用法校验、`check`/`emit-ir`/`emit-obj`/`emit-exe`/`build`/`run`/`test` 驱动、输出路径保护与临时文件原子替换、源码/关联诊断摘录及测试运行器（发现、追加 `main`、单独进程、日志缩进和汇总）；[compiler/loader.qiu](compiler/loader.qiu) 统一入口/本地/标准库/集合运行时加载与私有名称限定，[compiler/cli_dump.qiu](compiler/cli_dump.qiu) 为 CLI 入口。[std/host.qiu](std/host.qiu) 和 [std/host.h](legacy/go/std/host.h) 定义并实现 CLI 所需的六个宿主平台声明，Go 与秋浪的 `darwin/arm64`、`linux/arm64`、`linux/amd64` 机器码生成器均加入对应系统调用助手（Darwin `fork`/`proc_info`/`lstat64`，Linux `clone`/`newfstatat`/`renameat`/`mkdirat`/`fchmodat`/`unlinkat`/`readlinkat`/`dup3` 及 x86-64 系统调用桥条目）；原生镜像与 Go 逐字节一致。`--cache-dir`/`--cache-stats` 选项继续解析并接受，但缓存持久化与过渡 `emit-c` 仍由 Go 引导编译器提供，不改变正式 `ql` 的 Go 实现。见[秋浪 CLI 测试](compiler/cli_test.qiu)、[Go 差分测试](legacy/go/cli_rewrite_test.go) 和[宿主接口测试](legacy/go/native_host_test.go)。
- [x] 用最后一版 Go 编译器生成第一代秋浪编译器。AArch64 内部标签地址由 ±1 MiB 的 ADR 改为 ADRP/ADD 页相对序列，Mach-O/ELF 对象与可执行文件的 ARM64 文本段按 4 KiB 对齐，Go 与秋浪机器码生成器和链接器同步更新；共享原生分配器在运行时状态（偏移 96，状态大小 112）中增加 16 KiB 单页空闲链表，复用已释放块并清零载荷，保持分配/保留/存活/峰值计数、`QIU_MEMORY_TEST` 限制和故障注入语义，完整自检从约 10.5 分钟降至约 30 秒。Go 原生后端生成第一代 `compiler/cli_dump.qiu`，第一代生成第二代，第二代生成第三代；[自举测试](legacy/go/bootstrap_test.go) 固定输入路径、仓库根工作目录、显式 `--target`、固定构建环境和无缓存/发布选项，逐字节比较第二代与第三代产物（macOS arm64 本次验证三代产物逐字节相同）；CLI、机器码和链接差分测试工具也改由 Go 原生后端构建。见[链接测试](compiler/link_test.qiu)、[Go 差分测试](legacy/go/link_rewrite_test.go)、[原生差分测试](legacy/go/native_rewrite_test.go)和[自举测试](legacy/go/bootstrap_test.go)。
- [x] 将依赖 Go 的测试驱动和生成工具迁移到秋浪，并发布可复验的引导编译器、校验值和重建说明，归档旧工具链。新增 [compiler/bootstrap_tool.qiu](compiler/bootstrap_tool.qiu)，用秋浪实现 `verify`（核对 `bootstrap/SHA256SUMS`）、`manifest`（重新生成校验值清单）、`rebuild`（用上一版编译器生成第二代、第二代生成第三代并逐字节比较且核对发布校验值）、`test`（完整测试套件）和 `all`；新增 [tests/language_test.qiu](tests/language_test.qiu)、[tests/stdlib_test.qiu](tests/stdlib_test.qiu) 和 [tests/files_test.qiu](tests/files_test.qiu) 补齐语言、标准库、文件与宿主接口端到端覆盖。发布 `darwin/arm64`、`linux/arm64`、`linux/amd64` 三个目标的可信引导二进制、[SHA256SUMS](bootstrap/SHA256SUMS) 及[来源/信任/重建/容器复验说明](bootstrap/README.md)，均由最后一版 Go 编译器从 `compiler/cli_dump.qiu` 生成；三个目标均验证第二代 == 第三代 == 引导产物，macOS arm64 宿主完整 `all` 通过，Linux arm64 空容器和 Linux amd64 容器的 `rebuild`/`test` 通过。旧 Go 编译器、差分测试、C 头文件与旧基准归档到 [legacy/go](legacy/go/README.md) 和 [legacy/benchmarks](legacy/benchmarks/README.md)，不再参与当前构建。旧 Go 自举测试见 [legacy/go/bootstrap_test.go](legacy/go/bootstrap_test.go)。

**验收** 在移除 Go、C 编译器和开发包的机器上，仅用上一版秋浪编译器与项目源码重建编译器、标准库并执行完整测试。第二、三代产物可复现。首次从源码启动仍需可信的引导二进制，持续保留其来源与复验流程。

首次验收结果（`ea8c797`）：`darwin/arm64`、`linux/arm64`、`linux/amd64` 的发布引导二进制均通过秋浪 `verify`，第二代和第三代逐字节一致且与对应 `SHA256SUMS` 一致；完整秋浪测试套件（11 个测试文件、62 个测试函数、13 个示例、CLI/诊断/输出保护和三目标产物检查）在 macOS arm64 宿主、Linux arm64 空白容器和 Linux amd64 容器中通过。首次引导来源固定为提交 `63f60f4` 的 Go 编译器与 `compiler/cli_dump.qiu`，归档源码和引导说明保留长期复验流程。

### 修复与历史复验（`78f3152`）

本次修复了 Unicode 测试发现、空参数处理、清单校验和输出替换。macOS arm64 上 `ql-bootstrap all` 通过，第二代、第三代和引导产物逐字节一致。三个目标分别由归档 Go 编译器、上一版和新版秋浪编译器生成，同一目标的产物一致。当时的 Linux 容器复验仅覆盖 Unicode 测试发现，完整三平台记录见下方 6.3。

## 6. 日常开发与发布复验

[发布工具](compiler/bootstrap_tool.qiu) 的 `_rebuild` 先比较第二代与第三代，再核对已发布的 `SHA256SUMS`。这个流程可以复现一个版本。开发时，即使新源码已经稳定自举，只要生成的字节发生变化，旧清单就会让命令失败。

- [x] **6.1 首个改动**　提取两代构建和逐字节比较的公共逻辑（`_resolveCompiler` 统一宿主目标、默认引导编译器和可执行性检查，`_checkCleanEnv` 统一拒绝测试/故障注入变量，`_buildGenerations` 只把两代产物写入临时目录并逐字节比较）。新增候选命令 `ql-bootstrap selfcheck [--compiler 上一版编译器] [--out 输出路径]`：用上一版编译器构建当前源码，比较两代产物并显示新摘要，随后用第二代执行现有完整测试套件；不读取或要求 `SHA256SUMS` 匹配。默认只写临时目录；`--out` 可选保留第二代，仅在两代比较和完整测试都通过后原子写出，并拒绝覆盖发布引导产物或正在使用的编译器。`verify`、`rebuild` 和 `all` 保留原有发布校验语义。
- [x] **6.2 发布工具回归测试**　在 [compiler/bootstrap_tool.qiu](compiler/bootstrap_tool.qiu) 增加 `_runReleaseToolChecks` 并接入 `_runSuite`（`test`、`selfcheck`、`all` 均执行）：在独立临时目录中用三个目标的模拟产物和 `SHA256SUMS` 覆盖清单缺项、产物缺失、重复项、格式错误、校验值不一致、`manifest` 写入失败（保留原有可执行输出）、`selfcheck`/`rebuild` 非法输出路径（保留已有文件或目录），并确认成功 `manifest` 重写后 `verify` 通过且 `.qiu-*` 临时目录已清理；另直接验证 `_newTool`/`_cleanup` 不遗留临时工作目录。每个用例核对退出状态、完整 stdout/stderr 诊断、原有输出内容和目录清理。
- [x] **6.3 三平台复验**　对同一源码版本（`f677deb`，同一组 `bootstrap/` 引导文件和 `SHA256SUMS`）分别记录宿主、引导版本、第二代/第三代产物摘要和测试结果：[bootstrap/README.md](bootstrap/README.md#三平台复验记录) 与 [README.md](README.md#引导复验记录) 用独立列记录 macOS arm64 交叉生成结果和各宿主实际运行结果。macOS arm64 宿主以及 Linux arm64 `qiu-scratch:test`、Linux amd64 `alpine:3.20` 两个容器均完成完整 `all`（含完整测试套件、13 个示例、发布工具回归检查、三目标确定性检查和宿主产物实际运行）；交叉生成三个目标编译器与已发布引导产物逐字节一致。后续发布沿用[容器复验步骤](bootstrap/README.md#linux-容器复验)。

**验收**　用同一份引导文件验证下表，执行前后 `bootstrap/` 内容保持不变。

| 场景 | 开发自检 | 发布复验 |
| --- | --- | --- |
| 发布源码、两代相同、清单匹配、套件通过 | 通过 | 通过 |
| 修改 CLI 帮助文本，两代相同、套件通过、与旧清单不同 | 通过并显示新摘要 | `rebuild` 报告不匹配，保留原有 `--out` |
| 两代产物不同 | 失败，报告两份摘要 | 失败，保留原有 `--out` |
| 两代和清单一致，测试失败 | 失败，定位到用例 | `all` 失败 |

6.1 验证记录（macOS arm64 宿主，使用已发布的 `bootstrap/ql-darwin-arm64`，摘要 `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88`）：

- 未修改源码运行 `selfcheck --out <新路径>`：第二代 == 第三代 == 引导产物，完整测试套件通过，`--out` 产物与引导产物逐字节一致，耗时约 2 分 46 秒，退出后没有遗留临时工作目录。
- 临时修改 CLI 帮助文本后运行 `selfcheck --out <已存在可执行文件>`：第二代 == 第三代，显示新摘要 `eb0f226e54aec4b8c0755a06b72acbf5d4ad25c8065ab437bc56bacb74b76730`，完整测试套件通过并原子替换输出；同一 `--out` 上运行 `rebuild` 报告与发布清单不匹配并保留原有输出字节。执行前后 `bootstrap/` 中的引导产物和 `SHA256SUMS` 摘要保持不变；验证后已恢复源码。

6.2 验证记录（macOS arm64）：`ql-bootstrap test --compiler ./ql` 完整套件通过（约 1 分 24 秒），`ql-bootstrap selfcheck` 通过（约 2 分 38 秒，第二代 == 第三代 == 引导产物 `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88`，套件中 9 项发布工具检查全部通过，退出后无临时工作目录残留）。检查过程只使用独立临时目录，不修改 `bootstrap/` 中的发布产物和 `SHA256SUMS`。

6.3 验证记录（源码 `f677deb`，同一组 `bootstrap/` 引导文件和 `SHA256SUMS`）：

- 三平台完整 `all`：macOS arm64 宿主（约 3 分 12 秒）、Linux arm64 `qiu-scratch:test` 容器（约 2 分 40 秒）、Linux amd64 `alpine:3.20` 容器（QEMU 模拟约 10 分 54 秒）均通过；每个目标第二代 == 第三代 == 已发布引导产物，完整测试套件（含 9 项发布工具回归）、13 个示例、三目标确定性检查和宿主原生/静态 ELF 实际运行全部通过；执行前后 `bootstrap/` 中发布产物和 `SHA256SUMS` 不变。具体宿主、引导版本、两代摘要、交叉生成与宿主实际运行结果见 [三平台复验记录](bootstrap/README.md#三平台复验记录)。
- 交叉生成：在 macOS arm64 宿主用 `bootstrap/ql-darwin-arm64 emit-exe compiler/cli_dump.qiu --target <target>` 生成的 `darwin/arm64`、`linux/arm64`、`linux/amd64` 编译器，摘要分别与三个已发布引导产物一致。
- 场景 3（两代不同）：用临时伪编译器使两代返回不同字节，`selfcheck`、`rebuild`、`all` 均以状态 1 失败并报告 `gen2=1e0f477820f5c0283dd8d2d8e56a23f5bb03c1717b437fd5e0c159528d97b5bb gen3=11f999e7bfd273c894cea803746a68e3f4d99b121b9bc29b12fed30b2598e616`；`selfcheck` 和 `rebuild` 的原有 `--out` 内容保持不变，`all` 在清单校验后失败。
- 场景 4（两代与清单一致、套件失败）：在独立临时工作树中临时改错 `tests/language_test.qiu` 一个断言，`selfcheck` 与 `all` 均完成两代比较并通过发布清单校验，随后在 `tests/language_test.qiu` 报告 `FAIL testArithmeticAndControl`（`intentional suite failure`）并以状态 1 失败；`selfcheck --out` 保留原有输出。验证后已清理临时工作树并恢复源码。

### 待解决的平台兼容性问题

- [ ] **macOS 15 arm64**　[首次 CI 日志](https://github.com/qiudaozhang/qiulang/actions/runs/51898971178/job/160457703581) 显示三份引导文件的校验值均匹配，随后运行 `./bootstrap/ql-darwin-arm64 build compiler/bootstrap_tool.qiu -o ./ql-bootstrap` 时发生段错误，退出码 139。[macOS 26 同一流程通过](https://github.com/qiudaozhang/qiulang/actions/runs/51899228223)，15 上的根因尚未确定。
  - 在 macOS 15 arm64 记录系统版本、引导文件摘要和崩溃位置，依次运行 `--help`、`check examples/hello.qiu` 和上述构建命令，定位首次失败的步骤。
  - 验收时在 15 和 26 上分别从干净检出构建工具并通过 `selfcheck`，记录两代摘要与完整测试结果，再将 15 加入持续验证。

## 7. 构建性能与资源开销

- [x] **7.1 建立秋浪基准**　固定小程序 `examples/hello.qiu`、多模块程序 `examples/modules/main.qiu` 和编译器 `compiler/cli_dump.qiu`。同机同目标分别测量 `check`、`emit-ir`、`emit-exe`，另测 `test compiler/cli_test.qiu`。记录版本、首次耗时、预热后至少五次的中位数、峰值内存和产物大小。旧 Go 基准仅作历史参考。见[采集方法、两轮原始数据和报告](benchmarks/README.md)。
  - 基准发现 `dumpIR` 反复复制已生成文本。改为按行构造并统一合并后，编译器源码的 `emit-ir` 从首轮超过 300 秒未完成，变为预热后中位数 33.48 秒。多模块示例的 IR 输出中位数从 86.0 ms 降至 35.9 ms。
- [x] **7.2 减少重复解析**　[测试入口](compiler/cli.qiu) 复用发现阶段加载的模块图。[加载器](compiler/loader.qiu) 仅重新解析追加了 `main` 的入口，保留私有名称前缀和依赖顺序，更新入口语法树和文件结束位置。
  - macOS arm64 的 `selfcheck` 通过，包含多模块测试顺序、同名私有函数和源码诊断回归检查。`compiler/cli_test.qiu` 的 28 个依赖各解析一次，预热后耗时中位数从 32.245 秒降至 30.576 秒。见[逐模块计数和同机测量](benchmarks/README.md#测试编译中的模块复用)。
- [x] **7.3 控制日志内存**　[std.files](std/files.qiu) 的 `printIndentedFile` 通过原生回调借用标准输出，按 16 KiB 分块读写，逐字节保留超长单行和跨块 UTF-8。发布工具用 `readFileLimited` 限制每个输出流为 64 KiB，读取失败或超限时报告错误。为兼容现有引导文件，构建工具先编译只负责生成可执行文件的 [seed.qiu](compiler/seed.qiu)。
  - [同机日志测量](benchmarks/README.md#失败日志内存) 中，新版处理 1 MiB 和 64 MiB 日志时的峰值 RSS 均为 35.6 MiB。macOS arm64 完整 `selfcheck` 通过；Linux arm64 和 amd64 在容器中验证了原生日志输出，7.3 和 7.4 已通过[三平台 CI](https://github.com/qiudaozhang/qiulang/actions/runs/51908546487)。

- [x] **7.4 分配统计与性能定位（P0）**　按请求大小统计次数，记录存活请求字节峰值，与操作系统报告的 RSS 对照。见[采集方法](benchmarks/README.md#分配统计)。

- [x] **7.5 小对象分配（P0）**　[分配器](compiler/native_runtime.qiu) 将 16 KiB 页按 10 档切分，保留 16 字节头部和对齐。按档复用并清零，超过 16368 字节的请求独立映射并释放。小对象页在进程退出前保留，分档高水位仍可能影响长时间运行的程序。
  - [Linux AMD64 后端](compiler/native_x86.qiu) 固定映射 10 个热点寄存器，直接编码访存、加法及系统调用，保留其余寄存器的内存槽位。见[同机数据](benchmarks/README.md#小对象分配与-amd64-后端)。

- [x] **7.6 减少引用计数操作（P0）**　[原生函数规划](compiler/native_lower.qiu) 将紧邻复制、释放的临时值槽位移交给局部变量或返回值。在没有可写参数、字符串替换及其他非临时清理记录时借用字符串参数。固定输入下编译器检查和 CLI 测试的 retain 次数均减少约 7.3%，见[引用计数对照](benchmarks/README.md#引用计数对照)。

- [x] **7.7 优化语法树、中间表示和集合**　[类型检查器](compiler/checker.qiu) 按模块区间写入 AST 标注，独立保存泛型实例的函数体标注，复用私有名称前缀。[IR 校验器](compiler/ir.qiu) 按栈偏移管理作用域内的名字和临时值。固定输入的 `check` 五轮中位数从 20.81 秒降至 0.58 秒，完整 IR 逐字节一致。见[分阶段测量](benchmarks/README.md#标注和作用域开销)。

- [x] **7.8 缩短 CI 反馈时间**　[CI](.github/workflows/ci.yml) 对指定纯文档 PR 做轻量检查，其他 PR 在 Linux ARM64 上比对两代编译器并运行完整套件。主分支和手动 CI 保留三平台 `selfcheck`，基准继续手动运行。见[本地流程对照](benchmarks/README.md#pr-检查耗时)。

- [x] **7.9 降低引导成本**　将 CLI 的输出路径保护、文件写入和字节转换抽到 [cli_output.qiu](compiler/cli_output.qiu)，引导工具与 CLI 共用同一套规则，但引导工具不再通过 `local.cli` 重复检查编译器前端和后端。主分支仍先由发布编译器构建工具，再由工具运行完整 `selfcheck`，保留可信引导文件校验、seed 构建、第二代与第三代完整编译器逐字节比较及完整测试套件。macOS arm64 同机单轮从构建工具到自检完成由 126.6 秒降至 98.9 秒（工具构建 35.1→2.6 秒）；Linux arm64 容器由 87.3 秒降至 49.2 秒（工具构建 34.8→2.2 秒）。macOS arm64、Linux arm64 和 Linux amd64 的完整 `selfcheck` 均通过。见[引导构建耗时](benchmarks/README.md#引导构建耗时)。

**性能目标**　同机测量 `check compiler/cli_dump.qiu`，近期峰值 RSS 低于 512 MiB、耗时低于 15 秒，长期低于 128 MiB、3 秒。三平台 CI 以最慢任务为准，近期低于 4 分钟，长期低于 2 分钟。以上为优化目标，暂不作为 CI 硬性门槛。

**验收**　测试编译时每个依赖仅解析一次，测试顺序和源码诊断保持一致。日志用例覆盖跨块 UTF-8、超长单行和连续空行，性能数据见[基准报告](benchmarks/README.md)。后续变更继续使用阶段 6 的开发自检。

## 8. 多模块项目与增量构建探索

- [x] **8.1 固定模块行为**　在 [loader_test.qiu](compiler/loader_test.qiu) 增加共享依赖只加载一次与解析顺序、循环导入依赖链和导入语句位置、跨模块私有同名符号、不同入口路径规范化以及测试分发复用已加载模块的回归样例。新增跨模块测试示例 [examples/modules/tests.qiu](examples/modules/tests.qiu) 验证测试发现范围；[README 多文件程序](README.md#多文件程序)记录示例依赖顺序、错误定位和测试发现规则。完整测试套件更新为 13 个测试文件、69 个测试函数，macOS arm64 和 Linux arm64 完整 `selfcheck` 通过。
- [x] **8.2 评估缓存收益**　在 macOS arm64 临时插桩编译器上分阶段测量 `check` 与三目标 `emit-exe`：读取、词法、语法约 95 ms，仅占 `check` 约 18%、macOS `emit-exe` 约 1%；主要耗时是 Mach-O 链接与 ad-hoc 签名（约 6.1 秒，约 83%）以及原生机器码生成（约 0.6–0.7 秒）。解析开销不足以支撑磁盘缓存原型，按路线图优先关注实测最慢的链接/签名与机器码生成阶段。见[分阶段耗时与缓存评估](benchmarks/README.md#分阶段耗时与缓存评估)。
- [x] **8.3 决定选项语义**　基于 8.2 暂不启用磁盘缓存：`--cache-dir`/`--cache-stats` 保留兼容解析且不创建缓存目录，始终执行完整检查；`cache` 子命令返回明确不可用错误。CLI 帮助、README、`cli_test.qiu` 和引导工具集成检查同步覆盖该语义。未启用缓存，因此不进行缓存开/关对照；不满足「重复构建有稳定收益且资源开销可接受」的纳入条件。

**验收**　分别测量全量构建、无改动重建、修改叶模块、修改公共接口和删除依赖。每种场景都与关闭缓存的结果比较，退出码、诊断、IR 和目标文件必须一致。只有重复构建有稳定收益且资源开销可接受时，才将缓存纳入日常构建。

## 9. 与 Go 对比的性能目标

[与 Go 的对比基线](benchmarks/README.md#与-go-的对比基线) 固定了等价程序、采集器、原始样本和本机基线（Apple M4，macOS 26.7.3 arm64，Go 1.27.1）。以下目标继续使用同一口径：运行耗时取交替顺序的 15 轮中位数，构建与编译按同机中位数，资源取峰值 RSS 与产物字节数。当前值与近/长期目标见基准报告的候选目标表；每个阶段的验收都要求输出、退出码和诊断与优化前一致；非代码生成优化保持 IR 与目标文件逐字节不变，代码生成优化按新指令序列重新生成目标文件并保持三目标确定性、等价输出和完整测试套件。

- [ ] **9.1 降低 macOS 链接与签名开销（P0）**　初次基线合成 1,500 函数项目 `ql build` 为 5,119 ms（Go 热缓存 66 ms、空 GOCACHE 1,100 ms），其中约 4.2 秒用于纯秋浪 SHA-256、内容哈希和逐页签名。先以 256×256 字节 XOR 表、直接 `int[]` 状态/消息表和每可执行文件共享哈希表降至 2,651 ms；随后在原生后端加入标量常量折叠、局部槽合并、冗余读写消除、2 的幂除法/取余强度削减，并将 SHA 轮函数展开为内联字节查表计算，当前合成构建 620.97 ms（达到近期 ≤1,000 ms），小型程序构建 6.1–35.0 ms（Go 热构建 0.08–0.35×）；长期 ≤500 ms 尚未达到，合成热构建仍为 Go 的 9.50×。代码生成优化会按预期重排并缩小机器码（合成产物 1,172,464→495,472 B），UUID、页摘要和 ad-hoc 签名仍按新内容正确生成，运行输出与三平台确定性检查保持一致。后续继续优化 SHA 内层查表、检查/对象生成和运行时助手；不得跳过签名。需同步覆盖 SHA 测试向量、Mach-O 签名测试、三目标确定性检查和完整自检。
- [x] **9.2 改善原生代码生成（P0）**　2026-12-28 全部近期与长期指标均已达成：当前同机运行耗时为 Go 的 `loop` 1.65×、`fib` 1.20×、`strings` 1.94×、`collections` 1.46×、`objects` 1.17×、`json` 3.65×、`hello` 0.69×；近期目标 `loop` ≤4×、`fib` ≤2.5×、`strings` ≤6×、`collections` ≤2.5×、`objects` ≤2×、`json` ≤8×、启动保持 ≤1× 与长期目标 `loop` ≤2×、`fib` ≤1.5×、`strings` ≤3×、`collections` ≤1.5×、`objects` ≤1.3×、`json` ≤4× 均已达到（`strings`/`json` 同时结合 9.3 标准库优化）。本轮在已有标量常量折叠、槽合并、冗余 load/store 消除、幂除法/取余强度削减和 String 借用复用基础上，新增：热标量槽寄存器分配（x19–x27）与直接寄存器操作数/结果、相邻结果的零槽转发链、比较与条件分支融合、AArch64 `LDP` 载入数组描述符、无符号单次边界/字节检查、常量移位移除范围检查；标量/容器/类引用与只读 String 参数的寄存器传参 ABI（String 直接传描述符指针，原生声明与平台回调保留参数块，类返回才保存 x8）；内联 `string.byteAt`/`string.byteLength`、类字段指针直连读取及 `class.new` 临时 String 所有权移动；清理守卫内联 push、栈守卫快路径与尾调用回调、`keepString` 尾调用、单受管字段类的 keep/retain/drop 尾调用优化；`stringSub`/`stringByteSlice` 改用调用者保存寄存器、`appendInt` 改用显式栈槽并保留所有被调用者保存寄存器；集合/字符串运行时优化（List 初始容量 8 与 `_add` 快路径、Map `_put`/`_getOrDefault` 内联探测与标量 `_store` 快路径、增长重排内联、inline hashInt、直接存储字段加载、`trim` 内联空白判断）以及 `_planStringRetainAliases` 对最终使用后非控制流指令的放宽。`emit-ir` 不变；受检溢出、除零、越界、UTF-8、借用、清理与故障注入语义保持，`QIU_MEMORY_TEST` 与 `QIU_TEST_LIMIT` 复验 `live=0`。
- [x] **9.3 优化字符串与 JSON 标准库（P1）**　2026-12-28 完成并达到长期目标：[std.strings](std/strings.qiu) 重写 `split`/`join` 消除逐字符辅助调用，`replace` 直接扫描并在不增长时单遍写入预分配缓冲区后用视图截断，`trim` 内联 ASCII 空白判断；[std.json](std/json.qiu) 用无分配 `_skip` 合并字符串校验、长度计算与键比较，`_value`/`_number` 缓存文本和位置并内联空白、数字和字面量扫描，同时保持片段共享、重复键取最后一项、代理对、128 层限制及错误消息不变。结合 9.2 的原生代码生成与运行时优化（只读 String 借用别名扩展、内联 `byteAt`、无符号边界检查、直接的集合/字段访问等，`emit-ir` 输出不变），`strings` 从 12.89× 经 10.00×、5.04× 降至当前 1.94×（66.65 ms 对 Go 34.38 ms，满足长期 ≤3×），`json` 从 19.25× 经 13.60×、6.92× 降至当前 3.65×（73.33 ms 对 Go 20.10 ms，满足长期 ≤4×）；JSON 基准已注明每轮 12 次标准库 API 调用（其中 10 次 `std.json`）与 Go 单次 `Unmarshal` 的口径差异；JSON 产物为 33,136 B（低于 64 KiB），运行峰值 RSS 为 1.34 MiB。
- [ ] **9.4 提升编译吞吐并守住资源约束（P0）**　合成 1,500 函数源码当前 `ql emit-obj` 531.42 ms（Go `go tool compile` 113.69 ms，4.67×），`ql check` 255.35 ms 仍慢于 Go 完整编译；近期目标 `emit-obj` ≤3× Go、`check` ≤200 ms 和长期 `emit-obj` ≤1.5× Go 均未达到。编译峰值 RSS 当前 121.45 MiB，保持在 ≤128 MiB（长期 ≤96 MiB 未达）；较上一轮的 110.27 MiB 上升，需继续控制优化注册表和规划数据的内存。运行峰值 RSS 当前 6/7 个用例低于 Go，简单程序约 1.34–1.44 MiB，仅 `collections` 为 41.52 MiB 对 34.77 MiB；近期目标全部 ≤ Go 未达，长期 `collections` ≤35 MiB 未达。生成产物当前 16.6–33.1 KiB，近期与长期 ≤64 KiB 已达成（合成构建产物 495,472 B、合成目标文件 670,855 B，JSON 为 33,136 B）。优化时不得引入会破坏确定性、无外部工具链构建或低内存特性的依赖。

**验收**　同机用 `python3 -B benchmarks/go-compare/compare.py --compiler ./ql-stage2 --csv ...` 复测，表中所有目标达到对应阶段数值，全部等价程序输出一致，完整测试套件与三平台 `selfcheck` 通过；近/长期目标分别记录测量批次，未达成的目标保留未勾选状态。本轮 macOS arm64、Linux arm64 和 Linux amd64 容器完整 `selfcheck` 与 13 个测试文件、74 个测试函数、13 个示例、三目标确定性检查均通过（macOS arm64 编译器 SHA-256 `500e0c0ac1268bceea98a85840ce5e51fb7b3ad609822adbcde31e8b3e06b306`，Linux arm64 `d21cefe41378af6ce8fc79f97262a70dbd7ca693f43567f49dcb10de1e579bb4`，Linux amd64 `2da217086c98d200593ad27ad5539467d3d3670634540b460f3e15f0a35ea7ea`）；见[与 Go 的对比基线](benchmarks/README.md#与-go-的对比基线)。

## 10. 非玩具化差距审计与总目标

阶段 1–8 解决了“能否独立自举、能否直接生成原生程序”，阶段 9 解决“与 Go 的性能和资源差距”。但按主流通用语言的标准，秋浪目前仍是“可自举的原型”：可表达的程序形态、可复用的标准库、可定位问题的工具、可交付和可维护的工程项目、可扩展的系统接口都不完整。阶段 10–18 以**能独立开发、测试、调试、发布和维护真实项目**为门槛，重新安排优先级。性能目标继续有效，但语言和工程能力不再为性能让路，也不会为了“功能表齐全”牺牲无追踪 GC、静态产物、无外部工具链和确定性构建等已有优势。

### 10.1 主流语言对照

参照对象包括 Go（简洁工具链、标准库、并发、模块）、Rust（所有权、`Result`/`Option`、trait/枚举、Cargo 与工具链）、Swift/Kotlin/C#（方法/协议、闭包、错误处理、异步、IDE/包管理）以及 TypeScript/Python（生态、包管理、脚本和广泛库）。下表只列对“能写真实项目”有决定作用的维度，不逐项罗列所有语法糖。

| 维度 | 主流语言基线 | 秋浪当前（按源码与文档核对） | 差距与优先级 |
| --- | --- | --- | --- |
| 基础类型与运算 | 定宽有符号/无符号整数、浮点、字节与码点、位运算与移位、明确溢出和转换规则、十六/二/八进制和分隔符字面量 | 只有 64 位有符号 `int`、`bool`、`String` 和 `byte[]`；整数只有十进制字面量；没有位运算、移位、浮点、无符号/定宽类型和显式数值转换 | 无法表达协议、哈希、图形、金融、时间精度等常见计算；阶段 11（P0） |
| 类型与抽象 | 类方法/构造/访问控制、接口/trait/protocol、泛型约束、组合与必要时的动态分发、枚举/和类型 | 类只有字段和按字段顺序构造，没有用户方法、接口/trait/继承；泛型无约束且按实例单态化，不支持把 `int[]`/`byte[]` 用作类型实参；私有仅靠 `_` 前缀 | 库 API 只能堆顶层函数和字段，无法表达可替换实现和行为抽象；阶段 11（P0） |
| 函数式与流程控制 | 闭包/一等函数、高阶函数、`for`/迭代器/区间、`break`/`continue`、`switch`/模式匹配、穷尽性检查 | 只有顶层函数与 `if`/`else`/`while`/`return`；没有闭包、函数值、`for`、`break`/`continue`、模式匹配、枚举 | 回调、排序比较器、解析器、事件处理都要手写展开；阶段 11（P0） |
| 字符串与 Unicode/格式化 | Unicode 大小写/规范化/码点迭代、格式化和数字解析、字符串构建器、多行/原始字符串、共享文本与字节视图 | 有 UTF-8 校验、码点 `length`/`substring`、字节切片和 `byteAt`；`trim`/大小写/`split`/`replace` 仅 ASCII/按字节；没有格式化器、`StringBuilder`、Unicode 映射、原始/多行字符串；拼接会反复分配 | 文本处理是 CLI、日志、HTTP、JSON 的基础；阶段 13（P0），部分进阶段 11 |
| 错误处理与诊断 | `Result`/异常/`Option` 与 `?`、错误码/原因链/上下文、panic 与栈回溯、多错误与警告、机器可读诊断、调试信息 | `Result<T>` 只有字符串错误；没有 `?`/错误类型/原因链/`Option`；运行时错误以行号诊断终止；前端遇到首个错误停止且无警告；panic 无栈回溯、目标文件无调试信息 | 真实项目需要可恢复错误、可定位崩溃和多错误反馈；阶段 12、16（P0） |
| 内存与资源模型 | 价值语义或所有权/生命周期、借用返回、切片/视图、RAII/`defer`/析构、弱引用/环处理、线程安全引用计数 | 值语义 + 引用计数 + 清理栈 + 编译期借用；数组不能作字段/返回或逃逸作用域，没有借用返回/生命周期标注；`shared` 只能局部绑定且不能作字段，无法形成引用环，也没有弱引用、`Drop`/`defer`/自定义清理 | 无法安全地零拷贝解析、长期持有共享数据或封装需要确定性释放的系统资源；阶段 12（P0） |
| 并发与并行 | 线程/任务、通道、锁/条件变量/原子、`async/await` 或协程/actor、取消与超时、结构化并发、内存模型 | 单线程运行时；没有线程、任务、原子、锁、通道、异步 I/O、信号处理或并发内存模型 | 无法写网络服务、后台任务和利用多核；阶段 14（P0） |
| 系统与标准库能力 | 标准输入输出流、缓冲/二进制 I/O、路径/目录/元数据/临时文件、环境/进程/信号、时钟/时区/时长、日志、排序、集合扩展、编码、哈希/随机、正则、网络/HTTP、数据库与序列化 | `println`、`args`、基础文本/二进制文件、UTC 秒、数学、ASCII 字符串、JSON 片段扫描、数组工具；`std.host` 只是编译器 CLI 宿主接口；没有标准输入、路径/目录/环境/进程的普通应用 API、日志、排序、集合扩展、编码、哈希、随机、网络、HTTP、数据库 | 只能写“读文件+算数+打印”的演示程序；阶段 13、14（P0/P1） |
| 模块、包与构建 | 项目清单、包命名与版本、依赖解析/lockfile/校验和/vendoring/私有源、workspace、库与二进制目标、条件编译/特性、离线可复现安装 | `import local.a.b` 相对入口目录加载本地源码，`std.*` 依赖仓库根目录/源码树布局；没有项目清单、版本、依赖、注册表、库产物、安装布局或工作区；修改标准库需改仓库源码 | 不能把代码作为可复用包交付、固定依赖或脱离源码树构建；阶段 15（P0） |
| 开发工具与 DX | 格式化器、lint/vet、文档生成、LSP/IDE、调试器/DWARF、覆盖、基准、模糊测试、REPL、测试过滤/并行/超时/子测试、代码覆盖率与版本化文档 | 只有 `check`/`emit-ir`/`emit-obj`/`emit-exe`/`build`/`run`/`test`；单错误诊断；测试按前缀发现并逐测试起进程；没有 fmt/lint/doc/LSP/调试/覆盖/基准/模糊/过滤/脚手架/补全/REPL | 开发闭环完全依赖手写源码和临时脚本；阶段 16（P0） |
| 编译模型与性能 | 分离编译/接口文件/模块缓存/增量构建、优化级别、内联/寄存器分配/循环优化/边界检查消除、调试信息与优化共存、可复现构建 | 全程序从源码加载、检查和生成；无磁盘缓存/增量/接口文件；`--release` 被接受但无优化级别差异；已有局部标量寄存器分配、槽合并、常量折叠、边界检查融合、调用 ABI 与运行时优化、简单强度削减和手写 SHA 展开；阶段 9 实测合成构建 620.97 ms（Go 热构建 9.50×）、`emit-obj` 4.67×、`check` 255.35 ms、`json` 3.65× | 编译和大型项目迭代成本会随代码增长，必须支持增量/分离编译和真正的优化后端；阶段 9、15（P0/P1） |
| 互操作、ABI 与平台 | C ABI/FFI、系统绑定可扩展、静态/动态库链接、插件与嵌入、多平台分层支持（Windows/macOS x64/Linux 多架构/WASM） | 原生目标只有 `darwin/arm64`、`linux/arm64`、`linux/amd64`；原生声明和系统调用表硬编码在编译器平台模块，标准库不能在不修改编译器的情况下扩展；无用户 FFI、外部库/目标文件输入、动态库、共享库、Windows/macOS x64/WASM；macOS 15 崩溃未定位 | 无法接入系统能力之外的生态或作为库嵌入，平台覆盖也不足以分发应用；阶段 17（P1），部分平台补强提前到阶段 15/16 |
| 发布、规范与生态 | 版本化发布与安装包、稳定/实验渠道、语言规范与一致性套件、兼容/弃用政策、文档站、包注册表与社区流程 | 实验阶段，未发布正式版本；`ql` 从仓库/引导文件运行，无安装布局与版本化发布；无独立语言规范、EBNF、API 文档站、包生态、第三方库、正式 RFC/安全/兼容政策；MIT 许可、三平台引导校验与 CI 是已有基础 | 用户无法依赖版本和文档做长期工程，贡献者也缺少规则；阶段 18（P0） |
| 工程保障 | 单元/集成/属性/模糊/覆盖/性能回归/内存与并发压力/安全审计/供应链校验/可复现构建 | 13 个测试文件、69 个测试函数、三目标确定性、逐分配点故障注入、内存/引用计数统计、引导校验和完整自检较强；基准主要手动，缺覆盖率/模糊/性能回归门禁、FFI/unsafe 安全模型和正式安全策略 | 已有确定性优势要保留，但需要可重复的质量门禁和安全边界；阶段 12、16、17、18（P0/P1） |

### 10.2 定位与不照搬的部分

- **坚持**：静态类型、显式语义、无追踪式 GC；值语义、引用计数、编译期借用与确定性清理；直接生成原生程序；不依赖 Go/C 工具链即可构建和自举；可复现的确定性产物；小体积、低常驻内存和快速启动；纯秋浪自举与可信引导校验链。
- **重点借鉴**：Go 的简洁工具链、标准库、测试与包管理体验；Rust 的 `Result`/`Option`、错误传播、无 GC 资源安全和可组合 trait/约束；Swift/Kotlin/C# 的方法/协议/闭包/并发易用性；主流包管理器的版本、锁文件、校验和与离线复现能力。
- **明确不作为默认目标**：追踪式 GC；复杂多重继承/菱形继承；宏、反射、编译期执行等元编程体系（除非真实项目证明必需）；完整兼容 C++ ABI；成为动态脚本语言。每项新增能力必须服务“真实项目可写、可测、可维护、可分发”，并配有规范、负例、边界测试和三目标回归验证；不为追平功能数量堆语法。

### 10.3 “非玩具”总体验收

阶段 10–18 完成必须同时满足（比单个阶段的验收更严格）：

- **语言闭环**：不用绕过语言手写机器码或 C，能表达带泛型约束的库 API、闭包/回调、枚举/模式匹配、可恢复错误、切片/借用返回、并发任务和服务端 I/O。
- **工程闭环**：`ql new`/`fmt`/`check`/`lint`/`doc`/`test`/`bench`/`cover`/`fuzz`/`build`/`debug`/`install` 组成稳定开发流程；多包项目有清单、锁定依赖、离线可复现构建、增量重建和清晰的失败诊断。
- **真实项目闭环**：至少完成并公开三个非平凡成果：一个多包 CLI 应用、一个并发网络 JSON 服务/后台 worker、一个被其他项目依赖并发布的库包；全部能在干净机器上仅靠官方工具链和锁定依赖重建、测试并运行，三平台产物的输出与退出状态一致。
- **稳定性闭环**：有语言规范、兼容与弃用政策、版本化发布/安装/校验和/来源复现说明、安全与缺陷报告流程；破坏性变更可通过 edition/迁移工具处理；不再以“实验阶段，随时可能改变”作为唯一兼容策略。
- **资源底线**：不引入追踪式 GC 或必需的外部运行时/工具链；阶段 9 的确定性、启动、产物体积、低 RSS 和无 libc 目标等约束不退化；性能与资源基准有可重复测量和回归门禁。

### 10.4 执行顺序

| 阶段 | 优先级 | 核心交付 | 主要依赖 |
| --- | --- | --- | --- |
| 9 | P0，并行 | 构建/链接、代码生成、标准库性能与资源约束 | 已有三平台自举 |
| 11 | P0 | 语言内核 2.0：数值/位运算、方法/接口约束、闭包、枚举/匹配、数组切片、常量与可见性 | 10 |
| 12 | P0 | 内存/借用返回/共享、`Option`/`Result`/错误传播、panic 回溯、确定性清理与故障注入 | 11 |
| 13 | P0 | 标准库 2.0：I/O、格式化、OS/路径/环境、集合/排序、Unicode/编码/哈希、时间、JSON/测试基础 | 11、12 |
| 14 | P0/P1 | 并发模型、线程/任务/同步、异步 I/O、网络/HTTP/TLS、进程/信号与压测 | 12、13 |
| 15 | P0 | 安装布局、项目清单、依赖/lockfile/校验和、库产物、分离编译、增量缓存、构建配置 | 11、13 |
| 16 | P0 | 多错误诊断、fmt、lint、doc/LSP、调试/DWARF、测试过滤/并行、bench/cover/fuzz | 11、15 |
| 17 | P1 | 可扩展平台声明、可选 C ABI/FFI/库产物、ABI 稳定、新目标、`unsafe` 安全边界 | 11、12、13 |
| 18 | P0 | 版本/兼容/规范、发布分发、文档与学习、生态包、真实项目狗粮验收、社区治理 | 全部 |

---

## 11. 语言内核 2.0：类型、抽象与表达力（P0）

目标：让普通业务逻辑、库 API 和算法用符合现代预期的写法表达，不再因为缺少基础类型或抽象手段而复制粘贴或降级成“原始操作”。语法变更保持明确、可诊断，并为已有代码给出迁移说明。

- [x] **11.1a 整数字面量、位运算与移位**　在保留 `int` 为 64 位有符号且受检语义不变的前提下，已增加十进制/`0x`/`0b`/`0o` 整数字面量（含大/小写前缀与数字间 `_` 分隔符）、`& | ^ ~ << >>` 位运算与移位、一元 `~` 以及完整优先级。移位位数在运行时检查 0–63，越界报告 `shift out of range` 并清理退出；`>>` 为算术右移，位运算/移位按 64 位补码截断而不做溢出诊断。进制字面量在 IR 中规范化为十进制常量，位运算映射 `checked.bitand`/`bitor`/`bitxor`/`bitnot`/`shl`/`shr`；AArch64 使用 `AND`/`ORR`/`EOR`/`LSLV`/`ASRV`，x86-64 翻译使用对应 `D3 /ext` 变量移位。词法/语法/检查/IR/语言测试已补正反例与嵌套泛型 `>>` 拆分，`README` 已记录语义；macOS arm64、Linux arm64 和 Linux amd64 完整 `selfcheck` 均通过（各 13 文件 69 测试、13 示例、三目标确定性；编译器 SHA-256 分别为 `def51fb2a26f4b76f9777afc707fc8c729e5ba35ad817e0d9ae0a5b46f088ecf`、`6fed746f3fac43726b0ac15ff09ad5c012e481e316e774eacb271423f8244cf2`、`369c2d5034d1f6e2a5b7740b346c55b8141ac2c050d5c152a0e0682de67c07f8`），三目标变量移位和 `shift out of range` 诊断已实机核对。性能基准尚未重跑；本项只完成 `int` 位运算子集，不代表 11.1 全部完成。
- [ ] **11.1b 定宽有符号/无符号整数与转换**　增加至少 8/16/32/64 位定宽有符号/无符号类型、显式且受检的数值转换、符号扩展/截断规则和无符号算术/移位/比较语义；保持三个原生目标及失败清理一致，不引入隐式截断。
- [ ] **11.1c IEEE 754 `float64`**　增加 `float64`（含 NaN/Inf/舍入/比较规则）、浮点字面量与格式化/解析；明确与 `int` 的显式转换及溢出/无效值诊断。
- [ ] **11.1d 独立字节/码点类型**　增加独立字节与 Unicode 码点类型及字面量/转换规则，和 `byte[]`、字符串视图、后续 Unicode API 的边界统一，避免用 `int` 冒充码点。
- [ ] **11.2 方法、关联函数与接口约束**　类可声明实例方法与关联函数，支持值/只读接收者和可变接收者（`mut`）规则、字段访问与借用冲突诊断；引入接口（或 trait）声明与实现、泛型约束、静态分发与必要的动态分发（接口值/胖指针）。保持值语义和无继承/组合优先的模型；接口实现的缺失、歧义与生命周期必须编译期报错。
- [ ] **11.3 闭包与一等函数**　函数类型、匿名函数/闭包、顶层函数作为值；明确捕获规则（按值/只读借用/可变借用的可逃逸限制）、逃逸闭包的堆分配与引用计数清理、递归闭包与回调错误路径。用于排序比较器、迭代器、事件回调和测试；不得引入悬垂捕获或隐式全局状态。
- [ ] **11.4 枚举、模式匹配与控制流**　支持带载荷的和类型 `enum`、`match` 与穷尽性检查、类/枚举/标量解构；支持 `for`/区间/迭代器协议和 `break`/`continue`（必要时带标签）。保留现有 `while`/`if`/短路求值语义；模式守卫与不可达分支诊断明确。
- [ ] **11.5 数组、切片与泛型改进**　引入长度+容量的切片/视图语义，支持数组/切片作为参数、返回值、类字段与集合元素；完善借用、写时复制、越界与别名检查，允许 `int[]`/`byte[]` 等作为具体类型实参，泛型约束与类型推断覆盖闭包和方法。保持栈数组、动态数组和 `String` 复用存储语义，不产生隐式深拷贝。
- [ ] **11.6 常量、不可变绑定与可见性**　增加编译期 `const`、不可变局部绑定，以及模块级公开/私有声明（不能只依赖 `_` 前缀猜测 API）；保留 `_` 兼容规则。为未来的文档注释预留语法位置；改变可见性或优化求值顺序前先写规范与诊断。
- [ ] **11.7 规范、测试与迁移**　每项特性先补语言规范条目、正反例、边界/清理/借用测试与三目标确定性验证，并提供旧代码迁移说明；更新 `README`、示例和编译器测试，保持完整 `selfcheck` 与两代编译器逐字节一致。

**验收**　新增特性覆盖数值边界、位运算/浮点特殊值、方法/接口分发、闭包逃逸与捕获、模式匹配穷尽性、切片别名/生命周期和错误路径；现有 13 个测试文件与 13 个示例迁移后全部通过；三个目标输出一致；不引入追踪式 GC；编译器仍能用秋浪自举且确定性不变。

## 12. 内存、所有权、错误处理与可恢复失败（P0）

目标：补齐真实程序需要的“可组合错误 + 不会泄漏/悬垂的资源管理 + 可定位的崩溃”，同时保持无追踪 GC 和确定性清理。错误与资源语义是语言特性，不是若干标准库函数的约定。

- [ ] **12.1 `Option`、`Result` 与标准错误模型**　提供标准 `Option<T>` 与可携带错误类型/上下文/错误码的 `Result<T,E>`/`Error` 接口；支持错误传播语法（`?` 或等价编译期展开）与错误链格式化；保留或迁移现有 `std.errors.Result<T>` 调用点。错误类型可自定义、可区分错误类别，不再只有字符串匹配。
- [ ] **12.2 panic/断言与可定位回溯**　区分 `Result` 的可恢复失败和不可恢复 panic/断言失败；panic 输出源码位置、符号化调用栈（依赖阶段 16 的调试信息）并刷出诊断，明确是否展开清理及隔离边界（进程/任务）；除零、越界、溢出等运行时错误复用同一通道。任务或线程边界可捕获并隔离失败，不能悄悄以状态 0 退出。
- [ ] **12.3 借用返回、生命周期与视图**　支持字符串/字节/数组/切片的安全返回与借用关系、局部生命周期推断和必要的显式标注；规则覆盖闭包捕获、接口值、类字段、集合与跨调用借用的组合。保证 `substring`/`byteSlice`/切片视图的零拷贝能力，同时禁止悬垂返回与可变别名冲突。
- [ ] **12.4 共享、循环与确定性清理**　扩展 `shared` 到字段、集合和并发只读共享场景，定义原子引用计数/内存顺序；为可能的引用环提供受控方案（弱引用、显式打破或可选环收集），不得退化为全局追踪 GC。引入可组合的 `Drop`/作用域守卫/`defer`，正常返回、错误返回、取消和 panic 路径按确定顺序运行；保持分配失败与提前返回时清理链完整。
- [ ] **12.5 故障注入与资源审计扩展**　把现有 `QIU_MEMORY_TEST`/`QIU_TEST_LIMIT`/`QIU_IO_FAULT` 的逐分配点注入、引用计数/存活/峰值统计与日志内存限制扩展到闭包、切片视图、接口值、线程/任务、panic、缓存和网络资源；验证所有失败点无泄漏、无双重释放、无残留文件描述符/锁。
- [ ] **12.6 语言级清理规范**　明确值复制、写时复制、借用、析构、`shared` 释放、错误返回与程序终止的规则，写入语言规范并提供并发/异常路径测试；禁止隐式全局析构顺序或依赖未定义行为。

**验收**　新增错误/清理测试覆盖 `?` 传播、错误链、panic 回溯、取消/超时、弱引用/环策略、跨作用域借用返回、接口/闭包析构和所有注入失败点；三目标输出/诊断/退出状态一致；无追踪 GC，不修改已有通过路径的语义；两代编译器产物确定。

## 13. 标准库 2.0 与平台能力（P0/P1）

目标：提供编写 CLI、文件工具、文本/数据处理器、后台任务和网络服务所需的通用基础库。默认应用 API 与编译器内部 `std.host` 分离；端口无关算法用秋浪实现，平台适配层只封装系统调用或必要的原生能力。每个模块必须有 API 文档、边界测试、错误路径和资源基准。

- [ ] **13.1 `std.io`/`std.fmt` 与文本基础**　标准输入/输出/错误流抽象、缓冲读写、按行读取、二进制大端/小端读写、UTF-8 编解码器；格式化打印与数字/布尔/浮点/十六进制/宽度/精度解析，字符串构建器避免反复拼接分配。保留 `println` 兼容路径并接入同一流错误模型；处理管道关闭/EPIPE/部分写/编码错误。
- [ ] **13.2 `std.os`/`std.fs`/`std.path`/`std.process`**　路径拼接/清理/扩展名、目录创建/遍历/删除、文件元数据/权限/符号链接/临时文件/原子重命名；环境变量、当前目录、可执行文件路径；子进程参数、stdin/stdout/stderr 管道、退出码和信号状态。把 CLI 专用宿主接口提升为普通应用可用的稳定 API，同时保持编译器 CLI 行为兼容。
- [ ] **13.3 集合、迭代器与排序**　在现有 `List`/`Map` 写时复制语义上增加 `Set`、`Deque`/环形缓冲、优先队列/堆（或等价库）、泛型 `sort`/稳定排序/二分查找/比较器（配合闭包/接口）、迭代器/区间协议与通用算法；保持扩容/删除策略的写时复制和清理语义，记录 `collections` 峰值 RSS 与运行基准，解决其高于 Go 的问题。
- [ ] **13.4 Unicode、字符串与格式化**　标准 Unicode 码点迭代、UTF-8 编解码错误策略、大小写折叠/分类/规范化和字素边界（可按体积拆表/延迟加载，但不能用 ASCII 冒充完整 Unicode）；与 ASCII 快速路径并存。增加多行/原始字符串与插值与否先做规范决策；字符串 API 文档明确按字节、码点或字素的区别。
- [ ] **13.5 时间、日志与随机**　时钟（UTC/单调/系统时间）、时长类型与算术、`sleep`/定时器、RFC 3339 解析/格式化、时区和夏令时策略（至少固定偏移与 tzdata 加载边界）；结构化日志级别/字段/输出目标；加密安全随机源与确定性测试替身。保留现有 `std.time.now`/UTC API 兼容。
- [ ] **13.6 编码、哈希与二进制数据**　hex/base64/base64url、URL 百分号编码、校验和与通用字节序列化/反序列化工具；SHA-256/512、HMAC、恒定时间比较和密钥材料接口（与编译器内部 SHA 实现共享或独立验证向量）；所有算法有公开测试向量和长度边界测试。
- [ ] **13.7 JSON 2.0、数据格式与正则边界**　为 JSON 提供类型化编码/解码与流式读写（含嵌套深度/代理对/重复键语义），保留现有片段 API 与错误消息兼容；解决 `jsonGet`/`jsonAt`/`jsonValid` 对同一文档重复整份扫描和校验的性能问题（阶段 9.3）；明确是否需要内置正则，或先提供独立、可移植、可拒绝灾难性回溯的正则包。
- [ ] **13.8 测试与错误辅助库**　扩充断言/错误构造/临时目录/捕获输出/夹具辅助（工具链命令见阶段 16）；`std.diagnostics` 与 `Result`/错误链统一；库模块不依赖全局退出状态副作用，除非显式调用诊断接口。

**验收**　为每个新模块建立单元/边界/失败注入测试、API 文档和至少一个真实用法示例；标准库在不依赖 C/Go/外部包的前提下由三目标构建；读取任意字节、管道关闭、无效 UTF-8/Unicode、超时、部分 I/O、分配失败均能清理并给出明确错误；标准库源码路径不再依赖仓库根目录（阶段 15 落地后）。

## 14. 并发、并行、网络与系统服务（P0/P1）

目标：让秋浪能编写多核后台任务、并发网络客户端和服务端，并保证数据竞争、取消、超时和清理有语言/运行时规则，而不是“能启动线程就算支持”。

- [ ] **14.1 并发模型与内存模型决策**　在不引入追踪式 GC 的前提下比较并选定并发模型（OS 线程 + 通道/锁、结构化任务、work-stealing 调度、异步 I/O 的边界）；定义原子引用计数、共享只读/可变隔离、`Send`/`Sync` 等价约束、panic/取消传播、线程本地状态和 `shared` 规则。先提交设计记录与负例测试，再实现运行时。
- [ ] **14.2 线程/任务、同步与取消**　提供线程或任务创建/加入、互斥锁/读写锁/条件变量/once/原子类型、通道或消息队列、定时器、取消令牌与超时；明确阻塞系统调用与调度器的关系、栈大小上限、失败分配和线程退出清理。先覆盖 Linux（x86-64/arm64）与 Darwin arm64，三平台容器/宿主验证。
- [ ] **14.3 异步/事件驱动 I/O**　非阻塞 socket + 每平台事件机制（Linux epoll、Darwin kqueue；后续目标对应 IOCP/其他机制）、事件循环与定时器；取消/超时/部分读写/关闭唤醒必须无 fd 泄漏和无悬垂回调；与 14.2 的线程/任务模型组合规则写入规范。
- [ ] **14.4 网络协议与安全边界**　TCP/UDP/Unix socket、地址类型、DNS 解析；HTTP/1.1 客户端与服务端（请求/响应头限制、chunked、keep-alive、超时、取消、重定向与安全策略）；TLS 作为必需的安全能力单独立项（至少客户端 TLS 1.3 + 证书链/主机名校验），不以跳过证书验证或简化握手作为“已支持网络”验收；若先通过可选 FFI 接入平台 TLS，必须明确依赖与安全边界。
- [ ] **14.5 进程、信号与系统设施**　公共 API 化的子进程管道/等待/终止/信号、信号处理与屏蔽、进程组、资源限制、用户/组信息、环境与工作目录变更、终端检测（TTY）；与现有 `std.host` 的 CLI 内部接口去重，保留其行为回归。
- [ ] **14.6 并发正确性与性能验收**　建立竞态/死锁/取消/超时/半关闭/背压测试矩阵和可重复压力基准：并发 HTTP JSON 服务的吞吐、尾延迟、RSS、fd 数、线程数和长稳（可加速的周期性检查）；使用故障注入验证分配失败与网络错误路径清理；CI 或定时任务执行固定种子压力测试与回归阈值。

**验收**　一个不依赖外部运行时/库的并发 HTTP JSON 示例在三目标（支持该能力的平台）构建并运行；并发压力与取消/超时测试无泄漏、无数据竞争诊断、无残留进程/fd；错误注入下返回明确错误并清理；阶段 9 的启动、产物与 RSS 优势不被并发运行时破坏；语言规范包含并发内存模型。

## 15. 模块、包管理与构建系统（P0）

目标：脱离“仓库根目录即世界”的源码树，使秋浪项目可初始化、依赖、锁定、构建、发布、复用和离线复现。工具链自身不依赖 Go/C/Node 等运行时，标准库和运行时随工具链安装定位。

- [ ] **15.1 工具链安装布局与版本**　`ql` 从自身安装目录/显式覆盖定位标准库和运行时（不再依赖当前工作目录或仓库根）；定义只读安装布局、版本目录、`ql version`/`--version`、与仓库开发模式（显式 root 覆盖）并存；CI 与本地使用同一套路径规则，升级/回滚不破坏已安装包。
- [ ] **15.2 项目清单与包模型**　定义可被自身解析的项目清单（包名、版本、edition、目标类型 lib/bin/test/bench/example、依赖、特性/配置、profile 等）；`ql new`/`ql init` 生成最小可测试项目；包级命名空间、公开 API 与 semver；多包 workspace 与包间依赖；清单/锁文件格式有版本和迁移规则。
- [ ] **15.3 依赖解析、锁文件与离线复现**　确定性版本约束解析（如最小版本选择或等价算法）、lockfile、校验和、vendoring/离线缓存、本地路径/git/只读静态索引源；`ql add/remove/update/fetch/tidy`；包下载只在显式抓取命令发生，构建阶段禁止从依赖执行任意脚本；校验和不匹配/网络不可用/版本冲突有可操作诊断且不污染已有锁文件。
- [ ] **15.4 库产物、分离编译与接口文件**　包可产出可链接的静态库/对象（以及平台允许的共享库），编译器可消费已编译产物；模块接口摘要、哈希、版本与公共类型/泛型实例/内联信息可序列化复用；ABI/格式版本升级有检测与重建规则；外部产物损坏时回退源码构建并报告原因。
- [ ] **15.5 增量构建与磁盘缓存（重新评估阶段 8 结论）**　阶段 8 的测量显示当时解析仅约 95 ms、大头在链接/签名和代码生成，因此停用了缓存；随着语言、标准库和包数量增长，重新建立基准并设计模块/函数级内容寻址缓存（IR/对象/摘要）、环境与编译器版本键、锁/并发写、校验/损坏恢复、清理策略和 `--no-cache` 对照。修改叶模块、公共接口、删除依赖分别测量重建范围、耗时与 RSS；退出码/诊断/IR/目标产物必须与无缓存构建一致。
- [ ] **15.6 构建配置、产物与诊断**　`--release`/debug profile 实际映射优化级别、调试信息与符号保留（安全检查默认不得关闭，只能通过优化消除冗余检查）；目标三元组、静态/共享库与库入口配置；构建日志、依赖图、耗时/内存分解与机器可读输出；所有产物保持时间戳无关的确定性（macOS 签名/UUID/页摘要按新内容正确重算）。
- [ ] **15.7 自举的包与构建工具**　用秋浪实现项目/依赖/构建核心逻辑，由工具链自举构建并通过完整测试；包管理器和构建器本身成为真实项目狗粮（阶段 18）。

**验收**　一个含 3 层依赖、测试与基准的多包项目可在离线/禁网环境凭 lockfile 与缓存复现构建；修改叶包实现、公共接口和删除依赖分别只重建受影响单元并记录耗时/内存；损坏缓存、版本冲突、校验和不匹配、缺失依赖、非法清单均给出稳定诊断和清理；三平台产物确定且与无缓存结果一致。

## 16. 工具链、调试、测试与质量保障（P0）

目标：把“能编译运行”提升为“能高效地写、改、查、测、调、文档化”。工具依赖安装在阶段 15 的工具链和标准库，优先不引入需要 Go/C 运行时的外部基础设施。

- [ ] **16.1 诊断 2.0**　前端支持多错误恢复与关联位置、稳定错误码、警告分类/编号、`--deny-warnings`、修复建议（可选）、UTF-8/CRLF/制表符边界；提供 JSON 诊断输出供编辑器和 CI 使用。诊断不受缓存、优化级别和目标影响；对旧诊断文本给出兼容/迁移说明。
- [ ] **16.2 格式化器 `ql fmt`**　确定性、幂等、保留注释和语义；支持 `--check` 与 stdin/编辑器格式化；用现有测试/示例/编译器源码验证格式化前后输出与自检一致；CI 可检查格式。
- [ ] **16.3 Lint/Vet**　检测未使用变量/导入、不可达分支、遮蔽、可疑借用/清理、遗漏错误处理、无效文档注释等；每条规则有编号、解释、禁用方式和正反例；保持低误报，允许项目清单配置但不静默忽略错误。
- [ ] **16.4 文档与语言规范**　支持 `///` 文档注释，`ql doc` 生成 HTML/JSON/Markdown（含模块/包/类型/函数/示例链接）；同时产出可版本化的语言参考、语法（EBNF）、语义规则、标准库 API 文档和教程；文档示例纳入测试或可执行检查。至少覆盖现有全部语言规则与标准库 API。
- [ ] **16.5 LSP 与编辑器支持**　`ql lsp` 提供 JSON-RPC 语言服务：增量诊断、格式化、补全、悬停、跳转定义、查找引用、重命名、文档/工作区符号；提供 VS Code 扩展或通用配置及 tree-sitter/语法高亮；在大项目和编译器源码上测量冷启动/增量响应并设回归目标。语言服务核心用秋浪实现，不以 Node/Go 运行时作为必需依赖。
- [ ] **16.6 调试与回溯**　在 ELF/Mach-O 目标中生成调试行表、函数符号和局部变量/类型信息（DWARF 或可符号化等价格式；`--strip` 可选移除）；panic/错误回溯输出 `文件:行:列` 与函数名；兼容 GDB/LLDB 或提供自有 DAP/`ql debug` 入口；macOS ad-hoc 签名按包含调试信息的新产物重新计算并通过校验。
- [ ] **16.7 测试运行器升级**　`ql test` 支持按文件名/包/测试名过滤、子测试、跳过/预期失败、每测试超时、并行执行（保持进程隔离与日志不串行）、setup/teardown 与临时目录/夹具、JUnit/TAP/JSON 输出；保持现有发现规则与失败隔离语义；测试编译复用阶段 15 的缓存/分离编译但不得掩盖错误。
- [ ] **16.8 基准、覆盖与模糊测试**　`ql bench` 提供稳定统计（预热、多轮、中位数/方差、基线比较、回归阈值）并接入合成/小程序/HTTP 等基准；`ql test --cover` 产出函数/行/分支覆盖与 HTML/文本报告；`ql test --fuzz` 支持语料、超时、崩溃最小化和可复现种子，覆盖解析器/JSON/FFI 边界；CI 可选运行，发布前固定回归任务。
- [ ] **16.9 交互与项目命令（P1 后置）**　`ql repl`/`ql eval`、shell 补全、man 页、`ql doc --serve` 等；确保 REPL 与脚本模式不支持编译期后门，不影响主编译器确定性。先可用友善的 `new/init/fmt/check/test/build/run/doc/lint/lsp/debug` 闭环。

**验收**　在秋浪编译器自身（约 2.5 万行）和至少一个多包项目上：`ql fmt --check`、`ql lint`、`ql doc`、`ql test`（含过滤/并行/超时）可运行；编辑器通过 LSP 获得诊断与跳转；预置的除零/越界/JSON/FFI 样本产生含文件行号的符号化回溯和最小化 fuzz 用例；覆盖/基准报告可复现；上述工具自身有端到端回归测试。

## 17. 互操作、ABI、平台目标与安全边界（P1）

目标：在不破坏“纯静态、无外部工具链、确定性构建”主路径的前提下，让平台能力可扩展、可链接外部世界，并明确 unsafe 边界；按分层目标逐步扩大平台覆盖，而不是一次承诺所有平台。

- [ ] **17.1 平台声明与系统调用层可扩展**　把编译器内嵌的原生声明/系统调用表改为有版本和接口描述的公开平台层；第三方包可在不修改编译器的情况下声明/绑定目标系统调用或平台接口，并按目标选择实现；未知/不支持目标的错误保持清晰，不静默回退。平台层本身有测试与文档。
- [ ] **17.2 可选 C ABI 与外部库**　定义稳定 C 调用约定、`repr(C)`/外部布局、字符串/数组/回调与所有权转换规则；支持清单声明的外部目标文件/静态库链接（平台允许时可扩展动态库）；提供 `unsafe` 边界与安全封装约定（空指针/长度/别名/生命周期/回调重入）；不使用 FFI 的纯秋浪程序仍不依赖 libc/动态库。动态库加载、插件、嵌入宿主可按优先级分步实现。
- [ ] **17.3 库导出与 ABI 稳定性**　支持导出静态库/共享库（或平台等价物）、符号可见性与版本、嵌入宿主的最小运行时入口、可选生成 C 头文件；定义公开 ABI 兼容/破坏规则、对象格式/调试信息/符号版本与 semver 关系；签名与校验流程覆盖新产物类型。
- [ ] **17.4 平台目标分层**　解决 macOS 15 arm64 崩溃并纳入 CI；按需求优先补齐 macOS x86-64、Linux riscv64/loongarch64、Windows x86-64（PE/COFF + Win32 子集）、WebAssembly/WASI 等目标。每个目标必须有平台层系统调用、对象/可执行/库写出、确定性、无外部工具链构建、容器/实机 CI 和发布说明；区分 Tier 1（发布阻断验证）与 Tier 2（社区/实验）。不要求一次覆盖全部，但每个标为支持的目标必须真正通过完整套件。
- [ ] **17.5 安全模型与供应链**　`unsafe`/FFI 代码的审查、文档和测试要求；边界负例与 fuzz 覆盖；包下载的校验和/签名与锁文件验证；安全漏洞报告与披露流程；保留引导二进制校验链、源码重建复现和可复现构建；明确 FFI/平台层不提供自动内存安全保证的边界，禁止静默禁用检查或跳过签名。
- [ ] **17.6 多平台 CI 与验证成本**　三平台自举/测试继续作为基础；新增 Tier 1 目标在 CI 或周期任务中完成完整 `selfcheck`/测试/示例/确定性/运行检查；记录容器/实机/加速模拟耗时，防止验证流程退化成不可维护的全量手工流程。

**验收**　一个不修改编译器的第三方包可绑定系统能力（并在启用 FFI 的目标上安全调用外部函数）；宿主可链接导出的库并运行；至少一个新平台（若宣布支持）通过无外部工具链构建、输出一致性、完整测试与发布复验；FFI 负例覆盖非法指针/长度/回调生命周期且由 `unsafe` 封装承担安全检查；不启用 FFI 的静态程序仍保持现有无 libc/无外部工具链属性。

## 18. 稳定性、规范、发布、生态与真实项目验收（P0）

目标：把“能自举的实验语言”推进到有版本、有规范、有文档、可分发的 1.0 候选；用真实项目和外部使用者验收，而不是用示例数量验收。

- [ ] **18.1 版本、兼容与迁移政策**　语义化版本；nightly/beta/stable 渠道；用 edition 机制承载破坏性语法/语义变化并允许旧代码按旧 edition 编译；弃用警告、迁移工具/自动修复、变更日志与版本支持周期；公开 1.0 门槛和不破坏兼容的承诺边界。`ql version`、编译器、标准库、文档和包清单版本一致。
- [ ] **18.2 语言规范与一致性套件**　正式参考手册、EBNF 语法、语义规则（求值顺序、溢出/转换、借用与生命周期、清理/panic、并发内存模型、模块/包解析、ABI/FFI）；公开一致性测试与跨版本兼容样例；语言/工具链改动需 RFC 或设计记录并在 CI 校验规范/实现/测试同步，避免规范与实现分叉。
- [ ] **18.3 发布工程与安装分发**　为每个 Tier 1 平台/目标发布预构建工具链、校验和（及签名）、安装包/包管理器公式/容器镜像；源码重建说明与发布二进制逐字节/可复验对照（沿用并升级 `bootstrap/` 校验链）；升级、回滚、离线安装、依赖锁文件离线恢复；发布说明/changelog/安全公告流程；持续集成产出可追溯。
- [ ] **18.4 文档、学习路径与支持**　快速开始、语言手册、标准库参考、包管理/构建指南、迁移指南、FAQ/故障排查、至少 10 个可运行教程（CLI、文件/二进制、JSON/文本、HTTP 客户端/服务、并发 worker、错误/调试、测试/基准/模糊、包发布、FFI/平台、跨平台发布）；版本化文档站可搜索；示例纳入 CI 编译运行，文档失效链接/示例错误可检测。
- [ ] **18.5 官方与社区生态包**　在标准库之外形成首批有质量基线的包（CLI 参数解析、日志/追踪、HTTP 客户端/服务框架、JSON/序列化扩展、测试辅助等）；每个包有测试、文档、资源/安全说明和版本；建立只读索引/搜索与发布审核流程；不以包数量或不受控构建脚本倒逼核心安全/无外部工具链属性退化。
- [ ] **18.6 真实项目狗粮验收**　至少完成并公开三个非平凡项目，且源码、构建清单、依赖锁、测试与基准可复现：
  - 一个多包 CLI 应用：含文件/JSON/错误处理/包依赖/测试/覆盖/文档与跨平台发布，从干净环境离线构建；
  - 一个并发 HTTP JSON 服务或后台 worker：含超时/取消/日志/错误恢复、压测报告和长稳资源检查（网络/TLS 范围按阶段 14 的验收边界如实说明，不允许跳过安全校验冒充完整实现）；
  - 一个供其他项目依赖并发布的库包，至少被两个独立项目使用；
  - 用秋浪继续自举编译器，并让 `fmt`/`lint`/`doc`/`lsp`/包管理等新工具也由秋浪实现或自举（至少核心逻辑）。
- [ ] **18.7 社区治理与工程流程**　贡献指南、代码审查与测试标准、issue/安全报告模板、行为准则、RFC 讨论与发布节奏、维护者/版本支持策略、性能与资源基准的定时回归看板；把设计决策与兼容性记录归档，避免只靠口头约定。

**验收（退出“玩具”阶段）**　满足 10.3 的全部总体验收，并完成 18.6 的真实项目；从全新机器仅安装官方版本工具链即可在离线环境完成新建/依赖锁定/格式化/检查/测试/基准/文档/构建/调试/打包；语言规范、兼容政策、安全流程和版本化文档可用；Tier 1 目标完整 CI/自举/确定性通过；无追踪 GC、无外部工具链构建、低资源占用和确定性产物等既有优势没有退化。

## 当前复验方式

```sh
cp bootstrap/ql-darwin-arm64 ./ql          # 按宿主选择已发布引导二进制
./ql build compiler/bootstrap_tool.qiu -o ql-bootstrap
./ql-bootstrap verify
./ql-bootstrap selfcheck --out ./ql-stage2 # 通过 seed 构建当前编译器并自检
./ql-bootstrap test --compiler ./ql-stage2

# 仅在源码与发布清单对应时运行
./ql-bootstrap rebuild
./ql-bootstrap all

# Linux 容器复验（Docker /tmp 需要显式 exec）：
docker run --rm --platform linux/arm64 -w /work -v "$PWD:/work" \
  -v /tmp/qiu-bootstrap-arm64:/tool:ro --tmpfs /tmp:rw,exec,nosuid,nodev,size=512m \
  qiu-scratch:test /tool all
docker run --rm --platform linux/amd64 -w /work -v "$PWD:/work" \
  -v /tmp/qiu-bootstrap-amd64:/tool:ro --tmpfs /tmp:rw,exec,nosuid,nodev,size=512m \
  alpine:3.20 /tool all
```

当前秋浪测试套件由 [compiler/bootstrap_tool.qiu](compiler/bootstrap_tool.qiu) 统一驱动，完整条目和 69 个测试函数见 [README 的测试说明](README.md#验证与测试)。覆盖编译器各阶段（词法器、语法器、检查器、IR、机器码、链接、CLI、模块加载器）、语言运行时（算术/控制流/递归/数组/字节/字符串/UTF-8/类/泛型/List/Map/`shared`）、标准库（数组/数学/Result/JSON/UTC 时间）、文件与宿主接口（文本/二进制/大文件/错误路径/目录重命名删除）、全部示例、参数转发、标准库全量导入、诊断与输出保护、失败测试运行器、发布工具回归检查以及三个目标的确定性对象/可执行文件检查。

旧 Go 工具链的差分测试、逐分配点失败注入、内存统计、缓存/增量/编解码测试、跨目标链接和基准保留在 [legacy/go](legacy/go/README.md) 与 [legacy/benchmarks](legacy/benchmarks/README.md) 中，作为历史验证记录，不再是当前构建或测试入口。
