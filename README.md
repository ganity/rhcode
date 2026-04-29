# rhcode - Remote Hosted Coding

`rhcode` 是一个面向 AI 编码代理的本地优先控制面，用来解决“Claude Code / Codex 只能绑在本机终端里使用，难以远程接入、统一审批、持续托管和多人协作管理”的问题。它把本地 Agent 运行时包装成可通过 Web、飞书、Telegram 访问的服务，让你可以在不直接登录机器终端的情况下，安全地创建会话、查看输出、处理审批、恢复上下文并持续运行编码任务。

## 目录

- [功能概览](#功能概览)
- [当前项目解决什么问题](#当前项目解决什么问题)
- [快速开始](#快速开始)
- [CLI 命令](#cli-命令)
- [配置参考](#配置参考)
- [审批模式](#审批模式)
- [API 参考](#api-参考)
- [WebSocket 接口](#websocket-接口)
- [IM 机器人命令](#im-机器人命令)
- [定时任务](#定时任务)
- [审计日志](#审计日志)
- [自定义 Hook 脚本](#自定义-hook-脚本)
- [事件存储](#事件存储)
- [Web UI](#web-ui)
- [架构](#架构)
- [v2 架构方案](docs/architecture-v2.md)
- [v2 实施计划](docs/architecture-v2-plan.md)
- [安全注意事项](#安全注意事项)

---

## 当前项目解决什么问题

当团队开始把 **Claude Code**、**Codex** 这类 Agent 真正用于日常开发时，很快会遇到几个现实问题：Agent 往往依赖本机终端运行，任务一旦离开当前 shell 就难以持续；危险命令缺少统一审批机制；同一台机器上的多个任务容易互相干扰；想从浏览器或 IM 中远程查看、接管、恢复会话也不方便。

`rhcode` 的核心目标，就是把这些零散、脆弱、强依赖人工盯守的使用方式，收敛成一个统一的运行与控制入口。它负责托管本地 Agent 会话，提供远程访问界面、审批流、事件推送、审计日志和定时触发能力，让 Agent 可以像“可管理的长生命周期开发任务”一样被运行，而不是像“一次性的本地命令”那样难以追踪和协作。

换句话说，这个项目重点解决的是以下几类问题：

| 问题 | rhcode 的处理方式 |
|------|------------------|
| Agent 只能绑在本地终端里跑，断开连接后难管理 | 用服务化会话托管替代一次性终端会话，支持暂停、恢复、远程接入 |
| 危险操作缺少统一风控 | 通过 Hook 审批和分级审批模式拦截高风险命令 |
| 多个 Agent 任务并行时难隔离、难观察 | 以多会话模型管理独立 PTY / Runtime，并提供状态、日志和事件流 |
| 远程协作入口分散 | 统一暴露 Web UI、API、WebSocket、飞书、Telegram 等控制接口 |
| Agent 执行过程不可追踪、不可审计 | 提供事件存储、审计日志、定时任务和任务编排基础能力 |

因此，`rhcode` 不是一个单纯的“网页终端”，也不只是一个“AI 命令启动器”。它更接近一个运行在本地机器上的 Agent Control Plane，重点解决的是 **AI 编码代理的托管、控制、审批和远程协作问题**。

## 功能概览

| 功能 | 说明 |
|------|------|
| 双引擎 | Claude Code (Anthropic) + Codex (OpenAI)，会话级自由切换 |
| 多会话并行 | 1 会话 = 1 独立 PTY 进程，互不干扰 |
| 会话暂停/恢复 | 空闲自动暂停，唤醒自动恢复，支持 `--resume` |
| Hook 审批 | 危险操作 (rm -rf, \| sh 等) 阻塞等待人工审批 |
| 三级审批模式 | strict / moderate / permissive，会话级动态切换 |
| 代码审查 | 启动对端引擎在只读模式下审查当前 workspace |
| 定时任务 | 类 Cron 调度，支持 `@hourly` / `@daily` / 5 字段表达式 |
| 审计日志 | 全操作审计，支持按会话/动作/操作者过滤 |
| IM 集成 | Telegram / 飞书机器人，会话管理 + 审批按钮 |
| Web 终端 | 内嵌 xterm.js SPA，单二进制部署 |
| 认证 | Bearer Token 保护 API 和 WebSocket |
| 事件流 | 实时事件推送，支持 Redis Streams 持久化 |
| 任务编排 | Project / Workspace / Task / RuntimeNode / Skill 基础模型与 API |

---

## 快速开始

### 1. 编译

```bash
go build -o rhcode ./cmd/rhcode
```

### 2. 交互式配置

```bash
./rhcode setup
```

向导将引导配置：服务端口、默认 workspace、超时时间、IM Token、API 认证 Token 等。

也可以直接编辑 `config.toml`（见[配置参考](#配置参考)）。

### 3. 前置检查

```bash
./rhcode doctor
```

检测 Claude Code 和 Codex CLI 是否已安装。

### 4. 启动服务

```bash
./rhcode start
```

访问 `http://localhost:8080` 进入 Web UI。

### 5. 构建 Web UI（可选）

如需内嵌 React 前端：

```bash
cd web && npm install && npm run build
cp -r out ../internal/web/dist/
# 重新编译 Go 二进制即可内嵌前端
go build -o rhcode ./cmd/rhcode
```

---

## CLI 命令

| 命令 | 说明 |
|------|------|
| `rhcode start` | 启动服务器 |
| `rhcode stop` | 停止服务器（发送 SIGINT） |
| `rhcode status` | 查看活跃会话 |
| `rhcode setup` | 交互式配置向导 |
| `rhcode doctor` | 检查依赖（Claude Code / Codex CLI / Go / PTY） |
| `rhcode version` | 显示版本号 |

启动时通过 `-config` 指定配置文件路径，默认读取当前目录的 `config.toml`：

```bash
./rhcode start -config /etc/rhcode/config.toml
```

---

## 配置参考

配置文件为 TOML 格式，完整示例：

```toml
[server]
port = 8080                    # HTTP 监听端口
auth_token = ""                # Bearer Token 认证（空 = 不启用认证）

[session]
default_workspace = "~/projects"  # 新建会话的默认工作目录
idle_timeout_mins = 30         # 空闲自动暂停（分钟）
zombie_timeout_mins = 15       # Agent 无响应检测超时（分钟）

[approval]
timeout_secs = 300             # 审批请求超时自动拒绝（秒）
mode = "permissive"            # 全局默认审批模式：strict / moderate / permissive

[telegram]
token = ""                     # Bot Token（从 @BotFather 获取）
allowed_ids = []               # 允许的用户 ID 列表（空 = 允许所有人）

[feishu]
app_id = ""                    # 飞书应用 App ID
app_secret = ""                # 飞书应用 App Secret
enable_card = true             # 是否启用交互式审批卡片

[claude_code]
default_model = ""             # Claude Code 默认模型（空 = 使用 Claude 自身默认值）
base_url = ""                  # Claude Code 的 ANTHROPIC_BASE_URL
auth_token = ""                # Claude Code 的 ANTHROPIC_AUTH_TOKEN
disable_nonessential_traffic = true   # 设置 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
dangerously_skip_permissions = true   # 启动时添加 --dangerously-skip-permissions

[codex]
default_model = ""             # Codex 默认模型（空 = 使用 Codex 自身默认值）
full_auto = false              # false = --yolo（无限制），true = --full-auto（沙箱）
backend = "app_server"         # Codex backend：默认 app_server，可选 exec_json
app_server_url = "stdio://"    # app_server transport，默认 stdio://
codex_home = ""                # 可选，覆盖 CODEX_HOME
app_server_workspaces = []     # 可选，命中的工作目录强制走 app_server

[store]
db_path = "rhcode.db"          # SQLite 数据库路径
type = ""                      # 事件存储类型："" / "sqlite"（默认）或 "redis"
redis_url = ""                 # Redis 地址（仅 type="redis" 时使用），如 "localhost:6379"

[scheduler]
enabled = false                # 是否启用定时任务调度
tick_interval_secs = 60        # 调度器轮询间隔（秒）

[hooks]
pre_tool_use = ""              # 自定义 PreToolUse hook 脚本路径
post_tool_use = ""             # 自定义 PostToolUse hook 脚本路径
notification = ""              # 自定义 Notification hook 脚本路径
```

### 配置项详细说明

#### `[server]`

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `port` | int | 8080 | HTTP 服务监听端口 |
| `auth_token` | string | "" | Bearer Token，设置后所有 API/WebSocket 请求需携带 Authorization 头或 ?token= 参数 |

#### `[session]`

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `default_workspace` | string | "~/projects" | 未指定 workspace 时使用的默认目录 |
| `idle_timeout_mins` | int | 30 | 会话空闲 N 分钟后自动暂停 |
| `zombie_timeout_mins` | int | 15 | Agent 进程无响应 N 分钟后标记为异常 |

#### `[approval]`

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `timeout_secs` | int | 300 | 审批请求 N 秒后自动拒绝 |
| `mode` | string | "permissive" | 全局默认审批模式，可被会话级 /mode 命令覆盖 |

#### `[store]`

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `db_path` | string | "rhcode.db" | SQLite 数据库文件路径 |
| `type` | string | "" | 事件存储后端。"sqlite" 或空 = SQLite，"redis" = Redis Streams |
| `redis_url` | string | "" | Redis 服务器地址（如 "localhost:6379"），仅 type="redis" 时生效。连接失败自动降级到 SQLite |

#### `[scheduler]`

| 字段 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `enabled` | bool | false | 是否启动定时任务调度器 |
| `tick_interval_secs` | int | 60 | 调度器检查周期（秒），值越小精度越高 |

---

## 审批模式

审批模式控制 Agent 在执行操作前是否需要人工确认。通过配置文件 `[approval].mode` 设置全局默认，也可在运行时通过 API 或 IM 命令按会话动态切换。

### 三种模式对比

| 操作类型 | strict | moderate | permissive |
|----------|--------|----------|------------|
| 读取文件 / 搜索 | 自动通过 | 自动通过 | 自动通过 |
| 写入 / 编辑文件 | **需审批** | 自动通过 | 自动通过 |
| 安全 Bash 命令 | **需审批** | 自动通过 | 自动通过 |
| 危险 Bash (rm -rf, mkfs, dd, \| sh...) | **需审批** | **需审批** | 自动通过 |

### 危险命令检测规则

以下 Bash 命令模式被判定为危险（不区分大小写）：

```
rm -rf, rm -r, rmdir, dd if=, mkfs, format,
shutdown, reboot, kill -9, chmod 777, chown,
fork bomb (:(){:|:&};:), > /dev/sd, | sh, | bash
```

### Codex ExecPolicy 映射

审批模式会动态生成 Codex 的 `execpolicy.toml`：

| 模式 | default 策略 | 效果 |
|------|-------------|------|
| strict | `deny` | 仅允许 cat/ls/head/tail/grep/find/pwd/which/echo/git status/diff/log |
| moderate | `ask` | 允许读取，拒绝 rm/mkfs/dd，其余询问 |
| permissive | `allow` | 允许一切 |

### 审批生命周期

1. Agent 尝试执行操作 → Hook 拦截
2. 如需审批 → 创建审批请求，推送到 Web UI + IM
3. 用户通过 Web 按钮 / IM 按钮 / API 批准或拒绝
4. 超时未处理 → 自动拒绝（视为拒绝）
5. 审批结果写回 Hook → Agent 继续或被阻止

### 审批严重度

| 严重度 | 触发条件 | 标识 |
|--------|---------|------|
| low | 读取/搜索操作 | 绿色 |
| medium | 文件写入/编辑/安全 Bash | 黄色 |
| high | 危险 Bash 命令 | 红色 |

---

## API 参考

所有 API 端点（除 Hook 端点外）均受 Bearer Token 认证保护（当 `[server].auth_token` 非空时）。

认证方式：
- HTTP 请求头：`Authorization: Bearer <token>`
- 查询参数：`?token=<token>`

### 会话管理

#### `POST /api/sessions` — 创建会话

```json
// 请求
{ "name": "my-project", "agent_type": "claude", "workspace": "/home/user/project" }

// 响应 201
{ "id": "sess-1709...", "name": "my-project", "agent_type": "claude", "status": "starting", "workspace": "/home/user/project", ... }
```

| 字段 | 必填 | 说明 |
|------|------|------|
| `name` | 是 | 会话名称 |
| `agent_type` | 是 | `"claude"` 或 `"codex"` |
| `workspace` | 否 | 工作目录，默认为 `[session].default_workspace/<name>` |

#### `GET /api/sessions` — 列出所有会话

```json
// 响应 200
[ { "id": "sess-...", "name": "...", "status": "running", ... } ]
```

#### `GET /api/sessions/{id}` — 获取会话详情

#### `DELETE /api/sessions/{id}` — 停止并删除会话

#### `POST /api/sessions/{id}/pause` — 暂停会话

#### `POST /api/sessions/{id}/resume` — 恢复会话

#### `POST /api/sessions/{id}/input` — 发送输入

```json
// 请求
{ "input": "请帮我重构 main.go" }
```

#### `POST /api/sessions/{id}/stop` — 停止会话

#### `PUT /api/sessions/{id}/mode` — 切换审批模式

```json
// 请求
{ "mode": "strict" }

// 响应 200
{ "status": "ok", "mode": "strict" }
```

`mode` 可选值：`"strict"` / `"moderate"` / `"permissive"`

#### `POST /api/sessions/{id}/review` — 启动代码审查

```json
// 请求（可选 body）
{ "agent_type": "codex" }

// 响应 200
{ "status": "ok", "review": "审查输出内容..." }
```

- `agent_type` 可选，默认使用对端引擎（当前 Claude 则用 Codex 审查，反之亦然）
- 审查 Agent 以只读模式运行（write/bash/edit 操作自动阻止）

### 审批管理

#### `GET /api/approvals` — 列出待审批

#### `POST /api/approvals/{id}/approve` — 批准

#### `POST /api/approvals/{id}/reject` — 拒绝

### 审计日志

#### `GET /api/audit` — 查询审计记录

| 查询参数 | 类型 | 默认值 | 说明 |
|----------|------|--------|------|
| `session_id` | string | "" | 按会话 ID 过滤 |
| `action` | string | "" | 按动作类型过滤 |
| `actor` | string | "" | 按操作者过滤 |
| `limit` | int | 100 | 返回条数上限 |
| `offset` | int | 0 | 分页偏移 |

审计动作类型：

| 动作 | 说明 |
|------|------|
| `session.create` | 创建会话 |
| `session.pause` | 暂停会话 |
| `session.resume` | 恢复会话 |
| `session.stop` | 停止会话 |
| `approval.request` | 请求审批 |
| `approval.resolve` | 审批决议 |
| `mode.change` | 切换审批模式 |
| `review.start` | 启动审查 |
| `review.complete` | 审查完成 |

### 定时任务

#### `POST /api/schedules` — 创建定时任务

```json
// 请求
{
  "name": "daily-review",
  "cron_expr": "0 9 * * *",
  "agent_type": "claude",
  "workspace": "/home/user/project",
  "prompt": "请检查今天的代码变更，输出审查报告",
  "enabled": true
}
```

| 字段 | 必填 | 说明 |
|------|------|------|
| `name` | 是 | 任务名称 |
| `cron_expr` | 是 | Cron 表达式（见[定时任务](#定时任务)） |
| `agent_type` | 是 | `"claude"` 或 `"codex"` |
| `workspace` | 是 | 工作目录 |
| `prompt` | 否 | 启动后自动发送的提示词 |
| `enabled` | 否 | 是否启用（默认 true） |

#### `GET /api/schedules` — 列出所有定时任务

#### `GET /api/schedules/{id}` — 获取定时任务详情

#### `DELETE /api/schedules/{id}` — 删除定时任务

### 项目管理

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/projects` | 创建项目 |
| GET | `/api/projects` | 列出所有项目 |
| GET | `/api/projects/{id}` | 获取项目详情 |
| DELETE | `/api/projects/{id}` | 删除项目 |

#### `POST /api/projects` — 创建项目

```json
{ "name": "my-project", "description": "项目描述" }
```

### 工作空间管理

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/workspaces` | 创建工作空间 |
| GET | `/api/workspaces?project_id=xxx` | 列出工作空间 |
| GET | `/api/workspaces/{id}` | 获取工作空间详情 |
| DELETE | `/api/workspaces/{id}` | 删除工作空间 |

#### `POST /api/workspaces` — 创建工作空间

```json
{ "project_id": "proj-xxx", "name": "frontend", "path": "/home/user/project", "description": "" }
```

### 运行时节点管理

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/runtime-nodes` | 注册运行时节点 |
| GET | `/api/runtime-nodes` | 列出所有节点 |
| GET | `/api/runtime-nodes/{id}` | 获取节点详情 |
| DELETE | `/api/runtime-nodes/{id}` | 删除节点 |

### 技能管理

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/skills` | 创建技能 |
| GET | `/api/skills` | 列出所有技能 |
| GET | `/api/skills/{id}` | 获取技能详情 |
| DELETE | `/api/skills/{id}` | 删除技能 |

#### `POST /api/skills` — 创建技能

```json
{ "name": "code-review", "type": "prompt", "description": "代码审查", "content": "请审查以下代码变更..." }
```

### 任务管理

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/tasks` | 创建任务 |
| GET | `/api/tasks?project_id=xxx` | 列出任务 |
| GET | `/api/tasks/{id}` | 获取任务详情 |
| DELETE | `/api/tasks/{id}` | 删除任务 |
| POST | `/api/tasks/{id}/retry` | 重试失败任务 |
| POST | `/api/tasks/{id}/cancel` | 取消运行中任务 |

#### `POST /api/tasks` — 创建任务

```json
{
  "project_id": "proj-xxx",
  "workspace_id": "ws-xxx",
  "title": "重构错误处理",
  "kind": "prompt",
  "input": "请重构 utils.go 中的错误处理逻辑",
  "agent_type": "claude"
}
```

`kind` 可选值：`"prompt"`（直接输入）或 `"skill"`（引用技能模板）。当 `kind = "skill"` 时需提供 `skill_id`。

### Hook 端点（内部，无认证）

Agent CLI 内部调用，不需要认证。

| 方法 | 路径 | 说明 |
|------|------|------|
| POST | `/api/hooks/pre-tool-use?session_id=xxx` | 工具执行前拦截 |
| POST | `/api/hooks/notification?session_id=xxx` | 通知回调 |

---

## WebSocket 接口

### `/ws/session/{id}` — 终端 I/O

双向 WebSocket，用于实时终端交互。

**客户端 → 服务端**（JSON 消息）：

```json
{ "type": "input", "data": "hello\n" }
{ "type": "resize", "rows": 24, "cols": 80 }
```

**服务端 → 客户端**：格式化的 Agent 输出流（文本）。对于 RuntimeAdapter 会话，输出为结构化事件的文本格式，如 `[tool:write] main.go`、`[tool-result:write] ✓ success`。

认证：连接时需携带 `?token=<auth_token>` 参数。

### `/ws/session-events/{id}` — 结构化事件流

单向推送，实时接收会话的 runtime 结构化事件。

**服务端 → 客户端**（JSON 消息）：

```json
{ "session_id": "sess-xxx", "type": "assistant.text", "timestamp": "...", "text": "我来帮你重构" }
{ "session_id": "sess-xxx", "type": "tool.use", "tool_name": "write", "tool_input": "main.go" }
{ "session_id": "sess-xxx", "type": "tool.result", "tool_name": "write", "tool_success": true, "tool_result": "" }
```

事件类型：`session.started` / `session.ready` / `assistant.text` / `assistant.thinking` / `tool.use` / `tool.result` / `permission.request` / `permission.resolved` / `session.done` / `session.error`

认证：同上，需 `?token=` 参数。

### `/ws/events` — 全局事件流

单向推送，实时接收所有系统事件。

| 查询参数 | 说明 |
|----------|------|
| `after` | 从指定事件 ID 之后重放（用于断线重连） |

事件类型：`session.created` / `session.paused` / `session.resumed` / `session.stopped` / `approval.requested` / `approval.resolved` / `session.review` / `schedule.created` / `schedule.deleted`

认证：同上，需 `?token=` 参数。

---

## IM 机器人命令

Telegram 和飞书支持相同的命令集。Telegram 使用英文回复，飞书使用中文回复。

### 会话管理

| 命令 | 语法 | 说明 |
|------|------|------|
| `/new` | `/new <claude\|codex> <name> [workspace]` | 创建新会话 |
| `/list` | `/list` | 列出所有会话 |
| `/switch` | `/switch <session-id-prefix>` | 切换活跃会话（ID 前缀匹配） |
| `/stop` | `/stop` | 停止当前活跃会话 |
| `/pause` | `/pause` | 暂停当前活跃会话 |
| `/resume` | `/resume` | 恢复当前活跃会话 |
| `/dir` | `/dir` | 显示当前会话的工作目录 |

### 审批与审查

| 命令 | 语法 | 说明 |
|------|------|------|
| `/mode` | `/mode [strict\|moderate\|permissive]` | 查看或切换审批模式 |
| `/review` | `/review [claude\|codex]` | 启动代码审查（默认使用对端引擎） |

### 其他

| 命令 | 语法 | 说明 |
|------|------|------|
| `/help` | `/help` | 显示帮助 |
| 自由文本 | 直接输入文字 | 作为输入发送到当前活跃会话 |

### 审批交互

当 Agent 请求审批时，IM 机器人会推送消息并附带操作按钮：

- **Telegram**：内联键盘按钮「Approve」/「Reject」
- **飞书**：卡片按钮「批准」/「拒绝」

### 使用流程示例

```
用户: /new claude my-app
Bot:  Session created: my-app [claude] /home/user/projects/my-app (sess-abc123)

用户: 帮我重构 utils.go 中的错误处理
Bot:  (输入已发送，Agent 开始工作)

用户: /mode strict
Bot:  Approval mode set to strict

用户: /review
Bot:  Code review (codex): 代码整体结构良好，建议...

用户: /stop
Bot:  Session my-app stopped.
```

---

## 定时任务

启用调度器需要在配置中设置 `[scheduler].enabled = true`。

### Cron 表达式格式

支持简化的 5 字段格式：

```
分  时  日  月  周
*   *   *   *   *
```

| 字段 | 位置 | 范围 | 支持语法 |
|------|------|------|----------|
| 分 | 1 | 0-59 | `*`, `5`, `*/15`, `1,15,30`, `0-30` |
| 时 | 2 | 0-23 | `*`, `9`, `*/6`, `9,18` |
| 日 | 3 | 1-31 | `*`, `1`, `*/5` |
| 月 | 4 | 1-12 | `*`, `1` |
| 周 | 5 | 0-6 | `*`, `1` (0=周日) |

### 预定义别名

| 别名 | 等价于 | 说明 |
|------|--------|------|
| `@hourly` | `0 * * * *` | 每小时执行 |
| `@daily` | `0 0 * * *` | 每天零点执行 |
| `@weekly` | `0 0 * * 0` | 每周日零点执行 |

### 示例

```
0 9 * * *          # 每天早上 9 点
*/15 * * * *       # 每 15 分钟
0 9,18 * * 1-5     # 工作日 9 点和 18 点
@daily             # 每天零点
```

### 工作流程

1. 调度器按 `tick_interval_secs` 周期检查所有 Schedule
2. 匹配当前时间的 Schedule 触发 `fire()`
3. 创建名为 `cron:<schedule-name>` 的临时会话
4. 如 Schedule 有 `prompt`，自动发送到会话
5. 更新 Schedule 的 `last_run_at` 和 `next_run_at`

---

## 审计日志

所有关键操作均记录审计日志，用于回溯和合规。审计写入为 best-effort 模式，不会阻塞主流程。

### 记录的动作

| 动作 | 触发时机 |
|------|---------|
| `session.create` | 创建会话 |
| `session.pause` | 暂停会话 |
| `session.resume` | 恢复会话 |
| `session.stop` | 停止会话 |
| `approval.request` | Agent 请求审批 |
| `approval.resolve` | 审批被批准/拒绝/超时 |
| `mode.change` | 切换审批模式 |
| `review.start` | 启动代码审查 |
| `review.complete` | 代码审查完成 |

### 查询

通过 `GET /api/audit` 查询，支持 `session_id`、`action`、`actor`、`limit`、`offset` 参数过滤。

---

## 自定义 Hook 脚本

通过 `[hooks]` 配置段，可以在 Agent 的 Hook 流程中注入自定义脚本，与内置 Hook 并行执行。

```toml
[hooks]
pre_tool_use = "/usr/local/bin/rhcode-pre-hook.sh"
post_tool_use = "/usr/local/bin/rhcode-post-hook.sh"
notification = "/usr/local/bin/rhcode-notify.sh"
```

脚本在 Claude Code 的 `settings.json` hooks 配置中，追加在内置 curl Hook 之后。Codex 引擎暂不支持自定义 Hook 脚本。

---

## 事件存储

事件引擎支持两种后端：

### SQLite（默认）

事件存储在 `[store].db_path` 指定的 SQLite 数据库中，无需额外依赖。

### Redis Streams

```toml
[store]
type = "redis"
redis_url = "localhost:6379"
```

- 使用 `XADD` 写入，`MAXLEN ~10000` 自动裁剪
- 使用 `XREVRANGE` 读取最新事件
- 连接失败时自动降级到 SQLite 并记录警告日志

---

## Web UI

内嵌 Next.js SPA，构建后嵌入 Go 二进制，零外部依赖部署。

### 功能

- 会话列表与创建
- xterm.js 实时终端
- 结构化 Session Events 视图
- 审批面板（批准/拒绝）
- 审批模式切换
- 代码审查触发
- Project / Workspace / Skill / Task 工作台

### 构建

```bash
bash scripts/build-web.sh
go build -o rhcode ./cmd/rhcode
```

### 访问认证

当 `[server].auth_token` 非空时：
- 页面 URL 需携带 `?token=<token>` 参数
- Token 自动保存到 localStorage，后续请求自动携带
- WebSocket 连接自动附带认证参数
- 断线自动重连（指数退避，1s → 30s 上限）

---

## 架构

```
                    ┌─────────────┐
                    │   Web UI    │ (内嵌 SPA / Next.js)
                    └──────┬──────┘
                           │ REST + WebSocket
                    ┌──────▼──────┐
                    │  API Server │ (net/http + Bearer Auth)
                    └──────┬──────┘
               ┌───────────┼───────────┐
        ┌──────▼──┐  ┌─────▼─────┐  ┌──▼──────┐
        │  Hook   │  │ Approval  │  │ Session │
        │ Handler │  │  Broker   │  │ Manager │
        └────┬────┘  └─────┬─────┘  └────┬────┘
             │             │              │
        ┌────▼─────────────▼──────────────▼────┐
        │           Event Engine                │
        │     (SQLite / Redis Streams)          │
        └────┬─────────────┬───────────────────┘
             │             │
     ┌───────▼──┐    ┌────▼─────┐    ┌──────────┐
     │ Telegram │    │  Feishu  │    │ Scheduler│
     │   Bot    │    │   Bot    │    │  (Cron)  │
     └──────────┘    └──────────┘    └──────────┘
```

### 核心组件

| 组件 | 职责 |
|------|------|
| **Session Manager** | 会话生命周期管理，Agent 进程启停，审批模式切换 |
| **Hook Handler** | 拦截 Agent 工具调用，按模式决定 allow/block/ask |
| **Approval Broker** | 审批请求的创建、路由、超时、决议 |
| **Event Engine** | 事件发布/订阅，支持 SQLite 和 Redis Streams 后端 |
| **Scheduler** | Cron 调度，自动触发会话和提示词 |
| **Audit Logger** | 操作审计，best-effort 持久化 |

### 会话进程模型

```
Session Manager
  ├── Agent Adapter (Claude / Codex)
  │     └── PTY Process (claude / codex CLI)
  ├── Hook Config (.claude/settings.json 或 .codex/execpolicy.toml)
  ├── Approval Mode (strict / moderate / permissive)
  └── Dispatcher (输出扇出到 WebSocket + IM)
```

---

## 安全注意事项

1. **生产环境务必设置 `auth_token`** — 空值意味着任何人可以访问 API 和创建会话
2. **限制 IM Bot 用户** — 设置 `[telegram].allowed_ids` 防止未授权用户操作
3. **strict 模式适合高安全场景** — 所有写操作和 Bash 命令均需审批
4. **审批超时即拒绝** — 超时未处理的审批请求自动拒绝，Agent 不会无限等待
5. **审查 Agent 只读** — `/review` 创建的 Agent 以 `review-` 前缀标记，Hook 层面强制阻止所有写操作
6. **Workspace 并发** — 当前同一 Workspace 可以被多个会话同时使用（仅有警告日志），建议避免对同一目录并发操作
7. **Redis 降级** — 配置 Redis 事件存储时，连接失败会自动降级到 SQLite，不会中断服务
8. **Hook 端点无认证** — `/api/hooks/*` 端点不要求认证，因为它们由本地 Agent CLI 调用；确保服务不暴露到公网或通过防火墙限制访问

---

## License

MIT
