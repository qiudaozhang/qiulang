# 秋浪 QiuLang

秋浪是一个静态类型、编译为原生程序的语言原型。源码后缀为 `.qiu`，编译器命令为 `ql`。目前以单文件小程序为目标。

[独立工具链路线图](ROADMAP.md) 记录了从标准库迁移、原生代码生成到编译器自举的阶段和验收条件。整数数学、字符串处理、JSON、UTC 日期算法、文件读写的可移植部分和集合算法已用秋浪实现。

## 快速开始

构建编译器需要 Go 1.22 或更高版本。macOS arm64 上，`emit-obj`、`emit-exe`、`run` 和 `build` 直接生成 Mach-O 目标文件或可执行文件，不需要 C 编译器、汇编器或系统链接器；Linux x86-64 和 arm64 直接写出静态 ELF 目标文件或可执行文件，完整覆盖语言特性和 `now`/文件平台声明，同样不依赖 C 工具链或 libc。`emit-obj`/`emit-exe` 可用 `--target darwin/arm64|linux/amd64|linux/arm64` 交叉指定目标，默认使用当前宿主的原生目标（macOS arm64 或 Linux x86-64 和 arm64）。Linux x86-64 和 arm64 宿主上的 `build`/`run` 直接生成并运行静态 ELF；其他宿主过渡期回退到 C 工具链。`emit-c` 仍可输出供检查的 C。C 路径需要支持 C11 和整数溢出内建函数的 Clang 或 GCC，默认调用 `cc`，可用 `CC` 指定。已在 macOS arm64 和 Linux x86-64 和 arm64 容器验证。

```sh
go build -o ql .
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

`check` 执行词法、语法和类型检查并在内存中生成 C，不启动 C 编译器。`emit-c` 将 C 源码写到标准输出，便于检查。`emit-exe` 和 `build` 直接写出可执行文件：macOS arm64 为 Mach-O，Linux x86-64 和 arm64 为静态 ELF；`run` 生成临时可执行文件并执行。原生构建路径不调用 C 编译器、汇编器、系统链接器或签名工具。`build` 默认在当前目录生成同名可执行文件，成功后会替换已有的同名可执行文件。`--release` 仍被接受；原生后端目前不区分优化级别，C 路径对应 `-O0`/`-O2`。分发时只需将产物复制到兼容架构和内核的机器；Linux x86-64 和 arm64 静态产物不依赖 libc 或动态加载器，无需安装 Go、JVM 或秋浪编译器。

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

参数属于运行时输入，不参与编译缓存键计算。引号和转义由调用方的 shell 处理，`ql run` 不会再次拆分或展开参数。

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

`ql test` 把按测试名分发的 `main` 追加在原源码末尾，原文件的行列和诊断不变；测试文件只编译一次，然后逐个执行。macOS arm64、Linux x86-64 和 arm64 宿主直接使用原生后端生成临时可执行文件，不启动外部进程；其他宿主及 Linux x86-64 的过渡回退使用 C 编译器。支持 `--release`、`--cache-dir 目录` 和 `--cache-stats`；缓存按追加分发入口后的完整测试源码计算。

## 编译器重写

编译器自举按词法、语法、类型与借用检查、中间表示、机器码、链接和 CLI 的顺序迁移到秋浪。当前已完成词法分析器、语法分析器、类型与借用检查器、中间表示、机器码生成、链接和 CLI。

[词法分析器](compiler/lexer.qiu) 的 `Token` 保留文件名、行列、字节偏移和原始文本，`LexResult` 同时返回 token 列表或首个错误的位置与消息。`lexBytes` 接受任意字节输入，按源码位置报告非法 UTF-8、NUL、未终止字符串或注释以及非法转义；`lexSource` 接受 UTF-8 `String`。行为与 Go 前端使用的 `text/scanner` 配置一致：Unicode 标识符规则、Go 风格字符串转义、跳过的 `//` 与 `/* */` 注释、合并连续十进制数字、`==`/`!=`/`<=`/`>=`/`&&`/`||` 双字符运算符、首字符 BOM、CRLF、制表符和按码点计数的列。字母与数字分类使用由 Go 1.27.1（Unicode 17.0.0）生成并内嵌的完整区间表。见[秋浪词法测试](compiler/lexer_test.qiu)、[Go 对照测试](lexer_rewrite_test.go) 和[差分输出工具](compiler/lexer_dump.qiu)。

[语法分析器](compiler/parser.qiu) 消费词法 token 并生成 [AST](compiler/ast.qiu)。AST 使用节点数组和子节点下标，避免递归类字段，同时为每个节点保留文件名、行列和字节偏移。解析覆盖导入、类与泛型参数、函数与标准库原生声明、参数 `mut` 与数组类型、局部变量、`shared`、`if`/`else`、`while`、`return`、`println`、赋值、调用、方法调用、字段与下标、全部运算符优先级、泛型调用、集合字面量、`List()`/`Map()`、`String(...)` 和 `new` 数组。语法阶段同时检查重复导入、重复声明、重复字段/参数/类型参数、局部变量重复、不可达语句、`byte` 非数组声明、数组字面量/`new` 元素匹配和 `return` 形态；类型、借用、入口签名和缺失返回路径留给后续检查阶段。`parseBytes`/`parseSource` 的 `allowNative` 控制是否接受标准库中的 `;` 原生声明。见[秋浪语法测试](compiler/parser_test.qiu)、[Go 对照测试](parser_rewrite_test.go) 和[差分输出工具](compiler/parser_dump.qiu)。

[类型与借用检查器](compiler/checker.qiu) 消费已解析模块的扁平 AST。`checkModules` 检查模块列表，`checkSource`/`checkBytes` 词法、解析并检查单文件，返回 `CheckResult`；成功后 `CheckedProgram` 保存每个模块每个节点的表达式类型、解析目标、借用根和只读/共享/字节数组标志，以及已检查函数体顺序、具体类型定义顺序、受管类型和原生声明。检查覆盖类型模式与参数数量、值类型循环和展开限制、入口 `main`、缺失返回路径、类字段/构造、数组字面量与 `new`、`String()` 与字符串 UTF-8 字面量、整数范围、`shared` 仅类类型和只读别名、类/容器/数组的 `mut` 借用、调用期间持续到后续实参求值结束的根借用冲突及关联位置、集合字面量与下标/方法、`List`/`Map` 运行时泛型实例化和容器存储操作；没有加载集合运行时模块时仍检查调用方集合类型。与 Go 一致，泛型函数模板只在实例化时检查函数体，泛型类字段在具体类型使用时解析并检查。模块私有名称按 `ModuleInput.prefix` 限定，诊断按报告模块去除前缀并保留 `注：...` 关联位置。见[秋浪检查测试](compiler/checker_test.qiu)、[Go 差分测试](checker_rewrite_test.go) 和[差分输出工具](compiler/checker_dump.qiu)。为准确报告容器下标键错误，AST 的 `Index` 节点还保留右方括号的结束位置。

[中间表示](compiler/ir.qiu) 消费 `CheckedProgram` 和每个检查函数体独立的节点类型/目标标注，构造结构化的 `IrProgram`、`IrFunction`、`IrInstr` 和 `IrClass`。构造过程按 Go 前端相同的求值顺序生成临时槽、受检算术、字符串/数组/类/集合/共享对象指令、清理栈和逐字段源码位置；为支持精确位置，[AST](compiler/ast.qiu) 节点额外记录结束 token、括号、条件右括号和 `else` 位置。模块私有名称在变量、参数、字段和函数名上按模块前缀限定。`buildIR` 为全部已检查函数（含不可达函数和具体泛型实例）生成 IR，并在返回前调用 `verifyProgramIR`；`verifyFunctionIR` 镜像 Go 校验器的槽位类型、借用冲突、临时值顺序、清理栈计数、数组下标来源、集合存储运算、字符串字面量与全部控制流规则。`reachableIR` 从入口沿 `call` 指令和显式原生回调表计算可达闭包并报告缺失声明、缺少函数体或回调来源错误；`defaultIrCallbacks` 保留 `@files_withFile -> @files_transfer` 和 `@files_withBytes -> @files_transferBytes`。`dumpIR` 输出与 `ql emit-ir` 逐字节一致的文本，包括原生声明和全部不可达函数。字符串字面量使用 Go 风格解码和规范化转义，Unicode 可打印判定使用由 Go 1.27.1 生成的区间表。见[秋浪中间表示测试](compiler/ir_test.qiu)、[Go 对照测试](ir_rewrite_test.go) 和[差分输出工具](compiler/ir_dump.qiu)（`--reach` 输出可达函数集合）。

[机器码生成](compiler/native_codegen.qiu) 消费已验证 `IrProgram` 并按 `main` 可达性裁剪（复用 `reachableIR` 与原生回调表），为 `darwin/arm64`、`linux/arm64` 和 `linux/amd64` 构造与 Go 后端逐字节一致的已解析机器码镜像。[native_state.qiu](compiler/native_state.qiu)、[native_asm.qiu](compiler/native_asm.qiu) 和 [native_x86.qiu](compiler/native_x86.qiu) 实现 AArch64 指令编码、分支与 ADRP/ADD 标签地址修正、字符串池与重定位记录，以及把同一 AArch64 形态降级翻译到 x86-64（内存寄存器文件、Linux 系统调用桥和物理入口）；[native_runtime.qiu](compiler/native_runtime.qiu)、[native_runtime_ops.qiu](compiler/native_runtime_ops.qiu) 和 [native_platform.qiu](compiler/native_platform.qiu) 生成系统调用、分配器、清理栈、统计、字符串、数组、哈希、环境变量以及文件/时钟/参数/诊断平台助手；共享分配器在运行时状态中维护 16 KiB 单页空闲链表，复用已释放的单页块并清零新分配的载荷，同时保持分配/保留/存活/峰值计数、测试限制和故障注入语义；[native_types.qiu](compiler/native_types.qiu) 计算类型布局并生成 keep/retain/drop/release 与集合清理助手；[native_lower.qiu](compiler/native_lower.qiu) 规划栈帧、参数区、临时清理槽与 scratch 区，并降低全部 IR 指令（受检算术、调用、控制流、字符串、数组、类、集合、`shared`、诊断和清理）。`native_dump` 差分工具输出目标、AArch64 字流或 x86-64 代码/只读数据、字符串符号与重定位、分支/字符串修正、函数符号地址和入口。见[秋浪机器码测试](compiler/native_test.qiu)、[Go 差分测试](native_rewrite_test.go) 和[差分输出工具](compiler/native_dump.qiu)。

[链接](compiler/native_link.qiu) 消费 `NativeImage`，在秋浪中完成 Mach-O/ELF 布局、符号与重定位表、ADRP/ADD 与 PC 相对地址修补、节区/段/加载命令写出以及 macOS ad-hoc 签名。`darwin/arm64` 与 `linux/arm64` 的文本段（含对象和可执行文件）按 4 KiB 对齐，保证内部 ADRP/ADD 标签页相对寻址在链接后仍与分页边界一致。[sha256.qiu](compiler/sha256.qiu) 用纯秋浪实现 SHA-256（以 32 位算术和半字节查表轮函数适配无位运算的整数模型），用于可执行文件 UUID 和按 4 KiB 页的 CodeDirectory 摘要。[native_link.qiu](compiler/native_link.qiu) 覆盖 `darwin/arm64` 目标文件与可执行文件（`__PAGEZERO`/`__TEXT`/`__LINKEDIT`、`LC_MAIN`、`LC_LOAD_DYLINKER`、`LC_UUID`、`LC_CODE_SIGNATURE` 与 SuperBlob）以及 `linux/arm64`/`linux/amd64` 静态 ELF 可执行文件与可重定位目标文件（程序头/节头、`.rela.text` 重定位、符号表、GNU 栈标记与字符串地址修补）。`link_dump` 差分工具加载、检查、构建 IR 和机器码镜像后直接写出二进制产物。见[秋浪链接测试](compiler/link_test.qiu)、[Go 差分测试](link_rewrite_test.go) 和[差分输出工具](compiler/link_dump.qiu)。

[CLI](compiler/cli.qiu) 复用已验证的词法、语法、检查、IR、机器码和链接模块，提供与 Go 命令行一致的用法与选项校验、`check`、`emit-ir`、`emit-obj`、`emit-exe`、`build`、`run` 和 `test` 驱动、输出路径保护与临时文件原子替换、带源码摘录和关联位置的诊断输出，以及测试发现/分发、独立测试进程、日志缩进和汇总。[loader.qiu](compiler/loader.qiu) 复用统一加载规则（入口、本地模块、标准库隐式依赖、集合运行时、私有名称限定与 EOF 位置）。CLI 运行所需的宿主设施集中在 [std/host.qiu](std/host.qiu)：可执行文件路径与环境变量查询、宿主目标/进程号/退出状态、文件类型与同文件判断、目录/权限/重命名/删除操作，以及带参数和可选重定向的子进程启动与等待；[std/host.h](std/host.h) 为过渡 C 后端提供等价实现，Go 与秋浪三个原生目标直接生成对应系统调用序列（macOS arm64 的 `proc_info`/`lstat64`/`fork` 约定，Linux arm64 的 `clone`/`newfstatat`/`*at` 映射，以及 x86-64 系统调用桥扩展），镜像继续逐字节一致。`cli_dump`、机器码和链接差分工具现已由 Go 原生后端直接构建；完整编译器与 CLI 使用 ADRP/ADD 扩展标签寻址范围，不再受 AArch64 ADR ±1 MiB 限制，产出的对象和可执行文件仍由秋浪链接器直接写出。`--cache-dir`/`--cache-stats`、`cache` 子命令和过渡 `emit-c` 仍由 Go 引导编译器负责；秋浪 CLI 对缓存选项只做参数校验并执行完整检查，不读写缓存，也不生成 C。完整测试见[秋浪 CLI 单元测试](compiler/cli_test.qiu)、[Go 差分测试](cli_rewrite_test.go) 和[宿主接口原生测试](native_host_test.go)。

第一代秋浪编译器现已可由最后一版 Go 编译器生成：Go `emit-exe compiler/cli_dump.qiu --target <宿主目标>` 写出第一代，第一代用同一份源码写出第二代，第二代再写出第三代。[自举测试](bootstrap_test.go) 固定输入相对路径 `compiler/cli_dump.qiu`、仓库根工作目录、显式 `--target` 目标选项和子进程环境（去除 `QIU_*` 调试/故障变量，固定 `TZ=UTC` 与 `SOURCE_DATE_EPOCH=0`），逐字节比较第二代与第三代产物；macOS arm64 本次验证三代产物逐字节相同，阶段构建约 45 秒。Go 前端、正式编译路径、缓存持久化、过渡 `emit-c` 和部分测试驱动目前仍使用 Go 实现；秋浪从词法到 CLI 的完整前端、机器码生成、链接和命令驱动已能自编译，产出与 Go 后端逐字节一致，供后续移除 Go 依赖时复验。

```sh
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
```

## 查看编译过程

`./ql emit-ir examples/scalar.qiu` 输出[最大公约数示例](examples/scalar.qiu)的带类型中间表示（IR）。每个函数单独编号，`@3:22` 表示第 3 行第 22 列。比如 `checked.rem` 表示带运行时检查的整数取余，`loop` 到 `while` 之间的指令会在每次迭代前重新计算条件。

用 `./ql emit-ir examples/arrays.qiu` 查看数组操作。参数旁的 `borrow` 和 `mut` 分别表示只读和可写借用。源码中只读借用仍直接写作 `int[]` 或 `byte[]`。访问元素前先执行 `checked.index`，写入字节前还会执行 `checked.byte`。动态数组通过 `array.alloc.guarded` 分配并登记清理，正常离开作用域时通过 `guard.drop` 逆序释放，运行时检查失败时由清理栈统一释放。

用 `./ql emit-ir examples/strings.qiu` 查看[字符串示例](examples/strings.qiu)中的 `choose<String>` 和 `choose<int>`。返回字符串时，`string.return.retain` 先保留返回值，随后 `temp.drop` 清理表达式临时值，`guard.drop` 清理参数和局部变量。直接执行 `return String(bytes);` 且 `bytes` 是局部动态数组时，`string.bytes.take` 在校验 UTF-8 后复用存储。其他字节数组转换使用 `string.bytes.copy`，后续写入不会改变字符串。

用 `./ql emit-ir examples/classes.qiu` 查看[嵌套泛型类示例](examples/classes.qiu)。`class.local` 复制 `Entry`，`class.field` 标出字段所属的对象。函数 `rename` 通过 `mut` 修改副本中的 `Box<String>`，原对象保持不变。含字符串的类在复制时保留字段引用，在作用域结束时递归释放。直接返回类值时，`class.return` 在清理局部变量前保存结果。

用 `./ql emit-ir examples/collections.qiu` 查看[集合示例](examples/collections.qiu)。`collection.empty` 创建空集合，`call @runtime_add<String>` 调用按元素类型生成的追加函数。写入前由秋浪运行时通过 `collection.unique` 检查存储是否独占，需要扩容或复制时用 `collection.allocate` 分配新存储。集合与类共用 `class.local`、`class.guard` 和 `class.return` 等指令管理生命周期。

用 `./ql emit-ir examples/memory.qiu` 查看[共享对象示例](examples/memory.qiu)。`shared.new` 把类值复制到带引用计数的共享盒，`shared.alias` 复用已有共享盒并增加引用，随后由 `shared.guard` 在当前作用域登记清理。来源表达式的临时值在登记前释放；共享绑定及其字段保持只读，可复制为普通值后修改。

用 `./ql emit-ir examples/stdlib.qiu` 可以查看标准库的原生声明和调用。`native` 标出由原生平台层实现的 `_withFile`、`_withBytes`、`_read`、`_write`、`_writeBytes` 和 `now`；`call` 记录调用位置，C 后端生成原生调用时追加行号参数，普通函数调用不追加。所有具有秋浪函数体的函数（包括调用这些原生声明的标准库包装函数）都生成 `func` 形式的 IR 并通过校验器，`emit-ir` 不再输出 `legacy`。

编译器总是先为所有函数和泛型实例生成并验证 IR，因此不可达函数里的类型错误、非法借用、只读写入、shared 错误和泛型实例化错误仍会保留原有诊断及源码位置。验证完成后，从 `main` 沿 IR 中的 `call` 指令和显式记录的原生回调表计算可达闭包；每条调用边都会考虑，包括位于不会执行的分支中的调用。

`emit-ir` 保留全部已验证的函数、具体泛型实例和已导入的原生声明，方便检查完整程序。`emit-c` 只输出可达秋浪函数的原型与定义，以及可达原生函数所需的 C 模块；未调用的普通函数、`@runtime_*` 泛型实例、标准库函数和原生模块不会进入 C。`id<int>` 与 `id<String>` 按完整内部名称分别裁剪；原生文件适配层通过集中维护的回调表记录 `@files_withFile -> @files_transfer` 和 `@files_withBytes -> @files_transferBytes` 这两条在 IR 中不可见的同步调用，并继续遍历回调的全部传递依赖。当前只做函数级裁剪，保留基础运行时、字符串运行时、类型布局与辅助函数以及 List/Map 的 C 存储操作；尚未做类型裁剪、常量折叠或内联。macOS arm64 和 Linux x86-64 和 arm64 的 `run`/`build` 都使用同一可达集合交给原生后端，不生成 C。

`emit-ir` 只输出检查结果，不启动系统编译器。`check`、`emit-ir`、`emit-c` 和原生后端都使用同一条 IR 路径；旧生成器仅保留用于差分测试，无需修改源码。

## 原生目标文件与可执行文件（实验性）

`emit-obj`、`emit-exe`、`run` 和 `build` 复用同一份可达 IR 直接生成 macOS arm64 的 Mach-O 目标文件或可执行文件，不生成 C，也不启动 C 编译器、汇编器、系统链接器或签名工具。覆盖标量 `int`/`bool`、字符串、`int[]`/`byte[]`、类（含嵌套与泛型实例）、`List`/`Map` 集合和 `shared` 共享对象；支持值/借用/可写参数（含混合聚合参数）、递归、条件与循环、受检算术、下标与字节范围检查、字符串方法、写时复制、别名、提前返回和失败清理。诊断保留源码行号并以状态码 1 退出。

三个原生目标的单函数栈帧上限为 1 MiB，包含调用参数区、局部变量、临时值和清理记录。超过上限时，编译器会报告函数名。递归调用仍受运行环境的总栈空间限制。

`build`、`emit-exe` 和 `emit-obj` 先在输出目录中写入临时文件，再原子替换目标。已有目标必须是普通文件，不能是符号链接、编译器自身或 `.qiu` 源文件。可执行文件只能替换已有可执行文件，目标文件只能替换非可执行文件。

编译器自己编码 AArch64 指令、类型布局、本地字符串重定位和 `__text`/`__const` 段。目标文件内的原生运行时直接使用 Darwin 系统调用：`mmap`/`munmap` 分配和释放托管存储，`write`/`exit` 输出和退出；引用计数、清理栈、字符串存储、`List`/`Map` 的存储原语及类/集合的保留与释放助手都由编译器生成。运行时状态放在入口栈帧中，目标文件没有未定义符号，既不依赖项目 C 运行时也不调用 libc。仍按可达性裁剪函数。

原生平台声明同样由编译器生成并直接使用系统调用：`std.time.now` 通过 `gettimeofday` 返回 `Result<int>`；`std.files` 的文本与二进制接口共享文件打开、读写和关闭逻辑，分别同步回调 `@files_transfer` 和 `@files_transferBytes`，保留路径缓冲分配、关闭守卫、分块读写、UTF-8 错误和失败清理。全量示例（含 `examples/stdlib.qiu`）以及 `std.strings`、`std.json`、`std.math`、`std.time`、`std.files`、`std.errors` 的跨模块程序均可直接生成并运行；未知可达原生声明仍返回包含 `native 后端暂不支持原生函数` 的错误。

`emit-exe` 和 macOS arm64 的 `build`/`run` 直接写出 `MH_EXECUTE`：布局 `__PAGEZERO`、`__TEXT`（`__text`/`__const`）和 `__LINKEDIT`，写出前解析本地字符串 `ADRP`/`ADD` 重定位，通过 `LC_MAIN` 指定入口、`LC_LOAD_DYLINKER` 指定 `/usr/lib/dyld`、`LC_BUILD_VERSION`/确定性 `LC_UUID` 描述目标，并在 `LC_CODE_SIGNATURE` 中嵌入按页 SHA-256 校验的 ad-hoc `CodeDirectory`。可执行文件没有 `LC_LOAD_DYLIB`、未定义符号或符号表，也不调用外部工具。

| 检查项（macOS arm64 直接可执行文件） | 结果 |
| --- | --- |
| 构建时启动的外部进程 | `check`/`emit-ir`/`emit-c`/`emit-obj`/`emit-exe`/`build`：无；`run` 只启动生成的程序 |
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

Linux arm64 宿主的 `build` 和 `run` 默认使用该后端。[平台层](native_linux_aarch64.go)从初始栈取得环境变量，直接调用 Linux 的 `openat`、`read`、`write`、`close`、`gettimeofday`、`mmap`、`munmap` 和 `exit_group`。生成的静态 ELF 没有动态段或解释器，不依赖 libc。装载段按 64 KiB 对齐，字符串地址按 AArch64 的 4 KiB 页计算。

`emit-obj` 在 `.rela.text` 中成对写入 `R_AARCH64_ADR_PREL_PG_HI21` 和 `R_AARCH64_ADD_ABS_LO12_NC`。可用 LLD 的 ELF 驱动执行 `ld.lld -static -o stdlib-linked stdlib-arm64.o`。直接生成可执行文件时由编译器完成重定位。运行标准库示例时，请在包含 `examples/scores.json` 的项目根目录执行。

### 目标选择和测试选项

`emit-obj` 和 `emit-exe` 支持 `--target darwin/arm64|linux/amd64|linux/arm64` 与 `--cache-dir` 复用前端检查结果；默认目标为宿主支持的原生目标（macOS arm64 为 `darwin/arm64`，Linux x86-64 为 `linux/amd64`，Linux arm64 为 `linux/arm64`；其他宿主保持 `darwin/arm64` 交叉输出）。`emit-obj` 默认输出当前目录下的同名 `.o`，`emit-exe`/`build` 默认输出当前目录下的同名可执行文件。`check`、`emit-ir`、`emit-c` 仍只做检查、IR 或 C 输出。为对照 C 路径，三个目标的原生程序都识别三个测试用环境变量：`QIU_MEMORY_TEST=1` 在 stderr 输出形如 `allocations=8 retains=28 live=0 peak=7` 的统计，`QIU_TEST_LIMIT=N` 在第 N 次分配前注入 `out of memory`，`QIU_IO_FAULT` 支持 `read`、`short`、`fatal`、`write`、`zero` 和 `close` 文件故障注入，用于核对每个分配点和故障路径的清理与计数。实现见 [native.go](native.go)、[native_asm.go](native_asm.go)、[native_lower.go](native_lower.go)、[native_collection.go](native_collection.go)、[native_types.go](native_types.go)、[native_platform.go](native_platform.go)、[native_runtime.go](native_runtime.go)、[native_runtime_ops.go](native_runtime_ops.go)、[native_aarch64.go](native_aarch64.go)、[native_macho.go](native_macho.go)、[native_target.go](native_target.go)、[native_x86_64.go](native_x86_64.go)、[native_x86_64_emu.go](native_x86_64_emu.go)、[native_elf.go](native_elf.go)、[native_linux_target.go](native_linux_target.go) 和 [main.go](main.go)，测试见 [native_test.go](native_test.go)、[native_aggregate_test.go](native_aggregate_test.go)、[native_platform_test.go](native_platform_test.go)、[native_exec_test.go](native_exec_test.go) 和 [native_elf_test.go](native_elf_test.go)。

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
- `int` 是 64 位有符号整数，字面量为十进制。除法向零截断，余数与被除数同号或为零。溢出、除零和数组越界会报告行号并以状态码 1 退出。
- `bool` 取 `true` 和 `false`。条件必须是布尔值。`String` 是不可变 UTF-8 字符串，字面量使用双引号和 Go 风格转义，按字节内容比较。内置 `println` 可输出这三种基本类型。
- `class` 定义值类型。用类名按字段顺序构造，赋值复制所有字段，允许嵌套但禁止循环嵌套。目前没有继承、方法或 null。
- `int[] a = {2, 4, 6};` 声明非空、定长的局部数组。下标从 0 开始，用 `a.length` 读长度，用 `a[0] = 3;` 修改元素。可借用传参，暂不支持整体复制、返回或作为字段。
- 变量必须初始化，不能遮蔽外层局部变量。支持带花括号的 `if`、`else`、`while` 和行注释、块注释。语句末尾需要分号。
- 运算符优先级从高到低依次为一元 `! -`、`* / %`、`+ -`、`< <= > >=`、`== !=`、`&&`、`||`。参数从左到右求值，逻辑运算短路。除字符串拼接外，没有隐式类型转换。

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

[集合运行时](runtime/collections.qiu) 使用秋浪泛型实现。List 满时容量翻倍。Map 使用线性探测，插入新键前若占用槽位（含已删除槽位）达到四分之三，就按有效键数量决定扩容或清理已删除槽位。底层分配、元素移动与析构仍由 C 运行时完成。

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
go build -o ql .
./ql run examples/modules/main.qiu
./ql emit-ir examples/modules/main.qiu
```

- 只有入口文件可以定义 `void main()`。所有加载的文件共享公开名称，函数和类直接按名称引用。公开名称重复会报错。
- 多文件程序中，以 `_` 开头的标识符只在本文件可见。不同模块可以使用同名的私有函数、类型和字段。
- 每个文件只能导入同一模块一次。多个文件导入同一模块时只加载一份。导入环会报告依赖链，源码错误保留各文件的路径和行列。
- `check`、`emit-*`、`build`、`run` 和缓存命令都只需指定入口文件。编译时要保留被导入的源码文件。传递依赖发生变化时，编译器重新判断哪些函数可以复用。

## 标准库

在文件开头用 `import std.files;` 等语句导入随编译器嵌入的标准库。本地模块也可以导入标准库。所有加载的模块都接受完整检查，`emit-ir` 保留完整 IR。C 和原生后端只生成从 `main` 可达的函数及对应的原生实现。修改 [std](std) 后需重新构建编译器。

每次编译独立记录模块身份、来源路径、源码与原生头文件资源、token 区间、声明归属和直接依赖。入口文件是 `main` 模块，本地模块是 `local.<路径>`，标准库是 `std.<name>`，集合运行时是 `runtime.collections`；传入路径即使与嵌入文件相同，入口文件仍归 `main`。依赖方向是使用方到依赖方，分为用户显式导入、标准库源码隐式依赖（五个库依赖 `std.errors`，`std.test` 依赖 `std.args` 和 `std.diagnostics`）、集合运行时依赖（源码命中 `List`/`Map` 的模块指向 `runtime.collections`）和原生实现依赖（`std.time` 对 `std.errors` 的结果宏依赖，只在时钟实现被选中参与输出时使用）。依赖按来源、目标和类别去重；模块只加载一次，但保留不同来源的边。泛型函数和类的具体实例继承模板所属模块，例如 `id<int>` 随用户定义归 `main`，`success<int>`、`Result<int>` 归 `std.errors`，`@runtime_add<int>` 归 `runtime.collections`。这些结构化模块信息由加载、声明收集、原生输出和后续缓存复用；当前的模块加载图还不能单独充当完整缓存键。

从项目根目录执行 `./ql run examples/stdlib.qiu`。[示例](examples/stdlib.qiu) 读取 [scores.json](examples/scores.json)，检查姓名、首个成绩和日期，再输出 JSON 对象。对象字段顺序可能变化。

### 缓存键与失效规则

编译器在内存中为一次前端检查建模两种输入键，并比较两个不可变快照生成失效计划。键和计划的计算本身不读写磁盘，通过 `--cache-dir` 启用编译缓存，或用 `cache` 命令管理缓存。默认的 `check`、`emit-ir`、`emit-c`、`run`、`build` 仍执行完整加载、类型检查、IR 生成与验证。

- 构建上下文 `BuildContext`：独立的键格式版本、明确维护的编译器语义版本、目标 `GOOS`/`GOARCH`、按名称和值规范排序的前端选项。缺少任意必填字段返回错误。`--release`、`-o`、临时路径、`CC`、环境变量、时间和进程 ID 不在检查键内；`BackendOptions` 明确排除，仅供将来目标文件或可执行文件缓存另行列明后端工具链身份。
- 模块输入键 `ModuleKey`：组合构建上下文、模块自身摘要（稳定 ID、来源类别、原始路径、私有前缀、原始源码字节、可选头文件的路径、有无状态和原始内容）和规范排序后的直接依赖记录（来源、目标、类别及目标模块完整键）。每条依赖保留 `import`、`std-source`、`runtime-collections`、`native` 的区别，变化沿使用方到依赖方反向传播；例如修改 `std.errors` 会同时改变 `std.time`、`std.files` 和入口模块键，未依赖它的 `std.arrays` 不变。
- 整次检查键 `CheckKey`：组合构建上下文、入口身份、`OrderedModules()` 的实际加载顺序、每个模块的 ID 和完整模块键，以及全局资源摘要。全局资源包括 `runtimeC`、`stringsC`、`listC`、`mapC` 的名称和原始内容；原生回调表目前作为整体保守纳入，修改回调来源或目标只使整次检查失效，不扩散到源码模块键。未加载的标准库源码不会被自动纳入；`std/*.h` 与 `runtime/collections.qiu` 分别随所属模块计入并沿依赖传播。
- 失效计划 `DiffSnapshots`：按固定顺序给出 `Added`、`Removed`、`Changed`、`Unchanged` 四组互斥模块和 `CheckChanged`；原因区分上下文、模块自身源码或身份、头文件、直接依赖边集合、传递依赖目标、全局资源和加载顺序。无旧快照的冷启动把所有当前模块列为新增并标记整次检查失效；相同输入重复比较无失效。

编码使用 SHA-256，所有变长字段和列表都带长度或数量前缀，无序选项与依赖按全部字段规范排序，摘要以内部定长类型保存、仅在展示时转为小写十六进制。源码按原始字节处理：空白、注释、换行、BOM 或路径变化都会保守失效，不做 token 等价、路径清洗、大小写折叠或 Unicode 归一化。键不依赖 map 遍历顺序、token 区间、`decl.start`、声明数量、泛型实例创建顺序或文件时间。快照构建后不持有可变的模块表、选项 map、依赖切片或资源副本。

版本维护：改变编码、字段范围或失效语义时递增 `CacheKeyFormatVersion`；语言语义、IR、验证规则、ABI 或内建规则变化时递增 `CompilerSemanticVersion`，不依赖 Git、构建时间或默认 `(devel)`。跨模块泛型实例（如 `success<P>`、`Result<P>`）仍归模板所在模块 `std.errors`，但字段布局取决于用户模块的 `P`；因此即使标准库模块输入键相同，模块键相同也不能授权复用已检查 IR、实例、类型布局或带绝对 token 下标的声明。当前只有完整检查输入相同才是未来整次检查复用的候选。

实际对照：对导入 `std.time`、`std.files`、`std.arrays` 的程序，只改入口输出 `42` 为 `43` 时仅 `main` 变化；只改 `std.errors` 源码或头文件时 `std.errors`、`std.time`、`std.files`、`main` 变化而 `std.arrays` 保持；只改 `std.files` 头文件时仅 `std.files` 与 `main` 变化。仅改 `runtimeC` 等全局运行时资源时所有模块键保持不变，但整次检查键变化。详见[缓存键测试](cache_keys_test.go)。

### 检查后的符号与布局依赖

内部接口 `BuildSymbolSnapshot(program, context, resources)` 先核对完整 `CheckKey`，再从新检查或恢复的 `CheckedProgram` 按需构造依赖图。`Dependencies()` 返回排序去重后的边副本，方向从使用者指向依赖项。符号按模块和完整内部名称区分，具体实例继承模板归属，具体 List、Map 布局归入 `runtime.collections`。分析覆盖不可达函数的已验证 IR。

`DiffSymbols(previous, current)` 分开比较签名和函数体，列出新增、删除、直接变化的符号，以及合并间接影响后的 `Affected` 和所属模块 `Modules`。布局和模板变化沿新旧图反向传播，遇到调用、原生回调或函数体内用到的类型时只影响该函数体。当前无内联，单独修改函数体不会使调用者失效。构建上下文中参与检查键的字段变化会影响全部符号。

例如，用户类 `Box` 包含字段 `P item`，即使 `std.errors` 源码不变，调整 `P` 的字段顺序也会影响 `Box`、`Result<Box>` 和 `success<Box>`，同一模块里的 `Result<int>` 和 `success<int>` 不受影响。

`ChangedResources` 单列 C 输出所需的资源变化。基础和字符串运行时始终参与，集合运行时按具体布局选择，原生头文件沿可达原生函数和原生模块依赖选择。只对可达原生函数记录回调边。

这份计划只分析检查后的符号差异。源码位置、输出顺序及未实例化模板的函数体没有独立的符号摘要，进入 IR 操作数的行号仍参与比较。空计划不能保证输出逐字节一致，也不能据此恢复缓存或跳过检查。原有输入键、检查结果格式及普通编译流程保持不变。见[符号依赖测试](symbol_dependencies_test.go)。

### 整次检查结果的内存往返

检查成功后会提取独立于 `parser` 的 `CheckedProgram`：全部已校验函数与具体泛型实例（包括不可达函数）的 IR、声明与模块归属、类与容器类型、字段布局、模板替换环境、托管属性、类型定义顺序以及所有必要源码位置。未指定 `--cache-dir` 时，`check`、`emit-ir`、`emit-c`、`run`、`build` 仍执行完整加载、收集、类型检查、实例化和 IR 验证，然后直接从该结构输出；普通编译不编码也不解码，不读写磁盘缓存、不设进程级缓存、不跳过检查，也没有性能承诺。`legacyC` 仅继续用于差分测试，不参与序列化。

序列化只用于整次检查结果，仍以完整 `CheckKey` 为唯一输入身份，不能拿某个 `ModuleKey` 恢复单模块或部分程序。格式细节：

- 外层格式版本为 `qiu-checked-program-1`，与 `CacheKeyFormatVersion`、`CompilerSemanticVersion` 分开维护；外层依次保存版本、完整 32 字节 `CheckKey`、带长度前缀的载荷和覆盖版本/键/载荷的 SHA-256 内容校验。任何外层或载荷布局变化都必须递增结果格式版本并同步文档和测试；当前版本不就地迁移，旧版本明确拒绝。
- 载荷采用确定性二进制编码：定长整数按大端，所有计数、字符串、路径和原始文本均按长度前缀存原始字节，不改写 UTF-8、不做路径规范化或大小写清洗。字符串/文件名、声明与字段 token（文本、类别及 `Filename`/`Offset`/`Line`/`Column`）和指令位置逐字段保存。无序索引与模板替换环境按键排序，声明以确定性编号引用；原始声明顺序、类型定义顺序、原型顺序、IR 函数顺序和模块声明归属按原语义列表保存。声明显式区分类、普通函数和原生声明，不保存原编译的绝对 `decl.start` token 下标。
- 不保存 `parser`、源码副本、token 流、生成的 C、IR dump、`p.header`、最终输出或原编译器对象表。泛型模板及其实例各只记录一次，实例保留明确替换环境并继承模板模块；声明、函数查找表、实例表和模块索引恢复后指向同一规范声明对象，函数共享类型与托管索引而不重复保存类型表。

恢复接口只接受编码字节、当前输入、当前 `BuildContext` 和可信的 `GlobalResources`。当前环境仅通过 `lex` 和 `imports` 加载到声明收集之前，不调用 `collect`、源码检查、`p.function` 或 `specialize`。恢复前先重新计算当前环境的期望 `CheckKey` 并要求与结果键完全一致，因此同路径改源码、同源码改路径、版本/目标/前端选项或全局资源变化都拒绝；仅后端选项变化仍可恢复。解码后先校验引用、模块归属（对照当前模块 token 范围以及原始 token 名称、类别和位置；具体实例继承模板归属并校验源位置）、类型与模板替换、托管属性、类型依赖顺序、入口签名、重复或遗漏函数体及原生声明约束（仅限具有头文件资源的标准库模块）、可执行 IR 只引用已具体化的类/容器类型（保留未实例化模板元数据），再对所有函数（含不可达函数）重新运行 `functionIR.verify` 并重新计算 `reachableIR`；类型头文件由与正常检查共用的 `emitTypeDefinition` 根据结构化顺序重新生成。

恢复时从当前嵌入式标准库的顶层声明读取原生签名，逐项核对函数名、返回类型、参数数量、顺序、名称、类型和 `mut` 属性。即使函数不可达，缺失或不匹配的原生声明也会导致恢复失败。未实例化泛型模板按前端的模式检查规则恢复，只保留声明元数据，不能进入具体类型定义序列。输出 IR 和 C 每次使用独立临时缓冲区，不写回已检查结果，因此同一结果可重复输出、两次恢复不共享可变声明、指令切片或缓冲区。

失败时（格式版本、截断、内容校验、尾随内容、键不匹配、结构语义错误或 IR 验证失败）返回可诊断错误和不存在的可用结果，不偷偷回退到普通编译。内容校验用于发现意外损坏，不提供来源认证。内存恢复和磁盘恢复都要求完整程序的输入匹配。相关测试见 [checked_program_test.go](checked_program_test.go) 和 [checked_codec_test.go](checked_codec_test.go)。

当前源码在默认构建上下文和全局资源下的实测（不设大小或速度门槛）：

| 程序 | 已验证 IR 函数数 | 编码字节数 | IR/C 往返逐字节一致 |
| --- | --- | --- | --- |
| [examples/hello.qiu](examples/hello.qiu) | 1 | 729 | 是 |
| [examples/collections.qiu](examples/collections.qiu) | 9 | 67084 | 是 |
| [examples/stdlib.qiu](examples/stdlib.qiu) | 76 | 527278 | 是 |
| 代表性跨模块泛型程序 A（见[已检查程序测试](checked_program_test.go)） | 4 | 11689 | 是 |

### 按模块持久化检查结果

缓存目录由调用者指定。请使用自己控制的本地目录，缓存包含源码路径、名称和字面量，不能用来加载不可信的第三方文件。

```sh
./ql cache store .qiu-cache examples/stdlib.qiu
./ql cache verify .qiu-cache examples/stdlib.qiu
./ql cache clean .qiu-cache
```

- `store` 执行完整检查，成功后才写入。每个文件在同目录临时写入、同步、关闭并重命名，最后发布整次检查清单。内容相同的已有文件保持原样。写入中断可能留下未引用对象，下次写入可重用。
- `verify` 根据当前输入重算完整检查键，读取清单和全部模块，重建并验证检查结果。成功时无输出，未命中或损坏时以非零状态退出并给出不同诊断。缺少已引用模块属于损坏。命令不会执行程序、生成可执行文件或回退到完整编译。
- `clean` 用于离线清理，运行前请停止对该目录的缓存读写。仅删除当前版本目录下符合命名规则的清单、模块文件、函数索引和临时普通文件，保留其他文件、符号链接和其他版本目录。当前没有自动淘汰。

磁盘格式 `qiu-modules-1` 使用独立版本子目录。每个 `<内容摘要>.module` 包含磁盘版本、内存格式版本、模块 ID、模块键和归属该模块的声明、泛型实例、布局记录、托管属性及 IR 指令。具体 List、Map 布局归集合运行时。模块内容相同可以跨检查共享，模块键相同但具体实例不同会生成不同对象。

`<CheckKey>.manifest` 保存版本、完整检查键、载荷摘要、按加载顺序排列的模块摘要、全局索引与记录组装顺序，以及清单自身校验。组装时按顺序消费模块记录，核对模块身份、键、长度、内容摘要和完整载荷，再走内存恢复的结构与 IR 验证。单份清单及其引用的文件合计上限为 128 MiB。格式改变时递增磁盘版本，旧目录隔离，重新执行 `store` 生成新版本，无原地迁移。

实现和测试见 [module_cache.go](module_cache.go) 与 [module_cache_test.go](module_cache_test.go)。

### 启用增量编译

`check`、`emit-ir`、`emit-c`、`emit-obj`、`emit-exe`、`run`、`build` 都接受 `--cache-dir 目录`。默认不读写缓存。可同时指定 `--cache-stats` 将命中统计写到标准错误，标准输出仍可直接重定向。

```sh
./ql check examples/stdlib.qiu --cache-dir .qiu-cache --cache-stats
./ql emit-ir examples/stdlib.qiu --cache-dir .qiu-cache --cache-stats > stdlib.ir
```

- `exact=true` 表示完整检查键命中。编译器加载当前 token 和模块环境，恢复检查结果并重新验证 IR，跳过声明收集、函数体检查和 IR 构造。此时两项函数级计数均为零。
- `exact=false` 时重新收集声明、检查类型模式并建立实例队列。`reused` 统计跳过源码函数体检查和 IR 构造的具体函数数，`checked` 统计本次从源码检查的函数数。两者都包含不可达函数和具体泛型实例。无论命中与否，都根据当前声明验证 IR，并按需重新输出 IR、C、目标文件或可执行文件。macOS arm64 的 `run`/`build` 使用同一缓存检查结果直接生成可执行文件；Linux x86-64 和 arm64 宿主同样直接生成静态 ELF；其他宿主的过渡回退仍调用 C 编译器。
- 例如，使用空目录首次检查 `examples/stdlib.qiu` 会检查 76 个函数。保持路径不变并在文件末尾追加 `void extra(){}` 后，实测为 `exact=false reused=76 checked=1`。这些计数不代表耗时收益。

函数级判断发生在函数体检查前。编译器用带位置的函数 token、实例替换、检查上下文、可能引用的声明签名和传递字段类型计算函数键。隐式集合调用还保守计入已加载的集合运行时模块键。仅改被调函数体时，位置未移动的调用者可以复用。签名或布局变化、位置移动以及某些同名符号变化可能触发重查。全局 C 资源变化会使整次检查键失效，函数 IR 仍可按上述规则复用。

每个含 IR 的模块在同一入口路径和检查上下文下共用一个 `.functions` 索引。它只保存最近一次发布的函数集合，按 IR 顺序记录函数键、指令范围、类型和泛型实例请求。模块对象摘要只记录一次。每次编译按需读取并校验各模块索引和对应的模块对象，函数键匹配后才重放请求并复用指令。未匹配的函数从源码重新检查。

同一模块的索引只需一次临时写入、同步和重命名，内容未变则跳过写入。并发写入时最后发布的完整索引生效，切换源码版本可能减少函数级复用。历史检查清单与模块对象保持独立，仍可完整命中。函数索引版本为 `qiu-function-2`，旧版单函数 `.function` 文件不参与增量查找，`cache clean` 会一并清理。变更键语义或索引格式时递增 `functionIndexVersion`。`cache store` 可重建索引，`cache verify` 只验证清单及其引用的模块。

缺失或损坏的缓存会触发重新检查。若复用后检查出错，编译器用全新的解析器禁用复用重试，保留源码诊断。检查失败不写入新结果。缓存写入失败时，普通编译报告警告并继续使用已检查结果，显式 `cache store` 则报告失败。见 [incremental.go](incremental.go) 和[增量编译测试](incremental_test.go)。

### 可恢复的错误

[std.errors](std/errors.qiu) 提供 `Result<T>`。字符串、文件、JSON、日期和数学模块都会自动引入它，也可单独导入。成功时读取 `value`，失败时读取 `error`。编译器不会强制检查 `ok`。无法分配内存、普通算术运算溢出和越界仍会清理资源并终止程序。

```java
import std.files;

void main() {
    Result<String> text = readFile("examples/scores.json");
    if (!text.ok) {
        println(text.error);
        return;
    }
    println(text.value);
}
```

自定义函数可以返回 `success(value)` 或 `failure(fallback, message)`。用 `orElse(result, fallback)` 取成功值或备用值。备用值表达式总会求值。库函数失败时提供空字符串、0 或 false 作为占位值。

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

[文件专项测试](files_test.go) 注入短读写、读写失败、写入零进展、关闭失败及运行时中止。大文件用例在 1,048,579 字节输入上逐一模拟 16 个分配点失败，同时存活的受管分配峰值为 3 个。

### 二进制文件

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

[二进制文件测试](binary_files_test.go) 覆盖全部 256 种字节值、空文件、缓冲区边界、截断和追加、无效路径、借用检查、缓存恢复、短读写、失败清理及与 C 后端的结果对照。

### JSON

[std.json](std/json.qiu) 使用字符串表示 JSON 片段。数字保留原始写法，字符串值包含 JSON 引号。校验和查询直接扫描输入，无需构建整棵对象树。解码没有转义的字符串时共享原始存储。有转义时先计算解码长度，再分配输出缓冲区。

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

编译器使用 Go 标准库。第一遍加载本次用户源码、标准库依赖和按需集合运行时，记录每项声明及实例的模块归属；第二遍为每个函数实例生成并验证 IR，随后计算可达性，再用声明归属选择原生实现、只把可达函数交给后端。macOS arm64 直接生成 Mach-O 目标文件或带签名的可执行文件，Linux x86-64 和 arm64 直接生成静态 ELF，均不调用系统 C 编译器、汇编器或链接器；C 后端仍用于 `emit-c` 差分和其余宿主的过渡路径。无需下载第三方包。编译器自身使用 Go 的 GC。

`ql test` 复用同一套完整检查和原生/C 后端，用一个追加的分发入口按测试名逐个启动独立进程隔离运行测试。

生成的程序没有语言级 GC。局部值和定长数组字面量使用自动存储期，字符串字面量使用静态数据。动态数组、共享对象、拼接产生的字符串和集合的底层存储使用受管堆，macOS arm64 与 Linux（x86-64、arm64）原生后端分别通过 Darwin/Linux `mmap`/`munmap` 和自维护的引用计数清理。List 使用可扩容连续数组，Map 使用开放寻址哈希表。大对象复制会增加开销，过深递归或过大局部数组可能耗尽栈。支持本地多文件模块，尚无语言级并发。可通过 `--cache-dir` 启用前端增量编译。当前适合验证语法与执行模型。

## 验证与测速

```sh
go test -count=1 ./...
go test -count=1 -run TestNativeObject ./...
go test -count=1 -run 'TestNative(Aggregate|Feature|Shared|Collection|Mixed|Empty|List)' ./...
go test -count=1 -run 'TestNative(Executable|EmitExecutable|DirectBuild)' ./...
go test -count=1 -run 'TestNative(Time|File|Std|Examples)' ./...
go test -count=1 -run TestLinux ./...
./ql test examples/tests/strings_test.qiu
go test -count=1 -run '^TestTestRunner' ./...
./ql test compiler/lexer_test.qiu
go test -count=1 -run '^TestLexerRewrite' ./...
./ql test compiler/parser_test.qiu
go test -count=1 -run '^TestParserRewrite' ./...
./ql test compiler/checker_test.qiu
go test -count=1 -run '^TestCheckerRewrite' ./...
go vet ./...
QIU_SANITIZE=1 go test -count=1 ./...
go test -bench=BenchmarkCompile -benchmem
python3 bench.py
python3 -B -m unittest test_bench_cache
python3 bench_cache.py --cases points --modes check build --runs 2
/usr/bin/time -l ./points
```

[集合 IR 测试](ir_collections_test.go) 对含 `List<String>` 和 `Map<String,List<String>>` 字段的泛型类循环复制和修改 10,000 次。受管堆累计分配 30,003 次，同时存活峰值为 6 个，退出时为 0。两轮短用例覆盖两条返回路径，逐一模拟 9 个分配点失败。另有[新旧路径对照](ir_test.go)检查列表越界、缺失键的报错位置和退出时的清理。

[类 IR 测试](ir_classes_test.go) 覆盖泛型嵌套、自赋值、字段借用、提前返回和 8 个分配失败点。循环 10,000 次，共分配 20,002 次，受管堆分配同时存活峰值为 4 个，结束时为 0。校验器还会拒绝通过只读参数写入字段、对同一根对象进行冲突借用，以及在临时对象释放后读取其字段。

[字符串 IR 测试](ir_strings_test.go) 覆盖嵌套调用、参数重赋值、切片、短路求值和按字符串长度分配数组。让 12 次分配逐一失败并检查退出时存活分配为 0。另一个用例循环 10,000 次，共分配 20,000 次，同时存活峰值为 1 个。这里统计的是运行时管理的堆分配数量。

[数组 IR 测试](ir_arrays_test.go) 让嵌套调用中的 8 次分配依次失败，检查越界、非法字节、负长度和超大长度下的清理。循环 10,000 次的用例检查累计分配 40,000 次、同时存活峰值 4 个、退出时为 0。[新旧路径对照](ir_test.go) 还检查了赋值左侧越界时不会执行右侧函数。

[共享对象 IR 测试](ir_shared_test.go) 检查 `shared.new`、`shared.alias` 和 `shared.guard` 的只读访问、引用计数与失败清理。含嵌套共享的循环 10,000 轮，累计分配 35,000 次、增加共享引用 5,000 次、同时存活峰值 4 个、退出时为 0。短用例逐一模拟 5 个分配点失败，含字符串字段的返回用例模拟 3 个分配点，退出时存活分配均为 0。校验器还会拒绝写入共享字段、把普通值当作共享别名、未登记清理或遗漏释放。

[原生目标文件测试](native_test.go) 覆盖 AArch64 指令编码、Mach-O 结构、确定性输出、标量函数、递归、短路、栈参数、泛型标量实例、溢出/除零诊断、不可达裁剪和 `emit-obj` CLI；[聚合原生测试](native_aggregate_test.go) 覆盖数组与字节数组调整大小、字符串方法与 UTF-8 错误、类和泛型复制、集合写时复制、共享对象、混合参数、边界诊断行号、逐分配点失败注入以及与 C 基线一致的分配/保留/峰值计数；[独立可执行文件测试](native_exec_test.go) 覆盖 `MH_EXECUTE` 段与加载命令、确定性输出、内置 ad-hoc 签名页哈希、无声明动态库/符号表、跨页字符串重定位、`emit-exe`/`build`/`run` CLI、缓存统计、退出码穿透，以及伪造 `CC` 和空 `PATH` 下的无外部工具构建；[ELF 与 Linux 测试](native_elf_test.go) 覆盖 Linux x86-64 和 arm64 静态 ELF 头部/程序头/节、无动态段与无未定义符号、确定性输出、目标文件符号与重定位、`ld -static` 链接、`--target` CLI、跨目标缓存隔离、完整聚合/集合/共享/平台声明的静态 ELF 执行与诊断、逐分配点失败注入与 C 基线差分、未知原生声明错误，以及 Linux 宿主完整程序 `build`/`run` 无外部工具构建。聚合、平台和差分执行用例在 macOS arm64 或 linux/amd64、linux/arm64 宿主上运行各自的原生目标；ELF 结构用例在任意平台运行，其他平台跳过执行。

[平台层原生测试](native_platform_test.go) 覆盖 `now`、文件读写与追加、缺失/非法 UTF-8 和 UTF-8 边界、`QIU_IO_FAULT` 六类故障、逐分配点失败注入、全量示例与跨模块标准库差分，逐项对照 C 后端的输出、诊断、退出码和分配/保留/存活/峰值计数；在 macOS arm64 和 linux/amd64、linux/arm64 宿主上分别执行对应原生目标。

[测试运行器测试](test_runner_test.go) 覆盖测试发现与签名诊断、入口和本地模块、`std.test` 的隐式依赖和声明归属、通过/失败/连续失败输出、运行时错误隔离与源码行号、退出状态、缓存命中、原生宿主不启动外部进程构建，以及 C 与原生后端输出对照。

[词法重写测试](lexer_rewrite_test.go) 编译并运行[秋浪词法器差分工具](compiler/lexer_dump.qiu)，逐 token 对照 Go 前端的类型、文本、行列和字节偏移，并比较首个错误的位置、消息和诊断行。用例覆盖仓库中全部 `.qiu` 源文件、空输入、BOM、CRLF、注释和转义边界、数字与运算符合并、非法 UTF-8 序列、NUL、位置失效规则，以及 Unicode 字母和数字区间的全部边界。[秋浪单元测试](compiler/lexer_test.qiu) 同时验证 `lexSource`、`lexBytes` 和错误结果。

[语法重写测试](parser_rewrite_test.go) 编译并运行[秋浪语法差分工具](compiler/parser_dump.qiu)，解析仓库中全部 `.qiu` 源文件并检查 AST 节点可达性、子节点范围和源码位置；对一组语法错误逐项比较 Go 前端与秋浪解析器的错误位置、消息和诊断行，并覆盖词法错误传播、BOM、泛型调用与比较表达式消歧、集合字面量、数组、`shared`、控制流和运算符优先级。[秋浪语法测试](compiler/parser_test.qiu) 验证 AST 结构、声明与表达式节点、位置和错误结果。

[中间表示重写测试](ir_rewrite_test.go) 编译并运行[秋浪中间表示差分工具](compiler/ir_dump.qiu)，对全部示例、跨模块标准库、本地模块、原生与平台声明、泛型实例、集合、共享对象、字符串转义和不可达函数逐字节比较秋浪 `buildIR`/`dumpIR` 与 Go `emit-ir`，并比较两侧可达集合；同时覆盖十多次重复构建的确定性输出、输入错误的首个诊断位置和消息，以及无效 IR 校验拒绝。[秋浪中间表示测试](compiler/ir_test.qiu) 直接验证 IR 构造与文本、规范化字符串转义、清理与借用规则拒绝、可达性回调及其错误诊断、泛型实例和重复构建稳定性。

[机器码生成重写测试](native_rewrite_test.go) 编译并运行[秋浪机器码差分工具](compiler/native_dump.qiu)，对全部示例、跨模块标准库、本地模块、平台与文件声明、泛型实例、类、字符串/字节数组、集合、`shared`、算术与边界诊断、未使用原生声明裁剪以及 `darwin/arm64`、`linux/arm64`、`linux/amd64` 三个目标，逐字节比较秋浪镜像与 Go `nativeImage`/`amd64Image` 的字流/代码、只读字符串、符号地址、字符串修正和入口，并覆盖 20 次重复生成的确定性、错误诊断和未知原生声明拒绝；[秋浪机器码测试](compiler/native_test.qiu) 直接验证位运算辅助、AArch64/x86-64 编码、分支解析、字符串驻留与 Linux 系统调用桥生成。

[CLI 差分测试](cli_rewrite_test.go) 以 Go 原生后端构建并运行[秋浪 CLI 入口](compiler/cli_dump.qiu)，在独立工作目录中对照 Go `cli` 的参数/用法错误矩阵、输出路径拒绝策略、全部源码/检查/关联/非法 UTF-8 诊断摘录、`check`/`emit-ir` 输出、三个目标的 `emit-obj`/`emit-exe` 字节与权限、默认输出名、`build` 重复覆盖、`run` 的 UTF-8/空参数/`--` 转发和退出码（含任意非零状态与运行时错误）、`test` 的发现诊断、本地模块、通过/失败/崩溃/日志缩进/退出状态和汇总，以及仓库示例的 `check`/`emit-ir`；[秋浪 CLI 单元测试](compiler/cli_test.qiu) 覆盖参数计划、缓存子命令校验、路径与引号、测试名规则、分发 `main` 文本和诊断行宽/制表符/CRLF 计算；[宿主接口测试](native_host_test.go) 在原生与 C 后端执行可执行路径、环境、宿主目标、进程号、文件类型/同文件、目录权限重命名删除、子进程参数/重定向/退出码，并逐字节比较三个原生目标的宿主助手镜像。

[自举测试](bootstrap_test.go) 先用 Go 编译器生成第一代秋浪编译器，再由第一代生成第二代、第二代生成第三代，在固定输入路径、工作目录、环境、构建选项和显式目标选项下逐字节比较第二代与第三代可执行文件。

[链接重写测试](link_rewrite_test.go) 编译并运行[秋浪链接差分工具](compiler/link_dump.qiu)，对全部示例、跨模块标准库、本地模块、复杂程序与超长字符串，在 `darwin/arm64`、`linux/arm64`、`linux/amd64` 的目标文件和可执行文件六种产物上逐字节比较秋浪与 Go `ObjectForTarget`/`ExecutableForTarget` 的 Mach-O/ELF 输出，并用 Go 标准库解析检查 Mach-O 对象、带 SHA-256 签名的 Mach-O 可执行文件、Linux 静态 ELF 可执行文件与 ELF 对象；覆盖 5 次重复生成的确定性、错误目标、源码诊断和缺失模块，并在 macOS arm64 运行秋浪直接生成的可执行文件以及用系统链接器链接秋浪生成的 Mach-O 对象；[秋浪链接测试](compiler/link_test.qiu) 验证 SHA-256 向量与切片、ADRP/页偏移修补、函数符号命名、ELF/Mach-O 头部与布局、负值重定位加数和畸形镜像错误。

[类型与借用重写测试](checker_rewrite_test.go) 编译并运行[秋浪检查差分工具](compiler/checker_dump.qiu)，逐项对照 Go 前端错误位置、消息、关联位置和诊断行，覆盖类型模式、入口、返回路径、循环类型、整数与字符串校验、泛型推断/冲突/实例体、`mut`/只读/`shared`、调用借用冲突与嵌套实参、集合与 `String()` 方法、数组调整大小、集合字面量与下标；对有效源码及示例、全部标准库导入、本地模块、`compiler/lexer_dump.qiu`、`compiler/parser_dump.qiu` 和自检的 `compiler/checker_dump.qiu` 比较已检查函数顺序、具体类型定义顺序、受管类型和原生声明，并覆盖本地模块缺失、循环、私有符号、重复定义、入口归属和模块内错误；[秋浪检查测试](compiler/checker_test.qiu) 验证类型/目标/根/标志标注、泛型实例、借用关联位置、集合回退检查和模块私有性。

[原生调用 IR 测试](ir_native_test.go) 覆盖 `now()` 与文件读写、追加和多字节分块传输，原生函数与普通函数的嵌套调用，`mut Result<String>` 与 `mut byte[]` 参数，临时返回值清理，文件错误、提前返回和逐分配点失败注入。测试还检查生成 C 的原生调用行号参数、全部示例的 `emit-ir` 输出不含 `legacy`，并对比包含原生调用的新旧路径输出、退出码和内存计数；`now()` 只检查确定性布尔结果，不比较时间戳值。

[可达性测试](ir_reachability_test.go) 直接构造小型 IR 验证无调用、重复边、自环、互递归、汇合、不可达环、原生回调与缺失依赖错误；并通过 `translate(..., outputC)` 精确检查可达与不可达函数的原型、定义和调用符号。测试覆盖未调用函数、前向与多级调用、直接递归和互递归、泛型实例与动态追加的嵌套实例、未使用的 List/Map 运行时实例、未使用的标准库导入、未使用的原生模块、仅使用 `now()`、文件回调传递依赖、文件读写追加及关闭失败、不可达函数中的类型/借用/shared/泛型错误、`emit-ir` 完整性、25 次相同输入逐字节确定性、新旧路径差分、共享对象与故障注入清理以及空 `main`。

本机在相同环境下对基线 `d9af1b1` 与可达性裁剪后版本做了规模对照。`imports` 输入导入 `std.strings`、`std.json`、`std.time`、`std.math`、`std.files` 和 `std.errors`，`main` 只输出 `42`。函数体数按 IR 函数名对应的 C 定义统计。

| 输入 | IR 函数数 | 基线函数体 | 当前函数体 | 基线 C 字节 | 当前 C 字节 | C 降幅 | 基线 Release | 当前 Release |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| hello | 1 | 1 | 1 | 9,108 | 9,108 | 0% | 33,528 | 33,528 |
| stdlib | 76 | 76 | 57 | 151,821 | 124,029 | 18.3% | 85,464 | 85,464 |
| collections | 9 | 9 | 9 | 32,540 | 32,540 | 0% | 34,664 | 34,664 |
| points | 2 | 2 | 2 | 10,184 | 10,184 | 0% | 33,560 | 33,560 |
| imports | 72 | 72 | 1 | 136,776 | 20,338 | 85.1% | 33,432 | 33,432 |

`bench.py` 在同一 Apple M4 / macOS 环境记录（每项取 10 次中位数，受负载影响）：基线 `check` 2.54 ms、默认构建 45.03 ms、发布构建 46.59 ms；当前 `check` 2.42 ms、默认构建 45.46 ms、发布构建 45.71 ms。这些小程序体量很小，可达性裁剪主要改善未使用导入的 C 生成规模，不保证 Release 二进制缩小。

[模块测试](modules_test.go) 通过正式编译路径读取结构化模块信息，覆盖空入口、标准库隐式依赖、显式导入与不同顺序、集合运行时去重和来源、模板与具体实例归属、路径碰撞与来源分离、私有名称冲突、原生模块选择、仅不可达依赖仍加载、连续编译隔离、20 次确定性以及并发编译；还逐项对照基线的重复导入、未知库、重名和非法原生声明诊断。

[内存专项测试](memory_test.go) 在生成的 C 中启用分配计数，并可通过上面的 QIU_SANITIZE 命令开启 AddressSanitizer 和 UndefinedBehaviorSanitizer。压力用例循环 10,000 次，断言累计分配 35,000 次、增加共享引用 5,000 次、同时存活分配峰值 4 个、最终为 0。故障注入用例让第三次堆分配失败，验证数组和共享对象失败时均能清理先前资源。计数仅覆盖秋浪运行时的堆分配，测试通过并不构成内存安全证明。

[集合专项测试](collection_test.go) 覆盖嵌套写时复制、提前返回、短路、非法访问及 UTF-8 边界。本机开启上述检测后得到以下结果。

| 场景 | 结果 |
| --- | --- |
| 混合用例逐次模拟分配失败 | 20 个分配点逐一验证，退出时存活分配均为 0 |
| List 和 Map 扩容至 10,000 项，删除并重新写入部分 Map 键 | 快照保持原值，退出时存活分配为 0 |
| 嵌套类、集合快照及删除后提前返回 | 逐一模拟 18 个分配点失败，退出时存活分配均为 0 |
| List 随机操作和快照 | 10,000 次操作与 Go 切片逐步比对通过 |
| Map 哈希冲突 | 验证跨表尾探测、删除后更新、写时复制和原容量重建 |
| Map 随机操作 | 20,000 次操作与 Go map 逐步比对通过 |
| 50,000 轮覆盖写入 | 累计分配 210,002 次，同时存活峰值 10 个，退出时为 0 |

[标准库专项测试](stdlib_test.go) 将 JSON 校验、UTC 日期和 UTF-8 边界样例与 Go 标准库比对。开启检测后，20,000 轮混合操作累计分配 159,000 次，同时存活峰值 5 个。文件测试循环 2,000 轮读取有效和无效文件，另一个跨模块用例逐一模拟 25 个分配点失败。所有用例退出时的受管分配和运行时打开的文件句柄计数均为 0。

### 缓存与增量构建基准

[缓存基准](bench_cache.py) 使用独立进程对照无缓存、冷缓存、完整命中和单函数修改。它会自动构建临时编译器，并核对实际命中计数、IR、C 和程序输出。请在仓库根目录运行，使用 macOS 或 Linux 和 Python 3.9 以上版本。完整命令、峰值内存口径、产物大小和逐次数据见[基准报告](benchmarks/README.md)。

### 既有单程序基准

Go 基准只测进程内前端和 C 生成。`bench.py` 测完整命令，每项预热 1 次后取 10 次中位数。以下为引入直接 Mach-O 可执行文件前的 C 过渡路径历史记录（Apple M4、macOS、Apple Clang 21，使用 points.qiu）：

| 项目 | 结果 |
| --- | ---: |
| check | 2.72 ms |
| 默认构建，含链接 | 59.41 ms |
| 发布构建，含链接 | 54.25 ms |
| 发布文件 | 33,560 字节 |

该程序很小，优化器可能在编译期完成大部分计算。上述数据受进程启动、缓存和系统负载影响，不能推断大型工程的编译速度或与 Go 的性能差距。
