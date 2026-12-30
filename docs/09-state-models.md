# 核心流程状态图与有限状态验证

![项目、意图与迁移的主要状态](images/project-states.svg)

![调度、会话、收件箱与幂等发送的核心状态](images/runtime-states.svg)

三行独立阅读。项目暂停是项目级决定，意图停放只描述一条意图。运行终态记录一次运行的结果，项目是否完成仍需单独核对依据。图中「结算」「对账」「校验」表示处理步骤，未给账本增加状态字段。

## 项目文档与历史

![保存、核对冲突和读取历史](images/document-states.svg)

项目文档页只展示一份任务文档和一份内置约束。历史接口返回对应文档的修订；卡片读取最新修订号，保存必须带上同一版本。刷新发现新版时，旧草稿仍可复制或取消，不能直接提交覆盖。当前开放目标始终取最新创建的一条：保存任务文档会同步它的说明；全部达成后再编辑会新建开放目标、保留旧收据并维持项目暂停状态。没有开放目标时保留历史验收文本。目标状态只展示，不再从独立目标文档编辑；覆盖范围与验收清单经 `PUT /api/goals/{id}/coverage` 按目标修订号写入，清单变化独立递增自己的 `revision` 并撤回当前达成收据。

| 审查路径 | 应看到的结果 | 实现验证 |
| --- | --- | --- |
| 首次保存只传修订号，或在正文对象后追加第二个 JSON 值 | 返回 400，修订号仍为 0 | [接口用例](../internal/api/documents_test.go) |
| 保存任务文档 | 任务正文、历史版本和当前开放目标说明同步；全部达成后新建目标并保留旧收据 | [存储用例](../internal/store/task_document_test.go)、[接口用例](../internal/api/documents_test.go) |
| 两个开放目标，关闭最新一个 | 当前目标回到剩余最新开放目标，任务文档跟到该目标；继续旧开放目标返回 409 与当前 id | [当前目标用例](../internal/api/goal_current_resume_test.go)、[看板用例](../internal/board/goals_current_test.go) |
| 空白目标 id 盖章/关闭/重开/写覆盖范围 | 返回 400，不落到任何目标，收据零变化 | [空 id 用例](../internal/api/goal_current_resume_test.go) |
| 写入/清除/替换覆盖清单 | 按目标 revision 校验；清单内容变化发新 revision 并撤收据，同内容不撤；旧收据仍可读 | [覆盖用例](../internal/api/goal_coverage_test.go) |
| 卡片读到修订 1，历史返回修订 3 | 隐藏较新正文，提示刷新 | [组件用例](../web/tests/documents-refresh.test.ts) |
| 打开项目并读取文档 | 原文与目标保持不变，不新增修订 | [重开用例](../internal/project/scope_updated_test.go) |
| 同一节点的同一分钟分别以 UTC 和 UTC+8 写入 | 合并用量，其他节点独立计数 | [集群用例](../internal/fleet/fleet_test.go) |

## 暂停与完成空闲

暂停决定能否继续，空闲描述当前工作与收件箱。两者独立，已暂停且完成空闲的项目在界面显示「已收口」。未暂停且完成空闲时显示「已完成 · 空闲」。

```mermaid
stateDiagram-v2
    state "尚未满足完成条件" as Active
    state "已满足完成条件，未读或未知" as Pending
    state "完成空闲" as Idle
    [*] --> Active
    Active --> Pending : 完成条件成立，未确认收件箱为空
    Active --> Idle : 完成条件成立且确认无未读
    Pending --> Idle : 确认无未读
    Idle --> Pending : 到信或读取失败
    Idle --> Active : 完成条件失效
    Pending --> Active : 完成条件失效
```

看板读取和心跳不会改写暂停或生成新目标。[完成判定](../internal/api/project_actions.go)返回 `completion_ready` 与 `completion_idle`。前端不通过目标计数猜测，回执缺失时不提供切换操作。

图谱的节点导航保持焦点和选中节一致。打开详情时尽量保留缩放并让出侧栏，时间轴之外的活动节点不触发持续重绘。见[相机用例](../web/tests/graph-camera.test.ts)、[时间轴用例](../web/tests/graph-timeline.test.ts)和[浏览器验收](../scripts/acceptance/console-gallery.cjs)。

## 1. 保存与重启

```mermaid
stateDiagram-v2
    state "当前设置" as Clean
    state "编辑中" as Draft
    state "提交两项" as Saving
    state "结果未知" as Unknown
    [*] --> Clean
    Clean --> Draft : 编辑
    Draft --> Saving : 保存
    Saving --> Clean : 一次写入成功
    Saving --> Draft : 校验或写入失败，保留旧值
    Saving --> Unknown : 响应丢失
    Unknown --> Clean : 重读确认
    Unknown --> Draft : 重读后重新核对草稿
```

```mermaid
stateDiagram-v2
    state "运行中" as Active
    state "暂停对账" as Checking
    state "保持暂停" as Paused
    Active --> Paused : 操作员暂停
    Active --> Checking : 重启中断
    Paused --> Checking : 重启并保留原暂停原因
    Checking --> Active : 仅重启暂停且对账成功
    Checking --> Paused : 已有暂停决定或对账失败
    Paused --> Active : 显式继续且对账成功
```

## 2. 意图与运行回执

```mermaid
stateDiagram-v2
    state "待派发" as Pending
    state "运行中" as Running
    state "已记运行终态，待结算" as Receipt
    state "等待中" as Waiting
    state "停放" as Parked
    state "已完成" as Done
    [*] --> Pending
    Pending --> Running : 新运行 ID
    Running --> Receipt : 首次写入成功
    Receipt --> Receipt : 意图写入失败，保留运行结果
    Receipt --> Pending : 失败或等待已满足
    Receipt --> Waiting : 已登记等待且条件未满足
    Waiting --> Pending : 对应回执满足条件
    Receipt --> Parked : 明确停放
    Parked --> Pending : 显式重开
    Receipt --> Done : 正常完成且没有等待
    Done --> Done : 重复回执不改记录
    Parked --> Parked : 迟到的完成回执不改记录
```

「待派发」不意味着自动开始。图略去具体取消原因，详见[运行与恢复](01-architecture.md#4-运行与恢复)。对照[存储层重放测试](../internal/store/settlement_model_test.go)和[写入中断测试](../internal/lifecycle/settlement_failure_test.go)。

## 3. 事实与验收依据

```mermaid
flowchart LR
    A[事实 v1] -->|引用版本| B[验收时的依据]
    A -->|更正| C[当前断言 v2]
    A -->|显式历史读取| D[当时的断言与原件]
    B --> E{与当前依据相同吗}
    C --> E
    E -->|相同| F[核对适用条件]
    E -->|不同| G[保留原回执并提示差异]
    G --> D
```

这张图跟踪的是版本引用。更正、撤回或复核产生的记录供读者判断，平台不沿依赖自动裁定真伪。验收回执与当前断言分开查阅，见[验收依据测试](../internal/store/goal_receipt_test.go)。

事实的显式推导前提存于 `Fact.Premises`（`fact_id` + `claim_version`）与 `PremisesRecorded`：省略保留、`[]` 清空并记为已记录空、旧断言未记录保持未知；排序去重后与是否记录一起进入 `claim_hash`，改换产生新版本，旧断言不改指纹、不补字段，旧核验仍绑定旧版。对照按显式前提版本区分直接与间接路径，未记录不推断；图谱 `fact → fact` 的 `premise` 边只由显式前提生成。

## 4. 导入与回执

```mermaid
stateDiagram-v2
    state "项目列表" as List
    state "临时校验" as Staged
    state "已导入，项目暂停" as Imported
    state "列表页回执" as Inline
    state "项目页回执" as Detail
    state "人工核对" as Review
    List --> Staged : 选择项目包
    Staged --> List : 拒绝，不创建项目
    Staged --> Imported : 校验通过并发布
    Imported --> Inline : 浏览器存储失败
    Imported --> Detail : 回执保存后跳转
    Inline --> Review : 离开前记录清单
    Detail --> Review : 展开缺失清单
```

缺失记录可以合法存在，虚报、漏报或重复记录会被拒绝。导入后先按[项目保存与恢复](07-project-recovery.md)核对。浏览器回执丢失不代表服务端回滚。

## 5. 如何复验

在仓库根目录使用 Python 3.10+。前两行只用标准库。Go 测试使用临时目录。浏览器验收用本地假接口，读取仓库内嵌的控制台产物。需要 Node.js 24+ 与 Chrome，可通过环境变量 `SAKER_CHROME` 指定浏览器路径。

```sh
python -B verification/check_states.py
python -B -m unittest discover -s verification
go test -timeout 110s ./internal/api ./internal/store ./internal/decider ./internal/project ./cmd/saker -run 'Document|Goal|Completion|Idle|Pause|Session|Heartbeat|Reattach' -count=1
go test -race -timeout 105s ./internal/api ./internal/decider ./internal/project ./cmd/saker -run 'BoardReadPreserves|CompletedIdle|BootCompleted|HeartbeatWorthwhileAfter|ReopeningNever|ConcurrentSettingsUpdate|SessionForLive|UpdateProjectRejects|PostMessageResolves|ResumeAfterRestartWakes|WaitingDirectionsBlock' -count=1
pnpm --dir web exec tsc --noEmit -p tsconfig.json
pnpm --dir web exec node --test --test-force-exit "tests/*graph*.test.ts" "tests/project-*.test.ts"
pnpm --dir web build
node scripts/acceptance/console-gallery.cjs --out .scratch/review --pages graph,graph-relations,graph-brief --viewport 1440x900 --theme dark
node scripts/acceptance/attention-ui.cjs
SAKER_HARNESS_DIR=../cyber-harness go test -timeout 120s ./cmd/saker -run '^TestReadContract' -count=1
node scripts/acceptance/projects-ui.cjs
```

[模型与检查器](../verification/check_states.py)把每项契约写成有限迁移系统，包含初态、事件、后继关系、安全条件和检查点。广度优先枚举到不再产生新状态，逐边检查安全条件。沿反向边从检查点求不动点，验证每个可达状态都存在回到某个检查点的路径（AG EF）。这允许外界一直不回复或反复写入失败，不能推出每次都必然恢复。检查点可表示安全拒绝、保留暂停或已显示缺口。

[反例测试](../verification/test_states.py)给每个模型注入一处错误，另查无出口循环、未触达的事件和最短反例。例子是 `upload → publish → denied`。如果存储失败后直接跳转，页面会失去唯一一份回执。实现侧用[浏览器测试](../scripts/acceptance/projects-ui.cjs)模拟配额耗尽。

## 6. 覆盖表

按可观察契约划分子系统。表内路径是实现对照入口。模型独立于实现，只有另行运行相应用例才能检验代码。

| 子系统与模型 | 有限边界与检查重点 | 对照位置 |
| --- | --- | --- |
| 项目管理 `project`、`pause` | 一个在途写入；模型抽象手动暂停与重启对账两类，实际多类暂停原因另由实现用例覆盖。删除后旧写入不能复活项目，重启不解除手动暂停 | [更新与删除](../cmd/saker/project_update_delete_test.go)、[启动对账](../cmd/saker/hub_boot_pause_test.go) |
| 设置 `settings` | 两字段、两组值。失败和重启后不得只保存其中一项 | [设置](../cmd/saker/hub_settings_test.go) |
| 项目文档 `document-put`、`editor`、`current-goal` | 首次写入、两条目标和两版正文；当前开放目标为最新一条，关闭/撤销后回落，旧开放目标不能继续。分别跟踪账本、卡片、草稿基准和已展示历史 | [文档接口](../internal/api/documents.go)、[当前目标用例](../internal/api/goal_current_resume_test.go)、[编辑器](../web/src/views/Documents.tsx) |
| 调度、容量与续跑 `scheduler`、`wake`、`continue` | 一个项目槽、两个自动续跑代次、旧 timer 不作用于新 run；让出/看门狗/超时后释放容量必须唤醒；拒绝继续不得抹掉 Done 收据 | [调度回归](../internal/api/scheduling_regression_test.go)、[唤醒缺口](../internal/api/scheduler_wake_gap_test.go)、[Done 收据](../internal/api/continue_done_receipt_test.go) |
| 宿主与节点 `host-view`、`node-view` | 宿主缺失、在线与就绪组合。节点没有检查时间时，负载不能推出在线 | [宿主展示](../web/src/lib/nodes.ts)、[节点展示](../web/src/views/Fleet.tsx) |
| 集群 `fleet` | 两个节点、两分钟、两种时区、两次采样。逐桶核对原始计数 | [分钟统计](../internal/fleet/fleet.go) |
| 暂停显示 `pause-view` | 显示与点击读取同一份 `project_actions` 回执。缺回执或动作禁用时不能发出请求 | [项目状态](../web/src/lib/project-status.ts)、[交互验收](../scripts/acceptance/attention-ui.cjs) |
| 完成空闲 `completion-idle` | 读取与心跳保持状态，编辑和到信均不解除暂停。收件箱读取失败时不能宣称空闲 | [看板](../internal/api/completion_idle_test.go)、[前端](../web/tests/project-closeout.test.ts) |
| 评估记录 `eval-record`、复核记录 `review-record` | 三次评估区分未判与失败。两版事实、两次复核，追加记录不改事实版本 | [评估用例](../internal/evalstop/evalstop_test.go)、[复核用例](../internal/verifier/verifier_test.go) |
| 流量展示 `traffic-view`、漏洞库标签 `library-labels` | 两条记录。迟到的详情不会显示在另一条记录下，截断与预览保留标识。批量写入失败保留原标签 | [展示用例](../web/tests/traffic.test.ts)、[标签用例](../internal/vulnlib/label_test.go) |
| 知识条目 `document` | 一个草稿、三版。旧修订不能删除新版知识条目 | [知识管理](../cmd/saker/kb_management_test.go) |
| 运行 `settlement` | 两个运行 ID、四类结算路径。迟到、重复、重开、分步写入失败；等待让出、看门狗与超时由 `wake`/调度用例补充 | [结算](../internal/store/collab.go)、[唤醒缺口](../internal/api/scheduler_wake_gap_test.go) |
| 等待 `wait`、`action-receipt` | 一次等待。先回执或先结束都只能收取一次，断线保留未知 | [回执](../internal/store/cancel_settlement_test.go) |
| 交接 `handoff`、`handoff-input` | 两任持有者、三版输入。停止决定优先，已冻结版本不漂移 | [恢复](../internal/lifecycle/lifecycle.go) |
| 资源 `resource`、审批 `approval` | 两个持有者或两个请求。过时释放和越请求消费无效 | [资源](../internal/resource)、[审批](01-architecture.md#10-工具审批) |
| 通信与幂等 `messages`、`board`、`inbox-ack`、`idempotency`、`session-owner` | 一条消息、三次采样；送达不推出已读，读取失败不填零；只有宿主 ack 推进游标；同 key 重放/冲突与旧 session 隔离 | [通信](../internal/ioa)、[收件箱](../internal/api/comms_fix_test.go)、[会话绑定](../internal/aopexec/session_binding_test.go)、[大屏](../web/wall/README.md) |
| 提示词与工具契约 `contract` | full/layered 共用 schema 与工具集；描述改动使快照过期；handoff 中任务文档/约束各一次；空 ids 数组不降级列表 | [提示词契约](../internal/api/prompt_contract_test.go)、[handoff 去重](../internal/api/handoff_prompt_dedup_test.go)、[跨仓读契约](../cmd/saker/read_contract_parity_test.go) |
| 前端读态 `read-state`、`detail-view` | 加载/成功空集/失败三态；换版本先清旧详情再取，失败显示错误与重试；筛选空不等同项目空；截断按 grapheme | [总览读态](../web/tests/overview-read-states.test.ts)、[详情刷新](../web/tests/graph-node-detail-refresh.test.ts)、[图谱空态](../web/tests/graph-empty-state.test.ts)、[截断](../web/tests/grapheme-truncation.test.ts) |
| 统计 `metric`、原件 `artifact` | 两次尝试、一个原件。无样本保留未知，缺身份不得引用，保留原字节 | [统计](../internal/metrics/vertical_test.go)、[原件](../internal/artifact/artifact_test.go) |
| 连接 `connection`、传输 `stream` | 一次响应与一个在途写入。空回复不宣称可用，超时不记为写完，关闭后迟到事件无效 | [设置检查](../internal/settings/connectivity_test.go)、[传输](../internal/ws/ws_test.go) |
| 账本 `fact-history`、`coverage` | 三个版本、两个引用。区分历史与当前、部分与完整；`since` 未来水位空窗、非法值拒绝；回执去重/截断可核对；入库截断显式告警 | [账本](../internal/ledger)、[证据](../internal/evidence)、[变更游标](../internal/api/changes_test.go)、[回执](../internal/api/coverage_receipt_test.go) |
| 写入回执 `creation` | 同一条目、两个时钟刻度。同时刻重复写入只新建一次 | [冻结时钟测试](../internal/api/declaration_test.go) |
| 验收 `goal`、报告 `report` | 三版依据、两版引用。更正不改旧回执，核对撤回、版本、副本与交付摘要；缺少必需摘要时标记不完整 | [报告验证](../internal/report/report_test.go)、[覆盖清单](../internal/api/goal_coverage_test.go) |
| 备份 `ledger-backup`、`export` | 三版快照与一次下载。计数来自包内快照，下载请求不能证明恢复 | [项目包](../internal/bundle/project.go) |
| 导入与界面 `archive-ui` | 一条缺失声明，重复项、版本、摘要、计数四类错误组合，两种存储结果 | [清单回归](../internal/bundle/project_receipt_test.go)、[回执](../web/src/lib/project-transfer.ts) |

**怎样读结果**　状态数和转换数按模型分别加总，含重复请求形成的自环。数字反映抽象模型大小，不能换算成代码覆盖率。检查器给出的第一条反例是模型内的最短路径。把这条路径变成实际接口调用，复现并比较写入前后的持久化结果，才能确认实现缺陷。

**适用范围**　各模型分别枚举，快照与交接输入复用同一条冻结规则。没有穷举整个程序的并发组合、磁盘掉电、长时间运行、所有浏览器或外部宿主。当前视图的撤回遮罩只抽象为一种读法，各读面的字段范围见[读取契约](08-read-contract.md)。模型不覆盖真实模型判断、跨模型收益、外部工具行为或真实目标。宿主、节点、暂停、评估、流量与复核模型只检查表内的展示或记录语义；调度/容量、停止后的唤醒、会话绑定、消息幂等、提示词契约与前端读态由第 7 节覆盖。真实 IOA 网络传输与服务端幂等、宿主进程启动细节、真实浏览器渲染与采集/复核执行仍未建模。打包、构建等无持续业务状态的环节另用构建和测试检查。

## 7. 调度、会话、通知与契约状态

以下模型覆盖七条排查链路里状态性最强的部分，并与前面的项目、文档状态图共同构成核心流程审查图。模型只描述抽象迁移与安全条件；每一条都对应实现侧的复现测试，不能替代真实宿主或浏览器验收。

### 7.1 调度、容量、停放与重开

```mermaid
stateDiagram-v2
    state "待派发" as Pending
    state "运行中（占一个项目槽）" as Running
    state "失败待自动续跑（timer=run 代次）" as Retry
    state "已停放" as Parked
    state "已完成（保留 Done 收据）" as Done
    state "继续请求" as Continue
    [*] --> Pending
    Pending --> Running : 容量允许；新 run 代次
    Running --> Retry : 传输失败；timer 记当前代次
    Retry --> Running : timer 仍匹配且有空槽
    Pending --> Running : 手动派发；旧 timer 失效
    Running --> Parked : 停放
    Pending --> Parked : 停放
    Parked --> Pending : 显式重开并唤醒
    Running --> Done : 正常完成
    Done --> Continue : 继续
    Continue --> Done : 容量不足或启动失败：原样保留收据
    Continue --> Running : 准入成功：清旧收据，起新 run
```

- `scheduler`：容量最多一个项目槽；停放后不能直接启动；旧 timer 的 run 代次不匹配新 run 时只能是自环。
- `wake`：运行结束释放槽位后，只要还有可派发待办，就必须排队唤醒；空闲槽位 + 待办 + 无唤醒/已消费唤醒之前的状态由 `consume`/`dispatch` 接续，不能停在无主空等。等待让出、看门狗和超时停止都走这条检查点。
- `continue`：继续一个已完成意图时，拒绝准入必须原样保留 Done 收据；只有新 run 准入成功才清旧收据。
- 对应复现：[调度回归](../internal/api/scheduling_regression_test.go)、[唤醒缺口](../internal/api/scheduler_wake_gap_test.go)、[Done 收据](../internal/api/continue_done_receipt_test.go)、[唤醒替换竞态](../internal/decider/wake_replace_test.go)、[节点续跑判定](../internal/api/node_resume_test.go)。

### 7.2 会话归属、收件箱 ack 与幂等发送

```mermaid
stateDiagram-v2
    state "旧 run marker" as Marker
    state "新 run：binding 为空" as Empty
    state "当前 session 已绑定" as Bound
    [*] --> Marker
    Marker --> Empty : 新 run 开始，尚未收到首条非空 session 事件
    Empty --> Empty : 拒绝旧 marker 的续跑/清理/投影/广告
    Empty --> Bound : 首条非空 session 事件与 binding 一致
    Marker --> Marker : 缺少绑定时拒绝采用标记
    Bound --> Empty : 下一次运行开始
```

```mermaid
stateDiagram-v2
    state "未读" as Unread
    state "已注入（仅本地 prompt）" as Injected
    state "宿主已确认" as Acked
    state "游标已提交" as Committed
    [*] --> Unread
    Unread --> Injected : 读取并写入本轮输入
    Injected --> Injected : 本地 prompt / 状态 / 错误 / 旧 session 事件：游标不动
    Injected --> Acked : 宿主非 prompt 事件（session/turn/tool/usage）
    Acked --> Committed : 游标写入成功
    Committed --> Committed : 后续运行不再注入
    Injected --> Unread : 运行失败或重启：保留未读
    Acked --> Unread : 游标提交失败：重读，宁重不丢
```

```mermaid
stateDiagram-v2
    state "未发送" as Unsent
    state "已发送（同 key）" as Sent
    state "目标已结束" as Ended
    state "冲突，无副作用" as Conflict
    [*] --> Unsent
    Unsent --> Sent : 首次发送并落本地投递记录
    Sent --> Sent : 同 key 同请求语义重放
    Sent --> Conflict : 同 key 改正文/interrupt/引用
    Sent --> Ended : 目标自然结束
    Ended --> Ended : 同 key 重放仍返回原消息
```

- `session-owner` 校验运行 ID 与会话 ID。绑定缺失、内容为空、标记缺失或会话不符时，标记不能证明当前归属。
- `inbox-ack`：本地 prompt 与错误事件不推进游标；只有宿主确认事件后提交，提交失败重新注入而不是丢消息。执行 `prompt` 事件、失败/重启与提交错误都在模型中。
- `idempotency`：同 key 同语义恒返回原消息且不重发、不重复写协作 journal；目标结束不阻塞重放；改正文或 observable 字段（含 `interrupt`、引用、reply）返回冲突；observer 滞后/并发/重启由每 Server 的本地 pending→delivered 记录和 event 级单飞兜底。
- 对应复现：[会话绑定](../internal/aopexec/session_binding_test.go)、[重启接续拒绝旧 marker](../internal/api/reattach_test.go)、[通讯与幂等](../internal/api/comms_fix_test.go)、[消息幂等](../internal/api/message_idempotency_test.go)。

### 7.3 提示词/技能契约与前端读态

```mermaid
stateDiagram-v2
    state "描述与快照一致" as Fresh
    state "描述已改，快照过期" as Stale
    state "已装配（served）" as Served
    [*] --> Fresh
    Fresh --> Stale : 修改工具描述/Skill
    Stale --> Fresh : 重新生成 full/layered 快照
    Fresh --> Served : full/layered 共用同一 schema；任务文档与约束各一次
    Served --> Fresh : 进入下一轮装配
```

```mermaid
stateDiagram-v2
    state "加载中" as Loading
    state "已加载（可空 / 有数据）" as Loaded
    state "读取失败（错误可见，可重试）" as Failed
    [*] --> Loading
    Loading --> Loaded : 成功；空集只在成功且确实为零时呈现
    Loading --> Failed : 请求失败
    Loaded --> Loading : 刷新
    Failed --> Loading : 重试
```

```mermaid
stateDiagram-v2
    state "当前版本详情" as Fresh
    state "新版本待取（旧详情已清）" as Advanced
    state "读取失败（错误可见，可重试）" as Failed
    [*] --> Fresh
    Fresh --> Advanced : fact/claim 版本或复核状态变化
    Advanced --> Fresh : 新版本成功
    Advanced --> Failed : 读取失败
    Failed --> Fresh : 重试成功
```

- `contract`：full 与 layered 共用同一 schema 与工具集合；只改描述时快照变为过期，必须重新生成；handoff 装配的任务文档与内置约束各只出现一次；当前任务/约束原文不重复。
- `read-state`：加载中、成功空集、读取失败三态分离；失败不能渲染成“空/未开始/无节点”，重试回到加载。
- `detail-view`：fact 详情键包含 `factID + claim_version + 复核状态`；换版本先清旧详情，失败时保留错误与重试入口，不能拿旧 V1 断言当当前 V2。
- 对应复现：[提示词/契约](../internal/api/prompt_contract_test.go)、[handoff 去重](../internal/api/handoff_prompt_dedup_test.go)、[短环境变量](../internal/agentcontext/check_test.go)、[跨仓读契约](../cmd/saker/read_contract_parity_test.go)、[总览读态](../web/tests/overview-read-states.test.ts)、[详情刷新](../web/tests/graph-node-detail-refresh.test.ts)、[图谱空态](../web/tests/graph-empty-state.test.ts)。

### 7.4 证据、报告与恢复的补充边界

- `report` 的 `intact` 现在同时覆盖交付文件摘要（`DeliveryDigest`）：报告生成后索引、发现、快照、检查或证据副本被改动，读取即标 `incomplete`；`report`/`coverage`/`fact-history` 仍验证副本、撤回和引用版本，缺少账本、范围或交付文件摘要的已生成报告标记为 `incomplete`。
- `since` 属于读游标，不新增独立状态机：模型外的接口测试锁住“未来水位返回空窗、非法值 400、绝不回落到 0 重放历史”；`coverage` 回执去重/截断、入库截断告警与报告副本校验也由实现测试覆盖。
- `session-owner`、`handoff`、`connection`、`stream` 与 `reattach` 测试共同覆盖重启恢复：旧 marker 不被新 run 接续、旧 run 终态不结算新 run、只改需重启配置会强制重载宿主、旧 marker 不写进当前代次的投影。
