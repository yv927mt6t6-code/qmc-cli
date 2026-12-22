# 量子密信命令行工具 · Go 版

定时任务唤醒后，程序调考勤接口完成签到，再推一条 Telegram 通知。
整条链路都是 HTTP 调用，不涉及 App 界面操作。

macOS、Linux、Windows 都能跑。定时任务按平台换后端：macOS 用 launchd，
Linux 用 systemd timer（没有 systemd 就退回 crontab），Windows 用「任务计划程序」，
其它 POSIX 用 crontab。

- 使用说明：[`docs/使用说明.md`](docs/使用说明.md)
- 协议细节：[`docs/量子密信接口文档.md`](docs/量子密信接口文档.md)

代码全是 Go，编译产物是单个二进制 `qmc`，拷到别的机器上配好 `.env` 就能跑。

## 下载与安装

### 方式一：Homebrew（推荐）

macOS 和 Linux 上最省事的一种。Homebrew 自己管理下载与校验，
装完不会有 macOS 的「已阻止，无法验证开发者」弹窗：

```bash
brew tap yv927mt6t6-code/qmc https://github.com/yv927mt6t6-code/qmc-cli.git
brew trust yv927mt6t6-code/qmc     # Homebrew 7 起，第三方 tap 要先信任
brew install qmc

qmc version        # 打印版本和 commit
```

> `brew trust` 是 Homebrew 7 新增的要求：非官方的 tap 必须先信任才能装，
> 所有第三方 tap 都是这样，不是本项目特有的。

升级到新版本：

```bash
brew update && brew upgrade qmc
```

> 这个 tap 是把本仓库克隆到本地用的，Homebrew 不会在 `brew info` / `brew upgrade`
> 之前自动拉取它。所以新版本发布后，Formula 其实已经更新了，但本地克隆还是旧的，
> `brew info qmc` 会显示旧版本 —— 先跑一次 `brew update` 就能看到新版本。

`qmc` 需要一个 `.env` 配置文件，Homebrew 不管这个。程序固定在
`~/.config/qmc/.env` 找它（Windows 是 `C:\Users\<用户>\.config\qmc\.env`），
放好就能用：

```bash
# 建配置目录，把 .env 放进去
mkdir -p ~/.config/qmc
curl -sLO https://raw.githubusercontent.com/yv927mt6t6-code/qmc-cli/main/.env.example
mv .env.example ~/.config/qmc/.env
chmod 600 ~/.config/qmc/.env
$EDITOR ~/.config/qmc/.env   # 至少填 QMC_PHONE / QMC_PASSWORD / QMC_PLACE_NAME

# 登录一次，拿到考勤 token
qmc login

# 装定时任务（跑的就是 Homebrew 装的那份二进制）
qmc schedule install
```

`brew info qmc` 里也有同样的提示。

### 方式二：下载 Release

不用编译。到 [Releases](https://github.com/yv927mt6t6-code/qmc-cli/releases)
下载对应平台的二进制，单个静态文件，目标机器上不需要装 Go。
下面的下载链接都指向 `releases/latest/download/`，永远是最新版本。

| 平台 | 架构 | 文件名 |
| --- | --- | --- |
| macOS | Apple Silicon (M 系列) | `qmc-darwin-arm64.tar.gz` |
| macOS | Intel | `qmc-darwin-amd64.tar.gz` |
| Linux | x86_64 | `qmc-linux-amd64.tar.gz` |
| Linux | ARM64 | `qmc-linux-arm64.tar.gz` |
| Windows | x86_64 | `qmc-windows-amd64.exe.tar.gz` |
| Windows | ARM64 | `qmc-windows-arm64.exe.tar.gz` |

每个平台一个 `.tar.gz` 包，里面就是那个单文件二进制。
用打包的形式有两个好处：解出来的文件带可执行位（浏览器直接下的裸文件没有），
而且 `tar` 解包不会给解出来的文件**新打上**「浏览器下载」的来源标记。
不过 macOS 的 quarantine 标记在**下载那一步**就已经打上了，解包不会自动去掉，
第一次运行仍可能被 Gatekeeper 拦一下（见下面的小节）。

架构拿不准的话，macOS/Linux 跑 `uname -m`：输出 `arm64` 或 `aarch64` 就下 arm64，
输出 `x86_64` 就下 amd64。Windows 在「系统信息」里看「系统类型」。

### 步骤

**1. 下载并校验**

```bash
# macOS / Linux（把文件名换成你要的那个）
curl -LO https://github.com/yv927mt6t6-code/qmc-cli/releases/latest/download/qmc-linux-amd64.tar.gz
curl -LO https://github.com/yv927mt6t6-code/qmc-cli/releases/latest/download/SHA256SUMS
```

`SHA256SUMS` 里列了六个平台的校验和，只挑你下的那行来验：

```bash
# Linux
grep 'qmc-linux-amd64.tar.gz$' SHA256SUMS | sha256sum -c

# macOS（系统自带的 shasum，不依赖额外的 coreutils）
grep 'qmc-darwin-arm64.tar.gz$' SHA256SUMS | shasum -a 256 -c
```

输出 `qmc-linux-amd64.tar.gz: OK` 就是对的，`FAILED` 说明文件没下全或被改过。
Windows 用 `certutil -hashfile qmc-windows-amd64.exe.tar.gz SHA256`，
再跟 `SHA256SUMS` 里对应那行比对。

#### macOS 的「已阻止，无法验证开发者」提示

从浏览器下载的文件会被 macOS 打上 `com.apple.quarantine` 标记，
Gatekeeper 看到「未签名的可执行文件」就会弹窗拦一下，
提示「无法验证开发者」，程序会卡在弹窗上不动。

这个标记是在**下载那一步**打上的，`tar` 解包不会自动去掉它，
所以按上面的步骤走，第一次运行还是可能弹窗。三个办法：

```bash
# 办法一（推荐）：去掉 quarantine 标记，一劳永逸
xattr -d com.apple.quarantine ~/.local/qmc/qmc

# 办法二：整个目录一起去掉
xattr -dr com.apple.quarantine ~/.local/qmc

# 办法三：在 Finder 里右键这个文件 → 打开 → 弹窗里再点一次「打开」（只对这一个文件生效）
```

> 用 `curl` 下载不受影响：`curl` 不打 quarantine 标记，下载下来的二进制直接能跑。
> 用 Homebrew 装（见「方式一」）也不会有这个问题。
>
> 想要「下载即用、不弹窗」只有一条路：Apple Developer Program（付费，$99/年）
> 签发 Developer ID 证书并做公证。本工具是命令行程序，不做公证也完全能用，
> 上面的 `xattr` 一条命令就够。

```bash
**2. 放好二进制**

二进制放哪都行：定时任务执行的就是这一份。`.env` 的位置是固定的
`~/.config/qmc/.env`（Windows 是 `C:\Users\<用户>\.config\qmc\.env`）。

```bash
# macOS / Linux：解包到一个固定目录
mkdir -p ~/.local/qmc
tar -xzf qmc-linux-amd64.tar.gz -C ~/.local/qmc

# 链到 PATH，敲 qmc 就能用
mkdir -p ~/.local/bin
ln -sfn ~/.local/qmc/qmc ~/.local/bin/qmc

qmc version        # 打印版本和 commit，确认跑的是哪个
```

`qmc version` 会输出 `qmc v1.2.0` 和编译进去的 commit 号，跟 Release 对得上就说明装对了。

> 用 Homebrew 装的话，二进制已经在 PATH 里，这一步不用改：
> 定时任务执行的就是 `/opt/homebrew/bin/qmc` 那份。
>
> `.env` 放在 `~/.config/qmc` 里（见下面第 3 步）。

Windows 上不用装，直接把 `qmc-windows-amd64.exe` 放进一个固定目录（比如 `C:\Tools\qmc`），
再把那个目录加进系统 PATH：

```powershell
# 解包（Windows 10 1803 以后自带 tar，更老的话用 7-Zip）
tar -xzf qmc-windows-amd64.exe.tar.gz

# 拷到固定目录
New-Item -ItemType Directory -Force C:\Tools\qmc | Out-Null
Copy-Item qmc.exe C:\Tools\qmc\qmc.exe

# 加进当前用户的 PATH
$old = [Environment]::GetEnvironmentVariable("Path", "User")
[Environment]::SetEnvironmentVariable("Path", "$old;C:\Tools\qmc", "User")
```

改完 PATH 要新开一个终端窗口才生效。

**3. 配置 `.env`**

`.env` 的位置是固定的：`~/.config/qmc/.env`
（Windows 是 `C:\Users\<用户>\.config\qmc\.env`）。
不管在哪个目录敲 `qmc`，读的都是这一份：

```bash
mkdir -p ~/.config/qmc
curl -sLO https://raw.githubusercontent.com/yv927mt6t6-code/qmc-cli/main/.env.example
mv .env.example ~/.config/qmc/.env
chmod 600 ~/.config/qmc/.env
$EDITOR ~/.config/qmc/.env
```

> Windows 上是 `C:\Users\<你的用户名>\.config\qmc\.env`。

最少要填三项：`QMC_PHONE`（登录手机号）、`QMC_PASSWORD`（账号密码）、
`QMC_PLACE_NAME`（考勤点名称）。通知和节假日判断可以不填，
但填了 `TIANAPI_KEY` 才会跳过周末和法定节假日，`TELEGRAM_BOT_TOKEN` 填了才有通知。

也可以用程序自己改，别手改：

```bash
qmc configs --set QMC_PHONE=13800000000
qmc configs --set QMC_PLACE_NAME=星海广场
```

**4. 登录一次**

```bash
qmc login --user <你的手机号>
```

会提示输入密码（不回显）。成功后考勤 token 自动写进 `.env`，
之后定时任务自己就能续期，不用再手动登录。密码里有特殊字符时用
`printf '%s' '<密码>' | qmc login --user <账号> --pass-stdin`。

`.env` 里已经填好 `QMC_PHONE` 和 `QMC_PASSWORD` 时，直接 `qmc login` 就行，
不用带参数 —— 账号先从 `.env` 取，取不到才提示输入：

```bash
qmc login
```

**5. 自检**

```bash
qmc doctor       # 凭据能不能用、接口通不通
qmc list         # 列出可签到的考勤点，确认 QMC_PLACE_NAME 写对了
qmc status       # 今天的签到记录
```

**6. 装定时任务**

```bash
qmc schedule install
qmc schedule status
```

后端按平台自动选：macOS 用 launchd，Linux 用 systemd 用户级 timer
（机器上没有 systemd 就退回 crontab），Windows 用「任务计划程序」，
其它 POSIX 用 crontab。`qmc schedule print` 看生成的配置内容。

触发时刻有**两个**：上班一个、下班一个。默认按窗口推算（08:15 / 19:20），
想改就用 `--at`，逗号分隔，一次把两个都写上：

```bash
qmc schedule install --at 08:15,19:20   # 两个都改
qmc schedule install --at 08:30,19:20   # 只改上班也行，另一个照抄
qmc schedule install --at ,18:45        # 只改下班：上班那格留空
```

时刻会写进 `.env` 的 `QMC_SCHEDULE_AT`，下次不带参数的 `qmc schedule install`
仍然用这两个时刻，不会退回默认值。`qmc schedule status` / `print` 会显示当前时刻。

> 触发时刻是「唤醒时刻」，不是签到时刻：唤醒后程序在窗口内随机挑一个时刻再提交。
> 上班触发时刻要比 `MORNING_WINDOW_START` 早一点，提前量不能超过
> `WINDOW_LEAD_SECONDS`（默认 600 秒）。

装完等窗口到了就会启动签到，推一条通知。日志在 `~/.com.qmc.auto-sign/`，
`qmc schedule status` 能看到任务状态。

> Linux 上用 systemd timer 时，`systemctl --user` 需要一个用户会话总线。
> 服务器或容器里没登录过，先 `loginctl enable-linger <用户名>`。

### 想自己编译

见 [构建](#构建) 一节。

## 签到时间窗口

定时任务唤醒后，程序在随机窗口内摇一个时刻再签到，避免每天落在同一个分钟。


| 场次  | 触发时刻（定时任务） | 随机窗口          | 上限（`.env` 可改）                                 |
| --- | ---------- | ------------- | --------------------------------------------- |
| 上班卡 | 08:15      | 08:18 – 08:25 | `MORNING_WINDOW_START` / `MORNING_WINDOW_END` |
| 下班卡 | 19:20      | 19:20 – 20:30 | `EVENING_WINDOW_START` / `EVENING_WINDOW_END` |


上班卡另有 08:30 截止时间（`MORNING_DEADLINE`）。过了这个点就放弃，并推一条提示，
用来挡掉睡过头之后的补跑。

窗口内每秒概率相同，每次运行重摇一次。`RANDOM_START_ENABLED=0` 关闭随机等待。

> 定时任务的触发时刻可以比窗口起点早（上班就是 08:15 触发、08:18 才开始摇），
> 程序会等到窗口里再摇。这个提前量不能超过 `WINDOW_LEAD_SECONDS`（默认 600 秒），
> 超过就认为不是这一轮，直接立即执行，手动运行时不会挂住半个钟头。

## 签到坐标随机化

`clock/query` 返回考勤组下的全部考勤点（`userInfo.groupPlaceList[]`）。
程序按名称选出目标点（`.env` 的 `QMC_PLACE_NAME`，先精确后模糊匹配 `placeName`），
拿它的 `lng`/`lat` 作圆心、`placeRange`（单位：米）作半径，在圆内取一个随机经纬度提交。


| 项       | 值                                             |
| ------- | --------------------------------------------- |
| 圆心      | 目标考勤点的 `lng` / `lat`                          |
| 半径      | 目标考勤点的 `placeRange`，单位米                       |
| 偏移比例    | 圆环 `[0.15·R, 0.75·R]`，按**面积**均匀采样             |
| 角度      | 方位角 0–360°（0 = 正北）                            |
| 距离/落点计算 | WGS84 椭球测地线精确解（`github.com/tidwall/geodesic`） |
| 关闭开关    | `QMC_LOCATION_JITTER=0`（直接用考勤点中心）             |
| 指定考勤点   | `QMC_PLACE_NAME`，留空 = 考勤组下只有一个点时直接用它          |


取出的点先过两道校验再提交：本地半径校验（测地线距离 ≤ `placeRange`），
服务端圈内核对（调 `getMatchNode` 用候选坐标反查地址，地址要仍指向目标考勤点）。
任一不通过就重摇，最多 5 次；全失败退回考勤点中心。

半径是硬边界：实测 100m 放行、105m 被判「外勤打卡未被允许」，
所以偏移上限默认留到 0.75，不贴边。同一用户 5 秒内不能连续提交两次。

## 构建

仓库带 Makefile，跨平台产物落在 `dist/`：

```bash
mise use -g go             # 装 Go
make build                 # 编译本机平台到 ./qmc
make build-all             # 交叉编译全部平台到 dist/
make build-linux-amd64     # 只编某一个平台
make link                  # 装到运行目录，并把 qmc 链到 ~/.local/bin
make lint                  # gofmt 检查 + go vet + go test
make test-linux            # 在 Linux 容器里跑一遍定时任务测试（验证 Linux 专属代码）
make version               # 看编译进去的版本信息
make size-check            # 检查产物体积有没有超过预算
make size-check-dist       # 检查 dist/ 里各平台产物的体积（CI 用）
make build-slim            # 可选：garble 混淆编译，小 5%，代价是堆栈不可读
make fuzz                  # 差分 fuzz：随机输入与旧实现（godotenv / 正则）逐条比对
```

产物命名 `dist/qmc-<os>-<arch>`（Windows 带 `.exe`），`make checksums` 生成
`dist/SHA256SUMS`。版本号默认取 `git describe`，需要固定版本时用
`make build VERSION=1.0.0` 覆盖。

## CI（GitHub Actions）

`.github/workflows/build.yml` 在推 `main`、提 PR、打 `v*` 标签时跑：

| 阶段 | 做什么 |
| --- | --- |
| `check` | `gofmt` 检查、`go vet`、`go test`、竞态检测 |
| `build` | 交叉编译六个平台，逐个查体积，linux/amd64 额外跑一次 `qmc version` 冒烟 |
| `package` | 汇总六个产物，生成 `SHA256SUMS`，打成 `qmc-binaries` artifact |
| `release` | 只在打 `v*` 标签时跑，把六个二进制和 `SHA256SUMS` 挂到 GitHub Release，发完自动触发 `homebrew.yml` 更新 Formula |

打完标签不用管 Homebrew：Release 发出来后 CI 会自动更新 `Formula/qmc.rb`
里的版本号和六个平台的 sha256，`brew update && brew upgrade qmc` 就能拿到新版。

六个平台是 darwin / linux / windows × amd64 / arm64，产物是静态单文件，
不依赖目标机器上装 Go。哪个平台编译失败，只有那一个矩阵项挂掉。

```bash
# 本地复现 CI 的六个产物
make build-all && make size-check-dist

# 打标签发 Release
git tag v1.2.0 && git push origin v1.2.0
```

Release 页面下载对应平台的 `.tar.gz` 包即可，不用自己编译。
Homebrew 的 Formula 由 `homebrew.yml` 在 Release 发布后自动更新，不需要手动触发。

## 依赖


| 模块                            | 版本      | 用途                           |
| ----------------------------- | ------- | ---------------------------- |
| `github.com/emmansun/gmsm`    | v0.45.6 | 国密 SM3 / SM4                 |
| `github.com/tidwall/geodesic` | v1.52.4 | 大地线测地计算（考勤点半径换算）             |
| `howett.net/plist`            | v1.0.1  | 生成 launchd 配置                |
| `github.com/joho/godotenv`    | v1.5.1  | 仅测试用：当 `.env` 解析器的差分基准，不进二进制 |


生产路径只依赖前三个模块。`.env` 解析和文本扫描是自带的实现，
二进制里不带正则引擎（`regexp/syntax` 约 250 KB）。

上表版本都是各自主线上已发布的**最新正式版**（2026-12-22 核对）。
`godotenv` 上游最新的 `v1.6.0-pre.*` 是预发布版，按「只用正式版」的
约定不引入。要看有没有更新的正式版，跑：

```sh
go list -m -u all        # 方括号里是各模块可用的新版本
```

升完记得 `go mod tidy`，`go.mod` / `go.sum` 必须保持 tidy 后的干净状态。

## 产物体积

`qmc` 是 6.5 MiB 左右的单文件二进制（darwin/arm64）。体积构成：


| 组成                                                  | 大小        | 说明                                        |
| --------------------------------------------------- | --------- | ----------------------------------------- |
| Go 运行时                                              | \~2.6 MiB | 其中大部分是栈回溯表（`runtime.pclntab`），随链接进来的函数数增长 |
| 类型 / 函数 / 字符串元数据                                    | \~1.2 MiB | 链接进来的每个类型都要带元数据，跑不掉                       |
| `crypto/tls` + `crypto/x509` + `net/http` + `http2` | \~0.9 MiB | 要走 HTTPS，这部分省不掉                           |
| `encoding/json`                                     | \~75 KiB  | 考勤接口的报文格式                                 |
| `x/text`、`x/net`                                    | \~0.2 MiB | `net/http` 自带的 IDNA / Unicode 规范化         |
| 本项目代码                                               | \~129 KiB | 业务逻辑占 1.9%                                |


`make size-check` 在超过体积上限时失败，避免二进制以后再膨胀。上限分架构：
arm64 是 `MAX_SIZE`（默认 7.0 MB），amd64 多带一套汇编实现，用
`MAX_SIZE_AMD64`（默认 7.9 MB）。`-s -w` 已经砍掉 3.1 MB 的 DWARF
调试信息与符号表（不砍是 9.6 MiB）。

Go 1.25 之后 `encoding/json` 的默认实现换成了 `json/v2`，光这一项多 400 多 KB。
Makefile 用 `GOEXPERIMENT=nojsonv2` 关掉它（换回行为一致的 v1 实现），
产物从 6.91 MiB 降到 6.50 MiB。这个实验将来要是被删，Makefile 会退回默认编译。

## 目录结构

Go 标准布局：`cmd/qmc` 是可执行入口，业务代码放在 `internal/` 下，
按职责分包，依赖单向向下（`api` / `geo` / `clock` 是叶子包）。

```
cmd/qmc/            CLI 入口：参数解析与子命令分发
internal/
  cli/              子命令实现：doctor / status / login / checkin / list / configs / notify-test
  flow/             签到主流程：场次判定、提交重试、auto 编排
  api/              考勤接口层：协议常量、AES/RSA/签名、HTTP 客户端、数据模型
  auth/             账号密码登录与 token 续期（seal 登录链、国密）
  config/           .env 读写（自动保持 600 权限）与配置项清单
  schedule/         定时任务：plist / systemd unit / crontab / 任务计划 XML
                    的生成与装卸（逻辑跨平台可测，外部命令按平台接线）
  workday/          节假日判断与随机签到时刻规划
  notify/           Telegram 通知
  clock/            「时:分」时刻解析与比较
  geo/              测地线距离、圆内随机取点与校验
  textscan/         轻量文本扫描（查参数、抠属性），不依赖正则
  log/              日志输出（标准输出 + ~/.com.qmc.auto-sign/sign.log）
```


| 包                   | 职责                                                                                 |
| ------------------- | ---------------------------------------------------------------------------------- |
| `cmd/qmc`           | CLI 入口：参数解析与子命令分发                                                                  |
| `internal/cli`      | `doctor` / `status` / `notify-test` / `login` / `checkin` / `list` / `configs` |
| `internal/flow`     | 场次判定、提交与重试、`qmc auto` 主流程编排                                                        |
| `internal/api`      | 协议常量、AES / RSA / 签名、HTTP 客户端、资料与签到记录模型                                             |
| `internal/auth`     | 账号密码登录、seal 登录链、国密封装                                                               |
| `internal/config`   | `.env` 读写（自动保持 600 权限）与配置项清单                                                       |
| `internal/schedule` | 定时任务：配置生成（plist / unit / crontab / XML）与各平台装卸                                      |
| `internal/workday`  | 节假日判断、随机时刻规划                                                                       |
| `internal/notify`   | Telegram 通知                                                                        |
| `internal/clock`    | 「时:分」时刻解析与比较                                                                       |
| `internal/geo`      | 测地线距离、圆内随机取点与合法性校验                                                                 |
| `internal/textscan` | 查 URL 参数、抠 HTML 属性值的轻量扫描                                                           |
| `internal/log`      | 日志输出（标准输出 + `~/.com.qmc.auto-sign/sign.log`）                                       |
| `internal/taskid`   | 工具的统一标识：任务名、短名与日志目录名                                                               |
| `*_test.go`         | 单元测试，按包分文件                                                                         |
| `Makefile`          | 构建脚本：交叉编译、部署、检查                                                                    |


## 常用命令

```bash
# 看用法
qmc --help
qmc auto --help         # 看某个子命令支持哪些参数

# 登录并刷新考勤 token
qmc login --user <your-phone>              # 提示输入密码（不回显），密码不进 shell 历史
qmc login --user <your-phone> --pass-stdin   # 密码从标准输入读，不进 shell 历史

# 完整流程，定时任务调用的就是它
qmc auto
qmc auto --dry-run      # 走完整流程，但不提交
qmc auto --no-delay     # 跳过随机等待，立刻执行

# 查凭据 / 查今天的签到记录 / 列出可签到的考勤点
qmc doctor
qmc status
qmc list
qmc list --use <地点>   # 选一个考勤点设为默认（写进 .env 的 QMC_PLACE_NAME）

# 看 / 改 .env 里的配置项
qmc configs
qmc configs --set QMC_PLACE_NAME <地点>

# 在指定考勤点签到（--dry-run 只演练不提交）
qmc checkin --at <地点>

# 以 MCP 服务的方式跑起来，供大模型调用（stdio）
qmc mcp-serve

# 定时任务：安装 / 查看 / 卸载 / 打印配置
qmc schedule install
qmc schedule install --at 08:15,19:20   # 改触发时刻（上班,下班），会写进 .env
qmc schedule status
qmc schedule uninstall
qmc schedule print

# 版本
qmc version

# 立即触发定时任务，验证定时环境（macOS）
launchctl kickstart -k gui/$(id -u)/com.qmc.auto-sign

# 查看任务状态 / 日志（macOS）
launchctl print gui/$(id -u)/com.qmc.auto-sign
tail -50 ~/.com.qmc.auto-sign/sign.log
```

`qmc schedule` 的后端按平台自动选，`qmc --help` 里写明本机用的是哪个：


| 平台               | 后端                | 装在哪                                                    |
| ---------------- | ----------------- | ------------------------------------------------------ |
| macOS            | launchd           | `~/Library/LaunchAgents/com.qmc.auto-sign.plist`       |
| Linux（有 systemd） | systemd 用户级 timer | `~/.config/systemd/user/qmc-auto-sign.{service,timer}` |
| Linux（无 systemd） | crontab           | crontab 里 `# >>> qmc-auto-sign >>>` 标记的那一段             |
| Windows          | 任务计划程序            | 任务名 `com.qmc.auto-sign`                                |
| 其它 POSIX         | crontab           | 同上                                                     |


四个后端共用一套子命令，`install` / `uninstall` / `status` / `print` 行为一致。

完整命令清单见 [`docs/使用说明.md`](docs/使用说明.md) 第 7 节；
每个子命令支持哪些参数用 `qmc <子命令> --help` 查看。
`qmc --help` 与 `qmc <子命令> --help` 返回 0，
拼错子命令或参数返回 2，并在 stderr 上说明原因。

> 没登录过时，命令直接提示「未登录」：`.env` 里没有考勤 token、也没有账号密码时，
> 打印「未登录」并给出 `qmc login --user <你的手机号>`，不会甩一堆接口错误。

## 配置

凭据和可调参数都在 `~/.config/qmc/.env`
（Windows 是 `C:\Users\<用户>\.config\qmc\.env`），模板见 `.env.example`：


| 分组  | 配置项                                                                                                                                                     |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 通知  | `TELEGRAM_BOT_TOKEN`、`TELEGRAM_CHAT_ID`                                                                                                                 |
| 节假日 | `TIANAPI_KEY`                                                                                                                                           |
| 时间  | `MORNING_WINDOW_START`、`MORNING_WINDOW_END`、`MORNING_DEADLINE`、`EVENING_WINDOW_START`、`EVENING_WINDOW_END`、`RANDOM_START_ENABLED`、`WINDOW_LEAD_SECONDS` |
| 位置  | `QMC_LOCATION_JITTER`、`QMC_LOCATION_JITTER_RATIO`、`QMC_PLACE_NAME`                                                                                      |
| 凭据  | `QMC_ATTENDANCE_TOKEN`、`QMC_PHONE`、`QMC_PASSWORD`                                                                                                       |


`.env` 里允许出现的配置项是固定的一份清单，登记在 `internal/config` 里。
`qmc configs` 把清单列全：清单里有、`.env` 里没写的，值留空，程序内置的默认值另列一栏。
`qmc configs --set KEY=VALUE` 改值，只认清单里的名字，写错的键会被拒绝；
值先按类型校验（开关、时间、数字）再落盘。密码与 token 默认打码，
加 `--show-secrets` 才显示明文。

程序内置的默认值只在 `internal/config/defaults.go` 定义一处，`.env` 里写空值等同于没写。

凭据只写 `.env`（权限 600），代码、文档、定时任务配置里不出现真实值。

`.env` 的位置是固定的：`~/.config/qmc/.env`
（Windows 是 `C:\Users\<用户>\.config\qmc\.env`）。
不管在哪个目录敲 `qmc`，读的都是同一份，不会在别处生成副本。
要用别的位置，显式指定：


| 环境变量              | 作用                        |
| ----------------- | ------------------------- |
| `QMC_PROJECT_DIR` | 运行目录（`.env` 默认在它下面）     |
| `QMC_ENV_FILE`    | 直接指定 `.env` 的完整路径         |


## 接到大模型

`qmc mcp-serve` 把签到能力暴露成 MCP 服务（stdio），Claude Desktop、Cursor 这类客户端可以直接调用。

```json
{
  "mcpServers": {
    "qmc": {
      "command": "qmc",
      "args": ["mcp-serve"]
    }
  }
}
```

工具：`qmc_login`、`qmc_status`、`qmc_checkin`、`qmc_locations`、`qmc_configs_get`、`qmc_configs_set`。
服务读的是同一份 `.env`，token 过期时程序自己续期。
`qmc_checkin` 会真的提交考勤记录，除非把 `dry_run` 设成 true。

细节见 [`docs/使用说明.md`](docs/使用说明.md) 第 4.10 节。

## 部署到定时任务

源码在 worktree，二进制部署在 `~/Projects/python/test`；
`.env` 在 `~/.config/qmc/.env`，日志在 `~/.com.qmc.auto-sign`。
改完代码按这个顺序更新：

```bash
make deploy            # 编译到运行目录 + 重装定时任务
```

也可以分两步手动来：

```bash
make install                                             # 1. 编到运行目录
cd /path/to/qmc
./qmc schedule install                                    # 2. 重装定时任务（指向新二进制）
```

`schedule install` 先卸载旧任务再加载新的，触发时刻沿用现有配置
（读运行目录里的 plist / unit / crontab 块），不改 `.env`。

> 定时任务按平台换后端：`qmc schedule install` 在 macOS 上写 launchd plist，
> 在 Linux 上写 systemd 用户级 timer（没有 systemd 就写 crontab），
> 在 Windows 上注册「任务计划程序」的任务，其它 POSIX 写 crontab。
> 子命令与输出格式一致，`qmc --help` 里写明本机后端。

> Linux 上用 systemd timer 时，`systemctl --user` 需要一个用户会话总线。
> 服务器或容器里没登录过，先 `loginctl enable-linger <用户名>`。

## 把 `qmc` 放进 PATH

命令行敲 `qmc` 要能直接调到 Go 版二进制：

```bash
make link                # 编译 + 装到运行目录 + 链到 ~/.local/bin
which -a qmc             # 只应有一条，指向运行目录
qmc version              # 打印编译进去的 commit，用来确认在跑哪个程序
```

## 开发约定

- 凭据只写 `.env`，代码、文档、定时任务配置里不出现真实值。
- `.env` 权限保持 `600`。
- 改完先 `gofmt -l .`、`go vet ./...`、`go test ./...`。
- 单元测试不许联网：`internal/netguard` 在 `TestMain` 里把 `http.DefaultTransport`
  换成挡板，指向外网的请求立刻失败（回环地址放行，httptest 还能用）。
  要发请求的地方用接口注入（`flow.CheckinClient`），测试传假实现。
- 单元测试不许依赖真实时间：判定场次这类逻辑把时刻当参数传
  （`flow.CheckinOptions.Now`），别直接用 `time.Now()`，
  否则换个时区或换个钟点跑就挂。
- 手动验证用 `--dry-run` 或 `RANDOM_START_ENABLED=0`，避免真实签到。
