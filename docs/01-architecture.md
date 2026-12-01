# Saker 核心架构（痕迹协作版）

Saker 是单用户、单实例、多项目的授权安全测试平台。Go 控制面维护项目、痕迹库、会话与运行状态；Web 控制台提供操作、观察与报告入口；Hub 连接 scan 节点，scan 承载模型会话及工具。构建、门禁与协议同步见[贡献说明](../CONTRIBUTING.md)。

本文描述**痕迹协作架构（B 架构）**：没有常驻指挥官，没有中心调度器与自动派发。蜂群中的执行者围绕共享痕迹库自主开启、执行与停止意图；Router 仅负责按需消息分发与路由判断；痕迹库是事实、线索、证据与状态的唯一真值；操作员掌握起点、终点、内置约束、审批与启停红线。实施顺序、当前状态与环境见第 8 节。

## 1. 系统边界与协作原则

- **操作员**：定义起点、终点与内置约束；控制项目启停、人工介入与工具审批策略；查看痕迹图谱、回放过程与发起报告。
- **执行者（蜂群成员）**：在 Harness 会话中工作，依托工作区与痕迹库协作。执行者可自主**开启、执行、停止**意图，常规在原会话里原地推进，必要时通过交接快照切换会话或路线。
- **Router（`exts/inbox`）**：唯一的消息分发与路由判断组件，由 `cyber-scan inbox` 装配。根据消息、会话列表与执行记录列表决定投递去向（在跑会话、已有 `task_id`、新 `task_id` 或丢弃），不读痕迹库，不替代业务裁决。
- **按需判定者（Judge）**：不常驻。仅在项目空闲且目标未收口时执行规划简报，或在连续空转 / 同伴仲裁请求时对照终点判定目标达成与否或裁决冲突。
- **看门狗（Watchdog）**：负责节点/运行存活检查、痕迹库对账、异常运行收敛，以及控制面重启后按规则恢复项目。
- **复核与报告**：独立于主运行链路。复核不阻断派发与执行；报告基于痕迹库快照、项目文档与原始证据生成。

### 1.1 事实与意图的运行模型

```mermaid
flowchart TB
    Operator["操作员 · 起点/终点/约束/审批"] --> Trace["痕迹库（Trace Store · SQLite）"]
    Executor["执行者 · 蜂群会话"] -->|"自主登记意图 / 写事实与线索 / 写交接快照"| Trace
    Executor <-->|"工作区文件与证据"| Workspace["Case 工作区"]
    Executor <-->|"swarm / team / handoff / checkpoint"| Space["IOA 空间"]
    Space --> Router
    Trace -->|"变化事件与简报触发"| Router["Router · 路由模型分发"]
    Router -->|"投递消息 / 起执行记录"| Executor
    Router -->|"规划 / 收官 / 仲裁简报"| Judge["按需判定者"]
    Judge -->|"判定结论写回"| Trace
    Watchdog["看门狗"] -.->|"存活检查 / 对账 / 重启恢复"| Trace
```

## 2. 意图的自主生命周期（无调度器、无自动派发）

1. **自主开启**：执行者在探索中发现新目标、新分支或可独立验收的工作时，直接登记意图（包含标题、说明、验收标准、依据事实/文档与适用约束）。登记即写入痕迹库，**不触发自动派发队列强推**；由当前执行者自行切换，或由其他空闲执行者按需认领/拉取。
2. **自主执行，原地继续优先**：
   - 同一立足点上的顺理成章推进，优先在原会话里继续：实例不结束，等下一条消息时用 `inbox_wait` 让出并发名额，shell、隧道、监听这些环境状态都留着。实例一结束，它名下的后台进程就停。
   - 执行过程中通过定期提醒机制与关键节点落痕，及时把新立足点、凭据、服务与漏洞事实写入痕迹库。
3. **自主停止与交接**：
   - **完成停止**：满足验收标准且关键事实与证据落痕后，执行者标记意图完成，并交代下一步：登记下一步意图并续做或交接，或写明没有下一步的原因。
   - **放弃/死胡同停止**：确认路径不可行、前置条件不成立或投入无收益时，记录死胡同原因后主动停止该意图。
   - **交接停止**：遇到换路线、换目标、单线卡死需重置视角，或会话上下文达到约 **85%** 阈值时，先写入交接快照与当前痕迹，再结束当前会话/路线。阈值由控制面按模型接口返回的用量估算，不靠执行者自估；下一次执行读取快照与痕迹库接力。
4. **推进判断**：
   - **局部推进**：看是否持续产生新事实、新证据、有效状态变更或明确证伪旧线索；连续多轮无增量视为停滞。
   - **全局推进**：看对照终点所需的未满足条件或关键资产覆盖是否在减少。
   - **系统运转**：看是否存在活跃执行与有效痕迹更新；无活跃执行且无未决意图时自然进入空闲/暂停态。

## 3. 痕迹库、焦点投影与工作区

| 项目用语 | 含义 |
| --- | --- |
| 意图 | 可独立验收的一项工作 |
| 事实 | 有稳定 ID、断言版本和来源引用的记录 |
| 线索 | 需要进一步验证的观察或判断 |

- **痕迹库（SQLite）**：保存意图、执行记录、断言版本、事实、线索、失败/死胡同记录、证据元数据、消息与项目文档修订。采用 WAL 与 `FULL` 同步，串行提交保证事务一致性。代码与接口里现名 ledger、账本，改名见第 8 节。
- **焦点（冷热投影）**：按意图作用域对痕迹库做索引视图，不删除或截断底层记录：
  - `hot`：必要前提、置顶项、直接参考，以及与当前目标/实体相关的关键死胡同/失败记录。
  - `warm`：关联来源链与同实体引用。
  - `cold`：其余历史记录，按需按 ID 读取。
- **工作区**：每个意图拥有独立 case 目录，原始输出、抓包/日志与证据文件落盘于此；超长工具输出截断为摘要 + 文件路径，防止原始噪音撑爆上下文。

## 4. 子会话隔离形态（`sync` / `fork` / `async`）

在 Harness 会话内处理局部探索与防上下文污染时，按需使用三种子会话形态（结果均提炼为事实、线索或证据回写痕迹库与工作区）：

| 形态 | 上下文与执行方式 | 适用场景 |
| --- | --- | --- |
| `sync` | 新上下文，前台等待返回 | 高噪声、强封闭的局部探测或单点验证，需拿到结果再继续主线 |
| `fork` | 从父对话最后一个完整工具批次边界继承历史，后台返回 | 已有立足点上的分支试探（如顺手测提权/横向支线），隔离试错噪声 |
| `async` | 新上下文，后台返回 | 可并行的外围侦察、慢速枚举或后台观察，不阻塞当前主线 |

## 5. 消息、通知与人工介入

执行者、Router 和控制面在同一个 IOA 空间里协作。harness 自带四种同伴编排的协议契约，每种一份 `ioa://skills/<协议>/SKILL.md`，是线协议的权威定义。B 架构直接采用，不另写一套：

| 协议 | 契约 | 在 B 里承担 |
| --- | --- | --- |
| `swarm` | 目标广播到空间，节点读空间、自述、认领范围（先到先得，一条消息，不谈判），边做边分享，每个阶段前先读空间；同伴沉默就接管它的范围。收敛看四条：所有范围有完成报告、没有未认领的目标、没有未决阻塞或待人工、上一轮没有新发现 | 蜂群的协作主线 |
| `team` | 同一空间内的具名分组广播，按角色或服务发现同伴；它是空间上的筛选标签，不是另一个空间 | 大项目按目标或小队分组 |
| `handoff` | 一对一的委派，发了就继续干活，不等回执。正文写给刚走进来的同事：交证据不交结论，说去哪看、试过什么、什么工具可能有用 | 跨会话的委派。子会话的开始、结束和 Router 的每次投递也由 harness 自动记成 handoff 记录，带稳定 ID、来源与目标 |
| `checkpoint` | 人工复核：提交标题、正文和选项，阻塞到评审者回复；回复带选项和文字。契约规定 Reject 触发机制级回滚 | 破坏性或不可逆动作前、需要人工判断时的介入点，由操作员在控制台评审 |

几处对应关系：

- **swarm 里的 commander** 只做四件事：发目标、监控、转人工、判断收敛，不给节点派活。B 里这四件事分给操作员和控制面：目标是操作员启动项目与规划简报，监控是控制台，转人工是 checkpoint，收敛是判定简报。
- **空间里的认领是协作信号，痕迹库里的意图是记录。** 认领范围之后仍按登记要求写入意图（来源、验收标准、约束）。
- **分享给同伴的是自然语言，进痕迹库的是带证据的声明。** 两件事由执行者同时做：同伴读空间，人和报告读痕迹库。
- **handoff 记录是现成的来源链。** 痕迹图谱里意图之间的关系可以直接取用，不必由控制面另记。

- **消息与通知**：操作员指令、规划与判定简报经由控制面提交给 Router，由路由模型决定投递目标；同伴沟通走空间里的协议，不经过控制面。控制面可对高频痕迹变化做短窗口合并后再送进空间，减少对活跃会话的打断。共享动态与痕迹查询接口供控制台与执行者按需回看。
- **人工介入**：操作员可通过暂停/停止动作行使硬约束；执行者遇到登录、扫码、验证码、破坏性或不可逆动作，或越权边界确认时，用 checkpoint 提交人工请求并进入等待状态，不占执行额度；请求本身不构成授权。

## 6. 宿主、恢复与工具审批

- **宿主与会话**：Hub 连接 scan 节点，控制面负责项目、痕迹库、会话恢复与用量观测；Harness 负责会话、工具与扩展组合（`WorkDir`、`ToolEnv`、`RunGoal`、`tmux`、`inbox_wait` 等）。
- **运行与恢复**：启动时执行对账与异常运行收敛；进程重启导致的暂停在核验后按配置恢复；操作员显式暂停或目标达成待命保持暂停。看门狗记录巡检与静默取消信息。
- **工具审批（`guardrail`）**：由 Harness 在工具执行前按策略执行，支持 `none`、`jev`、`llm`、`hybrid` 及 `auto` / `safe` / `shadow` 模式，审批与裁决独立于意图派发与痕迹事实。

Harness 是 kit：`pkg/harness.New` 先装 `BaseExtensions`，再按调用方给的顺序装扩展。B 用的 harness 在 fork 的 `saker/swarm` 分支上：它以 `saker/fixes` 在 `1836a0c1` 的快照为起点，这份快照等于 upstream/master 加 Saker 与 harness 的对接补丁（工作目录、工具环境、评估目标、子会话归档、`/resume` 等），不涉及应用架构；此后独立演进，上游同步直接来自 `upstream/master`，需要的共享补丁按提交挑进来，不合并 `saker/fixes`。IOA 的接入也在这个分支上：scan 节点以 `cyber-scan inbox` 加入空间，`tools/ioa/register.go` 已注册 checkpoint、handoff、swarm，team 待注册。

## 7. 复核、报告与演进边界

- **复核与报告**：复核作为独立能力按需触发，不阻断主链路；报告基于痕迹库快照、项目文档与校验通过的原始证据生成，结论绑定事实 ID 与断言版本。
- **演进收敛**：统一采用痕迹协作架构，移除中心指挥官循环、结构化提议审批流与旧模式开关；优先打通 Router 接入、85% 阈值交接快照、死胡同焦点投影与工作区落痕约定。

## 8. 实施计划

本分支只有痕迹协作这一种架构，从现有状态开始。另一条分支 `feat/a` 上已提交的修复可以按提交挑进来，不整条合并。按下面的顺序推进，每一步单独成批提交：gate 通过，行为改动配复现用例，`node scripts/check-docs.mjs` 通过。

### 8.1 开工前先定的事

影响第 3 步的两件事：

- **已定：收口包括交代下一步。** 执行者收口时要么登记下一步意图并续做或交接，要么写明没有下一步的原因。AGENTS.md 第 1 节已按此改。
- **待确认：空闲执行者从哪来。** Router 起的执行记录在一次执行结束后会话就关了，不存在等着干活的空闲会话。建议不设空闲池，执行者只来自三处：
  1. 登记者自己：登记下一步后，上下文还宽裕、立足点没变，就在同一会话续做。
  2. 交接消息：需要换会话时发一条 handoff，Router 有空位时为它起新的执行记录。
  3. 规划简报：项目空闲且仍有未认领的意图时才起，是兜底。

  已结束的执行记录带着历史，一条消息就能唤醒它。同伴沉默时接管它的范围，也是给它发一条认领消息，按先到先得处理。

一件可以到第 4 步再定：checkpoint 的 Reject。契约写的是触发机制级回滚，harness 和 IOA 模块里都没有实现；在 Saker 里对应什么动作待定。

### 8.2 顺序与验收

1. **移除指挥官循环、提议流程和模式开关。** 本分支只有痕迹协作这一种架构，不设模式切换。
   - 后端：`internal/decider`（被 `cmd/saker/hub.go`、`internal/api/api.go`、`internal/api/commander.go`、`internal/fleet/fleet.go` 引用）。删之前先把其中按上下文占用触发交接的判断（`ContextStatus`、`HandoffPercent = 85`）移到执行者侧，第 5 步要用。再删指挥官轮次的提示词；结构化提议（`internal/api/proposal.go`、`internal/store/proposal.go`、`internal/store/proposal_repair.go`，以及 `saker-repair --proposals`）；`--no-decider`（`cmd/saker/main.go`）；`Makefile`、`scripts/race.ps1`、`scripts/race.sh` 里的 `internal/decider`。
   - 技能：`commander` 技能整份；`collaborate` 技能里的提议、上报指挥官、由指挥官发起续跑与交接的段落。
   - 开关：项目清单的 `swarm` 字段和 `SwarmEnabled()` 的各处分支，`/api/swarm/*` 改为常开；复核的 `reason=swarm` 生效门、`swarm_review_closed`，以及 `directive_no_commander`、`directive_no_standing` 两个拒绝码。
   - 前端：`ProjectSettingsCard.tsx`、`ChatComposer.tsx`、`GraphView.tsx`、`lib/types.ts` 里的开关分支；`CommanderView.tsx`、`Decisions.tsx`、`Memory.tsx` 三个页面及 `lib/session-state.ts`、`lib/view-memory.ts` 里的入口；痕迹图谱成为唯一的图谱页面。
   - 验收：`go build ./...` 与 gate 通过；全仓搜不到 `SwarmEnabled`、`internal/decider`、指挥官与提议的接口路径；前端 typecheck 与测试通过；嵌入产物重新构建。
2. **harness `saker/swarm`。** 四条 Router 前提：派发时传工作目录（`exts/inbox/active.go`）、透传工具环境（`agent/session/protocol.go`）、放开 `inbox` 的本地传输限制（`pkg/config/env.go`）、导出取消与列表接口并允许为新执行记录指定 ID（`exts/inbox`）。再注册 team（`tools/ioa/register.go`）。每个补丁按 `FORK.md` 的规则记录。
   - 验收：`go test ./exts/inbox/...` 通过；构建出的 `cyber-scan` 能以 `inbox` 入口连上 Hub。
3. **Router 接入。** scan 节点改为 `cyber-scan inbox` 加入 IOA 空间；`task_id` 与意图的映射；控制面作为生产者投递目标、规划与判定简报、操作员下发；令牌按简报分范围；暂停与停止时取消记录。
   - 随接入移除：`swarm_loop` 把认领落实成运行的自动派发，以及「认领者自己的意图还在跑时不派发」；`swarm_seed`、`swarm_assess` 两种特殊意图类型及对应的 403；控制面的同伴消息投递与事实变化通知（`Messages`、`inboxSection`）、通知排队、重投与回执，以及显式订阅；Saker 的续话与插话接口（`POST /api/intents/{id}/continue`、`steer`），续做改由发给记录的消息承担：在跑就送入当前会话，等待中由 `inbox_wait` 唤醒，已结束则恢复历史建新实例。
   - 验收：真实 harness 加假模型下，一条意图从登记、起执行记录、消息投递到判定简报跑通。`swarm_selfcycle_test.go`、`swarm_closer_test.go`、`swarm_messaging_test.go`、`collab_brief_test.go`、`internal/lifecycle/lifecycle_test.go` 随之改写或删除。
4. **接入 IOA 协议。** 同伴沟通改走 swarm、team、handoff；人工介入改走 checkpoint，由控制台呈现并回复；痕迹图谱取用 handoff 记录作为意图之间的来源链。
   - 验收：两个执行者在同一空间里完成一次认领和一次 handoff；一次 checkpoint 从提交、回复到恢复执行。
5. **长链路防污染。** 第 2、3、4、5 节里的五项机制：
   - 过程式落痕：定期提醒经在线投递进入会话（`deliverMessage`），关键节点落盘，工作区维护只追加的现场记录。
   - 85% 阈值交接快照：控制面按每回合的上下文用量判断（`internal/aopexec/executor.go` 的 `ContextTokens`），沿用第 1 步移到执行者侧的那套判断，达到阈值触发交接。
   - 负向记忆进焦点投影：`internal/retrieval/focus.go` 的 `focusReasons` 增加一种入选原因，与当前目标或实体相关的死胡同、失败记录进 hot。
   - 工具大输出截断落盘：先在 harness 的 `saker/swarm` 分支确认 bash 输出的上限与落盘行为，不足处在那里补。
   - 通知短窗口合并，执行者按需读取共享动态。
   - 验收：每项一条用例；一次长链路运行里交接快照被触发，并被下一次执行接上。
6. **改名与默认值。** 账本改为痕迹库，覆盖代码、接口文案与控制台；gate 与构建脚本的默认 harness 目录改为 B 的 harness（`cmd/saker-gate/main.go` 的 `harness-dir`、`scripts/build-harness.*`），现状默认的同父目录 `cyber-harness` 是 `saker/fixes` 的检出。顺带采用 `tmux` 与 `inbox_wait`。
7. **评测。** 同一场 TSecBench 跑一次，记录分数、用时、token 和首次出分的时间，对照第 2 节的推进判断。

### 8.3 可沿用

已实现并有定向用例，在临时项目、假模型或进程内参与者身份下验证：

| 机制 | 用例 |
| --- | --- |
| 登记校验：来源必须存在，验收与约束必填 | `internal/store/swarm_routing_test.go`、`internal/api/swarm_test.go` |
| 共享动态与痕迹库读接口 | `internal/api/swarm_mailbox_test.go`、`internal/api/swarm_feed_test.go`、`web/tests/swarm-ledger.test.ts`、`web/tests/swarm-graph.test.ts` |
| 复核按需 | `internal/api/swarm_review_test.go`、`cmd/saker/hub_swarm_test.go` |
| 无指挥官的联合协作 | `internal/api/swarm_joint_test.go` |
| 项目不启动指挥官 | `cmd/saker/hub_swarm_commander_test.go` |

### 8.4 环境与入口

- Saker 的工作目录是 `D:\code\saker`，分支 `spike/stigmergy-swarm`，对应 `origin` 上的同名分支。另一条分支 `feat/a` 保留着已叫停那条线的提交，需要时按提交挑入。
- harness 的工作树是 `D:\code\cyber-harness-swarm`，分支 `saker/swarm`，起点是 `saker/fixes` 的 `1836a0c1`，已推到 `origin`。`D:\code\cyber-harness` 是 `saker/fixes` 的检出，不要用它构建 B。IOA 协议的权威定义在 Go 模块 `github.com/chainreactors/ioa` 的 `skills/<协议>/SKILL.md`。
- 构建与检查：构建脚本传 `-HarnessDir ../cyber-harness-swarm`，gate 传 `-harness-dir ../cyber-harness-swarm`；Go 测试串行跑；前端 `pnpm --dir web typecheck` 与 `pnpm --dir web test`；文档 `node scripts/check-docs.mjs`。
- 推送：这台机器访问 GitHub 要走系统代理，git 没有配置，命令上加 `-c http.proxy=http://127.0.0.1:7892`。
- 真实运行环境在 WSL。`/root/code/saker` 还没有切到本分支，跑之前先切。
- 已知的坑：工作树是 CRLF 检出，`gofmt -l` 会列出所有文件；`check-docs` 只检查已入索引的 Markdown；不指定目录时 gate 会用 `saker/fixes` 的 harness。

## 9. 兼容与验证边界

当前痕迹库采用新版本，不提供原地迁移：旧版项目的痕迹库保留在原目录供归档，新版本使用新的数据目录或新建项目。旧项目包按同一版本规则检查，版本不符时拒绝导入。运行中的项目和原始证据由操作员安排备份。

本地测试覆盖痕迹库事务、前提、消息回执、交接与控制台渲染；痕迹协作各机制的定向用例见第 8 节。宿主间协议、跨机运行和实际工具行为需要相应环境验证。项目目录隔离状态与证据，部署的进程和网络边界由运行环境提供。
