# 秋浪独立工具链路线图

目标是在没有 Go、C 编译器和 C 开发包的机器上，用已发布的 `ql` 编译秋浪应用、标准库和下一版 `ql`。优先保留简单语法、无追踪式 GC、快速构建和可预测的资源开销。以下阶段按验收结果推进，暂不承诺日期。

阶段 1–6 已完成首次独立自举、日常开发自检、发布工具回归测试和三平台复验。[阶段 7](#7-构建性能与资源开销) 已完成 7.1–7.9 的本地开发和验证。PR 采用分级检查，主分支保留三平台自检，引导工具不再重复加载编译器前端和后端。[阶段 8](#8-多模块项目与增量构建探索) 已固定多模块加载行为并完成缓存收益评估，暂不启用磁盘缓存。[阶段 9](#9-与-go-对比的性能目标) 依据与 Go 的同机对比基线确定了构建、编译、运行和资源目标，正在按优先级优化。未勾选的命令和功能尚未实现。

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

[与 Go 的对比基线](benchmarks/README.md#与-go-的对比基线) 固定了等价程序、采集器、原始样本和本机基线（Apple M4，macOS 26.7.3 arm64，Go 1.27.1）。以下目标继续使用同一口径：运行耗时取交替顺序的 15 轮中位数，构建与编译按同机中位数，资源取峰值 RSS 与产物字节数。当前值与近/长期目标见基准报告的候选目标表；每个阶段的验收都要求输出、退出码、诊断、IR 和目标文件与优化前逐字节一致，并保留完整测试套件。

- [ ] **9.1 降低 macOS 链接与签名开销（P0）**　初次基线合成 1,500 函数项目 `ql build` 为 5,119 ms（Go 热缓存 66 ms、空 GOCACHE 1,100 ms），其中约 4.2 秒用于纯秋浪 SHA-256、内容哈希和逐页签名。当前已改为 256×256 字节 XOR 表、直接 `int[]` 状态/消息表和每可执行文件共享哈希表，降至 2,651 ms（小型程序构建 26–72 ms），产物逐字节一致；剩余约 1.8 秒仍在 SHA。近期目标合成构建 ≤1,000 ms（约 15× Go 热构建），长期 ≤500 ms（约 8×）；小型程序构建保持 ≤2× Go 热构建。优化范围包括纯秋浪 SHA-256、哈希表填充复用、Mach-O 布局与写出；不得跳过 ad-hoc 签名或改变产物 UUID/页摘要。需同步覆盖 SHA 测试向量、Mach-O 签名测试、三目标确定性检查和完整自检。
- [ ] **9.2 改善原生代码生成（P0）**　当前运行耗时为 Go 的：`loop` 12.50×、`fib` 4.53×、`strings` 12.89×、`collections` 3.65×、`objects` 2.85×、`json` 19.25×、`hello` 0.71×。近期目标：`loop` ≤4×、`fib` ≤2.5×、`strings` ≤6×、`collections` ≤2.5×、`objects` ≤2×、`json` ≤8×，启动保持 ≤1×。长期目标：`loop` ≤2×、`fib` ≤1.5×、`strings` ≤3×、`collections` ≤1.5×、`objects` ≤1.3×、`json` ≤4×。优先处理受检算术/边界检查开销、栈槽往返与寄存器使用、调用开销和运行时助手；每项优化都要保持受检溢出、除零、越界、UTF-8、借用与清理语义，并用类型检查、运行测试和三目标差分验证。
- [ ] **9.3 优化字符串与 JSON 标准库（P1）**　`strings` 与 `json` 是当前差距最大的运行用例（12.89× / 19.25×）。近期目标 ≤6× / ≤8×，长期 ≤3× / ≤4×。字符串重点减少 `trim`/`split`/`join`/`replace` 的重复扫描与分配；JSON 重点避免 `jsonGet`/`jsonAt`/`jsonValid` 对同一文档的重复整份扫描和校验，同时保持片段共享、重复键取最后一项、代理对、128 层限制及错误消息不变。基准 JSON 用例为 API 级比较，后续应在报告中同时记录等价 API 调用次数与耗时。
- [ ] **9.4 提升编译吞吐并守住资源约束（P0）**　合成 1,500 函数源码当前 `ql emit-obj` 868 ms（Go `go tool compile` 118 ms，7.38×），`ql check` 384 ms 已慢于 Go 完整编译；近期目标 `emit-obj` ≤3× Go、`check` ≤200 ms，长期 `emit-obj` ≤1.5× Go。编译峰值 RSS 当前 109.80–117.45 MiB，保持 ≤128 MiB（长期 ≤96 MiB）。运行峰值 RSS 维持不高于 Go：当前 6/7 个用例低于 Go，简单程序约 1.34–1.41 MiB，仅 `collections` 为 41.53 MiB 对 34.62 MiB；近期目标全部 ≤ Go，长期 `collections` ≤35 MiB。生成产物当前 16.6–33.1 KiB，近期与长期均 ≤64 KiB。优化时不得引入会破坏确定性、无外部工具链构建或低内存特性的依赖。

**验收**　同机用 `python3 -B benchmarks/go-compare/compare.py --compiler ./ql-stage2 --csv ...` 复测，表中所有目标达到对应阶段数值，全部等价程序输出一致，完整测试套件与三平台 `selfcheck` 通过；近/长期目标分别记录测量批次，未达成的目标保留未勾选状态。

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
