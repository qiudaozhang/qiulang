# 秋浪 QiuLang

[![CI](https://github.com/qiudaozhang/qiulang/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/qiudaozhang/qiulang/actions/workflows/ci.yml) · [MIT 许可证](LICENSE)

> 秋浪处于实验阶段，尚未发布正式版本。语法、标准库 API 和编译器行为都可能发生不兼容变化。

秋浪是一个静态类型、编译为原生程序的语言。源码后缀为 `.qiu`，编译器命令为 `ql`。当前已能独立自举并支持多模块程序，但语言、标准库和工具链仍处在从原型走向真实项目的阶段。

[独立工具链路线图](ROADMAP.md) 记录了从标准库迁移、原生代码生成到编译器自举的阶段和验收条件，并以阶段 10 的[主流语言差距审计](ROADMAP.md#10-非玩具化差距审计与总目标)重新定制了面向真实项目的阶段 10–18。整数数学、字符串处理、JSON、UTC 日期算法、文件读写的可移植部分和集合算法已用秋浪实现。

## 快速开始

当前独立工具链只需要秋浪编译器和项目源码，不再需要 Go、C 编译器或 C 开发包。`bootstrap/` 发布了 macOS arm64、Linux arm64 和 Linux x86-64 的可信引导二进制、[SHA256SUMS](bootstrap/SHA256SUMS) 以及[来源、重建和完整测试说明](bootstrap/README.md)；旧 Go 工具链、C 过渡头文件和旧基准已归档到 [legacy](legacy/go/README.md)。

macOS arm64、Linux x86-64 和 Linux arm64 上，`emit-obj`、`emit-exe`、`run` 和 `build` 直接生成 Mach-O 或静态 ELF 目标文件/可执行文件，不需要 C 编译器、汇编器、系统链接器或签名工具。`emit-obj`/`emit-exe` 可用 `--target darwin/arm64|linux/amd64|linux/arm64` 交叉指定目标，默认使用当前宿主的原生目标。以下命令从仓库根目录执行；先把对应宿主的引导二进制复制为 `./ql` 即可使用文档中的其余示例：

```sh
cp bootstrap/ql-darwin-arm64 ./ql   # 按宿主选择已发布引导二进制
./ql run examples/hello.qiu
./ql run examples/collections.qiu
./ql run examples/stdlib.qiu
./ql test examples/tests/strings_test.qiu
./ql check examples/sum.qiu
./ql emit-ir examples/scalar.qiu
./ql emit-ir examples/arrays.qiu
./ql emit-ir examples/strings.qiu
./ql emit-ir examples/classes.qiu
./ql emit-ir examples/memory.qiu
./ql build examples/points.qiu --release -o points
./points
./ql emit-exe examples/scalar.qiu --target linux/amd64 -o scalar-linux
./ql emit-obj examples/scalar.qiu --target linux/amd64 -o scalar-linux.o
```

`check` 执行词法、语法、类型与借用检查以及 IR 验证，不启动外部进程。`emit-ir` 输出已验证的中间表示。`emit-exe` 和 `build` 直接写出可执行文件：macOS arm64 为 Mach-O，Linux arm64 和 x86-64 为静态 ELF；`run` 生成临时可执行文件并执行。原生构建路径不调用 C 编译器、汇编器、系统链接器或签名工具。`build` 默认在当前目录生成同名可执行文件，成功后会替换已有的同名可执行文件。`--release` 仍被接受；原生后端目前不区分优化级别。分发时只需将产物复制到兼容架构和内核的机器；Linux 静态产物不依赖 libc 或动态加载器，无需安装 Go、JVM 或秋浪编译器。

仓库中的引导编译器早于流式日志接口。开发版通过 [seed.qiu](compiler/seed.qiu) 过渡，以下命令生成支持新接口的 `./ql-stage2` 并运行完整测试。

```sh
./ql build compiler/bootstrap_tool.qiu -o ql-bootstrap
./ql-bootstrap verify
./ql-bootstrap selfcheck --out ./ql-stage2
```

`selfcheck` 用于日常开发：用上一版编译器构建过渡工具，再由它编译当前源码，逐字节比较第二代与第三代并显示新摘要，再用第二代执行完整测试套件；它不要求与已发布的 `SHA256SUMS` 匹配，默认只写临时目录，`--out` 可在比较和测试都通过后保留第二代。`verify`、`rebuild` 和 `all` 仍保持发布复验语义：`rebuild` 额外要求重建结果与清单校验值一致，`all` 依次校验清单、重建并比较两代、用第二代运行完整测试。

`emit-c`、磁盘缓存和 `cache` 子命令属于已归档的 Go 工具链。秋浪 CLI 为兼容仍解析 `--cache-dir`/`--cache-stats`，但每次执行完整检查，不读写缓存；`emit-c` 和 `cache` 子命令会报告当前不可用。

## 命令行参数

入口仍为 `void main()`。导入 [std.args](std/args.qiu) 后，可以按下标读取参数，也可以用 `args()` 一次取得全部参数。

```java
import std.args;

void main() {
    if (argCount() > 0) {
        println(arg(0));
    }
}
```

在 `ql run` 中把编译选项放在第一个 `--` 前面。后面的每一项都交给程序，包括空字符串、第二个 `--` 和与编译选项同名的参数。运行已构建的程序时直接传参。例如，下面两种方式运行[参数示例](examples/args.qiu)会得到相同输出。

```sh
./ql run examples/args.qiu --release -- "秋 浪" "" --cache-dir --
./ql build examples/args.qiu -o show-args
./show-args "秋 浪" "" --cache-dir --
```

```text
argv[0] = 秋 浪
argv[1] =
argv[2] = --cache-dir
argv[3] = --
```

- `argCount()` 返回程序参数数量，不含可执行文件名。无参数时返回 0。
- `arg(i)` 从 0 开始读取单个 UTF-8 字符串，直接借用进程的参数存储。下标越界或读到非法 UTF-8 时报告行号并以状态码 1 退出。
- `args()` 按传入顺序返回新的 `List<String>`。修改列表不会影响后续调用。无参数时返回空列表。

参数属于运行时输入。引号和转义由调用方的 shell 处理，`ql run` 不会再次拆分或展开参数。

## 编译器诊断

`ql` 将源码错误写入标准错误，首行保留文件名、行号、列号和错误信息。行列从 1 开始，列按 Unicode 码点计数。下方显示编译时读取的源码，制表符按 4 列对齐。重复定义和借用冲突还会标出首次定义或借用的位置。前端遇到首个错误时停止。

```text
main.qiu:2:5: 未知函数或类 missing
 2 |     missing();
   |     ^
```

秋浪程序可以用 [std.diagnostics](std/diagnostics.qiu) 报告多条错误。例如，下面的程序向标准错误写入两行，执行正常的资源清理后以状态码 1 退出。`ql run` 原样传递该状态码。

```java
import std.diagnostics;

void main() {
    reportError("main.qiu", 2, 5, "未知函数或类 missing");
    reportError("", 0, 0, "编译失败");
}
```

`reportError` 自动添加换行。路径为空时只输出消息，行号非正时省略行和列，列号非正时省略列。只导入模块、未调用该函数的程序仍可正常返回 0。文件错误的用法见[二进制复制示例](examples/binary.qiu)。

## 测试运行器

`ql test 文件.qiu` 编译并运行入口文件及已导入本地模块中的测试。测试文件需要 `import std.test;`，不能定义 `main()`；每个测试必须是无参数、非泛型的 `void` 函数，名称以 `test` 开头且后面的第一个字符不是小写字母（例如 `testAdd`、`test_split`、`test解析`；`testing` 和 `tester` 不当作测试）。其他函数和类会被忽略。测试按声明和模块加载顺序执行，没有测试函数时报告错误并以状态码 1 退出。

[测试示例](examples/tests/strings_test.qiu) 演示 `std.strings` 的断言：

```sh
./ql test examples/tests/strings_test.qiu
```

```text
PASS testTrim
PASS testSplitJoin
PASS testParseInt
3 passed, 0 failed
```

[std.test](std/test.qiu) 提供以下断言：

| 调用 | 行为 |
| --- | --- |
| `expect(condition, message)` | `condition` 为 false 时报告 `message`。 |
| `expectInt(actual, expected, message)` | 实际值与期望值不等时报告 `message (expected 期望值, got 实际值)`。 |
| `expectBool(actual, expected, message)` | 同上，输出 `true` 或 `false`。 |
| `expectString(actual, expected, message)` | 同上，期望值和实际值加双引号。 |
| `fail(message)` | 直接报告失败。 |

断言通过 `std.diagnostics` 写入标准错误并把进程退出码记为 1。失败不会中断当前测试函数，后面的语句和断言仍会执行并继续报告；测试正常清理后以状态码 1 结束。`ql test` 为每个测试单独启动一个进程，因此运行时报错、越界、除零或意外非零退出只使该测试失败，后续测试仍会运行。通过的测试不显示标准输出和标准错误；失败的测试缩进显示捕获到的标准输出和标准错误，最后输出 `N passed, M failed`，有失败时 `ql test` 的状态码为 1。`std.test` 隐式依赖 `std.args` 和 `std.diagnostics`；测试运行器用参数 `arg(0)` 选择测试，测试函数不应依赖用户命令行参数。

`ql test` 把按测试名分发的 `main` 追加在原源码末尾，原文件的行列和诊断不变；发现测试后，编译器只重新解析追加了入口函数的文件，复用本次加载的本地模块、标准库和集合运行时。整套测试编译一次，然后逐个执行。macOS arm64、Linux arm64 和 Linux x86-64 宿主直接使用原生后端生成临时可执行文件，不启动外部进程。`--release`、`--cache-dir` 和 `--cache-stats` 仍被参数解析器接受，但当前秋浪编译器不读写磁盘缓存。

开发版逐块输出失败日志，保留超长行、跨块 UTF-8 和内部空行，去掉每个流末尾多余的换行。临时日志仍占用磁盘。发布工具检查子命令时，每个输出流最多接受 64 KiB；超限或读取失败会明确报错，避免把不完整的输出当作通过。

## 编译器重写

编译器自举按词法、语法、类型与借用检查、中间表示、机器码、链接和 CLI 的顺序迁移到秋浪。当前已完成全部阶段，并提供秋浪实现的引导校验、发布清单生成和完整测试驱动；旧 Go 差分对照测试已归档，仅用于追溯实现来源。

[词法分析器](compiler/lexer.qiu) 的 `Token` 保留文件名、行列、字节偏移和原始文本，`LexResult` 同时返回 token 列表或首个错误的位置与消息。`lexBytes` 接受任意字节输入，按源码位置报告非法 UTF-8、NUL、未终止字符串或注释、非法转义和非法整数字面量（空进制前缀、非法数字/尾随字符、位置非法或重复的 `_`）；`lexSource` 接受 UTF-8 `String`。行为与 Go 前端使用的 `text/scanner` 配置一致，并扩展十进制/0x/0b/0o 整数字面量、数字间 `_` 分隔符以及 `<<`/`>>`/`~` 等运算符：Unicode 标识符规则、Go 风格字符串转义、跳过的 `//` 与 `/* */` 注释、`==`/`!=`/`<=`/`>=`/`&&`/`||`/`<<`/`>>` 双字符运算符、首字符 BOM、CRLF、制表符和按码点计数的列。字母与数字分类使用由 Go 1.27.1（Unicode 17.0.0）生成并内嵌的完整区间表。见[秋浪词法测试](compiler/lexer_test.qiu)、[Go 对照测试](legacy/go/lexer_rewrite_test.go) 和[差分输出工具](compiler/lexer_dump.qiu)。

[语法分析器](compiler/parser.qiu) 消费词法 token 并生成 [AST](compiler/ast.qiu)。AST 使用节点数组和子节点下标，避免递归类字段，同时为每个节点保留文件名、行列和字节偏移。解析覆盖导入、类与泛型参数、函数与标准库原生声明、参数 `mut` 与数组类型、局部变量、`shared`、`if`/`else`、`while`、`return`、`println`、赋值、调用、方法调用、字段与下标、包含位运算/移位/一元 `~` 的全部运算符优先级、泛型调用（包括 `>>` 同时关闭两层类型参数的拆分）、集合字面量、`List()`/`Map()`、`String(...)` 和 `new` 数组。语法阶段同时检查重复导入、重复声明、重复字段/参数/类型参数、局部变量重复、不可达语句、`byte` 非数组声明、数组字面量/`new` 元素匹配和 `return` 形态；类型、借用、入口签名和缺失返回路径留给后续检查阶段。`parseBytes`/`parseSource` 的 `allowNative` 控制是否接受标准库中的 `;` 原生声明。见[秋浪语法测试](compiler/parser_test.qiu)、[Go 对照测试](legacy/go/parser_rewrite_test.go) 和[差分输出工具](compiler/parser_dump.qiu)。

[类型与借用检查器](compiler/checker.qiu) 消费已解析模块的扁平 AST。`checkModules` 检查模块列表，`checkSource`/`checkBytes` 词法、解析并检查单文件，返回 `CheckResult`；成功后 `CheckedProgram` 保存每个模块每个节点的表达式类型、解析目标、借用根和只读/共享/字节数组标志，以及已检查函数体顺序、具体类型定义顺序、受管类型和原生声明。检查覆盖类型模式与参数数量、值类型循环和展开限制、入口 `main`、缺失返回路径、类字段/构造、数组字面量与 `new`、`String()` 与字符串 UTF-8 字面量、进制/下划线整数字面量与整数范围（含一元负号下的 `-9223372036854775808`/`-0x8000000000000000`）、位运算/移位仅接受 `int`、`shared` 仅类类型和只读别名、类/容器/数组的 `mut` 借用、调用期间持续到后续实参求值结束的根借用冲突及关联位置、集合字面量与下标/方法、`List`/`Map` 运行时泛型实例化和容器存储操作；没有加载集合运行时模块时仍检查调用方集合类型。与 Go 一致，泛型函数模板只在实例化时检查函数体，泛型类字段在具体类型使用时解析并检查。模块私有名称按 `ModuleInput.prefix` 限定，诊断按报告模块去除前缀并保留 `注：...` 关联位置。见[秋浪检查测试](compiler/checker_test.qiu)、[Go 差分测试](legacy/go/checker_rewrite_test.go) 和[差分输出工具](compiler/checker_dump.qiu)。为准确报告容器下标键错误，AST 的 `Index` 节点还保留右方括号的结束位置。

[中间表示](compiler/ir.qiu) 消费 `CheckedProgram` 和每个检查函数体独立的节点类型/目标标注，构造结构化的 `IrProgram`、`IrFunction`、`IrInstr` 和 `IrClass`。构造过程按 Go 前端相同的求值顺序生成临时槽、受检算术/位运算/移位、字符串/数组/类/集合/共享对象指令、清理栈和逐字段源码位置，并将进制字面量规范化为十进制常量（位运算映射为 `checked.bitand`/`bitor`/`bitxor`/`bitnot`/`shl`/`shr`）；为支持精确位置，[AST](compiler/ast.qiu) 节点额外记录结束 token、括号、条件右括号和 `else` 位置。模块私有名称在变量、参数、字段和函数名上按模块前缀限定。`buildIR` 为全部已检查函数（含不可达函数和具体泛型实例）生成 IR，并在返回前调用 `verifyProgramIR`；`verifyFunctionIR` 镜像 Go 校验器的槽位类型、借用冲突、临时值顺序、清理栈计数、数组下标来源、集合存储运算、字符串字面量与全部控制流规则。`reachableIR` 从入口沿 `call` 指令和显式原生回调表计算可达闭包并报告缺失声明、缺少函数体或回调来源错误；`defaultIrCallbacks` 保留 `@files_withFile -> @files_transfer`、`@files_withBytes -> @files_transferBytes` 和 `@files_withLog -> @files_transferLog`。`dumpIR` 输出与 `ql emit-ir` 逐字节一致的文本，包括原生声明和全部不可达函数。字符串字面量使用 Go 风格解码和规范化转义，Unicode 可打印判定使用由 Go 1.27.1 生成的区间表。见[秋浪中间表示测试](compiler/ir_test.qiu)、[Go 对照测试](legacy/go/ir_rewrite_test.go) 和[差分输出工具](compiler/ir_dump.qiu)（`--reach` 输出可达函数集合）。

[机器码生成](compiler/native_codegen.qiu) 消费已验证 `IrProgram` 并按 `main` 可达性裁剪（复用 `reachableIR` 与原生回调表），为 `darwin/arm64`、`linux/arm64` 和 `linux/amd64` 构造确定性的已解析机器码镜像（早期迁移阶段与 Go 后端逐字节对照，阶段 9 的原生代码生成优化采用新的标量槽/常量/强度削减指令序列）。[native_state.qiu](compiler/native_state.qiu)、[native_asm.qiu](compiler/native_asm.qiu) 和 [native_x86.qiu](compiler/native_x86.qiu) 实现 AArch64 指令编码、分支与 ADRP/ADD 标签地址修正、字符串池与重定位记录，以及把同一 AArch64 形态降级翻译到 x86-64（10 个高频虚拟寄存器固定映射到物理寄存器，其余使用 RBX 寻址的槽位，编译时选择 Linux 系统调用）；[native_runtime.qiu](compiler/native_runtime.qiu)、[native_runtime_ops.qiu](compiler/native_runtime_ops.qiu) 和 [native_platform.qiu](compiler/native_platform.qiu) 生成系统调用、分配器、清理栈、统计、字符串、数组、哈希、环境变量以及文件/时钟/参数/诊断平台助手；共享分配器将 16 KiB 页切分成同一大小的槽位，按 10 档空闲链表复用并清零载荷，单页容纳不下的请求单独映射和释放，同时保持分配/保留/存活/峰值计数、测试限制和故障注入语义；[native_types.qiu](compiler/native_types.qiu) 计算类型布局并生成 keep/retain/drop/release 与集合清理助手；[native_lower.qiu](compiler/native_lower.qiu) 规划栈帧、参数区、临时清理槽与 scratch 区，并降低全部 IR 指令（受检算术、位运算、移位、调用、控制流、字符串、数组、类、集合、`shared`、诊断和清理）；位运算使用 AArch64 `AND`/`ORR`/`EOR` 与 x86-64 翻译，移位使用变量移位指令（AArch64 `LSLV`/`ASRV`；x86-64 `SHL`/`SAR`）并在运行时检查位数 0–63；同时保留并扩展内联常量/标量局部槽合并、冗余 load/store 消除、热标量槽寄存器分配（x19–x27）、相邻结果寄存器转发、比较/条件分支融合、AArch64 `LDP` 数组描述符加载、无符号单次边界/字节检查、常量移位、受检加减/比较的小立即数编码、正 2 的幂除法/取余强度削减、`checked.index` 边界检查融合与重复检查消除、`string.int`+`string.concat` 单次分配融合、标量/容器/类引用与只读 String 参数寄存器 ABI（只读 String 直接传描述符指针，原生声明与平台回调保留参数块）、内联 `string.byteAt`/`string.byteLength`、类字段直读与 `class.new` 临时 String 所有权移动、守卫栈内联 push 与快路径尾调用、运行时字符串/集合助手优化，以及只读 String 借用临时槽复用（只读字节/切片操作、安全同步调用或最终使用后非控制流指令直接复用来源槽，省略多余的 `string.retain` 拷贝、引用计数和清理守卫，`emit-ir` 不变）语义。`native_dump` 差分工具输出目标、AArch64 字流或 x86-64 代码/只读数据、字符串符号与重定位、分支/字符串修正、函数符号地址和入口。见[秋浪机器码测试](compiler/native_test.qiu)、[Go 差分测试](legacy/go/native_rewrite_test.go) 和[差分输出工具](compiler/native_dump.qiu)。

[链接](compiler/native_link.qiu) 消费 `NativeImage`，在秋浪中完成 Mach-O/ELF 布局、符号与重定位表、ADRP/ADD 与 PC 相对地址修补、节区/段/加载命令写出以及 macOS ad-hoc 签名。`darwin/arm64` 与 `linux/arm64` 的文本段（含对象和可执行文件）按 4 KiB 对齐，保证内部 ADRP/ADD 标签页相对寻址在链接后仍与分页边界一致。[sha256.qiu](compiler/sha256.qiu) 用纯秋浪实现 SHA-256（32 位算术、临时填充的 256×256 字节 XOR 查表和直接数组状态适配无位运算的整数模型；轮函数将旋转、三路 XOR 与 AND/CH/MAJ 的字节查表计算展开内联，链接器为内容哈希和全部页摘要共享同一张表），用于可执行文件 UUID 和按 4 KiB 页的 CodeDirectory 摘要。[native_link.qiu](compiler/native_link.qiu) 覆盖 `darwin/arm64` 目标文件与可执行文件（`__PAGEZERO`/`__TEXT`/`__LINKEDIT`、`LC_MAIN`、`LC_LOAD_DYLINKER`、`LC_UUID`、`LC_CODE_SIGNATURE` 与 SuperBlob）以及 `linux/arm64`/`linux/amd64` 静态 ELF 可执行文件与可重定位目标文件（程序头/节头、`.rela.text` 重定位、符号表、GNU 栈标记与字符串地址修补）。`link_dump` 差分工具加载、检查、构建 IR 和机器码镜像后直接写出二进制产物。见[秋浪链接测试](compiler/link_test.qiu)、[Go 差分测试](legacy/go/link_rewrite_test.go) 和[差分输出工具](compiler/link_dump.qiu)。

[CLI](compiler/cli.qiu) 复用已验证的词法、语法、检查、IR、机器码和链接模块，并通过独立的 [cli_output.qiu](compiler/cli_output.qiu) 与引导工具共享输出路径保护、临时文件原子替换和字节转换规则；CLI 提供参数与选项校验、`check`、`emit-ir`、`emit-obj`、`emit-exe`、`build`、`run` 和 `test` 驱动、带源码摘录和关联位置的诊断输出，以及测试发现/分发、独立测试进程、日志缩进和汇总。[loader.qiu](compiler/loader.qiu) 复用统一加载规则（入口、本地模块、标准库隐式依赖、集合运行时、私有名称限定与 EOF 位置）。CLI 运行所需的宿主设施集中在 [std/host.qiu](std/host.qiu)：可执行文件路径与环境变量查询、宿主目标/进程号/退出状态、文件类型与同文件判断、目录/权限/重命名/删除操作，以及带参数和可选重定向的子进程启动与等待；秋浪的三个原生目标直接生成对应系统调用序列（Darwin `proc_info`/`lstat64`/`fork`，Linux `newfstatat`/`*at`/`clone`/`dup3` 及 x86-64 系统调用桥）；旧 Go 后端的逐字节对照测试保留在归档中。`--cache-dir`/`--cache-stats`、`cache` 子命令和 `emit-c` 属于旧 Go 工具链，相关实现和 C 头文件已归档到 [legacy/go](legacy/go/README.md)；秋浪 CLI 对缓存选项只做参数校验并执行完整检查，不读写缓存，也不生成 C。见[秋浪 CLI 测试](compiler/cli_test.qiu)、[宿主接口测试](legacy/go/native_host_test.go) 和[Go 差分测试](legacy/go/cli_rewrite_test.go)。

第一代秋浪编译器由最后一版 Go 编译器从 `compiler/cli_dump.qiu` 生成，源码和 Go 工具链归档在 [legacy/go](legacy/go/README.md)。发布的可信引导二进制和校验值见 [bootstrap/README.md](bootstrap/README.md) 与 [bootstrap/SHA256SUMS](bootstrap/SHA256SUMS)，覆盖 `darwin/arm64`、`linux/arm64` 和 `linux/amd64`。[bootstrap_tool.qiu](compiler/bootstrap_tool.qiu) 用秋浪实现 `verify`、`manifest`、`selfcheck`、`rebuild`、`test` 和 `all`：只依赖 [test_manifest.qiu](compiler/test_manifest.qiu)、[cli_output.qiu](compiler/cli_output.qiu)、SHA-256 和标准库，不加载编译器前端和后端；固定相对输入 `compiler/cli_dump.qiu`、仓库根工作目录、显式 `--target <host>`，共用两代构建与逐字节比较逻辑，按命令核对发布校验值或输出当前源码的新摘要，再运行完整 Qiu 测试套件。`selfcheck` 面向日常开发，不要求匹配 `bootstrap/SHA256SUMS`，默认只写临时目录；`rebuild` 和 `all` 保留发布校验语义。本版已在 macOS arm64 宿主、Linux arm64 和 Linux amd64 容器中完成完整 `all` 复验，详见[三平台复验记录](bootstrap/README.md#三平台复验记录)。

```sh
cp bootstrap/ql-darwin-arm64 ./ql
./ql build compiler/bootstrap_tool.qiu -o ql-bootstrap
./ql-bootstrap verify
./ql-bootstrap selfcheck --out ./ql-stage2
./ql-bootstrap test --compiler ./ql-stage2
```

## 查看编译过程

`./ql emit-ir examples/scalar.qiu` 输出[最大公约数示例](examples/scalar.qiu)的带类型中间表示（IR）。每个函数单独编号，`@3:22` 表示第 3 行第 22 列。比如 `checked.rem` 表示带运行时检查的整数取余，`loop` 到 `while` 之间的指令会在每次迭代前重新计算条件。

用 `./ql emit-ir examples/arrays.qiu` 查看数组操作。参数旁的 `borrow` 和 `mut` 分别表示只读和可写借用。源码中只读借用仍直接写作 `int[]` 或 `byte[]`。访问元素前先执行 `checked.index`，写入字节前还会执行 `checked.byte`。动态数组通过 `array.alloc.guarded` 分配并登记清理，正常离开作用域时通过 `guard.drop` 逆序释放，运行时检查失败时由清理栈统一释放。

用 `./ql emit-ir examples/strings.qiu` 查看[字符串示例](examples/strings.qiu)中的 `choose<String>` 和 `choose<int>`。返回字符串时，`string.return.retain` 先保留返回值，随后 `temp.drop` 清理表达式临时值，`guard.drop` 清理参数和局部变量。直接执行 `return String(bytes);` 且 `bytes` 是局部动态数组时，`string.bytes.take` 在校验 UTF-8 后复用存储。其他字节数组转换使用 `string.bytes.copy`，后续写入不会改变字符串。

用 `./ql emit-ir examples/classes.qiu` 查看[嵌套泛型类示例](examples/classes.qiu)。`class.local` 复制 `Entry`，`class.field` 标出字段所属的对象。函数 `rename` 通过 `mut` 修改副本中的 `Box<String>`，原对象保持不变。含字符串的类在复制时保留字段引用，在作用域结束时递归释放。直接返回类值时，`class.return` 在清理局部变量前保存结果。

用 `./ql emit-ir examples/collections.qiu` 查看[集合示例](examples/collections.qiu)。`collection.empty` 创建空集合，`call @runtime_add<String>` 调用按元素类型生成的追加函数。写入前由秋浪运行时通过 `collection.unique` 检查存储是否独占，需要扩容或复制时用 `collection.allocate` 分配新存储。集合与类共用 `class.local`、`class.guard` 和 `class.return` 等指令管理生命周期。

用 `./ql emit-ir examples/memory.qiu` 查看[共享对象示例](examples/memory.qiu)。`shared.new` 把类值复制到带引用计数的共享盒，`shared.alias` 复用已有共享盒并增加引用，随后由 `shared.guard` 在当前作用域登记清理。来源表达式的临时值在登记前释放；共享绑定及其字段保持只读，可复制为普通值后修改。

用 `./ql emit-ir examples/stdlib.qiu` 可以查看标准库的原生声明和调用。`native` 标出由原生平台层实现的 `_withFile`、`_withBytes`、`_withLog`、`_read`、`_write`、`_writeBytes` 和 `now`；`call` 记录调用位置，原生调用携带源码行号参数用于运行时诊断，普通函数调用不追加。所有具有秋浪函数体的函数（包括调用这些原生声明的标准库包装函数）都生成 `func` 形式的 IR 并通过校验器，`emit-ir` 不再输出 `legacy`。

编译器总是先为所有函数和泛型实例生成并验证 IR，因此不可达函数里的类型错误、非法借用、只读写入、shared 错误和泛型实例化错误仍会保留原有诊断及源码位置。验证完成后，从 `main` 沿 IR 中的 `call` 指令和显式记录的原生回调表计算可达闭包；每条调用边都会考虑，包括位于不会执行的分支中的调用。

`emit-ir` 保留全部已验证的函数、具体泛型实例和已导入的原生声明，方便检查完整程序。原生后端只生成从 `main` 可达的秋浪函数及对应原生实现；未调用的普通函数、`@runtime_*` 泛型实例、标准库函数和原生模块不会进入最终镜像。`id<int>` 与 `id<String>` 按完整内部名称分别裁剪；原生文件适配层通过集中维护的回调表记录 `@files_withFile -> @files_transfer`、`@files_withBytes -> @files_transferBytes` 和 `@files_withLog -> @files_transferLog` 这三条在 IR 中不可见的同步调用，并继续遍历回调的全部传递依赖。`darwin/arm64`、`linux/arm64` 和 `linux/amd64` 的 `run`/`build` 都使用同一可达集合交给原生后端。旧 Go 工具链的 `emit-c` 差分输出和缓存实现已归档，当前工具链不生成 C。

`emit-ir` 只输出检查结果，不启动系统编译器。`check`、`emit-ir` 和原生后端都使用同一条 IR 路径。当前工具链不提供 `emit-c`；相关旧生成器仅保留在归档的 Go 工具链中。

## 原生目标文件与可执行文件

`emit-obj`、`emit-exe`、`run` 和 `build` 复用同一份可达 IR 直接生成 macOS arm64 的 Mach-O 或 Linux arm64/x86-64 的静态 ELF 目标文件/可执行文件，不生成 C，也不启动 C 编译器、汇编器、系统链接器或签名工具。覆盖标量 `int`/`bool`、字符串、`int[]`/`byte[]`、类（含嵌套与泛型实例）、`List`/`Map` 集合和 `shared` 共享对象；支持值/借用/可写参数（含混合聚合参数）、递归、条件与循环、受检算术、下标与字节范围检查、字符串方法、写时复制、别名、提前返回和失败清理。诊断保留源码行号并以状态码 1 退出。

三个原生目标的单函数栈帧上限为 1 MiB，包含调用参数区、局部变量、临时值和清理记录。超过上限时，编译器会报告函数名。递归调用仍受运行环境的总栈空间限制。

`build`、`emit-exe` 和 `emit-obj` 先在输出目录中写入临时文件，再原子替换目标。已有目标必须是普通文件，不能是符号链接、编译器自身或 `.qiu` 源文件。可执行文件只能替换已有可执行文件，目标文件只能替换非可执行文件。

编译器自己编码 AArch64 指令、类型布局、本地字符串重定位和 `__text`/`__const` 段。目标文件内的原生运行时直接使用 Darwin 系统调用：`mmap`/`munmap` 分配和释放托管存储，`write`/`exit` 输出和退出；引用计数、清理栈、字符串存储、`List`/`Map` 的存储原语及类/集合的保留与释放助手都由编译器生成。运行时状态放在入口栈帧中，目标文件没有未定义符号，既不依赖项目 C 运行时也不调用 libc。仍按可达性裁剪函数。

原生平台声明同样由编译器生成并直接使用系统调用：`std.time.now` 通过 `gettimeofday` 返回 `Result<int>`；`std.files` 的文本与二进制接口共享文件打开、读写和关闭逻辑，分别同步回调 `@files_transfer` 和 `@files_transferBytes`，保留路径缓冲分配、关闭守卫、分块读写、UTF-8 错误和失败清理。全量示例（含 `examples/stdlib.qiu`）以及 `std.strings`、`std.json`、`std.math`、`std.time`、`std.files`、`std.errors` 的跨模块程序均可直接生成并运行；未知可达原生声明仍返回包含 `native 后端暂不支持原生函数` 的错误。

`emit-exe` 和 macOS arm64 的 `build`/`run` 直接写出 `MH_EXECUTE`：布局 `__PAGEZERO`、`__TEXT`（`__text`/`__const`）和 `__LINKEDIT`，写出前解析本地字符串 `ADRP`/`ADD` 重定位，通过 `LC_MAIN` 指定入口、`LC_LOAD_DYLINKER` 指定 `/usr/lib/dyld`、`LC_BUILD_VERSION`/确定性 `LC_UUID` 描述目标，并在 `LC_CODE_SIGNATURE` 中嵌入按页 SHA-256 校验的 ad-hoc `CodeDirectory`。可执行文件没有 `LC_LOAD_DYLIB`、未定义符号或符号表，也不调用外部工具。

| 检查项（macOS arm64 直接可执行文件） | 结果 |
| --- | --- |
| 构建时启动的外部进程 | `check`/`emit-ir`/`emit-obj`/`emit-exe`/`build`：无；`run` 只启动生成的程序 |
| 声明的动态库依赖（`LC_LOAD_DYLIB`、`otool -L`、`dyld_info -dependents`） | 无 |
| 系统依赖与加载器 | 系统提供 `/usr/lib/dyld` 和 Darwin 内核系统调用；dyld 启动时仍会加载 OS 自带的 libSystem 体系（`DYLD_PRINT_LIBRARIES=1` 可见），但生成代码不导入或绑定 libSystem 符号，`nm -u` 无未定义符号 |
| 代码签名（`codesign --verify` 与内置页哈希校验） | ad-hoc SHA-256 `CodeDirectory` 有效 |

因此 macOS 暂不标记为无系统库目标，其系统 dyld/libSystem 环境单列。

### Linux x86-64 静态 ELF 与系统调用层

`emit-obj --target linux/amd64` 和 `emit-exe --target linux/amd64` 复用同一份可达 IR：类型布局、清理栈、分配器、字符串/数组/集合运行时和平台声明继续使用共享原生降级，目标相关的 AArch64 形态指令由 x86-64 后端翻译为 x86-64 指令并写出 ELF，不调用 C 编译器、汇编器或链接器。完整覆盖 `int`/`bool`、字符串运行时（拼接、切片、比较、查找、转换与 UTF-8 校验）、`int[]`/`byte[]`、类和泛型实例、`List`/`Map` 写时复制、`shared` 共享对象、受检算术与控制流、逐分配点失败注入和 `now`/文件读写追加平台声明；`--release` 被接受但暂无优化级别差异。

可执行文件是静态 `ET_EXEC`：一个 `RX` `PT_LOAD`、`PT_GNU_STACK`（不可执行栈）、`.text`/`.rodata`/`.shstrtab` 节；没有 `PT_INTERP`、`PT_DYNAMIC`、动态段、动态符号表或未定义符号。字符串地址在最终布局中通过 RIP 相对 `LEA` 直接回填。运行时直接使用 Linux x86-64 原始系统调用 `mmap`/`munmap`、`open`/`read`/`write`/`close`、`gettimeofday` 和 `exit_group`，不链接 libc、不依赖动态加载器；诊断输出到 stderr 并以状态码 1 退出。

目标文件是 `ET_REL`，包含 `.text`、`.rodata`、`.rela.text`（`R_X86_64_PC32` 指向 `.rodata`）、`.symtab`（定义全局 `_start`，无未定义符号）、`.strtab`、`.note.GNU-stack` 和 `.shstrtab`；可由 `ld -static` 链接为静态可执行文件运行。未知的可达原生声明仍以清晰错误拒绝；当前全部语言特性和平台声明都有 Linux 原生输出，Linux x86-64 宿主的 `build`/`run` 直接生成并运行 ELF，不再为该范围回退 C（仅保留通用未支持特性回退分支供未来目标缺口使用）。

| 检查项（Linux x86-64 静态程序） | 结果 |
| --- | --- |
| 构建时启动的外部进程 | `emit-obj`/`emit-exe`/`build`/`run` 在完整原生覆盖内：无（`run` 只启动产物）；伪造 `CC` 与空 `PATH` 的聚合/集合/平台程序构建运行回归通过 |
| 动态依赖（ELF 头/程序头/节与符号） | `ET_EXEC` 无 `PT_INTERP`/`PT_DYNAMIC`/动态段/符号表，无未定义符号；目标文件无未定义符号，重定位只指向 `.rodata` |
| 系统依赖与运行时 | 不依赖 libc 或加载器，直接使用 Linux 系统调用 `mmap`/`munmap`、`open`/`read`/`write`/`close`、`gettimeofday`、`exit_group`；仅内核与进程初始栈 |
| 无 libc 实机验收 | 在 linux/amd64 容器与只含生成二进制的空 chroot 目录中运行含托管分配和平台声明的完整程序；`readelf -d` 显示无动态段；`ld -static` 链接完整目标文件后可运行 |

因此 Linux x86-64 完整原生覆盖标记为无 libc 目标；字符串、聚合类型、集合、共享对象和平台声明均由原生静态 ELF 生成。

```sh
./ql emit-obj examples/scalar.qiu -o scalar.o
./ql emit-exe examples/collections.qiu -o collections
./ql emit-exe examples/scalar.qiu --target linux/amd64 -o scalar-linux
./ql emit-obj examples/scalar.qiu --target linux/amd64 -o scalar-linux.o
./ql build examples/stdlib.qiu -o stdlib
./collections
./stdlib
./scalar-linux
```

### Linux arm64 静态 ELF

```sh
./ql emit-exe examples/stdlib.qiu --target linux/arm64 -o stdlib-arm64
./ql emit-obj examples/stdlib.qiu --target linux/arm64 -o stdlib-arm64.o
```

Linux arm64 宿主的 `build` 和 `run` 默认使用该后端。[平台生成代码](compiler/native_platform.qiu)、[宿主接口生成代码](compiler/native_host.qiu) 和 [x86-64 系统调用桥](compiler/native_x86.qiu) 从初始栈取得环境变量，直接生成 Linux 的 `openat`、`read`、`write`、`close`、`gettimeofday`、`mmap`、`munmap` 和 `exit_group` 调用。生成的静态 ELF 没有动态段或解释器，不依赖 libc。装载段按 64 KiB 对齐，字符串地址按 AArch64 的 4 KiB 页计算。

`emit-obj` 在 `.rela.text` 中成对写入 `R_AARCH64_ADR_PREL_PG_HI21` 和 `R_AARCH64_ADD_ABS_LO12_NC`。可用 LLD 的 ELF 驱动执行 `ld.lld -static -o stdlib-linked stdlib-arm64.o`。直接生成可执行文件时由编译器完成重定位。运行标准库示例时，请在包含 `examples/scores.json` 的项目根目录执行。

### 目标选择和测试选项

`emit-obj` 和 `emit-exe` 支持 `--target darwin/arm64|linux/amd64|linux/arm64`；默认目标为宿主支持的原生目标（macOS arm64 为 `darwin/arm64`，Linux x86-64 为 `linux/amd64`，Linux arm64 为 `linux/arm64`）。`emit-obj` 默认输出当前目录下的同名 `.o`，`emit-exe`/`build` 默认输出当前目录下的同名可执行文件。`--cache-dir`/`--cache-stats` 仍被解析，但当前秋浪编译器不读写磁盘缓存。三个目标的原生程序都识别三个测试用环境变量：`QIU_MEMORY_TEST=1` 在 stderr 输出形如 `allocations=8 retains=28 live=0 peak=7` 的统计，`QIU_TEST_LIMIT=N` 在第 N 次分配前注入 `out of memory`，`QIU_IO_FAULT` 支持 `read`、`short`、`fatal`、`write`、`zero` 和 `close` 文件故障注入，用于核对每个分配点和故障路径的清理与计数。

实现见 [compiler/](compiler) 中的秋浪源码：[native_codegen.qiu](compiler/native_codegen.qiu)、[native_asm.qiu](compiler/native_asm.qiu)、[native_x86.qiu](compiler/native_x86.qiu)、[native_runtime.qiu](compiler/native_runtime.qiu)、[native_runtime_ops.qiu](compiler/native_runtime_ops.qiu)、[native_types.qiu](compiler/native_types.qiu)、[native_platform.qiu](compiler/native_platform.qiu)、[native_lower.qiu](compiler/native_lower.qiu) 和 [native_link.qiu](compiler/native_link.qiu)；旧 Go 后端及测试归档在 [legacy/go](legacy/go/README.md)。

## 示例

```java
class Point {
    int x;
    int y;
}

void move(mut Point p, int dx) {
    p.x = p.x + dx;
}

void main() {
    Point a = Point(1, 2);
    Point b = a;
    move(b, 3);
    println(a.x); // 1
    println(b.x); // 4
}
```

完整示例见 [问候](examples/hello.qiu)、[坐标移动](examples/points.qiu) 和 [数组平均值](examples/sum.qiu)。

## 语言规则

- 入口是 `void main()`。顶层函数允许前向调用和递归。基本类型按值传递，类、集合与数组参数默认只读借用。非 void 函数必须在所有分支返回，检查器保守地认为循环可能执行零次。
- `int` 是 64 位有符号整数。整数字面量支持十进制以及 `0x`/`0b`/`0o`（或大写前缀）进制前缀，数字之间可写 `_`，例如 `0xff`、`0b1010`、`1_000_000`；除法向零截断，余数与被除数同号或为零。溢出、除零、移位位数越界和数组越界会报告行号并以状态码 1 退出。
- `bool` 取 `true` 和 `false`。条件必须是布尔值。`String` 是不可变 UTF-8 字符串，字面量使用双引号和 Go 风格转义，按字节内容比较。内置 `println` 可输出这三种基本类型。
- `class` 定义值类型。用类名按字段顺序构造，赋值复制所有字段，允许嵌套但禁止循环嵌套。目前没有继承、方法或 null。
- `int[] a = {2, 4, 6};` 声明非空、定长的局部数组。下标从 0 开始，用 `a.length` 读长度，用 `a[0] = 3;` 修改元素。可借用传参，暂不支持整体复制、返回或作为字段。
- 变量必须初始化，不能遮蔽外层局部变量。支持带花括号的 `if`、`else`、`while` 和行注释、块注释。语句末尾需要分号。
- 运算符优先级从高到低依次为一元 `! - ~`、`* / %`、`+ -`、`<< >>`、`< <= > >=`、`== !=`、`&`、`^`、`|`、`&&`、`||`。`& | ^ ~` 按 64 位补码逐位运算；`<<` 左移并丢弃高位，`>>` 为算术右移，移位位数在运行时检查为 0–63，越界报告 `shift out of range`。位运算和移位不做整数溢出诊断（按位截断）。参数从左到右求值，逻辑运算短路。除字符串拼接外，没有隐式类型转换。

## 字符串、泛型与集合

这些类型都可以直接使用，无需导入。运行 [collections.qiu](examples/collections.qiu) 可以看到完整示例。

```java
class Box<T> {
    T value;
}

T first<T>(List<T> items) {
    return items[0];
}

void main() {
    List<String> names = ["秋" + "浪", "小明"];
    names.add("用户" + String(names.length + 1));
    Box<String> title = Box(first(names));
    Map<String, int> scores = {"秋浪": 90};
    scores[names[1]] = 95;
    scores.put(names[2], 88);
    println(title.value + "的分数是 " + String(scores[title.value]));
    println(scores.getOrDefault("未知", 0));
}
```

- 当左侧为 `String` 时，右侧可以拼接字符串、整数或布尔值。例如 `"分数 " + 90`。也可以显式写 `String(90)` 或 `String(true)`。
- `s.length` 扫描 UTF-8 并统计 Unicode 码点。`s.substring(start, end)` 按码点取左闭右开区间，例如 `"秋浪😀".substring(1, 3)` 得到 `"浪😀"`。子串共享原始存储，保留短子串也会保留整个原串。支持 `s.contains("秋")` 和 `s.isEmpty()`。
- 泛型类和函数按实际类型生成代码。可从实参推断类型，也可写 `first<String>(names)`。泛型函数体在实例化时检查。目前没有泛型约束，不支持递归嵌套类型或将 `int[]`、`byte[]` 用作类型实参。

| 操作 | `List<T>` | `Map<K, V>` |
| --- | --- | --- |
| 创建空集合 | `List<int> xs = [];` | `Map<String, int> m = {};` |
| 读取 | `xs[i]` 或 `xs.get(i)` | `m[k]` 或 `m.get(k)` |
| 写入 | `xs.add(v)` 追加，`xs[i] = v` 或 `xs.set(i, v)` 替换 | `m[k] = v` 或 `m.put(k, v)` 新增或替换 |
| 查找 | `xs.contains(v)`、`xs.indexOf(v)`，找不到时索引为 -1 | `m.containsKey(k)`、`m.getOrDefault(k, fallback)` |
| 删除 | `xs.remove(i)` 按下标删除，无返回值 | `m.remove(k)` 返回是否删除成功 |
| 长度与清空 | `xs.length`、`xs.size()`、`xs.isEmpty()`、`xs.clear()` | `m.length`、`m.size()`、`m.isEmpty()`、`m.clear()` |

Map 的键和 List 的查找操作仅支持 `int`、`bool`、`String`。Map 的值和 List 的元素还可使用类或嵌套集合。`m.keys()` 和 `m.values()` 返回 List 快照，顺序未指定。直接读取缺失的键、下标越界或子串范围非法会报错退出。键可能缺失时可用 `getOrDefault`，默认值表达式总会求值。

[集合运行时](runtime/collections.qiu) 使用秋浪泛型实现。List 满时容量翻倍。Map 使用线性探测，插入新键前若占用槽位（含已删除槽位）达到四分之三，就按有效键数量决定扩容或清理已删除槽位。底层分配、元素移动与析构由三个目标的原生运行时完成，并针对常见单键探测、追加和标量写入路径内联快路径。

集合赋值时共享底层存储，写入时按需复制。读取嵌套集合得到独立的值，修改后需要写回。下面的代码可放在 `main` 里。

```java
Map<String, List<int>> groups = {"A": [1]};
Map<String, List<int>> old = groups;
List<int> row = groups["A"];
row.add(2);
groups["A"] = row;
println(old["A"].length);    // 1
println(groups["A"].length); // 2
```

## 字节数组与 UTF-8

`byte` 是保留字，当前只用于 `byte[]`。元素写入范围为 0 至 255，读取返回 `int`。字面量数组 `byte[] a = {65, 66};` 长度固定。用 `byte[] b = new byte[n];` 创建的局部数组初始为零，可调用 `b.resize(size);` 调整长度。调整后保留共有前缀，新增字节补零。借用参数不能调整长度。借用、作用域、越界检查和 `int[]` 相同。

```java
String greeting() {
    byte[] data = new byte[3];
    data[0] = 231;
    data[1] = 167;
    data[2] = 139;
    return String(data);
}

void main() {
    String s = greeting();
    println(s);                 // 秋
    println(s.length);          // 1
    println(s.byteLength);      // 3
    println(s.byteAt(0));       // 231
    println(s.byteSlice(0, 3)); // 秋
}
```

`String(data)` 校验 UTF-8。直接返回局部动态数组构造的字符串时，编译器可以复用底层存储。借用参数、栈数组或后续可能修改的数组会复制。`byteSlice(start, end)` 按字节取左闭右开区间，两个端点都必须在 UTF-8 码点边界上。非法字节值、无效 UTF-8 或非法切片会触发运行时清理并退出。

## 内存管理

[内存示例](examples/memory.qiu) 演示了值复制、可变借用、共享快照和动态数组。

| 写法 | 行为 |
| --- | --- |
| `Point b = a;` | 复制为独立值。修改 b 不影响 a。 |
| `int read(Point p)` | 调用期间只读借用。允许多个读者。 |
| `void move(mut Point p, int dx)` | 独占可变借用。调用处直接写 `move(p, 3)`。 |
| `shared Point s = a;` | 从普通值创建只读堆快照，原值仍可修改。 |
| `shared Point t = s;` | s 已经是共享对象，t 复用同一份数据并增加引用计数。 |
| `int[] a = new int[n];` | 独占动态数组，初始化为零，长度固定，允许空数组。 |

类、集合和数组的借用只持续到本次调用完成，参数从左到右求值。若函数声明为 `void update(mut Point dst, Point src)`，调用 `update(p, p)` 会在编译时报错。检查器按最外层变量判断冲突，因此同一对象的不同字段也可能被保守拒绝。可写参数不能接收临时值、共享对象或只读参数。

类按值返回，返回前先复制结果。共享绑定仅限局部变量，不能重新赋值或放进字段，因此当前语言无法创建共享引用环。数组不能逃逸出所属作用域。没有借用返回、通用所有权转移或跨线程共享。

堆分配由栈上的清理记录跟踪。正常离开作用域、循环每轮结束、提前返回时按逆序释放。动态字符串、集合存储和共享对象由引用计数管理，最后一个引用释放时回收。越界、算术错误和分配失败会清理当前调用链并终止程序。操作系统强制终止和栈溢出不属于这条清理路径。

## 多文件程序

在文件开头用 `import local.report.summary;` 加载本地模块。编译器从**入口文件所在目录**查找 `report/summary.qiu`，嵌套导入也使用同一根目录。路径的每一段都是秋浪标识符。只会读取显式导入及其传递依赖，其他同目录文件不会自动加入构建。

[成绩报告示例](examples/modules/main.qiu)分别导入标题和成绩模块。两个模块各自定义私有函数 `_label`，共用 [格式化模块](examples/modules/report/format.qiu)。从项目根目录执行以下命令，程序会输出 `课程：秋浪，最高分：96`。

```sh
cp bootstrap/ql-darwin-arm64 ./ql
./ql run examples/modules/main.qiu
./ql emit-ir examples/modules/main.qiu
```

- 只有入口文件可以定义 `void main()`。所有加载的文件共享公开名称，函数和类直接按名称引用。公开名称重复会报错。
- 多文件程序中，以 `_` 开头的标识符只在本文件可见。不同模块可以使用同名的私有函数、类型和字段。
- 每个文件只能导入同一模块一次。多个文件导入同一模块时只加载一份。导入环会报告依赖链和导入语句的位置，源码错误保留各文件的路径、行列和字节偏移。
- 以 [成绩报告示例](examples/modules/main.qiu) 为例，入口依次导入 `local.report.summary` 和 `local.report.title`，加载顺序为 `main` → `local.report.summary` → `local.report.format` → `local.report.title` → `std.errors` → `std.strings` → `runtime.collections`；`summary` 与 `title` 中同名的私有 `_label` 各自保留独立前缀，共用的 `format` 只加载一次。循环依赖的诊断指向导入语句所在模块的路径和行列，消息列出完整依赖链。
- `check`、`emit-*`、`build`、`run` 和 `test` 都只需指定入口文件，接受 `./`、`../` 等不同拼写的入口路径并把本地模块解析到入口目录。`ql test` 发现入口及加载的本地模块中的测试函数，按模块加载顺序和声明顺序执行，不扫描标准库或集合运行时；[跨模块测试示例](examples/modules/tests.qiu) 输出 `PASS testReport`、`PASS testEmptySummary`。见[加载器测试](compiler/loader_test.qiu)。
- 编译时要保留被导入的源码文件；当前秋浪编译器每次完整加载和检查，不保留磁盘缓存。

## 标准库

在文件开头用 `import std.files;` 等语句导入仓库 `std/` 中的标准库源码。编译器从当前仓库根目录读取标准库和 `runtime/`，本地模块也可以导入标准库。所有加载的模块都接受完整检查，`emit-ir` 保留完整 IR，原生后端只生成从 `main` 可达的函数及对应的原生实现。修改 [std](std) 后无需重新构建引导编译器，只要保留更新后的源码并重新编译程序。

每次编译加载入口、本地模块、标准库和按需集合运行时：入口的模块 ID 是 `main`，本地模块是 `local.<路径>`，标准库是 `std.<name>`，集合运行时是 `runtime.collections`。依赖方向从使用方指向依赖方，包括显式导入、标准库隐式依赖（五个库依赖 `std.errors`，`std.test` 依赖 `std.args` 和 `std.diagnostics`）、集合运行时依赖（使用 `List`/`Map` 的模块指向 `runtime.collections`）和原生实现依赖。模块只加载一次；泛型函数和类的具体实例继承模板所属模块。当前实现不持久化模块图或检查缓存。

从项目根目录执行 `./ql run examples/stdlib.qiu`。[示例](examples/stdlib.qiu) 读取 [scores.json](examples/scores.json)，检查姓名、首个成绩和日期，再输出 JSON 对象。对象字段顺序可能变化。

### 旧 Go 工具链的缓存与增量构建（已归档）

磁盘缓存、检查结果序列化、缓存键、符号依赖图和 `cache` 子命令属于旧 Go 工具链，相关实现、测试和基准已归档到 [legacy/go](legacy/go/README.md) 与 [legacy/benchmarks](legacy/benchmarks/README.md)。8.2 分阶段测量显示读取、词法、语法阶段约 95 ms，只占 `check` 约 18%、macOS `emit-exe` 约 1%，因此暂不启用磁盘缓存；当前秋浪编译器解析并接受 `--cache-dir`/`--cache-stats`，但不创建缓存目录、始终执行完整检查，`cache` 子命令返回明确的不可用错误。`emit-c` 同样只保留在归档的 Go 实现中。见[分阶段耗时与缓存评估](benchmarks/README.md#分阶段耗时与缓存评估)。

### 常用函数

| 模块 | 用法与范围 |
| --- | --- |
| [std.diagnostics](std/diagnostics.qiu) | `reportError(path, line, column, message)` 向标准错误写入[诊断](#编译器诊断)，并将最终退出码设为 1。 |
| [std.args](std/args.qiu) | `argCount()`、`arg(i)` 和 `args()` 读取[命令行参数](#命令行参数)，不含可执行文件名。 |
| [std.strings](std/strings.qiu) | `trim` 去掉两端 ASCII 空白，`toUpper`、`toLower` 转换 ASCII 字母，其他字符保持原样。`startsWith`、`endsWith` 判断前后缀。`parseInt` 严格解析带可选正负号的十进制整数，返回 `Result<int>`。 |
| [std.files](std/files.qiu) | `readFile(path)` 整体读取并检查 UTF-8，返回 `Result<String>`。`writeFile(path, text)` 创建或覆盖，`appendFile(path, text)` 创建或追加，均返回 `Result<bool>`。用 [二进制接口](#二进制文件) 读写任意字节。写入非原子，失败可能留下部分内容。相对路径基于进程工作目录，路径不能包含 NUL。 |
| [std.time](std/time.qiu) | `now()` 和 `parseTime(text)` 返回 Unix 秒数 `Result<int>`。接受 UTC 的 `YYYY-MM-DD` 或 `YYYY-MM-DDTHH:MM:SSZ`，日期默认午夜。`formatTime(seconds)` 返回完整 UTC 时间 `Result<String>`。年份范围 0001 至 9999。另有 `isLeapYear(year)`。 |
| [std.math](std/math.qiu) | `min(a,b)`、`max(a,b)` 直接返回整数。`abs(n)`、`clamp(n,low,high)`、`pow(base,exponent)`、`sqrt(n)` 返回 `Result<int>`，可处理溢出和无效输入。指数须非负，零次幂为 1，平方根向下取整。 |
| [std.test](std/test.qiu) | 供[测试运行器](#测试运行器)使用的断言：`expect`、`expectInt`、`expectBool`、`expectString` 和 `fail`。失败经 `std.diagnostics` 报告，不新增原生声明。 |
| [std.host](std/host.qiu) | 编译器 CLI 使用的宿主平台接口：`hostSelf`、`hostEnv`、`hostTarget`、`hostPid`、`hostSetExit`、`hostFileKind`、`hostSameFile`、`hostMkdir`/`hostChmod`/`hostRename`/`hostUnlink`/`hostRmdir` 和 `hostRun`/`hostArgsLength`/`hostArgsFill`。作为平台依赖单列，不作为普通应用 API。 |

`split("a,,b,", ",")` 保留空项，空分隔符按 Unicode 码点拆分。用 `join(parts, "-")` 拼接。`replace(text, before, after)` 从左到右替换所有不重叠匹配，空搜索串保持原文。分割和裁剪的结果可能持有原串存储。

### 文件读写与资源释放

`readFile` 从 256 字节开始按需扩容，返回的字符串切片共享最后一个缓冲区。读取整个文件需要与文件大小成比例的内存。文件模块在转换前检查 UTF-8，非法输入返回 `invalid UTF-8`。构造字符串时运行时仍会独立验证 UTF-8。

平台层在打开文件后注册关闭操作。正常返回、提前返回和运行时主动报错退出都会执行清理。打开失败返回 `cannot open file`。读写错误或关闭失败返回 `read failed` 或 `write failed`。若传输和关闭都出错，保留传输错误。写入有进展时继续写剩余内容，零进展时返回失败。关闭文件不会回滚已写入的内容。

当前秋浪文件与宿主接口测试见 [tests/files_test.qiu](tests/files_test.qiu)；旧 Go 文件专项测试 [legacy/go/files_test.go](legacy/go/files_test.go) 另外注入了短读写、关闭失败和运行时中止，并保留在归档中。

### 二进制文件

开发版的 `readFileLimited(path, maxBytes)` 返回 `Result<String>`，按字节限制完整文本，超限、非法 UTF-8 和读取失败都会报告错误。`printIndentedFile(path)` 返回 `Result<bool>`，按原始字节分块缩进输出，成功时的布尔值表示是否实际输出了内容。

导入 `std.files` 后，可以直接用 `byte[]` 读写包含 NUL、非法 UTF-8 或任意其他字节的文件。路径仍使用 `String`，不能为空或包含 NUL。

| 调用 | 返回值 | 行为 |
| --- | --- | --- |
| `readBytes(path, buffer)` | `Result<int>` | 从文件开头读入可写缓冲区。成功时 `value` 是实际字节数，缓冲区尾部保持原值。 |
| `writeBytes(path, data)` | `Result<bool>` | 创建或截断文件，写入整个数组。空数组生成空文件。 |
| `appendBytes(path, data)` | `Result<bool>` | 创建文件或在末尾追加整个数组。 |

缓冲区装不下文件时，`readBytes` 保留已经填入的前缀，用 16 KiB 的临时缓冲区读完剩余内容并计数。此时 `ok` 为 `false`，`error` 为 `"buffer too small"`，`value` 为本次读到的文件总长度。可调整局部动态数组大小后重新读取。重试会再次打开文件，文件可能发生变化，因此仍需检查结果。其他读错误的 `value` 为 0，缓冲区可能已被部分改写。

[二进制复制示例](examples/binary.qiu) 在写入前将数组缩到实际读取长度，避免把未使用的尾部也写入文件。以下命令会创建或覆盖 `copy.bin`，只复制内容，不复制文件权限。

```sh
./ql run examples/binary.qiu -- ./ql copy.bin
cmp ./ql copy.bin
```

当前二进制文件覆盖见 [tests/files_test.qiu](tests/files_test.qiu)、[tests/language_test.qiu](tests/language_test.qiu) 和示例 `binary`；旧 Go [二进制文件测试](legacy/go/binary_files_test.go) 覆盖全部 256 种字节值、故障注入和 C 后端对照，保留在归档中。

### JSON

[std.json](std/json.qiu) 使用字符串表示 JSON 片段。数字保留原始写法，字符串值包含 JSON 引号。校验和查询直接扫描输入，无需构建整棵对象树；字符串校验和键匹配不分配临时缓冲区。解码没有转义的字符串时共享原始存储。有转义时先计算解码长度，再分配输出缓冲区。

- `jsonValid(text)` 检查完整输入，最多嵌套 128 层，拒绝孤立的 UTF-16 代理码。
- `jsonGet(text, key)` 和 `jsonAt(text, index)` 返回 `Result<String>`，每次校验整份输入。重复键取最后一项。缺失、类型不符或非法输入返回失败，JSON 的 null 返回成功片段 `"null"`。片段会共享输入存储。
- `jsonQuote(text)` 生成带引号的 JSON 字符串，`jsonDecodeString(fragment)` 将其还原为 `Result<String>`。
- `jsonArray(values)` 接收 `List<String>`，`jsonObject(fields)` 接收 `Map<String, String>`。键用普通字符串，值须为有效 JSON 片段。两者均返回 `Result<String>`。

```java
import std.json;

void main() {
    Map<String, String> fields = {"name": jsonQuote("秋浪"), "age": "3"};
    Result<String> doc = jsonObject(fields);
    if (doc.ok) { println(doc.value); }
}
```

### 数组

[std.arrays](std/arrays.qiu) 提供定长整数数组的常用操作。

```java
import std.arrays;

void main() {
    int[] a = new int[5];
    fill(a, 2);
    a[1] = 7;
    reverse(a);
    println(indexOf(a, 7)); // 3
    println(sum(a));        // 15
}
```

`sum` 与 `indexOf` 只读，空数组分别返回 0 和 -1。查找返回第一个匹配位置，未找到返回 -1。求和会检查整数溢出。`fill` 和 `reverse` 原地修改数组，空数组上无操作。

## 实现与边界

秋浪编译器完全由秋浪源码实现：[cli_dump.qiu](compiler/cli_dump.qiu) 是入口，[lexer.qiu](compiler/lexer.qiu)、[parser.qiu](compiler/parser.qiu)、[checker.qiu](compiler/checker.qiu)、[ir.qiu](compiler/ir.qiu)、[native_codegen.qiu](compiler/native_codegen.qiu)、[native_link.qiu](compiler/native_link.qiu)、[cli.qiu](compiler/cli.qiu) 和 [cli_output.qiu](compiler/cli_output.qiu) 依次完成加载、检查、IR 构造与验证、可达性裁剪、机器码生成、链接和命令行驱动；[loader.qiu](compiler/loader.qiu) 读取仓库中的 `std/` 与 `runtime/` 源码。编译器不调用 Go、C 编译器、汇编器或系统链接器，也不需要下载第三方包。

程序先加载本次用户源码、本地模块、标准库依赖和按需集合运行时，再为每个函数实例生成并验证 IR，按 `main` 可达性裁剪，最后直接写出 Mach-O 或静态 ELF。macOS arm64、Linux arm64 和 Linux x86-64 使用同一套秋浪运行时与平台代码生成；宿主设施集中在 [std/host.qiu](std/host.qiu)，由原生后端直接生成系统调用序列。旧 Go 编译器、C 过渡实现、缓存和差分测试只作为归档保留在 [legacy/go](legacy/go/README.md)，不参与当前构建和测试。

`ql test` 复用同一套完整检查和原生后端，用一个追加的分发入口按测试名逐个启动独立进程隔离运行测试。

生成的程序没有语言级 GC。局部值和定长数组字面量使用自动存储期，字符串字面量使用静态数据。动态数组、共享对象、拼接产生的字符串和集合的底层存储使用受管堆，macOS arm64、Linux arm64 和 Linux x86-64 原生后端分别通过 Darwin/Linux `mmap`/`munmap` 和自维护的引用计数清理。List 使用可扩容连续数组，Map 使用开放寻址哈希表。大对象复制会增加开销，过深递归或过大局部数组可能耗尽栈。支持本地多文件模块，尚无语言级并发。当前适合验证语法与执行模型。

## 验证与测试

[CI](.github/workflows/ci.yml) 按触发事件选择检查范围。所有任务都校验三份引导文件，结束时检查 `bootstrap/` 中已跟踪的文件是否被修改。

- 推送到 `main` 或手动运行 CI 时，Linux amd64、Linux arm64 和 macOS arm64 分别构建引导工具并运行完整 `selfcheck`。
- 向 `main` 提交 PR 时，`PR checks (linux-arm64)` 用发布引导编译器构建 seed，再生成第二代编译器。第二代生成第三代并通过 `cmp` 逐字节比对后，用第二代构建测试工具并执行完整 `test` 套件。该任务会检查三目标产物的确定性，仅在 Linux arm64 上执行生成的程序。需要在合并前实测另两个平台时，可以在仓库对应分支上手动运行 CI。
- 如果 PR 的合并结果相对目标分支只改动 `README.md`、`ROADMAP.md`、`bootstrap/README.md` 或 `benchmarks/README.md`，则额外运行 `git diff --check` 并跳过编译和测试。任何其他路径的变更都运行代码检查。

开发中的源码允许生成与引导版本不同的编译器，但第二代和第三代必须逐字节一致。若分支保护要求 PR 检查通过，请将必需检查配置为 `PR checks (linux-arm64)`。

[Benchmark](.github/workflows/benchmark.yml) 仅手动运行，使用 Linux amd64 上从当前源码构建的编译器。原始数据写入运行日志，汇总表显示在任务摘要中。两个工作流只在公开仓库中运行，不创建版本或上传构建产物。

所有当前验证都只需要已发布的秋浪引导编译器和项目源码，不需要 Go、C 编译器或 C 开发包。引导工具把校验、自检、重建和完整测试串在一起：

```sh
cp bootstrap/ql-darwin-arm64 ./ql
./ql build compiler/bootstrap_tool.qiu -o ql-bootstrap
./ql-bootstrap verify
./ql-bootstrap selfcheck --out ./ql-stage2
```

`selfcheck` 面向开发：用上一版编译器构建过渡工具，再由它编译当前源码得到第二代，再用第二代编译得到第三代，逐字节比较并显示新摘要，然后用第二代执行完整测试套件。它不检查 [bootstrap/SHA256SUMS](bootstrap/SHA256SUMS)，所以修改源码导致产物摘要变化时仍能用于提交前验证。默认只在临时目录写出产物；`--out` 仅在两代比较和完整测试都通过后原子写出，并拒绝覆盖发布引导产物或正在使用的编译器。

`all` 用于发布复验：先核对清单，再通过过渡工具生成第二代、第二代生成第三代，逐字节比较两者并确认与发布校验值一致，最后用第二代执行完整测试。两代构建固定相对输入 `compiler/cli_dump.qiu`、仓库根工作目录、显式 `--target <host>` 和干净环境；工具会拒绝在 `QIU_MEMORY_TEST`、`QIU_TEST_LIMIT` 或 `QIU_IO_FAULT` 存在时执行自检或重建。

当前完整测试由 [`compiler/bootstrap_tool.qiu`](compiler/bootstrap_tool.qiu) 驱动：

- 13 个秋浪测试文件、74 个测试函数：[lexer_test.qiu](compiler/lexer_test.qiu)、[parser_test.qiu](compiler/parser_test.qiu)、[checker_test.qiu](compiler/checker_test.qiu)、[ir_test.qiu](compiler/ir_test.qiu)、[native_test.qiu](compiler/native_test.qiu)、[link_test.qiu](compiler/link_test.qiu)、[cli_test.qiu](compiler/cli_test.qiu)、[loader_test.qiu](compiler/loader_test.qiu)、[tests/language_test.qiu](tests/language_test.qiu)、[tests/stdlib_test.qiu](tests/stdlib_test.qiu)、[tests/files_test.qiu](tests/files_test.qiu)、[examples/tests/strings_test.qiu](examples/tests/strings_test.qiu) 和 [examples/modules/tests.qiu](examples/modules/tests.qiu)。
- 加载器测试覆盖共享依赖模块只加载一次、循环导入依赖链与错误行列偏移、跨模块私有同名符号、规范化入口路径和测试分发复用已加载模块；跨模块测试示例验证测试发现范围。
- [语言测试](tests/language_test.qiu)覆盖算术与短路、受检边界、进制/下划线字面量、位运算与移位、递归、数组与字节、字符串/UTF-8、类复制、泛型、List/Map 写时复制和 `shared` 引用语义；[标准库测试](tests/stdlib_test.qiu)覆盖数组、数学、`Result`、JSON 边界与代理对、UTC 日期和系统时钟；[文件测试](tests/files_test.qiu)覆盖任意字节读写、缓冲区扩容、追加、大文件、非法 UTF-8、错误路径、目录/重命名/删除和宿主接口。
- 13 个示例的构建和运行输出，包括本地跨模块、参数转发（含 UTF-8、空参数和 `--`）和任意字节文件复制。
- 标准库全量导入检查、编译器诊断摘录、输出路径保护，以及失败测试运行器的 `PASS`/`FAIL` 汇总检查。
- 发布工具回归测试：在独立临时目录中构造三个目标的模拟引导产物和 `SHA256SUMS`，覆盖清单缺项、产物缺失、重复项、格式错误、校验值不一致、`manifest` 写入失败、`selfcheck`/`rebuild` 非法输出路径；核对退出状态、完整诊断、原有输出内容不变、成功重写后的清单与 `verify` 结果，以及临时文件清理。
- `darwin/arm64`、`linux/arm64`、`linux/amd64` 三个目标的 `emit-exe`/`emit-obj` 重复生成逐字节确定性、Mach-O/ELF 头检查和宿主可执行文件运行。

### 编译性能基准

[基准报告](benchmarks/README.md) 记录了小程序、多模块示例、编译器自编译和 CLI 测试的耗时、峰值内存与产物大小。用 `./ql run benchmarks/report.qiu -- benchmarks/darwin-arm64.csv` 可从原始样本重新生成表格。开发中的编译器用 `selfcheck` 验证，复现发布版本时使用对应版本的源码和引导文件。

[与 Go 的对比基线](benchmarks/README.md#与-go-的对比基线) 在 macOS arm64 上对比等价程序的编译、构建、运行耗时、峰值 RSS 和产物大小；近期原生代码生成、SHA 与字符串/JSON 标准库优化后，合成 1,500 函数项目构建为 620.97 ms（达到 9.1 近期 ≤1,000 ms 目标，长期 ≤500 ms 未达），小型程序构建为 Go 热构建的 0.08–0.35 倍；`loop`/`fib`/`strings`/`collections`/`objects`/`json` 运行耗时分别为 Go 的 1.65×/1.20×/1.94×/1.46×/1.17×/3.65×，启动 0.69×，9.2 全部近期与长期指标以及 9.3 长期指标（`strings` ≤3×、`json` ≤4×）均已达到；等价源码、采集器和原始样本位于 [`benchmarks/go-compare`](benchmarks/go-compare)。

### 引导复验记录

本版源码 `f677deb` 使用同一组已发布引导二进制在三平台完成完整 `all` 复验，详细记录见 [bootstrap/README.md 的三平台复验记录](bootstrap/README.md#三平台复验记录)。

| 目标 | 复验宿主 | 引导版本 SHA-256 | 第二代 SHA-256 | 第三代 SHA-256 | 交叉生成（macOS arm64 宿主） | 宿主实际运行 |
| --- | --- | --- | --- | --- | --- | --- |
| `darwin/arm64` | macOS arm64 宿主直接运行 | `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88` | `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88` | `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88` | 与发布产物一致 | `selfcheck`、`all` 通过 |
| `linux/arm64` | Linux arm64 `qiu-scratch:test` 容器（无 Go/C/libc） | `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb` | `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb` | `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb` | 与发布产物一致 | `all` 通过（约 2 分 40 秒） |
| `linux/amd64` | Linux x86-64 `alpine:3.20` 容器（无 Go/C 工具链，QEMU 模拟） | `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f` | `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f` | `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f` | 与发布产物一致 | `all` 通过（约 10 分 54 秒） |

Linux 容器中的工具和被测程序都是静态 ELF；Docker `/tmp` tmpfs 需要显式 `exec` 选项，完整复验命令见 [bootstrap/README.md](bootstrap/README.md)。

### 旧 Go 工具链历史测试与基准（已归档）

旧 Go 测试对 C 过渡后端差分、缓存键与失效、检查结果序列化、模块缓存、增量构建、逐分配点失败注入、内存统计、跨目标链接、宿主接口和容器执行做了大量覆盖；源码和测试位于 [legacy/go](legacy/go/README.md)，其中 `bootstrap_test.go` 记录了首次 Go → 秋浪自举。旧缓存和单程序基准脚本、CSV 数据及说明位于 [legacy/benchmarks](legacy/benchmarks/README.md)，只作为历史记录保留。
