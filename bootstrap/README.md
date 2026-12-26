# 秋浪引导编译器

这里保存独立工具链的可信引导二进制。它们由最后一版 Go 编译器从 `compiler/cli_dump.qiu` 生成，之后秋浪编译器可以用自身和项目源码重建第二、三代，并在没有 Go、C 编译器或 C 开发包的机器上完成构建和测试。

## 文件与校验值

| 目标 | 文件 | SHA-256 | 大小 |
| --- | --- | --- | ---: |
| `darwin/arm64` | [ql-darwin-arm64](ql-darwin-arm64) | `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88` | 1,750,384 |
| `linux/arm64` | [ql-linux-arm64](ql-linux-arm64) | `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb` | 1,730,680 |
| `linux/amd64` | [ql-linux-amd64](ql-linux-amd64) | `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f` | 5,934,888 |

[`SHA256SUMS`](SHA256SUMS) 是标准 `sha256sum` 格式清单，可用秋浪工具或系统校验命令独立核对。

## 来源与信任

- 引导编译器由 `compiler/cli_dump.qiu` 编译，输入为秋浪词法、语法、类型/借用检查、IR、机器码、链接和 CLI 的发布时源码；编译器源码不依赖旧 Go 工具链。
- 首次生成使用最后一版 Go 编译器，其源码和全部差分测试已归档到 [`legacy/go`](../legacy/go/README.md)，对应提交 `63f60f4`、Go `1.27.1`（`darwin/arm64`）。复现引导产物的命令为：

  ```sh
  git worktree add /tmp/qiulang-go 63f60f4
  (cd /tmp/qiulang-go && go build -o /tmp/ql-go .)
  /tmp/ql-go emit-exe compiler/cli_dump.qiu --target darwin/arm64 -o bootstrap/ql-darwin-arm64
  /tmp/ql-go emit-exe compiler/cli_dump.qiu --target linux/arm64 -o bootstrap/ql-linux-arm64
  /tmp/ql-go emit-exe compiler/cli_dump.qiu --target linux/amd64 -o bootstrap/ql-linux-amd64
  ```

- 校验值只能防止传输和存储损坏，不能替代首次信任。请把 `SHA256SUMS` 中的值与独立发布记录核对后再执行首次引导。
- 可信引导二进制只用于启动链条。用上一版秋浪编译器生成下一代、下一代再生成第三代，两次都固定为相对输入 `compiler/cli_dump.qiu`、仓库根工作目录和显式 `--target <host>`；工具会逐字节比较第二代与第三代，并要求结果与 `SHA256SUMS` 中对应引导产物的校验值一致。本版在 macOS arm64、Linux arm64 和 Linux amd64 均验证第二代、第三代和引导产物逐字节一致。

## 重建与完整测试

在没有 Go 和 C 工具链的机器上，只需上一版秋浪编译器和仓库源码。以下命令均从仓库根目录执行；先准备一个可执行的引导编译器。

```sh
cp bootstrap/ql-darwin-arm64 ./ql          # 按宿主选择 darwin/arm64 二进制
./ql build compiler/bootstrap_tool.qiu -o ql-bootstrap
./ql-bootstrap verify                       # 核对 bootstrap/SHA256SUMS
./ql-bootstrap selfcheck --out ./ql-stage2  # 开发源码两代比较 + 完整测试
./ql-bootstrap test --compiler ./ql-stage2  # 单独复验候选编译器

# 仅在源码与发布清单对应时运行
./ql-bootstrap rebuild                      # 第二代生成第三代、逐字节比较并核对清单
./ql-bootstrap all                          # verify + rebuild + 用第二代跑完整测试
```

`all` 会先用引导编译器构建过渡工具，由它写出第二代，再由第二代写出第三代，确认两份字节相同且校验值与清单一致，然后用第二代执行完整测试。测试包括：

- 13 个秋浪测试文件、69 个测试函数：词法器、语法器、检查器、IR、机器码、链接、CLI、加载器、语言运行时、标准库和文件/宿主接口；
- 13 个示例的构建和运行输出，包括跨模块、参数转发和任意字节文件复制；
- 标准库全量导入检查、编译诊断、输出路径保护和失败测试运行器检查；
- 发布工具回归检查：在独立临时目录中验证 `SHA256SUMS` 缺项、产物缺失、重复项、格式错误、校验值不一致、`manifest` 写入失败及非法输出路径，核对退出状态、诊断、原有输出保留、成功重写和临时文件清理；
- `darwin/arm64`、`linux/arm64`、`linux/amd64` 三个目标的对象/可执行文件确定性、文件头检查和宿主产物执行。

使用 `--out` 可保留第二代编译器。只有两代产物和清单校验值一致后，工具才会原子替换输出。输出路径不能指向正在使用的引导编译器。

```sh
./ql-bootstrap rebuild --out /tmp/ql-stage2
/tmp/ql-stage2 build compiler/cli_dump.qiu -o /tmp/ql-stage3
cmp /tmp/ql-stage2 /tmp/ql-stage3
```

重建前请清除 `QIU_MEMORY_TEST`、`QIU_TEST_LIMIT` 和 `QIU_IO_FAULT`；工具检测到这些变量会拒绝执行，以免改变编译器运行时行为。秋浪编译器的输出不依赖时钟、`TZ` 或 `SOURCE_DATE_EPOCH`。

## 新旧编译器衔接

当前引导二进制还不识别 `@files_withLog`。构建工具会先用指定的编译器构建 [seed.qiu](../compiler/seed.qiu)。它只支持带显式目标的 `emit-exe`，不调用测试运行器，旧编译器可以通过可达性裁剪省去新回调。过渡工具生成完整第二代，再由第二代生成完整第三代，两份完整产物仍须逐字节一致。过渡工具在临时目录中自动清理。引导工具只依赖输出辅助模块 [cli_output.qiu](../compiler/cli_output.qiu)、SHA-256 和标准库，不导入 `local.cli`；发布编译器构建工具时不再重复检查编译器前端和后端。

日常开发运行 `selfcheck --out ./ql-stage2`，使用 `./ql-stage2` 验证新功能。直接用旧引导文件编译当前 `cli_dump.qiu` 会因缺少日志回调支持而失败。`rebuild` 和 `all` 只用于对应清单的发布源码。历史 Go 复现命令也需要使用对应的发布源码。

## 日常开发自检

修改编译器源码后，用同一份引导编译器做两代构建、逐字节比较并运行完整测试套件：

```sh
./ql-bootstrap selfcheck [--compiler 上一版编译器] [--out 输出路径]
```

`selfcheck` 通过过渡工具编译当前源码得到第二代，再用第二代编译当前源码得到第三代；两份产物逐字节一致时输出新摘要，然后用第二代执行完整测试套件。它不读取 `bootstrap/SHA256SUMS`，因此源码改动导致产物摘要变化时仍能通过，适合提交前确认当前改动可以稳定自举且测试通过。默认只在临时目录写入产物；`--out` 可选保留第二代，且只有两代比较和完整测试都通过后才原子替换输出。自检不会修改 `bootstrap/` 下的发布产物；`verify`、`rebuild` 和 `all` 仍用于发布复验并强制核对 `SHA256SUMS`。

### 仅用源码和外部编译器复验

在仓库根目录构建好 `ql-bootstrap` 后，以下命令可验证自检在没有 `bootstrap/` 目录的源码副本中也能运行。按宿主替换编译器文件名。测试套件中的子命令沿用套件选定的编译器。

```sh
(
  set -e
  root="$PWD"
  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  cp -R compiler std runtime tests examples "$work/"
  cd "$work"
  "$root/ql-bootstrap" selfcheck --compiler "$root/bootstrap/ql-darwin-arm64" --out ./ql-stage2
  ./ql-stage2 emit-exe compiler/cli_dump.qiu -o ./ql-stage3
  cmp ./ql-stage2 ./ql-stage3
)
```

预期看到 `PASS selfcheck`，且 `cmp` 退出码为 0。发布命令 `rebuild` 在这个副本中仍会报告缺少清单。指定 `--out` 时，工具会保留已逐字节比较的第二代内容，验收通过后直接写出，避免再次读取临时文件。

## Linux 容器复验

Linux 引导二进制可在没有 libc、Go 和 C 工具链的容器中运行。Docker 的 `/tmp` tmpfs 默认带 `noexec`，必须显式允许执行，否则第二代编译器写入 `/tmp` 后无法启动：

```sh
# 先在宿主上生成 Linux 引导工具，例如：
./bootstrap/ql-darwin-arm64 emit-exe compiler/bootstrap_tool.qiu --target linux/arm64 -o /tmp/qiu-bootstrap-arm64
./bootstrap/ql-darwin-arm64 emit-exe compiler/bootstrap_tool.qiu --target linux/amd64 -o /tmp/qiu-bootstrap-amd64

docker run --rm --platform linux/arm64 -w /work \
  -v "$PWD:/work" -v /tmp/qiu-bootstrap-arm64:/tool:ro \
  --tmpfs /tmp:rw,exec,nosuid,nodev,size=512m \
  qiu-scratch:test /tool all

docker run --rm --platform linux/amd64 -w /work \
  -v "$PWD:/work" -v /tmp/qiu-bootstrap-amd64:/tool:ro \
  --tmpfs /tmp:rw,exec,nosuid,nodev,size=512m \
  alpine:3.20 /tool all
```

镜像可以替换为任一能运行静态 ELF 的空容器（`qiu-scratch:test` 是本地空 scratch 镜像）；工具和被测程序本身不依赖镜像中的 Go、libc 或 C 工具链。`bootstrap/ql-*` 本身由宿主的秋浪编译器生成测试工具后运行，然后由工具调用对应目标的已发布引导编译器完成 `all`。

## 三平台复验记录

本版源码（`f677deb`，编译器源码与 `78f3152` 一致）使用同一组已发布引导二进制和 `SHA256SUMS` 在三类宿主上执行完整 `all`。每个宿主的 `all` 均依次核对清单、用已发布引导编译器生成第二代和第三代、逐字节比较、核对发布摘要，再运行完整测试套件；执行期间 `bootstrap/` 内容保持不变。

| 目标 | 复验宿主 | 引导版本（SHA-256） | 第二代 SHA-256 | 第三代 SHA-256 | 交叉生成结果（macOS arm64 宿主） | 宿主实际运行结果 |
| --- | --- | --- | --- | --- | --- | --- |
| `darwin/arm64` | macOS arm64 宿主直接运行 | `ql-darwin-arm64` `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88` | `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88` | `2c79f2bbcfd374ac9501de01deb2e9c2de26644c0c68420205ad2cd408ee9c88` | 交叉生成 `darwin/arm64` 编译器摘要与发布产物一致 | `selfcheck` 通过（约 2 分 38 秒）；`all` 通过，含完整套件、13 个示例和宿主 `hello` 运行 |
| `linux/arm64` | Linux arm64 `qiu-scratch:test` 容器（无 Go/C/libc） | `ql-linux-arm64` `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb` | `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb` | `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb` | macOS 交叉生成 `linux/arm64` 编译器摘要 `9f339e1f9320a4e76136c2ad0fae16b5e94fb014739e5b252f0249ed8e9b64eb`，与发布一致 | `all` 通过（约 2 分 40 秒）；容器内完整套件、13 个示例、三目标确定性检查和宿主静态 ELF 实际运行 |
| `linux/amd64` | Linux x86-64 `alpine:3.20` 容器（无 Go/C 工具链，QEMU 模拟） | `ql-linux-amd64` `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f` | `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f` | `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f` | macOS 交叉生成 `linux/amd64` 编译器摘要 `745ed8adb0644e9fc500f603a7ea105a9c99c84ae203377137d9576b0d41b57f`，与发布一致 | `all` 通过（约 10 分 54 秒）；容器内完整套件、13 个示例、三目标确定性检查和宿主静态 ELF 实际运行 |

交叉生成列的复现命令为 `./bootstrap/ql-darwin-arm64 emit-exe compiler/cli_dump.qiu --target <target> -o <临时路径>`；宿主实际运行列是在对应平台执行 `all`（macOS 直接运行，Linux 使用上面的容器命令）。本次 Linux 容器中的 `/tool` 由本版 `compiler/bootstrap_tool.qiu` 生成：`linux/arm64` 摘要 `960ce4a5f264d92cfbe52b64e4e0ceab020f0500df044685a327ce0ac28503c7`，`linux/amd64` 摘要 `725f7756385edd04869b013d0da0715782c44fd956fdfc8c859b8afc36699e4a`。

维护者在更新引导二进制后运行：

```sh
./ql-bootstrap manifest
./ql-bootstrap verify
```

`manifest` 也是秋浪实现，用于重新生成 `bootstrap/SHA256SUMS`，不再需要 Go 或 Python 生成脚本。
