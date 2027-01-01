# 量子密信 命令行工具：MCP 使用说明

本文写给两类读者：把 `qmc` 接进大模型客户端（Claude Desktop、Cursor、
Teleagent、WorkBuddy 这类支持 MCP 的客户端）的人，以及想搞清楚
「接进去之后到底能问模型哪些问题」的同事。

目录：

1. [这是什么，什么时候用 MCP](#1-这是什么什么时候用-mcp)
2. [接入方式](#2-接入方式)
3. [工具总表](#3-工具总表)
4. [工具详解](#4-工具详解)
5. [通讯录查询场景](#5-通讯录查询场景重点)
6. [签到场景](#6-签到场景)
7. [配置场景](#7-配置场景)
8. [安全与隐私](#8-安全与隐私)
9. [常见报错怎么理解](#9-常见报错怎么理解)
10. [速查表](#10-速查表)

---

## 1. 这是什么，什么时候用 MCP

### 1.1 MCP 模式是什么

`qmc mcp-serve` 把这个命令行工具的能力包成一个 **MCP 服务**（Model Context
Protocol），跑在标准输入输出（stdio）上。客户端启动一个 `qmc mcp-serve`
子进程，通过 JSON-RPC 跟它说话；模型看到的是 7 个「工具」，每个工具对应
命令行里的一个动作：登录、看今天的签到状态、签到、列考勤点、读写配置、
查通讯录、查考勤历史。

服务读的是**同一份 `.env`**（固定在 `~/.config/qmc/.env`，Windows 是
`C:\Users\<用户>\.config\qmc\.env`），所以不管客户端在哪个目录把进程拉起来，
登录态、考勤点、通知配置都是同一份。token 过期时程序会自己用 `.env` 里的
账号密码续期，不需要模型插手。

它的价值在于：**不用记命令、不用记参数名**。你只要用大白话问「今天上班卡打了没」，
模型自己挑工具、填参数、把返回翻译成人话。命令行里要敲
`qmc att checkin --at 公司总部 --dry-run`，在对话里就是一句「先演练一下在
公司总部签到」。

### 1.2 CLI 与 MCP 怎么选

| 场景 | 用 CLI | 用 MCP |
|---|---|---|
| 定时任务、脚本、CI | ✅ 唯一选择，`qmc att auto` 就是给定时任务调的 | ❌ 不适合，进程要有人说话 |
| 想把密码留在终端里，不进对话记录 | ✅ `qmc login --pass-stdin` | ⚠️ `qmc_login` 的密码会出现在对话记录里 |
| 只想查一条命令的输出、给脚本消费 | ✅ `qmc att status --json`、`qmc contacts --json` | ❌ 多绕一层 |
| 忘了参数名、忘了有哪些考勤点 | ❌ 得翻文档 | ✅ 直接问，模型自己列 |
| 一次要串好几步（看状态 → 演练 → 真签） | ✅ 但要自己敲三遍 | ✅ 一句话说清，模型按顺序调 |
| 要精确控制每一次请求、看得见每个字节 | ✅ | ❌ 中间隔了一层模型 |
| 查通讯录里「这个号码是谁」 | ✅ `qmc contacts --lookup-phone` | ✅ 口语问一句更省事 |

一句话：**定时任务和脚本用 CLI，日常问答用 MCP**。两者操作的是同一份
`.env` 和同一个 `contacts.data`，随时可以混着用。

---

## 2. 接入方式

### 2.1 启动命令

```bash
qmc mcp-serve
```

- 传输：**stdio**，一行一条 JSON 消息（JSON-RPC 2.0）。
- **标准输出只放协议消息**，所有日志都走标准错误（`qmc mcp-serve` 启动时
  会把日志重定向到 stderr）。所以在客户端里看到 stderr 有输出是正常的，
  那是过程日志，不是协议数据。
- 输入关闭（EOF）时服务正常退出。
- 想看更细的过程日志加 `--verbose`。
- 想给模型只读能力就加 `--read-only`。该模式只用现有考勤 token，不自动登录或续期；失效时需在外部运行 `qmc login`。这时只注册 `qmc_att_status`、
  `qmc_att_list`、`qmc_att_history` 和 `qmc_contacts`；`qmc_login`、`qmc_att_checkin` 和
  `qmc_configs` 不在工具清单里。客户端就算直接发写工具的 `tools/call`，
  服务也会返回 `isError: true`，例如：

  ```text
  只读模式下不支持工具 qmc_att_checkin，服务以 --read-only 启动。
  ```

  `qmc_contacts` 仍可查询，但 `refresh: true` 会明确报
  「只读模式不支持刷新联系人（refresh），请不带 refresh 重试。」
  这比在客户端里只挑选允许的工具更可靠：拒绝发生在 server 侧，
  不依赖客户端的权限控制。

### 2.2 客户端配置（可直接粘贴）

最简的一份，`qmc` 已经在 `PATH` 里：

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

`qmc` 不在 `PATH` 里、或者想显式指定 `.env` 的位置：

```json
{
  "mcpServers": {
    "qmc": {
      "command": "/path/to/qmc",
      "args": ["mcp-serve"],
      "env": {
        "QMC_ENV_FILE": "/path/to/.env"
      }
    }
  }
}
```

- `command` 填 `qmc` 的绝对路径时最稳（客户端的工作目录不一定是你的 shell 目录）。
- `QMC_ENV_FILE` 直接点名 `.env` 文件；`QMC_PROJECT_DIR` 则是指定运行目录、
  `.env` 默认跟着它走。两个都不给就用固定位置 `~/.config/qmc/.env`。
- 不要往 `PATH` 里装同名的 `qmc`（旧的 Python 包 `qmc-attendance` 已卸载），
  否则客户端拉起来的可能是别的实现，参数跟本文对不上。用 `qmc version` 的
  commit 号确认版本。
- 可以让同一个客户端同时接完整模式和只读模式：

  ```json
  {
    "mcpServers": {
      "qmc-full": {
        "command": "qmc",
        "args": ["mcp-serve"]
      },
      "qmc-read-only": {
        "command": "qmc",
        "args": ["mcp-serve", "--read-only"]
      }
    }
  }
  ```

### 2.3 一段完整的 JSON-RPC 交互

老协议（`2025-06-18` / `2025-11-25`）走 `initialize` 握手，顺序是
`initialize` → `notifications/initialized` → `tools/list` → `tools/call`。
下面每一行都是一条独立的消息（真实传输时每条一行）。

**① 客户端 → 服务：`initialize`**

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"示例客户端","version":"1.0.0"}}}
```

**② 服务 → 客户端：握手响应**

```json
{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{"listChanged":false}},"serverInfo":{"name":"qmc","version":"1.7.3"},"instructions":"量子密信命令行工具的工具集。\n签到走账号密码登录，凭据存在 .env（权限 600）里，token 过期时程序自己续期。\nqmc_att_checkin 会真的提交考勤记录，执行前最好先问用户一句；\n只想看会打在哪就把 dry_run 设成 true。\n工具结果里不会回显密码与 token。"}}
```

`instructions` 是服务自带的说明，客户端通常会把它塞进模型的上下文里。

**③ 客户端 → 服务：`notifications/initialized`（通知，没有 `id`，服务不回响应）**

```json
{"jsonrpc":"2.0","method":"notifications/initialized"}
```

**④ 客户端 → 服务：`tools/list`**

```json
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
```

**⑤ 服务 → 客户端：工具清单（7 个工具，这里列出 2 个，结构都一样）**

```json
{
  "jsonrpc": "2.0",
  "id": 2,
  "result": {
    "tools": [
      {
        "name": "qmc_att_status",
        "description": "看今天的签到记录、当前该打哪个场次，以及凭据是否可用。只读，不会签到。",
        "inputSchema": {
          "type": "object",
          "properties": {}
        }
      },
      {
        "name": "qmc_contacts",
        "description": "查询本地联系人。不带参数给部门树；给 department 看某个部门的人；给 search 按姓名、手机号或用户 id 搜人；给 lookup_phone 按完整手机号精确反查联系人（与 search、department 互斥，结果里的 found 说明有没有命中）。手机号默认打码，show_phone 为 true 才给完整的。refresh 为真时重新登录并刷新；配置本人联系人 id 时，show_phone 为真会按需查询并保存缺失号码。",
        "inputSchema": {
          "type": "object",
          "properties": {
            "department": {
              "type": "string",
              "description": "部门名或部门 id，给了解决这个部门的人；模糊匹配到多个部门时只返回候选列表"
            },
            "search": {
              "type": "string",
              "description": "按姓名、手机号或用户 id 搜人的关键字"
            },
            "lookup_phone": {
              "type": "string",
              "description": "精确匹配完整手机号，与 search、department 互斥；命中与否都会给 found 标记"
            },
            "recursive": {
              "type": "boolean",
              "description": "配合 department：把子部门的人也算进来，默认 false"
            },
            "refresh": {
              "type": "boolean",
              "description": "先重新登录并整表重建联系人数据，再查询；会真的发请求，默认 false"
            },
            "show_phone": {
              "type": "boolean",
              "description": "返回完整手机号；默认打码成 138****0000"
            }
          }
        }
      }
    ]
  }
}
```

完整清单是 `qmc_login`、`qmc_att_status`、`qmc_att_checkin`、
`qmc_att_list`、`qmc_att_history`、`qmc_configs`、`qmc_contacts`，每个的 `inputSchema`
见[第 4 节](#4-工具详解)。**7 个工具的参数都可省略**，没有一个是 `required`。

**⑥ 客户端 → 服务：`tools/call`**

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"qmc_att_status","arguments":{}}}
```

**⑦ 服务 → 客户端：工具结果**

```json
{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"用户：张三\n今天：工作日\n  上班卡 08:12 正常 · 示例园区 A 座\n  下班卡 - 未签到\n当前该打：下班卡（需要打下班卡）"}],"isError":false}}
```

结果的结构是固定的：`result.content[0].text` 是一段文本，`result.isError`
是布尔值。

- `qmc_login` / `qmc_att_status` / `qmc_att_checkin` / `qmc_att_list` /
  `qmc_configs` 的 `text` 是**给人看的多行文本**；
- `qmc_contacts` 的 `text` 是**一段 JSON 字符串**（需要再解析一层），
  键名稳定，详见[第 5 节](#5-通讯录查询场景重点)。
- `qmc_contacts` 的 `text` 展开后，键全部常驻：`mode`、`counts`、`refreshed`、
  `refresh`、`matchKind`、`department`、`matches`、`tree`、`people`。
  只有 `lookup_phone` 模式会额外带 `found`，未命中时再带一句 `hint`
  （「未找到该手机号对应的联系人」）。其它模式下没有这两个键。

`isError` 为 `true` 时，`text` 里是错误说明（给模型看的自然语言，
不是错误码），模型应该把下一步该做什么告诉用户，而不是原样甩出去。

### 2.4 MCP 协议版本与传输细节

- 支持的协议版本（从新到旧）：`2026-07-28`、`2025-11-25`、`2025-06-18`。
- `2025-11-25` 及更早：走 `initialize` 握手，版本在 `params.protocolVersion` 里。
- `2026-07-28`：无状态模式，没有握手，协议版本放在每个请求的 `_meta` 里
  （顶层 `_meta` 或 `params._meta` 都认），也可以用 `server/discover` 做服务发现。
  这个版本的响应会多带 `resultType: "complete"` 和 `_meta` 里的
  `io.modelcontextprotocol/serverInfo`。
- 给了不支持的版本会回 JSON-RPC 错误 `-32600`「不支持的协议版本」。
- 不支持的方法回 `-32601`；`tools/call` 缺工具名或参数不是合法 JSON 回 `-32602`。
- 通知（没有 `id`）不会收到响应。
- 解析不了的行会回一条 `-32700` 错误，然后继续读下一行，服务不会因此退出。

---

## 3. 工具总表

| 工具名 | 一句话用途 | 主要参数 | 是否只读 |
|---|---|---|---|
| `qmc_login` | 用手机号 + 密码登录，把考勤 token 写进 `.env` | `phone`、`password` | ❌ 会写 `.env`，还会顺手同步一次通讯录并自动维护本人联系人 ID |
| `qmc_att_status` | 今天的签到记录、当前该打哪个场次、凭据是否可用 | 无 | ✅ 只读（会查询考勤；仅普通模式可能自动续期） |
| `qmc_att_checkin` | 在考勤点签到 | `place`、`dry_run` | ❌ 会真的提交考勤记录，除非 `dry_run: true` |
| `qmc_att_list` | 列出可签到的考勤点（名称、中心经纬度、允许半径） | 无 | ✅ 只读 |
| `qmc_att_history` | 按日查最近考勤，含实际打卡、状态和工时 | `days` | ✅ 只读 |
| `qmc_configs` | 看 `.env` 里的配置项；给了 `key` + `value` 就改一项；`key` + `clear: true` 显式删除 | `key`、`value`、`clear` | ⚠️ 不带参数只读；**带 `value` 或 `clear: true` 时会写 `.env`** |
| `qmc_contacts` | 查通讯录：部门树、某部门的人、搜人、按手机号精确反查 | `department`、`search`、`lookup_phone`、`recursive`、`refresh`、`show_phone` | ⚠️ 默认只查本地；**`refresh: true` 会重新登录并整表重建联系人**，普通模式下 `show_phone: true` 可按需查询并保存缺失号码 |

「是否只读」与工具定义里 `annotations.readOnlyHint` 的口径一致：
`qmc_att_status`、`qmc_att_list`、`qmc_att_history` 和 `qmc_contacts` 为 `true`，
其余为 `false`。`qmc_configs` 虽然不带参数时只读，但工具级提示按写工具算；
`qmc_contacts` 的 `refresh` 不单独标。`--read-only` 模式只注册前述四个
`readOnlyHint: true` 的工具。

「会改东西」的四类要记住：

- `qmc_login` —— 写 `.env`（手机号、密码、token），并同步通讯录。
- `qmc_att_checkin` —— 提交考勤记录（`dry_run: true` 时不提交）。
- `qmc_configs` —— 同时给了 `key` 与 `value` 时写 `.env`；`clear: true` 显式删键。
- `qmc_contacts` 的 `refresh: true` —— 重新登录 + 整表重建联系人数据，发真实请求。

---

## 4. 工具详解

### 4.1 `qmc_login`

**用途**：用账号密码走一遍登录链，拿到考勤 token 并写进 `.env`。
之后 `qmc_att_status` / `qmc_att_checkin` / `qmc_att_list` /
`qmc_contacts` 都能用。登录成功时会顺手把组织信息与通讯录同步一遍。

**参数**

| 参数名 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `phone` | string | `.env` 里的 `QMC_PHONE` | 登录用的手机号 |
| `password` | string | `.env` 里的 `QMC_PASSWORD` | 登录密码 |

两个都可省略；只给一个时，另一个从 `.env` 里补。返回文本里**不回显密码与 token**。

**范例 1：把手机号和密码直接给模型**

**用户问**：帮我登录一下，手机号 17700000000，密码是 <your-password>

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 10,
  "method": "tools/call",
  "params": {
    "name": "qmc_login",
    "arguments": {
      "phone": "17700000000",
      "password": "<your-password>"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 10,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "已登录，账号密码与考勤 token 已保存。"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：登录成功了。账号密码和考勤 token
都已经写进 `~/.config/qmc/.env`。现在可以查签到状态、
查考勤点、查通讯录了。顺带提醒一句：你刚才在对话里发了密码，这条记录里能翻到，
介意的话下次改在终端里跑 `qmc login --pass-stdin`。

**范例 2：什么都不给，用 `.env` 里已有的凭据**

**用户问**：token 好像过期了，你帮我重新登录一下

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 11,
  "method": "tools/call",
  "params": {
    "name": "qmc_login",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 11,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "已登录，账号密码与考勤 token 已保存。"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：已经用 `.env` 里存的账号 重新登录过了，新的考勤
token 写回 `~/.config/qmc/.env`。凭据现在可用。

**范例 3：密码错了**

**用户问**：登录试试，手机号 17700000000，密码 <your-wrong-password>

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 12,
  "method": "tools/call",
  "params": {
    "name": "qmc_login",
    "arguments": {
      "phone": "17700000000",
      "password": "<your-wrong-password>"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 12,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "登录失败，请核对密码"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：没登录上，服务端说账号或密码不对。常见原因是复制密码时带进了
空格或者换行。麻烦你核对一下再给我一次；或者你自己在终端里跑
`qmc login --user 17700000000 --pass-stdin`，这样密码不会经过对话。

**注意事项与坑**

- **密码会出现在对话记录里**。工具 description 里就写明了这一点。介意的话
  让用户自己在终端跑 `qmc login --pass-stdin`（提示输入密码，不回显）。
- **登录成功才写 `.env`**：失败时不会把错的密码留在文件里，
  否则定时任务会一直拿这个错密码去续期。
- 登录会顺手同步一次通讯录；同步失败不影响登录，但查询时会明确报错。
- 登录成功但联系人同步失败时会单独提示，凭据仍保存。
- 两个参数都没给、`.env` 里也没有凭据时报：
  「还缺登录凭据：请给出手机号与密码，或让用户在 `.env` 里填好 `QMC_PHONE`
  与 `QMC_PASSWORD`。」
- 连续多次失败可能锁定账号，别拿它做冒烟测试。

### 4.2 `qmc_att_status`

**用途**：看今天的签到记录、当前该打哪个场次，顺带确认凭据是否可用。
**只读，不会签到。**

> 注意：这个工具的「今日还需要签到」结论只按考勤记录判断，不认法定节假日；
> 命令行 `qmc att status` 已经会认节假日与休息日。两处口径暂时不一致，
> 节假日请以命令行输出为准。
>
> 另外，服务端今天一条记录都没返回时，这个工具会先写「今天还没有签到记录」，
> 再写一句「今日已全部完成。」——命令行在同一情况下给的是中性的「今日暂无打卡记录。」。
> 三个入口（命令行 / MCP / Web）的口径对照见
> [`docs/使用说明.md`](使用说明.md) 的「三个入口的口径不一样」。
>
> 这个工具只读考勤，与通知配置无关：通知渠道没配好时它照常查考勤；
> 「配置不可用就不发任何请求」只针对命令行的 `qmc notify-test`。

**参数**：无。`arguments` 传 `{}` 就行。

**范例 1：早上问今天打了没**

**用户问**：今天上班卡打了没？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 20,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_status",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 20,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "用户：张三\n今天：工作日\n  上班卡 08:12 正常 · 示例园区 A 座\n  下班卡 - 未签到\n今日还需要签到（下班未签）。\n当前该打：下班卡（需要打下班卡）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：今天上班卡已经打了，08:12，状态正常，地点是示例园区 A 座。
下班卡还没打，现在这个点正好在下班卡时段里，需要打的话我可以帮你演练一下
再真签。

**范例 2：晚上忘了打卡，问现在还能不能补**

**用户问**：我今天下班好像忘了打卡，现在还能补吗

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 21,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_status",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 21,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "用户：张三\n今天：工作日\n  上班卡 08:12 正常 · 示例园区 A 座\n  下班卡 19:40 正常 · 示例园区 A 座\n现在不该签到：今日上班卡已打过（08:12 正常），跳过"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：不用补了 —— 下班卡 19:40 已经打上了，状态正常，地点示例园区 A 座。
今天两个场次都齐了。

**范例 3：凭据坏了**

**用户问**：帮我看看考勤状态

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 22,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_status",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 22,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "拿不到可用的考勤 token: 没有可用的登录凭据（.env 里需要 QMC_PHONE 与 QMC_PASSWORD）"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：查不了，现在没有可用的登录凭据 —— `.env` 里既没有可用的考勤
token，也没有 `QMC_PHONE` / `QMC_PASSWORD` 可以拿去续期。下一步是登录：
你可以在终端跑 `qmc login --pass-stdin`（密码不进对话），或者把手机号和
密码给我，我用 `qmc_login` 登录。

**注意事项与坑**

- 只读，但**会发一次查询请求**；token 不可用时程序会自己用 `.env` 里的
  账号密码重新登录（可能因此更新 `.env` 里的 token）。
- 返回文本的格式固定：`用户：<名字>`、`今天：<工作日 / 休息日 / 节假日…>`、
  每条记录一行 `  <场次> <签到时间或 -> <状态>[ · <地址>]`，最后一行是
  `当前该打：<场次>（<原因>）` 或 `现在不该签到：<原因>`。
- 没打过的场次时间是 `-`，状态是「未签到」。
- 「当前该打」用的是自动流程的判定（会套上班卡截止时间、也会看今天打过没），
  和 `qmc_att_checkin` 自己的判定**不是同一套**，所以两边结论偶尔会不一致
  （见 [4.3](#43-qmc_att_checkin)）。
- 名字取自考勤接口的个人资料；资料里没有名字时退回手机号。

### 4.3 `qmc_att_checkin`

**用途**：在考勤点签到。**会真的提交考勤记录**，除非把 `dry_run` 设成 `true`。

**参数**

| 参数名 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `place` | string | `.env` 里的 `QMC_PLACE_NAME` | 考勤点名称，名字可以只写一部分 |
| `dry_run` | boolean | `false` | 只演练不提交 |

**范例 1：先演练（强烈建议的第一步）**

**用户问**：先别真签，演练一下在研发中心打卡会打在哪

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 30,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {
      "place": "研发中心",
      "dry_run": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 30,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "演练：张三 将会在 研发中心 签到（未提交）。\n  圆心：101.000000, 31.000000\n允许半径：300m，偏移半径：42.7m\n✅ 反查地址：示例园区 B 座\n  提交坐标：101.000312, 31.000187（偏移 42.7m）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：演练完了，**没有提交**。如果现在真签，会打在「研发中心」：
考勤点圆心在 101.000000, 31.000000，允许半径 300 米，这次随机取到的点离圆心
42.7 米，服务端反查回来的地址是示例园区 B 座，对得上。要我按这个真签吗？

**范例 2：真签（下班卡）**

**用户问**：行，真签吧

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 31,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {
      "place": "研发中心"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 31,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "张三 在 研发中心 签到成功。\n  圆心：101.000000, 31.000000\n允许半径：300m，偏移半径：18.3m\n✅ 反查地址：示例园区 B 座\n  提交坐标：101.000141, 31.000098（偏移 18.3m）\n  签到时间：19:52\n  状态：正常\n  签到地点：示例园区 B 座"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：签到成功。张三 19:52 在「研发中心」打了下班卡，状态正常，
服务端记的地点是示例园区 B 座，提交的坐标离考勤点圆心 18.3 米（允许 300 米）。

**范例 3：不指定考勤点，用 `.env` 里的默认点**

**用户问**：帮我打一下上班卡

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 32,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 32,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "张三 在 公司总部 签到成功。\n  圆心：100.000000, 30.000000\n允许半径：500m，偏移半径：63.5m\n✅ 反查地址：示例园区 A 座\n  提交坐标：100.000401, 30.000256（偏移 63.5m）\n  签到时间：08:16\n  状态：正常\n  签到地点：示例园区 A 座"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：上班卡打好了，08:16，状态正常。用的考勤点是 `.env` 里配的默认点
「公司总部」，服务端记的地点是示例园区 A 座。

**范例 4：名字写错 / 找不到考勤点**

**用户问**：在星海广场打个卡

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 33,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {
      "place": "星海广场"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 33,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "签到失败: 找不到考勤点"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：没签成，你的考勤组下没有叫「星海广场」的考勤点。要我先列一下
你能签的考勤点（`qmc_att_list`），你挑一个再说？

**注意事项与坑**

- **先 `dry_run: true` 预演，再真签**。演练不提交考勤记录、也不发通知。
- `dry_run` **不等于完全不发请求**：它照样会查今日状态、在考勤点半径内取点、
  拿坐标去服务端反查地址，只是不提交打卡。取点校验最多试 5 次。
- 名字匹配顺序：先精确匹配，再「包含」匹配。给了 `place` 就**只**按它找，
  找不到直接报「找不到考勤点」，**不会**退回 `.env` 里的默认点。
- 坐标由服务端给：圆心与允许半径来自考勤接口的考勤点列表，用户不填经纬度。
- 场次判定只看服务端下发的有效时段（接口没下发时用兜底时段
  07:00-09:30 / 08:30-17:30 / 17:30-23:59），**不套上班卡截止时间，
  也不看今天打过没**。所以「今天已经打过上班卡」时再调它仍会提交一次，
  服务端可能拒绝（限流）或覆盖记录。**先看 `qmc_att_status`。**
- 真签成功或失败都会发一条通知（按 `.env` 里配的渠道）；演练不发。
- 服务端明确拒绝后才重试，含首次提交最多 3 次。报「外勤」就往圆心收，
  报「N 秒内不能再次打卡」等 8 秒，其他明确拒绝等 5 秒。
  结果不明时只复查当天记录，仍无法确认时先用 `qmc_att_status` 核实。
- 不在任何场次有效时段时报：
  「签到失败: 现在不在任何场次的有效时段内：当前 06:30 不在任何场次的有效时段内」。
- 没有考勤点列表时报「签到失败: 接口没有返回考勤点列表」。

### 4.4 `qmc_att_list`

**用途**：列出可签到的考勤点，含名称、中心经纬度与允许半径。**只读。**

**参数**：无。

**范例 1：不知道有哪些点**

**用户问**：我能在哪打卡？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 40,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_list",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 40,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "用户 张三 可签到的考勤点（共 2 个）：\n1. 公司总部（100.000000, 30.000000，允许半径 500m） ← 当前默认\n2. 研发中心（101.000000, 31.000000，允许半径 300m）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：你有两个考勤点可以签：

1. **公司总部** —— 中心 100.000000, 30.000000，允许半径 500 米（这是 `.env`
   里配的默认点，不指定 `place` 时就打它）
2. **研发中心** —— 中心 101.000000, 31.000000，允许半径 300 米

想打哪个？不确定的话我可以先演练一遍给你看会落在哪。

**范例 2：想知道默认点是哪个**

**用户问**：我现在默认是在哪个考勤点签到

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 41,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_list",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 41,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "用户 张三 可签到的考勤点（共 2 个）：\n1. 公司总部（100.000000, 30.000000，允许半径 500m） ← 当前默认\n2. 研发中心（101.000000, 31.000000，允许半径 300m）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：默认点是「公司总部」（列表里带「← 当前默认」的那个），
它来自 `.env` 里的 `QMC_PLACE_NAME`。想换默认点的话，我可以用
`qmc_configs` 把 `QMC_PLACE_NAME` 改成「研发中心」。

**范例 3：接口没给考勤点**

**用户问**：列一下考勤点

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 42,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_list",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 42,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "接口没有返回考勤点列表"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：服务端这次没给考勤点列表，所以没法签到。这种情况通常是考勤组
没配好或者账号不在考勤组里；可以先跑 `qmc doctor` 看看凭据和接口通不通，
或者过一会儿再试一次。

**注意事项与坑**

- 只读，但会发一次查询请求（和 `qmc_att_status` 一样，token 不可用时
  可能自己续期）。
- 列表来自考勤接口的考勤点列表，**同名围栏会合并成一个**。
- 「← 当前默认」只在名称与 `.env` 里的 `QMC_PLACE_NAME` **完全相同**时才标。
- 中心经纬度与允许半径是服务端给的，**不要自己去改、也不需要用户提供经纬度**。
- 列表为空不是「你没有考勤点」的意思，而是接口这次没返回列表，会当成错误返回。

### 4.5 `qmc_configs`

**用途**：不带参数时查看 `.env` 里的配置项与当前值（密码、token 这类敏感项
打码）；**同时**给出 `key` 与 `value` 时改为修改 `.env` 里的一个配置项，
只认清单里的名字，值会先按类型校验。空值不隐式删键；`key` 加 `clear: true`
才显式删除。`QMC_PHONE` 是账号身份，不能直接改，切账号要走 `qmc_login`。

**参数**

| 参数名 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `key` | string | 不给 | 配置项名字，例如 `QMC_PLACE_NAME` |
| `value` | string | 不给 | 要写入的值。与 `key` 一起给出才会修改配置项 |
| `clear` | boolean | false | 与 `key` 一起使用时显式删除配置项；与 `value` 互斥 |

**范例 1：不带参数，列全部**

**用户问**：把当前配置打出来给我看看

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 50,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 50,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "配置文件：/Users/example/.config/qmc/.env\n\n账号与登录：\n  QMC_PHONE = ********\n  QMC_PASSWORD = ********\n  QMC_ATTENDANCE_TOKEN = ********\n  QMC_ORG_ID = org-demo-0001\n  QMC_ORG_NAME = 示例公司\n  QMC_ATTENDANCE_REFERER = <your-referer>\n\n签到点与坐标：\n  QMC_PLACE_NAME = 公司总部\n  QMC_LOCATION_JITTER = 1\n  QMC_LOCATION_JITTER_RATIO = 0.75\n\n通知：\n  TELEGRAM_BOT_TOKEN = ********\n  TELEGRAM_CHAT_ID = <your-chat-id>\n  NOTIFY_CHANNEL = telegram\n  FEISHU_WEBHOOK_URL = \n  FEISHU_SECRET = \n  DINGTALK_WEBHOOK_URL = \n  DINGTALK_SECRET = \n  TIANAPI_KEY = ********\n\n时间窗口：\n  MORNING_WINDOW_START = 08:05\n  MORNING_WINDOW_END = 08:20\n  MORNING_DEADLINE = 08:30\n  MORNING_SLOT_END_HOUR = 12\n  EVENING_WINDOW_START = 19:20\n  EVENING_WINDOW_END = 20:30\n  RANDOM_START_ENABLED = 1\n  WINDOW_LEAD_SECONDS = 600\n  QMC_SCHEDULE_AT = 08:15,19:20\n\n接口参数：\n  QMC_APP_ID = <程序内置的 app id>\n  QMC_CLIENT_ID = <程序内置的 client id>"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：配置在 `~/.config/qmc/.env`。几个你可能关心的：

- 默认考勤点 `QMC_PLACE_NAME` = 公司总部
- 通知渠道 `NOTIFY_CHANNEL` = telegram（bot token 与 chat id 已打码 / 占位）
- 上班卡随机窗口 08:05–08:20，截止 08:30；下班卡窗口 19:20–20:30
- 定时任务触发时刻 `QMC_SCHEDULE_AT` = 08:15,19:20（这是**唤醒时刻**，
  实际签到时间由程序在窗口内随机决定）

密码、token、webhook 密钥这类敏感项在输出里固定打码成 `********`。
（`QMC_APP_ID` / `QMC_CLIENT_ID` 真实输出里是程序内置的常量，一般不用改。）

**范例 2：只给 `key`，不给 `value`（会报错）**

**用户问**：帮我看看 QMC_PLACE_NAME 现在是什么值

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 51,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {
      "key": "QMC_PLACE_NAME"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 51,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "key 与 value 要么都给，要么都不给；value 不能为空，空值不会隐式删键。"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：这个工具不支持「只看一项」—— `key` 和 `value` 要么都不给
（列出全部配置项），要么都给（改一项）。我改成列全部，你自己看
`QMC_PLACE_NAME` 那一行；要改的话告诉我新值。

**范例 3：`key` + `value`，改一项**

**用户问**：把默认考勤点改成研发中心

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 52,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {
      "key": "QMC_PLACE_NAME",
      "value": "研发中心"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 52,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "已更新 QMC_PLACE_NAME，已写进 /Users/example/.config/qmc/.env。"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：改好了，`QMC_PLACE_NAME` 现在是「研发中心」，已经写进
`~/.config/qmc/.env`。之后不指定 `place` 的签到都会打在这个点。
定时任务读的是同一份 `.env`，不用重装任务就生效。

**范例 4：值不合法**

**用户问**：把随机偏移比例调大一点

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 53,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {
      "key": "QMC_LOCATION_JITTER_RATIO",
      "value": "很多"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 53,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "QMC_LOCATION_JITTER_RATIO 的值不合法：必须是数字"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：没改成 —— `QMC_LOCATION_JITTER_RATIO` 要的是数字（占考勤点半径的
比例，默认 0.75）。你要是想写 1.5，我就按 `1.5` 写进去；不过超过 1 意味着
取点可能落在允许半径之外，会被服务端判成外勤，我建议最多写到 1。

**范例 5：未知的配置项**

**用户问**：把 QMC_PLACE 改成研发中心

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 54,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {
      "key": "QMC_PLACE",
      "value": "研发中心"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 54,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "未知的配置项：QMC_PLACE。可用的配置项见 qmc_configs（不带参数时列出）。"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：没有 `QMC_PLACE` 这个配置项，正确的名字是 `QMC_PLACE_NAME`。
要我按 `QMC_PLACE_NAME` = 研发中心 改吗？

**注意事项与坑**

- **空值不隐式删键**。只给一个（哪怕只想「看一项」）会报参数配对错误；
  要改就给非空 `value`；要删就给 `key` 加 `clear: true`，两者不能同时给。
- 只认配置清单里的名字（大小写不敏感），未知名字直接报错，不会写进 `.env`。
- 值会先按类型校验：开关（`1/0`、`true/false`、`yes/no`、`on/off`）、整数、
  小数、「时:分」、逗号分隔的多个「时:分」、枚举（如 `NOTIFY_CHANNEL`
  只能是 `telegram` / `feishu` / `dingtalk`）。
- 敏感项**展示时**固定打码成 `********`（长度固定，不泄露真实长度），
  但**修改时**值是明文写进 `.env` 的。
- 写入走统一的 `.env` 读写实现，文件权限保持 `600`。
- 改时间窗口（`MORNING_WINDOW_START` 之类）**不需要**重装定时任务；
  改 `QMC_SCHEDULE_AT`（触发时刻）之后要重新加载定时任务
  （直接重跑 `qmc schedule install` 最省事）。
- 不带参数时只列清单里的配置项；`.env` 里写了但不在清单里的历史残留项，
  MCP 这边**不会**列出来（CLI 的 `qmc configs` 会单独列一节）。

### 4.6 `qmc_contacts`

**用途**：查登录时同步下来的联系人数据。默认只读本地数据；普通模式下，刷新和按需补号可能联网并写库。

- 不带参数 → 部门树；
- `department` → 某个部门的人；
- `search` → 按姓名、手机号或用户 id 搜人；
- `lookup_phone` → 按**完整手机号精确反查**联系人（与 `search`、`department` 互斥）；
- `recursive` → 配合 `department`，把子部门的人也算进来；
- `refresh` → 先重新登录并整表重建联系人数据，再查询；
- `show_phone` → 返回完整手机号（默认打码成 `138****0000`）。

**参数**

| 参数名 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `department` | string | 不给 | 部门名或部门 id，给了解决这个部门的人；模糊匹配到多个部门时只返回候选列表 |
| `search` | string | 不给 | 按姓名、手机号或用户 id 搜人的关键字 |
| `lookup_phone` | string | 不给 | 精确匹配完整手机号，与 `search`、`department` 互斥；命中与否都会给 `found` 标记 |
| `recursive` | boolean | `false` | 配合 `department`：把子部门的人也算进来 |
| `refresh` | boolean | `false` | 先重新登录并整表重建联系人数据，再查询；会真的发请求 |
| `show_phone` | boolean | `false` | 返回完整手机号；默认打码成 `138****0000` |

`text` 是**一段 JSON 字符串**，键名稳定（用不上的键给 `null` 或空数组）。
本节与第 5 节共用的虚构数据见 [5.1](#51-范例数据全部虚构)。

**范例 1：不带参数，看部门树**

**用户问**：通讯录里有哪些部门？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 60,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 60,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后（实际是一个 JSON 字符串）：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "",
  "matches": [],
  "mode": "tree",
  "people": [],
  "refresh": null,
  "refreshed": false,
  "tree": [
    {
      "children": [
        {
          "children": [],
          "directCount": 2,
          "id": "d-market",
          "name": "市场部",
          "parentId": "d-root",
          "path": "示例公司/市场部",
          "totalCount": 2
        },
        {
          "children": [
            {
              "children": [],
              "directCount": 2,
              "id": "d-platform",
              "name": "平台组",
              "parentId": "d-tech",
              "path": "示例公司/技术部/平台组",
              "totalCount": 2
            }
          ],
          "directCount": 1,
          "id": "d-tech",
          "name": "技术部",
          "parentId": "d-root",
          "path": "示例公司/技术部",
          "totalCount": 2
        },
        {
          "children": [],
          "directCount": 1,
          "id": "d-admin",
          "name": "行政部",
          "parentId": "d-root",
          "path": "示例公司/行政部",
          "totalCount": 1
        }
      ],
      "directCount": 0,
      "id": "d-root",
      "name": "示例公司",
      "parentId": "",
      "path": "示例公司",
      "totalCount": 5
    }
  ]
}
```

**模型回复**：通讯录里一共 5 个联系人、5 个部门、6 条人-部门关系。部门结构是：

- 示例公司（5 人）
  - 市场部（直属 2 人）
  - 技术部（直属 1 人，含子部门共 2 人）
    - 平台组（直属 2 人）
  - 行政部（直属 1 人）

想看哪个部门的人，或者按名字搜某个人？

**范例 2：给 `department`，看某个部门的人**

**用户问**：市场部都有谁

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 61,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "department": "市场部"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 61,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": {
    "directCount": 2,
    "id": "d-market",
    "name": "市场部",
    "path": "示例公司/市场部",
    "totalCount": 2
  },
  "matchKind": "精确部门名",
  "matches": [],
  "mode": "department",
  "people": [
    {
      "contactName": "同事赵六",
      "departments": [{ "id": "d-market", "name": "市场部" }],
      "id": "u-4",
      "phone": "177****0000",
      "userName": "赵六"
    },
    {
      "contactName": "同事钱九",
      "departments": [{ "id": "d-market", "name": "市场部" }],
      "id": "u-5",
      "phone": "138****0000",
      "userName": "钱九"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：市场部（示例公司/市场部）直属 2 人，含子部门也是 2 人：

- 赵六 —— 177\*\*\*\*0000
- 钱九 —— 138\*\*\*\*0000

号码是打码显示的；确实需要完整号码的话我可以再查一次，
不过完整号码会写进这段对话记录里。

**范例 3：给 `search`，按关键字搜人**

**用户问**：帮我找一下叫张三的人

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 62,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "search": "张三"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 62,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "",
  "matches": [],
  "mode": "search",
  "people": [
    {
      "contactName": "同事张三",
      "departments": [
        { "id": "d-platform", "name": "平台组" },
        { "id": "d-tech", "name": "技术部" }
      ],
      "id": "u-1",
      "phone": "138****0001",
      "userName": "张三"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：找到一个：张三，同时挂在「平台组」和「技术部」两个部门，
手机号 138\*\*\*\*0001（打码）。要完整号码的话跟我说一声。

**注意事项与坑**

- `search` 是**不区分大小写的部分匹配**，会在姓名、联系人名、手机号、
  用户 id 四个字段里找；`lookup_phone` 是**全等**。两者别混用。
- `department` 与 `search` 互斥、`lookup_phone` 与两者都互斥，同时给会报错。
- `recursive` 只对 `department` 有意义；`search` / `lookup_phone` 模式下
  它被忽略（结果与不给一样）。CLI 侧 `--recursive` 不带 `--dept` 会直接报错。
- `refresh: true` 会**真的重新登录**并整表重建联系人数据；失败时报错，
  不会拿旧数据冒充新数据。
- `show_phone: true` 会把**完整手机号**写进对话记录，敏感场合别开。
- 手机号打码规则：不足 7 位的整串打码，其余保留前 3 后 4、中间 4 个 `*`。
- 还没同步过通讯录时报「还没有联系人数据，先让用户跑 `qmc login` 或
  `qmc contacts --refresh`」。
- CLI 的 `qmc contacts --json` 比 MCP 的结果多两个键 `keyword` 与 `recursive`，
  脚本两边都吃的话要注意；MCP 这边没有这两个键。

### 4.7 `qmc_att_history`

**用途**：按日查最近考勤历史，返回日期、实际上下班时间、考勤状态和工作时长。
**只读**，只发查询请求，不提交签到、不提交补卡。查询与解析跟
`qmc att history --json` 走同一份实现（同一批月份请求 + 同一个按日解析）。

**参数**

| 参数名 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `days` | integer | `7` | 回看天数，含今天，可跨月；只接受 1–31。0、负数、32、小数和其他类型在鉴权与发请求之前就被拒绝。 |

**范例 1：默认 7 天**（tools/call，`arguments` 给 `{}` 或直接省略）

```json
{
  "jsonrpc": "2.0",
  "id": 60,
  "method": "tools/call",
  "params": {"name": "qmc_att_history", "arguments": {}}
}
```

**范例 2：指定天数**（`days: 3`，跨月）

```json
{
  "jsonrpc": "2.0",
  "id": 61,
  "method": "tools/call",
  "params": {"name": "qmc_att_history", "arguments": {"days": 3}}
}
```

**返回**（模拟，数据全部虚构；`content[0].text` 展开后是一段 JSON）：

```json
{
  "as_of": "2026-05-02",
  "days": 3,
  "items": [
    {"date": "2026-04-30", "check_in": "-", "check_out": "-", "status": "无需打卡"},
    {"date": "2026-05-01", "check_in": "-", "check_out": "18:02:00", "status": "缺卡 / 正常"},
    {"date": "2026-05-02", "check_in": "08:18:00", "check_out": "18:02:00", "status": "正常 / 正常", "work_minutes": 584}
  ]
}
```

**模型回复**：最近三天：4 月 30 日不用打卡；5 月 1 日上班缺卡、18:02 打了下班卡；
5 月 2 日 08:18 到 18:02，正常，工时 584 分钟。

**字段怎么读**

- `date`：当天日期；`items` 按日期升序，最后一条是今天（`as_of`）。
- `check_in` / `check_out`：上班场次与下班场次的**实际**打卡时间（服务端
  `clockTime` 原样）。该场次缺卡、无需打卡或时间无效时是 `-`，不虚构。
- `status`：当天各场次状态按场次顺序用 ` / ` 合并；当天没有需要打卡的场次时是
  「无需打卡」，状态缺失时是「待核实」。
- `work_minutes`：只在同一对（上班 + 下班）实打卡都有效时才给；算法是
  **两个时间相减后截到整分钟**，不扣午休（与 Web 一致）。缺一侧、无需打卡、
  时间无效或下班早于上班时不给这个键。
- 结果只有上面这几个键，**不含节点 ID、地址、经纬度、token 等敏感字段**。

**注意事项与坑**

- `days` 含今天，可跨月：需要时会自动多查上一个月（最多两个月）。
- 非法 `days`（`0`、`32`、负数、小数、字符串、布尔）在**鉴权与发请求之前**拒绝，
  返回 `isError: true`，例如「`days 必须为 1-31 的整数`」或「`days 必须为整数`」。
- 只读，但**会发查询请求**；普通模式下 token 不可用时程序会自己续期，
  `--read-only` 模式下只用现有 token，没有就报「只读模式需要现有考勤 token，请先运行 qmc login」。
- 月度明细不完整或同一天数据冲突时报「考勤历史明细不完整或存在冲突」，不会拿半份数据充数。

---

## 5. 通讯录查询场景（重点）

通讯录是 MCP 最能省事的一块：号码反查、按部门找人、搜关键字，
都是一句大白话的事。这一节先把范例数据列出来，再按问法给完整链路。

### 5.1 范例数据（全部虚构）

本节所有范例都基于下面这份虚构通讯录快照：

| 人 | 联系人名 | 完整手机号（虚构） | 部门 | 用户 id |
|---|---|---|---|---|
| 张三 | 同事张三 | 13800000001 | 技术部、平台组 | u-1 |
| 李四 | 同事李四 | 13800000002 | 平台组 | u-2 |
| 王五 | 同事王五 | 13900000003 | 行政部 | u-3 |
| 赵六 | 同事赵六 | 17700000000 | 市场部 | u-4 |
| 钱九 | 同事钱九 | 13800000000 | 市场部 | u-5 |

部门树与第 4.6 节相同：示例公司 → 市场部 / 技术部（→ 平台组）/ 行政部。

**手机号打码规则**：保留前 3 位和后 4 位，中间 4 位换成 `*`，
例如 `17700000000` → `177****0000`、`13800000001` → `138****0001`。
**会话里出现 `177****0000` 时，它指的是赵六这个（虚构的）人。**

### 5.2 「这个手机号是谁」→ `lookup_phone`

`lookup_phone` 是**精确反查**：只做全等比较，片段、前缀、少一位、多一位都查不到。
号码的打码写法（`177****0000`）按全等算命中——它是同一个号码的一种展示形式，
但不会放宽成模糊匹配，片段仍然命不中。

**范例 1：命中**

**用户问**：请帮我看看 17700000000 是谁的手机号么？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 70,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "lookup_phone": "17700000000"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 70,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "found": true,
  "matchKind": "phone-exact",
  "matches": [],
  "mode": "lookup_phone",
  "people": [
    {
      "contactName": "同事赵六",
      "departments": [{ "id": "d-market", "name": "市场部" }],
      "id": "u-4",
      "phone": "177****0000",
      "userName": "赵六"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：查到了。17700000000 对应的是**赵六**，市场部的，联系人名
「同事赵六」。出于隐私考虑，工具返回里号码是打码的（177\*\*\*\*0000），
完整号码不会写进对话记录。

**范例 2：未命中**

**用户问**：13900000005 是咱们公司谁？我怎么没在群里见过

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 71,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "lookup_phone": "13900000005"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 71,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "found": false,
  "matchKind": "phone-exact",
  "matches": [],
  "mode": "lookup_phone",
  "people": [],
  "refresh": null,
  "refreshed": false,
  "hint": "未找到该手机号对应的联系人",
  "tree": []
}
```

**模型回复**：通讯录里没有这个号码（13900000005）。found 是 false，
也没有返回任何联系人——我不会替你猜是谁。如果这个号码刚入职或者最近换号，
通讯录可能还没同步，要不要我用 `refresh` 刷新一遍再查？

**范例 3：片段查不到（精确匹配规则）**

**用户问**：我号码记不全了，帮忙查一下 177 是谁

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 72,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "lookup_phone": "177"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 72,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后与范例 2 结构相同：`found: false`、`people: []`、
`hint: "未找到该手机号对应的联系人"`。

**模型回复**：`lookup_phone` 只认**完整手机号的全等匹配**，`177` 这种片段
查不到。给你两条路：一是把完整号码给我再反查一次；二是用 `search` 拿
`177` 做关键字搜一遍——`search` 是部分匹配，会按手机号片段找到人（结果里
号码仍打码）。

### 5.3 「这个号码在哪个部门、是谁」→ `search`

用户问法比较模糊（「在哪个部门」「是谁」）、或者只记得号码片段时，
用 `search`。它在姓名、联系人名、手机号、用户 id 四个字段里做
**不区分大小写的部分匹配**。

**范例 1：用完整号码搜**

**用户问**：查一下 13800000002 在哪个部门、是谁

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 73,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "search": "13800000002"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 73,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "",
  "matches": [],
  "mode": "search",
  "people": [
    {
      "contactName": "同事李四",
      "departments": [{ "id": "d-platform", "name": "平台组" }],
      "id": "u-2",
      "phone": "138****0002",
      "userName": "李四"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：13800000002 是**李四**，在「平台组」（隶属于技术部那条线下）。
号码打码显示为 138\*\*\*\*0002。

**范例 2：用号码片段搜**

**用户问**：我手机里有条短信，号码是 138 开头 0001 结尾的，是谁？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 74,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "search": "0001"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 74,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "",
  "matches": [],
  "mode": "search",
  "people": [
    {
      "contactName": "同事张三",
      "departments": [
        { "id": "d-platform", "name": "平台组" },
        { "id": "d-tech", "name": "技术部" }
      ],
      "id": "u-1",
      "phone": "138****0001",
      "userName": "张三"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：按片段 `0001` 搜到一个：**张三**，号码 138\*\*\*\*0001，
同时属于平台组和技术部。片段只能给到这一步——要确认就是这个人，
最好再给我完整号码用 `lookup_phone` 精确查一遍。

**范例 3：按部门关键词搜（搜不到时的转向）**

**用户问**：帮我找找「平台」相关的人

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 75,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "search": "平台组"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 75,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后（`search` 只搜人的四个字段，不搜部门名）：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "",
  "matches": [],
  "mode": "search",
  "people": [],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：`search` 关键字会拿去和**姓名、联系人名、手机号、用户 id**
做部分匹配，部门名不参与搜索，所以「平台组」搜不到人。要看平台组的人，
应该用 `department: "平台组"`；要不要我现在查一下？

### 5.4 「市场部都有谁」→ `department`（`recursive` 控制含子部门）

**范例 1：只看直属**

**用户问**：市场部都有谁？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 76,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "department": "市场部"
    }
  }
}
```

**返回**（模拟）：与 [4.6 范例 2](#46-qmc_contacts) 相同
（赵六、钱九，号码打码）。

**模型回复**：市场部直属 2 人：赵六（177\*\*\*\*0000）、钱九（138\*\*\*\*0000）。
注意我只列了**直属**的人；如果市场部下面还有子部门，要一并算的话我用
`recursive` 再查一次。

**范例 2：含子部门**

**用户问**：把子部门也算上，技术部总共多少人、都是谁？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 77,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "department": "技术部",
      "recursive": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 77,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": {
    "directCount": 1,
    "id": "d-tech",
    "name": "技术部",
    "path": "示例公司/技术部",
    "totalCount": 2
  },
  "matchKind": "精确部门名",
  "matches": [],
  "mode": "department",
  "people": [
    {
      "contactName": "同事张三",
      "departments": [
        { "id": "d-platform", "name": "平台组" },
        { "id": "d-tech", "name": "技术部" }
      ],
      "id": "u-1",
      "phone": "138****0001",
      "userName": "张三"
    },
    {
      "contactName": "同事李四",
      "departments": [{ "id": "d-platform", "name": "平台组" }],
      "id": "u-2",
      "phone": "138****0002",
      "userName": "李四"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：技术部含子部门（平台组）一共 2 人：张三（138\*\*\*\*0001）、
李四（138\*\*\*\*0002）。其中张三同时挂在技术部和平台组两个部门下，
这里按人去重，只列一次。

**范例 3：模糊部门名匹配到多个候选**

**用户问**：查一下「部」这个部门的人

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 78,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "department": "部"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 78,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "匹配到 3 个候选部门，请改用完整部门名或部门 id\n（下面这段 JSON 的字符串形式）"
      }
    ],
    "isError": true
  }
}
```

`text` 第一行是错误说明，后面跟候选 JSON（实际是一个 JSON 字符串）：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "部分匹配",
  "matches": [
    {
      "directCount": 2,
      "id": "d-market",
      "name": "市场部",
      "path": "示例公司/市场部",
      "totalCount": 2
    },
    {
      "directCount": 1,
      "id": "d-tech",
      "name": "技术部",
      "path": "示例公司/技术部",
      "totalCount": 2
    },
    {
      "directCount": 1,
      "id": "d-admin",
      "name": "行政部",
      "path": "示例公司/行政部",
      "totalCount": 1
    }
  ],
  "mode": "department",
  "people": [],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：「部」匹配到 3 个候选部门：市场部、技术部、行政部。
这种时候我不会随便挑一个，请你指一下具体是哪个部门，我再用完整部门名查。

### 5.5 「我要完整手机号」→ `show_phone: true`

默认所有号码打码。`show_phone: true` 才给完整号码——**这意味着完整号码
会写进对话记录**，敏感场合别开。

**范例 1：明确要完整号码**

**用户问**：刚才那个 177 开头的号码给我完整版，我要存通讯录

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 79,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "lookup_phone": "17700000000",
      "show_phone": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 79,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "found": true,
  "matchKind": "phone-exact",
  "matches": [],
  "mode": "lookup_phone",
  "people": [
    {
      "contactName": "同事赵六",
      "departments": [{ "id": "d-market", "name": "市场部" }],
      "id": "u-4",
      "phone": "17700000000",
      "userName": "赵六"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：完整号码是 17700000000，对应赵六（市场部）。
提醒一下：这个完整号码现在已经出现在我们这段对话记录里了，
共享屏幕或者导出聊天记录时注意遮一下。

**范例 2：打码与完整版的对比**

**用户问**：把钱九的号码发我，别打码

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 80,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "search": "钱九",
      "show_phone": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 80,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "",
  "matches": [],
  "mode": "search",
  "people": [
    {
      "contactName": "同事钱九",
      "departments": [{ "id": "d-market", "name": "市场部" }],
      "id": "u-5",
      "phone": "13800000000",
      "userName": "钱九"
    }
  ],
  "refresh": null,
  "refreshed": false,
  "tree": []
}
```

**模型回复**：钱九的完整号码是 13800000000（市场部）。不加 `show_phone` 的话
会显示成 138\*\*\*\*0000，这次是你要的完整版，已经写进对话记录了。

**号码缺失时**：普通模式下配置了 `QMC_OWN_CONTACT_ID` 且 `show_phone: true` 时，只为匹配结果中缺号的人查询详情，并将取得的号码写入本地 `contact_phones`。不为此全量刷新；查树、未命中、已有号码时不为补号登录。`--read-only` 下即使显式要求完整号码，也只读本地已有数据，不登录、不换票、不补号、不写库，并拒绝 `refresh: true`。

**本人联系人 ID 自动写入**：`refresh: true` 走的登录链与 `qmc login` 相同，
同步成功后同样会按登录手机号识别本人并维护 `QMC_OWN_CONTACT_ID`；
MCP 的 `qmc_login` 工具也一样。识别不出来时不写不猜，已有不同值只提示、不覆盖，
MCP 工具不提供覆盖参数（覆盖是 CLI 专属动作 `qmc contacts --refresh --overwrite-own-id`）。
`--read-only` 模式不登录也不刷新，所以不会触发这一写回。

### 5.6 「通讯录是旧的，刷新一下」→ `refresh: true`

`refresh: true` 会**真的重新登录**并整表重建联系人数据，再执行本次查询。
会发真实请求；失败时整个调用报错，不会拿旧数据冒充新数据。

**范例 1：刷新后看树**

**用户问**：通讯录是旧的，刷新一下

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 82,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "refresh": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 82,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后（树部分结构与 [4.6 范例 1](#46-qmc_contacts) 相同，这里省略）：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "matchKind": "",
  "matches": [],
  "mode": "tree",
  "people": [],
  "refresh": {
    "contacts": 5,
    "departments": 5,
    "members": 6
  },
  "refreshed": true,
  "tree": "……（同 4.6 范例 1 的 tree）"
}
```

**模型回复**：刷新完成：这次重建拿到了 5 个联系人、5 个部门、6 条人-部门
关系（`refreshed: true`，计数在 `refresh` 里）。上面的部门树就是最新数据。
提醒一句：刷新等于重新登录了一次，`.env` 里的考勤 token 也会顺手更新。

**范例 2：刷新 + 精确反查**

**用户问**：刚拉了个新同事，13800000002 是谁？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 83,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "lookup_phone": "13800000002",
      "refresh": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 83,
  "result": {
    "content": [
      { "type": "text", "text": "（下面这段 JSON 的字符串形式）" }
    ],
    "isError": false
  }
}
```

`text` 展开后（节选）：

```json
{
  "counts": { "contacts": 5, "departments": 5, "members": 6 },
  "department": null,
  "found": true,
  "matchKind": "phone-exact",
  "matches": [],
  "mode": "lookup_phone",
  "people": [
    {
      "contactName": "同事李四",
      "departments": [{ "id": "d-platform", "name": "平台组" }],
      "id": "u-2",
      "phone": "138****0002",
      "userName": "李四"
    }
  ],
  "refresh": {
    "contacts": 5,
    "departments": 5,
    "members": 6
  },
  "refreshed": true,
  "tree": []
}
```

**模型回复**：先刷新了一遍通讯录（5 个联系人 / 5 个部门 / 6 条关系），
然后精确反查：13800000002 是**李四**，平台组的，号码打码 138\*\*\*\*0002。

**范例 3：刷新失败**

**用户问**：联系人数据好像坏了，重建一下

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 84,
  "method": "tools/call",
  "params": {
    "name": "qmc_contacts",
    "arguments": {
      "refresh": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 84,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "刷新联系人失败: 登录已成功（同步联系人那步失败：占位网络错误）"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：重建没成功。登录本身是过的（账号密码没问题），卡在最后同步
联系人那一步。这种一般是服务端临时抽风，过一会儿再试；要是老失败，
可以让用户在终端跑 `qmc contacts --refresh` 看完整日志。

### 5.7 参数互斥与精确匹配规则

**互斥规则**（同一次调用只能选一个查询模式）：

- `department` 与 `search` 不能一起用；
- `lookup_phone` 与 `search` 不能一起用；
- `lookup_phone` 与 `department` 不能一起用。

MCP 侧的报错原文（会作为 `isError: true` 的工具结果返回）：

```text
department 与 search 不能一起用：选一个就好
lookup_phone 与 search 不能一起用：选一个就好
lookup_phone 与 department 不能一起用：选一个就好
```

CLI 侧（`qmc contacts`）同样的约束写法不同：

```text
参数错误：--dept 和 --search 不能一起用。
参数错误：--lookup-phone 和 --search 不能一起用。
参数错误：--lookup-phone 和 --dept 不能一起用。
```

**精确匹配规则**（`lookup_phone`）：

- 只做**全等比较**：入参与库里的号码都先去掉首尾空白再比较。
- 不做包含匹配、不做前缀匹配、也不做去横杠之类的归一化。
- `17700000000` 能查到赵六；`177` / `1770000000` / `177000000000` 都查不到。
- 号码的打码写法（`177****0000`）视为同一个号码的展示形式，
  同样按全等比较——它不会放宽成模糊匹配，片段仍然命不中。
- 库里没有手机号的联系人不会被反查到：反查只认本地已有的号码。

### 5.8 什么时候用 `lookup_phone`、什么时候用 `search`

| 你拿到的信息 | 用什么 | 为什么 |
|---|---|---|
| 完整手机号，要「这是谁」 | `lookup_phone` | 精确、有 `found` 标记，不会误匹配 |
| 号码片段 / 只记得一部分 | `search` | 部分匹配，能按片段找到候选 |
| 名字（或名字片段） | `search` | 姓名做部分匹配 |
| 部门名 / 部门 id | `department`（`recursive` 看要不要子部门） | 直接列部门的人 |
| 「某个部门在哪个层级」 | 不带参数看树 | 树里有 `path` / `totalCount` |
| 号码查不到、怀疑数据旧 | `lookup_phone` + `refresh: true` | 先重建再查 |

---

## 6. 签到场景

签到在 MCP 里是唯一会**真的写考勤记录**的操作。固定套路：

1. `qmc_att_status` —— 看今天打了没、现在该不该打；
2. `qmc_att_checkin`（`dry_run: true`）—— 预演，看会打在哪、落点离圆心多远；
3. 让用户确认；
4. `qmc_att_checkin` —— 真签。

### 6.1 一次完整的「该不该打 → 演练 → 真签」链路

**用户问**：现在该打下班卡了没？

**① 模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 90,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_status",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 90,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "用户：张三\n今天：工作日\n  上班卡 08:12 正常 · 示例园区 A 座\n  下班卡 - 未签到\n当前该打：下班卡（需要打下班卡）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：上班卡 08:12 已经打了（正常）。下班卡还没打，当前在有效时段里，
该打下班卡。先演练一遍看看会落在哪里？

**用户问**：好，先演练

**② 模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 91,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {
      "place": "公司总部",
      "dry_run": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 91,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "演练：张三 将会在 公司总部 签到（未提交）。\n  圆心：100.000000, 30.000000\n允许半径：500m，偏移半径：27.4m\n✅ 反查地址：示例园区 A 座\n  提交坐标：100.000189, 30.000101（偏移 27.4m）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：演练完成，**未提交**。真签的话：考勤点「公司总部」，
圆心 100.000000, 30.000000，允许半径 500 米，随机落点离圆心 27.4 米，
服务端反查地址示例园区 A 座。确认真签吗？

**用户问**：真签

**③ 模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 92,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {
      "place": "公司总部"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 92,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "张三 在 公司总部 签到成功。\n  圆心：100.000000, 30.000000\n允许半径：500m，偏移半径：27.4m\n✅ 反查地址：示例园区 A 座\n  提交坐标：100.000189, 30.000101（偏移 27.4m）\n  签到时间：19:35\n  状态：正常\n  签到地点：示例园区 A 座"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：签好了。张三 19:35 在「公司总部」打了下班卡，状态正常，
地点示例园区 A 座，提交坐标离圆心 27.4 米。今天两场都齐了。

### 6.2 忘了打卡 / 想知道今天还要不要打

**用户问**：我今天还要不要打卡？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 93,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_status",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 93,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "用户：张三\n今天：工作日\n  上班卡 08:12 正常 · 示例园区 A 座\n  下班卡 - 未签到\n现在不该签到：当前 15:30 不在下班卡有效时段（19:20-20:30），跳过"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：今天上班卡 08:12 已打（正常），下班卡还没打。不过现在 15:30
不在下班卡的有效时段（19:20–20:30），现在签不了。到晚上窗口里再签就行；
定时任务会自动签，你也可以到时候喊我一句。

### 6.3 找不到合适的考勤点

**用户问**：我不在公司总部这边，能打研发中心吗？

**模型调用**（tools/call，先列表确认有哪些点）：
```json
{
  "jsonrpc": "2.0",
  "id": 94,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_list",
    "arguments": {}
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 94,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "用户 张三 可签到的考勤点（共 2 个）：\n1. 公司总部（100.000000, 30.000000，允许半径 500m） ← 当前默认\n2. 研发中心（101.000000, 31.000000，允许半径 300m）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：你的考勤组里有「研发中心」，可以打。要演练一下还是直接真签？
另外提醒：工具取的坐标始终落在考勤点允许半径内 —— 你人不在那里时签这个点，
服务端可能按考勤制度处理，这个你自己评估。

**用户问**：先演练研发中心

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 95,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {
      "place": "研发中心",
      "dry_run": true
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 95,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "演练：张三 将会在 研发中心 签到（未提交）。\n  圆心：101.000000, 31.000000\n允许半径：300m，偏移半径：55.2m\n✅ 反查地址：示例园区 B 座\n  提交坐标：101.000244, 31.000129（偏移 55.2m）"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：演练通过：研发中心，圆心 101.000000, 31.000000，落点偏移
55.2 米（允许 300 米），反查地址示例园区 B 座。真签我就直接打了？

### 6.4 签到被拒时

**用户问**：为什么签不上，一直报距离不对

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 96,
  "method": "tools/call",
  "params": {
    "name": "qmc_att_checkin",
    "arguments": {
      "place": "研发中心"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 96,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "签到失败: 提交签到连续 3 次失败: 服务端拒绝：签到位置超出考勤范围"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：签了 3 次都被服务端拒了，理由是位置超出考勤范围。程序已经
在报「外勤」时把坐标往圆心收了重试，还是没过。可能的原因：

1. 考勤点的允许半径被服务端改小了（列表里显示的是本次接口给的值，先对照看看）；
2. 服务端反查地址与考勤点对不上（比如场地改了名）；
3. 现在的时段服务端侧了别的校验（节假日、考勤组调整）。

建议：先跑一次 `dry_run`，看反查地址对不对得上；对不上就先别签，
在 App 里确认一下考勤组有没有变。

---

## 7. 配置场景

配置走 `qmc_configs`。记住口诀：**不带参数 = 看；key + value = 改；
key + clear = 删；空 value = 报错**。

**范例 1：看一个配置项（实际只能看全部）**

**用户问**：现在默认考勤点是哪个？

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 100,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {}
  }
}
```

**返回**（模拟）：与 [4.5 范例 1](#45-qmc_configs) 相同
（敏感项打码的完整列表）。

**模型回复**：默认考勤点 `QMC_PLACE_NAME` = 公司总部。
想看别的项在下面这段列表里找（密码、token、webhook 密钥都是打码的 `********`）。

**范例 2：只给 `value` 不给 `key`（报错）**

**用户问**：把考勤点改成研发中心

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 101,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {
      "value": "研发中心"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 101,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "key 与 value 要么都给，要么都不给；value 不能为空，空值不会隐式删键。"
      }
    ],
    "isError": true
  }
}
```

**模型回复**：这个工具不能「只给值」—— 得同时给配置项的名字。改考勤点应该是
`key: "QMC_PLACE_NAME"` + `value: "研发中心"`，我按这个来一遍？

**范例 3：改通知方式**

**用户问**：通知改到飞书

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 102,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {
      "key": "NOTIFY_CHANNEL",
      "value": "feishu"
    }
  }
}
```

**返回**（模拟）：
```json
{
  "jsonrpc": "2.0",
  "id": 102,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "已更新 NOTIFY_CHANNEL，已写进 /Users/example/.config/qmc/.env。"
      }
    ],
    "isError": false
  }
}
```

**模型回复**：通知渠道改成 `feishu` 了。但飞书还需要 webhook 地址才能发：
`FEISHU_WEBHOOK_URL` 现在是空的。把飞书自定义机器人的 webhook 给我
（或者自己在 `.env` 里填），我帮你写进去；不填的话签到结果还是发不出去。

**范例 4：看当前配置（敏感项打码）**

**用户问**：看看通知的 token 有没有配

**模型调用**（tools/call）：
```json
{
  "jsonrpc": "2.0",
  "id": 103,
  "method": "tools/call",
  "params": {
    "name": "qmc_configs",
    "arguments": {}
  }
}
```

**返回**（模拟）：与 [4.5 范例 1](#45-qmc_configs) 相同。

**模型回复**：`TELEGRAM_BOT_TOKEN` 已经配了（显示成 `********`，具体值
工具不会给出来——这是故意的，模型也拿不到）。如果你要确认它是否真的有效，
跑 `qmc notify-test` 会真发一条 Telegram 消息。

---

## 8. 安全与隐私

MCP 是把本机能力交给模型的通道，几条边界要清楚：

- **`qmc_login` 的密码会出现在对话记录里**。工具 description 里就写明了
  这一点。介意就让用户自己跑 `qmc login --pass-stdin`（密码在终端里输入，
  不回显、不经过模型）。
- **完整手机号只在必要时开 `show_phone`**。开了，完整号码就写进对话记录；
  导出聊天记录、共享屏幕时注意遮盖。
- **`.env` 里的密码 / token 展示时打码**。`qmc_configs` 不带参数列配置时，
  敏感项固定显示 `********`（长度固定，不泄露真实长度），模型拿不到明文。
  但**修改**敏感项时，`value` 是你（或用户）在对话里给的明文。
- **MCP 走 stdio、连的是本机**。客户端在本机起一个 `qmc mcp-serve` 子进程，
  数据不经过服务器中转。但模型能看到工具返回的**一切**：
  返回里有什么，就等于说出去了什么。通讯录的姓名、部门、打码号码、
  考勤点的地址与坐标，都会进对话记录。
- 工具返回里不会回显密码与 token；`qmc_login` 成功文本不显示手机号、组织 id 或文件路径。
- 服务读写的是同一份 `~/.config/qmc/.env`（权限 600）。
  谁能启动这个 MCP 客户端，谁就能触发登录、改配置、提交签到 ——
  给客户端装工具时和给 shell 装工具是一样谨慎的事。
- 想只让模型查状态、考勤点和通讯录时，用 `qmc mcp-serve --read-only` 启动。
  写工具在 server 侧不注册，直接调用也会被拒绝；这比靠客户端白名单更稳。
- 联系人数据存在 `.env` 同目录的 `contacts.data`（SQLite）里，默认查询只读打开。普通模式下 `refresh: true` 会整表重建，`show_phone: true` 可能联网补号并缓存，确认过再开。
  同步状态、相邻完整同步差异与缓存清理目前只在 CLI 侧提供：
  `qmc contacts --status`、`qmc contacts --diff`、`qmc contacts --cache`
  （加 `--confirm-clear` 才真删）。MCP 不暴露清理入口。

---

## 9. 常见报错怎么理解

### 9.1 旧工具名

老客户端按旧名调用时会得到一条改名提示（`isError: true`）：

```text
没有这个工具：qmc_locations，已改名为 qmc_att_list，请改用 qmc_att_list。
没有这个工具：qmc_status，已改名为 qmc_att_status，请改用 qmc_att_status。
没有这个工具：qmc_checkin_status，已改名为 qmc_att_status，请改用 qmc_att_status。
没有这个工具：qmc_checkin，已改名为 qmc_att_checkin，请改用 qmc_att_checkin。
没有这个工具：qmc_checkin_list，已改名为 qmc_att_list，请改用 qmc_att_list。
没有这个工具：qmc_configs_get，已改名为 qmc_configs，请改用 qmc_configs。
没有这个工具：qmc_configs_set，已改名为 qmc_configs，请改用 qmc_configs。
```

看到这条说明客户端配置里还在用旧工具名，把调用改成新名字即可；
`tools/list` 里从来没有过这些旧名。

考勤工具名是对齐 CLI 的：`qmc_att_status` / `qmc_att_list` / `qmc_att_checkin`
对应 `qmc att status` / `qmc att list` / `qmc att checkin`。
工具的参数、schema、结果与默认值都没变，只是名字换了；
改名之前的那些名字一律不再注册，也不执行任何业务。

### 9.2 `contacts not ready`（还没有联系人数据）

一次都没同步过通讯录时：

```text
还没有联系人数据，先让用户跑 qmc login 或 qmc contacts --refresh
```

意思是 `.env` 同目录没有 `contacts.data`（或里面还没有联系人表）。
下一步是让用户登录一次（登录会顺手同步通讯录），
或者明确用 `qmc_contacts` 的 `refresh: true` 重建。这不是模型能自己修的，
需要用户侧动作。

### 9.3 参数互斥

同一次 `qmc_contacts` 调用只能选一个查询模式，报错原文见
[5.7 节](#57-参数互斥与精确匹配规则)。模型看到这种错误应该改参数重调，
而不是把原文甩给用户。

### 9.4 凭据过期 / 未登录

token 过期时程序会先用 `.env` 里的账号密码自动续期；续不上、或者一条凭据
都没有时：

```text
拿不到可用的考勤 token: ……
```

应对：让用户在终端跑 `qmc login --pass-stdin`，或走 `qmc_login`。
不要反复重试——连续登录失败可能锁定账号。

### 9.5 签到被拒

| 报错（节选） | 意思 | 应对 |
|---|---|---|
| `找不到考勤点` | 给的 `place` 名字在考勤点列表里匹配不到 | 先 `qmc_att_list` 对照，名字写全或写对 |
| `现在不在任何场次的有效时段内` | 当前时间不在服务端下发的时段里 | 看 `qmc_att_status` 的「当前该打」，到时段里再签 |
| `接口没有返回考勤点列表` | 服务端这次没给考勤组 | 稍后重试；持续出现先在 App 里确认考勤组 |
| 提交失败提到「外勤」 | 服务端认为坐标超出考勤范围 | 程序会自动往圆心收重试；仍失败先 `dry_run` 核对反查地址 |
| 提交失败提到「N 秒内不能再次打卡」 | 触发了服务端限流（今天这个场次已打过） | 先看 `qmc_att_status` 确认，别反复签 |

### 9.6 其它

| 报错 | 意思 |
|---|---|
| `还缺登录凭据：请给出手机号与密码，或让用户在 .env 里填好 QMC_PHONE 与 QMC_PASSWORD。` | 登录时两边都没凭据 |
| `登录失败: 密码登录失败: 账号或密码错误（密码可能被粘贴时串进了多余字符，让用户核对一下再传）` | 密码不对，先核对再试 |
| `key 与 value 要么都给，要么都不给；value 不能为空，空值不会隐式删键。` | `qmc_configs` 参数没配对或想用空值删键 |
| `clear 与 value 不能一起给：clear 是显式清除，value 是修改。` | `qmc_configs` 的删除与修改参数冲突 |
| `未知的配置项：<key>。可用的配置项见 qmc_configs（不带参数时列出）。` | 配置项名字写错了 |
| `还没有联系人数据，先让用户跑 qmc login 或 qmc contacts --refresh` | 从没同步过通讯录 |
| `刷新联系人失败: ……` | `refresh` 那次重建失败了，数据保持旧版，别拿旧数据当新数据 |
| `days 必须为 1-31 的整数` | `qmc_att_history` 的 `days` 给了 0、负数、32 或小数；改成就近的 1–31 |
| `days 必须为整数` / `days 必须为整数，不能是字符串` | `qmc_att_history` 的 `days` 给了字符串、布尔这类非整数类型 |
| `考勤历史查询失败` | 月度考勤查询这次没成功；稍后重试，持续出现先跑 `qmc doctor` |
| `考勤历史明细不完整或存在冲突` | 月度明细缺天或同一天数据对不上；不拿半份数据充数 |

---

## 10. 速查表

| 用户会怎么问 | 用哪个工具 | 关键参数 |
|---|---|---|
| 「今天打了没 / 现在该不该打」 | `qmc_att_status` | 无 |
| 「我能在哪打卡 / 有哪些考勤点」 | `qmc_att_list` | 无 |
| 「最近几天考勤怎么样 / 上周打了多少工时」 | `qmc_att_history` | `days`（1–31，默认 7，含今天） |
| 「先演练一下在 X 打卡」 | `qmc_att_checkin` | `place: "X"`, `dry_run: true` |
| 「真签 / 打上班卡 / 打下班卡」 | `qmc_att_checkin` | `place`（可省略用默认点） |
| 「登录一下」 | `qmc_login` | `phone`、`password`（都可省略） |
| 「看看配置」 | `qmc_configs` | 无 |
| 「把默认考勤点改成 X」 | `qmc_configs` | `key: "QMC_PLACE_NAME"`, `value: "X"` |
| 「删除某个可删配置」 | `qmc_configs` | `key: "<配置项>"`, `clear: true` |
| 「改通知方式」 | `qmc_configs` | `key: "NOTIFY_CHANNEL"`, `value: "telegram"` 或 `"feishu"` / `"dingtalk"` |
| 「通讯录有哪些部门」 | `qmc_contacts` | 无 |
| 「X 部门都有谁」 | `qmc_contacts` | `department: "X"` |
| 「含子部门一起算」 | `qmc_contacts` | `department: "X"`, `recursive: true` |
| 「搜一个人（按名字）」 | `qmc_contacts` | `search: "张三"` |
| 「这个号码是谁」（完整号码） | `qmc_contacts` | `lookup_phone: "17700000000"` |
| 「号码只有片段」 | `qmc_contacts` | `search: "0001"` |
| 「要完整手机号」 | `qmc_contacts` | 任意查询模式 + `show_phone: true`（会进对话记录） |
| 「通讯录是旧的」 | `qmc_contacts` | `refresh: true`（会真的重新登录 + 重建） |
| 「工号 u-2 是谁」 | `qmc_contacts` | `search: "u-2"` |
| 「看看 `.env` 路径在哪」 | `qmc_configs` | 无（列表第一行） |

**三条铁律**：

1. 真签之前先 `dry_run: true`；
2. `lookup_phone` 要完整号码，片段用 `search`；
3. `show_phone` 与 `refresh` 都会往外走（进对话记录 / 发真实请求），确认了再开。



