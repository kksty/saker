# cyber-harness 上游能力全景与 Saker 接入核对

**调研快照 · 2026-12-12**　以 [chainreactors/cyber-harness 上游 master](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/) 的 `9b0d42a6` 为主，核对 Saker `efcdf108`、维护分叉、发布分支和本机二进制。下文的 harness 源码路径相对于上游根目录。文中的提交与安装文件对应调研时点。Saker 当前职责见[核心架构](01-architecture.md)，事实修订与运行记录见[关键机制](02-key-mechanisms.md)。

**接入结论**　Saker 通过独立 Hub 与 scan 使用 harness。Saker 选择进程、配置和角色材料，scan 在自己的产品配置中组装扩展。三种原生子会话已有支持，Active Inbox Router 属于另一条装配路径。远程会话恢复回执、工作区与评估输入仍涉及分叉专有契约。

| 想回答的问题 | 阅读入口 |
| --- | --- |
| 单机单 scan 该接入什么，消息会不会泛洪 | [本期取舍](#75-单机单-scan-的接入取舍) · [真实项目的消息样本](#76-单机消息样本与路由判断) |
| 上游、分叉、磁盘文件分别是哪一版 | [版本证据](#版本证据) · [最近八项变化](#上游最近八项变化) |
| 子会话、消息和上下文各自保证什么 | [三种模式](#2-syncasyncfork-是三种组合) · [Router](#3-router-究竟指什么) · [上下文](#4-会话历史单次请求与恢复) |
| 上游还提供哪些能力，在哪里装配 | [完整扩展目录](#5-上游的产品入口和全部扩展) · [核心运行时与协议](#6-核心运行时与协议) |
| 哪些能力已复用，哪些仍待验证 | [接入核对](#7-saker-接入核对) · [验证与范围](#9-可复核的范围与测试) · [逐目录清单 CSV](data/harness-upstream-9b0d42a6.csv) |

## 版本证据

下表是 **2026-12-13 的版本证据快照**；12 月 15 日的读契约 v2 当前状态见末行，随后独立审查的读面真实性修复见 [05 §6.17](05-tool-contracts.md#617-读面真实性修复2026-12-15) 与 [08 §1.3](08-read-contract.md#13-读面真实性修复2026-12-15独立审查后)，不改写前四行的时点结论。

| 层次 | 核对到的提交 | 能据此判断什么 |
| --- | --- | --- |
| 上游默认分支 | [`master@9b0d42a6`](https://github.com/chainreactors/cyber-harness/commit/9b0d42a64c66070bdad3fcabd48fb125f2c87332)，提交于 12 月 10 日 | 远端 HEAD、默认分支和本地上游引用一致。全文以该提交形成固定快照。 |
| 维护者远端 | `kksty/cyber-harness:saker/fixes@ba1ce04b` | 查询时远端比本地分叉少 17 个提交，未包含下述上游合并。 |
| 本地维护分叉 | `saker/fixes@db2ac2c2` | `67ea656a` 合入上游。共同祖先就是 `9b0d42a6`。本地独有 70 个提交，上游独有 0 个。比较两棵树有 128 个文件修改、51 个新增。 |
| 本机磁盘文件（12 月 13 日复核） | `cyber-harness.exe` 和 `cyber-scan.exe` 均为 `db2ac2c2` | 两份 Go 构建元数据均标记 `vcs.modified=false`。安装文件只覆盖构建时提交的内容。 |
| 当前状态（12 月 15 日复核） | harness `saker/fixes@25784749`（在 `b901b170` 之上完成读契约 v2）；Saker 读契约 v2 `a71a466e`（P5 合并 `7e0ffca1` 之上） | 读契约 v2 的实现基线：六读工具描述/schema/快照、Saker 读输出与任务书更新，见 [05 §6.16](05-tool-contracts.md#616-读契约-v2从有损投影到可核对字段2026-12-15) 与 [08](08-read-contract.md)。随后真实性修复更新描述/快照与读面；提交以实际分支为准。磁盘二进制、运行中实例与分支头仍按上行各自核对。 |
| 当前合并状态（2026-12-26） | harness `saker/fixes@ba893d36`（`integrate/upstream-8eedbcf8` 同提交；代码 `84cf92e3`，merge `00457475`；合入 `upstream/master@8eedbcf8`；`ba893d36` 在 `4bf97a4e` 上仅追加探针模型断言测试）；Saker `main@ff625192`（基于 `1eec4211`；适配提交 `6161e546`，通用渗透测试定位与内置场景 `247ce402`，路线判断与无动作说明回归 `7b42f9dd`，任务书直述 `305f9f27`，audit 节点清理与通用审计证据契约 `b00bc124`，项目类型/任务模板/事实分类/完成态空闲 `ff625192`） | 上游 native shell/执行架构已合入，分叉的 ToolEnv、`CYBER_INVOCATION_*`、POSIX 路径与 prompt 口径由后续提交恢复；AOP 15 个生成文件同步到 fingerprint `aad80ce0`，读契约快照未变（32,117 B / 12,598 B）。详见 [§7.2](#72-同一名称下的版本差异)、[08 §7](08-read-contract.md#7-基线full-模式2026-12-26) 与 harness `FORK.md`。 |

提交是否可达和具体能力是否相同要分别核对。分叉可能有等价补丁，磁盘上的文件也不能证明进程内状态。上表没有从启动参数推断实际使用频次。

### 上游最近八项变化

以下按相对于本机二进制源码的提交差集整理。合并请求号可定位变更范围，不代表 Saker 自动启用了相应功能。

| 上游变更 | 本次核对的边界 |
| --- | --- |
| [#221 宿主扩展点](https://github.com/chainreactors/cyber-harness/pull/221) | 外部进程生命周期、连接级资源释放、按预算读取观测正文和单次调用的出口上下文。属于 Go 侧宿主接口。 |
| [#218 请求重试](https://github.com/chainreactors/cyber-harness/pull/218) | 客户端重试行为，与模型请求重试、消息去重分属不同层。 |
| [#222 文件解析与失败记录](https://github.com/chainreactors/cyber-harness/pull/222) | 调用期文件归属和未成功建立连接时的记录语义。 |
| [#220 WebSocket 保活](https://github.com/chainreactors/cyber-harness/pull/220) | 慢链路上的读写期限、进度与控制帧。连接仍然存活不能证明模型仍在工作。 |
| [#217 浏览器交互](https://github.com/chainreactors/cyber-harness/pull/217) | 浏览器会话提供的几何与交互能力有扩展，需与实际构建区分。 |
| [#219 终端退出](https://github.com/chainreactors/cyber-harness/pull/219) | 处理器收尾与解释器异常的错误边界。 |
| [#214 远程服务错误处理](https://github.com/chainreactors/cyber-harness/pull/214) | 外部服务拒绝与资料读取约束的表达。 |
| [#210 Relay 集成](https://github.com/chainreactors/cyber-harness/pull/210) | 引入独立扩展与条件式知识贡献。安装文件对应的旧提交中没有该扩展目录。 |

另核对了远端当前公布的 14 个分支头。除 master 外，8 个分支按 `git cherry` 未发现独有补丁。另 3 个分支的改动路径与对应合并提交逐文件一致，分别为 gateway、relay、relay-skill-guardrails。其余两个分支涉及依赖文件和两份 Relay 技能文本，未算进 master 的现行能力。分支名仍存在，无法据此推断功能尚未合并。

## 1. 先分清组件归属

```mermaid
flowchart TB
    N["Saker · 节点 Router"] --> U["Hub · AOP 事件"]
    U --> O["运行观测<br/>父子关系、终态、用量"]
    U <--> P["scan · 父会话"]
    P <-->|"委派与回报"| C["原生子会话"]
    P -->|"显式声明"| L[("账本与证据引用")]
    P <-->|"收发"| M["IOA 消息与交接记录"]
    classDef host fill:#DBEAFE,stroke:#2563EB,color:#1E3A8A
    class U,P,C host
```

节点路由选择运行所在的节点。会话中的收件箱承载消息。IOA 保存通信记录。active Inbox Router 还有自己的路由会话和持久化逻辑。这四种职责不能凭名字推断为同一组件。

| 能力 | 已核实的边界 | 设计取舍 |
| --- | --- | --- |
| 原生 `subagent` | harness 提供三种模式，Saker 保存两个模式字段并有图谱显示逻辑 | 沿用现有父子关系。模式缺失时显示未知，不凭耗时猜测。 |
| 会话 Inbox 与 IOA | 有后台回报、定向沟通、交接和消息投影 | 区分送达记录、会话回报与事实声明。 |
| active Inbox Router | harness 独立运行模式，Saker 受管节点没有走这条路径 | 暂不接管项目意图与通信，先核对有无现有路径无法表达的投递失败。 |
| 上下文变换 | harness 支持单次请求变换，未找到 Saker 显式配置该能力的路径 | 先用离线样本研究历史可追溯性。内部 Go 接口不等于 AOP 远程配置项。 |
| 压缩、回放、恢复 | 已有压缩详情、历史恢复和终态回放 | 复用结构化事件，分别核对“当时看到什么”和“现在有什么变化”。 |
| Recap | harness 有供人阅读的摘要扩展 | 仅作回看参考，不作事实、原件或交接确认。 |

## 2. sync、async、fork 是三种组合

最容易混淆的是两件事。调用是否等到答复？子会话开始时能看到多少父会话历史？

| 模式 | 运行方式 | 父对话历史 | 父会话收到什么 |
| --- | --- | --- | --- |
| `sync` | `foreground` | `fresh`，不复制历史对话 | 调用等待，结果随调用返回，不再发第二份后台回报 |
| `async` | `background` | `fresh`，不复制历史对话 | 先返回启动信息，之后收到 `subagent_completion` |
| `fork` | `background` | `fork`，复制到最近一个完整工具调用批次为止 | 与 async 共用后台回报机制，继承的对话是当时的副本 |

**三个容易遗漏的细节**

- `fresh` 描述历史对话。原生路径仍保留父会话的系统提示。它没有承诺独立工作区、独立权限或独立证据来源。
- 并行调用只返回了一部分结果时，fork 不会带走半个批次。发起后父会话读到的更正也不会倒写进这份副本。
- 匿名调用未指定模式时用 async，具名定义可以给出默认模式。显式模式优先。工具的 `timeout` 只适用于 sync。名称和标签不能代替会话 ID。

上游[注册表](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/subagent/registry.go)管理模式和生命周期，[子会话实现](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/subagent/sessionexec)决定返回方式和可复制的对话范围。与本地分叉比较，注册表、`helpers.go` 和 `execution.go` 内容相同，`tool.go` 仅修改工具说明。分叉另有最终回答等待回报的复现测试。测试增加不表示上游缺少等待逻辑。

这里还要区分注册的子代理定义、调用产生的实例、可收信的会话。共享注册表的同步执行路径可以只留下追踪事件，不能仅凭一条子级事件推定存在可交互的会话。见[上游运行时说明](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/docs/architecture.md)。

Saker 已在 [children.go](../internal/aopexec/children.go) 读取 `DelegationDetail` 的 `run_mode`、`context_mode`，经[观测投影](../internal/api/observation.go)保留，在[图模型](../web/src/graph/model.ts)中区分模式。代码支持不说明三种模式在真实运行中各占多少。

### 2.1 为什么父回合会等，Saker 却还有迟到回报

```mermaid
sequenceDiagram
    participant P as 父会话
    participant C as 子会话
    participant I as 父会话 Inbox
    participant S as Saker 观测
    alt sync
        P->>C: 发起并等待
        C-->>P: 调用内返回结果
    else async 或 fork
        P->>C: 发起后台子会话
        C-->>P: 返回启动信息
        Note over P,I: 正常收尾时仍有后台来源则等待
        C-->>I: 提交完成或失败回报
        I-->>P: 后续回合读入
    end
    P-->>S: 父回合终态
    opt 子会话观测迟到
        C-->>S: 补充终态或用量
    end
```

正常的 harness 循环会检查收件箱及活跃的消息来源。父模型已经写出最终回答，不保证父回合此刻就已结束。同步结果走调用返回，后台来源释放与完成通知由子会话收尾逻辑处理。

Saker 看的是另一条时间线。它已经收到父回合终态时，子会话的观测仍可能没有到齐。[运行结算后的补读](../internal/api/observation.go)能补充用量和终态，不能据此断言父模型已经读过回报。取消、断连或关闭超时也不能算作成功完成。具体停止与续话边界见[会话回收](../internal/aopexec/session_children.go)与[宿主与模型](01-architecture.md#7-宿主与模型)。

**与当前世界状态的关系**　同一段错误说明被 fork 复制两次，仍只有一个最初来源。fresh 会话即使得出了相同文字，也要核对它引用的原件。模型回答数量不能直接当作证据份数。

## 3. Router 究竟指什么

**上游的 Inbox Router 是一个常驻的路由 Agent，服务对象是 Agent 会话。** 它跨轮保留路由上下文。即使只有一个 scan，也可以有多个收件会话。上游[架构说明](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/docs/architecture.md)与[两份角色提示](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/inbox/extension.go#L381-L394)都将收件人判断与业务执行分开。它的输入来源也包括用户和系统事件。

| 要回答的问题 | 源码给出的边界 |
| --- | --- |
| 谁来收这条消息？ | [路由模型](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/inbox/routing.go)可以依据正文、来源、当前会话目录和既往路由记录判断未指定的去向。明确指定目标时，代码会校验选择。转交的是原始信封。 |
| 这条消息接着哪段工作？ | 普通模式面向在线会话。active 模式还认识持久目录，能区分独立请求、既有工作的补充和返回原请求方的反馈。上游的持久标识与 Saker 意图没有天然的一一对应关系。 |
| 谁决定什么时候读？ | 路由模型能看到优先级和中断标记。其唯一工具 `inbox_route` 没有预约投递或改写优先级的参数。[运行时](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/inbox/active.go)管理排队与执行时机，[会话收件箱](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/inbox/inbox.go)处理优先级和中断信号。路由回执不能证明接收者已读。 |
| 能否替代指挥官？ | Router 的职责限于消息归属。它没有业务执行工具，也不负责项目目标、事实采信或验收。 |

判断是否存在语义路由需求时，应分别看未指定收件人的消息、后续反馈归属不清的情况，以及已明确收件人但展示延后的情况。[项目样本](#76-单机消息样本与路由判断)只保留了投递记录中的目标，无法反推发送时是否需要模型选择，也无法测出模型判断的准确率。

| 名称与位置 | 处理对象 | 当前关系 |
| --- | --- | --- |
| Saker [`internal/node.Router`](../internal/node/node.go) | 请求与指定节点 | 已接入，负责节点选择与执行归属 |
| Saker [账本通知路由](../internal/store/routing.go) | 已有引用、关联与变化游标 | 已接入，向有关参与者提示变化 |
| harness `agent/inbox` | 某个会话的消息、等待与后台来源 | 原生会话机制，后台回报使用此处的 Inbox |
| harness `exts/inbox.Router` | 消息信封、路由决定与收件方 | 独立扩展，受管本机启动路径未启用 active 模式 |
| Saker 分叉 `pkg/web/api/session.go` 的 `ChildSessionRouter` | Web 侧子会话管理 | 上游同名文件没有此接口。分叉用它处理会话控制，不能与 Inbox 的收件方选择混用。 |

### 3.1 为什么有 Inbox 却没有 active Router

[Saker 的本机启动参数](../internal/host/host.go)由 `Host.nodeArgs` 生成，使用 `agent` 命令和 Web 传输。harness 的 `cmd/cyber-scan/profile.go` 在 `RunModeInbox` 且存在会话配置时才组装该 Router。`exts/inbox/extension.go` 依配置区分在线会话路由和带状态目录的 active 路径。不能从存在 IOA 或能收到后台回报推断 active Router 已启用。外部自管节点需依据实际装配另行确认。

```mermaid
flowchart TB
    subgraph A["受管本机路径 · 已有"]
        P["参与者定向消息"] --> I["IOA 记录与投递"]
        I --> V["会话收件箱或后续注入"]
        V --> F["接收者读取原文与引用"]
    end
    subgraph B["harness 独立 Inbox 模式 · 源码对照"]
        M["原始信封"] --> R["接收与去重"]
        R --> T["路由决定与目标"]
        T --> D["投递与回执"]
    end
```

两列是独立路径。图中都没有“事实成立”这一步。

### 3.2 能借鉴的契约与引入成本

- **身份与去重。** `Router.Submit` 区分来源、发送者、源会话和消息身份。部分反馈使用稳定的反馈 ID 区分逻辑回报与传输重试。普通模式的内存去重有保留范围，不能据此保证跨重启只投递一次。
- **回执含义。** `Submit` 接受信封，`Receipt.Wait` 返回路由目标或错误。取消等待不会撤销已经受理的信封。路由成功不证明对方读过、同意或完成了请求。
- **原文与部分失败。** 路由保留原始信封，多个收件方可能分别成功或失败。只显示一条整体成功会掩盖未送达者。
- **持久化成本。** active 路径有自己的历史、持久化队列和反馈记录。相关代码在 `exts/inbox/routing.go`、`store.go` 和 `active.go`。将它与现有参与者游标并排使用，会引入两份需要核对的投递进度，还可能增加模型调用。

**取舍**　保留当前定向消息的收件人语义。没有证据表明再加一层模型路由能解决既有问题。若以后出现投递争议，先按原信封、目标、路由回执和实际交付逐项核对。取证所需的最小记录应当与原有 IOA 身份一致，不复制消息正文到项目账本。

## 4. 会话历史、单次请求与恢复

```mermaid
flowchart LR
    A["已有会话历史"] --> B["BeforeModel<br/>允许追加观察"]
    B --> H["当前会话记录"]
    H --> T["请求副本<br/>TransformContext 与 Context"]
    T --> P["一次模型请求"]
    H --> C["压缩或快照恢复"]
    C --> N["后续会话上下文"]
    H -.->|"相关事件"| R["回放与人工回看"]
```

| 能力 | 核实结果 | 对当前设计的影响 |
| --- | --- | --- |
| `BeforeModel` | `agent/hooks_emit.go` 处理追加，`agent/loop.go` 将其写入对话。重试同一模型请求不会重复追加同一轮观察。 | 重复注入整份当前状态会形成新的历史副本。 |
| `TransformContext` 与 `hooks.Context` | `agent/loop.go` 在组装模型请求时调用。现有测试验证裁剪请求可以保留原会话记录。 | 可用于区分展示内容与历史。未找到 Saker 直接配置该 Go 回调的调用点，不假设远端具备相同接口。 |
| 压缩 | `agent/compact.go` 处理摘要，摘要消息附注「有损，先重读任务指定的笔记、文件或账本」。[Saker](../internal/aopexec/compact.go)读取结构化压缩事件。 | 压缩量可以测，压缩后判断是否仍有依据要另测。 |
| 快照、继承与回放 | `agent/session/session_jsonl.go` 按历史模式恢复。Saker 区分[恢复会话](../internal/aopexec/history_resume.go)和[回放事件](../internal/aopexec/replay.go)。 | 快照截断继承边界。恢复对话与重新计算项目当前认识各有职责。 |
| 人工回看摘要 | `exts/recap/extension.go` 与 `docs/user/sessions.md` 说明摘要范围。 | 摘要不能恢复原件；没有引用的摘录不能替代可核对的历史版本。 |

## 5. 上游的产品入口和全部扩展

### 5.1 先看产品选择了什么

上游以显式装配决定能力。目录中有源文件、二进制编进了某扩展、当前配置完成加载、某会话能看到它、某次运行确实使用过它，是五种不同证据。下表和扩展清单回答前两个问题及已知的加载条件。使用记录另查会话和事件。

| 入口 | 它拥有的职责 | 源码依据 |
| --- | --- | --- |
| 最小 Agent | 基础扩展、标准循环、会话、子会话和本地控制台。这个组合不装配专用代理服务。 | [cmd/agent](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd/agent/profile.go) |
| 独立 Hub | Web 服务、节点管理、IOA 服务与产品清单。清单还可以列出尚未连接的产品类型。 | [cmd/cyber-harness](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd/cyber-harness/main.go) |
| scan 节点 | 选择产品扩展，依据会话、运行模式、观测配置和构建条件安装相应组件。 | [extensions.go](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd/cyber-scan/extensions.go) · [profile.go](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd/cyber-scan/profile.go) |
| audit | 独立 Go 模块，自有报告和遥测组合。Saker 的 [构建脚本](../scripts/build-harness.ps1)只产出 Hub 与 scan。 | [cmd/audit](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd/audit/internal/app/profile.go) |
| Go 嵌入宿主 | 可以只拥有工具运行时，也可以拥有会话。构造、加载和关闭各有职责。 | [pkg/harness](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/harness/harness.go) · [宿主说明](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/docs/developer/hosting.md) |
| 生成与验证 | `cmd/gen` 生成协议代码，`cmd/harness` 放置验证套件与样例。两者均未计为额外产品。 | [cmd 目录](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd) |

### 5.2 全部 37 个扩展目录（上游 36 + 分叉 `sakerread`）

按[上游 exts 树](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts)逐目录核对，行名与目录一一对应；`sakerread` 是分叉新增的 Saker 只读工具扩展。基础组合取自 [BaseExtensions](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/harness/base.go)。表中“条件”表示装配受产品、编译条件或配置影响，不能用来判断线上是否正在运行。专用安全组件仅记录职责与归属。

| 扩展 | 职责 | 上游装配与 Saker 观察 |
| --- | --- | --- |
| `agent` | 运行循环及其生命周期 | 会话组合使用，循环与会话分别拥有执行和历史 |
| `arsenal` | 外部依赖的包管理 | scan 与 audit 有各自的包管理组合，工具目录不能证明依赖已安装 |
| `browser` | 浏览器会话和交互 | scan 可选。浏览器现场的生命期独立于模型对话 |
| `cstx` | 可选原生解析运行时 | 有构建约束，未在产品组合中发现装配。[源码说明](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/cstx/extension.go)区分原生扩展与浏览器 WASM |
| `files` | 文件系统和虚拟挂载 | 基础组合，运行时文档也可来自虚拟文件 |
| `gateway` | 给既有客户端绑定外部服务配置 | scan 组合。配置绑定本身不产生新工具 |
| `guardrail` | 工具审批与相关记录 | 基础组合，具体策略取决于配置。分叉有独立修改 |
| `inbox` | 消息路由和可持久化的回执 | 独立 Inbox 路径。与会话内部 Inbox 的区别见第 3 节 |
| `ioa` | 协作客户端、服务端、消息和交接 | Hub 与节点职责分开。Saker 已有 [IOA 协议投影](../internal/ioa/protocol/README.md) |
| `jev` | 有限判断、验证与结果记录 | 依配置选择。审批使用的客户端与完整扩展的生命周期可分开 |
| `katana` | 专用采集组件 | scan 的领域扩展组合，独立于会话核心 |
| `mcp` | 外部 MCP 能力适配 | 在[嵌入示例](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/examples/mcp-agent)中有直接装配。未发现 scan 默认组合安装此扩展 |
| `native` | 会话等待与周期提示的内置入口 | scan 组合，存在等待工具不表示启用了 active Router |
| `node` | 协议命名空间的注册能力 | scan 和 audit 组合，节点身份与 IOA 身份独立 |
| `observe` | 把运行时观察转换为结构化 AOP 事件 | 按类别选择。选项范围决定可观测范围 |
| `okf` | 组织知识引用、校验和说明 | scan 与 audit 组合。知识格式校验不证明内容正确 |
| `otel` | 从既有事件导出追踪、指标和日志 | 依遥测配置选择。不能恢复未记录的历史 |
| `passive` | 外部资料来源适配 | 与产品选择及资料源配置有关 |
| `prompt` | 按用途组织具名提示内容 | 基础组合。分叉调整了默认内容 |
| `proton` | 内容泄漏检测 | scan 与 audit 有独立装配位置 |
| `provider` | 模型配置、状态及生命周期 | 基础组合。可用配置列表与某轮采用的模型要分别核对 |
| `proxy` | 连接资源与观测记录的生命周期 | scan 组合，正文保留与元数据可见性需要分别判断 |
| `pty` | 会话与伪终端协议的衔接 | scan 的会话路径及 audit 使用。已保存对话不含可恢复的活进程 |
| `recap` | 生成供人回看的简短摘要 | 上游 scan 会话路径启用，恢复时不进入模型对话。Saker 所用分叉[有意关闭](#75-单机单-scan-的接入取舍) |
| `record` | 原生桌面或窗口录制 | [构建条件](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd/cyber-scan/record_linked.go)包含专用标签。本机 scan 构建元数据没有该标签，不能据此否定普通 AOP 事件记录 |
| `relay` | 外部服务适配和相关知识贡献 | 最新 scan 有此组合，磁盘文件对应的旧提交没有该目录 |
| `sakerread` | Saker 只读账本的原生工具（board/wake/focus/facts/changes/readiness/playbooks） | 分叉新增，scan 会话组合按需装载；执行时用 per-turn ToolEnv 调 `$SAKER_BIN` 只读 CLI，不写账本；当前默认：7 个模型可见工具，Saker 宿主设置 `SAKER_READ_HELP=layered` 后七个工具都用短常驻契约并追加本地 `saker_help`（只返回完整契约，不读账本）；显式设 `SAKER_READ_HELP=full` 可回退到完整常驻说明。`CYBER_EXCLUDE_TOOLS=sakerread` 移除整个扩展（layered 下连带 `saker_help`），CLI 与 API 兜底保留。2026-12-15 读契约 v2 更新描述/schema 与输出契约（focus 默认层与 withheld、facts page/fact_meta/evidence 行、blocked 后续 offset、多 id 原子、changes fields、readiness 字段/notice、board limits/读数、wake 分段 notice），不新增工具；2026-12-17 新增 `saker_playbooks` 读取战场知识（意图召回的候选列表、全表筛选、按 id 的分类正文与来源，正文按 `next_offset` 续读），复用既有 `/api/experience`、`/api/playbooks` 读路由。2026-12-25 layered 扩展到七工具并锁定 layered 快照；多 id 总预算 5 分钟，达到上限要求拆批或逐个读 |
| `scanner` | 领域引擎与专用知识组合 | scan 按产品配置选择。与通用会话注册表分开统计 |
| `search` | 资料检索提供方适配 | scan 选配。安装扩展不代表外部服务可用 |
| `session` | 对话历史、输入队列、协议和控制台接口 | 需要会话配置。Saker 部分远程命令依赖分叉 |
| `skills` | 知识目录、来源优先级和按需读取 | 基础组合。目录可见、正文已读、已引用是不同信息 |
| `subagent` | 子代理注册表与会话工具 | 注册与会话工具分开装配。三种模式见第 2 节 |
| `telemetry` | 将规范事件保存为 JSONL | audit 的可选记录路径，与 OTLP 导出、画面录制不同 |
| `terminal` | 命令解释与进程资源 | 基础组合。第 7 节区分宿主回调与远程 API |
| `tmux` | 后台终端会话 | 基础组合。独立于模型对话的保存和恢复 |
| `tui` | 注册终端展示内容 | 本地和有展示需求的组合使用，加载不等于已打开终端 |
| `web` | Web 路由、能力清单和服务生命周期 | Hub 组合。上游 Web 的展示能力不自动出现在 Saker 控制台 |

### 5.3 扩展之外的代码

[核心层](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/core)包含 16 个一级目录。扩展、资源和注册表维护生命周期，`hooks` 与 `operation` 表达调用边界和归属，`events` 与 `eventbus` 分别负责规范事件与进程内通知。其余目录覆盖协作、判断、网络出口、命名空间、进程、遥测、工具、裁剪与协议类型。

[宿主包](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg)覆盖连接、命令行、配置、控制台、嵌入式宿主、节点、输出、产品配置、RPC、Web、内部实现与测试支持。与 [tools](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/tools) 中的具体实现存在多对多关系。仅凭实现目录数量不能推出模型有多少种有效工具。

上游 [Web 前端](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/web/frontend/src)另有能力清单、运行时服务、页面组件和查看器。归档、浏览器侧派生缓存与 Saker 项目账本是三个独立范围。上游已有随事件保存的原件引用和按历史操作回看的设计，不能用浏览器中当前可见的内容反推当时记录是否存在。

## 6. 核心运行时与协议

### 6.1 生命周期与可见性

| 层次 | 上游契约 | 阅读时容易误判的地方 |
| --- | --- | --- |
| 扩展 | [扩展集合](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/core/extension)按声明顺序加载，失败逆序回滚。共享能力借用和多方贡献分别管理 | 声明成功、加载成功、完成关闭要分别看。部分初始化也需要释放资源 |
| 会话 | Session 持有历史与队列，Turn 接收一次外部输入，Run 可含多次模型请求，评估反馈还可能开启后续 Run | 父回合终态、一次工具调用结束、项目意图完成属于不同层次 |
| 模型 | [Provider](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/provider)处理模型协议、流式输出、重试与计量。输入窗口、单次输出上限和累计预算各自独立 | 重试中的消息可能共享逻辑 ID，不能简单累加所有片段或把窗口大小相加 |
| 停止与评估 | [标准循环](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/loop.go)区分正常结束、显式终止、达到轮数、达到预算、取消和异常。评估器有单独的是否通过与是否继续判断 | 结束、判定通过、有可归属原件三者各有证据 |
| 提示与知识 | [知识管理](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/docs/user/knowledge.md)区分内置材料、项目材料、路径来源和按需展开。OKF 记录知识及引用 | 显示在目录中不证明进入过本次请求，重复加载不会增加独立依据 |
| 交接与恢复 | [会话恢复](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/session/session_jsonl.go)依据快照或继承关系恢复对话，保留源事件。回看仅渲染历史 | 恢复对话无法恢复已退出的进程、浏览器现场、实时连接或内存周期计划 |
| 观测 | [运行时观察](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/observe/extension.go)、[遥测导出](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/otel)、[事件归档](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/telemetry)各自有独立职责 | 未启用某类观测时，记录为空不能证明对应活动从未发生 |

### 6.2 两组共 26 个钩子

按两个声明文件中具名的 `NewPoint` 统计。此处统计可挂接的位置，未统计在运行中装了多少处理器。

| 声明位置 | 数量 | 语义 |
| --- | ---: | --- |
| [Agent](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/hooks/points.go) · 会话与运行 | 5 | `session_start`、`session_end`、`before_run`、`run_end`、`inbox_wait` |
| Agent · 模型与上下文 | 5 | `before_model`、`after_model`、`model_request_policy`、`context`、`before_compact` |
| [工具运行时](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/core/tool/hooks/points.go) · 工具与命令 | 7 | 工具调用四处，命令生命周期三处 |
| 工具运行时 · 进程、文件和 HTTP | 9 | 进程五处，文件访问两处，HTTP 完成两处 |

这些都是进程内接口。AOP 可以承载由扩展发出的观察事件，远端收到一个事件不代表远端能注册对应的 Go 回调。

### 6.3 七组 RPC 的范围

按 [proto/rpc](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/proto/rpc) 的服务声明统计，共 21 个方法。类型定义和服务声明位于不同目录。下表未把 HTTP 路由、动态命令和 AOP 消息类型混入方法数。

| 服务 | 方法数 | 范围 |
| --- | ---: | --- |
| AgentService | 1 | 节点列表 |
| AOPService | 1 | 双向信封流 |
| ArtifactService | 1 | 原件同步 |
| SessionService | 7 | 会话更新、列表、读取、重置、删除、命令目录、事件页 |
| ConfigService | 6 | 读取与更新配置、选择配置、模型清单、模型与连接检查 |
| ScanService | 4 | 专用运行的提交、状态、列表与取消 |
| SystemService | 1 | 系统状态 |

[协议说明](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/docs/api.md)区分三类标识。请求 ID 表达请求与回复的关系，事件序号描述会话内顺序，投递游标定位持久流中的读取位置。历史 JSONL 存的是事件，传输层还包含信封。以事件序号替代游标可能让恢复时的缺页看起来像没有新内容。

## 7. Saker 接入核对

### Kit 的组装边界

| 层次 | 负责选择的内容 | 核对位置 |
| --- | --- | --- |
| Saker 控制面 | 构建并启动 Hub、scan 两个产品入口。Hub 读取共享配置，scan 读取节点配置，控制面专属字段留在 Saker。 | [构建入口](../scripts/build-harness.ps1) · [运行配置](../internal/settings/runtime.go) |
| scan 产品 | `cmd/cyber-scan/profile.go` 组装会话，`extensions.go` 组装基础扩展和可选项。部分扩展随产品默认注册。 | 分叉中的 `cmd/cyber-scan/composition_test.go` 与 `exclude_tools_test.go` |
| 角色与运行 | Saker 提供角色材料和本轮选择的 Skill。扩展已注册、模型能看到入口、正文进入输入是三个独立问题。 | [会话中的 Skill](02-key-mechanisms.md#会话中的-skill) |

Saker 当前在产品配置和角色输入两层按需选择。Go 库 `pkg/harness.Config` 供嵌入式宿主使用，Saker 没有通过该结构逐项装配 scan。核对默认加载范围时以实际构建的 scan 入口为准。分叉补丁及对应回归测试由 cyber-harness 仓库的 `FORK.md` 维护。


### 7.1 当前能用哪些证据判断能力

下面五层信息各自有用途。遇到“源码里有，界面里看不到”时，可以从最后一次有证据的层次定位差异。

| 证据 | 已核实的位置 | 能回答的问题 |
| --- | --- | --- |
| 产品声明 | 上游 [Web 清单](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/web/manifest.go)及其[注册位置](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/web/extension.go)；Saker [本机诊断](../internal/api/host_diagnostics.go)按需调用 `ProductManifest` 读取 Hub 的 `GET /api/manifest`（仅 Hub，scan 节点没有该路由） | Hub 声明了哪些功能、协议类型、界面贡献和可连接的产品？ |
| 实际构建 | 本机两个可执行文件的 Go 构建信息、[构建脚本](../scripts/build-harness.ps1) | 使用了哪一版源码、哪些构建标签？例如 Hub 有 `full`，scan 没有，两者都无 `record`。 |
| 节点状态 | 上游 [runtime_info.go](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/node/runtime_info.go)及 Saker [本机就绪判断](../internal/host/host.go) | 哪个节点已报告运行环境、模型和就绪信息？ |
| 会话声明 | 上游 [会话命令目录](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/session/commands.go)和 Saker [session_rpc.go](../internal/api/session_rpc.go) | 当前会话列出了哪些命令？目录还可能包含 Skill 和注册命令，不能替代完整工具清单。 |
| 实际记录 | Saker [AOP 事件查询](../internal/aop/connect.go)和[运行观测](../internal/api/observation.go) | 发生过哪些调用、回报、用量和终态？缺少某类观测时结论保持未知。 |

Saker 已使用节点信息、会话命令和事件；[本机诊断](../internal/api/host_diagnostics.go)在操作员打开节点页时按需读取 Hub 的 `GET /api/manifest`（`ProductManifest`），这是产品声明的实际来源，只代表 Hub，不覆盖 scan（见 7.5 与 [02 构建与配置诊断](02-key-mechanisms.md#构建与配置诊断)）。除该诊断外，对控制面生产代码检索未找到其它直接读取 `/api/manifest` 的调用。本机节点的 `observeKinds` 默认只选择 HTTP，存在 OTLP 端点配置时还选择工具、命令和进程。它没有直接选择文件观察。不能据此推断其他类型的 AOP 事件都不存在。

### 7.2 同一名称下的版本差异

| 主题 | 上游 master | 本地分叉与 Saker 的差异 |
| --- | --- | --- |
| 子会话与路由 | 三种模式、完整批次边界和 [Inbox 持久化](https://github.com/chainreactors/cyber-harness/pull/193) 已存在 | `exts/inbox` 子树三份源码一致。Saker 的本机装配仍是 Agent 路径，协议存在不等于 active 模式已启用。 |
| Web 侧子会话关闭 | 上游 [session.go](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/web/api/session.go) 未定义 `ChildSessionRouter` | 磁盘对应提交也没有该接口。本地分叉 `94e12c7a` 增加对已归档子会话的关闭处理。运行中实例不能按新源码推断结果。 |
| 会话恢复 | [历史重建](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/session/session_jsonl.go) 已有；[上游命令协议](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/proto/types/command.proto) 的 `CommandResult` 没有 `session_id` | 分叉提供远程 `/resume` 与结构化后继会话 ID；合并后的 `/resume` 已去掉工作区路径白名单/静态闸门与结果文本里的 session id，只保留 `CommandResult.session_id`。Saker [history_resume.go](../internal/aopexec/history_resume.go) 只读结构化字段，不解析文本。磁盘对应版本也有该字段。 |
| 终端与命令环境 | 上游 `tools/terminal` 改为宿主原生 shell：Windows 依次探测 Git/MSYS bash、pwsh、cmd，Linux/macOS 用系统 bash/sh；外部程序按宿主 PATH 运行 | 分叉在原生 shell 上恢复每轮 ToolEnv 与每次调用的 `CYBER_INVOCATION_SESSION/TURN/CALL` 注入（`tools/terminal/bash.go`），并恢复 `Session Started` 与 `## Constraints` 等提示与环境口径。Saker 的 `$SAKER_*`、只读工具与 `$SAKER_BIN declare` 依赖这些变量；Saker 当前 Windows 验收宿主仍要求 Git for Windows 的 Bash 与 POSIX 工具，只有 pwsh/cmd 的配置尚未验收 |
| 角色契约与工具排除 | 上游 scan 默认组装 benchmark 角色与 OKF；`CYBER_AGENT_ROLE` 取 `benchmark`（缺省）或 `embedded`，未知值报错；`CYBER_EXCLUDE_TOOLS` 仅排除工具名（`subagent`/`ioa`/`sakerread`） | 合并后分叉/宿主：Saker `hostEnv` 显式设置 `CYBER_AGENT_ROLE=embedded`（去重覆盖同键），`CYBER_EXCLUDE_TOOLS` 不再追加 `benchmark`；P4/P5 评估脚本改用 role env，旧排除名单里的 `benchmark` 被丢弃。 |
| 运行输入 | 上游 [会话协议实现](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/session/protocol.go) 不含 Saker 专用的两种类型 | `saker.WorkDir` 与 `saker.RunGoal` 来自分叉，Saker 的[执行适配层](../internal/aopexec/executor.go)有对应契约。 |
| 压缩与评估 | [标准压缩](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/compact.go)与[评估续轮](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/evaluator/loop.go)有不同的失败处理。评估器在不继承上下文且压缩报错时会重置 | 本地分叉明确区分跳过压缩和实际失败，跳过时保留历史。磁盘版本早于该修订。不能把主循环的压缩测试外推到评估续轮。 |
| 用量 | 上游有 `CompactDetail` 和上下文窗口配置 | 分叉还把 `context_window` 作为非累加值处理，并删除评估器写入 usage.Detail 的 `eval_model_hash`（FNV 模型名哈希），只保留 `usage_missing` 等真实计数；Saker 已删除 `EvalModelHash` 字段与读取，旧记录 JSON 忽略该键。Saker 区分窗口、峰值与末次上下文用量，缺少读数时不能自行补齐。 |
| 传输 | 上游包含慢链路保活与读写期限更新，见 [stream.go](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/aopws/stream.go) | 本地分叉仍有关闭原因等独立修改。Saker 的[连接实现](../internal/aop/client.go)单独维护，不能把一端的行为当作另一端已验证。 |

### 7.3 最新上游的宿主扩展点

[#221](https://github.com/chainreactors/cyber-harness/pull/221) 最重要的变化是细化了资源所有权。它没有新增一组可以由 Saker 远程调用的模型工具。

| 新边界 | 源码中可以证明的行为 | 仍缺什么证据 |
| --- | --- | --- |
| 外部进程 | [外部进程生命周期接口](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/core/tool/external_command.go)由宿主管理调用退出与清理 | 在上游非测试代码中未见该接口的实际注入点，不能假设当前节点已使用 |
| 连接命名空间 | [无 Agent 的工具宿主](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/node/tool/node.go)可持有连接级清理函数，取消先于清理 | 该组合与 Saker 的会话节点不同。隔离测试证明的是连接清理顺序 |
| 观测正文 | [FlowStore](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/tools/proxy/flow_store.go)可以限制单次读取的正文预算 | 预算测试验证了按量读取。未见 Saker 直接使用该 Go 接口，不能报告已有内存收益 |
| 单次调用资源 | [资源配置接口](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/tools/proxy/config.go)区分共享资源生命周期与单次使用 | 宿主可提供的接口没有直接说明实际产品装配或某次运行情况 |

### 7.4 哪些已有机制值得复用

1. **优先核对版本与能力来源。** 目前能证实的缺口是同一台机器上的源码、发布分支、磁盘文件不一致。产品清单、实际构建、会话目录和事件可以互相校验，先保留各自的观察时点。
2. **保留原件与展示层的区别。** 事件分页、压缩详情、原件引用和仅供人回看的 recap 都有现成边界。核对历史引用时，优先核实读取范围和来源版本。
3. **对未接入能力保持条件判断。** 现有证据不足以说明 Saker 需要第二套路由、全面切换宿主或另存一份会话历史。当前也没有实测数据证明任一模式使用不足。

### 7.5 单机单 scan 的接入取舍

**范围为一台机器、一个受管 Hub、一个常驻 scan。** 操作员从 Saker 进入，现有进程继续独立管理。一个节点可承载多个会话。下表按 [01 的宿主边界](01-architecture.md#7-宿主与模型)核对。

| 需求 | 已有能力与差距 | 取舍与验收 |
| --- | --- | --- |
| 解释本机版本与能力差异 | [Host.Status](../internal/host/host.go)提供进程、就绪、重启与错误信息。[SystemService.GetStatus](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/web/service/service.go)可提供 Hub 报告的版本和配置加载状态，[manifest](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/web/manifest.go)给出产品声明。| [Saker 宿主诊断](../internal/api/host_diagnostics.go)按需读取 Hub 版本、配置载入状态与产品声明。磁盘构建、Hub 自报状态和 scan 的实际运行事件各有独立来源。 |
| 解释某个会话为什么看不到命令 | [会话命令与历史](../internal/api/session_rpc.go)已接 `ListCommands`、`ListEvents`。单次会话的目录可能与产品清单不同。 | **复用现有界面。** 产品声明、该会话列出的命令、历史中实际发生的事件分别标明来源和时点。三者有差异时保留原始结果，无需新建工具目录。 |
| 追溯旧摘要与事实更正 | [压缩详情](../internal/aopexec/compact.go)已读 `CompactDetail`，[执行结果](../internal/aopexec/executor.go)能收到压缩前后用量、保留消息数或错误。[交接](01-architecture.md#5-会话与交接)已有版本化记录。 | **复用现有事件做历史对照。** 旧快照中能看到压缩发生的时点和原始读数，再查交接当时的引用与当前版本。没有详情就保留未知。用量下降无法证明引用仍然有效。 |
| 解释子会话的来源和时间 | [子会话投影](../internal/aopexec/children.go)已读 `DelegationDetail`，[图谱](../web/src/graph/model.ts)已经区分 sync、async、fork。 | **保留现有三种模式。** 用合成记录核对继承、迟到回报与未知模式的显示，不把回报发生时间解释成父会话阅读时间。 |
| 解释消息突增 | [账本通知](../internal/store/routing.go)、IOA 和[参与者收件箱](../cmd/saker/ioa_native_inbox.go)已分别处理通知归属、原始消息和离线记录。 | **补充只读统计，暂不新增 active Router。** 按下节区分重复行、多目标通知与人工待办。未指定收件人和反馈归属不清的问题单独评估。 |
| 自动生成额外回顾 | 上游 [scan 会话装配](https://github.com/chainreactors/cyber-harness/blob/9b0d42a64c66070bdad3fcabd48fb125f2c87332/cmd/cyber-scan/profile.go)含 `recap`。核对 `49392212` 与 `db2ac2c2` 的 `cmd/cyber-scan/profile.go` 和 `recap_profile_test.go`，两版均有意省去该组件，原因是额外摘要调用未计入运行用量。 | **维持关闭。** 沿用决策记录和交接回执。若将来单独评估人工回看功能，先核对调用成本与可见范围。 |

`TransformContext` 是宿主内的 Go 回调。Saker 与宿主分进程运行，单机部署也保留这条边界。会话历史和恢复依据见[宿主与模型](01-architecture.md#7-宿主与模型)。

### 7.6 单机消息样本与路由判断

**单机仍需要消息路由。** 样本里能看到短时集中分发，也有重复传输行。观察层去重与预期一致。尚无证据证明持续积压、重复阅读或目标选错。Saker 的收件人归属和输入核对见[通信与观测](02-key-mechanisms.md#3-通信与观测)。新增 Active Router 会引入另一份投递进度，无法仅凭消息总量证明值得引入。

#### 样本口径

使用 2026-12-12 提供的一份项目导出，仅读取导出清单、会话索引与两份消息 JSONL。以下只保留汇总，不收录项目名、地址、正文或消息 ID。会话索引有 298 条记录，只有一个不同的 `agent_name`。这不能还原进程数量、并发度或当时的构建提交。项目消息首尾相距约 29 小时 12 分钟，中间包含空闲时段。

| 分层 | 样本结果 | 可以判断什么 |
| --- | --- | --- |
| 传输记录 | `ioa-messages.jsonl` 有 1,833 个不同的行 ID，其中 431 条 `fact_notice`。 | 仅统计归属本项目的记录，不使用实例总量。 |
| 应用信封 | `meta_json.id` 共 1,810 个。21 组各出现两次，1 组出现三次。22 组都是事实通知，组内发送者、元数据、内容及引用相同。 | 多出 23 行，约占事实通知传输行的 5.34%。重复原因未确定。 |
| 观察记录 | `ioa-observer-records.jsonl` 有 1,810 条，信封 ID 集合与原始记录完全一致。每个重复组仅对应一条，去重后有 408 条事实通知。 | 与 [Observer.Key](../internal/ioa/observer.go) 的去重行为一致。这一层没有发现缺失信封，无法推断模型看过几次。 |
| 观察时间 | 观察记录中 `observed_at - created_at` 的中位数约 2.79 秒，P95 约 4.90 秒。 | 表示被观察到的延迟。收件人等待时间、未读积压和界面红点次数均未知。 |

按观察记录关联原始行，按 `created_at` 排序，用左闭右开的滑动窗口统计。单地址列按 `target.session_id` 分组取最大值，各列的峰值可来自不同窗口。地址可能是逻辑占位地址，不能等同于唯一用户或真实运行中的会话。

| 窗口 | 全项目原始行峰值 | 全项目不同信封峰值 | 单地址不同信封峰值 |
| --- | ---: | ---: | ---: |
| 1 秒 | 8 | 7 | 3 |
| 60 秒 | 25 | 22 | 6 |
| 5 分钟 | 38 | 37 | 8 |

1 秒峰值中，7 条事实通知正文相同，信封 ID 和目标地址各不相同。若按正文全局去重，会把 7 次面向不同地址的通知误报成 1 次。一个 60 秒峰值窗口有 19 条事实通知和 3 条普通消息，共涉及 6 个目标地址。它们是历史样本，不作为频率上限。

#### 如何判定是否需要改路由

| 操作员看到的现象 | 应核对的记录 | 本期处理 |
| --- | --- | --- |
| 同一条似乎出现多次 | 对比传输行 ID、应用信封 ID、原始收件地址和观察投影 | 统计中分别显示传输行和不同信封，保留原件。遇到同 ID 不同内容或不同收件地址，单独列出差异。 |
| 同一内容同时出现很多次 | 先看目标地址是否不同，再回看当时的显式收件人或关联依据 | 允许在只读视图汇总并展开，不按正文合并原始消息。仅凭相同内容无法判断收件人是否合适。 |
| 普通消息看似被通知挤住 | [已保存消息的补读](../internal/api/native_inbox.go)把普通消息和通知分开展示，但两者共享连续前缀。任一部分放不下，后面的记录会留待以后。 | 用合成样本核对剩余记录和位置。观察日志没有完整展示轨迹，不能从本次数据推断真实排队时长。积压与收件人选择分别归因。 |
| 界面反复提示 | [消息页](../web/src/views/Messages.tsx)的新消息提示、[操作员待办](../internal/api/operator_inbox_summary.go)和读取错误各有来源 | 分别核对筛选切换、页面刷新、待办数量和读取失败。历史导出不含前端交互，不能认定出现过重复告警。 |

若现有记录无法区分“已保存、已向会话展示、已阅读”，直接标明能验证到哪一步。不要用观察时间推算阅读时间，也不因缺少已读证据新增已读协议。

[本地对照脚本](../scripts/batch7-comparison.ps1)覆盖三种读取方式、SQLite 存储、地址冲突与恢复。路由样本只用于核对组件归属，不能据此判断模型是否阅读了消息。

## 8. 待验证设计与退出条件

优先复用已有的观测和回放，不新增路由服务、消息副本或会话存储。以下验证限于合成文档、本地假模型和临时目录。

| 问题 | 用什么材料验证 | 什么结果会改变设计判断 |
| --- | --- | --- |
| 三种模式在界面上是否可辨 | 同一份文档的三组模拟父子会话与一组缺失模式的历史事件 | 若显示与原始字段不一致，先修正投影或展示。缺失信息保留未知。 |
| 迟到的回报是否被当作父模型已读 | 将会话回报、父回合终态、观测到达分别记录，交换后两者顺序 | 若观测时间被展示为阅读时间，修正时间语义，不增加已读协议。 |
| Router 与现有投递是否存在实质差距 | 模拟重复信封、明确收件方、部分目标失败及重启 | 比较收件方、原文、重复数和错误可见性。现有路径能解释结果时，保留原装配。 |
| 旧引用是否在恢复后被误认成当前依据 | 使用[文档负责人变更样本](../internal/store/bench_batch7_readstyle_test.go)，分别回放更正前的快照、摘要和更正后的查询 | 检查能否找回原件、区分版本、说明分歧。若仅调整账本展示即可解决，停止扩展宿主。 |

## 9. 可复核的范围与测试

### 9.1 全仓清点口径

[逐目录清单 CSV](data/harness-upstream-9b0d42a6.csv)覆盖上游固定提交的 1,626 个非目录条目，按目录分成 141 组。1,624 个为普通文件对象，其中 1,142 个 Go 文件包含 521 个 Go 测试文件，另有 18 个 proto 文件和 90 个 Markdown 文件。其余两个是外部子模块指针，分别指向 `tools/templates@cc5dd3f6` 和 `web/frontend/cyber-ui@147423bd`。未递归审阅外部仓库。

复核时对三个提交分别取 `git ls-tree -rz`。以每条上游路径为准，根文件归入 `(root)`，一级目录直属文件归该目录，其余路径归前两级，组间互斥。末两列按相同路径的 Git 对象 ID 比较，统计分叉或磁盘对应源码中内容不同、缺失的条目。它们分别合计 128、178。分叉独有的新增文件不在上游清单中，因此不能把该合计当作双向差异总数。

全仓清点覆盖目录、文件类型和版本差异。行为判定另查装配入口、实现和测试。每个模块都列入清单，不代表每种配置、第三方服务和运行条件都已实测。

### 9.2 上游隔离测试

在上游 `9b0d42a6` 的临时归档中，关闭 Go 工作区和模块代理，使用已有依赖与本地测试数据。以下 **12 个包、31 个顶层测试全部通过**。子用例不重复计数。未启动项目实例、提交真实模型请求或更换二进制。

<details>
<summary>展开查看全部测试名称与上游源码位置</summary>

| 上游包 | 通过数 | 测试名称 |
| --- | ---: | --- |
| [`agent`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent) | 3 | `TestBeforeModelAppendOnlyAndOnceAcrossRetry`<br/>`TestCompactHistoryRejectsTruncatedSummary`<br/>`TestTransformContextAppliesOnlyToProviderRequest` |
| [`agent/session`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/session) | 3 | `TestLoadResumeStateRebuildsCanonicalTranscript`<br/>`TestLoadResumeStateRejectsEventsWithoutHistoryMetadata`<br/>`TestLoadResumeStateRejectsDuplicateEventIDs` |
| [`agent/skills`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/skills) | 2 | `TestBundleSkillLoadsAndReads`<br/>`TestReadVirtual` |
| [`agent/subagent`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/subagent) | 1 | `TestModesTimeoutAndPreparationFailureReleaseAdmission` |
| [`agent/subagent/sessionexec`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/agent/subagent/sessionexec) | 6 | `TestBackgroundCompletionReportsErrorWithoutResult`<br/>`TestSubAgentSyncReturnsResult`<br/>`TestSubAgentAsyncOutlivesInvocationContext`<br/>`TestSubAgentForkInheritsParentConversation`<br/>`TestSubAgentInheritsParentSystemPrompt`<br/>`TestForkWaitsForWholeParallelToolBatch` |
| [`exts/inbox`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/inbox) | 4 | `TestStoredMessageMetadataRoundTrip`<br/>`TestActiveHistoryDedupAndRestart`<br/>`TestRoutingPreservesEnvelopeAndRetriesOnlyFailedRecipient`<br/>`TestRouterRejectsExecutionAndHonorsExplicitTarget` |
| [`core/extension`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/core/extension) | 3 | `TestFailedLoadReleasesBorrows`<br/>`TestSetLoadsAndClosesLinearly`<br/>`TestLoadFailureRollsBackIncludingFailingExtension` |
| [`pkg/aopws`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/aopws) | 2 | `TestStreamRoundTripsBothEncodings`<br/>`TestStreamReadDeadlineRenewsOnEveryMessage` |
| [`pkg/node/tool`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/node/tool) | 1 | `TestOpenNamespacesReceiveUnclaimedCancellationAndDrainAfterCancel` |
| [`pkg/web/service`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/pkg/web/service) | 3 | `TestWatchEventsResumesAfterCursor`<br/>`TestWatchEventsReplayPagesAndFilters`<br/>`TestWatchEventsSendsBeforeReadingLaterPages` |
| [`tools/proxy`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/tools/proxy) | 1 | `TestBoundedFlowHydratesOnlyWithinBudget` |
| [`exts/recap`](https://github.com/chainreactors/cyber-harness/tree/9b0d42a64c66070bdad3fcabd48fb125f2c87332/exts/recap) | 2 | `TestRecapPersistsButDoesNotEnterResumedConversation`<br/>`TestCloseCancelsWorkerAndSupportsDrainRetry` |

</details>

### 9.3 相关验证入口

| 仓库 | 可复查的测试 |
| --- | --- |
| 上游与分叉 | 上游 `agent/subagent/sessionexec/subagent_test.go` 覆盖三种模式、系统提示与完整批次边界。分叉另有 `subagent_final_answer_test.go`，验证同步返回与后台等待，未计入上游 31 条。 |
| harness | `exts/inbox/extension_test.go` 覆盖原信封、明确目标与部分失败。`active_test.go` 覆盖历史、去重与重启。 |
| harness | `agent/before_model_test.go` 与 `agent/loop_test.go` 分别验证追加频率、请求范围和原对话保留。 |
| Saker | [父子会话归属](../internal/aopexec/children_test.go)、[关闭超时记录](../internal/aopexec/session_children_report_test.go)、[压缩事件](../internal/aopexec/compact_test.go)以及[冻结事实读取](../internal/store/projection_test.go)。 |

这些用例验证的是接口语义。尚未测量运行中的模式分布、重复阅读成本、真实投递率或启用独立 Router 后的收益。只有验证并合入的行为才写入 01、02。
