# 核心流程状态图与有限状态验证

![项目、意图与迁移的主要状态](images/project-states.svg)

三行独立阅读。项目暂停是项目级决定，意图停放只描述一条意图。运行终态记录一次运行的结果，项目是否完成仍需单独核对依据。图中「结算」「对账」「校验」表示处理步骤，未给账本增加状态字段。

## 项目文档与历史

![保存、核对冲突和读取历史](images/document-states.svg)

项目文档页只展示一份任务文档和一份内置约束。历史接口返回对应文档的修订；卡片读取最新修订号，保存必须带上同一版本。刷新发现新版时，旧草稿仍可复制或取消，不能直接提交覆盖。任务文档保存时同步开放目标的说明并撤回旧的达成收据；目标状态只展示，不再从独立目标文档编辑。

| 审查路径 | 应看到的结果 | 实现验证 |
| --- | --- | --- |
| 首次保存只传修订号，或在正文对象后追加第二个 JSON 值 | 返回 400，修订号仍为 0 | [接口用例](../internal/api/documents_test.go) |
| 保存任务文档 | 任务正文、历史版本和当前开放目标说明同步，旧收据撤回 | [存储用例](../internal/store/task_document_test.go) |
| 卡片读到修订 1，历史返回修订 3 | 隐藏较新正文，提示刷新 | [组件用例](../web/tests/documents-refresh.test.ts) |
| 旧项目加载后再次保存 | 仅合并一次，历史旧记录保留，任务修订继续递增 | [存储用例](../internal/store/task_document_test.go) |
| 同一节点的同一分钟分别以 UTC 和 UTC+8 写入 | 合并用量，其他节点独立计数 | [集群用例](../internal/fleet/fleet_test.go) |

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
go test -timeout 120s ./internal/api ./internal/store -run 'Document|GoalManifest'
go test -timeout 120s ./internal/web ./internal/fleet
pnpm --dir web exec node --test --test-force-exit "tests/documents*.test.ts" tests/dashboard.test.ts tests/fleet-clock.test.ts tests/requests.test.ts tests/nodes.test.ts tests/project-status.test.ts tests/traffic.test.ts tests/vulns-label.test.ts
go test -timeout 150s ./internal/store ./internal/lifecycle ./internal/bundle ./internal/evidence
go test -timeout 150s ./internal/api -run 'TestCreationReceiptSameClockTick|TestStructuredDeclarationCommitsPlaybook'
go test -race -timeout 90s ./internal/lifecycle -run TestFinishConcurrentReceiptsAgree -count=10
node scripts/acceptance/projects-ui.cjs
```

[模型与检查器](../verification/check_states.py)把每项契约写成有限迁移系统，包含初态、事件、后继关系、安全条件和检查点。广度优先枚举到不再产生新状态，逐边检查安全条件。沿反向边从检查点求不动点，验证每个可达状态都存在回到某个检查点的路径（AG EF）。这允许外界一直不回复或反复写入失败，不能推出每次都必然恢复。检查点可表示安全拒绝、保留暂停或已显示缺口。

[反例测试](../verification/test_states.py)给每个模型注入一处错误，另查无出口循环、未触达的事件和最短反例。例子是 `upload → publish → denied`。如果存储失败后直接跳转，页面会失去唯一一份回执。实现侧用[浏览器测试](../scripts/acceptance/projects-ui.cjs)模拟配额耗尽。

## 6. 覆盖表

按可观察契约划分子系统。表内路径是实现对照入口。模型独立于实现，只有另行运行相应用例才能检验代码。

| 子系统与模型 | 有限边界与检查重点 | 对照位置 |
| --- | --- | --- |
| 项目管理 `project`、`pause` | 一个在途写入，两个暂停原因。删除后旧写入不能复活项目，重启不解除手动暂停 | [更新与删除](../cmd/saker/project_update_delete_test.go)、[启动对账](../cmd/saker/hub_boot_pause_test.go) |
| 设置 `settings` | 两字段、两组值。失败和重启后不得只保存其中一项 | [设置](../cmd/saker/hub_settings_test.go) |
| 项目文档 `document-put`、`editor`、`current-goal` | 首次写入、两条目标和两版正文。分别跟踪账本、卡片、草稿基准和已展示历史 | [文档接口](../internal/api/documents.go)、[编辑器](../web/src/views/Documents.tsx) |
| 宿主与节点 `host-view`、`node-view` | 宿主缺失、在线与就绪组合。节点没有检查时间时，负载不能推出在线 | [宿主展示](../web/src/lib/nodes.ts)、[节点展示](../web/src/views/Fleet.tsx) |
| 集群 `fleet` | 两个节点、两分钟、两种时区、两次采样。逐桶核对原始计数 | [分钟统计](../internal/fleet/fleet.go) |
| 暂停显示 `pause-view` | 操作回执与旧字段冲突时采用前者，缺失时读取旧字段 | [项目概览](../web/src/lib/project-status.ts) |
| 评估记录 `eval-record`、复核记录 `review-record` | 三次评估区分未判与失败。两版事实、两次复核，追加记录不改事实版本 | [评估用例](../internal/evalstop/evalstop_test.go)、[复核用例](../internal/verifier/verifier_test.go) |
| 流量展示 `traffic-view`、漏洞库标签 `library-labels` | 两条记录。迟到的详情不会显示在另一条记录下，截断与预览保留标识。批量写入失败保留原标签 | [展示用例](../web/tests/traffic.test.ts)、[标签用例](../internal/vulnlib/label_test.go) |
| 知识条目 `document` | 一个草稿、三版。旧修订不能删除新版知识条目 | [知识管理](../cmd/saker/kb_management_test.go) |
| 运行 `settlement` | 两个运行 ID、四类结果。迟到、重复、重开、分步写入失败 | [结算](../internal/store/collab.go) |
| 等待 `wait`、`action-receipt` | 一次等待。先回执或先结束都只能收取一次，断线保留未知 | [回执](../internal/store/cancel_settlement_test.go) |
| 交接 `handoff`、`handoff-input` | 两任持有者、三版输入。停止决定优先，已冻结版本不漂移 | [恢复](../internal/lifecycle/lifecycle.go) |
| 资源 `resource`、审批 `approval` | 两个持有者或两个请求。过时释放和越请求消费无效 | [资源](../internal/resource)、[审批](01-architecture.md#10-工具审批) |
| 通信 `messages`、看板 `board` | 一条消息、三次采样。送达不推出已读，读取失败不填零 | [通信](../internal/ioa)、[大屏](../web/wall/README.md) |
| 统计 `metric`、原件 `artifact` | 两次尝试、一个原件。无样本保留未知，缺身份不得引用，保留原字节 | [统计](../internal/metrics/vertical_test.go)、[原件](../internal/artifact/artifact_test.go) |
| 连接 `connection`、传输 `stream` | 一次响应与一个在途写入。空回复不宣称可用，超时不记为写完，关闭后迟到事件无效 | [设置检查](../internal/settings/connectivity_test.go)、[传输](../internal/ws/ws_test.go) |
| 账本 `fact-history`、`coverage` | 三个版本、两个引用。区分历史与当前、部分与完整 | [账本](../internal/ledger)、[证据](../internal/evidence) |
| 写入回执 `creation` | 同一条目、两个时钟刻度。同时刻重复写入只新建一次 | [冻结时钟测试](../internal/api/declaration_test.go) |
| 验收 `goal`、报告 `report` | 三版依据、两版引用。更正不改旧回执，核对撤回、版本和副本 | [报告验证](../internal/report/report_test.go) |
| 备份 `ledger-backup`、`export` | 三版快照与一次下载。计数来自包内快照，下载请求不能证明恢复 | [项目包](../internal/bundle/project.go) |
| 导入与界面 `archive-ui` | 一条缺失声明，重复项、版本、摘要、计数四类错误组合，两种存储结果 | [清单回归](../internal/bundle/project_receipt_test.go)、[回执](../web/src/lib/project-transfer.ts) |

**怎样读结果**　状态数和转换数按模型分别加总，含重复请求形成的自环。数字反映抽象模型大小，不能换算成代码覆盖率。检查器给出的第一条反例是模型内的最短路径。把这条路径变成实际接口调用，复现并比较写入前后的持久化结果，才能确认实现缺陷。

**适用范围**　各模型分别枚举，快照与交接输入复用同一条冻结规则。没有穷举整个程序的并发组合、磁盘掉电、长时间运行、所有浏览器或外部宿主。当前视图的撤回遮罩只抽象为一种读法，各读面的字段范围见[读取契约](08-read-contract.md)。模型不覆盖真实模型判断、跨模型收益、外部工具行为或真实目标。宿主、节点、暂停、评估、流量与复核模型只检查表内的展示或记录语义。宿主协议、调度决策、停止策略、采集与复核执行仍未建模。打包、构建等无持续业务状态的环节另用构建和测试检查。
