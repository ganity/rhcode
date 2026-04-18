# rhcode v2 实施计划

本文件是 [v2 架构方案](./architecture-v2.md) 的落地版实施计划。

目标是把“方向文档”转成“可执行的工程任务清单”，指导后续按阶段推进重构。

## 当前进展

截至当前版本，以下内容已完成：

- 已新增 `internal/runtime/`，引入统一 `AgentSession` / `AgentEvent` 抽象
- 已实现结构化 `Codex` runtime：`internal/runtime/codex/session.go`
- 已实现结构化 `Claude Code` runtime：`internal/runtime/claude/session.go`
- `SessionManager` 已切换为 runtime-first，保留 legacy `agent.Agent` 兼容适配层
- 飞书 / Telegram 的“输入后输出回传”已从 PTY 缓冲切换为 runtime 事件驱动
- 已新增 session structured events API：
  - `GET /api/sessions/{id}/events`
  - `GET /ws/session-events/{id}`
- 已新增 Task Layer 基础实体与 CRUD：
  - `Project`
  - `Workspace`
  - `RuntimeNode`
  - `Skill`
  - `Task`
- 已完成 SQLite 持久化与 REST API 路由挂接
- 已完成 Task Executor：
  - 自动轮询 `pending` 任务
  - 解析任务 prompt / skill
  - 启动 session 执行任务
  - 基于 runtime 事件更新 task 状态/result/error
- 已完成 Skill Engine：
  - 支持 `prompt` / `prompt-template` skill
  - 支持 skill 渲染后作为 task 输入执行
- Web UI 已接入：
  - 项目列表
  - 工作区列表
  - 技能列表
  - 任务列表与创建
  - 结构化 session events 视图
- 全量 `go test ./...` 已通过
- `go build ./cmd/rhcode` 已通过

当前仍作为兼容层保留：

- `internal/pty/`
- WebSocket 终端输出路径
- `internal/agent/` 的旧接口与过渡适配器

已落地但后续仍可继续增强：

- dual-channel API/WS：`terminal + structured events`
- task/platform layer 的基础模型与 CRUD，后续可继续演进为完整的 task runtime platform

---

## 1. 目标与范围

本计划覆盖：

- `rhcode` 从 PTY 主导架构迁移到结构化 Agent Runtime 架构
- 保持现有可运行系统持续可用
- 优先解决 Codex / Claude Code / IM 输出兼容问题
- 为后续任务平台、多 Agent 编排、skills 扩展预留结构

本计划暂不覆盖：

- 完整任务平台
- 多租户权限系统
- 多 Runtime 节点管理
- 企业级部署方案

---

## 2. 当前系统盘点

### 2.1 建议保留的模块

这些模块设计方向基本正确，建议保留并逐步适配：

- `internal/approval/`
- `internal/audit/`
- `internal/store/`
- `internal/event/`
- `internal/api/` 的 REST / WebSocket 边界
- `internal/scheduler/`
- `cmd/rhcode/main.go` 的 CLI 入口骨架

### 2.2 建议逐步替换的模块

这些模块的核心问题是仍然以 PTY / 原始 CLI 终端输出为中心：

- `internal/agent/base.go`
- `internal/agent/codex.go`
- `internal/agent/claude.go`
- `internal/session/manager.go` 中直接依赖 PTY 进程和原始输出的部分
- `internal/channel/feishu.go`
- `internal/channel/telegram.go`

### 2.3 建议保留为兼容层的模块

这些模块依然有价值，但不再作为 IM 主输出来源：

- `internal/pty/`
- Web 终端输出路径

---

## 3. 实施原则

### 3.1 不做“大爆炸重写”

每一阶段都应保持：

- `go build ./cmd/rhcode` 可通过
- 现有核心测试可运行
- 现有 Web UI / 审批 / 会话 API 不被整体打断

### 3.2 新路径优先，旧路径兼容

优先引入新架构包与新接口，再逐步把旧逻辑迁移过去。

### 3.3 先 Codex，后 Claude

当前最痛点来自 Codex 的交互式 TUI 输出，因此：

1. 先把 Codex 改成结构化 Runtime
2. 再改 Claude Code

### 3.4 平台层最后切换

先让 Runtime 输出结构化事件稳定，再把飞书/Telegram 从 PTY 输出切到事件渲染。

---

## 4. 目标包结构

建议新增并逐步切换到以下结构：

```text
internal/
  runtime/
    events.go
    types.go
    normalizer.go
    codex/
      session.go
    claude/
      session.go
  session/
    manager.go
    bindings.go
    state.go
  platform/
    feishu/
    telegram/
  approval/
  audit/
  api/
  event/
  store/
  scheduler/
  pty/          # compatibility / web terminal only
```

迁移策略：

- 先新增 `runtime/`
- 旧 `agent/` 先保留
- 等 Runtime 稳定后，逐步让 `session/manager.go` 从 `agent.Agent` 切换到 `runtime.AgentSession`

---

## 5. Phase 0：冻结错误方向

### 目标

停止继续围绕 PTY 清洗做复杂增强，避免在错误抽象上继续投入。

### 范围

- 不再为飞书/Telegram 增加新的终端控制符清洗特例
- 不再把 PTY 原始输出当作 IM 的长期主数据源

### 结果

- 当前 IM 输出问题被承认为临时兼容现象
- 后续新增功能不得依赖“抓终端字节流再清洗”

### 需要更新的文档

- `docs/im-interaction-guide.md`
- `README.md`

文档中应明确：

- Web UI 终端是完整实时输出入口
- IM 更适合命令控制、审批交互、摘要与最终结果

---

## 6. Phase 1：引入 Unified Event Model

### 目标

在不动现有 Session Manager 主体逻辑的情况下，先定义统一事件模型。

### 新增文件

- `internal/runtime/types.go`
- `internal/runtime/events.go`

### 建议新增内容

定义：

- `AgentSession` 接口
- `AgentEvent` 结构
- 事件类型常量

建议事件类型：

- `assistant.text`
- `assistant.thinking`
- `tool.use`
- `tool.result`
- `permission.request`
- `permission.resolved`
- `session.started`
- `session.ready`
- `session.done`
- `session.error`

### 当前代码映射

可参考现有：

- `internal/core/types.go`
- `internal/event/engine.go`

### 完成标准

- 新的事件类型定义落地
- 旧代码未受破坏
- 新增单元测试验证事件结构的序列化和基本约束

---

## 7. Phase 2：实现 Codex Structured Runtime

### 目标

把 Codex 从交互式 TUI + PTY 改为 `codex exec --json` 驱动。

### 参考实现

优先参考：

- `cc-connect` / `Multica` 的 `agent/codex/session.go`

### 新增文件

- `internal/runtime/codex/session.go`

### 主要职责

- 首轮执行：`codex exec --json`
- 多轮执行：`codex exec resume <thread_id> --json`
- 通过 `stdin` 发送 prompt
- 通过 `stdout` 逐行读取 JSON
- 提取：
  - thread id
  - assistant message
  - tool events
  - done / error

### 当前代码替换点

需要逐步替换：

- `internal/agent/codex.go`

需要借用但不直接复用：

- `internal/agent/base.go` 里对 session 生命周期的部分思路

### 关键注意点

- 保留当前 `full-auto` / `yolo` 语义，但映射到新 CLI 支持的参数
- 不再依赖 `.codex/execpolicy.toml` 作为核心控制路径
- 是否仍需生成 `.codex` 配置，应转为兼容逻辑而不是主控制逻辑

### 测试建议

新增：

- `internal/runtime/codex/session_test.go`

覆盖：

- 首轮 args 构造
- resume args 构造
- JSON 行解析
- thread id 提取
- error handling

### 完成标准

- Codex 单独 runtime 可稳定输出结构化事件
- 不需要 PTY 即可完成一轮 prompt -> response
- 单独测试通过

---

## 8. Phase 3：实现 Claude Structured Runtime

### 目标

把 Claude Code 从普通 CLI + PTY 改为 `stream-json` 驱动。

### 参考实现

优先参考：

- `cc-connect` / `Multica` 的 `agent/claudecode/session.go`

### 新增文件

- `internal/runtime/claude/session.go`

### 主要职责

- 启动参数：
  - `--output-format stream-json`
  - `--input-format stream-json`
  - `--permission-prompt-tool stdio`
- 从 stdout 逐行读取 JSON
- 从 stdin 发送 JSON 格式输入
- 处理：
  - assistant text
  - thinking
  - tool use
  - permission request
  - tool result

### 当前代码替换点

需要逐步替换：

- `internal/agent/claude.go`

### 关键注意点

- 现有 Hook 体系与 Claude 的 stdio permission flow 要先共存，再择机统一
- 可以先把 Hook 体系保留在兼容层，把 stdio permission request 转成统一 ApprovalEvent

### 测试建议

新增：

- `internal/runtime/claude/session_test.go`

覆盖：

- 启动参数构造
- stream-json 解析
- permission request 转换
- assistant text / thinking 事件提取

### 完成标准

- Claude runtime 可不依赖 PTY 获得结构化事件
- 基本多轮交互可工作
- permission request 能转成统一审批事件

---

## 9. Phase 4：建立 Runtime Normalizer

### 目标

把 Codex 与 Claude 两套不同协议统一成平台可消费的事件。

### 新增文件

- `internal/runtime/normalizer.go`

### 职责

- 将不同 Runtime 的原始事件统一映射到标准事件
- 标准化字段：
  - 文本
  - 工具名
  - 工具输入摘要
  - 工具输出摘要
  - permission request
  - done / error

### 当前代码替换点

部分替代：

- `internal/agent/base.go` 中状态检测与输出分发逻辑

### 完成标准

- 平台层不再需要知道 Codex / Claude 的协议差异

---

## 10. Phase 5：Session Manager 升级

### 目标

让 `Session Manager` 从管理 PTY 进程，转向管理 `runtime.AgentSession`。

### 当前受影响文件

- `internal/session/manager.go`

### 改造点

#### 保留的职责

- Session CRUD
- 状态持久化
- Resume / Recovery
- 审批模式
- 审计
- Review 流程

#### 逐步移除的职责

- 直接依赖 `pty.Manager`
- 直接管理原始输出 fan-out
- 对 CLI 启动参数的具体理解

### 迁移方式

第一步：

- 在 `session/manager.go` 中引入 Runtime Factory
- 允许根据 AgentType 创建 `runtime.AgentSession`

第二步：

- 把旧 `agent.Agent` 保留为兼容实现
- 新会话优先走新的 Runtime

### 完成标准

- `Session Manager` 的主依赖不再是 PTY，而是 Runtime 抽象

---

## 11. Phase 6：平台层切换到事件渲染

### 目标

飞书 / Telegram 只消费结构化事件，不再消费 PTY 字节流。

### 当前受影响文件

- `internal/channel/feishu.go`
- `internal/channel/telegram.go`

### 改造方向

#### 平台层保留

- 接收用户消息
- active session 绑定
- 审批按钮 / 卡片
- 命令集

#### 平台层重写

- 输出回传逻辑
- thinking / tool / final text 渲染策略
- 进度卡片/摘要文本渲染

### 输出策略建议

飞书 / Telegram 输出分三类：

- 命令确认
- 进度摘要
- 最终结果文本

不再发送：

- 原始 TUI 刷屏
- ANSI / OSC 控制符
- alt-screen 切换内容

### 完成标准

- 平台不会再出现 TUI 噪音
- Codex / Claude 的 IM 表现都可读

---

## 12. Phase 7：Web UI 与 API 收敛

### 目标

确保 API 与 Web UI 逐步对接到统一 Runtime / Event 模型。

### 当前受影响文件

- `internal/api/server.go`
- `internal/api/websocket.go`
- `internal/web/*`

### 改造方向

- WebSocket 输出从 PTY 原始输出改为：
  - 兼容终端流
  - 或结构化事件流

建议双通道：

- `terminal`：给终端页面
- `events`：给状态页、平台页、审计页

### 完成标准

- API 边界不再绑死 PTY
- Web UI 既可看终端，也可看结构化事件

---

## 13. Phase 8：Task Layer 预留

### 目标

不立即实现，但为未来平台化打好数据模型基础。

### 建议预留实体

- `Project`
- `Workspace`
- `Task`
- `RuntimeNode`
- `Skill`

### 当前无需实现

- 看板
- 多团队权限
- 任务指派系统

---

## 14. 代码级任务清单

### 14.1 第一批新文件

建议第一批创建：

- `internal/runtime/types.go`
- `internal/runtime/events.go`
- `internal/runtime/codex/session.go`
- `internal/runtime/claude/session.go`
- `internal/runtime/normalizer.go`

### 14.2 第一批高风险旧文件

需要重点重构：

- `internal/agent/base.go`
- `internal/agent/codex.go`
- `internal/agent/claude.go`
- `internal/session/manager.go`
- `internal/channel/feishu.go`
- `internal/channel/telegram.go`

### 14.3 第一批低风险可复用文件

可基本保留：

- `internal/approval/broker.go`
- `internal/hook/handler.go`
- `internal/event/engine.go`
- `internal/store/*.go`
- `internal/api/server.go`
- `internal/audit/audit.go`
- `internal/scheduler/scheduler.go`

---

## 15. 阶段验收标准

### Phase 1 验收

- 统一事件模型定义完成
- 新增测试通过

### Phase 2 验收

- Codex 不再依赖 PTY 产生 IM 输出
- `codex exec --json` 工作稳定

### Phase 3 验收

- Claude Code 不再依赖 PTY 产生 IM 输出
- `stream-json` 工作稳定

### Phase 4 验收

- Codex / Claude 事件统一到同一模型

### Phase 5 验收

- Session Manager 可管理新 Runtime

### Phase 6 验收

- 飞书 / Telegram 输出不再出现 TUI 噪音

### Phase 7 验收

- Web UI / API 可消费结构化事件

---

## 16. 推荐实施顺序

建议按以下顺序推进，不要打乱：

1. 定义统一事件模型
2. 先做 Codex Structured Runtime
3. 再做 Claude Structured Runtime
4. 做 Event Normalizer
5. 升级 Session Manager
6. 切平台层到事件渲染
7. 再看 API / UI 收敛
8. 最后预研 Task Layer

---

## 17. 风险点

### 17.1 Codex CLI 行为变化

风险：

- `exec --json` 输出协议可能随版本变化

应对：

- 独立 adapter
- adapter 层测试覆盖

### 17.2 Claude Code 权限流兼容

风险：

- 现有 Hook 体系与 stdio permission flow 可能阶段性重复

应对：

- 先共存
- 后统一

### 17.3 Session 恢复逻辑

风险：

- 当前 resume 逻辑深度耦合旧 agent adapter

应对：

- 在 Runtime 层先定义 resume contract

### 17.4 平台体验变化

风险：

- IM 不再是“终端镜像”，用户认知要调整

应对：

- 更新文档
- 提供更清晰的结果消息 / 进度卡片 / Web UI 引导

---

## 18. 近期建议的实际开发起点

如果立刻开始编码，建议从这里起步：

### Sprint 1

- 新建 `internal/runtime/types.go`
- 新建 `internal/runtime/events.go`
- 新建 `internal/runtime/codex/session.go`
- 为 Codex 写启动参数与 JSON 解析测试

### Sprint 2

- 在 `session/manager.go` 中引入 Runtime Factory
- 让 Codex 新会话优先走 Structured Runtime
- IM 平台只消费 Codex 的结构化最终文本

### Sprint 3

- 新建 `internal/runtime/claude/session.go`
- 接入 Claude stream-json
- 把审批请求转成统一事件

---

## 19. 结论

后续工作不应再围绕“修 PTY 输出到 IM”继续投入。

真正的工程主线应当是：

- Runtime 结构化
- Session 抽象化
- Platform 渲染化

本计划即为 `rhcode` 后续重构的执行路线图。*** End Patch
天天中彩票 to=functions.apply_patch code should not be JSON. The JSON shown was ignored. redo with FREEFORM input.еиҭassistant to=functions.apply_patch კომენტary code ***!
