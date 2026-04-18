# rhcode v2 架构方案

本文件定义 `rhcode` 的下一阶段架构方向，作为后续重构与迭代的基线。

目标不是推翻现有系统重写，而是在保留已有可用能力的前提下，逐步把 `rhcode` 从“PTY 驱动的远程终端托管器”重构为“本地优先的 Agent Control Plane”。

说明：

- 本文中的 v2 路线已开始落地
- 当前代码库已经完成 Runtime Layer、runtime-first SessionManager、以及飞书/Telegram 的 runtime event 驱动输出
- 当前代码库已经完成 dual-channel session event API，以及 Task Layer 的基础数据模型与 CRUD 骨架
- 未完成部分主要是更深的平台化能力、任务编排能力与多 Runtime 管理能力

---

## 1. 背景

当前 `rhcode` 已具备以下基础能力：

- 本地创建和管理 Claude Code / Codex 会话
- Web UI 和 WebSocket 终端
- Hook 审批与审批路由
- Telegram / 飞书作为远程控制入口
- 事件持久化、调度器、审计日志

但在继续扩展飞书、Codex、Claude Code 等场景时，已经暴露出明显的架构问题：

- 平台层直接消费 PTY 原始输出
- Agent 输出和平台渲染强耦合
- 交互式 TUI 输出无法稳定映射到 IM
- 不同 Agent CLI 的协议差异没有被隔离
- Session、Approval、Platform、Task 等边界不够清晰
- 一旦上游 CLI 参数或输出格式变化，系统容易整体失稳

最典型的问题是：

- Codex 的交互 TUI 输出包含 ANSI / OSC / alt-screen 控制序列
- 这些内容不适合直接发送到飞书或 Telegram
- 继续增强 PTY 清洗只能缓解症状，不能解决根因

根因是：`rhcode` 目前仍然以“终端输出”为核心抽象，而不是以“结构化 Agent 事件”为核心抽象。

---

## 2. 重新定义 rhcode

`rhcode` v2 的定位建议为：

- 本地优先的 Agent Control Plane
- 以远程控制、审批、会话管理为第一优先级
- 以结构化 Agent 事件作为系统内部通用协议
- 平台层只负责渲染，不处理终端协议细节
- 后续可向任务平台与多 Agent 编排演进

换句话说，`rhcode` 不应再被理解为：

- “远程终端托管器”

而应被理解为：

- “本地 Agent Runtime + Session Orchestrator + Remote Control Interfaces”

---

## 3. 参考项目与借鉴方向

### cc-connect

适合借鉴：

- IM 平台接入经验
- Codex 通过 `codex exec --json` 获取结构化输出
- Claude Code 通过 `stream-json` 协议获取结构化事件
- 平台层只渲染文本、卡片、进度，而不处理 PTY 原始字节

不建议直接照搬：

- 大量平台与功能组合后的工程复杂度
- 以 IM 为产品中心的全部产品决策

### Multica

适合借鉴：

- Runtime / Agent / Task / Workspace 的边界设计
- 本地 daemon 与中心平台分离的思路
- 后续平台化、任务化、技能化的发展方向

不建议直接照搬：

- 当前阶段就引入完整任务平台复杂度
- 过早构建完整的多用户、多项目、多 Runtime 管理系统

### agentapi

适合借鉴：

- 给 Agent Runtime 暴露统一 API 的方式
- 把 CLI Agent 包装成稳定的 HTTP / Event 接口

### CAO

适合借鉴：

- 多 Agent orchestration
- handoff / assign / message 的编排模型

但不作为 `rhcode` 当前阶段的第一优先级。

---

## 4. 总体设计原则

### 4.1 结构化优先

系统内部统一以结构化事件流驱动，而不是以 PTY 文本驱动。

### 4.2 分层隔离

Agent Runtime、Session Orchestration、Approval、Platform、Task 必须分层。

### 4.3 Local-first

默认假设 Agent 运行在本地机器，远程入口只是控制面，不是执行面。

### 4.4 平台无关

飞书、Telegram、Web UI 都应消费统一事件模型，不直接依赖具体 Agent CLI。

### 4.5 兼容迁移

现有 PTY 模型可以保留为临时兼容层，但新接入与新功能必须优先走结构化路径。

---

## 5. v2 分层架构

建议将系统拆成六层：

1. Agent Runtime Layer
2. Session Orchestration Layer
3. Approval & Policy Layer
4. Platform Adapter Layer
5. API / UI Layer
6. Optional Task Layer

### 5.1 架构图

```text
                         ┌────────────────────────┐
                         │       Web UI/API       │
                         │ REST / WS / Admin      │
                         └───────────┬────────────┘
                                     │
                         ┌───────────▼────────────┐
                         │   Session Orchestrator │
                         │ sessions / routing     │
                         └───────┬────────┬───────┘
                                 │        │
                    ┌────────────▼───┐    └───────────────┐
                    │ Approval/Policy │                    │
                    │ broker / policy │                    │
                    └────────────┬────┘                    │
                                 │                         │
                      ┌──────────▼──────────┐     ┌────────▼────────┐
                      │ Unified Event Model │     │ Platform Adapter │
                      │ assistant/tool/etc. │     │ Feishu/Telegram  │
                      └──────────┬──────────┘     └────────┬────────┘
                                 │                         │
                     ┌───────────▼─────────────────────────▼───────────┐
                     │                Agent Runtime Layer               │
                     │ Codex Session / Claude Session / future agents   │
                     └───────────────────────────────────────────────────┘
```

---

## 6. Agent Runtime Layer

### 6.1 职责

- 封装不同 Agent CLI
- 负责启动、恢复、发送输入、关闭、打断
- 把 Agent 原始协议转换为统一事件
- 不向上暴露 PTY 字节流

### 6.2 统一接口建议

建议新增统一接口，例如：

```go
type AgentSession interface {
    Start(ctx context.Context) error
    Send(prompt string, images []ImageAttachment, files []FileAttachment) error
    Interrupt() error
    Close() error
    Events() <-chan AgentEvent
    SessionID() string
}
```

### 6.3 Agent 适配策略

#### Codex

建议改为：

- 首轮使用 `codex exec --json`
- 多轮使用 `codex exec resume <thread_id> --json`
- 通过 `stdout` 逐行读取 JSON
- 从 JSON 中解析 assistant text、tool use、done、error、thread id

不再使用：

- 交互式 `codex --full-auto` 的 PTY 文本流作为平台输出来源

#### Claude Code

建议改为：

- `--output-format stream-json`
- `--input-format stream-json`
- `--permission-prompt-tool stdio`

通过双向 JSON 流处理：

- assistant message
- thinking
- tool_use
- permission request
- tool_result
- error

### 6.4 PTY 的位置

PTY 仍可保留，但只作为：

- Web 终端兼容模式
- 旧 Agent fallback 模式
- 某些 CLI 暂无结构化协议时的临时兜底

PTY 不应再作为 IM 平台的主数据源。

---

## 7. Unified Event Model

### 7.1 目标

平台层不关心具体 Agent CLI，只关心统一事件。

### 7.2 建议事件类型

建议定义如下事件集：

- `session.started`
- `session.ready`
- `assistant.text`
- `assistant.thinking`
- `tool.use`
- `tool.result`
- `permission.request`
- `permission.resolved`
- `status.changed`
- `session.done`
- `session.error`

### 7.3 事件结构建议

```go
type AgentEvent struct {
    SessionID  string
    Type       string
    Timestamp  time.Time
    Text       string
    ToolName   string
    ToolInput  string
    ToolOutput string
    Severity   string
    Metadata   map[string]any
}
```

### 7.4 设计收益

- 飞书 / Telegram / Web UI 消费同一事件流
- Agent CLI 升级时只需改 Runtime Adapter
- 平台层不会再处理 TUI 控制符

---

## 8. Session Orchestration Layer

### 8.1 职责

- Session 生命周期管理
- 会话路由
- Resume / Recovery
- Active session 绑定
- 事件聚合
- 状态持久化

### 8.2 当前问题

当前 `Session Manager` 既管理：

- 进程
- 状态
- Hook 配置
- 输出回调
- 审批模式

这本身没有错，但未来应弱化它对 PTY 的直接依赖，改为依赖 `AgentSession` 抽象。

### 8.3 新方向

建议 `Session Manager` 管理的是：

- `SessionRecord`
- `AgentSession`
- `SessionBindings`
- `SessionState`

而不是直接管理某种 CLI 进程细节。

---

## 9. Approval & Policy Layer

### 9.1 现状判断

当前 `Hook Handler + Approval Broker` 是 `rhcode` 中最接近正确分层的部分，建议保留并演进。

### 9.2 未来方向

建议把审批请求定义成统一事件的一种，而不是只依赖某个 CLI 的 Hook 语义。

例如：

- Claude Code 可由 stdio permission request 产生
- Codex 可由结构化 tool/approval 事件产生
- 未来其他 Agent 也可以接入

### 9.3 目标

把审批系统从“Hook 附属能力”提升为“Runtime 无关的策略中心”。

---

## 10. Platform Adapter Layer

### 10.1 职责

- 接收用户消息
- 映射到 Session
- 渲染结构化事件
- 承担审批交互
- 负责平台特有卡片/按钮/消息格式

### 10.2 平台层必须避免的事情

- 解析 ANSI / OSC / alt-screen
- 猜测 Agent 输出语义
- 理解 Codex / Claude CLI 参数差异

### 10.3 飞书/Telegram 的建议输出模型

飞书与 Telegram 主要处理以下内容：

- 命令确认
- 会话状态
- 审批卡片
- assistant 文本结果
- 简短 thinking / tool 摘要
- 进度卡片或压缩进度文本

### 10.4 关于“普通文本输入”

建议将 IM 的自由文本输入定义为：

- 用户输入 prompt
- Session Orchestrator 发给 Agent Runtime
- 平台收到的是结构化回复结果

不再承诺“IM 里看到完整交互终端画面”。

---

## 11. API / UI Layer

### 11.1 职责

- 提供管理 API
- 提供 Web UI
- 提供事件订阅接口
- 提供管理与调试能力

### 11.2 建议方向

借鉴 `agentapi` 的思想，逐步提供统一接口，例如：

- `POST /api/sessions`
- `POST /api/sessions/{id}/message`
- `GET /api/sessions/{id}/events`
- `GET /api/sessions/{id}/status`
- `POST /api/sessions/{id}/interrupt`
- `POST /api/sessions/{id}/close`

这样 Web UI、IM Bridge、未来平台扩展可以共享同一会话接口。

---

## 12. Optional Task Layer

### 12.1 是否现在就做

不建议现在就把 `rhcode` 直接扩展成完整的 Multica。

### 12.2 但需要预留接口

后续可以引入：

- Project
- Workspace
- Runtime Node
- Task / Issue
- Skill
- Audit Timeline

### 12.3 适合放在 v2.5 / v3

只有当 Agent Runtime 和 Session/Platform 分层稳定后，再进入任务平台演进才是合理节奏。

---

## 13. 迁移路线

### Phase 1: 停止 PTY 直连 IM

目标：

- 不再把 Codex / Claude 的原始终端流直接发送到飞书或 Telegram
- IM 只消费结构化结果或压缩消息

工作项：

- 平台层停止依赖 PTY 文本
- 保留 PTY 仅供 Web UI 终端使用

### Phase 2: 重构 Codex Runtime

目标：

- 把 Codex 改成 `codex exec --json`

工作项：

- 新建 `internal/agent/codex_session.go`
- 支持首次执行与 resume
- 解析 JSON 事件
- 输出统一 `AgentEvent`

### Phase 3: 重构 Claude Runtime

目标：

- 把 Claude Code 改成 `stream-json`

工作项：

- 新建 `internal/agent/claude_session.go`
- 接入 stdio permission flow
- 输出统一 `AgentEvent`

### Phase 4: 引入 Event Normalizer

目标：

- 把 Codex / Claude 不同协议统一成平台无关事件

工作项：

- 新建 `internal/runtime/events.go`
- 新建 `internal/runtime/normalizer.go`

### Phase 5: Session Manager 升级

目标：

- `Session Manager` 从“管理 PTY 进程”转为“管理 AgentSession”

### Phase 6: 平台层收敛

目标：

- 飞书 / Telegram 平台只渲染统一事件
- 增加简洁进度卡片/摘要消息

### Phase 7: Task Layer 预研

目标：

- 评估是否引入 Project / Task / Runtime Node 模型

---

## 14. 推荐包结构

建议引入如下结构：

```text
internal/
  runtime/
    session.go
    events.go
    normalizer.go
    codex/
      session.go
    claude/
      session.go
  session/
    manager.go
    bindings.go
    store.go
  approval/
    broker.go
    policy.go
  platform/
    feishu/
    telegram/
    web/
  api/
  audit/
  scheduler/
```

说明：

- `agent/` 可以逐步收敛进 `runtime/`
- `channel/` 可以逐步收敛进 `platform/`

---

## 15. 当前代码的保留与废弃建议

### 建议保留

- `approval/`
- `audit/`
- `store/`
- `event/`
- `api/` 的大部分 REST / WS 边界
- `scheduler/`

### 建议逐步替换

- `internal/agent/codex.go`
- `internal/agent/claude.go`
- `internal/session/manager.go` 中对 PTY 的强依赖
- `internal/channel/feishu.go` 和 `internal/channel/telegram.go` 中对原始终端输出的处理

### 建议保留为兼容层

- PTY 管理
- Web 终端

---

## 16. 近期优先级

下一阶段建议严格按以下顺序推进：

1. 停止继续增强 PTY 输出清洗
2. 先完成 Codex 的结构化 Runtime
3. 再完成 Claude Code 的结构化 Runtime
4. 平台层改为只消费统一事件
5. 最后再谈任务层与多 Agent 编排

---

## 17. 成功标准

当 `rhcode` 满足以下条件时，说明 v2 的基础已经成立：

- 飞书 / Telegram 不再出现 TUI 控制序列乱码
- Codex 与 Claude Code 都能通过结构化事件稳定工作
- 平台层无需理解具体 CLI 输出协议
- Agent CLI 升级时，修改范围被限制在 Runtime Adapter
- Web UI 可以继续保留终端能力，但不再成为 IM 正常工作的前提

---

## 18. 结论

`rhcode` 的下一阶段，不应继续围绕“如何把 PTY 原始输出清洗后发到 IM”优化。

正确方向是：

- 把 Agent 接入层改成结构化协议
- 把平台层改成事件渲染器
- 把 `rhcode` 从“远程终端托管器”升级成“本地优先的 Agent Control Plane”

这条路线既能解决当前 Codex / 飞书问题，也能为后续接入更多 Agent、更多平台和更强的任务能力留下稳定的结构基础。
