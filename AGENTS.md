# 项目约定

本项目是纯 Go 实现（模块 `qmc-attendance`），编译产物是单个二进制 `qmc`。

## 敏感信息

本项目涉及真实凭据与个人信息，遵守以下规则：

- **凭据只写在 `.env`**，程序通过 `internal/config` 自带的解析器读取，禁止在 `.go`、`.plist`、`.md` 中硬编码或注释掉真实值。
- **`.env` 权限保持 600**（`internal/config` 的 `SaveEnv()` 会自动 chmod）；`.gitignore` 已排除 `.env` 与 `.env.local`；`.env.example` 只写占位符。
- **文档不含真实凭据**。密钥、Token、Chat ID 一律写 `<your-xxx>` 占位符。
- **文档截图必须脱敏**。量子密信截图会带出员工姓名、考勤组编号、精确地址、公司名、群聊名与群成员提示，插入文档前要遮盖；功能界面（签到按钮、工作台入口、导航栏）保留。
- **不保留含凭据的中间产物**，包括导出的解包目录、日志与抓包文件副本。
- **测试数据用虚构的**：单元测试里的姓名、部门、地址、考勤组编号都用假的
  （例如「张三」「技术部」「示例园区」），别把真实员工信息写进仓库。
- **报错信息不能带凭据**：`.env` 解析失败只报「文件路径 + 行号 + 非法字符」，
  不要回显文件内容（godotenv 的老行为会把整份 .env 打进日志）。
- 若真实凭据曾进入 Git 历史，仅删除文件不够，**必须轮换（rotate）对应 Token**。
- **OA 与考勤是两套凭据**：OA（办公）子应用有自己的 token（`.env` 里的 `QMC_OA_TOKEN`），
  与 `QMC_ATTENDANCE_TOKEN` 不能混用（client_id、有效期都不同）。
  程序默认**不写** OA 凭据（现场换一枚、只在内存里用），OA 查询也不改考勤登录态。

## 定时任务

- 后端按平台自动选，四个后端共用一套子命令（install / uninstall / status / print）：
  macOS → launchd，Linux → systemd 用户级 timer（没有 systemd 就退回 crontab），
  Windows → 任务计划程序，其它 POSIX → crontab。用 `schedule.BackendName()` 拿本机后端名。
- launchd 配置在 `com.qmc.cli.plist`，安装到 `~/Library/LaunchAgents/`；
  systemd 单元在 `~/.config/systemd/user/qmc-cli.{service,timer}`；
  crontab 里本工具的任务被 `# >>> qmc-cli >>>` / `# <<< qmc-cli <<<` 包着，装卸只动这一段。
- **改任务标识时要把旧标识清掉**：`internal/schedule/legacy.go` 记着改名前的旧标识，
  装卸时会顺手卸载并删除它们。新旧两个任务同时挂着的话，一天会打两次卡。
  旧标识带个人前缀，所以 launchd 那份只记结尾（`legacyLabelSuffixes`），
  按模式去认旧任务；Windows 那份靠列任务名再按结尾挑。
- **标识只有一处定义**：在 `internal/taskid`（`Label` / `Short` / `LogDirName`）。
  launchd 任务名、Windows 任务名、systemd unit 名、crontab 块标记、
  日志目录 `~/.com.qmc.cli` 都从它来，别处不要另抄一份。
- 改动触发时刻后要重新加载：launchd 用 `launchctl bootout` + `bootstrap`，
  systemd 用 `systemctl --user daemon-reload` + `enable --now`，
  或者直接重跑 `qmc schedule install`（各后端都会先卸载再装）。
- 触发时刻填的是**唤醒时刻**，实际签到时间由 `internal/workday` 的 `Plan()` 在随机窗口内决定。唤醒时刻可以比窗口起点早（当前上班 08:15 唤醒 / 08:05–08:20 随机），但提前量不能超过 `WINDOW_LEAD_SECONDS`（默认 600 秒）。超了会被当成「不是这一轮」而立即执行，随机延迟失效。
- 窗口常量写在 `.env`，改窗口无需重载定时任务。
- plist 有三份需保持一致：工作区（版本源）、`~/Library/LaunchAgents/`（生效）、部署目录
  （`make install` 的 `DEPLOY_DIR`，默认 `$(HOME)/Projects/python/test`）。
- 部署目录里只放编译产物 `qmc`，源码在 worktree；改完代码用 `make install`（编译到部署目录）或 `make deploy`（顺带重装定时任务）。
  `.env` 不在部署目录：它固定在 `~/.config/qmc/.env`（Windows 是 `C:\Users\<用户>\.config\qmc\.env`）。
- PATH 里的 `qmc` 是指向部署目录二进制的符号链接（`make link` 建到 `~/.local/bin`）。
  不要往 PATH 里装同名的 `qmc`（旧的 Python 包 `qmc-attendance` 已卸载），
  否则敲 `qmc` 会跑到别的实现上，参数跟文档对不上。用 `qmc version` 的 commit 号确认版本。

## 代码结构

标准 Go 布局：`cmd/qmc` 只有入口（参数解析与子命令分发），业务代码全部放在 `internal/` 下，
按职责分包，**依赖单向向下，禁止反向引用与包间循环**。

| 包 | 职责 |
|---|---|
| `internal/cli` | 子命令实现（doctor / att status / att list / att request / notify-test / login / att checkin / configs） |
| `internal/mcp` | MCP 服务：JSON-RPC 协议层与暴露给大模型的签到工具 |
| `internal/flow` | 签到主流程：场次判定、提交重试、`auto` 编排 |
| `internal/api` | 协议常量、加密签名、HTTP 客户端、数据模型与解析 |
| `internal/auth` | 账号密码登录、seal 登录链换票、token 续期、国密 |
| `internal/config` | `.env` 读写（`Get()` / `Set()` / `SaveEnv()`）、配置项清单（`keys.go`）、内置默认值（`defaults.go`） |
| `internal/schedule` | 定时任务：配置生成（plist / unit / crontab / XML）与各平台装卸 |
| `internal/runstore` | 自动签到的本地记录库（`.env` 旁 `runs.data`）：执行记录与暂停规则，按账号摘要隔离 |
| `internal/workday` | 节假日判断与随机时刻规划 |
| `internal/notify` | Telegram 通知 |
| `internal/clock` | 「时:分」时刻解析与比较 |
| `internal/geo` | 测地线距离、圆内随机取点 |
| `internal/textscan` | 轻量文本扫描：查 URL 参数、抠 HTML 属性 |
| `internal/log` | 日志输出 |
| `internal/taskid` | 工具的统一标识（任务名、短名、日志目录名），依赖图的最底层 |
| `internal/netguard` | 单元测试用的网络挡板：禁止测试访问外网 |

约定：

- **一个文件一个主题**，文件名不加序号（不要 `xxx2.go`），也不起 `extras` / `misc` 这类杂物袋名字。新增功能先想清楚归属哪个包哪个文件，拆不动再新建文件。
- **跨包只用导出标识符**，需要跨包调用的类型、函数、字段一律首字母大写。包内私有的辅助函数保持小写。
- 包之间不要互相 import 形成环：`taskid` 只依赖标准库，是最底层；
  `api` / `geo` / `clock` / `log` / `textscan` 是叶子包，只依赖标准库与 `taskid`；
  `config` 只依赖 `api` 的常量与 `taskid`；上层包（`flow` / `cli`）可以向下依赖，反向不行。
- 协议常量（域名、路径、加密参数）集中在 `internal/api/protocol.go`；所有 HTTP 请求统一走 `internal/api/http.go` 的客户端。
- 选点与随机取点统一用 `internal/api` 的 `ResolvePlace()` / `internal/geo` 的 `RandomPointInCircle()`，不要另写一份实现。
- **坐标由服务端给，用户不填经纬度**：考勤点靠名称选（`.env` 的 `QMC_PLACE_NAME`
  或 `qmc att checkin --at`），圆心与允许半径从 `groupPlaceList[]` 里取；
  `clock/query` 的 lng/lat 固定传 0（服务端查询时不校验它们）。
- 场次判定（是否该打、是否已打）统一走 `internal/flow` 的 `DecideSlot()`，判重逻辑只有这一处；提交与重试在 `internal/flow/submit.go`，主流程在 `internal/flow/autoflow.go`。
- **手动签到的流程写在 `internal/flow/checkin.go`**：CLI 的 `qmc att checkin` 与 MCP 的
  `qmc_att_checkin` 工具都调 `flow.Checkin()`，选点、判场次、取点、提交只有这一份实现。
  失败原因用 `ErrNoLocations` / `ErrNoPlace` / `ErrNoSlot` 区分，措辞由调用方决定。
- **MCP 服务的标准输出只能有协议消息**：`qmc mcp-serve` 启动时要
  `log.SetOutput(os.Stderr)`，日志全走标准错误。
- 凭据续期顺序统一在 `internal/auth` 的 `EnsureToken()`；**账号密码是唯一的登录路径**：
  密码登录在 `internal/auth/password_login.go`，拿到 CAS 票据后由 `internal/auth/sso.go`
  的 seal 登录链换考勤 token。票据只在内存里现取现用，不落盘；
  App 沙盒、抓包文件、短信验证码都不涉及。
- **一条凭据都没有时统一报「未登录」**：`internal/auth` 用 `ErrNotLoggedIn` 表示这种情况
  （`ssoError` 通过 `Unwrap()` 带上原因），`internal/cli` 统一由 `printNotLoggedIn()` /
  `printFetchFailure()` 打印「未登录：<原因>」并给出 `qmc login` 的下一步。
  别在别处自己拼「token 无效」之类的话，用户只需要知道「去登录」。
- `.env` 的读写只走 `internal/config`（`Get()` / `Set()` / `SaveEnv()`），不要自己拼文件，保证权限始终是 600。
- `.env` 里允许出现的配置项只在 `internal/config/keys.go` 的 `AllowedKeys` 里登记一处：
  程序要读的新配置项必须先登记，`qmc configs` 的展示与 `--set` 都以它为准。
- **程序内置的默认值只在 `internal/config/defaults.go` 定义一处**：`.env` 里没写、写空值、
  或者写坏了不能解析，都用这里的值。别在别的包里再抄一份时间或数字当兜底。
- `.env` 的位置固定在 `internal/config/projectdir.go`：用户主目录下的 `.config/qmc/.env`
  （Windows 是 `C:\Users\<用户>\.config\qmc\.env`），不管在哪个目录敲 `qmc` 都读这一份。
  `QMC_PROJECT_DIR` / `QMC_ENV_FILE` 可显式覆盖。改这个规则要同步改
  `internal/config/projectdir_test.go`。
- **定时任务的运行目录是程序所在目录**（`resolveProjectDir()`，符号链接会解析成真实路径），
  定时任务执行的就是那份二进制；`.env` 在固定位置，两处不是同一个目录，
  所以 `internal/schedule` 的 `checkRuntimeDir()` 要分别检查二进制与 `cfg.EnvFile`。
- **生产代码不要引入正则**：`.env` 解析在 `internal/config/dotenv.go`，文本扫描在 `internal/textscan`；
  `regexp` 会把 `regexp/syntax` 拖进二进制（实测约 250 KB）。改这两处前先看
  `internal/config/dotenv_test.go` 和 `internal/textscan/textscan_test.go`，它们拿旧实现当基准做差分比对。
- **改解析器必须跑差分 fuzz**：`make fuzz` 会用随机输入把新实现和旧实现（godotenv / 正则）
  逐条对拍。差分基准是 `github.com/joho/godotenv`，只在测试里出现，不进二进制。
  fuzz 找到的分歧会写进 `testdata/fuzz/`，那是回归种子，别删。
- **OA 平台（办公）只做只读**：接口与解析在 `internal/api/oa.go`，
  授权在 `internal/auth/oa.go`，命令在 `internal/cli/oa.go`。
  `OAClient` 内部有只读白名单（`oaReadOnlyPaths`），
  提交、审批、撤回、标已读、附件下载这些接口一律不接；假期余额也不推断。
- 平台专属实现用构建标签隔离，不要在通用文件里直接调 `launchctl` / `systemctl` /
  `crontab` / `schtasks` 这类只存在于某个系统的命令。`internal/schedule` 的分法是：
  **逻辑**（生成配置 + 装卸流程）写在没有构建标签的文件里
  （`launchd.go` / `systemd.go` / `cron.go` / `schtasks.go`），
  **接线**（实际执行外部命令的那几行）放 `backend_darwin.go` / `backend_linux.go` /
  `backend_windows.go` / `backend_other.go` / `cron_unix.go`，用构建标签隔开。
- **外部命令要可注入**：后端结构体里存一个 `commandRunner` 字段
  （`func(args ...string) (int, string)`），生产环境注入真的 launchctl / systemctl /
  schtasks，测试里注入假的。这样四个平台的装卸流程在 macOS 上就能全部跑单测，
  不用为了测 Windows 而装 Windows。crontab 同理：抽成 `crontabStore` 接口，
  测试里用内存实现。
- 定时任务的后端选择在 `newBackend()`（各平台文件里各一份），
  不要在通用代码里写 `if runtime.GOOS == "darwin"` 去调平台专属函数。
- 单元测试跟着包走（`internal/config/config_test.go` / `internal/api/protocol_test.go` / `internal/flow/slot_test.go` …），被测文件在哪个包，测试就放哪个包。

## 验证

- 改完先 `gofmt -l .`、`go vet ./...`、`go test ./...`。
- **单元测试不许联网**：可能发请求的包（`api` / `auth` / `cli` / `flow` / `mcp` /
  `notify` / `workday` / `cmd/qmc`）在 `TestMain` 里装 `internal/netguard` 的挡板，
  指向外网的请求会立刻失败，回环地址放行（httptest 还能用）。
  流程里要发请求的地方用接口注入（`flow.CheckinClient`），测试传假实现。
- **单元测试不许依赖真实时间**：判定场次这类逻辑要把时刻当参数传进去
  （`flow.CheckinOptions.Now`），别直接用 `time.Now()`，
  否则换个时区或跑在不同钟点就会挂。
- 改到平台专属代码，再跑一遍交叉编译：`GOOS=linux go build ./... && GOOS=windows go build ./...`。
  Linux 的 cron 后端可以在容器里真跑：`docker run --rm alpine:3.20 sh -c '...'`
  （Alpine 自带 busybox crontab）。systemd 的 unit 文件用 `systemd-analyze verify` 校验语法。
- 改完构建相关的东西，跑一次 `make size-check`：二进制超过 `MAX_SIZE`（arm64 默认 12 MB，amd64 用 `MAX_SIZE_AMD64` 默认 14 MB）会直接失败；
  Makefile 默认带 `GOEXPERIMENT=nojsonv2`（`encoding/json` 换回 v1 实现，省 400 多 KB）。
- **CI 在 `.github/workflows/build.yml`**：交叉编译 darwin / linux / windows × amd64 / arm64
  六个平台，每个平台一个 artifact，打 `v*` 标签时额外发 GitHub Release。
  产物体积上限按架构分（`MAX_SIZE` 给 arm64，`MAX_SIZE_AMD64` 给 amd64，都定义在 Makefile），
  改构建流程或体积预算时，工作流和 Makefile 要一起改。
- **工作流里不写凭据**：CI 只编译和测，不需要 `.env`，也不要把真实 token 写进 workflow。
- 跑签到流程用 `RANDOM_START_ENABLED=0` 或 `--no-delay` 跳过随机等待，避免测试时干等；调试用 `--dry-run`。
- **手动运行会真实签到**，注意当天是否已签到：
  `qmc att auto` / `qmc att checkin` 不带 `--dry-run` 会真的提交考勤记录。
  要验证命令能不能跑，只跑只读命令（`qmc doctor` / `qmc att status` / `qmc att list`）
  或加 `--dry-run`（`qmc att auto` / `qmc att checkin`）；
  `qmc notify-test` 会真发 Telegram，`qmc login` 连续失败可能锁定账号，这两个别用来做冒烟测试。
