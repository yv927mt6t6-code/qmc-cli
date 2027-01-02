# 量子密信命令行工具

量子密信是移动端为主的通信与办公平台，官方提供的是手机 App，
**没有提供任何命令行操作方式**。这个项目补的正是官方没有覆盖的那一块：
让同一个账号、同一个平台，除了能在手机上用，也能在终端、脚本、CI
和定时任务里用。

本项目是个人自用工具，与量子密信及其开发方没有任何隶属、授权或合作关系。
协议与交互是独立分析得到的，只用于个人自用（见
[「关于这个项目」](#关于这个项目)）。

目前这个命令行客户端落地的主要能力是**考勤签到**：登录、查状态、列考勤点、
在指定考勤点签到、装定时任务、管配置、推通知。登录成功后还会调用 App
联系人接口做**全量同步**，把联系人和只读部门树存进配置目录的
`accounts/<账号摘要>/contacts.data`（匿名兼容路径仍是 `.env` 同目录）；同步失败不影响登录结果，但 CLI / 网页面板会明确报错。
`qmc contacts` 默认只查本地数据：部门树、按部门看人、按关键字搜人。
显式加 `--show-phone` 时，会按需查询并缓存结果中缺失的手机号。
`--status` / `--diff` / `--cache` 三个参数查同步状态、相邻完整同步差异与当前账号缓存清理，
差异记录不存手机号，清理默认只预览。

代码全是 Go，编译产物是单个二进制 `qmc`，拷到别的机器上配好 `.env` 就能跑。
macOS、Linux、Windows 都能跑；定时任务按平台换后端（macOS 用 launchd，
Linux 用 systemd timer，没有 systemd 就退回 crontab，Windows 用「任务计划程序」，
其它 POSIX 用 crontab）。

DNS 解析强制走纯 Go resolver（`PreferGo`），不依赖 cgo 的 `getaddrinfo`，
因此不会受 macOS 上 `getaddrinfo` 特有 EDNS 行为的影响。
三个平台行为一致；Windows 上没有 cgo resolver，这里只是继续用纯 Go 路径。

- 使用手册：[`docs/使用说明.md`](docs/使用说明.md)
- MCP 使用说明：[`docs/MCP使用说明.md`](docs/MCP使用说明.md)
- 定时任务：[`docs/定时任务.md`](docs/定时任务.md)
- 接口与协议记录：[`docs/量子密信接口文档.md`](docs/量子密信接口文档.md)

## 关于这个项目

- **不是官方产品**。本项目与量子密信及其开发方没有任何隶属、授权或合作关系，
  不代表官方。它不包含量子密信的代码或受其保护的素材，
  协议与交互是自行分析得到的。
- **个人自用**。使用者须遵守自己所在单位的规定与相关法律，
  并自行承担使用后果。
- **不用于破坏**。严禁用于破坏、干扰或攻击服务，严禁批量或高频压测，
  严禁越权访问他人数据，严禁绕过他人的授权。
- 服务端接口随时可能变更，工具因此可能失效；软件按「现状」提供，
  不保证可用性或连续性。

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

`qmc version` 会打印版本号（`git describe` 的结果，形如 `qmc v1.2.3`）
和编译进去的 commit 号，跟 Release 对得上就说明装对了。

> 用 Homebrew 安装时，二进制已经在 PATH 里。macOS 上的 launchd 任务
> 优先使用 `<Homebrew 前缀>/bin/qmc`。
>
> `.env` 放在 `~/.config/qmc` 里（见下面第 3 步）。

Windows 上不用装，直接把 `qmc-windows-amd64.exe` 放进一个固定目录
（比如 `C:\Tools\qmc`），再把那个目录加进系统 PATH：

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
qmc att list     # 列出可签到的考勤点，确认 QMC_PLACE_NAME 写对了
qmc att status   # 今天的签到记录
```

`qmc att status` 会认法定节假日与休息日：当天没有待签场次时说明「不需要签到」，
考勤组仍下发了未签场次（节假日排班）时如实说明，由自己确认要不要签；
服务端今天一条记录都没返回时只说「今日暂无打卡记录。」，不替你断言签不签。
这条节假日提示目前只有命令行有：MCP 的 `qmc_att_status` 与 Web 接口仍按考勤记录给结论
（零记录给「今日已全部完成。」），Web 控制台页面另有一套文案（零记录显示「今日暂无场次」）。
三入口对照见 [`docs/使用说明.md`](docs/使用说明.md)。

**6. 装定时任务**

```bash
qmc schedule install
qmc schedule status
```

触发时刻有**两个**：上班一个、下班一个。默认按窗口推算
（上班窗口起点前 3 分钟、下班窗口起点，即 08:15 / 19:20），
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

装完等窗口到了就会启动签到，推一条通知。日志在 `~/.com.qmc.cli/`，
`qmc schedule status` 能看到任务状态。

### 执行记录、暂停与计划预览

```bash
qmc schedule history --last      # 本机自动签到最近 7 天的执行记录（--days / --failed / --json）
qmc schedule next                # 下一次会在什么时候唤醒（--days 7 逐日、--json）
qmc schedule pause --today        # 暂停今天的自动签到（--tomorrow / --from … --to …，可选 --shift 上班|下班）
qmc schedule rules                # 看生效中的暂停规则
qmc schedule resume --today      # 提前恢复
```

这几条只读写 `.env` 旁边的本地库 `runs.data`，不改系统定时任务，不联网（`next` 配了 `TIANAPI_KEY` 时按天查工作日，失败退回周一至周五），
规则按账号隔离、到期自动失效。暂停期间任务照常唤醒，但程序会跳过这一场并通知「跳过」，
手动 `qmc att checkin` 不受影响；程序在启动时和随机等待结束、提交前都会重新读规则。
执行记录从本版本起开始写，不倒推旧数据；没有记录不等于当时没启动，
核对打卡结果请以 `qmc att history` 为准。手工替换 `QMC_ATTENDANCE_TOKEN` 属于换身份，会让按账号隔离的记录与规则指向新摘要；需要保留时请先解除旧规则并迁移记录。详见 [`docs/定时任务.md`](docs/定时任务.md)。

记录里的「通知」一栏按「有没有真的发过」区分五种情况：发出去记「已发送」；
渠道配置不可用（缺凭据，或地址本地判为无效）时通知渠道一个请求都没发，记「未发送（配置不可用）」；
发过但失败记「发送失败」；压根没尝试发送记「未发送（跳过）」或「未发送」；
演练记「未发送（演练）」。具体缺哪项、地址哪里不对，由 `qmc notify-test` 的输出说明。

> Linux 上用 systemd timer 时，`systemctl --user` 需要一个用户会话总线。
> 服务器或容器里没登录过，先 `loginctl enable-linger <用户名>`。

### 想自己编译

见 [构建](#构建) 一节。

## 快速上手

登录一次、确认能连上、看清可用的考勤点，之后就能用：

```bash
qmc login                        # 登录，拿到考勤 token
qmc doctor                       # 凭据能不能用、接口通不通
qmc att list                     # 我能在哪签到
qmc att status                   # 今天打了没
qmc att checkin --at 星海广场    # 在指定考勤点签到
qmc att auto                     # 完整流程，定时任务调用的就是它
qmc schedule install             # 装定时任务，到点自动签到
```

手动跑 `qmc att auto` / `qmc att checkin` 会真的提交考勤记录，
调试时加 `--dry-run` 只演练不提交。
手动签到成功或失败都会推通知；`--dry-run` 不推。

## 命令参考

| 命令 | 作用 |
| --- | --- |
| `qmc --help` / `qmc help` | 看用法 |
| `qmc <子命令> --help` | 看某个子命令支持哪些参数 |
| `qmc version` | 看编译进去的版本信息 |
| `qmc login` | 用 `.env` 里的账号密码登录（没写就提示输入） |
| `qmc login --user <手机号>` | 指定账号，交互式输密码（不回显），推荐 |
| `qmc login --user <手机号> --pass-stdin` | 密码从标准输入读，不进 shell 历史 |
| `qmc login --user <手机号> --pass <密码>` | 密码写在命令行上（会进 shell 历史） |
| `qmc doctor` | 检查凭据还能不能用（token 是否有效、接口探不探得通） |
| `qmc att` | 看个人月度考勤统计（`--month 2026-12` 指定月份，省略为当前月） |
| `qmc att status` | 查今天的签到记录；法定节假日与休息日当天会说明今天不需要签到（考勤组仍有未签场次时如实说明；服务端零记录时只说「今日暂无打卡记录。」） |
| `qmc att list` | 列出可签到的考勤点 |
| `qmc att history --days 7` | 按日查最近考勤记录；`--json` 输出实际打卡时间，不展示节点 ID |
| `qmc att leave` | 查请假场次和涉及日期，默认当月截至今天 |
| `qmc att corrected --month 2026-11` | 查月历中标为「补卡（正常）」的场次，不提交申请 |
| `qmc att trip --json` | 查出差场次，输出 JSON |
| `qmc att outing` | 只查外出。用 `qmc att outing --field` 单独查外勤，排除待生效记录 |
| `qmc att anomalies` | 检查缺卡等异常并提醒（默认当月，`--month` 或 `--days`）；只在终端展示，不推送、不补卡 |
| `qmc att report` | 时段考勤报表：应出勤、缺卡、跨度与超长天数（默认当月，`--week` / `--year` / `--compare` / `--deduct`） |
| `qmc att calendar` | 月历与状态图例（`--month`、`--no-color`、`--json`） |
| `qmc att export` | 导出逐场次考勤 CSV / JSON（`--format`），只含考勤必需字段 |
| `qmc att list --use <地点>` | 选一个考勤点设为默认（写进 `.env` 的 `QMC_PLACE_NAME`） |
| `qmc att request --date 2026-01 --dry-run` | 按月联网预检补卡，默认不提交（`--submit` 才进入正式申请） |
| `qmc att reapply-limits` | 查补卡次数原始字段 `limitTimes` 与 `recheckTimes`（只读，口径未核实，不推导剩余） |
| `qmc att applications --date 2026-12-30` | 查当天已提交的申请（只读，`--date` 必填，空列表输出 `[]`） |
| `qmc att reminder-config` | 查打卡提醒配置（只读，不改提醒设置；未核实键只计数，不透传） |
| `qmc contacts` | 看联系人部门树：每层部门名 + 直属人数 + 含子部门人数 |
| `qmc contacts --dept <部门名或部门ID>` | 列出该部门的人（部门名支持部分匹配，匹配到多个会列出候选） |
| `qmc contacts --dept <部门名> --recursive` | 连子部门的人一起列 |
| `qmc contacts --search <关键字>` | 按姓名、手机号、用户 id 搜人，结果带所属部门（一人可多部门） |
| `qmc contacts --lookup-phone <手机号>` | 按完整手机号精确反查联系人（与 `--search`、`--dept` 互斥） |
| `qmc contacts --refresh` | 先重新登录并整表重建联系人数据，再查询（`.env` 里要有账号密码；顺带自动维护本人联系人 ID） |
| `qmc contacts --refresh --overwrite-own-id` | 刷新后用识别出的本人 id 覆盖 `.env` 里不同的 `QMC_OWN_CONTACT_ID`（默认不覆盖） |
| `qmc contacts --show-phone` | 显示完整手机号，按需补号并缓存（默认打码成 `138****0000`） |
| `qmc contacts --status` | 查当前账号同步时间、缓存年龄与缓存数量 |
| `qmc contacts --diff` | 查最近一次完整同步差异（首次同步只建基线） |
| `qmc contacts --cache` | 预览当前账号缓存清理；加 `--confirm-clear` 真删 |
| `qmc contacts --json` | 结构化输出：部门树、人、所属部门、计数 |
| `qmc oa count` | 待我审批的数量（办公单据，只读） |
| `qmc oa list` | 查单据列表（`--type pending\|mine\|approved\|notice`，`--page`、`--size`、`--title`） |
| `qmc oa detail --form-inst-id <formInstId> [--form-key <formModelCode>]` | 查单据详情（表单数据）；只读，不提交 |
| `qmc oa flow --process-instance-id <流程实例id>` | 查审批流转记录；只读，不审批 |
| `qmc att checkin --at <地点>` | 在指定考勤点签到 |
| `qmc configs` | 看 `.env` 里的配置项与当前值 |
| `qmc configs --set KEY=VALUE` | 改一项配置（只认清单里的名字） |
| `qmc att auto` | 完整流程（定时任务用的就是它） |
| `qmc schedule install` | 安装定时任务（后端按平台自动选） |
| `qmc schedule install --at 08:15,19:20` | 改触发时刻（上班、下班），写进 `.env` |
| `qmc schedule status` | 看定时任务状态 |
| `qmc schedule check` | 只读体检定时任务、二进制指纹和触发时刻，不改系统 |
| `qmc schedule uninstall` | 卸载定时任务 |
| `qmc schedule print` | 打印定时任务配置 |
| `qmc schedule history` | 本机自动签到最近 7 天的执行记录（`--days`、`--last`、`--failed`、`--json`） |
| `qmc schedule next` | 下一次自动签到的计划；`--days 7` 逐日列出，`--json` 给脚本 |
| `qmc schedule pause --today` | 暂停今天的自动签到；也可 `--tomorrow` 或 `--from … --to …`，可选 `--shift 上班|下班`、`--reason` |
| `qmc schedule resume --today` | 提前恢复自动签到，参数写法与 `pause` 相同 |
| `qmc schedule rules` | 列出生效中的暂停规则 |
| `qmc notify-test` | 发一条测试通知（会真的发出去） |
| `qmc mcp-serve` | 以 MCP 服务的方式跑起来（stdio），供大模型调用；支持 `--read-only` 只注册只读工具 |
| `qmc web-serve` | 打开本机网页面板（默认 `127.0.0.1:8080`） |

按状态查场次的四条命令都支持 `--month YYYY-MM`、`--json` 和 `--help`，只读本人考勤月历。
例如，同一天上班和下班都标为请假，结果为 2 个场次、1 个日期。不能据此推算申请单数、
请假天数、余额或审批进度。月历不完整时查询失败，详见[使用说明](docs/使用说明.md)第 4.5.3 节。

`qmc oa` 是办公（OA）单据的**只读**查询：待我审批的数量、四类列表、单据详情与审批流转记录。
它与考勤是两套凭据，OA 凭据默认不落盘，也不会改考勤登录态；
没有提交、审批、撤回、标已读与附件下载，详见[使用说明](docs/使用说明.md)第 4.14 节。
文本和 JSON 只展示允许的字段，姓名与常见敏感号码会打码。以下标识均为虚构值；
请从同一条列表记录复制 `formInstId`、可选的 `formModelCode` 和 `processInstanceId`，不要用 `taskId` 替代：

```sh
qmc oa list --type pending --json
qmc oa detail --form-inst-id 1234567890123456789 --form-key leave_sample
qmc oa flow --process-instance-id 9876543210987654321
```

`qmc att` 还有三条考勤侧的**只读**查询：补卡次数原始字段、某一天已提交的申请、
打卡提醒配置。它们只使用当前已核对的登录态：凭据过期或身份不匹配时直接提示
重新登录，不会自动续期、同步通讯录或写配置；业务请求单次发送，不重试、不分页、
不跟随重定向，也不提交、不审批、不打卡。
补卡次数的两个字段口径未核实，本工具只原样展示，不推导「剩余」；
申请列表的字符串条目打码展示，对象条目只显示隐藏个数；
提醒配置里前端没读过的键同样只计数、不透传键名或值。
详见[使用说明](docs/使用说明.md)第 4.13 节。以下示例中的号码与编号均为虚构值：

```sh
qmc att reapply-limits --json
qmc att applications --date 2026-12-30 --json
qmc att reminder-config --json
```

常用参数：

| 参数 | 支持的命令 | 作用 |
| --- | --- | --- |
| `--dry-run` | `att auto` / `att checkin` / `att status` / `doctor` / `notify-test` | 只演练，不真的提交 |
| `--no-delay` | `att auto` | 跳过随机等待，立刻执行 |
| `--no-probe` | `att auto` / `att status` / `att list` / `att reapply-limits` / `att applications` / `att reminder-config` / `att leave` / `att corrected` / `att trip` / `att outing` / `doctor` / `notify-test` | 不探测 token 可用性，直接用现成的 |
| `--json` | `att` / `att status` / `att list` / `att reapply-limits` / `att applications` / `att reminder-config` / `att leave` / `att corrected` / `att trip` / `att outing` / `doctor` / `notify-test` / `contacts` / `configs` / `oa count` / `oa list` / `oa detail` / `oa flow` | 以 JSON 输出，便于脚本消费 |
| `--refresh` | `contacts` | 先重新登录并整表重建联系人数据，再查询 |
| `--show-phone` | `contacts` | 显示完整手机号（默认打码） |
| `--verbose` | 除 `version` 外的全部子命令 | 输出更多过程信息 |
| `--show-secrets` | `configs` | 显示敏感项的真实值（默认打码） |

`qmc --help` 与 `qmc <子命令> --help` 返回 0，
拼错子命令或参数返回 2，并在 stderr 上说明原因。

### 改过名的命令

早期版本用过的命令名已经改了。敲旧名字会提示新名字，并以退出码 2 退出：

| 旧命令 | 现在是 |
| --- | --- |
| `qmc check` | `qmc att status` |
| `qmc locations` | `qmc att list` |
| `qmc query` | `qmc att status` |
| `qmc points` | `qmc att list` |
| `qmc status` | `qmc att status` |
| `qmc list` | `qmc att list` |
| `qmc reapply` | `qmc att request` |
| `qmc checkin` | `qmc att checkin` |
| `qmc attendance` | `qmc att` |
| `qmc auto` | `qmc att auto`（兼容入口，见下） |

后五行是老入口：它们已经不再执行任何业务，只提示对应的新命令（参数原样照抄）。

`qmc auto` 是例外：它是**兼容入口**，还能照常跑完整流程，只是不再写进帮助。
老版本装好的定时任务调的就是它，留着是为了升级后当天不漏签；
重新执行一次 `qmc schedule install` 就会换成新的 `qmc att auto` 写法，
任务标识、触发时刻和路径策略都不变，也不会多出第二份任务。

另外 `qmc submit`（签到）与 `qmc probe`（凭据体检）已经去掉，
分别用 `qmc att checkin` 和 `qmc doctor`。

> 没登录过时，命令直接提示「未登录」：`.env` 里没有考勤 token、也没有账号密码时，
> 打印「未登录」并给出 `qmc login --user <你的手机号>`，不会甩一堆接口错误。

## 签到怎么工作

### 签到时间窗口

定时任务唤醒后，程序在随机窗口内摇一个时刻再签到，避免每天落在同一个分钟。

| 场次 | 触发时刻（定时任务） | 随机窗口 | 上限（`.env` 可改） |
| --- | --- | --- | --- |
| 上班卡 | 08:15 | 08:18 – 08:25 | `MORNING_WINDOW_START` / `MORNING_WINDOW_END` |
| 下班卡 | 19:20 | 19:20 – 20:30 | `EVENING_WINDOW_START` / `EVENING_WINDOW_END` |

上班卡另有 08:30 截止时间（`MORNING_DEADLINE`）。过了这个点就放弃，并推一条提示，
用来挡掉睡过头之后的补跑。

窗口内每秒概率相同，每次运行重摇一次。`RANDOM_START_ENABLED=0` 关闭随机等待。
等待期间可以手动签到。自动流程在等待后按账号加锁，取得考勤身份锁后再次查询当天记录。
上班卡已有记录会跳过。下班卡允许主动覆盖本轮开始前的记录。
等待或查询期间刚更新的记录会保留，复查时记录消失也会跳过。

> 表里的时刻是 `.env.example` 里带的示例值，程序内置的兜底默认是
> 上班 08:05 – 08:20、下班 19:20 – 20:30（`.env` 里没写、写空值或写坏了
> 就用内置值）。改窗口不用重装定时任务。
>
> 定时任务的触发时刻可以比窗口起点早（上班就是 08:15 触发、08:18 才开始摇），
> 程序会等到窗口里再摇。这个提前量不能超过 `WINDOW_LEAD_SECONDS`（默认 600 秒），
> 超过就认为不是这一轮，直接立即执行，手动运行时不会挂住半个钟头。

非工作日（周末与法定节假日）会跳过签到。填了 `TIANAPI_KEY` 走天行数据判断，
没填就退回本地的「周一至周五 = 工作日」兜底表。

### 签到坐标随机化

`clock/query` 返回考勤组下的全部考勤点（`userInfo.groupPlaceList[]`）。
程序按名称选出目标点（`.env` 的 `QMC_PLACE_NAME`，先精确后模糊匹配 `placeName`），
拿它的 `lng`/`lat` 作圆心、`placeRange`（单位：米）作半径，在圆内取一个随机经纬度提交。

| 项 | 值 |
| --- | --- |
| 圆心 | 目标考勤点的 `lng` / `lat` |
| 半径 | 目标考勤点的 `placeRange`，单位米 |
| 偏移比例 | 圆环 `[0.15·R, ratio·R]`，按**面积**均匀采样，`ratio` 默认 0.75 |
| 角度 | 方位角 0–360°（0 = 正北） |
| 距离/落点计算 | WGS84 椭球测地线精确解（`github.com/tidwall/geodesic`） |
| 关闭开关 | `QMC_LOCATION_JITTER=0`（直接用考勤点中心） |
| 指定考勤点 | `QMC_PLACE_NAME`，留空 = 考勤组下只有一个点时直接用它 |

偏移比例由 `QMC_LOCATION_JITTER_RATIO` 调（默认 0.75，程序内部上下限 0.15 / 0.9）。
半径是硬边界：实测 100m 放行、105m 被判「外勤打卡未被允许」，
所以偏移上限默认留到 0.75，不贴边。

取出的点先过两道校验再提交：本地半径校验（测地线距离 ≤ `placeRange`），
服务端圈内核对（调 `getMatchNode` 用候选坐标反查地址，地址要仍指向目标考勤点）。
任一不通过就重摇，最多 5 次；全失败退回考勤点中心。

服务端明确拒绝后才重试，含首次提交共尝试最多 3 次。被判「外勤」就把坐标往圆心收一半，
撞上服务端「N 秒内不能再次打卡」的限流就等 8 秒。提交结果不明时只复查当天记录，
复查仍无法确认时请先用 `qmc att status` 核实。取消请求会中止等待与后续复查。

### 定时任务

四个后端共用一套子命令（`install` / `uninstall` / `status` / `check` / `print`），
后端按平台自动选，`qmc --help` 里写明本机用的是哪个：

| 平台 | 后端 | 装在哪 |
| --- | --- | --- |
| macOS | launchd | `~/Library/LaunchAgents/com.qmc.cli.plist` |
| Linux（有 systemd） | systemd 用户级 timer | `~/.config/systemd/user/qmc-cli.{service,timer}` |
| Linux（无 systemd） | crontab | crontab 里 `# >>> qmc-cli >>>` 标记的那一段 |
| Windows | 任务计划程序 | 任务名 `com.qmc.cli` |
| 其它 POSIX | crontab | 同上 |

`install` 优先使用 `.env` 中的 `QMC_SCHEDULE_AT`，其次沿用已有任务的触发时刻，
两者都缺失时按签到窗口推算。显式传入 `--at` 会保存新时刻。改完触发时刻要重新加载，
launchd 用 `launchctl bootout` + `bootstrap`，
systemd 用 `systemctl --user daemon-reload` + `enable --now`，
或者直接重跑一次 `qmc schedule install`。

定时任务的运行目录是程序所在目录（符号链接会解析成真实路径），
定时任务执行的就是那一份二进制。日志在 `~/.com.qmc.cli/sign.log`。

macOS 上的 launchd 任务优先使用 Homebrew 的可执行稳定链接。
Apple Silicon 通常是 `/opt/homebrew/bin/qmc`，Intel 通常是 `/usr/local/bin/qmc`。
`brew upgrade` 后链接会指向新版。旧任务若直接指向已移除的版本目录，
`qmc schedule status` 会报「指向的二进制不存在」，重跑一次
`qmc schedule install` 就换成稳定路径。

安装时记录当前二进制的 SHA-256 指纹。crontab 记在任务块内，launchd 和 systemd
写在配置旁边，Windows 任务计划程序写在用户临时目录。`qmc schedule check`
只读检查任务是否已安装、已加载，读取实际触发时刻并比对已有指纹。
升级后即使稳定链接仍有效，指纹也可能变化。确认新版后重装任务即可更新指纹。

macOS 上任务正在跑的时候（`status` 显示「运行中（PID n）」），
`qmc schedule install` 与 `uninstall` 只写配置、不重载，免得打断正在等签到时刻
的那次运行；等它跑完再执行一次就生效。确实要立刻重载（会打断当前这次签到），
加 `--force`。

macOS 上装完可以立刻验证一次定时环境（会真的走一遍完整流程，
注意当天是否已经签过到）：

```bash
# 立即触发定时任务
launchctl kickstart -k gui/$(id -u)/com.qmc.cli

# 看任务状态与最近的日志
launchctl print gui/$(id -u)/com.qmc.cli
tail -50 ~/.com.qmc.cli/sign.log
```

### 通知

通知渠道由 `NOTIFY_CHANNEL` 选一个，取值是 `telegram` / `feishu` / `dingtalk`，
默认 `telegram`；没有回退到其他渠道。选中渠道的凭据配齐才会推通知。
内容由同一条结构化数据渲染，带签到时间、地点、场次、考勤点距离与失败原因。
`qmc att auto` 和真实 `qmc att checkin` 都会用这个通知；`qmc att checkin --dry-run` 不发。

- **Telegram**：配置 `TELEGRAM_BOT_TOKEN` 和 `TELEGRAM_CHAT_ID`。
- **飞书**：群里先加「自定义机器人」，复制 webhook 地址。开启「签名校验」时把密钥配到 `FEISHU_SECRET`；未开启则留空。
- **钉钉**：群里先加「自定义机器人」，安全设置选「加签」，复制 webhook 地址与加签密钥到 `DINGTALK_WEBHOOK_URL` / `DINGTALK_SECRET`。

`qmc notify-test` 只测试当前选中的渠道（会真发一条消息，别拿它做冒烟测试）。
非演练时只有真发出去才退出 0；凭据没填或 webhook 地址本地判为无效（地址解析不出来、
协议不对、主机名为空、端口越界、查询串转义非法）与平台拒收都退出 1，
文本与 `--json` 两种模式一致，输出会说明缺哪项、地址哪里不对。
通知配置不可用时 `qmc notify-test`（非演练）一个请求都不发：不探测考勤凭据、
不查考勤、不查节假日、不发通知；演练（`--dry-run`）仍会查一次考勤出预览，
但不查节假日、不发通知；`qmc att auto` 仍会照常打卡，只是那一步不发通知。
`qmc doctor` 会显示当前通知渠道的配置能不能用。

三个渠道的申请步骤、签名算法与排错清单见
[`docs/通知配置.md`](docs/通知配置.md)。

webhook 地址通常包含 `access_token`，它和签名密钥等同于密码：
只写 `.env`，不要贴到聊天、截图、日志或代码里；泄漏后必须先删除并重建机器人。

## 配置

凭据和可调参数都在 `~/.config/qmc/.env`
（Windows 是 `C:\Users\<用户>\.config\qmc\.env`），模板见 `.env.example`：

| 分组 | 配置项 |
| --- | --- |
| 账号与登录 | `QMC_PHONE`、`QMC_PASSWORD`、`QMC_ATTENDANCE_TOKEN`、`QMC_ORG_ID`、`QMC_ORG_NAME`、`QMC_OWN_CONTACT_ID`、`QMC_ATTENDANCE_REFERER` |
| 签到点与坐标 | `QMC_PLACE_NAME`、`QMC_LOCATION_JITTER`、`QMC_LOCATION_JITTER_RATIO` |
| 日志 | `QMC_LOG_DIR`（默认 `~/.com.qmc.cli`） |
| 通知 | `NOTIFY_CHANNEL`、`TELEGRAM_BOT_TOKEN`、`TELEGRAM_CHAT_ID`、`FEISHU_WEBHOOK_URL`、`FEISHU_SECRET`、`DINGTALK_WEBHOOK_URL`、`DINGTALK_SECRET`、`TIANAPI_KEY` |
| 时间窗口 | `MORNING_WINDOW_START`、`MORNING_WINDOW_END`、`MORNING_DEADLINE`、`MORNING_SLOT_END_HOUR`、`EVENING_WINDOW_START`、`EVENING_WINDOW_END`、`RANDOM_START_ENABLED`、`WINDOW_LEAD_SECONDS`、`QMC_SCHEDULE_AT` |
| 接口参数 | `QMC_APP_ID`、`QMC_CLIENT_ID` |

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

| 环境变量 | 作用 |
| --- | --- |
| `QMC_PROJECT_DIR` | 运行目录（`.env` 默认在它下面） |
| `QMC_ENV_FILE` | 直接指定 `.env` 的完整路径 |

日志目录默认在 `~/.com.qmc.cli`，不存在时首次写入会自动创建；
要改用别的目录，显式指定 `QMC_LOG_DIR`。
升级到这个目录名后，旧目录 `~/.com.qmc.auto-sign` 不会自动迁移；
要把历史日志带过来，先确认新目录不存在，再手动复制或移动。

## 网页面板

`qmc web-serve` 启动本机 HTTP 服务：

```bash
qmc web-serve
qmc web-serve --addr 127.0.0.1:18080
```

浅色操作台提供状态总览、手动签到、补卡申请、组织架构、配置、定时任务和登录页面。
「组织架构」从本地 `contacts.data` 读取部门树，显示部门 ID、直属人数和含子部门人数。
选择部门即可查看联系人和脱敏手机号，取消勾选「包含子部门」可只看直属联系人。
可按姓名或联系人 ID 在本地搜索全部部门。点眼睛显示单人号码，再点隐藏。
缺号时点「获取」才会查询该人的授权详情，成功后按账号缓存，页面仍显示脱敏号码。
号码操作需配置当前账号、组织和本人联系人 ID（`QMC_OWN_CONTACT_ID`），获取还需登录密码。
本人联系人 ID 一般不用手填：登录成功且通讯录完整同步后，程序会按登录手机号在
通讯录里唯一命中本人并自动写进 `.env`；无法唯一识别时不写不猜，手工配置的旧值保持可用。
已有相同值不重复写，已有不同值只提示、不覆盖；确认要覆盖用
`qmc contacts --refresh --overwrite-own-id`。

打卡先预检且不发通知；预检响应固定包含
`result.userName` / `placeName` / `slotLabel` / `detail` / `lng` / `lat` / `offsetM`，
缺失值显示「—」而不是 `undefined`。浏览器里输入「确认」
后才会提交真实记录。配置接口只接受 `.env` 清单里的键，值先校验再写入；
真实提交成功或失败会按当前通知渠道推送。
值留空提交时从 `.env` 删除该配置项；敏感项固定打码。
定时任务页只读，不能在网页里安装或卸载。
「补卡申请」按月复用 `qmc att request --dry-run` 的业务层：点击「预检」才发起月度查询和逐条
`formData/preview`，页面会明确提示查询与预览会把补卡时间与理由发送给 OA；后端不提供提交接口，
不接受 `submit` 参数，也不写本机防重记录。预检只展示脱敏后的流程摘要、跳过原因与未核实状态，
不自动登录或续期 token。
没有可用 token 时，考勤操作会先要求用同一账号登录；网页里的登录会把新 token 写进 `.env`，
但不会回显或保存密码。

所有 POST 接口都检查浏览器的跨站请求标头。请求体上限为 1 MiB，单人号码接口为 4 KiB。
关闭页面可中断进行中的查询。若提交时断开连接，请先查当天记录核实结果。

服务默认只监听 loopback。不要把它暴露到局域网：接口能读取本地通讯录和配置状态、
续期 token、写入 `.env`，并在显式确认后提交考勤记录。
如果必须改地址，至少保留本机防火墙限制，并自行承担暴露风险。

## 接到大模型

`qmc mcp-serve` 把签到能力暴露成 MCP 服务（stdio），
Claude Desktop、Cursor 这类客户端可以直接调用：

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

工具：`qmc_login`、`qmc_att_status`、`qmc_att_checkin`、`qmc_att_list`、`qmc_att_history`、`qmc_configs`、`qmc_contacts`。
`qmc_configs` 不带参数时列出配置项；给了 `key` 与 `value` 就改一项，空值不删键；
只有 `key` 加 `clear: true` 才显式清除。为保护账号，`QMC_PHONE` 不允许直接修改，
切账号要走 `qmc_login`。
`qmc_att_history` 只读：按日返回最近考勤（日期、实际上下班时间、考勤状态、工作时长），
`days` 可选，默认 7，只接受 1–31，含今天、可跨月；缺卡、无需打卡或无效打卡不虚构时间或工时，
结果不含节点 ID 等敏感字段。用法与虚构范例见 [`docs/MCP使用说明.md`](docs/MCP使用说明.md) 第 4.7 节。
服务读的是同一份 `.env`，token 过期时程序自己续期。
`qmc_att_checkin` 会真的提交考勤记录，除非把 `dry_run` 设成 true。

想给模型只读能力时，把启动参数改成 `["mcp-serve", "--read-only"]`；
该模式只注册 `qmc_att_status`、`qmc_att_list`、`qmc_att_history` 和 `qmc_contacts`，
写工具在 server 侧不注册。只读模式不自动登录或续期，考勤查询需要现有 token；通讯录只查本地数据。

细节见 [`docs/使用说明.md`](docs/使用说明.md) 第 4.10 节。

## 构建

仓库带 Makefile，跨平台产物落在 `dist/`：

```bash
mise use -g go             # 装 Go
make build                 # 编译本机平台到 ./qmc
make build-all             # 交叉编译全部平台到 dist/
make build-linux-amd64     # 只编某一个平台
make link                  # 装到运行目录，并把 qmc 链到 ~/.local/bin
make lint                  # gofmt 检查 + go vet + go test
make test-linux            # 在无网络的 Alpine 容器里验证 Linux 定时任务
make audit                 # 用本地已安装的 staticcheck、gosec 做补充检查
make version               # 看编译进去的版本信息
make size-check            # 检查产物体积有没有超过预算
make size-check-dist       # 检查 dist/ 里各平台产物的体积（CI 用）
make build-slim            # 可选：garble 混淆编译，小 5%，代价是堆栈不可读
make fuzz                  # 差分 fuzz：随机输入与旧实现（godotenv / 正则）逐条比对
```

产物命名 `dist/qmc-<os>-<arch>`（Windows 带 `.exe`），`make checksums` 为本地二进制生成
`dist/SHA256SUMS`。发布流程校验的是各平台压缩包。版本号默认取 `git describe`，需要固定版本时用
`make build VERSION=1.0.0` 覆盖。可用 `SOURCE_DATE_EPOCH`（Unix 秒数）固定构建时间，
例如 `SOURCE_DATE_EPOCH=1700000000 make build`。显式指定 `BUILD_TIME` 时优先使用它。

命令行敲 `qmc` 要能直接调到 Go 版二进制：

```bash
make link                # 编译 + 装到运行目录 + 链到 ~/.local/bin
which -a qmc             # 只应有一条，指向运行目录
qmc version              # 打印编译进去的 commit，用来确认在跑哪个程序
```

## CI（GitHub Actions）

`.github/workflows/build.yml` 在推 `main`、提 PR、打 `v*` 标签时跑：

| 阶段 | 做什么 |
| --- | --- |
| `check` | 检查格式、`go vet` 和依赖清单，在上海时区和 UTC 运行测试，汇总覆盖率，运行全包竞态检测、Alpine 调度测试和 `systemd-analyze verify`。如运行器已安装 `staticcheck` 或 `gosec`，也会运行对应检查 |
| `platform-test` | Windows 原生运行跨进程文件锁与调度专项测试；macOS runner 排队常超时被取消，macOS 专项改为手动触发（workflow_dispatch）或本机执行 |
| `build` | 按提交时间交叉编译六个平台，逐个查体积，在 linux/amd64 运行 `qmc version` 和 `qmc --help` |
| `package` | 将六个二进制文件分别打成 `.tar.gz`，为压缩包生成并校验 `SHA256SUMS` |
| `release` | `v*` 标签构建发布六个压缩包和 `SHA256SUMS`。同名 Release 已发布时核验已有文件，遇到草稿或校验不符时停止 |
| `homebrew` | 发布成功后直接调用 `homebrew.yml`，核对六个平台的文件名和摘要并更新 `Formula/qmc.rb` |

SQLite 驱动使用纯 Go 实现，六个平台都可以 `CGO_ENABLED=0` 交叉构建。

```bash
# 本地复现 CI 的产物
make build-all && make size-check-dist

# 打标签发 Release
git tag v1.2.3 && git push origin v1.2.3
```

Release 页面下载对应平台的 `.tar.gz` 包即可，不用自己编译。
Homebrew 的 Formula 由 `homebrew.yml` 在 Release 发布后自动更新，不需要手动触发。

## 依赖

| 模块 | 版本 | 用途 |
| --- | --- | --- |
| `github.com/emmansun/gmsm` | v0.45.6 | 国密 SM3 / SM4 |
| `modernc.org/sqlite` | v1.64.0 | 通讯录与月度补卡防重记录的本机 SQLite 存储（纯 Go） |
| `golang.org/x/sys` | v0.51.0 | Windows 跨进程文件锁 |
| `github.com/tidwall/geodesic` | v1.52.4 | 大地线测地计算（考勤点半径换算） |
| `howett.net/plist` | v1.0.1 | 生成 launchd 配置 |
| `github.com/joho/godotenv` | v1.5.1 | 仅测试用：当 `.env` 解析器的差分基准，不进二进制 |

依赖版本以 `go.mod` 为准。`.env` 解析和文本扫描由项目自带的实现完成。
可用以下命令查看各模块的更新。

```sh
go list -m -u all        # 方括号里是各模块可用的新版本
```

升完记得 `go mod tidy`，`go.mod` / `go.sum` 必须保持 tidy 后的干净状态。

## 产物体积

历史测量中各部分的体积如下。当前产物以 `make size-check` 的结果为准。

| 组成 | 大小 | 说明 |
| --- | --- | --- |
| Go 运行时 | \~2.6 MiB | 其中大部分是栈回溯表（`runtime.pclntab`），随链接进来的函数数增长 |
| 类型 / 函数 / 字符串元数据 | \~1.2 MiB | 链接进来的每个类型都要带元数据，跑不掉 |
| `crypto/tls` + `crypto/x509` + `net/http` + `http2` | \~0.9 MiB | 要走 HTTPS，这部分省不掉 |
| `encoding/json` | \~75 KiB | 考勤接口的报文格式 |
| `x/text`、`x/net` | \~0.2 MiB | `net/http` 自带的 IDNA / Unicode 规范化 |
| 本项目代码 | \~129 KiB | 业务逻辑占 1.9% |
| SQLite 纯 Go 运行时 | \~4.0 MiB | `modernc.org/sqlite`（无 cgo），实测：同构建参数的最小程序引入它前后产物差 4.04 MiB（darwin/arm64）；联系人 `contacts.data` 存储 |

`make size-check` 在超过体积上限时失败，避免二进制以后再膨胀。上限分架构：
arm64 是 `MAX_SIZE`（默认 `12000000` 字节，约 11.4 MiB），amd64 多带一套汇编实现，
用 `MAX_SIZE_AMD64`（默认 `14000000` 字节，约 13.4 MiB）。
Makefile 使用 `-s -w` 去掉调试信息和符号表，并用 `nethttpomithttp2` 构建标签控制体积。
工具链支持 `GOEXPERIMENT=nojsonv2` 时使用该选项，其他版本按工具链默认行为构建。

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
  contacts/         通讯录查询、SQLite 存储与号码补全
  localguard/       跨进程文件锁
  schedule/         定时任务：plist / systemd unit / crontab / 任务计划 XML
                    的生成与装卸（逻辑跨平台可测，外部命令按平台接线）
  runstore/         自动签到的本地记录库：执行记录与暂停规则（SQLite，按账号摘要隔离）
  workday/          节假日判断与随机签到时刻规划
  notify/           Telegram / 飞书 / 钉钉通知
  clock/            「时:分」时刻解析与比较
  geo/              测地线距离、圆内随机取点与校验
  mcp/              MCP 服务：JSON-RPC 协议层与暴露给大模型的签到工具
  web/              本机网页面板：net/http 服务与嵌入界面
  textscan/         轻量文本扫描（查参数、抠属性），不依赖正则
  log/              日志输出（标准输出 + ~/.com.qmc.cli/sign.log）
  taskid/           工具的统一标识：任务名、短名、日志目录名
  netguard/         单元测试用的网络挡板（测试期间禁止访问外网）
```

| 包 | 职责 |
| --- | --- |
| `cmd/qmc` | CLI 入口：参数解析与子命令分发 |
| `internal/cli` | `doctor` / `status` / `notify-test` / `login` / `checkin` / `list` / `configs` |
| `internal/flow` | 场次判定、提交与重试、`qmc att auto` 主流程编排 |
| `internal/api` | 协议常量、AES / RSA / 签名、HTTP 客户端、资料与签到记录模型 |
| `internal/auth` | 账号密码登录、seal 登录链、国密封装 |
| `internal/config` | `.env` 读写（自动保持 600 权限）与配置项清单 |
| `internal/contacts` | 通讯录查询、SQLite 存储与号码补全 |
| `internal/localguard` | 配置写入、签到与补卡使用的跨进程文件锁 |
| `internal/schedule` | 定时任务：配置生成（plist / unit / crontab / XML）与各平台装卸 |
| `internal/runstore` | 自动签到的本地记录库：执行记录与暂停规则（SQLite，按账号摘要隔离） |
| `internal/workday` | 节假日判断、随机时刻规划 |
| `internal/notify` | Telegram / 飞书 / 钉钉通知 |
| `internal/clock` | 「时:分」时刻解析与比较 |
| `internal/geo` | 测地线距离、圆内随机取点与合法性校验 |
| `internal/mcp` | MCP 服务与暴露给大模型的签到工具 |
| `internal/web` | `web-serve` 本机网页面板：路由、嵌入界面、组织架构与定时任务展示 |
| `internal/textscan` | 查 URL 参数、抠 HTML 属性值的轻量扫描 |
| `internal/log` | 日志输出（标准输出 + `~/.com.qmc.cli/sign.log`） |
| `internal/taskid` | 工具的统一标识：任务名、短名与日志目录名 |
| `internal/netguard` | 单元测试用的网络挡板 |
| `*_test.go` | 单元测试，按包分文件 |
| `Makefile` | 构建脚本：交叉编译、部署、检查 |

## 部署到定时任务

源码在 worktree，二进制部署在 `~/Projects/python/test`；
`.env` 在 `~/.config/qmc/.env`，日志在 `~/.com.qmc.cli`。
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

## 文档

- [`docs/使用说明.md`](docs/使用说明.md) —— 使用手册：安装、配置、日常使用、排障，
  第 7 节是子命令速查表。
- [`docs/量子密信接口文档.md`](docs/量子密信接口文档.md) —— 接口与协议记录：
  域名、鉴权体系、登录链、考勤接口字段与加密方式，附实测结论。

## 开发约定

- 凭据只写 `.env`，代码、文档、定时任务配置里不出现真实值。
- `.env` 权限保持 `600`。
- 改完先跑 `gofmt -l .`、`go vet ./...`、`go test ./...`，保留 Go 默认的包间并行。
  要重跑全部用例，用 `go test -count=1 ./...` 或 `make test`，构建缓存仍可复用。
- 会获取签到锁的测试包在 `TestMain` 中用 `netguard.RunIsolated(m.Run)` 禁止外网并分配独立临时目录。
  验证同一账号跨进程互斥时，子进程要继承父进程的临时目录和用户主目录。
- 单元测试不许联网：`internal/netguard` 在 `TestMain` 里把 `http.DefaultTransport`
  换成挡板，指向外网的请求立刻失败（回环地址放行，httptest 还能用）。
  要发请求的地方用接口注入（`flow.CheckinClient`），测试传假实现。
- 单元测试不许依赖真实时间：判定场次这类逻辑把时刻当参数传
  （`flow.CheckinOptions.Now`），别直接用 `time.Now()`，
  否则换个时区或换个钟点跑就挂。
- 手动验证用 `--dry-run` 避免提交签到；`RANDOM_START_ENABLED=0` 仅取消等待，不能阻止提交。`auto --dry-run` 仍可能发通知。
- macOS 原生调度与文件锁测试在本机执行，CI 不强制（GitHub 托管 macOS arm64 runner
  排队易超时被取消，工作流只在手动触发时跑该 job）：

  ```sh
  go test -count=1 -race ./internal/localguard ./internal/schedule
  ```
