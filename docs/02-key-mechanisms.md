# Saker 关键机制详解

本文说明支撑渗透过程可监督、可复现的机制：运行与记录、结论与证据、通信与观测、会话恢复和离线核对。一次渗透测试如何推进见 [README](../README.md#工作方式)，系统职责与名词见[架构文档](01-architecture.md)。

## 1. 账本与运行记录

账本采用 SQLite WAL 与 FULL 同步。同项目的写入串行提交，派生索引与账本记录在同一事务内更新。当前事实可通过全文索引检索，历史分页按游标固定的版本读取。

| 记录 | 约定 |
| --- | --- |
| 任务文档与内置约束 | 任务文档统一承载范围、目标资产、已知条件、目标与验收口径；有账本修订时读取修订原文，未保存时读取项目清单原文。 |
| 意图 | 状态为 `pending`、`running`、`waiting`、`done` 或 `parked`。启动时，认领与创建运行记录在同一事务提交。 |
| 正文与挂载 | 意图正文的更新带版本校验。启动记录保留采用的正文版本，并固定挂载事实的断言版本。普通引用和置顶提供阅读上下文。 |
| 运行结算 | [`SettleIntentForRun`](../internal/store/collab.go) 收敛终态。失败原因归运行与停止字段，停止来源与原因可追溯。 |
| 外部动作回执 | 用幂等键识别同一动作。完全相同的结论按成功处理；不同结论、已完成后的重置与非当前运行的写入返回冲突。结果未知时保留未知。 |

同一意图同一时刻只有一个认领。运行记录与意图状态分别保留，迟到终态只结算仍归属该运行的意图。派发时若挂载事实的来源仍在运行，会记录 `dispatch_gap`。

**同一事实有多个版本时点。** 回看一次运行时，以各记录实际冻结的版本为准；历史记录未保存版本或版本缺失时保留未知，不拿当前值补。`claim_version` 是断言版本，记录/行版本（`record_version`、`Change.version`）含标题编辑与撤回等行修订，两者不是同一个计数。

| 要核对的问题 | 读取位置 |
| --- | --- |
| 登记/最近一次挂载列表修改时依据哪一版 | [意图的 `from_fact_claims`](../internal/store/graphcheck.go)（只含 `from_fact_ids`，不含 context/pin；结构性修改会重拍） |
| 某次运行冻结的输入 | [运行的 `premise_claim_versions`](../internal/store/input.go) 保存挂载事实的断言版本，`premise_versions` 保存记录版本；`context_fact_versions` 只保存 context/pin 的记录版本，不保存断言版本，也不覆盖运行中后来通过工具读到的其他事实 |
| 交接时依据哪一版 | 交接快照的 `fact_claim_versions`（断言）与 `fact_versions`（记录），只收该意图未撤回事实；不含其他意图前提与 context/pin。来源 run 的冻结前提仍读 run 行；保存时点不等于旧 run 或接班 run 的输入冻结时点 |
| 现在是哪一版 | 事实的 `claim_version`（断言）；当前记录版本用 `GET /api/facts/{id}` 的 `record_version`/`version`。[看板](../internal/board/board.go)的 `premise_changed` 以登记/结构修改时的断言版本为基线，不代表“上次运行以后变了” |
| 其他回执引用 | 复核 `Review.ClaimVersion`、目标 `from_claim_versions`、打法 `from_fact_claims`/`from_fact_versions`、笔记 `fact_claim_versions`/`fact_versions`、停放 `parked_premise_claims`、结算 `done_fact_claims`；各自绑定写入时点，不能互代 |

旧版本按显式版本读取：`GET /api/facts/{id}?claim_version=N` 或 `?record_version=M`（互斥，只允许单 id；`saker_facts` 的 `ids` 模式对应同名参数）。当前记录/当前断言仍走当前遮罩（会话对当前撤回或更正行仍得 `withheld`）；`claim_version` 小于当前读取该断言在历史中的最后一行（含当时标题），`record_version` 小于当前读取该精确记录行（可读当前断言被撤回/更正前的正文）；未知或缺失版本 404，不回退当前。历史版本只供核对当时依据，不构成本轮当前前提；旧版核验记录仍只供操作员读取。

**时间基准。** [断言历史](../internal/retrieval/history.go)与对照视图分列首次创建、该版声明调用、该版入账、文档声明的生效时间和本次读取时刻。仅改标题不刷新断言时间。历史基线不提供原始入账时刻，缺少调用引用时声明时刻标为未知。

[`observed_at`](../internal/model/fact_time.go) 记录原件所示的观察时刻，需带时区。首版与首次入账时间 `created_at` 比较，更正版本与该版写入日志的时间 `claim_entered_at` 比较。只改标题保留原时间。观察时间晚于该版入账时，[事实提示](../internal/api/prompt.go)并列显示两个原值及差值。时间矛盾、缺少观察时间或更正版本缺少入账时间时，不参与观察排序。

`effective_at` 记录文档声明的生效时间，需带时区；它是断言字段（写入或更正生效时间会产生新的断言版本），与 `observed_at`、`created_at`、`claim_entered_at` 及声明调用时刻分列。缺失时显示「未提供」，任何读路径都不用观察或入账时间代填；只写生效时间而未写观察时间时，观察时间仍为未知，不参与观察排序。

带评估器的运行另有停手线：控制面观察 `eval_start`/`eval_end`/`eval_error`，按 harness 自报的累计轮次上限，以及连续没有新增验收证据的轮数决定是否结束续轮。`eval_rounds` 只是给评估器的节奏文本，不从自由文本猜硬上限。所有计入的事实必须带至少一条已登记原件；否定/覆盖观察还须满足枚举规则、带作用域与 `result:*`，且只引用一份支持该条件的原件。`hypothesis`、未声明形态、`pending_evidence` 保留的声明路径集合与无已登记原件的 `refs`（缺失文件/URL/artifact 引用）不计；普通 `note` 也不按 kind 计，但覆盖观察不限 kind，带作用域、`result:*`、一条支持该条件的已登记原件且显式 `observation` 的 `note` 否定/覆盖观察仍计覆盖。带 `EvalDetail` 的 `eval_end` 是已判定（proto3 省略 false 视作未通过）；`eval_start`/`eval_error` 和不带 `EvalDetail` 的旧/普通 `eval_end` 是未判定，不计失败也不计干轮，累计轮次上限在下一个 `eval_start` 仍适用。停止时 run 保存 `eval_stop`（cause、原因与累计计数，含未判定轮数），意图回到 pending 交回指挥官；`eval_error` 立即按评估失败结算，不留 running。口径表见[统计口径](#6-统计口径)。

## 2. 渗透结论、证据与报告

- **记录断言**：每条事实使用稳定 ID，并可声明 `claim_form`（`observation` 见证 / `generalization` 全称结论 / `hypothesis` 推断）与 `applies_to` 作用域；没写形态即未声明，不按 `observation` 读，只有显式 `observation` 才作为见证计入覆盖（kind 不限，`note` 带作用域、`result:*` 与一条支持该条件的原件同样计入）；没有枚举证据的 generalization 只作标注、不计覆盖——覆盖里 generalization 只在同一 selector 上枚举出至少两个不同条件的可归属观察时才计已测。`declared_confidence`/`proof` 不写即未声明，不默认 `observed`/`dynamic`，非法非空值告警后留空；读取派生 `not_recorded`/`declared`/`legacy_unrecorded`（旧 `observed`/`dynamic` 可能来自历史缺省，不能当成作者显式声明），来源字段不进 claim_hash。覆盖与回执按「一条结果观察引用支持它的原件」归属：一条事实只引用一份原件时，该原件的条件就是这条结果的条件；一条事实引用多份原件时无法判断哪份原件支持哪个条件，条件级结果记为未知（不计已测），原件列入未归属清单保留可查；跨条件的结论按条件拆成多条事实。更正生成新的断言版本，撤回保留原记录与理由。证据引用关联来源、摘要与原件；原件可记录条件向量（`auth`、`principal`、请求 `method`/`path`/参数名），同一路由在不同凭据下的抓取因此可并列比较。
- **显式推导前提**：事实可用可选 `premises` 声明直接前提及断言版本（`fact_id` + `claim_version`）。只接受同项目、未撤回、已落账的具体版本；自引、0 版、不存在版本、同事实多版本与同批互引均拒绝且不改绑最新版；引用历史版保留当时版本并提示当前 vN。省略保留旧前提，`[]` 清空并记为已记录空，旧断言未记录保持未知。`premises` 排序去重后与 `premises_recorded` 一起进入 `claim_hash`，改换产生新版本、重交幂等；旧断言不补字段、不改指纹。事实对照与图谱区分直接和间接前提，未记录不推断。事实图默认隐藏事实之间的推导前提连线，选中事实后显示它的直接上游和下游连线。在「筛选与检索」中展开「画什么 · 类型 / 时间 / 显示」，勾选「显示全部推导前提连线」可始终显示这些线，其他筛选仍生效。
- **挂载事实**：`from_fact_ids` 要求事实存在且未撤回。线索类型 `note` 和已有核验记录的事实也可挂载，供参与者读取。任务书与图谱显示每条事实的 `entity_ref` 与 `applies_to`（endpoint/prefix/host/service 作用域，属 claim，窄观察不会被当成整主机前提），并按意图的目标实体集合（`interest_entity_refs`；为空时由挂载/参考事实的 `entity_ref` 推导）标为本目标 / 其他目标（类比参考） / 未知；跨目标的挂载事实在任务书与 readiness 标 `premise_out_of_scope`（只提示，不拦派发），跨目标的参考事实只作类比，不构成本目标证据。readiness 行显示 `entity_ref`、`scope`、`claim_version`（未知省略）、`observed_at`、`effective_at`、`evidence`（已登记证据数）、`declared_evidence`/`evidence_incomplete`/`evidence_note`（保留可解析文件声明路径集合但未确认全部登记时；声明原件数不是未登记数，可能含已登记项，具体未登记项账本未记录、无法确定）、`refs`（`[{scheme,locator}]`，缺失文件/URL/artifact 引用，无已登记原件，不计入证据；只在 `recorded` 行输出，`withdrawn`/`missing` 行不输出）、`review_id`/`verifier_run`（只有当前断言存在有效通过核验时）与 `integrity`；它不分页，顶部 notice 说明被截断时用 `GET /api/intents/<id>/readiness` 读全部前提，native 返回的 `integrity=not_checked` 表示未校验原件字节（HTTP 加 `?verify_bytes=1` 才校验）。`review_id` 缺失不等于未核验或未通过；未确认保全的声明路径与无已登记原件的 `refs` 不计入已登记证据或完整性通过。
- **确认目标完成**：引用的事实必须存在、未撤回，具有自身且校验通过的原始证据。线索不满足完成证据条件。完成回执保存验收说明和引用的断言版本（`from` 先去重再计数，候选超过 30 项时必须显式注明遗漏总数），并附覆盖回执（已测按观察归属判定：一条结果只指向支持它的原件，多原件不可归属的条件不计已测，原件在未归属清单可查）。验收范围按目标保存的东西回答：带验收清单的逐成员回答有结果/缺证据/缺可归属证据/已排除，分母就是清单成员——覆盖范围与清单经 `PUT /api/goals/{id}/coverage` 按目标 `revision` 保存，清单 `revision` 与目标修订号分离，省略沿用、显式 `null` 清除、对象替换；清单变化或对已达成目标的再编辑撤回当前达成收据（与撤销盖章同口径：达成标记、回执对象、盖章人一并清除），历史修订里盖章那一版原样保留；只声明覆盖范围的写「已观察 N 项，验收总量未知」，covered/untested/total 只是已发现 surface 的计数；都没有的列充分证据/部分材料/操作员排除并写「总量未知」。历史回执经 `GET /api/goals/{id}/revisions` 按当时版本可读，修订行的作者在盖章版本显示盖章人（指挥官轮次或操作员手工），其余版本显示定义编辑者。未豁免盲区不阻止派发，但阻止判定完成空闲，直到补测或把 Key 写入豁免。`GET /api/goals/{id}/acceptance` 冻结目标/文档修订、断言版本与原件摘要；写回时任一变化返回 409 变化清单且不盖章，旧回执保留。
- **独立核验**。每次核验追加操作者、时间、断言版本、内容摘要、结论和说明。有效判断与未交卷尝试分列：正常结束但没交出可用判定时记 `kind=attempt` 的尝试，平台诊断单独存放。读取判断时跳过尝试，保留此前有效的判断。只有 `pass` 而缺少依据时显示依据缺口，不代填说明。原件完整性检查拒绝会留下带告警的有效判断。旧记录仍对应当时的断言。漏洞库镜像只复制绑定当前断言（`claim_version` 与 `claim_hash` 均匹配）的最新有效判断，旧版本判断与尝试不落到当前条目；旧库条目缺绑定字段按未知读取，不能当成当前通过或失败。
- **生成报告**。独立运行按冻结快照汇总发现与评估依据；未撤回的 `vuln`/`cred` 才进入发现。有可核对依据但无可收录发现时可出零发现报告（`findings.json` 为 `[]`），仅计划、线索或原件读取失败不生成结论。合并条目的每个来源保留事实 ID、断言版本、证据、显式前提和该版有效核验判断；当前断言没有有效判断时，快照以 `review_gap` 区分未记录、最近一次尝试未交卷和只有旧断言记录。历史报告可只读查阅完整性与依据变化；当前交付按相关差异判断，无关意图不使其失效，损坏副本不提供。
- **审计导入**：审计工具产物导入时区分未产出、读取失败、格式错误、明确空结果与已导入，保留原件与诊断；导入行数不是已验证结论数，异常状态进入运行事件与告警。
- **漏洞库镜像与分类标签**：执行者声明 `vuln` 事实时，控制面将其镜像入实例级漏洞库；重新声明与启动回放会覆盖条目内容但保留库内 ID、首次入库时间与分类标签。删除项目时在项目生命周期锁内同时从漏洞库内存与磁盘移除该项目的条目，并删除其证据副本；旧版本留下的 `orphaned` 条目不属于存活项目，仍可读和导出。条目记录镜像时的当前断言 `claim_version`/`claim_hash`，`review` 只复制与当前断言版本和指纹都匹配的最新有效判断（`LatestReviewForClaim` 同口径）；旧版本判断与 `kind=attempt` 尝试不落库，没有当前绑定判断时 `review` 为空。旧库条目缺这两个绑定字段时读取为「未知」，不能当成当前通过或失败。启动回放对仍存在的项目按当前账本重算绑定（旧版本判断随之清除）；旧版本留下的已删除项目条目保持原字段，只显示未绑定/不可核对，不猜测当前版本。批量改标签先校验标签并解析全部条目引用，再单次原子落盘；任一条目不存在或写盘失败则整批不改（写盘失败时回滚内存），确保内存与磁盘一致。

### 只读事实对照

操作员可从事实详情打开对照，或读取 [`GET /api/facts/{id}/compare?with=<id>`](../internal/api/retrieval_compare.go)。`claim` 和 `with_claim` 分别指定左右断言版本，从 1 开始，省略时使用当前版本。找不到指定历史版本时标为未知，不用当前正文替代。harness 会话访问该接口返回 404。

[对照视图](../internal/retrieval/compare.go)在同一账本快照内读取两侧材料，分列有效核验判断与尝试；指挥官笔记不在账本快照里，取读取时的当前修订并带上自己的版本与写入时间。两侧 ID 相同归入 `same_fact_versions`，具体版本看两侧版本号。不同 ID 只有被同一条记录明确引用时才算直接共同引用，还需查看该记录的 `claim_versions` 才能确定引用的版本。仅有图谱路径、未找到共同引用分别列示。正文提示（`hints`）供查阅，资料缺口（`gaps`）保留未知，对照不写回判定。

指挥官笔记（`state.md`）以当前修订出现在直接引用里：带写出人 `by`、写入时间 `at`、笔记版本 `version`、笔记正文 `text`，以及它引用的 `fact_claim_versions`/`fact_versions`。笔记没有记录某条事实的断言版本时，`claim_versions` 缺该键，读取保持未知，不拿当前版本补齐。笔记只是材料，对照不判断它是否仍适用；同名不同 ID 的事实按 ID 分开，不按标题合并。

### 事实修订对照

操作员可从事实详情打开「修订对照」，或读取 [`GET /api/facts/{id}/revisions`](../internal/api/retrieval_compare.go)。[修订视图](../internal/retrieval/revisions.go)在一个账本快照内按断言版本从旧到新并列同一事实的每版内容、来源、原件、核验判断与时间，并附引用该事实的笔记与记录（含指挥官笔记）。它与对照共用同一套材料读取：未知版本、缺失原件、未记录版本号的笔记和各自的未知说明都保留；关系缺口（hints/gaps）仍由对照区给出。`effective_at` 缺失时显示「未提供」，版本本身未知时显示「未知」。revisions/compare/history 仍不对 harness 会话开放（404）；旧版本正文改由 `/api/facts/{id}` 的显式版本选择读取，核验回执仍只供操作员核对。

### 报告交付检查

[交付检查](../internal/report/validate.go)按三类依据核对十一项内容。合并条目按来源分别核对引用、版本、证据与核验判断；评估依据须有可核对原件与冻结摘要，`counts` 须与冻结列表一致。

| 核对依据 | 检查内容 |
| --- | --- |
| 交付文件与目录 | 条目 JSON 可解析，证据路径在报告目录内且归属对应事实，标题、描述和复现字段齐全，Markdown 正文非空 |
| 生成时的账本 | 来源可收录，每个应收录来源恰好被引用一次，断言版本相符 |
| 报告目录的 `snapshot.json` | 已复制原件的引用和摘要一致，逐来源核验判断一致 |

交付目录中的快照用于核对证据副本与核验判断。快照必须可解析，每条应收录来源恰好出现一次，来源集合和断言版本与生成时的账本一致。任一条件不满足，两项检查均失败。历史快照未记录副本摘要时，标记为无法确认。

报告来源与证据的映射见[快照构造](../internal/report/report.go)，实例级分类与副本管理见[漏洞库](../internal/vulnlib)。

## 3. 通信与观测

IOA 保存消息原文、发送和接收地址、回复引用及投递信息。控制台通信页与提示词收件箱读取同一投影，项目级 SSE 在连接和重连时提供最近 500 条消息的快照。连续观察更新按 150 毫秒静默窗口合并推送，浏览器按消息标识更新。`say`/`steer` 支持 `ref_fact_ids`（兼容 `ref_fact`），发送前校验引用的事实存在；消息正文与事实引用分开保存，收件箱和续话只列引用 ID。通信页按需打开单条引用，展示账本当前版本。

持续指令以版本化记录保存，操作员可以修改、撤销并关联意图。定向消息与持续指令变更通知分别记录原消息与引用。收件箱中的人工操作请求保留待办及处理结果，处理结果通过 IOA 交付给相应参与者。消息投递和人工请求回执用于追踪沟通，结论依据账本与原始证据。

[提示词收件箱](../internal/api/native_inbox.go)按 IOA 顺序读取。每次普通消息最多 10 条、32 KiB，机械通知最多 8 条、16 KiB。两类分别计算格式化后的字节数，共用一个连续游标。下一条放不下就停止。已展示部分记录时，提示会列出后面还有多少普通消息，后续运行从未展示处继续。构造结果分别记录读取错误、已展示数和剩余数；游标只在宿主确认本次输入后提交，失败或重启保留未读。

[消息详情](../cmd/saker/ioa_projection.go)保留原始地址（`target.session_id` 或 `target.task_id`）和收件人。`recipient_status` 表示生成投影时的意图状态。`recipient_run_ids` 列出时间段覆盖消息创建时刻的收件人运行，`send_run_id` 只记录原始会话地址匹配的运行。参与者地址可能没有匹配的会话，即使收件人当时正在运行。投影随 IOA 观察刷新，连接期间也每 15 秒重新核对。

时间分别取自 IOA 消息创建记录（`created_at`）、本机观察记录（`observed_at`）和匹配的输入日志（`input_check.recorded_at`）。缺失的时间保持未知。本机观察时间可能包含历史补录延迟，不能用作收件箱接收时间。输入核对最多检查 20 个后续运行，在 `kind=input` 日志中匹配完整消息标识，不按相同正文推断。记录命中多个运行时展示首个命中的运行和输入时间。

| 核对状态 | 能确认的内容 |
| --- | --- |
| `entered_input` | 运行输入日志中出现了该消息标识 |
| `addressed_not_shown` | 已定址，尚无后续运行或消息位置严格晚于游标 |
| `input_missing` | 后续输入记录可读，未找到该消息标识 |
| `input_record_missing` | 存在后续运行，但缺少日志或输入事件，无法排除消息已进入输入 |
| `attribution_unknown` | 原始地址无法归属到参与者 |
| `insufficient` | 记录不足，例如实时投递、时间缺失或后续运行超出核对范围 |

游标反映输入构造进度。输入日志不证明宿主已接收请求，也不证明模型已读。

发给活跃会话的消息另核 `host_receipt`：在发送时匹配的 run 日志里找 `kind=message`、`role=user`、`message_id` 等于该 IOA 消息 id 的宿主消息事件。`received` 给命中运行与事件时间；`not_found` 表示该 run 日志可读但还没出现这条事件（可能仍在排队或正在跑工具）；`not_checked` 表示没有运行记录或日志不可读。只有 `received` 是逐条真实接收证据，证明 harness 已把该消息加入会话记录（此后才可能进入模型请求），仍不证明模型已读、理解或采用。输入日志与 `host_receipt` 是两套证据，不互相代替。宿主消息事件对发给参与者地址、按提示词批量注入的消息不适用，那种情况仍只有输入记录核对。

[共享发现通知](../internal/api/communication.go)按收件人合并同一轮检查中的变化。定期检查间隔为 30 秒，回合结束也可触发检查。子会话活跃时会顺延，因此检查间隔既不限制每分钟批次数，也不保证通知在 30 秒内生成。核对重复通知时，应同时比对收件人、事实 ID、记录版本和 IOA 消息标识，区分新版本、不同通知和同一通知的多次展示。

[同伴状态通知](../internal/api/peer_state.go)每 2 秒比较意图快照（标题、状态、run id）。停放、完成、恢复、新增或标题变化会合成一条来自 `ledger` 的 `kind=notice` 机械通知，只发给当时状态为运行的执行者，并跳过该意图自己的变化。没有运行中的执行者时只推进快照不发消息；发送失败保留旧快照，下次用同一事件 id 重试。快照写在项目数据目录的 `peer-state.json`，重启后仍与上次已知状态比较。通知只提示变化，不重开、恢复或唤醒任何意图；到达时间仍经过 IOA 收件箱路径，长工具调用可延迟读取。

原生 `ioa send` 在本节点没有活动会话接收目标时，在 JSON 结果中加入 `delivery_warning` 字段；`/participants` 的 `addressing` 与每个参与者的 `delivery` 说明 `address` 与 `session` 的区别，`agentParticipants` 还返回 `self`。任务书的同伴清单标注为启动时快照。状态与地址的当前读数以 `/participants`、board 与同伴状态变化通知为准。

AOP 运行观测与账本记录提供不同来源的信号。节点连接反映宿主在线情况，调用与终态事件反映运行活动，账本反映事实及其证据。缺少观测时，控制台展示未知。协议来源与生成代码规则见 [IOA 协议说明](../internal/ioa/protocol/README.md)和 [AOP 生成代码说明](../internal/aop/pb/README.md)。

### 构建与配置诊断

节点页打开或刷新「本机诊断」时读取一次，保留读取时间。[诊断接口](../internal/api/host_diagnostics.go)只返回展示字段，省略路径、凭据和原始配置。

| 核对对象 | 记录来源 |
| --- | --- |
| 磁盘构建 | 读取 Saker、Hub、scan 可执行文件的 Go 构建信息。构建时的提交与工作区状态只描述对应文件。 |
| 运行进程 | Saker 从进程内读取构建信息。Hub 通过 `GetStatus` 报告版本和配置载入状态。scan 自报版本缺少依据时显示未知。 |
| 模型配置 | [已保存配置](../internal/settings/settings.go)、含环境变量的控制面配置和 Hub 自报值分列。名称不同可能源于别名，载入标志不标识具体配置版本。 |
| 历史运行 | [创建运行](../internal/store/run_identity.go)时保存可取得的控制面提交、构建状态和配置模型名。会话事件另记 `session_model`。旧记录保留原值，不用今天的配置补写。 |

## 4. 会话交接与恢复

| 场景 | 持久化约定 |
| --- | --- |
| 指挥官会话交接 | 以当前运行、笔记版本和有效写入回执确认交接。接手会话读取笔记、账本和当前项目约束。空正文笔记仍带版本与读写入口，空白写入不构成有效回执。 |
| 执行者会话交接 | 在原意图保留交接快照。校验当前运行归属和版本后保存任务书归档信息、该意图全部未撤回事实的 ID、记录版本与断言版本，以及证据引用和等待条件。提示词首屏按记录时间展示最新 30 条事实，截断处写明另有 M 条未展开及 ID；当前事实按 ID 读，旧断言可按显式版本读取核对但不构成本轮当前前提，旧版核验记录仍仅操作员可读；提示词另引用被替换 run 的 `premise_claim_versions` / `premise_versions` / `context_fact_versions` 并标出与当前断言的差异，不复制旧正文。展示上限不是保存上限。接班启动失败时，快照仍可用于恢复。 |
| 操作员停放与在途交接 | 停放晚于在途交接时优先：停放写回让较早取得的交接操作失效，已停放意图保留停放人、理由与已存快照，旧交接不能再保存快照或启动接班；重启对账只清残留操作，不改写操作员的停放。操作员显式重开或重试仍可运行。 |
| 控制面重启 | 先对账再恢复。可定位的宿主终态按实际结果结算，仍在运行的会话可接续观察，无法定位的遗留运行按取消处理。 |
| 项目暂停 | 重启暂停在对账成功后继续。操作员暂停、指挥官停止和新建未开始的项目保留其暂停决定；全部达成后保持空闲。 |
| 交付异常 | 运行结束与声明入账分别记录。未提交声明保留标识、字节范围与原因，供离线核对。 |

任务书归档状态随运行保存，可区分归档成功、文件写入失败和文件已写入但账本回写失败。等待结果随认领写入运行，分别记录结果就绪、输入归档和接收确认。未就绪表示本轮仍在等待、尚无结果可归档或接收，不是写入失败。归档与接收都以该次认领实际绑定的等待结果为准，归档失败或归档后未确认接收时下一次认领重投同一结果，不重放外部动作。

执行者另有 `.saker/worker-note.md` 私有笔记：正文保存在本轮 case，任务书只给路径和读取提示，不自动注入；它不是事实、证据或交接快照，接班需要时按当前任务书与账本核对。交接快照中的等待条件是交接时记录，不等于新 run 当前的等待；当前条件另由本轮输入给出。执行者默认只读当前断言；旧断言须按显式 `claim_version`/`record_version` 读取核对，不自动进入当前前提；旧版核验记录与 revisions/compare/history 仍只对操作员开放。

接手后的普通续跑与当轮接班分开描述：续跑提示写明「上一轮接班记录（历史，不是本轮交接）」、来源运行、交接版本与当前代次，旧快照与旧等待条件只作历史，当前前提以本轮任务书与账本为准。历史恢复的时间线读取未确认完整时（达到分页上限而宿主没有报告末页、游标不推进）明确失败并写明原因，不用部分事件覆盖已有历史文件；确实为空、读取失败与未能确认读完分别报告。

指挥官交接按上下文压力触发：交接线取窗口的 85% 与 harness 压缩线前留一份有效 reserve 余量的 token 线中更早者，警告线再提前 5%。压力周期状态（压缩过、强制补写、无回执次数、释放、待轮换）随 commander run 持久化，重启后继续。连续 2 次有效交接仍回到交接线以上时，释放本周期交接压力并指明笔记可能过长。

执行者压缩次数只累计成功的 `CompactDetail`；只有压缩事件、无完成详情时记为「次数未确认」，不写成「无压缩记录」。harness 压缩摘要提示有损，提醒重读笔记与账本。交接快照来源代次取被替换 run 的 `Generation`。

「访问与交接」按人工请求和浏览器现场组织。人工请求可定位关联的现场与发起运行。CDP 按浏览器登记，一个实例可保留不同站点的标签页；同站点的不同账号使用独立配置文件。现场卡提供连接或启动浏览器，已建立的会话可领取和归还。归还保留浏览器，断开外部 CDP 保留外部窗口，关闭托管会话会结束对应浏览器。表单记录操作员观察，提交回执时归还关联的操作员占用，原意图恢复后核对登录状态。历史登录材料仍可在同页查看登记信息。

`headers` 类型的登录材料是操作员创建的版本化多 Header 凭据：材料显式带 `schema_version=1` 与有序、可重名的 `headers`，条目带精确 `origin`、`path_prefixes`、`sharing` 和 `material_sha256`。执行者用 `POST /api/access/{id}/use` 声明 `target_url` 取用；服务端按当前运行/意图/代次、共享策略和目标范围校验，成功时先写入 `.access/audit.jsonl` 再返回值，审计不含 Header 值，操作员可用 `GET /api/access?audit=1` 读取。该类型的值不复制到工作目录，也不能用 `GET .../material` 直读；旧 `state`/`request` 保持原有读取与复制路径。`.sakerproj` 默认不导出 `headers` 条目（旧材料仍按原规则导出）；若导入包中带有 `headers` 条目，其共享策略会重置为仅操作员。删除旧条目后再新建（轮换）只阻止对旧条目的新取用，已发放给运行的值无法追回。

### 会话中的 Skill

| 角色 | 输入来源 | 组装入口 |
| --- | --- | --- |
| 指挥官 | 项目文档、看板、版本化笔记、持续指令和定向消息 | [轮次输入](../internal/decider/decider.go) · [首次与续接](../internal/api/commander.go) |
| 执行者 | 本轮意图与验收标准、内置约束原文、挂载依据与会话记录 | [任务书](../internal/api/prompt.go) · [输入清单](../internal/api/run_input.go) · [续跑](../internal/api/continue.go) · [交接](../internal/api/handoff.go) |
| 独立核验 | 指定断言版本及其证据 | [核验运行](../internal/verifier/verifier.go) |
| 报告 | 生成时的账本快照、项目文档和原件 | [报告运行](../internal/report/report.go) |

- **项目文档的可见范围**：指挥官与执行者每轮读取同一份 `任务文档` 与 `内置约束` 当前原文（见 [01 §1](01-architecture.md#1-系统边界)），各自判断目标是否达成；执行者另收到本轮意图、验收与现场材料。正文的保存、版本冲突和当前目标同步按任务文档修订和当前账本核对。实际下发文本保存在执行者任务书归档与运行日志的 `input` 事件；commander 没有 BriefArchive，只有运行日志 `input`。两者都按既有规则脱敏，不能当作未脱敏原文或“模型已理解”的证明。
- **打法的可见范围**：任务书不自动选入或列出打法；执行者与指挥官可调用 `saker_playbooks`（或 HTTP `/api/experience`、`/api/playbooks`、`$SAKER_BATTLE/playbooks/<id>`）看全表、按意图查看相关匹配条目或按 ID 读正文。列表与 `intent` 匹配视图都只是索引：状态标签、标题、适用条件与 ID；正文与来源用 `saker_playbooks` 按 ID 读；带 `intent` 时按相关词与条件匹配排序，`score` 只是检索信号，不是推荐或必做下一步；`score` 由相关度（去重查询词命中封顶 6、`required_tags` 全满足 +2、pattern 完整匹配 +2）加**读时派生**的有效确认 +2 组成，确认不绕过查询过滤，也不改变 `match`；同分按 `matched > unspecified > missing > unknown`、同分再让 `success` 在 `dead_end` 前、最后按 ID 稳定排序。`dead_end` 是先前未走通的参考，不是禁用或当前结论；只有归档或退役才排除出召回。`match_method`/`structure_state`/`bindings` 让模型看到结构化匹配及绑定，`unknown` 不加分；`missing_tags` 列出未满足的全局前提。普通 `tags` 只是检索标签（trim + 大小写等价、去重最多 8），`required_tags` 是可选的全局前提（去重不截断），pattern 节点 tags 是该节点事实的 AND 条件；改变 pattern 或 required_tags 属于实质改写，会使旧确认失效。匹配行的 `tactic_reference=true` 表示来源事实属于其他目标、只作打法参考，`source_changed`/`content_changed` 标出原确认不再被当前来源或内容支持；长正文按 `next_offset` 续读；完整知识表可按 `q`/`tag`/`status`/`archived` 筛选。原生列表与匹配视图只取索引投影（`projection=index`：无正文、来源明细或变化原因）；单条正文与来源用 `projection=read`（无 pattern 与确认/整理历史）。HTTP 默认全量响应保留给控制台。项目里存在一条打法不等于某次运行实际读到它；任务书不自动注入打法，是否读取和采用由模型调用 `saker_playbooks` 判断，当前 Run 不保存实际读取的 ID/`ContentVersion`；若归档与日志保存了渲染并脱敏后的文本和 ID，不能可靠反推版本号。
- **续跑的指令顺序**：操作员在 continue 或 steer 中的直接指令作为本轮消息开头的「操作员最新指令」，位于按当前账本重建的任务书之前；这类聚焦续跑保留指派、约束、输入指针与写入契约，省略可选的事实摘要、打法入口、跨意图简报、上一轮告警和笔记正文（需要时按 ID 或本轮输入清单读取）。没有操作员直接指令的续跑仍发送完整重建任务书。
- **执行者的上报路径**：执行者不直接给操作员发消息；需要决定、重开、并入、改目标或走审批时交给指挥官，由指挥官决定是否转交操作员。操作员仍可直接对意图下达指令、停止或继续，其指令优先级最高；执行者与指挥官收到的操作员直接指令与项目文档、本轮指派并列作为决定依据，不因输入边界被当成材料。
- **运行输入版本依据的边界**：`Run` 保存挂载/参考事实的冻结版本、交接版本与 brief 归档摘要；它**不绑定**本次实际下发的项目文档 `Document.revision`，也不绑定模型按需读取的打法 `ContentVersion`。`BriefRevision` 是当前项目文档的时间戳，不是某个 Run 起始时的 revision。要按版本号直接核对，需要后续只读引用；当前能核对的是任务书归档/运行日志中的实际下发文本、账本文档历史与打法历史，按需读取的记录不自动进入 Run 的版本绑定。旧 Run 缺这些引用时按未知处理，不回填。

- [角色内置材料](../internal/skills/skills.go)标记为 `internal: true`。指挥官与报告角色按职责取得各自的材料。指挥官内置 skill 只保留角色契约；同目录的 `reference.md` 是可读的完整接口手册，本轮开头给出路径、按需读取，不随角色 skill 整份载入。执行者候选列表排除这些材料，显式指定路径也会检查标记。
- [执行者运行目录](../internal/api/run_skills.go)中，`collaborate` 可按需查阅。未安装或无法读取时说明缺口。仅提供入口不会自动注入全文。
- 本轮显式选择的 Skill 按源文件绝对路径去重。同一份 `collaborate` 若也被显式选择，只准备一份。[运行输入](../internal/aopexec/executor.go)列出文件路径并提示执行前读取完整契约，不内嵌全文。
- 意图的 `skills` 在登记时按同一解析器校验：只接受 `<data>/skills` 下可供执行者读取的技能名或绝对 `SKILL.md` 路径；无法解析时返回 400，不写入意图。harness 会话自带的技能由会话自己提供，不在这个字段的选择范围内。

## 5. 离线核对与修复

先暂停对应项目并停止实例，之后使用精确意图 ID 定位交接游标或未完成入账。以下为 Windows 上的构建与预览命令。

```powershell
go build -o bin/saker-repair.exe ./cmd/saker-repair
./bin/saker-repair.exe --project <项目绝对目录> --intent <意图ID>
./bin/saker-repair.exe --project <项目绝对目录> --intent <意图ID> --ingest
```

预览仅读取数据。输出中的 `persisted` 表示已核对声明数，`pending` 列出待处理声明的 ID、字节范围及原因，`skipped` 和 `truncated` 分别提示跳过的行数和本批读取是否达到上限。

核对预览后可加 `--commit` 写回。带 `--ingest` 时，修复工具根据结构化入账结果重读 `facts.jsonl` 的同一批声明，幂等补写账本与消费游标。提交保留修复前的备份和审计记录。工具入口见 [cmd/saker-repair](../cmd/saker-repair)。

存量 `kind=service` 与历史 `kind=host` 标题的离线迁移同样默认只预览。`--reclassify-service` 按既有规则列出可自动改判、需人工复核与已撤回项；`--repair-host-titles` 只把能无歧义确认 host 原值的标题按格式修复（如 `10.0.0.5(Ubuntu)` → `10.0.0.5 (Ubuntu)`），多候选、结构化字段与标题对象不一致、缺少依据、URL/路径、CIDR、通配符或作用域不合法的项列为人工复核；`--host-decisions` 可为复核项明确指定新标题。只改标题不改断言版本，旧标题留在修订历史中，原值也写入迁移审计。

两个迁移的所有事实修改与迁移审计记录在同一个 SQLite 事务中提交：任一条写入失败则全部事实、历史、索引、关系与审计一起回滚；提交前先写账本备份。审计同时保存在账本内和 `migrations/` 下的外部 JSON 副本中，外部副本丢失时可用 `saker-repair --project <项目目录> --export-migration-audit <审计ID|latest>` 从账本重新导出。

## 6. 统计口径

同一账本在不同读面回答不同问题。下表固定每个计数字段和聚合视图的问题，避免把“当前记录数”“观察聚合”“覆盖 cell”“验收进展”合成一个数。实现见 [board](../internal/board/board.go)、[coverage](../internal/coverage/coverage.go) 与 [evalstop](../internal/evalstop/evalstop.go)。

### 6.1 事实来源（`origin`）

| 读侧标签 | 含义 | 写入与读取 |
| --- | --- | --- |
| `declared` | 声明通道写入（`.saker/facts.jsonl`、结构化声明等） | 写入方显式声明；声明通道写 `declared` |
| `derived` | 账本从文件系统、流量等材料派生 | 派生写入方显式声明 |
| `heuristic` | 历史兜底抽取 | 只保留历史行，不回改；当前写入不默认生成 |
| `unknown` | 来源未记录：存储值为空，或不是以上三值 | **读取时派生，不落库**；空值保持空，读取标 `unknown`，不并入 `heuristic` |

- 写入侧不把空 `origin` 补成 `heuristic`；历史 `heuristic` 不回改成 `unknown`，两者分列计数。
- `origin` 是写入来源，不是断言内容，不进 `claim_hash`；`/api/facts` 返回原值（空即未记录），board 用读侧标签。
- 图谱行与参与者事实面保留存储原值（空即未记录），不补写 `unknown`；四态汇总/排序读 board 的 `by_origin` 与事实行。
- board 事实行排序：`declared` → `derived` → `heuristic` → `unknown`，同组按入账时间倒序。这是展示顺序，不表示 `unknown` 是 `heuristic`。

### 6.2 board 事实计数（`facts`）

| 字段 | 回答的问题 | 含 `note` | 含 `hypothesis`/未声明形态 | 含 withdrawn | 与 `/api/facts` 的关系 |
| --- | --- | --- | --- | --- | --- |
| `facts.total` | 当前未撤回记录数（任意 kind/`claim_form`） | 是 | 是 | 否 | 与 `/api/facts?status=active` 的 total 相同；默认 `/api/facts` 含 withdrawn，比它多 `facts.withdrawn` |
| `facts.withdrawn` | 已撤回、仅作审计的记录数 | 是 | 是 | 只在此计 | 默认 `/api/facts?status=withdrawn` 的 total |
| `facts.notes` | 当前 `kind=note` 的记录数 | 是 | 是 | 否 | 按 kind 过滤 |
| `facts.by_kind` | 当前记录按 kind 的分布 | 是 | 是 | 否 | — |
| `facts.by_origin` | 当前记录按读侧 origin 的分布 | 是 | 是 | 否 | 由存储 origin 读取；空或未知归 `unknown` |
| `facts.with_evidence` | 当前记录中引用了至少一个 `evidence_ids` 的条数 | 是 | 是 | 否 | 只是引用计数，不校验原件是否登记或完整 |
| `facts.with_refs` / `with_refs_only` | 有 refs 的当前记录数 / 仅有 refs、无 evidence_ids 的当前记录数 | 是 | 是 | 否 | — |
| `evidence` | 账本证据行数 | — | — | — | 不是事实数，也不是观察数 |

`facts.total` 是当前记录数，不是观察数（含假设/未声明）。`recent_findings`/`recent_notes` 按 kind 拆分并排除 withdrawn；前者总数 = `facts.total - facts.notes`，不等于观察集合；观察看 `ports`/`coverage`。`new_facts` 数本轮新增行：比较回合前后的 `facts.total + facts.withdrawn`；历史撤回行不计新增。

### 6.3 board 观察聚合（`ports` / `coverage`）与覆盖（`coverage_summary`）

| 输出 | 回答的问题 | 计入 | 不计入 |
| --- | --- | --- | --- |
| `ports` | 哪些端口上有被观察到的 service，以及对应主机和标题 | `kind=service`、通过原值校验（`applies_to` 为 host/service 或省略，`title` 以合法 `host:port` 开头）且显式 `observation` 或满足枚举规则的 `generalization`；端口取标题开头的合法值 | withdrawn、`hypothesis`、空/未声明形态；`service` 配 `endpoint`/`prefix` 等非法作用域、标题非合法 `host:port` 或端口越界；不解析描述后缀/最后冒号，不推断主机 |
| `coverage`（known-host map） | 哪些主机有被观察到的 service/host 原值，哪些意图文本提到它 | 同上；`kind=service` 取原值 host，`kind=host` 取标题开头 host；只认观察或枚举 generalization | withdrawn、`hypothesis`、空形态；`note` 与非法/非原值的 service/host 不进入该 map；有记录但非观察的主机不出现 |
| `coverage[].services` | 该主机上被观察到的 service 原值记录数 | 同 `ports` 的合法原值观察规则 | 同上 |
| `coverage[].last_observed_at` | 最新的可用观察时间 | 声明了 `observed_at` 且不与入账记录矛盾 | 缺失或矛盾时未知，不填 `created_at` |
| `coverage[].last_entered_at` | 最新入账时间 | `created_at` | 不声称观察先后 |
| `coverage[].observation_unknown` | 无可用观察时间的贡献记录数 | 观察时间未知的聚合记录 | — |
| `coverage[].last_intent` | 最新入账观察所属意图 | 按 `created_at` 选 | 不表示最新观察意图 |
| `coverage[].open` / `running` | 是否有 pending/在跑意图提到该主机 | 意图标题/说明/文档匹配 | 不表示目标或授权范围 |
| `coverage_summary` / `coverage_blind_spots` | 覆盖 cell 的已测/未测计数与前 10 个盲区 | kind 不限（含 `note` 否定/覆盖观察）：显式 `observation`，带作用域、`result:*`、一条支持该条件的已登记原件；或同 selector 枚举出至少两个不同条件的 `generalization` | withdrawn、`hypothesis`、未声明形态、无作用域/无结果、多原件不可归属、未登记原件；非整站枚举或验收比例 |

- `host`/`service` 只记主机/服务原值（`applies_to` 用 host/service 或省略，`service` 省略告警；端点行为与否定/覆盖观察用 `note`）；`ports` / `coverage` 是观察索引，不判断同一端口是否同一产品或主机是否已测。
- 观察聚合与 `coverage_summary` 的“已测”不同：前者问“谁被观察到”，后者问“哪个 host×selector×条件 cell 有可归属结果”。合法 service 原值观察即使无 `result:*` 或原件仍进 `ports`/`coverage`，但不计已测；`note` 不进 `ports`/known-host，其否定/覆盖观察仍按覆盖规则进 cell。
- 已知主机覆盖的 host 来自合法 service/host 原值（`service` 标题开头的 `host:port`、`host` 标题开头的 host）；覆盖 cell 的 host 来自事实的 `entity_ref`（`host:` 前缀），不能拿标题里的主机去补齐 cell。

### 6.4 评估停手线（`evalstop`）的验收证据

| 类别 | 计入条件 | 不计入 |
| --- | --- | --- |
| 能力（`cred` / `vuln` / `loot` / `artifact` / `access`） | 该 run 新增、显式 `observation`、至少一条已登记原件 | `hypothesis`、空/未声明形态、withdrawn、`note`、无已登记原件 |
| 目标访问（`host` / `service` 原值） | 同上（须为合法原值；host/service 事实按原值 host[:port] 去重，host 为 host）；另有 flow 事件的可达主机（同键） | 同上 |
| 其他 kind | 同上；`note` 永不按 kind 计能力/访问 | 同上 |
| 覆盖观察 | **不限 kind（含 `note`）**：作用域（`applies_to`，或 host 的 `entity_ref`）+ `result:*` + **一条支持该条件的已登记原件** + 显式 `observation`；或同 selector 至少两个不同条件的 `generalization` | 空/未声明形态、`hypothesis`、`pending_evidence` 保留路径（非已登记原件）、无已登记原件的 `refs`、多原件不可归属、无作用域或无结果 |
| harness 自报的轮次上限 | 按整轮累计，不随新轮重置 | 从 `eval_rounds` 自由文本猜数字 |

- 去重键：事实/能力按 ID、目标访问按小写原值 host[:port]（host 为 host）、覆盖按 host×selector×条件×结果。与 [coverage](../internal/coverage/coverage.go) 的已测规则对齐：kind 不限；显式 `observation` 需作用域、`result:*`、一条支持该条件的已登记原件；`generalization` 需枚举；`hypothesis`/空形态、多原件不可归属、未登记原件不计。
- `eval_end` 语义：带 `EvalDetail` 的 `eval_end` 是已判定（proto3 省略 false 为未通过）；`eval_start`/`eval_error` 与不带 `EvalDetail` 的 `eval_end` 未判定——不计失败/分母/干轮。仅未通过的已判定轮进入连续干轮；`eval_start` 仍受轮次上限约束；`eval_error` 立即按评估失败停手。

### 6.5 目标完成回执的材料分类（`full` / `partial`）

回执是材料清单，不是独立复核。`full` 要求该事实（含被盖章引用的事实）的已登记证据都存在且带可校验摘要，声明路径集合没有未确认保全，**`refs` 为空**，且 kind 可作为结论材料；`partial` 覆盖没有可核对原件、引用原件缺失、摘要不可校验、只有引用、线索、**另有引用无已登记原件（`refs` 非空）**、声明原件未确认登记或未完整保全。回执只检查记录与摘要形状，**不重算原件字节**；`full` 的说明写「本次未重算字节」。被盖章 `from` 引用不会把不完整材料变成 `full`；历史回执原理由保持。`PendingEvidence` 只识别未确认保全，不推断具体未登记路径。partial 理由按 refs/pending/线索组合生成（refs 非空时写「另有引用没有可核对的原件」）；混合 evidence+refs 不再判 `full`。
- `pending_evidence`（读面 `declared_evidence`/`declared_evidence_paths`）只覆盖账本保留的**可解析文件声明路径集合**（声明时存在且保留、未确认全部登记；不含缺失文件/URL/artifact 引用）；可能已有登记项，不是已登记原件集合或完整声明集合，不计覆盖或验收。无已登记原件的引用由 `refs` 表达，不计证据。`.saker/facts.jsonl` 未入账时标 `unmeasured`，不计干轮。
