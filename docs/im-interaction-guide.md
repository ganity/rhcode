# rhcode IM 交互指南

rhcode 支持 **Telegram** 和 **飞书（Feishu/Lark）** 两种 IM 渠道，功能完全对等。Telegram 使用英文回复，飞书使用中文回复。

---

## 目录

- [快速配置](#快速配置)
- [命令一览](#命令一览)
- [命令详细说明](#命令详细说明)
- [审批交互](#审批交互)
- [审批模式说明](#审批模式说明)
- [自由文本输入](#自由文本输入)
- [完整使用流程](#完整使用流程)
- [常见问题](#常见问题)

---

## 快速配置

### Telegram Bot

1. 在 Telegram 中找 [@BotFather](https://t.me/BotFather) 创建 Bot，获取 Token
2. 获取你的 Telegram User ID（可向 @userinfobot 发消息查询）
3. 在 `config.toml` 中配置：

```toml
[telegram]
token = "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
allowed_ids = [123456789]   # 允许的用户 ID，空列表 = 允许所有人
```

4. 重启 rhcode 服务

### 飞书 Bot

1. 在飞书开放平台创建自定义机器人，获取 Webhook URL 和签名密钥
2. 在 `config.toml` 中配置：

```toml
[feishu]
webhook_url = "https://open.feishu.cn/open-apis/bot/v2/hook/xxxxxx"
secret = "your-signature-secret"
```

3. 配置事件订阅：将 `POST /api/hooks/feishu` 作为回调地址
4. 重启 rhcode 服务

---

## 命令一览

| 命令 | 语法 | 需要活跃会话 | 说明 |
|------|------|:----------:|------|
| `/new` | `/new <claude\|codex> <名称> [目录]` | 否 | 创建新会话 |
| `/list` | `/list` | 否 | 列出所有会话 |
| `/switch` | `/switch <ID前缀>` | 否 | 切换活跃会话 |
| `/stop` | `/stop` | 是 | 停止活跃会话 |
| `/pause` | `/pause` | 是 | 暂停活跃会话 |
| `/resume` | `/resume` | 是 | 恢复活跃会话 |
| `/dir` | `/dir` | 是 | 显示工作目录 |
| `/mode` | `/mode [strict\|moderate\|permissive]` | 是 | 查看/设置审批模式 |
| `/review` | `/review [claude\|codex]` | 是 | 代码审查 |
| `/help` | `/help` | 否 | 显示帮助 |
| 自由文本 | 直接输入文字 | 是 | 发送到活跃会话 |

---

## 命令详细说明

### `/new` — 创建新会话

创建一个 AI 编码会话，并自动设为当前活跃会话。

**语法：**

```
/new <claude|codex> <名称> [工作目录]
```

**参数：**

| 参数 | 必填 | 说明 |
|------|:----:|------|
| `claude\|codex` | 是 | 选择 AI 引擎 |
| `名称` | 是 | 会话名称（用于标识） |
| `工作目录` | 否 | 项目目录路径。默认为 `~/projects/<名称>` |

**示例：**

```
/new claude my-app                              → 在 ~/projects/my-app 创建 Claude 会话
/new codex api-server /home/user/api-server     → 在指定目录创建 Codex 会话
```

**Telegram 回复：**
```
Created session 'my-app' (claude) in ~/projects/my-app
Session ID: sess-1709856...
```

**飞书回复：**
```
已创建会话 'my-app' (claude) 在 ~/projects/my-app
会话ID: sess-1709856...
```

---

### `/list` — 列出所有会话

显示当前所有会话的状态概览。

**语法：**

```
/list
```

**输出格式：**

```
- my-app [claude] running (sess-1709856...)
- api-server [codex] paused (sess-1709872...)
```

每行包含：名称、引擎类型、状态、ID（前 12 位）。

---

### `/switch` — 切换活跃会话

切换你的活跃会话。大多数命令作用于活跃会话，因此需要先切换。

**语法：**

```
/switch <会话ID前缀>
```

**参数：**

| 参数 | 必填 | 说明 |
|------|:----:|------|
| `会话ID前缀` | 是 | 会话 ID 的前几个字符即可匹配，无需输入完整 ID |

**示例：**

```
/switch sess-1709        → 匹配以 sess-1709 开头的会话
/switch abc              → 匹配以 abc 开头的会话
```

**Telegram 回复：**
```
Switched to session 'my-app' (sess-1709856...)
```

**飞书回复：**
```
已切换到会话 'my-app' (sess-1709856...)
```

> 提示：使用 `/list` 查看会话 ID，然后复制前几位即可。

---

### `/stop` — 停止活跃会话

终止活跃会话的 Agent 进程，清除活跃会话绑定。

**语法：**

```
/stop
```

> 注意：停止后该会话无法恢复，需要重新 `/new` 创建。

---

### `/pause` — 暂停活跃会话

暂停 Agent 进程，释放部分资源。暂停的会话可以稍后恢复。

**语法：**

```
/pause
```

---

### `/resume` — 恢复活跃会话

恢复之前暂停的会话，Agent 进程继续运行。

**语法：**

```
/resume
```

> 提示：空闲超时（默认 30 分钟）后会话会自动暂停，可用此命令恢复。

---

### `/dir` — 显示工作目录

查看当前活跃会话的工作目录路径。

**语法：**

```
/dir
```

**回复示例：**
```
Working directory: /home/user/my-app
```

---

### `/mode` — 查看/设置审批模式

查看当前审批模式，或切换到新的模式。审批模式控制 Agent 执行操作前是否需要人工确认。

**语法：**

```
/mode                          → 查看当前模式
/mode strict                   → 切换为严格模式
/mode moderate                 → 切换为适度模式
/mode permissive               → 切换为宽松模式
```

**三种模式对比：**

| 操作 | strict | moderate | permissive |
|------|--------|----------|------------|
| 读取文件 | 自动通过 | 自动通过 | 自动通过 |
| 写入/编辑文件 | **需审批** | 自动通过 | 自动通过 |
| 安全 Bash 命令 | **需审批** | 自动通过 | 自动通过 |
| 危险 Bash (rm -rf 等) | **需审批** | **需审批** | 自动通过 |

**查看模式回复示例：**
```
Engine: claude | Approval mode: moderate (default)
```

**切换模式回复示例：**
```
Approval mode set to: strict (engine: claude)
```

> 详见 [审批模式说明](#审批模式说明)。

---

### `/review` — 代码审查

启动一个临时的只读 Agent，对当前会话的工作目录进行代码审查。

**语法：**

```
/review                 → 自动使用对端引擎审查
/review claude          → 指定用 Claude 审查
/review codex           → 指定用 Codex 审查
```

**参数：**

| 参数 | 必填 | 说明 |
|------|:----:|------|
| `claude\|codex` | 否 | 审查引擎类型。省略则自动选择对端引擎 |

**自动选择规则：**
- 当前会话为 Claude → 使用 Codex 审查
- 当前会话为 Codex → 使用 Claude 审查

**审查特点：**
- 审查 Agent 为只读模式，所有写入/bash 操作被自动阻止
- 审查结果在 IM 中展示（Telegram 限 1500 字符，飞书限 2000 字符）
- 审查完成后审查 Agent 自动销毁

**回复示例：**
```
Code Review:
```
代码整体结构良好。建议以下改进：
1. main.go:42 - 错误处理可以更细致
2. utils.go:15 - 建议提取公共函数
...
```
```

---

### `/help` — 显示帮助

显示所有可用命令的简要说明。

**语法：**

```
/help
```

---

## 审批交互

当 Agent 需要执行需要审批的操作时，IM 机器人会主动推送审批请求。

### 推送消息格式

**Telegram：**

```
🔴 Approval Required [high]
Tool: bash
Description: rm -rf /tmp/old-builds
Session: sess-1709856...
```

附带两个内联按钮：**Approve** / **Reject**

**飞书：**

```
🔴 审批请求 [high]
工具: bash
描述: rm -rf /tmp/old-builds
会话: sess-1709856...
级别: high
```

附带两个卡片按钮：**批准** / **拒绝**

### 严重度标识

| 标识 | 严重度 | 典型场景 |
|------|--------|---------|
| 🟢 | low | 读取/搜索操作 |
| 🟡 | medium | 文件写入/编辑、安全 Bash 命令 |
| 🔴 | high | 危险 Bash 命令 (rm -rf, mkfs, \| sh 等) |

### 审批操作

- **批准** → Agent 立即继续执行该操作
- **拒绝** → Agent 被阻止，操作不会执行
- **超时** → 默认 300 秒后自动拒绝（配置 `[approval].timeout_secs`）

### 审批结果通知

操作完成后，IM 会推送结果通知：

**Telegram：**
```
Approved: bash (rm -rf /tmp/old-builds)
```

**飞书：**
```
审批已批准
工具: bash
描述: rm -rf /tmp/old-builds
渠道: feishu
```

### 审批来源

同一个审批请求会同时推送到所有渠道（Web UI + Telegram + 飞书），任一渠道的批准/拒绝都会立即生效，其他渠道会收到已处理的通知。

---

## 审批模式说明

审批模式决定了 Agent 在执行操作前是否需要等待人工确认。

### strict（严格模式）

适合高安全要求场景，如生产环境代码仓库。

- 所有写入操作（write、edit、multiedit）需审批
- 所有 Bash 命令需审批
- 仅读取和搜索操作自动通过

### moderate（适度模式，默认）

适合日常开发场景，平衡效率和安全。

- 文件写入/编辑操作自动通过
- 安全 Bash 命令自动通过
- 仅危险 Bash 命令需审批（rm -rf、mkfs、dd、\| sh 等）

### permissive（宽松模式）

适合实验/原型场景，追求最高效率。

- 所有操作自动通过
- 无任何审批拦截

### 危险命令检测

以下 Bash 命令模式在 moderate 模式下会触发审批：

```
rm -rf, rm -r, rmdir, dd if=, mkfs, format,
shutdown, reboot, kill -9, chmod 777, chown,
fork bomb (:(){:|:&};:), > /dev/sd, | sh, | bash
```

### 切换方式

- IM 命令：`/mode strict`、`/mode moderate`、`/mode permissive`
- Web API：`PUT /api/sessions/{id}/mode` + `{"mode": "strict"}`
- 配置文件全局默认：`[approval].mode = "moderate"`

---

## 自由文本输入

任何不以 `/` 开头的文本都会被直接发送到当前活跃会话的 Agent 标准输入。

**示例：**

```
帮我重构 main.go 中的错误处理
```

等价于在 Agent 终端中直接输入这段文字并回车。

> 注意：发送后不会收到即时回复。Agent 的输出通过终端/事件流查看，IM 仅推送审批请求和重要通知。

---

## 完整使用流程

### 场景：通过 Telegram 远程编码

```
1. 创建会话
   用户: /new claude my-project
   Bot:  Created session 'my-project' (claude) in ~/projects/my-project
         Session ID: sess-abc12345

2. 发送编码指令
   用户: 请帮我实现一个 HTTP 服务器，监听 8080 端口
   Bot:  (Agent 开始工作，输出到终端)

3. 审批请求到达
   Bot:  🟡 Approval Required [medium]
         Tool: write
         Description: main.go
         Session: sess-abc12345
         [Approve] [Reject]
   用户: (点击 Approve)

   Bot:  Approved: write (main.go)

4. 查看当前模式
   用户: /mode
   Bot:  Engine: claude | Approval mode: moderate (default)

5. 切换到严格模式
   用户: /mode strict
   Bot:  Approval mode set to: strict (engine: claude)

6. 代码审查
   用户: /review
   Bot:  Code Review:
         ```codex 对代码的审查结果...```

7. 暂停会话（去开会）
   用户: /pause
   Bot:  Session paused.

8. 恢复会话
   用户: /resume
   Bot:  Session resumed.

9. 停止会话
   用户: /stop
   Bot:  Session stopped.
```

### 场景：管理多个会话

```
1. 创建两个会话
   用户: /new claude frontend
   Bot:  Created session 'frontend' (claude) ...

   用户: /new codex backend
   Bot:  Created session 'backend' (codex) ...

2. 查看所有会话
   用户: /list
   Bot:  - frontend [claude] idle (sess-aaa111...)
         - backend [codex] working (sess-bbb222...)

3. 切换到 frontend 会话
   用户: /switch aaa1
   Bot:  Switched to session 'frontend' (sess-aaa111...)

4. 给 frontend 发送指令
   用户: 优化首页加载性能

5. 切换到 backend 会话
   用户: /switch bbb2
   Bot:  Switched to session 'backend' (sess-bbb222...)

6. 给 backend 发送指令
   用户: 添加用户认证中间件
```

---

## 常见问题

### Q: 忘记会话 ID 怎么办？

使用 `/list` 命令查看所有会话及其 ID 前缀，然后用 `/switch <前几位>` 切换。

### Q: 没有活跃会话时发送文字会怎样？

会收到提示：`No active session. Use /switch first.` / `没有活跃会话。请先使用 /switch 切换。`

### Q: 审批超时会怎样？

审批请求默认 300 秒后自动拒绝，Agent 不会无限等待。可在 `config.toml` 中调整 `[approval].timeout_secs`。

### Q: 多人可以操作同一个会话吗？

可以。多个用户的 `/switch` 可以指向同一个会话，所有用户共享审批推送。任一用户的审批操作都生效。

### Q: 审批推送在 IM 断连时会丢失吗？

不会。rhcode 在 IM 断连期间会缓存审批推送消息（最多 50 条），重连后自动发送。

### Q: 飞书 Bot 回复内容截断了吗？

是的。Telegram 消息限制约 1500 字符，飞书限制约 2000 字符。完整输出请通过 Web UI 终端查看。

### Q: allowed_ids 为空是什么意思？

`allowed_ids = []` 表示允许所有 Telegram 用户与 Bot 交互。生产环境建议设置白名单。

### Q: /review 的审查结果可靠吗？

审查 Agent 以只读模式运行（write/bash/edit 操作被 Hook 层面强制阻止），不会修改你的代码。但审查质量取决于 AI 模型的能力，建议作为辅助参考。

### Q: 如何查看 Agent 的实时输出？

IM 不支持实时输出流。请通过 Web UI（`http://localhost:8080`）的终端面板查看 Agent 实时输出。
