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

- 引导编译器由 `compiler/cli_dump.qiu` 编译，输入为秋浪词法、语法、类型/借用检查、IR、机器码、链接和 CLI 的当前源码；编译器源码不依赖旧 Go 工具链。
- 首次生成使用最后一版 Go 编译器，其源码和全部差分测试已归档到 [`legacy/go`](../legacy/go/README.md)，对应提交 `63f60f4`、Go `1.27.1`（`darwin/arm64`）。复现引导产物的命令为：

  ```sh
  git worktree add /tmp/qiulang-go 63f60f4
  (cd /tmp/qiulang-go && go build -o /tmp/ql-go .)
  /tmp/ql-go emit-exe compiler/cli_dump.qiu --target darwin/arm64 -o bootstrap/ql-darwin-arm64
  /tmp/ql-go emit-exe compiler/cli_dump.qiu --target linux/arm64 -o bootstrap/ql-linux-arm64
  /tmp/ql-go emit-exe compiler/cli_dump.qiu --target linux/amd64 -o bootstrap/ql-linux-amd64
  ```

- 校验值只能防止传输和存储损坏，不能替代首次信任。请把 `SHA256SUMS` 中的值与独立发布记录核对后再执行首次引导。
- 可信引导二进制只用于启动链条。用上一版秋浪编译器生成下一代、下一代再生成第三代，两次都固定为相对输入 `compiler/cli_dump.qiu`、仓库根工作目录和显式 `--target <host>`；工具会逐字节比较第二代与第三代，并要求结果与 `SHA256SUMS` 中对应引导产物的校验值一致。本次在 macOS arm64 验证第二代、第三代和引导产物逐字节一致。

## 重建与完整测试

在没有 Go 和 C 工具链的机器上，只需上一版秋浪编译器和仓库源码。以下命令均从仓库根目录执行；先准备一个可执行的引导编译器。

```sh
cp bootstrap/ql-darwin-arm64 ./ql          # 按宿主选择 darwin/arm64 二进制
./ql build compiler/bootstrap_tool.qiu -o ql-bootstrap
./ql-bootstrap verify                       # 核对 bootstrap/SHA256SUMS
./ql-bootstrap selfcheck                    # 当前源码两代比较 + 用第二代跑完整测试
./ql-bootstrap rebuild                      # 第二代生成第三代、逐字节比较并核对清单
./ql-bootstrap test --compiler ./ql         # 完整测试套件
./ql-bootstrap all                          # verify + rebuild + 用第二代跑完整测试
```

`all` 会先用引导编译器写出第二代，再由第二代写出第三代，确认两份字节相同且校验值与清单一致，然后用第二代执行完整测试。测试包括：

- 11 个秋浪测试文件、62 个测试函数：词法器、语法器、检查器、IR、机器码、链接、CLI、语言运行时、标准库和文件/宿主接口；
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

## 日常开发自检

修改编译器源码后，用同一份引导编译器做两代构建、逐字节比较并运行完整测试套件：

```sh
./ql-bootstrap selfcheck [--compiler 上一版编译器] [--out 输出路径]
```

`selfcheck` 用上一版编译器（默认 `bootstrap/` 中当前宿主的引导二进制）编译当前源码得到第二代，再用第二代编译当前源码得到第三代；两份产物逐字节一致时输出新摘要，然后用第二代执行完整测试套件。它不读取 `bootstrap/SHA256SUMS`，因此源码改动导致产物摘要变化时仍能通过，适合提交前确认当前改动可以稳定自举且测试通过。默认只在临时目录写入产物；`--out` 可选保留第二代，且只有两代比较和完整测试都通过后才原子替换输出。自检不会修改 `bootstrap/` 下的发布产物；`verify`、`rebuild` 和 `all` 仍用于发布复验并强制核对 `SHA256SUMS`。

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

镜像可以替换为任一能运行静态 ELF 的空容器（`qiu-scratch:test` 是本地空 scratch 镜像）；工具和被测程序本身不依赖镜像中的 Go、libc 或 C 工具链。`bootstrap/ql-*` 本身由宿主的秋浪编译器生成测试工具后运行；提交 `ea8c797` 中 Linux arm64 的 `rebuild` 与 `test` 已在空 `qiu-scratch:test` 容器中通过，Linux amd64 的 `rebuild` 与 `test` 已在 `alpine:3.20` 容器中通过，本次更新在这两个容器中复验了 Unicode 测试发现，完整 `all` 在 macOS arm64 宿主运行。

维护者在更新引导二进制后运行：

```sh
./ql-bootstrap manifest
./ql-bootstrap verify
```

`manifest` 也是秋浪实现，用于重新生成 `bootstrap/SHA256SUMS`，不再需要 Go 或 Python 生成脚本。
