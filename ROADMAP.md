# 秋浪独立工具链路线图

目标是在没有 Go、C 编译器和 C 开发包的机器上，用已发布的 `ql` 编译秋浪应用、标准库和下一版 `ql`。优先保留简单语法、无追踪式 GC、快速构建和可预测的资源开销。以下阶段按验收结果推进，暂不承诺日期。

## 当前进度

| 依赖 | 第一阶段开始时 | 当前 | 最终目标 |
| --- | --- | --- | --- |
| 标准库以 C 实现的函数声明 | 23 | 15 | 0 |
| 编译器和构建驱动 | Go | Go 引导；词法分析器、语法分析器、类型与借用检查器、中间表示、机器码生成、链接和 CLI 已用秋浪重写，可由 Go 生成第一代并自编译至第二、三代逐字节一致 | 秋浪 |
| 代码生成和链接 | 生成 C，调用 cc | 所有秋浪函数均生成并验证 IR，按 `main` 可达性裁剪；机器码生成（指令选择、类型/运行时/平台助手、AArch64/x86-64 编码与分支解析）和链接（Mach-O/ELF 布局、符号/重定位、字符串地址修补与 ad-hoc 签名）已有秋浪独立实现并与 Go 逐字节对照；macOS arm64 直接写出带 ad-hoc 签名的 Mach-O 可执行文件，Linux x86-64 和 arm64 直接写出静态 ELF 目标文件/可执行文件并覆盖完整语言与平台声明，均不调用 C 编译器、汇编器或链接器 | 直接生成目标平台可执行文件 |
| 运行时 | C | 秋浪集合算法，macOS arm64 和 Linux x86-64 和 arm64 原生运行时代替 C 存储和基础操作，分别直接使用 Darwin/Linux 系统调用 | 秋浪和少量平台专用机器指令 |
| 操作系统接口 | C 系统库 | macOS 原生平台声明由编译器生成，直接使用 Darwin 系统调用；Linux x86-64 和 arm64 平台声明直接使用 Linux 系统调用 | 明确列出每个平台的系统依赖 |

当前 15 个原生声明包括文件操作 `_withFile`、`_withBytes`、`_read`、`_write`、`_writeBytes`，时钟 `now`、启动参数 `argCount`、`arg`、诊断输出 `@diagnostics_report`，以及编译器 CLI 的宿主接口 `_string`、`_info`、`_fileKind`、`_sameFile`、`_fs`、`_run`（[std/host.qiu](std/host.qiu)）。二进制接口使用独立的回调签名和只读字节写入参数，保留 `String` 的 UTF-8 约束和数组的借用规则。启动参数来自进程入口。诊断复用标准错误写入，程序清理后返回累计错误状态；测试断言失败复用同一诊断通道和退出状态，不增加原生声明。三个原生目标均复用现有平台能力。宿主接口只提供无便携秋浪等价物的系统设施：可执行文件路径与环境变量查询、宿主目标/进程号/退出状态、文件类型与同文件判断、`mkdir`/`chmod`/`rename`/`unlink`/`rmdir`，以及带参数和可选重定向的子进程启动与等待；退出条件为随后自举编译器将平台依赖集中到目标平台声明层，不作为应用标准库 API 推广。移除过渡 C 后端时一并移除 [std/host.h](std/host.h)、[std/files.h](std/files.h)、[std/args.h](std/args.h) 和 [std/diagnostics.h](std/diagnostics.h)。

这里只统计 `std/*.qiu` 中直接交给原生实现的函数，不含运行时、模板、宏、编译器生成的 C 和系统库调用。

当前构建 `ql` 需要 Go。`ql check` 做前端检查，`emit-ir` 输出 IR，`emit-c` 输出 C；macOS arm64 的 `emit-obj`/`emit-exe`/`run`/`build` 直接写出 Mach-O 目标文件或可执行文件，Linux x86-64 和 arm64 的 `emit-obj`/`emit-exe` 写出静态 ELF 目标文件或可执行文件并在宿主上直接运行，均覆盖完整语言与平台声明、不需要 C 工具链。生成的程序无需安装 Go 或 C 编译器；macOS 运行时由 dyld 启动，生成代码不绑定 libSystem 符号而直接使用 Darwin 系统调用，但系统 dyld 仍会加载 OS 自带的 libSystem 体系，作为系统依赖单列；Linux x86-64 和 arm64 完整原生静态程序不依赖 libc 或加载器，直接使用 Linux 系统调用。

## 1. 用秋浪编写标准库

- [x] 提供紧凑的 `byte[]`、借用参数、UTF-8 安全切片与字符串构造。局部动态数组直接返回字符串时复用存储。
- [x] 将整数数学、字符串算法、UTC 解析和格式化迁入秋浪。保留 `now()` 接入系统时钟。
- [x] 通过 [TestNativeInventory](migration_test.go) 明确跟踪剩余原生函数。新增原生依赖需要同步说明理由及退出条件。
- [x] 用秋浪实现 [JSON](std/json.qiu) 的全部 7 个 API，删除 `std/json.h`。校验、查询与组装共用解析器，解码与键匹配共用转义逻辑。保留 128 层上限、代理对检查和重复键取最后一项的规则。
- [x] 将[文件读写](std/files.qiu)的缓冲扩容、UTF-8 校验、部分读写循环和错误映射迁入秋浪。[平台适配层](std/files.h)在打开后立即注册清理，正常返回、提前返回和运行时失败均通过同一清理栈关闭文件。
- [x] 用[秋浪泛型](runtime/collections.qiu)实现 List 和 Map 的扩容、写时复制、查找和删除策略、探测与重建。编译器按使用的操作生成实例，存储接口仅供嵌入的运行时代码使用。

### 第一阶段结束时仍需替换的 C 实现

| 位置 | 剩余职责 | 退出条件 |
| --- | --- | --- |
| [List](runtime/list.h)、[Map](runtime/map.h) | 分配连续存储、槽位访问、元素移动与析构、长度及引用计数维护 | 原生后端能表达类型布局、受检访问、所有权和清理 |
| [字符串](runtime/strings.h) | UTF-8 校验、计数、切片、查找、拼接、转换、比较及键哈希 | 原生运行时支持字节存储和哈希所需的无符号运算 |
| [基础运行时](runtime.go) | 分配、数组调整、检查算术、清理栈、输出和故障注入 | 原生后端与分配器通过相同的内存和错误路径测试 |
| [文件](std/files.h)、[时钟](std/time.h)、[结果宏](std/errors.h) | 打开和关闭文件、传输、读取系统时间、构造平台返回值 | 目标平台有对应的系统调用或系统库接入层 |
| [生成器](codegen.go)、[泛型](generics.go)、[集合](collections.go)、[内存](memory.go) | C 表达式和控制流、类型布局、调用、保留和释放 | 类型化中间表示及原生后端覆盖现有程序 |

**验收** 所有平台无关标准库算法均由秋浪实现。逐项审查运行时原语清单。原生绑定只涉及系统接口或必要的存储操作。每次迁移保持现有 API 和错误行为，运行故障注入与内存测试。

## 2. 独立中间表示和模块构建

- [x] 让符合条件的非泛型标量函数生成[带类型的指令](ir.go)。支持 int、bool、void、局部读写、受检算术、短路表达式、分支、循环、递归和按值调用。记录行列，运行[校验器](ir_verify.go)，由 [C 后端](ir_c.go)消费同一份指令。用 `ql emit-ir` 检查迁移范围。
- [x] 用[对照测试](ir_test.go)比较新旧路径的输出、退出码、错误行和内存计数，覆盖两个方向的跨路径调用。保留原有解析器和类型诊断。
- [x] 支持非泛型标量与数组函数中的 `int[]`、`byte[]` 和整个 [std.arrays](std/arrays.qiu)。覆盖栈数组、借用权限、受检读写、堆分配、字节数组调整大小、提前返回和失败清理。校验器跟踪下标所属数组、调整大小后的有效性和各作用域清理数量。见[专项测试](ir_arrays_test.go)。
- [x] 迁移 `int`、`bool`、`String` 泛型函数实例和字符串操作。显式记录引用保留、替换、临时值清理及 `String(byte[])` 的复制与存储复用。校验器拒绝释放后读取临时值、遗漏清理和复用字节存储后继续写入。见[专项测试](ir_strings_test.go)。
- [x] 支持普通类和泛型类的构造、嵌套字段、值复制、替换、返回和借用。通过 [类测试](ir_classes_test.go) 验证临时字段生命周期、同一对象的冲突借用及失败清理。`Result<T>`、JSON 读取器和日期解析中符合条件的函数已使用 IR。
- [x] 迁移 List 和 Map 及其泛型运行时。用[集合 IR 测试](ir_collections_test.go)验证含集合字段的类、嵌套写时复制、元素生命周期和失败清理。校验器限制内部存储操作的调用范围，检查键值类型和可写权限。
- [x] 迁移 shared 共享对象，校验只读访问、引用计数和失败清理。`shared.new` 把类值复制到引用计数盒，`shared.alias` 增加已有盒的引用，来源临时值在 `shared.guard` 登记前释放。共享绑定及其字段保持只读。见[专项测试](ir_shared_test.go)。
- [x] 让过渡期 C 后端覆盖所有 IR 指令并支持原生函数调用。所有具有秋浪函数体的函数都经过 IR 校验和 C 后端；原生声明继续由 C 平台适配层实现，原生调用追加源码行号参数，普通调用不追加。`emit-ir` 不再输出 `legacy`，旧生成器仅保留用于差分测试。见[原生调用测试](ir_native_test.go)。
- [x] 完成函数级可达性分析。对全部函数实例生成并验证 IR 后，从 `main` 沿 `call` 指令和显式原生回调表计算传递闭包；按完整内部名称裁剪 C 原型、定义、具体泛型实例和未使用的原生 C 模块。`emit-ir` 保留完整已验证 IR 与原生声明，`check` 仍检查全部函数，`legacyC` 保留完整旧输出用于差分。见[可达性测试](ir_reachability_test.go)。
- [x] 在第二阶段单列模块建模：每次编译独立记录有序模块、源码与原生头文件资源、token 区间、声明及实例归属和按类别去重的直接依赖（显式导入、标准库隐式依赖、集合运行时、原生实现依赖）。加载、声明收集和原生输出均使用该结构；用户路径与来源分离，泛型实例继承模板归属，原生实现按声明归属和原生依赖选择。见[模块测试](modules_test.go)。
- [x] 缓存键与失效规则：单列输入建模和计划对比。计算模块输入键（构建上下文、源码与头文件原始资源、按类别去重的直接依赖及目标完整键）、整次检查键（实际加载顺序、全部模块键、全局运行时资源与保守回调表）和旧新快照的失效计划；只建模键和原因，不存储或复用检查结果。见[缓存键测试](cache_keys_test.go)。
- [x] 整次检查结果的内存序列化与往返验证：在正式检查路径提取独立 `CheckedProgram`，以独立结果格式版本、完整 `CheckKey`、确定性载荷和内容校验编码声明、类型、类型定义顺序、全部已验证 IR 与位置；只从当前 `lex`/`imports` 模块环境恢复，重建索引、校验结构并重新运行校验器与可达性，再与正常路径共享 IR/C 输出。普通编译仍完整检查且不编码解码。见 [checked_program_test.go](checked_program_test.go) 和 [checked_codec_test.go](checked_codec_test.go)。
- [x] 为新检查和恢复的程序构建符号与类型布局依赖图。区分签名、函数体、模板实例和跨模块布局的影响，按 C 输出范围比较运行时及原生资源。见[符号依赖测试](symbol_dependencies_test.go)。
- [x] 按模块持久化声明、实例、布局和已验证 IR。通过 `ql cache store|verify|clean` 写入、恢复验证和离线清理。按内容共享模块对象，完整检查键绑定清单，格式升级按版本隔离并重建。见[磁盘缓存测试](module_cache_test.go)。
- [x] 使用 `--cache-dir` 启用整次检查结果复用和函数级增量编译。按函数输入、声明签名与类型依赖复用模块内的 IR，重放实例请求并重新验证。通过 `--cache-stats` 查看命中情况。见[增量编译测试](incremental_test.go)。
- [x] 对照无缓存、冷构建、热构建和单函数增量构建，记录耗时、峰值 RSS、可执行文件与缓存大小，核对命中状态、IR、C 和运行输出。见[基准报告](benchmarks/README.md)。初测发现单模块压力样例存在大量索引改写。
- [x] 按模块批量发布函数索引，跳过未变化的索引文件，保留内容校验、文件同步和原子替换。见[增量编译测试](incremental_test.go)和[优化前后对照](benchmarks/README.md)。

**验收** 同一组程序在迁移前后输出、退出码和错误位置一致。修改一个模块只重建受影响的模块。记录冷构建、热构建、峰值内存和产物大小。

## 3. 原生代码生成和运行时

- [x] 首个目标为 macOS arm64。建立 AArch64 编码与 Mach-O 目标文件写出，直接从可达 IR 降低标量整数/布尔函数、值调用（含栈参数）和控制流，保留受检算术、除零/溢出诊断与源码行号。平台层使用 Darwin 系统调用输出和退出，目标文件没有未定义符号；`emit-obj` 输出目标文件并经系统链接器与 C 路径对照。见[原生测试](native_test.go)。
- [x] 将机器码生成扩展到数组、字节数组、类、字符串、集合和共享对象等聚合类型及托管清理。原生运行时用 Darwin `mmap`/`munmap` 分配，统一维护引用计数、清理栈、字符串字节存储和 List/Map 存储；保留借用与写时复制、逐分配点失败注入、边界/UTF-8/集合诊断和分配/保留/峰值计数。可达原生声明仍明确拒绝。见[聚合原生测试](native_aggregate_test.go)。
- [x] 用最小平台层完成时钟、文件句柄等剩余原生声明（`now`、`_withFile`、`_read`、`_write` 等）：`now` 直接使用 `gettimeofday`，文件适配层使用 `open`/`read`/`write`/`close` 系统和同步回调，保留路径缓冲、关闭守卫、分块读写、UTF-8/文件错误和失败清理。全量示例和跨模块标准库程序已切到原生后端，标准库与集合算法保持秋浪实现，底层运行时辅助由原生运行时替代；目标文件仍零未定义符号且不依赖项目 C 运行时。见[平台层原生测试](native_platform_test.go)。
- [x] 用相同输入对照 C 后端与原生后端。保留原生分配计数、失败注入、边界检查与回归样例；已覆盖全部示例、跨模块标准库、时钟与文件故障、UTF-8 边界、逐分配点失败清理，以及标量/聚合/集合压力和分配/保留/存活/峰值计数一致。

**验收** 原生路径不生成 C，不启动 C 编译器，不链接项目的 C 运行时。全量示例、错误路径、容器压力和跨模块程序通过。此时构建编译器本身仍需要 Go。

## 4. 独立链接与跨平台

- [x] 直接写入 Mach-O 可执行文件：在最终布局中解析本地字符串 `ADRP`/`ADD` 重定位，写出 `__PAGEZERO`、`__TEXT`（`__text`/`__const`）与 `__LINKEDIT`，用 `LC_MAIN` 指定入口、`LC_LOAD_DYLINKER` 指定系统 dyld、`LC_BUILD_VERSION`/确定性 `LC_UUID` 描述目标，并嵌入按页 SHA-256 校验的 ad-hoc `LC_CODE_SIGNATURE`。`emit-exe`、`build`、`run` 在 macOS arm64 直接生成并运行，不调用 C 编译器、汇编器、链接器或签名工具；伪造 `CC` 与空 `PATH` 回归确认构建无外部进程。产物无 `LC_LOAD_DYLIB`、无未定义符号；系统 dyld 仍加载 OS 自带 libSystem 栈，单列系统依赖。见[独立可执行文件测试](native_exec_test.go)。
- [x] 增加 Linux x86-64 的 ELF 输出和系统调用层，验证无需 libc 的最小静态程序：自行编码 x86-64 指令并写出 `ET_EXEC`（单个 `RX` `PT_LOAD`、不可执行 `PT_GNU_STACK`、`.text`/`.rodata`/`.shstrtab`，无 `PT_INTERP`/`PT_DYNAMIC`/动态段/符号表，RIP 相对地址直接回填）和 `ET_REL` 目标文件（`R_X86_64_PC32` 重定位、已定义 `_start`、无未定义符号、`.note.GNU-stack`，可由 `ld -static` 链接）。该步运行时仅使用 Linux `write`/`exit_group` 系统调用，覆盖标量 `int`/`bool` 值、栈参数块、递归/互递归、泛型标量实例、条件/循环/短路、受检算术与行号诊断以及字符串字面量输出；后续扩展见下一项。已在 linux/amd64 容器和只含生成二进制的空 chroot 中运行，`emit-*` 支持 `--target linux/amd64` 且产物确定。见[独立可执行文件测试](native_exec_test.go)和 [ELF 与 Linux 测试](native_elf_test.go)。
- [x] 将 Linux x86-64 原生覆盖从标量最小静态程序扩展到完整语言与平台声明：复用共享原生降级，经内部 AArch64 形态指令翻译到 x86-64（内存寄存器文件与 Linux 系统调用桥），支持字符串运行时、`int[]`/`byte[]`、类和泛型实例、`List`/`Map` 写时复制、`shared` 共享对象、逐分配点失败注入与内存统计，以及 `now`/文件读写追加平台声明。未知可达原生声明返回明确错误，Linux 宿主 `build`/`run` 直接生成并运行静态 ELF。无 libc 静态 ELF 验收、确定性、目标文件重定位与 `ld -static` 链接、完整聚合/集合/共享/平台执行、与 C 基线的输出/诊断/退出码/计数差分均通过。见[ELF 与 Linux 测试](native_elf_test.go)。
- [x] 扩展到 [Linux arm64](native_linux_aarch64.go)。共享 AArch64 编码器和 ELF 布局，支持静态可执行文件、目标文件、宿主构建与运行。[ELF 测试](native_elf_test.go)检查无动态依赖、缓存前后产物一致和成对重定位。在无 libc 的 Linux arm64 空白容器中验证标准库示例及 LLD 静态链接产物，与 macOS C 基线对照输出、诊断、退出码及内存计数，集合样例覆盖全部五个分配失败点。
- [x] 检查产物的动态依赖和构建时调用的外部进程，按平台公布结果。macOS arm64：构建命令不启动外部进程（`run` 仅启动产物），产物无声明动态库和未定义符号，运行依赖系统 `/usr/lib/dyld` 及其加载的 libSystem 体系，暂不标记为无系统库目标。Linux x86-64 完整原生覆盖：`emit-obj`/`emit-exe`/`build`/`run` 不启动外部进程（伪造 `CC` 与空 `PATH` 的聚合/集合/平台程序回归通过），`ET_EXEC` 无 `PT_INTERP`/`PT_DYNAMIC`/动态段/未定义符号，不依赖 libc 或加载器，直接使用 `mmap`/`munmap`、`open`/`read`/`write`/`close`、`gettimeofday`、`exit_group`，已在 linux/amd64 容器和空 chroot 中运行完整程序，`readelf -d` 无动态段，完整目标文件经 `ld -static` 链接后可运行。Linux arm64：无解释器或动态段，直接使用 Linux 系统调用，文件打开使用 `openat`。空 `PATH` 下的构建和运行通过。

**验收** 使用发布的 `ql` 在无 C 开发工具的干净环境完成构建和运行。macOS 仍可能需要系统提供的 libSystem，必须单列。无 libc 的目标单独验收，只有通过动态依赖检查的平台才标记为无 libc。macOS arm64 已通过空 `PATH`/伪造 `CC` 构建与运行检查；Linux x86-64 完整原生覆盖已通过无动态依赖检查、空 `PATH`/伪造 `CC` 构建和空 chroot 运行检查，标记为无 libc。Linux arm64 已通过静态依赖检查和空白容器执行，标记为无 libc。

## 5. 编译器自举与移除 Go

- [x] 支持[多文件程序](examples/modules/main.qiu)。`import local.report.summary;` 从入口目录加载本地源码，支持嵌套导入、共享依赖去重、私有名称、循环诊断、跨文件泛型和增量构建。见[模块加载器](local_modules.go)和[回归测试](local_modules_test.go)。
- [x] 用 [std.args](std/args.qiu) 提供 `argCount()`、`arg(i)` 和 `args()`，通过 `ql run 文件.qiu -- 参数...` 转发参数。macOS arm64、Linux arm64、Linux amd64 和 C 后端共用从 0 开始且不含程序名的语义。见[示例](examples/args.qiu)和[参数测试](args_test.go)。
- [x] 在 [std.files](std/files.qiu) 实现 `readBytes`、`writeBytes`、`appendBytes`，支持任意字节、缓冲区不足时返回所需长度及重试。文本接口继续验证 UTF-8。见[二进制复制示例](examples/binary.qiu)和[回归测试](binary_files_test.go)。
- [x] 补齐[编译器诊断](diagnostics.go)。命令行显示源码行、列指示和关联位置。[std.diagnostics](std/diagnostics.qiu) 支持连续报告错误，程序完成清理后以状态码 1 退出。见[诊断测试](diagnostics_test.go)。
- [x] 实现测试运行器。`ql test 文件.qiu` 加载入口及本地用户模块，收集以 `test` 开头且后续字符不小写的无参数非泛型 `void` 函数，在源码末尾追加按测试名分发的 `main`（保持原行列不变），编译一次后为每个测试启动独立进程。新增 [std.test](std/test.qiu) 提供 `expect`、`expectInt`、`expectBool`、`expectString` 和 `fail`，通过 `std.diagnostics` 连续报告失败并复用退出状态，不新增原生声明；`std.test` 隐式依赖 `std.args` 和 `std.diagnostics`。运行器输出逐测试的 `PASS`/`FAIL`、缩进失败输出和汇总，支持 `--release`、`--cache-dir`、`--cache-stats`；原生宿主不启动外部进程，其他宿主过渡使用 C 后端。见[测试运行器测试](test_runner_test.go)和[测试示例](examples/tests/strings_test.qiu)。
- [x] 用秋浪重写词法分析器。[compiler/lexer.qiu](compiler/lexer.qiu) 提供 `Token`、`LexResult`、`lexBytes` 和 `lexSource`，镜像 Go 前端 `text/scanner` 配置：Unicode 标识符、Go 风格字符串转义、跳过行/块注释、连续十进制数字合并、双字符运算符、首字符 BOM、CRLF、按码点计数的列，以及非法 UTF-8、NUL、未终止字符串/注释和转义错误的准确位置。Unicode 字母与数字分类使用由 Go 1.27.1（Unicode 17.0.0）生成的完整区间表。见[秋浪词法测试](compiler/lexer_test.qiu)和[Go 差分测试](lexer_rewrite_test.go)。
- [x] 用秋浪重写语法分析器。[compiler/ast.qiu](compiler/ast.qiu) 定义节点数组与子节点下标形式的 AST，保留每个节点的文件名、行列和字节偏移；[compiler/parser.qiu](compiler/parser.qiu) 递归下降解析导入、类与泛型参数、函数和标准库原生声明、参数 `mut`/数组、局部变量、`shared`、`if`/`else`、`while`、`return`、`println`、赋值、调用、方法调用、字段与下标、全部运算符优先级、泛型调用、集合字面量、`List()`/`Map()`、`String(...)` 和 `new` 数组。语法阶段检查重复导入、重复声明、重复字段/参数/类型参数、局部变量重复、不可达语句、`byte` 非数组声明、数组字面量/`new` 元素匹配和 `return` 形态；类型、借用、入口签名和缺失返回路径留给后续阶段。见[秋浪语法测试](compiler/parser_test.qiu)和[Go 差分测试](parser_rewrite_test.go)。
- [x] 用秋浪重写类型与借用检查。[compiler/checker.qiu](compiler/checker.qiu) 提供 `checkModules`、`checkSource`、`checkBytes`、`CheckResult` 和 `CheckedProgram`，在扁平 AST 上完成类型模式与参数数量、值类型循环和展开限制、入口和缺失返回路径、类字段/构造、数组与 `String()`/整数/字符串字面量校验、泛型推断和具体实例检查、集合字面量/方法/下标及运行时泛型实例化、容器存储操作、`shared` 仅类类型和只读别名，以及持续到调用后续实参求值结束的根借用冲突检查。成功结果保存每模块节点表达式类型、解析目标、借用根和标志，以及已检查函数、具体类型定义、受管类型和原生声明。`ModuleInput.prefix` 限定模块私有名称，诊断保留关联位置。Go 对照验证有效程序的函数/类型/受管类型顺序，并对错误位置、消息、关联位置和诊断行逐项比较；差分工具还加载本地、标准和集合运行时模块，并自检检查器自身。见[秋浪检查测试](compiler/checker_test.qiu)和[Go 差分测试](checker_rewrite_test.go)。
- [x] 用秋浪重写中间表示。[compiler/ir.qiu](compiler/ir.qiu) 从秋浪检查结果构造结构化 IR（函数、类、指令、参数与清理信息），`buildIR` 为全部已检查函数（含不可达函数和具体泛型实例）按 Go 前端相同的求值顺序、临时槽和源码位置生成指令，`verifyFunctionIR`/`verifyProgramIR` 按 Go 校验器检查槽位类型、借用、临时值顺序、清理栈、数组下标来源、集合存储操作、字符串字面量和控制流，`reachableIR` 沿 `call` 与显式原生回调表计算可达闭包并保留缺失声明/回调错误，`dumpIR` 输出与 `emit-ir` 逐字节一致的文本。为精确记录结束、括号、条件右括号和 `else` 位置扩展了 [AST](compiler/ast.qiu) 与[语法分析器](compiler/parser.qiu)，并让[检查器](compiler/checker.qiu) 导出每函数实例独立的类型/目标/根/标志快照和结构化声明。见[秋浪中间表示测试](compiler/ir_test.qiu)、[Go 差分测试](ir_rewrite_test.go) 和[差分工具](compiler/ir_dump.qiu)。
- [x] 用秋浪重写机器码生成。[compiler/native_codegen.qiu](compiler/native_codegen.qiu) 消费已验证 IR，从 `main` 沿 `call` 与原生回调裁剪可达函数，为 `darwin/arm64`、`linux/arm64` 和 `linux/amd64` 生成已解析机器码镜像；[compiler/native_state.qiu](compiler/native_state.qiu)、[compiler/native_asm.qiu](compiler/native_asm.qiu) 和 [compiler/native_x86.qiu](compiler/native_x86.qiu) 编码 AArch64、解析分支与 ADRP/ADD 标签地址、驻留字符串并记录重定位，同时把同一 AArch64 形态指令翻译到 x86-64（内存寄存器文件、Linux 系统调用桥和物理入口）；[compiler/native_runtime.qiu](compiler/native_runtime.qiu)、[compiler/native_runtime_ops.qiu](compiler/native_runtime_ops.qiu) 和 [compiler/native_platform.qiu](compiler/native_platform.qiu) 生成系统调用、带单页空闲链表复用的分配器、清理栈、统计、字符串、数组、哈希、环境变量和平台声明助手；[compiler/native_types.qiu](compiler/native_types.qiu) 实现类型布局与 keep/retain/drop/release/集合清理；[compiler/native_lower.qiu](compiler/native_lower.qiu) 规划栈帧并降低全部 IR 指令。镜像输出、字流/代码、只读字符串、符号地址、字符串修正和入口与 Go `nativeImage`/`amd64Image` 逐字节一致。见[秋浪机器码测试](compiler/native_test.qiu)、[Go 差分测试](native_rewrite_test.go) 和[差分工具](compiler/native_dump.qiu)。
- [x] 用秋浪重写链接。[compiler/native_link.qiu](compiler/native_link.qiu) 消费已解析机器码镜像，生成 `darwin/arm64` Mach-O 目标文件和可执行文件（段/节、加载命令、符号表、ADRP/ADD 重定位、字符串地址修补、`LC_UUID` 与按 4 KiB 页计算 SHA-256 CodeDirectory 的 ad-hoc 签名及 SuperBlob）以及 `linux/arm64`/`linux/amd64` 静态 ELF 可执行文件和可重定位目标文件（程序头、节头、`.rela.text`、`.symtab`/`.strtab`、GNU 栈标记、ARM64 ADRP/ADD 与 x86-64 PC32 重定位及最终地址修补），ARM64 文本段按 4 KiB 对齐；[compiler/sha256.qiu](compiler/sha256.qiu) 以纯秋浪实现 SHA-256，支持任意输入切片。秋浪产出的对象/可执行文件与 Go `ObjectForTarget`/`ExecutableForTarget` 逐字节一致。见[秋浪链接测试](compiler/link_test.qiu)、[Go 差分测试](link_rewrite_test.go) 和[差分工具](compiler/link_dump.qiu)。
- [x] 用秋浪重写 CLI。[compiler/cli.qiu](compiler/cli.qiu) 实现参数解析与用法校验、`check`/`emit-ir`/`emit-obj`/`emit-exe`/`build`/`run`/`test` 驱动、输出路径保护与临时文件原子替换、源码/关联诊断摘录及测试运行器（发现、追加 `main`、单独进程、日志缩进和汇总）；[compiler/loader.qiu](compiler/loader.qiu) 统一入口/本地/标准库/集合运行时加载与私有名称限定，[compiler/cli_dump.qiu](compiler/cli_dump.qiu) 为 CLI 入口。[std/host.qiu](std/host.qiu) 和 [std/host.h](std/host.h) 定义并实现 CLI 所需的六个宿主平台声明，Go 与秋浪的 `darwin/arm64`、`linux/arm64`、`linux/amd64` 机器码生成器均加入对应系统调用助手（Darwin `fork`/`proc_info`/`lstat64`，Linux `clone`/`newfstatat`/`renameat`/`mkdirat`/`fchmodat`/`unlinkat`/`readlinkat`/`dup3` 及 x86-64 系统调用桥条目）；原生镜像与 Go 逐字节一致。`--cache-dir`/`--cache-stats` 选项继续解析并接受，但缓存持久化与过渡 `emit-c` 仍由 Go 引导编译器提供，不改变正式 `ql` 的 Go 实现。见[秋浪 CLI 测试](compiler/cli_test.qiu)、[Go 差分测试](cli_rewrite_test.go) 和[宿主接口测试](native_host_test.go)。
- [x] 用最后一版 Go 编译器生成第一代秋浪编译器。AArch64 内部标签地址由 ±1 MiB 的 ADR 改为 ADRP/ADD 页相对序列，Mach-O/ELF 对象与可执行文件的 ARM64 文本段按 4 KiB 对齐，Go 与秋浪机器码生成器和链接器同步更新；共享原生分配器在运行时状态（偏移 96，状态大小 112）中增加 16 KiB 单页空闲链表，复用已释放块并清零载荷，保持分配/保留/存活/峰值计数、`QIU_MEMORY_TEST` 限制和故障注入语义，完整自检从约 10.5 分钟降至约 30 秒。Go 原生后端生成第一代 `compiler/cli_dump.qiu`，第一代生成第二代，第二代生成第三代；[自举测试](bootstrap_test.go) 固定输入路径、仓库根工作目录、显式 `--target`、固定构建环境和无缓存/发布选项，逐字节比较第二代与第三代产物（macOS arm64 本次验证三代产物逐字节相同）；CLI、机器码和链接差分测试工具也改由 Go 原生后端构建。见[链接测试](compiler/link_test.qiu)、[Go 差分测试](link_rewrite_test.go)、[原生差分测试](native_rewrite_test.go)和[自举测试](bootstrap_test.go)。
- [ ] **下一项** 将依赖 Go 的测试驱动和生成工具迁移到秋浪。发布可复验的引导编译器、校验值和重建说明，归档旧工具链。

**验收** 在移除 Go、C 编译器和开发包的机器上，仅用上一版秋浪编译器与项目源码重建编译器、标准库并执行完整测试。第二、三代产物可复现。首次从源码启动仍需可信的引导二进制，持续保留其来源与复验流程。

## 当前复验方式

```sh
go build -o ql .
go test -v -count=1 -run TestNativeInventory ./...
go test -v -count=1 -run TestIR ./...
./ql emit-ir examples/scalar.qiu
./ql emit-ir examples/arrays.qiu
./ql emit-ir examples/collections.qiu
./ql emit-ir examples/memory.qiu
./ql emit-ir examples/stdlib.qiu
go test -count=1 -run TestIRReachability ./...
go test -count=1 -run TestNativeObject ./...
go test -count=1 -run 'TestNative(Aggregate|Feature|Shared|Collection|Mixed|Empty|List)' ./...
go test -count=1 -run 'TestNative(Executable|EmitExecutable|DirectBuild)' ./...
go test -count=1 -run 'TestNative(Time|File|Std|Examples)' ./...
go test -count=1 -run TestLinux ./...
go test -count=1 -run TestLocalModule ./...
./ql run examples/modules/main.qiu
go test -count=1 -run TestProgramArgs ./...
go test -count=1 -run TestBinaryFiles ./...
./ql run examples/args.qiu -- "秋 浪" "" --release
go test -count=1 -run '^TestTestRunner' ./...
./ql test examples/tests/strings_test.qiu
./ql test compiler/lexer_test.qiu
go test -count=1 -run '^TestLexerRewrite' ./...
./ql test compiler/parser_test.qiu
go test -count=1 -run '^TestParserRewrite' ./...
./ql test compiler/checker_test.qiu
go test -count=1 -run '^TestCheckerRewrite' ./...
./ql test compiler/ir_test.qiu
go test -count=1 -run '^TestIRRewrite' ./...
./ql test compiler/native_test.qiu
go test -count=1 -run '^TestNativeRewrite' ./...
./ql test compiler/link_test.qiu
go test -count=1 -run '^TestLinkRewrite' ./...
./ql test compiler/cli_test.qiu
go test -count=1 -run '^TestCliRewrite' ./...
go test -count=1 -run '^TestNativeHost' ./...
go test -count=1 -run '^TestBootstrapSelfHost' ./...
go test -count=1 ./...
QIU_SANITIZE=1 go test -count=1 ./...
go vet ./...
./ql run examples/stdlib.qiu --release
python3 bench.py
```

[迁移测试](migration_test.go) 覆盖原生依赖、字节边界、缓冲区所有权、整数运算、JSON 嵌套边界和无分配查询。[共享对象测试](ir_shared_test.go) 覆盖只读访问、引用计数、提前返回和失败清理。[原生调用测试](ir_native_test.go) 覆盖 `now()`、文件读写与分块传输、`mut Result<String>` 和 `mut byte[]` 参数、行号参数、临时值清理、验证器拒绝非法调用及新旧路径差分。[可达性测试](ir_reachability_test.go) 覆盖函数和泛型实例的传递闭包、原生回调完整依赖、模块裁剪、完整诊断保留、输出确定性、新旧路径差分及裁剪后故障清理。[模块测试](modules_test.go) 覆盖模块顺序、显式/隐式/集合/原生依赖边、声明与实例归属、路径来源分离、私有符号、原生输出选择和并发隔离。[原生测试](native_test.go) 覆盖 AArch64 指令编码产生的 Mach-O 结构、确定性目标文件、标量函数、递归与互递归、短路控制流、栈参数、泛型标量实例、溢出/除零诊断、不可达裁剪和 `emit-obj` CLI；[聚合原生测试](native_aggregate_test.go) 覆盖数组、字节数组、字符串、类、集合、共享对象、混合参数、诊断行号、逐分配点失败注入及与 C 基线一致的分配/保留/峰值计数；[平台层原生测试](native_platform_test.go) 覆盖时钟、文件适配、故障注入、全量示例和跨模块标准库差分；[独立可执行文件测试](native_exec_test.go) 覆盖 `MH_EXECUTE` 段与加载命令、确定性输出、ad-hoc SHA-256 签名校验、无声明动态库/符号表、跨页字符串重定位、`emit-exe`/`build`/`run` CLI、缓存、退出码，以及伪造 `CC` 和空 `PATH` 下的无外部工具构建；[ELF 与 Linux 测试](native_elf_test.go) 覆盖 Linux x86-64 静态 ELF 头部/程序头/节、无动态段和无未定义符号、确定性输出、目标文件符号与重定位、`ld -static` 链接、`--target` CLI/跨目标缓存隔离、完整聚合/集合/共享/平台声明的静态 ELF 执行与诊断、逐分配点失败注入与 C 基线差分、未知原生声明错误，以及 Linux 宿主完整程序 `build`/`run` 无外部工具构建。聚合、平台和差分执行用例在 macOS arm64 或 linux/amd64、linux/arm64 宿主上运行各自的原生目标；ELF 结构用例在任意平台运行，其他平台跳过执行。[测试运行器测试](test_runner_test.go) 覆盖测试发现和签名诊断、入口与本地模块、`std.test` 隐式依赖和声明归属、通过/失败/连续失败输出、运行时错误隔离与源码行号、退出状态、缓存命中、原生宿主无外部工具构建，以及 C 与原生后端输出对照。[词法重写测试](lexer_rewrite_test.go) 逐 token 对照秋浪词法器与 Go 前端的类型、文本、行列、字节偏移及首个错误诊断，覆盖全部仓库 `.qiu` 文件、BOM、CRLF、注释、字符串转义、数字与运算符合并、非法 UTF-8、NUL 和 Unicode 字母/数字区间边界；[秋浪词法测试](compiler/lexer_test.qiu) 覆盖 `lexSource`、`lexBytes` 与错误结果。[语法重写测试](parser_rewrite_test.go) 解析全部仓库 `.qiu` 文件并检查 AST 可达性、子节点范围和位置，逐项对照 Go 前端的语法错误位置、消息和诊断行，覆盖词法错误传播、BOM、泛型调用与比较消歧、集合字面量、数组、`shared`、控制流和运算符优先级；[秋浪语法测试](compiler/parser_test.qiu) 验证 AST 结构和错误结果。[类型与借用重写测试](checker_rewrite_test.go) 对照 Go 前端检查类型/借用错误位置、消息、关联位置和诊断行，覆盖泛型、集合、数组、`shared`/只读/`mut`、字符串与整数、返回路径和模块加载错误，并比较示例、标准库导入、本地模块及自检检查器的已检查函数、类型定义、受管类型和原生声明顺序；[秋浪检查测试](compiler/checker_test.qiu) 验证节点标注、泛型实例、借用关联位置和模块私有性。[中间表示重写测试](ir_rewrite_test.go) 对照 Go `emit-ir` 逐字节比较全部示例、跨模块标准库、本地模块、平台声明、泛型实例、集合、共享对象、字符串转义和不可达函数，并比较可达集合、确定性重复构建与错误诊断；[秋浪中间表示测试](compiler/ir_test.qiu) 验证构造输出、规范化字符串、校验器拒绝、可达性回调和泛型实例。[自举测试](bootstrap_test.go) 先由 Go 编译器生成第一代秋浪编译器，再由第一代生成第二代、第二代生成第三代，在固定输入路径、工作目录、环境、构建选项和显式目标选项下逐字节比较第二代与第三代产物。[标准库测试](stdlib_test.go) 覆盖主要 API、日期对照、文件句柄与分配失败。[文件专项测试](files_test.go) 覆盖短读写、中途失败、零进展、关闭错误、运行时中止、扩容失败和 UTF-8 跨界。[内存](memory_test.go) 和 [集合](collection_test.go) 测试继续作为回归基线。现有消毒器依赖 C 后端，在切换后端前应准备等效的原生检查。
