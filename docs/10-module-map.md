# 系统模块图与按模块排错指南

这份文档解决两个问题：**系统由哪些模块组成**，以及**下次发现异常时从哪里切进去、怎样证明修好了**。它不替代 [核心架构](01-architecture.md)、[关键机制](02-key-mechanisms.md) 或各模块自己的契约文档，而是索引和排查路线。

一句话先记住四条横切主线：**任务文档是目标/范围的唯一来源；run 认领与归属靠账本和 run binding；消息与执行只有在宿主确认后才算送达；工具/prompt 契约由跨仓快照锁定。**

## 1. 总图

```mermaid
flowchart TB
    subgraph U["操作员"]
        UI["web 控制台 / 大屏<br/>web/src/views · wall"]
    end

    subgraph CP["控制面进程 cmd/saker"]
        AUTH["入口鉴权 / 会话环境<br/>auth.go · session_env.go"]
        HUB["Hub / 路由 / 项目索引<br/>hub.go · hub_*.go"]
        CLI["只读 CLI / repair / gate<br/>cmd/saker · saker-repair · saker-gate"]
    end

    subgraph API["项目面 internal/api"]
        DOC["任务文档 / 约束 / 目标状态<br/>documents.go · goal_edit.go"]
        PROMPT["任务书 / 提示词 / 技能装入<br/>prompt.go · collab_brief.go · skills"]
        SCHED["调度 / 收件箱 / 通知 / 幂等<br/>native_inbox.go · communication.go · outbound.go"]
        READ["读面 / 事实 / 意图 / 报告 API<br/>api.go · read*.go · report*.go"]
    end

    subgraph CORE["领域核心"]
        PROJ["project<br/>项目清单、设置、加载迁移"]
        STORE["store + model<br/>SQLite 账本、事务、版本"]
        BOARD["board · retrieval · coverage<br/>投影、搜索、覆盖"]
        LIFE["lifecycle<br/>认领、run、恢复对账"]
        DEC["decider<br/>指挥官 loop、派发、续跑"]
    end

    subgraph RUN["执行桥接"]
        EXEC["executor + aopexec<br/>run 事件、会话、结果"]
        HOST["host + node + ioa<br/>子进程、节点、IOA 消息"]
    end

    subgraph EXT["执行宿主 cyber-harness"]
        HAG["agent loop / prompt / session<br/>skills / subagent / evaluator"]
        HEXT["exts<br/>sakerread / ioa / inbox / pty / browser / ..."]
    end

    subgraph EVID["证据与核验"]
        EVD["evidence · artifact · verifier<br/>state · report · vulnlib · kb"]
    end

    UI -->|"HTTP/JSON + 控制令牌"| HUB
    HUB --> API
    HUB --> PROJ
    HUB --> CORE
    API --> STORE
    API --> DOC
    API --> PROMPT
    API --> SCHED
    API --> READ
    DEC --> STORE
    DEC --> LIFE
    LIFE --> EXEC
    EXEC --> HOST
    HOST --> HAG
    HOST --> HEXT
    EXEC --> EVD
    BOARD --> STORE
    CLI --> PROJ
    CLI --> STORE
    HUB -->|"构造 runner / 项目项"| DEC
```

### 一次派发的路径（用于定位先后顺序）

1. 操作员/页面写项目、任务文档或项目设置 → `cmd/saker` Hub → `project` 清单 + `store` 账本。
2. `decider.Runner` 被唤醒，读取 board、任务文档、内置约束、收件箱 → 调 `lifecycle` 认领意图并建 run。
3. `api` 组装任务书（`prompt.go`、`collab_brief.go`）并启动 `aopexec`；宿主进程是 `cyber-harness`，读取工作区 `.saker/` 文件，调用 `saker` CLI 及原生只读工具。
4. run 事件回到 `executor`/`api`：写入事件日志、会话状态、用量、收件箱提交、结算和通知。
5. 事实、证据、核验、覆盖、报告分别由 `ledger`/`store`、`evidence`、`verifier`、`coverage`、`report` 投影读取。

## 2. Saker 模块表

表里的“高发点”来自本轮与上一轮的审查，不代表这些模块现在有问题；它们是最值得先写反例的地方。

### 2.1 入口、控制面与运维

| 包 / 目录 | 负责什么 | 先看哪里 | 高发点 / 测试 |
|---|---|---|---|
| `cmd/saker` | 进程入口、flag、控制台鉴权、Hub HTTP 路由、项目/模型/设置 API、宿主环境、消息桥、IOA 投影 | `main.go`、`hub.go`、`auth.go`、`hub_*.go`、`ioa_*.go`、`session_env.go` | 环境变量默认值与显式回退、路径前缀、启动恢复、鉴权边界、已退役 goal 定义路由与 document 兼容路由；`cmd/saker/*_test.go` |
| `cmd/saker-repair` | 离线修复账本/状态文件 | `cmd/saker-repair` 的修复实现与测试 | 修复不应吞原文或把未知当已知 |
| `cmd/saker-gate` | 本地门禁：构建、协议/契约检查、测试聚合 | `cmd/saker-gate`、`scripts/` | 默认测试模式与真实模型/真实数据隔离 |
| `cmd/saker-manifest` | 构建清单与来源指纹 | `.build/build-manifest.json`、`internal/buildinfo` | 摘要必须对应实际产物 |
| `cmd/saker-metrics`、`cmd/redact-logs` | 指标读取、日志脱敏 | 各自包与 `internal/metrics` | 不泄露 token/凭据 |
| `cmd/saker-agenttext` | 面向 Agent 的文本资产检查/生成 | `internal/agentcontext` | 预算、分类、prompt/skill 漂移 |
| `cmd/ledger`、`cmd/aopspike` | 账本检查与 AOP 调试辅助 | 命令实现与测试 | 仅作工具，不绕过 store 约束 |
| `internal/web` | 内嵌前端静态资源、模板和路由 | `internal/web/static` | 前端重新构建后必须刷新嵌入产物 |
| `internal/ws` | WebSocket 事件推送 | `ws.go` | 重连/顺序/过期快照 |

### 2.2 项目、文档与账本

| 包 / 目录 | 负责什么 | 先看哪里 | 高发点 / 测试 |
|---|---|---|---|
| `internal/project` | 项目清单、项目设置、加载、旧数据迁移入口 | `project.go` | 迁移必须幂等；加载时只在缺 task 时写一次；`project_test.go` |
| `internal/store` | SQLite 账本、事务、文档/目标/run/事件/证据/路由/覆盖、CAS 与版本 | `document.go`、`goal*.go`、`routing.go`、`store.go`、`attention.go` | **文档同步、迁移选择、当前目标切换、路由游标、幂等、事务回滚；`*_test.go`** |
| `internal/model` | 意图/事实/线索/run/goal/文档/消息等数据结构 | `model.go` 等 | 字段语义与 JSON wire 一致；旧字段兼容 |
| `internal/ledger` | 账本写入的应用层：声明、导入、结构化、修复 | `apply.go`、`declare.go`、`ingest.go`、`repair.go` | 不能绕过版本/证据/幂等约束 |
| `internal/state` | `state.md` 工作笔记读写与版本 | `state.go` | 控制面截断与读取路径；笔记不是事实 |
| `internal/access` | 登录材料、lease、凭据与浏览器现场 | `access.go`、`lease.go`、`secrets.go` | 跨 run 占用、释放、旧代次不能归还新占用、secret 不外泄 |
| `internal/resource` | 资源/路径/投影的统一标识 | `resource.go`、`projections.go` | 路径规范化、作用域外引用 |
| `internal/bundle` | 项目导出/导入/快照打包 | `bundle.go`、`project.go`、`snapshot.go` | 导入时版本/证据/密钥边界 |
| `internal/assets` | 资料资产、来源与发布 | `assets.go` | 资产引用与脱敏 |
| `internal/artifact` | 原生结果、证据原文件引用与读取 | `artifact.go` | 引用解析、跨 run 访问、缺失文件 |
| `internal/evidence` | 证据登记、保全、摘要与缺失判定 | `evidence.go`、`preserve.go` | 证据必须能回到原件；不把声明当证据 |
| `internal/kb`、`internal/pocs`、`internal/vulnlib` | 知识库、POC 目录与漏洞库 | `kb.go`、`pocs.go`、`vulnlib` | 数据导入/删除隔离、覆盖口径、与事实/报告口径一致 |

### 2.3 文档、API、提示词、调度与通讯

| 包 / 目录 | 负责什么 | 先看哪里 | 高发点 / 测试 |
|---|---|---|---|
| `internal/api` | **项目面 HTTP API 的大集合**：项目文档、目标状态、读面、任务书/提示词、派发/续跑、收件箱、通知、消息、幂等、报告、专注/事实/证据、会话、审批、升级事件 | `api.go`、`documents.go`、`goal_edit.go`、`prompt.go`、`collab_brief.go`、`native_inbox.go`、`mailbox.go`、`communication.go`、`outbound.go`、`autoresume.go`、`scheduling_regression_test.go` | 已退役 goal 定义路由、任务文档与目标同步、收件箱过早推进、旧 timer 吞新 run、通知聚合重复/伪造、幂等键未覆盖字段、回复引用 ID 口径、路径前缀；`internal/api` 全量测试 |
| `internal/decider` | 指挥官决策轮、brief/调度、自动恢复退避、唤醒原因 | `decider.go`、`runner.go` | 唤醒去重与原因、旧 timer/旧 run、空闲但可推进的意图、并发提醒；`decider` 测试 |
| `internal/lifecycle` | 意图认领、run 创建/启动、自动重派、成功/终止/重启对账 | `lifecycle` 包文件 | 认领原子性、停留/重开/自动恢复、重启后仍停在对账点 |
| `internal/executor`、`internal/aopexec` | 宿主 run 执行、事件解析/归档、用量、会话、超时/取消；AOP 事件和会话绑定 | `executor.go`、`session.go`、`executor.go`、`parse.go`、`process.go` | 事件时序（prompt 只是本地发送，不代表宿主接收）、stale session marker、usage/子会话计数；`aopexec` 测试 |
| `internal/collab` | 参与者身份、角色、在线状态 | `collab.go`、`role.go` | 是否把旧会话/旧角色当成当前 live |
| `internal/host`、`internal/node` | 本机/远程宿主进程与节点能力、启动参数、环境注入 | `host.go`、`node.go` | `os.Environ` 覆盖顺序、显式 env 回退、重启、节点缺失 |
| `internal/ioa`、`internal/ioa/protocol` | IOA 消息落地、消息投影、投递与协议字段 | `ioa`、`ioa/protocol` | 回复引用、event/delivery id 混用、作者与机械通知区分、发送/读回一致 |
| `internal/aop` 及子包（`guardrail`、`operation`、`pb`、`pty`、`tool`、`traffic`、`types`） | AOP 工具、命令、审批/护栏、伪终端、流量与类型边界 | 对应子包 | 审批只放行单次调用；工具参数与协议版本 |
| `internal/brake`、`internal/connectretry`、`internal/evalstop` | 停止/刹停、连接退避、评估停手线 | 各自包 | 停手线不能当目标完成；停止状态不能被自动恢复翻案 |
| `internal/fleet`、`internal/metrics`、`internal/traffic` | 多项目运行概览、用量/指标、流量检查 | 各自包 | 实例并发/项目并发容量读数、统计口径去重；`capacityReading` 与后端 `HasCapacity` 对齐 |

### 2.4 读面、核验、报告与上下文

| 包 / 目录 | 负责什么 | 先看哪里 | 高发点 / 测试 |
|---|---|---|---|
| `internal/board` | 给模型/操作员的 board、frontier、coordination、摘要和 prompt digest | `board.go`、`coordination.go`、`prompt_digest.go` | 列表重复计数、挂载事实的实体不可见、摘要截断；`board` 测试 |
| `internal/retrieval` | 焦点/事实/变化检索与语义召回、分页与版本快照 | `retrieval` 包、`focus` 相关文件 | 截断与 `has_more` 混淆、旧版本断言回退、路径/游标 |
| `internal/coverage`、`internal/evalstop` | 验收覆盖、盲区、覆盖清单与停手线 | `coverage.go`、`evalstop.go` | 覆盖口径、部分材料、否定/撤回、按证据过滤 |
| `internal/verifier`、`internal/report` | 事实核验记录、报告生成与交付校验 | `verifier`、`report` | 复核不改变事实状态；报告 scope digest 变化、引用版本、报告材料标题 |
| `internal/skills` | 内置 commander/collaborate/report skill 资产、安装与 staging | `assets/commander`、`assets/collaborate`、`skills.go` | 主文件过胖、引用文件未随目录复制、路径/文案与工具契约漂移 |
| `internal/agentcontext` | Agent 可见文本的语料分类与字节预算 | `corpus.go`、`check_test.go` | 文档/提示词增长超预算、未分类新文件 |
| `internal/contract`、`internal/settings`、`internal/agentcontext` | 操作员优先/中文意图等常量、模型设置、上下文限制 | 各自包 | 优先级文案、模型参数 clamp、上下文窗口 |
| `internal/testutil`、`internal/buildinfo` | 测试辅助与构建信息 | 各自包 | 测试夹具不要被当生产事实 |
| `internal/api` 的报告部分 | `ReportScope`、报告读面、快照/材料生成 | `api.go`、`report` 相关 | 材料标题必须用“任务文档”；scope digest 变更要有意为之 |

### 2.5 前端（`web/src`）

| 区域 | 文件 / 组件 | 负责什么 | 高发点 / 测试 |
|---|---|---|---|
| 壳与路由 | `App.tsx`、`views/GlobalShell.tsx`、`lib/api.ts`、`lib/types.ts` | 登录/导航/视图路由、API 客户端、类型 | 后端字段改了但类型/读取没改；`onNavigate('docs')` 视图 key |
| 总览 / 图谱 | `views/Overview.tsx`、`views/GraphView.tsx`、`components/graph/*`、`graph/model.ts`、`graph/aggregate.ts` | 目标进度、任务文档摘要、图谱、节点面板、容量 | 旧 `scope` 残留、任务文档被截断、目标卡没有全文入口、图谱/总览口径不一致；`web/tests/*` |
| 项目与文档 | `views/Projects.tsx`、`views/Documents.tsx`、`components/NewProjectDialog.tsx`、`components/ProjectSettingsCard.tsx`、`components/GraphInspector.tsx`、`components/FleetTimeline.tsx`、`views/Fleet.tsx`、`lib/documents.ts`、`lib/project-defaults.ts`、`lib/project-scenarios.ts` | 创建项目、任务/约束编辑、并发设置、任务模板 | 单文档模型残留、默认约束重复写授权资产、并发提示忽略 `max_workers`、失败与空状态混淆 |
| 运行与通信 | `views/Fleet.tsx`、`Nodes.tsx`、`Workers.tsx`、`RunCenter.tsx`、`Runs.tsx`、`CommanderView.tsx`、`Messages.tsx`、`MessagesView.tsx`、`Terminal.tsx` | 运行、节点、指挥官、消息、终端 | session/角色/是否 live 与后端不一致 |
| 证据与知识 | `views/Evidence.tsx`、`EvidenceHub.tsx`、`Assets.tsx`、`Knowledge.tsx`、`Playbooks.tsx`、`Memory.tsx`、`Vulns.tsx`、`POCs.tsx`、`Reports.tsx`、`Traffic.tsx` | 证据、资产、知识、报告、流量 | 只读投影与原始字段/版本口径 |
| 状态与操作 | `views/StateCenter.tsx`、`ProjectState.tsx`、`Decisions.tsx`、`ExternalActions.tsx`、`Access.tsx`、`ExecutionEnv.tsx`、`Toolbox.tsx` | 状态中心、决策、外部动作、登录材料、环境 | 授权/审批/等待状态展示 |
| 设置 | `views/Settings.tsx`、`views/GlobalShell.tsx`、`components/ProjectSettingsCard.tsx` 等 | 全局/项目设置；旧 goal 编辑器组件与客户端封装已删除 | 不要把旧 goal 定义入口重新挂回主界面；定义只走任务文档 |
| 组件库 | `components/*`（对话框、Callout、StatusIndicator、Picker、terminal 等）、`web/wall/*`、`web/packages/*` | 通用 UI、大屏、主题 | 视觉回归与可访问性；测试在 `web/tests` |

> 前端入口是 `web/`，构建产物写入 `internal/web/static`；改完前端必须重新 `vite build`，否则控制面仍内嵌旧版本。

### 2.6 执行宿主（`D:\code\cyber-harness`，与 Saker 分开提交）

| 区域 | 负责什么 | 与 Saker 的接口 | 高发点 / 测试 |
|---|---|---|---|
| `agent/`：`prompt`、`session`、`skills`、`subagent`、`inbox`、`evaluator`、`hooks`、`provider`、`recap` | Agent 循环、提示组装、会话恢复、技能发现、子代理、评估、钩子 | Saker run 的任务书/工作区/事件；Saker 只发任务，不直接控制 agent 内部 | 工具说明与 Saker prompt 重复/冲突；截断恢复建议是否对副作用工具安全 |
| `exts/sakerread` | 7 个只读工具（board/wake/focus/facts/changes/readiness/playbooks）及 `saker_help`，full/layered 描述、超时、参数与 schema | `$SAKER_BIN` 只读 CLI、`$SAKER_BATTLE`、`$SAKER_AGENT` 路径前缀 | full/layered 契约漂移、ids 批量总预算、截断/trailer、`/api` 前缀、schema/描述不一致；`exts/sakerread/*_test.go` |
| `exts/ioa`、`exts/inbox`、`exts/session`、`exts/skills`、`exts/subagent`、`exts/pty`、`exts/browser`、`exts/provider`、`exts/mcp`、`exts/guardrail`、`exts/jev`、`exts/scanner`、`exts/passive`、`exts/proxy` 等 | 消息、会话、技能、子代理、终端、浏览器、模型、MCP、护栏、评估器、扫描/被动/代理等扩展 | 通过 AOP/IOA、工作区文件和 `$SAKER_*` 环境交互 | 扩展安装≠能力可用；一个工具名在多个描述里出现时要逐字对齐；完整扩展表见 [04-harness-design.md](04-harness-design.md) §5.2 |
| `core/`、`aop/`、`proto/`、`pkg/`、`tools/`、`cmd/`、`web/` | harness 核心运行、协议、公共库、命令和界面 | 协议/构建产物供 Saker 使用 | 上游合并时以 `git diff`/版本和测试为准，不把 Saker 锁定文件带入硬碰 |
| `exts/sakerread/testdata/read-contract*.json`、`contract_parity_test.go` | full 与 layered 固定快照、描述 SHA/字节、schema | Saker `cmd/saker/read_contract_parity_test.go` 读取 | 任一工具描述改动必须同步快照与字节守卫；不能只改 Saker prompt |

## 3. 已收口的边界与仍需真实环境验证的范围

以下边界已经落地修复，并各有回归测试：

1. **目标定义只有一个正文写入源**：`/api/goals` 的 POST、`/api/goals/{id}/update` 以及项目级 `append-goal` 均不再注册（404/405），`append_goal` 项目动作一并移除；目标正文只由操作员通过 `PUT /api/documents/task` 写入。覆盖范围与验收清单走 `PUT /api/goals/{id}/coverage`，必须带目标 `revision`：`coverage_scope`/`coverage_manifest` 省略沿用、显式 `null` 清除、对象替换；清单变化独立递增自己的 `revision` 并撤回当前达成收据，旧盖章版本仍在 `/revisions` 可读。目标状态动作（`/close`、`/met`、`/complete`、`/reopen`、只读 `/goals` 与 `/revisions`）保留。旧 `GoalEditorDialog`、`CreateGoalDialog`、`AppendGoalDialog` 已删除；`project-scenarios.ts` 只提供“新建项目”的内置任务文档模板，不是目标编辑入口，也不再保留起点/终点或独立目标预设。
2. **多开放目标使用同一“当前目标”**：账本、board、任务文档和继续接口统一取最新未关闭且未达成的开放目标；`board.goals.current_goal_id` 暴露该 id。`POST /api/project/resume` 只接受当前开放目标，旧开放/已关闭/已达成目标返回 409 `goal_not_current` 与当前 id；空白目标 id 在盖章、关闭、重开、写覆盖范围时直接 400，不再回退到别的目标。迁移选最新开放目标；没有开放目标时只在非关闭目标中选最新达成目标；旧 `Goal.Start` 在迁移时并入任务文档。
3. **完成空闲下编辑任务文档**：不存在开放目标时保存任务文档会新建开放目标、保留旧收据并恢复调度与唤醒；原样保存（不产生新修订）不新建目标、不恢复。人工暂停、指挥官待命、未开始、模型故障和重启待对账等暂停原因不会被该操作自动恢复。旧 `completion_standby` 只在确认目标全部达成且没有待办时迁移为完成空闲，清理旧暂停不自动唤起指挥官。
4. **历史 met/closed 目标**：旧目标记录仍是当时验收的历史收据，不会被改写成当前任务文本；总览/图谱目标卡显示完整文本入口，当前口径以任务文档为准。
5. **通知去重**：已发送的 per-fact 通知 key 持久化在账本 `notice_delivery` 行中，直到对应路由检查点提交后才清理；进程内部分失败与已写发送标记后的崩溃重启重试不会重发已发送事实。IOA 写入成功与本地发送标记之间的崩溃窗口仍按至少一次处理（同批次事件 ID 可命中本地/投影重放）；不能据此声称跨所有故障点的精确一次。
6. **会话归属以 run binding 为准**：新 run 在首条非空 session 事件前不会被广告旧 marker；续跑、清理通知、重启接续、IOA 投影、旧指挥官唤醒都走绑定 helper，`FreshSince` 仅用于完全没有 binding 的旧 run。看门狗/超时停止的 pending 归入 `unowned_result`，等待让出/容量释放后必须唤醒可派发待办；被拒的继续请求保留 Done 收据。
7. **消息幂等与旧 session 解码**：同 key 同请求语义重放返回原消息（目标结束后仍可重放），改正文、`interrupt`、引用、reply/chain 或任务结果返回 409；observer 滞后、并发和重启由每 Server 的本地 pending→delivered 记录（`DataDir/message-deliveries.json`）和 event 级单飞兜底；超过 pending 宽限的结果为 503 `message_delivery_uncertain`。回复引用统一为应用层 event id；`from=ledger, kind=notice` 也按机械通知渲染；幂等重放不重写协作 journal。
8. **读面、报告与提示词契约**：`since` 超过水位返回空窗、非法值 400，绝不回落 0 重放历史；覆盖回执先去重再计数、超过 30 项明示遗漏；自动登记达到 `MaxEvidence` 必须告警；报告交付摘要覆盖索引/快照/证据副本，篡改后读取为 `incomplete`；提示词中任务文档与约束恰出现一次，短环境变量 `API`、`BATTLE`、`AUTH`、`SELF` 可用，空 `ids` 数组不降级列表；前端读失败不再当空状态，换版本先清旧详情，截断按 grapheme。

**仍需真实环境验证的边界**：本轮通过了全量 Go、前端、竞态、harness 契约与嵌入产物校验，但没有替代真实模型长时间运行、真实浏览器手工验收、真实 IOA 服务端网络故障、目标系统真实行为或生产数据恢复演练。涉及这些的改动应另开隔离验收；不要把协议测试等同于真实渗透效果。

## 4. 下次怎样找 bug

### 4.1 四步法

1. **选模块，不先全仓乱翻**：按本表确定入口包/页面；先读 `git diff --stat`、相关测试和本模块“高发点”。
2. **写出不变量**：例如“任务文档与当前开放目标文本相同”“收件箱只有在宿主 ack 后才推进”“同一 idempotency key 不产生第二条载体消息”“旧 run/timer 不结算新 run”“review 不改变事实状态”。把不变量写成一句话，才知道找什么反例。
3. **沿着时间线找边界**：正常路径 → 失败 → 重试 → 部分成功 → 并发 → 重启/恢复 → 旧数据迁移 → 权限/身份变化 → 截断/大输入 → 跨仓契约。高发点集中在这些边界，而不是正常路径。
4. **先复现，再修，再回归**：新测试必须在不修复时失败；修后跑本包测试 + 直接下游 + 竞态抽查 + 跨仓契约 + 最终全量。

### 4.2 按一句话定位模块

| 你可以说 | 先查这些 | 第一组定向测试 |
|---|---|---|
| “排查任务文档 / 迁移模块” | `internal/store/document.go`、`internal/project/project.go`、`internal/api/documents.go`、`internal/api/goal_edit.go`、`web/src/views/Documents.tsx` | `go test ./internal/store ./internal/api ./internal/project -run 'Task|Document|Goal|Migrat' -count=1` |
| “排查调度 / 并发 / 自动续跑模块” | `internal/decider/runner.go`、`internal/lifecycle`、`internal/api/autoresume.go`、`api.go` 的 `startRun*`、`dispatch_wake.go`、`cmd/saker/hub.go` 的并发字段 | `go test ./internal/api ./internal/decider ./internal/lifecycle -run 'Run|Resume|Retry|Dispatch|Capacity|Concurrent|Wake|Park|Reopen' -count=1` |
| “排查通讯 / 消息 / 收件箱 / 通知模块” | `internal/api/communication.go`、`native_inbox.go`、`mailbox.go`、`outbound.go`、`directives.go`、`internal/aopexec/session.go`、`cmd/saker/hub_post_message.go` | `go test ./internal/api ./internal/aopexec ./cmd/saker -run 'Inbox|Message|Notice|Say|Chat|Directive|Session|Participant|Idempot' -count=1` |
| “排查提示词 / 技能 / 工具说明模块” | `internal/api/prompt.go`、`collab_brief.go`、`internal/decider/decider.go`、`internal/skills/assets/{commander,collaborate}`、`internal/agentcontext/corpus.go`、harness `exts/sakerread` | `go test ./internal/api ./internal/skills ./internal/agentcontext ./cmd/saker -run 'Prompt|Skill|Context|ReadContract|Contract|Budget' -count=1` |
| “排查前端 / 总览 / 图谱 / 项目设置模块” | `web/src/views/{Overview,GraphView,Documents,Projects,Settings}.tsx`、`web/src/components/{NewProjectDialog,ProjectSettingsCard,graph/*}`、`web/src/lib/{api,dashboard,documents,types}.ts`、`web/src/graph/*` | `cd web; tsc --noEmit; node --test "tests/*.test.ts"`；`go test ./internal/web -count=1` |
| “排查账本 / 事实 / 证据 / 核验 / 报告模块” | `internal/store`、`internal/ledger`、`internal/evidence`、`internal/artifact`、`internal/verifier`、`internal/retrieval`、`internal/coverage`、`internal/report`、`internal/board` | `go test ./internal/store ./internal/ledger ./internal/evidence ./internal/verifier ./internal/retrieval ./internal/coverage ./internal/report ./internal/board -count=1` |
| “排查宿主 / 节点 / IOA / 恢复模块” | `cmd/saker/hub.go`、`hub_post_message.go`、`ioa_*`、`internal/host`、`internal/node`、`internal/ioa`、`internal/aopexec`、`internal/lifecycle`、`cmd/saker-repair` | `go test ./internal/aopexec ./internal/lifecycle ./internal/host ./internal/node ./internal/ioa ./cmd/saker ./cmd/saker-repair -count=1` |
| “排查 harness / 工具契约 / 截断 / 读面” | `cyber-harness/exts/sakerread`、`agent/tool_result_display.go`、`exts/sakerread/testdata/read-contract*.json`、`cmd/saker/read_contract_parity_test.go` | harness: `go test ./exts/sakerread ./agent -count=1`；跨仓: `SAKER_HARNESS_DIR=D:\code\cyber-harness go test ./cmd/saker -run '^TestReadContract' -count=1` |

### 4.3 排查手段（按成本从低到高）

1. **读 diff 和测试名**：测试名通常就是已经付过学费的不变量；先跑相关包，确认当前基线。
2. **临时反例**：在包内新增一个小测试，或在仓库外用 `go test -overlay`/临时 test 文件复现；**不要改真实项目数据**，用 `t.TempDir()` 和本地 fake。
3. **卡边构造**：
   - 双写/迁移：只有 scope、只有 goal、scope+goal、多个 open、met 与 closed 混合、重复保存、并发保存；
   - 时序：先 prompt 后失败、先成功一半再失败、commit 失败、旧 timer 晚到、旧 run 结束、重启/恢复；
   - 身份：旧 session marker、旧 run/旧 generation、参与者冒充 ledger、跨项目；
   - 输入：空、超长、截断、分页 `has_more`/`next_cursor`、非 UTF-8/换行注入；
   - 幂等：同 key 同 body、同 key 改正文、同 key 改可选字段（如 `interrupt`）、无 key 重复相同正文。
4. **并发与竞态**：`go test -race <包> -run '<相关测试>' -count=1`；涉及全局/Server map 时检查锁与跨 run 归属。
5. **跨仓契约**：改 harness 工具描述后必须刷新 full/layered 快照、跑 Saker `TestReadContract*`，不看旧文档数字猜。
6. **真实 UI / 真实宿主**：jsdom/React 单测不证明交互；对用户可见流程至少启动临时实例做一次手工冒烟（新建任务→派发→消息→文档编辑→总览/图谱）；涉及模型效果另开隔离试验，不混入协议测试。

### 4.4 只读审查怎么给队友下指令

最有效的方式是按模块拆成 2–3 个**只读 reviewer**，每个只报现存问题，不边看边改：

```text
只读复查，不修改文件。范围：<模块及文件>。
先跑 <定向测试>，再按这些不变量检查：<列出 3–5 条>。
重点看：失败/重试/部分成功/并发/旧数据迁移/跨仓契约。
请用临时 overlay 或仓库外探针复现可疑点，不写真实数据。
只报告现存 bug（不是建议），给 P1/P2/P3、文件行号、触发条件、后果、最小修复与应补测试；
找不到就明确说找不到，不要为了凑数复述已修复内容。
```

修完后让另一个 reviewer **只看 diff**，而不是复用提出者，专门找“新修引入的反例”。

## 5. 防复发：把教训写成约束

| 本轮真实问题 | 以后怎么避免 |
|---|---|
| 三份文档/旧 goal/旧 API 多写入源 | 单一写入路径；定义写入旧路由直接删除而不是保留兼容；界面删入口；文档只写当前来源；为任务文档目标同步写测试 |
| 收件箱在本地 `prompt` 事件就推进 | 明确规定 ack 事件集合；`executor.KindPrompt` 不得触发送达；延迟提交/失败保留的测试 |
| 旧 autoResume timer 吞新 run 的失败 | 所有延迟态带 run/owner/代次；到期先核对当前归属；按 run 清理；回归测试旧 timer 晚到 |
| 通知批量部分失败后重复 | 按收件人建模成功；已发送集合与提交检查点分开；幂等 ID 要覆盖收件人和事实版本；崩溃恢复要在 store 有持久水印 |
| 幂等键只比正文，漏了 interrupt/引用 | 请求的可观察语义字段纳入比较；可选字段变化要 replay 或 conflict；key 统一 trim；同 key/no-key 都测 |
| 旧 session marker 被广告给新 run | 以 run binding 为主；fallback 必须证明归属/时间；所有 participant/消息读路径统一用同一 helper |
| prompt 里把 `/api/graph` 直接接 `$SAKER_BATTLE` | 对可变 base 做路径规范化测试；文档/prompt/工具描述三处写同一前缀规则 |
| 提示词和技能越来越长、互相冲突 | 主文件短、主题拆分、预算测试；工具参数只写一处；跨仓 full/layered 快照；重复句子优先删而不是补新句 |
| 迁移选“最新”，在线同步选“最早” | 迁移和在线写共用一个选择函数；为 open/met/closed 组合写属性测试；同数据多路径一致 |
| 只测旧文案/旧字节让测试阻碍重构 | 测试断言行为与不变量；只对真正的对外契约做字节快照；文案变化同步迁移测试 |
| UI 无入口但 API 仍能写坏数据 | 路由退役优先于隐藏；旧组件/旧测试要么删，要么明确标 legacy 并拒绝关键写操作 |
| 通用截断提示建议副作用工具重跑 | 提示必须带“只读/可重放才重跑，否则不要自动重跑”；恢复建议按工具能力而不是全局一句话 |

**每次修复的最低交付**：一个失败的复现测试（修复前红、修复后绿）+ 受影响包测试 + 竞态抽查（并发类）+ 跨仓契约（工具/prompt 类）+ 文档当前状态 + 最终全量。能证明“旧行为会坏”比只证明“新代码能跑”更有价值。

## 6. 常用验证命令

```powershell
# 全量 Go（最终门禁；约数分钟）
go test ./cmd/... ./internal/... -count=1

# 静态检查
go vet ./cmd/... ./internal/...

# 前端
cd web
.\node_modules\.bin\tsc.cmd --noEmit -p tsconfig.json
node --test --test-force-exit "tests/*.test.ts"
.\node_modules\.bin\vite.cmd build

# harness（在 D:\code\cyber-harness）
go test ./exts/sakerread ./agent -count=1

# 跨仓读契约（在 D:\code\saker）
$env:SAKER_HARNESS_DIR='D:\code\cyber-harness'
go test ./cmd/saker -run '^TestReadContract' -count=1

# 文档链接与 Agent 文本预算
node scripts/check-docs.mjs
go test ./internal/agentcontext -count=1
```

> 排错时先跑定向测试，最后再跑全量；不要拿全量当第一把锤子。真实模型/真实目标/生产数据不在这些命令内，需要单独隔离验收。
