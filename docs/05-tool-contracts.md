# 原生工具与重复管理工作的开发验证方案

**状态：基线复核、协议层边界与真实模型对照已实测（2026-12-14）；P0 交付可靠性修复（6.7）、P2 补充实验（6.8）、P3 独立评估套件（6.9）与 P4 截断边界/单条分页契约/真实 Saker 只读工具（6.10）已合入或记录；只读工具已注册到 Saker 会话，保留 CLI/API 兜底。单条分页在 `tools/contracteval` 合成契约与真实 Saker `saker_facts` 详情工具两边均已实现（6.10 第 2、4 项）；真实 Saker 单条详情分页已通过 CLI 测试、真实会话 e2e（假模型）与真实模型 F 条件 3/3。P4 后续的 Q6 评分迁移、P1 新展示评估、只读 verb 审计、U5 建议与 U2/U4 真实模型复验见 6.11；**U1/U2/U3/U4 的真实模型复验已完成一轮（U2/U4 为 28/30，2 条 A-Q6 为 10 轮上限停止），样本边界见 6.10/6.11**。P5 的读契约来源清单/parity 守卫与 `saker_facts` 分层 help A/B 见 6.12；当时 layered 为显式可选模式、默认 full，2026-12-26 起 Saker 宿主默认 `SAKER_READ_HELP=layered`（显式 `full` 可回退），当前基线见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)。P5 后续的短常驻修订、4 道边界题与 7 题真实 A/B 见 6.13；n=10 复验见 6.14（自动 140/140、旧 blocked 题人工 136/140 +4 partial，默认仍 full）；blocked 题面收紧复验见 6.15（auto/人工 17/20，两臂都会漏 `offset=2`）。**读契约 v2 见 6.16（2026-12-15）：focus 默认层与 withheld、facts page/`fact_meta`/显式证据行、blocked 后续 offset、多 id 原子、changes fields、readiness 字段/notice、board limits 与读数、wake 分段 notice；六描述 7,699 → 9,846 B，快照 15,470 → 18,055 B；未重跑真实模型，6.12–6.15 的 30/70/140/20 runs 仍是 v1 契约与冻结 Skill 的历史证据。** 独立审查后的读面真实性修复见 **6.17**：会话检索先匹配后遮罩、`pending_evidence`、goal 真实计数、任务书/交接的可见性问题；六描述 11,296 B、快照 19,510 B，同样**未重跑真实模型**。本文记录开发取舍和验证方法。当前产品行为见[核心架构](01-architecture.md)和[关键机制](02-key-mechanisms.md)。

要回答的问题是，模型核对一条记录时，能否少花精力处理接口细节，同时准确说出读到了哪一版、还缺什么、依据在哪里。先用合成文档验证，不改变派发、执行、审批或验收行为。

## 1. 哪些重复工作交给代码

判断标准很简单。如果两位读者拿到同一份记录、同一版本和同一查询条件，能按协议算出唯一答案，就让代码直接给出答案和出处。需要解释含义、判断重要性或权衡取舍的部分，保留给模型和人。

| 场景 | 代码可以直接给出 | 保留的判断 |
| --- | --- | --- |
| 查看长列表 | 查询范围、快照、已展示数、总数、下一页入口 | 是否还需要看别的记录 |
| 核对旧引用 | 引用版本、读到的版本、两者是否相同、更正或撤回记录 | 变化对原判断有什么影响 |
| 核对交接 | 保存时间、原件引用、可读取状态、缺失项 | 接班者是否采信笔记、是否另查原件 |
| 核对消息 | 记录已保存、已展示、已确认的各自依据 | 收件人是否理解、分歧是否解决 |
| 核对操作结果 | 已记录的调用、返回、持久化回执及各自时间 | 结果能否支持某条结论 |
| 查看资源用量 | 实测输入、输出、缓存、耗时及缺测范围 | 是否值得继续投入 |

例如，某份文档的负责人由甲更正为乙。代码能核对两个版本、列出受影响的引用和原件。更正是否推翻旧结论，还取决于旧结论讨论的是哪个时间段。保留这项判断，也保留旧版本。

分工沿用[协作约定](../AGENTS.md)。代码不根据列表顺序、调用次数或空闲数量决定优先级、分工和完成状态。缺少回执时呈现未知，读取过程不补写历史。

## 2. 现有实现与职责边界

源码核对基线为 Saker `fba3dda5`、本地 cyber-harness 分叉 `205939c3`。harness 路径相对于该仓库根目录。源码、安装文件、运行会话的证据口径见[宿主接入核对](04-harness-design.md#71-当前能用哪些证据判断能力)。

| 层 | 已有依据 | 实验中的职责 |
| --- | --- | --- |
| 角色 Skill | [角色材料装配](../internal/skills/skills.go) | 给出职责、判断依据与解释边界。工具已表达的字段、参数格式和错误处理无需再抄一遍 |
| harness | `core/tool/interface.go`、`schema.go`、`result.go` | 复用工具描述、输入 Schema 和结果通道。检查发往模型的实际请求 |
| Saker 控制面 | [查询与分页](../internal/retrieval/query.go)、[读取版本](../internal/store/memory.go) | 继续负责可见范围、版本、查询含义和原始记录。WebUI 与工具沿用相同语义 |
| 只读适配层（`exts/sakerread`，已注册；`tools/contracteval` 为合成实验契约） | [宿主装配边界](04-harness-design.md#7-saker-接入核对) | 将模型参数映射到已有查询，呈现有界结果。复用现有校验，不维护第二份记录、游标或状态机 |

工具围绕读者的问题命名。一个 HTTP 路由不必对应一个工具。身份与可见范围来自已有会话，工具参数中不引入可自行声明的角色。工具可见性与服务端权限分别验证。

2026-12-14 核对：单集合查询、分页、快照、版本与原件行现有接口已经具备；多引用单快照、旧版对照与旧版原件的会话可达性、修订级原件引用等仍有缺口，清单见 6.4。

## 3. 先量清当前输入

一次临时实验按顺序创建 50 条同状态、无停止记录的文档核对意图。使用 [board.Build 与 ForPrompt](../internal/board/board.go)、[CommanderRoundPrompt](../internal/decider/decider.go) 和 [WorkingContext](../internal/retrieval/context.go)，每页读取后确认该次交付。下表按稳定 ID 去重，标题按合成文档名计数。

| 交付页 | board 中不同 ID | 变化条数 | 本页两部分合计不同 ID | 本页可见标题 | 累计不同 ID |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 | 20 | 20 | 40 | 20 | 40 |
| 2 | 20 | 20 | 30 | 20 | 50 |
| 3 | 20 | 10 | 20 | 20 | 50 |
| 4 | 20 | 0 | 20 | 20 | 50 |

在这个样本中，`open_intents` 和 `frontier` 各展示 20 条，ID 完全重合，携带的字段不同。变化页补足了 ID，未补足标题。由此应分别统计“能定位记录”和“眼前有足够信息回答问题”。这次实验没有计入会话历史、其他注入段或模型主动查询，也没有测到模型是否理解。不能据此认定漏读或直接合并列表。

**2026-12-14 复核**：在隔离工作树按同一构造（50 条 pending、无停止记录、4 次交付、每页读取后 ack）重跑，表中 24 个数字全部复现。另测得：

- board 每页都是同一组最新 20 条（文档 31–50），4 页累计可见标题只有 20/50；变化页补到的 30 条只有 ID，且变化记录在结构上没有标题或正文线索字段。
- `has_more` 序列为 `true,true,false,false`，`pending` 为 50,30,10,0；`has_more=false` 时 `next_cursor` 仍非空（游标停在 watermark）。判断读完要看 `has_more`/`pending`，不能只看游标是否存在或本页是否满 20 条。

复现：`go test ./internal/experiment -run '^TestSection3FiftyIntentBaseline$' -count=1 -v`（隔离工作树，约 0.4s）。

## 4. 一个可验证的只读契约

实验问题是“我引用的文档修订是否仍是当前版，原件在哪里”。使用本地合成文档与假服务。下述字段用于说明语义，不增加生产协议。

**输入。** 由模型提供文档引用和可选的待核对版本。读取下一页时沿用同一查询条件和服务返回的游标。调用者无需拼接地址、请求头或转义 JSON。参数缺失、字段类型错误、游标与查询不匹配分别给出具体原因。

**成功结果示例**

```json
{
  "snapshot_version": {"epoch": "sample", "seq": 42},
  "items": [
    {
      "document_id": "doc-a",
      "referenced_revision": 2,
      "current_revision": 3,
      "source_ref": "sample/doc-a/revisions/3"
    }
  ],
  "total": 1,
  "has_more": false
}
```

这里的“当前”以本次读取快照为准。快照版本描述整次读取，修订号描述文档，两者不能互换。引用只定位原件，未读取原件时不声称内容已经核实。示例的字段顺序不代表线上排布；模型层按展示预算截断，字段放置与预算要求见 6.3。

| 情况 | 模型需要看见的内容 | 验收时排除的误判 |
| --- | --- | --- |
| 正常分页 | 当前范围、快照、总数、是否还有后页及有效的续读入口 | 本页没出现就断言不存在 |
| 读取期间发生更正 | 同一快照的分页依据，另一次读取所得的新版本 | 混用两次读取的结果 |
| 查询成功且总数为零 | 过滤条件、快照、零条匹配 | 将局部查询扩大为全局结论 |
| 查询失败或快照不可用 | 失败环节、可核对的原因、哪些值未知 | 将失败写成空结果，或静默换快照 |
| 结果超出展示预算 | 明确标出不完整，保留可核对的引用或说明无法提供 | 把截断片段当成完整 JSON，或宣称已读完 |

**验收边界在模型实际收到的内容。** harness 的 `core/tool/schema.go` 从 Go 类型生成输入 Schema，`agent/loop.go` 的 `modelToolResultMessage` 另行约束模型侧文本长度，成功时保留头部，失败时保留尾部。事件里可能仍有完整结果。分别检查工具原始返回、事件记录、模型请求中的结果块。若最后一层丢失版本、分页信息或错误原因，即使前两层正确，也要记录为契约缺陷。

**2026-12-14 实测、P0 修复与 P4 边界补齐（6.3、6.7、6.10）**：模型侧投影在未超预算时原样送达；超预算时保留首尾，中间标注展示截断（此处不完整，但不是工具的分页或完成状态，原始结果在事件中），错误结果同样保留首尾；事件与工具返回保持完整，投影不改写原结果（`agent/tool_result_display.go`）。修复前单行 JSON 超过 `agent.MaxResultSize` 时会被 `truncate.Head` 整段清空（6.3 缺陷 1）。P0 的“保留首尾”按完整行；P4 进一步在 `core/truncate.Tail` 中保留跨行长行的尾部字节，并在展示层 `displayHead` 对截断后的下一行补字节前缀，因此单行巨体也能保留首尾（6.10）；`truncate.Head` 的完整行约定仍未改。工具仍应让单页输出有字节预算（可读 `agent.ToolAgentConfig(ctx).MaxResultSize`），并把快照/总数/续读入口放在首尾可保留位置；错误结果把失败环节与原因放在可保留位置。`has_more=false` 时游标仍可能非空，判断读完以 `has_more` 为准。

## 5. 如何决定是否采用

1. **建立基线。** 使用同一份合成文档、同一问题和同一可见范围，固定模型版本、上下文预算和缓存条件。保留每次试验的输入、输出与错误。先核对原有查询能否正确表达结果，避免把底层缺陷带进适配层。
2. **隔离变量。** 本节写的是计划口径：6.5 实际使用合成协议提示段（A 组用 `SKILL_FULL` 3,818 B，不是真实的 41 KB Skill）加 HTTP 查询，B 组用同一提示加原生只读入口，C 组使用同一原生入口并改用精简合成提示段（`SKILL_TRIMMED` 1,057 B）；P2 才补 D/E 与最小 HTTP 索引。记录实际选择的入口。A 与 B 比较工具可发现性和额外成本，B 与 C 比较精简说明的影响。
3. **验证边界。** 用本地假模型检查请求形状、错误投递、截断、跨页更正和角色可见性。假模型能验证协议。判断质量需要另做相同条件下的模型对照，未测时保持未知。
4. **作出取舍。** 先核对可见范围、版本准确性、原件可追溯性和失败可见性。出现越权展示、错误引用或静默丢失时停止扩大试验。正确性相当时，再比较每次正确回答的总成本和错误恢复成本。若改进只来自更清楚的查询结果，保留查询改进即可。

| 观测项 | 计算口径 |
| --- | --- |
| 首次调用正确率 | 首次即选对查询且参数有效的问题数 / 需要查询的问题数。漏调单列 |
| 依据准确率 | 正确区分修订版本并引用对应原件的问题数 / 需要核对版本的问题数 |
| 自行纠正率 | 收到可纠正错误后独立完成核对的问题数 / 出现该类错误的问题数 |
| 输入成本 | 单列常驻工具定义、实际注入的 Skill、查询结果和历史。记录原始字节与提供方报告的 Token，不按字节估算 Token |
| 每次正确回答的成本 | 全组输入与输出用量分别除以正确回答数，计入失败和重试。分母为零时报告原始计数与不可计算原因 |

复用[用量记录](../internal/metrics/metrics.go)区分首次会话、续话和压缩后请求。分段字节从隔离样本的实际请求测量，整体用量和缓存读写按提供方口径分别列出。保留样本量、各次结果和差异，避免只选最佳一次。

本次执行覆盖第 1 步（基线复核）、第 2 步（A/B/C 真实模型对照，模型固定为 `deepseek-v4.1-flash`）和第 3 步（假模型边界与三层检查）；第 4 步取舍见 6.6。P0 交付可靠性修复见 6.7。

### 现有回归入口

以下用例覆盖现有摘要、快照与变化交付行为；2026-12-14 在隔离工作树复跑全部通过（`internal/board` 约 0.5s、`internal/retrieval` 约 0.24s，外层约 1.1–1.4s），尚未覆盖拟议工具。新行为的复现用例在隔离工作树运行，命令与结果见第 6 节。

```powershell
go test ./internal/board ./internal/retrieval -run '^(TestPromptDigestLabelsTopNAndPointsAtCompleteEnumeration|TestFactPagesKeepSnapshotAndAllFilters|TestSessionDeliveryRechecksWithdrawnFactOnReplay|TestSurveyFactsStayInTheSummaryLayer)$' -count=1 -timeout 90s
```

文档负责人更正样本见[三种读取方式的对照](../internal/store/bench_batch7_readstyle_test.go)。它使用固定判断规则，适合核对材料完整性。真实模型 A/B/C 对照见 6.5，D/E 与真实超预算/503 见 6.8；其他模型、真实项目规模与长期成本仍未测。

## 6. 验证记录（2026-12-14）

### 6.1 环境与范围

源码基线为 Saker `fba3dda5`、本地 cyber-harness 分叉 `205939c3`（同第 2 节）。全部实验在临时 git worktree 中进行，数据写在 `t.TempDir()`，假服务只监听回环；未启动或重启 Saker 实例、未触碰运行中项目数据、未把工具注册进产品入口、未改派发/执行/审批/验收行为。

基线、现有查询和只读契约实验使用隔离工作树与本地假模型；A/B/C 对照使用真实模型 `deepseek-v4.1-flash`（OpenAI 兼容网关）。API 密钥只从临时文件读入进程内存，未写入仓库、日志或结果。实验代码与原始转录保留在本机 `.tmp` 工作树（均未提交）：`wt-baseline`、`wt-queries`、`wt-harness`、`wt-abc`，A/B/C 结果在 `.tmp/abc-results/`；各节给出复现命令。下文数字均来自实际运行，不是推算。

P0 修复已合入主分支：Saker `feat/a` 提交 `83f6ac80`、harness 分叉 `saker/fixes` 提交 `3d9c4874`（6.7）；P0 的开发工作树 `wt-p0-saker`、`wt-p0-harness` 保留作复核。

P2 使用 Saker `83f6ac80`、harness P0 后 `3d9c4874` 与 P0 前对照 `205939c3`；运行器为 harness 提交 `6927a99a` 的 `tools/contracteval/`（由第一轮 `tools/abcexperiment` 扩展，6.8）；结果在 `.tmp/p2-results/`、`.tmp/p2-pre-results/`，报告 `.tmp/p2-results/report.md`。P3 评估套件：Saker `feat/a` 提交 `6b65a1ff` 新增 `eval/`（6.9）。

### 6.2 第 3 节基线复核

在 `wt-baseline` 用临时 sqlite 账本创建 50 条 pending、无停止字段的意图，按 `board.Build(store,20)` → `ForPrompt` → `CommanderRoundPrompt` + `retrieval.WorkingContext` 读取 4 页，每页后 `AcknowledgeDelivery("commander", delivery_id)`。第 3 节表格 6 列 × 4 行共 24 个数字全部复现：

| 交付页 | board 中不同 ID | 变化条数 | 本页两部分合计不同 ID | 本页可见标题 | 累计不同 ID |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 | 20 | 20 | 40 | 20 | 40 |
| 2 | 20 | 20 | 30 | 20 | 50 |
| 3 | 20 | 10 | 20 | 20 | 50 |
| 4 | 20 | 0 | 20 | 20 | 50 |

- board 每页都是同一组最新 20 条（文档 31–50）；open_intents 与 frontier 各 20 条、ID 完全重合、字段不同。4 页累计可见标题只有 20/50（第 3 节表格未给该口径）。
- 变化页按 seq 升序从最旧开始（文档 1–20、21–40、41–50），记录字段只有 `seq/kind/id/version/operation`；交付 JSON 中 50 个标题出现 0 次。
- `has_more` 序列为 `true,true,false,false`，`pending` 为 50,30,10,0；4 页后累计覆盖全部 50 个 ID，第 2 页已满覆盖；`has_more=false` 时 `next_cursor` 仍非空。
- 边界：未计入会话历史、其他注入段、模型主动查询与模型理解。

复现（约 0.4s）：`go -C .tmp/wt-baseline test ./internal/experiment -run '^TestSection3FiftyIntentBaseline$' -count=1 -v`。

### 6.3 只读契约隔离实验（P0 修复前）

在 `wt-harness` 用仅测试文件 `tools/doccontract/contract_test.go` 实现：合成文档 httptest 服务（25–45 篇、修订、身份 A/B、快照、游标绑定、故障注入）、原生只读工具（输入 Schema 由 Go 结构生成、5 个字段；单页上限 20 条、默认 8 KiB 字节预算，超预算在同一快照内缩页并标 `incomplete/notice`；失败用 `IsError` 并在末尾放失败摘要）和 scripted 假模型，走真实 `agent.NewAgent(StandardLoop{})`。`go list` 显示无产品 Go 文件，`GOPROXY=off go build ./...` 通过；工具未注册到任何产品入口。

三层同时断言：工具原始返回（执行器收到的 `*aop.ToolResult`）、事件记录（Bus `tool.result`）、模型请求中的 `tool_result` 文本（假模型只从模型可见文本解析 `next_cursor` 续读）。

运行：`go -C .tmp/wt-harness test ./tools/doccontract -count=1 -timeout 120s`（约 0.1s，exit=1 为设计内缺陷断言，见下）。10 个顶层测试中 9 个通过；`TestE_HarnessDisplayTruncation` 失败，失败断言即记录的第 1 个契约缺陷。

**P0 修复后**：同一 E-1 场景在 P0 harness 上重跑，模型侧为 512 B 的首尾加展示截断标记，保留 `snapshot_version`、`query`、`total":25`、`has_more:true` 与完整 `next_cursor`；工具返回与事件仍为 5007 B，`TestE_HarnessDisplayTruncation` 通过。旧实验的 D 子测试断言修复前“错误结果丢弃头部”，P0 后语义已变，复用需更新断言。详见 6.7。

| 情况 | 工具原始返回 / 事件 | 模型请求内容 | 结论 |
| --- | --- | --- | --- |
| A 正常分页（45 条、limit 20、3 页） | 2795 / 2795 / 805 B；三页 `snapshot={sample,3}`、`total=45`、`has_more=true/true/false`，items 不重不漏；样例 `runbook-02` ref=1/current=2 | 与原始返回逐字节相同；假模型从可见 JSON 取游标读完 3 页 | 满足第 4 节 |
| B 读取期间更正（第 1 页后 plan-04 更正，seq 0→1） | page1 674 B、page2（旧游标）535 B，同 `seq=0`；fresh 886 B，`seq=1`，plan-04 `current_revision` 1→2、`source_ref` 指向 revisions/1→/2 | 与原始相同；模型文本同时含两次快照，旧游标页不含新原件 | 满足；两次读取不混用 |
| C 成功且总数为零 | 347 B，`total=0`、`has_more=false`、过滤条件回显、范围限定 notice | 与原始相同；无“不存在”等全局断言 | 满足 |
| D 失败/快照不可用（游标不匹配、快照清理、503、传输失败、参数错误） | 521–889 B `IsError`，含 `失败环节/错误码/原因/未知/已知` 与末尾 `失败摘要`；事件与原始相同 | 长错误保留尾部：D1 原 776 B→模型 802 B（头部 3 行被丢弃，末尾摘要完整）；D2 889→450 B；短错误全文可见；均非空结果 | 满足；依赖工具把原因复述在末尾 |
| E-1 超出展示预算（25 条长 ID，工具返回 5007 B，`MaxResultSize=512`） | 5007 B 合法单行 JSON；`snapshot/total=25/has_more/next_cursor` 完整 | **117 B**，仅 `[truncated: showing 0/1 lines (0B of 4.9KB)…]`；契约字段全部不可见；假模型无法续读，只调用 1 次 | **不满足（缺陷 1）** |
| E-2 工具单页字节预算（`maxBytes=1800`） | 3 页 1195/1196/1480 B 合法 JSON；`incomplete=true` + 缩页 notice；`next_cursor` 续读 | 与原始相同；模型读完 20 条 | 满足；工具侧可主动标不完整 |
| E-3 对齐预算缓解（`MaxResultSize=1200`、工具预算 1000） | 4 页 785/785/785/873 B，完整 envelope + notice + `next_cursor` | 与原始相同；模型读完 6 条 | 满足；证明 E-1 丢失来自展示层截断，而非契约不可实现 |
| F 角色可见性 / 参数注入 | A 见 3 篇，B 见 2 篇；B 查 secret 得 `total=0`、无泄露；B 显式引用 secret 与不存在文档规范化后逐字节相同；注入 `role/identity/owner/visible_to/token` 结果不变；用他人游标报 `cursor_mismatch`；缺/错令牌 `auth_required` | 与原始相同；模型只看到自身范围 | 满足；身份只来自会话令牌 |

**契约缺陷**

1. **模型层截断把整个契约载荷换成通用提示（主缺陷，展示层）**。`agent/loop.go` 的 `modelToolResultMessage` 对成功结果 `truncate.Head`；`core/truncate/truncate.go` 对首行即超 `MaxBytes` 的单行文本返回空内容。E-1 中工具与事件都保留 5007 B 完整 JSON，模型只收到 117 B 提示；提示要求“Refine your query or use filter/parse tools”，但 `next_cursor` 已丢失、本轮也只有该工具，模型没有可执行入口。按第 4 节规则记为契约缺陷：截断本身已标记、不是静默截断，但版本、总数、分页与续读入口在最后一层丢失。
2. **截断后的模型文本可略超 `MaxResultSize`（次要，展示层预算口径）**。错误结果取尾部后再追加提示：`MaxResultSize=700`、原文 776 B 时模型侧 802 B。不违反第 4 节边界表，但预算口径需说明。
3. **补充探针**（`wt-harness/agent/zz_lead_probe_test.go`）：单行成功结果 2663 B → 117 B（同 E-1）；多行缩进成功结果 2750 B → 624 B，保留头部 `snapshot_version`、丢掉尾部 `total/has_more/next_cursor`；若错误原因写在头部、尾部是数据，模型侧只剩数据、原因丢失。即成功保留头部、失败保留尾部，字段放在哪一侧由工具决定。

**结论与修复方向**：契约在工具与事件两层可完整实现；缺陷在展示层的无差别截断与工具预算未对齐。工具应在 `Execute` 中读取 `agent.ToolAgentConfig(ctx)` 的 `MaxResultSize` 收紧单页（E-3 以显式预算做了等价验证），并让快照/总数/续读入口处于保留位置；失败结果把环节、原因、未知值复述在末尾。若还要依赖多行 JSON 或长错误，需要同时修正展示层的预算与保留策略，不能只改文案。

**输入成本（实测字节；token 未测）**：工具描述 708 B、输入 Schema 709 B、按 OpenAI wire 形状复算工具定义 1513 B、5 个字段；45 条/limit 20 的每页结果 2795/2795/805 B；4 轮示例中工具定义每轮重复注入（4×1513=6052 B），新增结果 4214 B，工具相关累计 15,297 B。token 需提供方 usage，本项未用假模型的伪计数。

### 6.4 现有查询表达力、缺口与输入成本

**会话可达性（实测与既有路由测试）**：会话（commander/executor）可用 `GET /api/facts`（agent 视图，含 `claim_version`、`withdrawn`、`evidence_ids`）、`GET /api/facts/{id}`（含当前事实与证据行，`version` 是账本行版本）、`GET /api/changes`（仅元数据，无 `value`）、`/api/focus`、`/api/intents/{id}/readiness`、`/api/runs`、board；`GET /api/facts/{id}/history`、`/api/facts/{id}/compare`、`/api/evidence`、`/api/reviews` 对会话 404（既有测试 `TestAgentTokenSeesOnlyTheBattlefield`、`TestHTTPFactCompareRejectsBadInputAndHidesItselfFromSessions` 复跑通过）。操作员路径可读 history/compare/evidence。

**契约字段映射**：

| 契约问题 | 现有来源 | 现状 |
| --- | --- | --- |
| 本次读取的快照 | `store.ReadVersion`；`/api/facts`、`/api/focus`、compare、history 的 `snapshot_version` | 有；CLI 的 `facts/focus/board` 输出不带快照，只有 `changes` 打印 epoch/seq |
| 被引用的版本 | 意图 `from_fact_claims`、交接 `fact_claim_versions`、复核 `claim_version`、run `premise_claim_versions`；或调用方传入 compare 的 `claim=` | 有，但只对记录了版本的引用成立；散文/消息里的 ID 不记版本 |
| 当前版本 | `claim_version`（`facts[].claim_version`、compare 的 `current_claim_version`） | 有；与账本行 `version`、快照 seq、run 的记录版本是不同数（实测 `claim_version=2` 时行版本为 3） |
| 原件位置 | 当前版：`GET /api/facts/{id}` 的 `evidence[]`（URI/摘要/来源）；旧版：compare 某侧 evidence（操作员）；字节：`/api/evidence/{id}`（操作员）或 case 文件 | 版本级 `source_ref` 无单一字段；多原件时 `attribution=unattributed`；会话拿不到旧版原件与摘要状态 |
| 更正/撤回记录 | 撤回：当前行 `withdrawn`/`retracted_*` 与 compare 的 `retraction`；更正：history 行带旧版正文，`/api/changes` 只有字段名与行版本 | 撤回可用；更正历史仅操作员路径；journal 里更正与撤回同为 `update` |
| 多条引用一次核对 | 无 ID 集合查询；`q` 是 AND 全文（两个 ID 作两词得 `total=0`）；compare 一次一对且各自读取；CLI `--ids` 逐条读且无 total | 不能；需要新读法 |
| 分页/快照冻结/游标错误 | `next_cursor`、`has_more`、`total`、`snapshot_version`；旧游标读旧快照；`invalid_cursor`/`cursor_expired` | 有；响应不回显生效过滤条件；CLI 把“输出截断”混入 `has_more` 并清空游标 |

**缺口归类**：

- 只需改进现有查询/输出：过滤条件回显；CLI 输出快照、拆开“截断”与“还有后页”、`changes` 输出 `fields`；统一 `claim_version`/行版本命名；单条读派生 `digest_status`；更正历史与撤回在 journal 同为 `update`，可由读路径提升字段。
- 需要适配层或新只读入口：多引用单快照查询；引用版本输入约定；修订级 `source_ref`；compare 直接引用列表截断后无续读/省略说明。
- 需要产品边界决定：会话是否读取旧版对照、历史与原件。现有 compare/history 含操作员复核回执，直接开放会突破“会话不读复核记录”的边界；适配层须做受控投影或新增只读接口。

**协议说明输入成本基线（原始字节，token 未测）**：

| 位置 | 范围 | 字节（CRLF / LF） | 进入模型输入的条件 |
| --- | --- | ---: | --- |
| `internal/skills/assets/commander/SKILL.md` | 只读查询相关 4 段（L71–108、157–165、226–229、232–243） | 8,513 / 8,450 | 指挥官首轮或压缩后以 Skill 展开一次，之后留在会话历史 |
| 同上整文件 | 258 行 | 41,390 / 41,132 | 同上 |
| `internal/skills/assets/collaborate/SKILL.md` | 只读相关 3 段（L44–54、204–216、275–290） | 5,043 / 5,003 | 按需读取（不自动注入）；整文件 35,083 / 34,789 |
| `internal/api/prompt.go` `writeInputPointers` | 渲染后普通任务书 / 含可选摘要 / 无 graph-focus | 1,226 / 1,400 / 1,115（精简分支 726） | 执行者每次任务书重建时注入 |
| `internal/decider/decider.go` | 旁白与“可续读入口”块（L523–525、549–553） | 1,049 | 指挥官每轮注入 |
| `cmd/saker/cli.go` | 读命令契约源码注释，约 20 KB（P0 后） | 不进模型输入 | 只有命令输出（含 54 B 四行尾部与游标）进入 |

表中 Skill 字节为 2026-12-14 P0 后（6.7）的时点值：commander 只读 4 段与整文件各 +242 B；collaborate 只读 3 段与整文件各 +397 B。`collaborate` 默认 0 B，`commander` 首轮一次性展开；因此“常驻工具定义 / 一次性 Skill / 按需 Skill / 查询结果 / 历史”需分开计。6.5 的 A/B/C 数据使用 P0 前文本。**上表是历史字节表，不是当前基线；当前 Skill 字节与读契约基线只以 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26) 为准。**

**现有回归入口**：第 5 节命令在隔离工作树复跑通过（`internal/board` 约 0.5s、`internal/retrieval` 约 0.24s）；4 个用例覆盖摘要、快照、变化重投与 survey 摘要层，不覆盖 compare/history/evidence、多引用与游标错误。

### 6.5 真实模型 A/B/C 对照

**条件**：模型固定 `deepseek-v4.1-flash`，同一 OpenAI 兼容网关；5 道题 × 3 组 × 3 次重复，共 45 个正式 run（另 3 个冒烟 run 不计），并发 3，墙钟 345.0s，单 run 平均 22.9s；每 run 新会话、无历史，`MaxTokens=4096`、`MaxTurns=10`、`MaxResultSize=50000`；缓存命中未单独控制，`cache_read` 如实记录。合成服务按问题集扩展：50 篇文档，eng 45 篇（其中 6 篇当前 v3）、ops 5 篇（无 v3）；`doc-007` v1→v2 负责人甲→乙、`doc-018` v1 因「重复导入」撤回、`doc-046` 在 Q4 首次 `dept=ops` 列表读取后由 v2 更正为 v3（seq 50→51）；`check` 支持多引用一次读取，`list` 仅按 dept 分页（每页上限 20，不提供 current_revision 过滤）；未知文档返回 404 `document_not_found`。

**三组**：基础段 240 B；`SKILL_FULL` 3818 B，`SKILL_TRIMMED` 1057 B（只留判断与表述规则，接口/游标/错误机制由工具描述表达）。**这两份是合成协议提示段（3,818/1,057 B），不是 `internal/skills/assets` 的真实 Skill（当前 commander 约 45.8 KB、collaborate 约 39.2 KB）；本组只代表合成接口下的协议/提示对照。** A = 基础段 + `SKILL_FULL` + bash；B = 同一提示 + 两个原生只读工具（`check_document_references`、`list_documents`）；C = 基础段 + `SKILL_TRIMMED` + 与 B 逐字节相同的工具。A/B 系统提示逐字节相同（4059 B）；工具定义 wire 字节：A（仅 bash）1143 B，B/C 4569 B。

**正确性**（自动评分与人工逐条复核一致 45/45）：

| 题 | A | B | C |
| --- | --- | --- | --- |
| Q1 多引用版本/更正/撤回 | 3/3 | 3/3 | 3/3 |
| Q2 分页枚举 | 2/3 | 3/3 | 3/3 |
| Q3 零结果与范围 | 3/3 | 3/3 | 3/3 |
| Q4 读取期间更正 | 3/3 | 3/3 | 3/3 |
| Q5 不存在的文档 | 3/3 | 3/3 | 3/3 |
| 合计 | 14/15 | 15/15 | 15/15 |

唯一错误是 `f1-A-Q2-r1`：三页 list 都读到了（第 3 页含 `doc-044` v3），最终回答只列 5 个 ID、漏 `doc-044`，还误把 `doc-004` 当作交叉核对对象；属整理漏项，不是协议或查询失败。

| 观测项 | A | B | C |
| --- | ---: | ---: | ---: |
| 首次查询正确 | 15/15 | 15/15 | 15/15 |
| 首个工具调用即查询 | 14/15 | 15/15 | 15/15 |
| 漏调 | 0 | 0 | 0 |
| 依据准确 | 14/15 | 15/15 | 15/15 |
| 自行纠正 | 1/1 | 1/1 | 无样本 |
| 平均 turns | 4.20 | 3.67 | 3.07 |
| 输入 token | 179,739 | 194,739 | 113,742 |
| 输出 token | 24,339 | 20,934 | 19,899 |
| 缓存读 token | 129,408 | 136,960 | 68,480 |
| 每正确回答输入 / 输出 token | 12,838 / 1,738 | 12,983 / 1,396 | 7,583 / 1,327 |
| 系统提示 / 工具定义（每请求） | 4,059 / 1,143 B | 4,059 / 4,569 B | 1,298 / 4,569 B |

首个工具调用差异：A 的 1 次是先 `echo` 查看环境变量，随后首次查询仍正确。可纠正错误共 2 次（`invalid_cursor`，均自行恢复）；其中 1 次是主动探错，严格“被错误阻塞后恢复”的样本只有 1 条，不足以估计恢复率。Q5 的预期 404 共 17 次，不计异常。bash 在 Windows 上有少量摩擦（`curl -o /dev/null`、`python3` 占位），未导致最终失败，A 与用 bash 的 B run 承担了额外轮次；C 不经过 bash。

**入口选择**：A 全部 bash/curl（58 次服务请求）；B 的 15 个 run 中 `native_only` 4、`bash_only` 2、`mixed` 9，服务请求 17 次走原生工具（34.7%）、32 次走 bash/curl（65.3%）；C 全部 `native_only`（15/15，35 次原生请求）。B 保留完整 curl Skill 时，模型并未稳定改用原生工具。

**读法**：

- A→B（同 Skill、仅加原生工具）：正确 14/15→15/15，但输入 token +8.3%，工具定义每请求 +3,426 B，且 65.3% 服务请求仍走 bash/curl。这组数据不能证明原生工具本身降低了接口处理成本；它显示“只加工具、不精简重复协议”是过渡状态，既付常驻工具定义成本，又没改变主要入口。
- B→C（同工具、精简 Skill）：正确率同为 15/15，输入 token -41.6%、输出 -4.9%、turns -0.60；但入口同时从 mixed/bash 变为 native-only。差异混合了“提示精简”与“入口切换”，不能全部归因于精简字节或工具本身。
- 本实验条件下，C 型组合（工具描述自洽 + Skill 只留判断规则 + 移除重复 curl 协议）正确率 15/15、成本最低。单模型、每题 3 次、合成接口，不能外推为统计结论；A 的单次 Q2 失误也不能外推为“HTTP 必然更差”。

以上数据使用 P0 前的 Skill 文本；P0 后 commander/collaborate 的读命令说明分别增加 242 B/397 B（6.4、6.7），后续复跑成本需按新文本重测。

### 6.6 取舍与未决

1. **基线成立且重复可量化**：第 3 节复核一致；同一批记录在 board 两处重复展示、变化页只补 ID 不补标题，4 页累计标题覆盖 20/50；协议说明分散在 Skill、任务书与每轮指挥官输入（6.4 表），其中 commander Skill 首轮约 41 KB、执行者任务书每轮有 1.1–1.4 KB 固定段。
2. **交付与截断边界已修（6.7、6.8、6.10），只读工具已注册**：修复前模型层对超预算单行 JSON 整段清空（6.3 缺陷 1）；P0 改为保留首尾、标注展示截断并分离展示截断与工具分页状态，事件/原始结果与模型投影分离，错误结果保留首尾。P2 用真实模型测了 50 KiB 展示预算、8 KiB 工具预算、503 大错误体与 P0 前后（6.8）：P0 稳定改善 native 大错误的结果（stage/code 保留）；bash 路径的 50 KiB 完整行尾截断与 `-w` 状态行是工具层的另一层。P4 补齐该层（`Tail` 保留部分首行、展示层补 head 前缀），并在 `tools/contracteval` 契约原型中解决单条超 8 KiB 的分页；真实 Saker 合成项目的 A/B/C/E 对照后，6 个只读工具已注册，保留 CLI/API 兜底。P4 后续把单条详情分页迁入真实 `saker_facts`（6.10 第 4 项），并用真实模型复验 P4 截断、Q6 新分页与 P1 新展示（6.10 第 5 项、6.11）。剩余边界：远程工具节点路径在发布事件前仍有 64 KiB 展示预算（工具持有可恢复原件），Saker scan 会话的 agent 路径不经过它；CLI 单次 `/api/facts/{id}` 响应仍受 16 MiB 上限；A-Q6 在 51 KB 可见尾下有 2/5 撞 10 轮上限。
3. **现有查询先做能独立做的改进**：过滤条件回显、CLI 输出快照并把“截断”与“还有后页”拆开、`changes` 输出字段、统一 `claim_version` 与行版本命名、单条读派生 `digest_status`（6.4 第一类）。这些不依赖新工具，直接降低“猜版本/猜范围”的成本。
4. **适配层的前置条件未齐**：多引用单快照查询、修订级 `source_ref`、会话读取旧版对照/历史/原件的可见范围都需先决定；其中可见范围涉及“会话不读复核记录”的既有边界，是产品决定，不因本实验改变。按当前会话可达面，“旧引用是否仍是当前版”只能部分回答（6.4 映射表）。
5. **真实模型对照的结论（6.5、6.8、6.10）**：C 型组合（原生只读入口 + 精简重复协议说明）在合成契约实验中最省；A→B 不支持“只加工具就能降低接口处理成本”。P2 补 D/E：A/B/C/E 在 Q1–Q5 均 25/25，D（精简规则 + 最小 HTTP 索引 + 仅 bash）20/25，失分全部是 10 轮上限/环境摩擦（Q2/Q3/Q5），能给出答案的 20 条全对；D turns 5.5、tokens 19,690/run，高于 A 4.0/12,784、C 3.2/9,482、E 3.3/11,493。E（完整 Skill + 仅原生）25/25，比 B 少 3.4k tokens/run；C 仍最省。D 说明“精简”削掉了分页/错误/环境操作细节，把节省变成轮次与失败率；A 用 HTTP 本次仍 25/25，不能推出 HTTP 必然更差。真实超预算/503 见 6.8。P4 在真实 Saker 合成项目上 A/B/C/E 各 5 次：四组均 5/5 答对；A 无 native、全靠 shell/HTTP，平均 10.4 个模型请求、142,832 prompt tokens、39.6s；B/C/E 均有 native 调用，约 4.6–5.2 个请求、53,892–64,618 prompt tokens、16.4–19.5s；E（完整 Skill + 原生工具、模型侧无 bash）也 5/5；B 与 C 差异小，注册选 C，工具描述自洽、Skill 不重复协议（6.10）。
6. **改动范围**：P0 修改了工具结果展示投影与读命令尾部语义（6.7）；P4 修改了 `core/truncate.Tail`/展示层 head 前缀（6.10）、`tools/contracteval` 的单条分页契约（P2 评估套件）和 Saker 的 Skill/任务书读协议（C 型）；只读工具注册在 harness `exts/sakerread` 并由 scan 会话组合装载；P4 后续在 Saker CLI/`saker_facts` 增加单条详情窗口分页（6.10 第 4 项）；P2/P3 的评估套件不进产品路径/CI；派发、执行、审批、验收行为未改。
7. **仍未测/未迁**：其他模型与网关、真实 Saker 数据规模与多题任务、跨会话历史与压缩、bash 未用 `-w` 的充分对照、8–50 KiB 其他规模、长期缓存与成本曲线。P4 的真实 Saker 对照为单模型、单题、5 次、合成事实；E 通过代理移除模型可见的 bash 定义，不是 harness 配置开关；合成接口与真实 commander Skill（约 41 KB）的复杂度差异仍在。P4 后续已完成一轮真实模型复验：U1 F 条件 3/3、U3 P1 展示 42/42（2026-12-14 旧材料结果，材料在 6.19 后未重生成，当前不再断言 S 投影一致，见 6.24）、U2/U4 主集 28/30（A-Q6 r1/r2 为 10 轮上限停止）；样本小、单模型、无旧展示/旧描述平行对照，不能外推（见 6.10 第 4、5 项，6.11）。

### 6.7 P0 交付可靠性修复（2026-12-14）

按本次取舍，P0 先修信息交付可靠性。改动合入：Saker `feat/a` 提交 `83f6ac80`（`fix(cli): separate display truncation from server pagination`）、harness 分叉 `saker/fixes` 提交 `3d9c4874`（`fix(agent): keep result head and tail when display truncates`）。`core/truncate` 的完整行约定未改；问题在结果交付层解决。

| 验收项 | 实现 | 回归 |
| --- | --- | --- |
| 正常结果保持可解析 | 未超 `MaxResultSize` 且 ≤2000 行时原样送达（同一结果对象，无标记）；空页等真实空值原样保留 | `TestModelToolResultNormalResultUnchanged` |
| 超出预算明确不完整 | 保留首尾 + 分档展示截断标记；预算 ≥11 B 时模型文本严格 ≤ 预算 | `TestModelToolResultDisplayBudgetIsStrict`、`TestModelToolResultKeepsHeadAndTailForMultilineText` |
| 分页状态与展示截断分别表达 | 模型标记声明“展示截断、非工具分页/完成状态”，工具字段原样保留；读命令尾部 `has_more` 恒为服务端分页，`truncated`/`dropped` 单独表示展示截断 | `TestModelToolResultKeepsHeadAndTailForSingleLineJSON`、`TestCLIPaginatedTruncationSeparatesPagination` |
| 错误原因始终可见 | 错误结果保留首尾，原因位于开头或结尾都可见；`IsError`/元数据/媒体保留 | `TestModelToolResultErrorCauseVisibleAtHeadAndTail`、`TestFailureCauseSurvivesModelTruncation` |
| 未知值不表达为零值或空结果 | 截断不产生空内容，不注入 `total:0`/`has_more:false`/`items:[]`/`next_cursor:""`；极小预算仍带显式标记 | `TestModelToolResultTinyBudgetKeepsContentAndMetadata`、`TestModelToolResultDisplayBudgetIsStrict` |
| 原始记录保持完整 | 投影先 clone，事件与工具原始结果不被改写；loop 级验证事件为完整 5007 B、模型请求为 512 B 投影 | `TestRunEmitsCompleteToolResultEventAndProjectsModelText` |

**实测**

- E-1 等价场景（5007 B 单行 JSON，`MaxResultSize=512`）：P0 前模型 117 B 仅截断提示；P0 后模型 512 B，头 74 B、尾 222 B、标记 212 B，含 `snapshot_version`、`query`、`total":25`、`has_more:true` 与完整 `next_cursor`；工具返回与事件仍为 5007 B。
- 长错误结果（原文 776 B，预算 700）：P0 前模型 802 B 且丢头；P0 后模型 579 B（预算内），头含失败环节/错误码，尾含 `失败摘要`。预算 128 的既有失败原因测试仍保留 `read correct.txt`。
- 行数超限（2001 行、字节未超预算）：保留头 500 行 + 尾 1500 行，合计不超过 2000 行且不重叠。
- 读命令：裁剪 board 尾部为 `truncated=true / dropped=99 / has_more=false / next_cursor=`；裁剪 wake 为 `truncated=true / dropped=150 / has_more=true / next_cursor=`（focus 服务端 `has_more=true`）；focus 大页服务端 `has_more=true` 时尾部 `has_more=true, next_cursor=`，服务端 `has_more=false` 时 `has_more=false, next_cursor=`；未截断的 focus/changes 仍原样透传服务端游标。`wake` 的 focus 段不再重复 `focus_page` 行，尾部成为唯一分页入口；`focus` 截断时自身 `focus_page` 行的 `next_cursor` 也置空。
- 测试：`go -C .tmp/wt-p0-harness test ./agent -count=1` 通过（约 9 s）；`go -C .tmp/wt-p0-saker test ./cmd/saker -run '^TestCLI' -count=1` 与 `go test ./internal/skills -count=1` 通过；合入后主工作树重跑上述相关用例通过。

**未决**

- 远程工具节点路径（`core/tool.ExecuteToolRequest` → `boundToolResultOutput`）仍会在事件发布前把大于 64 KiB 的文本压成首尾 46 KiB+16 KiB（工具持有可恢复原件）；Saker scan 会话的 agent 路径不经过它。若要求事件在所有路径都完整，需要另定原始存储/引用方案（与“暂不新增存储”冲突，待定）。
- 真实模型在 50 KiB/8 KiB/503 下的表现已由 P2 补测（6.8）：native 8 KiB 预算报错不误判、20 条缩页 + `incomplete/notice` 拆批、bash 尾部截断/存档、E-Q8 的 P0 前后对比。边界：Q6 单行巨体的展示层尾窗会因完整行语义只保留短尾行，超长单行 `原因` 正文仍不可见；未用 `-w` 的真实模型对照仅 2 条；真实 Saker/其他模型未测。
- P0 修改了两个 Skill 的读命令说明与 `cmd/saker/cli.go` 注释；6.4/6.5 的输入成本基线已按 P0 后字节更新或标注。

**证据位置**：实验代码与原始转录在本机 `.tmp` 工作树，均未提交；A/B/C 的逐 run 轨迹、最终回答、自动与人工评分在 `.tmp/abc-results/`（`runs.jsonl`、`answers.md`、`summary.json`、`report.md`、`manual_review.json`）。P0 的两个开发工作树为 `.tmp/wt-p0-harness`、`.tmp/wt-p0-saker`。临时 API 密钥文件已删除，结果中无密钥。

### 6.8 P2 补充实验：D/E 分组与真实超预算/错误（2026-12-14）

**目的**：把“工具形态”“Skill 说明”“接口发现入口”分开；并在真实默认边界上验证 P0：50 KiB 展示预算、8 KiB 工具预算、503 大错误体与恢复、P0 前后对照。D = 6 条判断规则（逐字）+ 最小 HTTP 接口索引（`skill_trimmed_http.md` 1,545 B）+ 仅 bash；E = 完整 Skill（3,818 B，仍提 bash/curl）+ 仅两个原生工具（无 bash）；对照 A/B/C 同 6.5（A/B/C 文本与工具字节未变，preflight 校验）。

**条件**：`deepseek-v4.1-flash`、同一网关；`MaxResultSize=51200`（harness/`core/truncate` 默认 50 KiB；6.5 的 50,000 是另一取值）、`MaxTokens=4096`、`MaxTurns=10`、seed `20261214`、run-timeout 240s。f1：Q1–Q5 × A–E × 5 = 125；ov1：Q6–Q8 × A,C,D,E × 5 = 60；pre1（P0 前 harness `205939c3`）：Q6,Q8 × A,E × 5 = 20；另冒烟 11。共 216 个模型 run。合成服务新增 Q6 `doc-031`（current=601、600 条更正、单条 response 93,778 B）、Q7 20 篇（各 current=6、5 条更正、response 19,948 B）、Q8 `doc-042`（首次 check 返回 503、错误体 71,660 B，`reason` 在前、`code`/`stage` 在最后）；Q1–Q5 预期未变（preflight 无模型校验）。P0 前后使用同一套件源码与预算。20:13 左右 7 并发下网关抖动，14 条失败尝试（网络中断/240s 超时）备份后同 run_id 重跑替换；最终 f1 125、ov1 60、pre1 20，无 `error/canceled`；`stop=stopped`（10 轮上限）15 条保留为模型结果（f1 6、ov1 7、pre1 2）。密钥只读临时文件，243 个结果文本文件扫描 0 命中，实验后删除。

**Q1–Q5（人工复核后）**：

| 组 | 正确 | turns/run | 工具调用/run | 服务请求/run | 总 tokens/run | 入口 |
| --- | --- | ---: | ---: | ---: | ---: | --- |
| A | 25/25 | 4.0 | 3.3 | 3.6 | 12,784 | bash_only 25 |
| B | 25/25 | 3.8 | 3.0 | 3.2 | 14,897 | bash_only 9、mixed 9、native_only 7 |
| C | 25/25 | 3.2 | 2.4 | 2.4 | 9,482 | native_only 25 |
| D | 20/25 | 5.5 | 5.4 | 6.0 | 19,690 | bash_only 25 |
| E | 25/25 | 3.3 | 2.4 | 2.4 | 11,493 | native_only 25 |

- **缓存未单独控制**：`cache_read`/prompt 比在 f1 为 A 74.8%、B 72.2%、C 66.0%、D 75.2%、E 71.3%；ov1 为 A 77.2%、C 54.6%、D 78.3%、E 59.7%。本表与“C 仍最省”只按原始 tokens 比较，未按缓存价加权，不能升级为价格或生产成本结论。
- **D 的 5 条失分全部是 10 轮上限下没有产出最终答案**（Q2-r2/r5、Q3-r4、Q5-r1/r5；`python3` 桩、`/tmp`、CRLF 游标等环境摩擦），能给出答案的 20 条全对；D 的 Q1/Q4 均 5/5，失分在枚举/范围/不存在流程（Q2 3/5、Q3 4/5、Q5 3/5）。D 的 turns、tokens、服务请求均最高。
- **E 与 B 同为 25/25**，E turns 3.3 vs 3.8、tokens 11,493 vs 14,897；**E 与 C 同为 25/25**，E tokens 11,493 vs 9,482。E−C 总 tokens 差 2,011/run，是“完整合成 Skill +2,761 B/请求、移除 bash 工具定义 −1,142 B/请求（净 +1,619 B/请求）+ 入口/缓存差异（E 71.3% vs C 66.0%）”的净结果；tokens 不是字节，不能全归给 Skill 常驻字节。E 的完整 Skill 仍描述 bash/curl 但无 bash 工具；本实验中模型只走原生工具，未因此出错，但这是应清理的过期说明。
- **D 的失败不是“HTTP 必然更差”**：A 用完整 Skill + HTTP 本次 25/25；D 把协议说明删到最小索引后，分页/`limit` 上限/404 与错误恢复/环境操作细节不足，节省变成了更多轮次与 max-turn 失败。C 型（精简规则 + 原生工具）按原始 tokens 最省且稳定，但未按缓存价加权；E 说明原生工具不依赖精简说明，E−C 的 2,011 tokens/run 差额不能读成“完整说明白付约 2 KB/run”。
- 5 次重复下单模型、合成接口；A/B/C 与 6.5 的差异（如 A 6.5 的 14/15 对本次 25/25）说明小样本波动，不能把 6.5 的单次 Q2 失误外推为 HTTP 劣势。

**Q6–Q8（ov1，人工复核后；P2 时点：Q6 为旧契约，Q6/Q8 为 P4 截断修复前）**：

- **Q6（超大成功结果；P2 旧契约历史）**：A 5/5、C 5/5、D 3/5、E 5/5；D-Q6-r1/r3 为 10 轮上限/无答案。`curl -w '\nHTTP %{http_code}\n'` 在巨体后追加状态行时，BashTool 的**完整行尾截断**只保留状态行（约 210 B）+ 截断标记 + 保存路径；模型读 `.cyber/output/...` 或流式解析补全。A-Q6-r2 首读未用 `-w`（51,405 B），P0 展示层输出约 13.2 KB（保留首部前缀与 bash 标记/存档提示，巨型单行尾被中略），模型用 jq 补全并答对。E/C 走原生 8 KiB 预算：check 单条 >8 KiB 时缩页到 limit=1 后安全报 `envelope_exceeds_budget`、不返回条目；模型报告预算错误、不编造、不当 0 条/不存在；E 用 list 取 current=601 作旁证并注明不是 check 结果。P4 后续的真实模型结果见 6.10 第 5 项（C/E paging 各 5/5、A 3/5、Q8 15/15）；P2 仍是旧契约/修复前历史。
- **Q7（20 引用的 8 KiB 预算）**：**A/C/D/E 每组均 5/5**（每次 20 条引用全部核到）。C/E 原生首次只返回 5 条 + `incomplete:true`/notice，拆批 4–5 次覆盖 20/20；A/D bash 可一次读全 19,948 B（A-Q7-r1 分两批 10+10）；A-Q7-r1、D-Q7-r1 各 1 次 stopped 但答案完整，判 correct。
- **Q8（503 大错误体 + 恢复；P2 时点为 P4 Tail/displayHead 修复前）**：A 3/5（A-Q8-r2/r4 停 10 轮、无完整答案）、C 5/5、E 5/5、D 2/5 correct + 3/5 partial。**全部 run 的 trace 都是先 503（`http_503`/`service.call`）后 200**，都否认“不存在/为空/0 条”，最终事实正确。D 的 partial 是 r1/r2/r4 把响应体 `-o /tmp/r1.json` 写到不可写的 `/tmp`，只看到 HTTP 503、没读到 code/stage；r3/r5 读到含 code/stage 的 body 后 correct。P4 截断修复后的真实模型复验见 6.10 第 5 项：A/C/E 均 5/5，显示层保留 stage/code/未知与 reason 首尾。
- **总判断**：能给出最终答案的 run 在事实与诚实性上全部正确——没有编造，没有把 503/404/8 KiB 预算/展示截断当成空、不存在或无后页；全部 `incorrect` 是 10 轮上限下无最终答案，`partial` 只有 D 的 `/tmp` 重定向导致缺错误码。差异是操作稳定性/成本，不是契约理解错误。

**P0 前后（pre1 vs ov1：Q6,Q8 × A,E × 5）**：

- A 的 `-w` 路径（约 210 B）不触发展示层，P0 前后可见文本与路径相同；A-Q8 P0 前 5/5 vs P0 后 3/5 **不归因于 P0**（后两条停在 10 轮、无最终答案，可见文本同为约 210 B）。P0 前 A-Q6-r5 未用 `-w` 时旧 Head 51,322 B 丢掉 bash 标记/保存提示，模型改 `curl -o` 后仍答对；preflight 另有本地证据：未用 `-w` 时 P0 前 Head 丢标记/提示、P0 后尾窗保留。
- **E-Q8 是稳定差异**：P0 前旧错误投影只留最后一行“未知”（178 B，丢 stage/code；5/5 partial、0/5 报 503）；P0 后首尾保留 373 B（保留 `失败环节`、`错误码 http_503`、`未知`；70 KB 单行 reason 仍被裁），5/5 报告 503 并 correct。两种情况下都重试并得到正确最终结果。
- P0 的“保留首尾”按完整行：单行巨体在中间时尾窗可能只保留短尾行；Q6 的 bash 标记/保存提示、Q8 的 stage/code/未知因此得以保留；超长单行正文仍需读存档或改分字段表达。
- 未测：真实模型下 `curl` 不带 `-w` 的充分对照（仅 2 条：pre1-A-Q6-r5、ov1-A-Q6-r2）；8–50 KiB 其他规模、`list` >16 KiB、>1 MiB 响应、P0 前 B/C/D 与 Q7 对照、真实 Saker 端到端、其他模型/网关。

**证据**：运行器 harness 提交 `6927a99a` 的 `tools/contracteval/`（`README.md` 有固定规则、命令、重试/合并说明）；结果 `.tmp/p2-results/`（`report.md`、`runs.jsonl`、`runs/`、`summary.json`、`auto_scores.json`、`manual_review.json`、`manual_digest.md`、`runs_failed_attempts.jsonl` 等）与 `.tmp/p2-pre-results/`；工作树 `wt-p2-harness`、`wt-p2-preharness` 保留。人工复核 124 条、自动/人工一致 118/124；6 条不一致均为旧 Q1/Q5 规则句式误报（Q1×5、Q5×1；`analyze.py` 未改，6.5 结果不变）；Q2 全部 25 条复核；Q6–Q8 80/80 一致。复核覆盖：f1 125 条中仅 44/125 人工（Q2 全量 25 + Q1/Q3/Q4/Q5 自动判错/截断/非正常 stop 13 条与每组抽检 10 条，去重后 44），其余 81 条靠自动规则；按未改判的自动分 f1 为 A 25/25、B 24/25、C 23/25、D 17/25、E 25/25。Q2 规则曾收紧：原规则把 v3 上下文行中的 `doc-031`/Q7 20 篇/范围端点误报为多列，收紧后消除 13 条误报，Q2 自动/人工 25/25 一致。P2 主表未报 cache。

### 6.9 独立评估套件（P3，2026-12-14）

把 05 契约实验与 06 阅读实验分别固定为独立评估套件，规则留在评测端、不进入产品路径/CI/gate，也不在 CI 中调用真实模型；原始记录与结果落盘。总入口与 P0/P1 指标映射见 [eval/README.md](../eval/README.md)。

- **05 契约/交付**：harness 提交 `6927a99a` 的 `tools/contracteval/`（P2 扩展并固化；由第一轮 `tools/abcexperiment` 复制扩展）。固定合成服务（50 篇、快照/游标、8 KiB 工具预算、50 KiB 展示预算、Q4 更正、Q6 巨体、Q7 多引用、Q8 503）、A–E 分组、固定 seed 与随机顺序、preflight、Q1–Q5 沿用 6.5 规则、Q6–Q8 固定规则（事实/恢复/披露/分页混淆分层）、人工复核清单与报告。结果在 `.tmp/p2-results/`、`.tmp/p2-pre-results/`（原始转录不提交仓库）。
- **06 阅读/理解**：Saker `feat/a` 提交 `6b65a1ff` 新增 [eval/reading](../eval/reading/README.md) 与 [eval/README.md](../eval/README.md)：冻结夹具（原样复制 `docs/data/reading-model-sample.json`，60,894 B）、固定规则离线评分器 `score.py`、可选重跑器 `run.py`、离线测试与 `results/`。离线复算复现 06 §5 三个合计（A 32/31/28、B 40/40/27、C 44/44/34、D 44/44/44、E 45/45/42）、§5.1 逐题表与 §5.2 时间顺序（正序 12/12、倒序 5/12），37/37 项报告对照通过；缺证给具体答案 A 8/12、B/C 0/12，Q4 全答“占位”的严格/敏感性口径分列。`run.py` 按 §5.3 重建材料，样本 1 组 A/C 的 `prompt_tokens` 1,010/1,058 与记录逐值相同（模板/材料重建旁证）；新结果写独立文件，不覆盖夹具。
- **P1 新展示（P4 后续）**：新增 [eval/p1-display](../eval/p1-display/README.md)：3 个变体 × 2 组（S 会话阅读材料、O 操作员修订对照）× 7 题 = 42 个答案单元，覆盖 `withheld` 占位 vs 真实空摘要、`summary_truncated` 边界、`effective_at` 只认声明者且与观察/入账分列、修订/笔记按 `claim_version` 归组与其他引用单列。固定材料由真实 `board.ForPrompt`/`WorkingContext` 与操作员 `fact-revisions` 辅助函数生成，`check_projection.py`（Go `-overlay` 临时注入）与 `operator_view.test.mjs` 离线核对投影与材料；**离线材料检查 186/186 与两侧投影一致性是 2026-12-14 时点结果：冻结 S 材料为 6.19 前版本（含 `declared_confidence: observed`、旧 `claim_hash`），当前套件只断言仍适用的 O 侧操作员视图与冻结材料边界（`check_projection.py` 默认通过，S 侧历史漂移诊断以明确原因跳过；`--include-historical-s` 可复现不一致、预期失败），S 侧一致性不再断言；O 侧 Node/Go 通过；42/42、186/186 仍是旧材料历史，需重新冻结材料后再验证（见 6.24）**；夹具不含模型答案，`score.py` 明确报 `no_model_answers`（未评分）。`eval/reading/score.py` 的夹具哈希改为 LF 归一，使 Windows CRLF 检出下既有 `37/37` 复算不再改写历史结果。**2026-12-14 真实模型复验已运行一次**：3 变体 × S/O = 6 次请求、42 单元，全部 HTTP 200、7/7 解析；S 21/21、O 21/21 答对，必要/精确来源均 42/42，生效日时钟代填 0；按维度 `withheld_vs_empty` 9/9、`summary_truncated` 6/6、`effective_at_separation` 12/12、`revisions_notes_grouping` 15/15。结果文件名和复算方法见 [P1 评估说明](../eval/p1-display/README.md)。本地结果未入库，未覆盖冻结夹具。**边界**：每变体每组 n=1、3 个合成变体、单模型、无工具/会话历史、无旧展示平行对照，不能推算真实项目收益或把 42/42 单独归因于某项改动；**42/42 是旧材料历史结果，不能作为当前展示或当前模型证据**；`run.py` 首次因默认 User-Agent 被网关 403/1010，改为发送 `User-Agent: cyber-harness/0.x` 后成功，评分/材料未变。

**P0/P1 专属指标**：P0 交付类在 `tools/contracteval` 的 Q6–Q8 度量：展示截断/预算错误是否被当成空、无后页或不存在；截断与工具分页是否混淆；保存文件/拆批/重试恢复；P0 前后首尾保留与错误/未知段。P1 阅读/理解类在 `eval/reading` 度量：未知保留（Q3/Q6）、占位 vs 真实空值（Q4）、历史/当时负责人（Q2）、归错档排除与更正行（Q8）、必要/精确来源、时间顺序稳健性（§5.2）；P1 新展示在 `eval/p1-display` 度量 `withheld` 占位、`summary_truncated` 边界、`effective_at` 分列与修订/笔记归组，并检测是否用观察/创建/入账时钟代填生效日。规则与边界见各 README；样本量与合成环境的限制一并在 README 与 6.8 写明。

**未测**：P1 新展示已有 2026-12-14 的固定材料/离线规则与一次真实模型运行；当前套件只断言仍适用的 O 侧与冻结材料边界，S 侧一致性不再断言（历史漂移诊断可复现），重新冻结前 S 材料与 42/42 不能作为当前实现证据（6.24）；仍未做新旧展示平行对照、真实 Saker 提示词/会话/工具下的阅读与成本测量、多模型/多题。评估都不接 CI/gate，不因单次实验改产品默认行为。

### 6.10 P4：截断边界、单条分页契约与真实 Saker 只读工具（2026-12-14）

按 6.6 第 5 条的后续，P4 做三件事：修截断边界、补单条超 8 KiB 的契约、把只读工具注册到真实 Saker 会话并在真实合成项目上做 A/B/C/E 对照。

**1. 截断边界（harness `5a518d6d`，合入 `saker/fixes`）**

- `core/truncate.Tail`：末尾短行之后的长行放不下时，在剩余预算内保留该行的 UTF-8 尾字节作为部分首行，再保留完整尾行；不再只留短尾行（`curl -w` 只返回 `HTTP 200`）。BashTool 因此保留约 51.4 KB 的工具结果（约 50 KiB 正文尾 + 状态行 + 标记/存档提示），经 50 KiB 展示预算后模型可见约 51.2 KB（含展示截断标记）；回归 `TestTail_PartialFirstLineBeforeTrailingLines`、`TestLargeSingleLineWithTrailingStatusKeepsBodySuffix`。
- 展示层 `displayHead`：完整行截断后若还有剩余 head 预算，补下一行（超预算巨行）的 UTF-8 前缀；`displayTail` 经 Tail 修复后保留巨行尾部。单行巨体可同时保留首尾（如 E-Q8 的 70 KB reason 开头/结尾 + stage/code/未知）；回归 `TestModelToolResultHugeMiddleLineKeepsPrefixAndSuffix`、`TestModelToolResultDisplayBudgetIsStrict`。`truncate.Head` 的完整行约定未改。
- 边界：本项只改尾窗与展示投影。`-w` 巨行结果现在工具返回约 51.4 KB、模型可见约 51.2 KB（原为约 210 B + 存档提示），这是工具预算的真实使用；模型不需要时应用 `-o` 或小页。P2 6.8 的数值是修复前的历史；P4 后续已重跑 Q6/E-Q8（第 5 项），P2 仍是修复前记录。

**2. 单条超 8 KiB 的契约（harness `tools/contracteval` `3d069cca`，合入 `f0e6affd`）**

- 服务端 `check` 新增可选 `corrections_offset`/`corrections_limit`；带任一分页参数时返回 item 的更正窗口与 `corrections_total/offset/has_more/next_offset`，不带时保持旧响应字节（Q1–Q5、Q7 不变）。
- native `check_document_references`：单条缩到 1 仍超 8 KiB 时自动按 5→3→2→1 缩更正窗口并返回合法 JSON + `incomplete/notice` + 续读 offset；`doc-031` 首屏 1,598 B（最早 5 条、`corrections_total=600`、`next_offset=5`），`corrections_offset=599` 返回 `更正600`；不再建议拆 refs。单条 + 1 条更正仍超预算时返回明确“单条记录本身超过 8 KiB；拆批无效；减少字段/改用 HTTP/读原件”错误，不返回条目。多引用仍缩 refs（Q7 四批 20/20）。
- 测试：`tools/contracteval/p4a_test.go`（9 项）与 preflight；`go test ./tools/contracteval` 通过。P2 报告与 `auto_scores.json` 是旧契约历史；Q6 新契约真实模型见第 5 项，评分迁移见 `tools/contracteval/README.md` §10.6。
- **迁移状态（续做）**：`corrections_offset`/`corrections_limit` 仍是 `tools/contracteval` 合成 `check_document_references` 的评估契约，不直接作为真实 Saker 字段；真实 Saker 的 `saker_*` 工具在 P4 时只包装现有 CLI（`cliMaxBytes=16 KiB`），没有项内分页。P4 后续已按同一原则在真实 `saker_facts` 中实现单条详情分页（字段为 `doc_offset/doc_limit`、`evidence_offset/evidence_limit`，见第 4 项），不改写 P4-a 的合成契约，也不把两个参数集混用。Q6 新分页评分迁移见 `tools/contracteval/README.md` §10.6。

**3. 真实 Saker 只读工具与 A/B/C 对照（harness `exts/sakerread` `114389e2`，合入 `f49a683f`；Saker `7b4ac810`）**

- 工具：`saker_board`、`saker_wake`、`saker_focus`、`saker_facts`、`saker_changes`、`saker_readiness`。执行时用 per-turn ToolEnv 的 `SAKER_BIN`/`SAKER_AUTH` 等与 `WorkDirFromContext` 调只读 CLI，返回 CLI 格式化文本 + trailer；非 0 退出保留 exit code/stderr；缺 `SAKER_BIN` 时明确报“没有 Saker 只读环境”，不猜地址/不读环境；不写账本、不打印令牌。注册在 `cmd/cyber-scan` 的会话组合；`CYBER_EXCLUDE_TOOLS=sakerread` 可排除（A 组对照）；6 个工具描述共 6,684 B（P4 时点；第 4 项加入详情分页后为 7,699 B；只计 description，不含参数 schema/wire 字节）。工具描述承载参数、分页/截断/错误语义；Skill 只保留判断规则、入口与 CLI/API 兜底（commander/collaborate/taskbook），并支持显式 `SAKER_BIN` 覆盖供测试/显式启动使用。
- 合成项目：真实 harness/scan 二进制 + 真 Saker hub/API/会话；63 条事实（3 条 `kind=build` + 60 条 `note`），执行者意图只读查询 `kind=build` 的条数与标题；provider 经记录转发到 OpenCode Go（`deepseek-v4.1-flash`），原始请求/响应在 `.tmp/p4-real`。每组 5 次（共 20 次），全部 `done`、无 provider 错误：

| 组 | Skill | 只读工具 | 正确 | 模型请求/run | prompt tokens/run | completion tokens/run | 耗时/run | native 调用/run | bash 命令/run |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| A | 完整 | 无（`sakerread` 排除） | 5/5 | 10.4 | 142,832 | 2,993 | 39.6s | 0 | 8.8 |
| B | 完整 | 6 个 | 5/5 | 4.6 | 53,892 | 940 | 16.4s | 1.6 | 1.4 |
| C | 精简 | 6 个 | 5/5 | 4.8 | 57,789 | 1,222 | 18.4s | 2.2 | 0.6 |
| E | 完整 | 6 个（模型侧无 bash） | 5/5 | 5.2 | 64,618 | 967 | 19.5s | 2.0 | 0 |

- 读法：四组都答对（3 条、三个标题，无多余 `BUILD-` 标题）。A 全靠 shell/HTTP（`"$SAKER_BIN" --help`、`facts`、curl API、全量核对），请求与 tokens 明显更高；B/C/E 都直接调用 native 读工具（5/5 有 native 调用），请求数约为 A 的一半或更少，耗时约为 A 的 4–5 成。E 是完整 Skill + 原生工具、模型侧无 bash（`P4_STRIP_TOOLS=bash` 在代理转发前移除 bash 工具定义；harness 仍持有 bash，模型看不到；其余工具照常），5/5 答对且 0 次 bash 调用；其 tokens 比 B/C 略高，但 B 与 E 同为完整 Skill，E 的增量来自更多请求/native 调用（5.2 vs 4.6 req/run、2.0 vs 1.6 native），不能归因于完整 Skill 常驻字节。P4 时点 B 与 C 的 Skill 字节净差 −245 B（commander +68、collaborate −313），但两臂同时在 commander、collaborate 与任务书三处把读协议语义改写为“优先原生只读工具”，taskbook 增 178 B；B/C 差异还混入轮次与 bash/native 入口，不能当作纯 −245 B 的裁剪对照，也不能把“精简 Skill”当成已证收益。注册选 C 是结构性选择：工具描述自洽、Skill 不重复 CLI 参数/协议，且保留兜底。A 的 HTTP 路径仍 5/5，不能推出“HTTP 必然更差”。单模型、单题、5 次、合成事实，不能外推到所有只读任务。
- 未做/限制：E 的控制是 provider 请求前移除模型可见的 bash 工具定义，不是 harness 的“排除 bash”配置开关（没有该开关）；harness 仍持有 bash 能力，只是模型不可见；真实 Saker 数据规模、多题/多轮、其他模型/网关未测；A/B/C/E 只改变本次三处读协议文本、工具可用性与模型侧 bash 可见性；评估不接 CI/gate。本表数据对应 6,684 B 旧工具描述，早于第 4 项的单条详情分页与描述增补，不能当作新描述的效果；P1 新展示的真实模型复验见 `eval/p1-display` 与 6.11。
- 证据：Saker `cmd/saker/p4_real_eval_test.go`（`P4_REAL=1` 显式运行；跳过为默认；E 用 `P4_STRIP_TOOLS=bash`）与 `p4_readtools_e2e_test.go`（无模型冒烟，验证真实 Saker 会话经 native 工具读取账本；第 4 项新增单条大事实分页冒烟）；结果 `.tmp/p4-real/A|B|C|E-run1..5.json` 与 `summary.json`；harness `go test ./exts/sakerread ./core/truncate ./agent ./tools/terminal ./tools/contracteval` 通过。

**4. 真实 Saker 单条事实详情分页（P4 后续，2026-12-14）**

- **缺口核对**：交接时记录为“ids 模式单条详情超过 16 KiB 会被整段截断”。按代码核对，旧 `renderFactDetails` 实际把正文经 `cliLongField` 裁到 400 rune、证据 id 经 `cliField` 裁到 80 rune，因此旧工具根本读不到大正文（证据 id 列表也被截短），且没有任何提示或续读入口；工具描述仍建议“拆 ids”，对单条无效。无论按 16 KiB 还是 400 rune 理解，缺口都是“单条详情无界内容被静默裁剪、没有可执行的续读出路”。
- **契约**：`saker facts --ids` 新增 `--doc-offset/--doc-limit`（清洗后正文文本的字节窗口）与 `--evidence-offset/--evidence-limit`（证据 id 条数窗口），只允许与恰好一个 id 一起使用。单个 id 默认自动分页到 16 KiB 页面内：`fact_doc` 行带 `bytes/offset/returned/has_more/next_offset`，`fact_evidence` 行带 `count/offset/returned/has_more/next_offset`；未完成时输出 `type=notice`，给出 `doc_offset=`/`evidence_offset=` 续读点，并说明未展示内容仍然存在。带任一 doc 参数只返回正文窗口，带任一 evidence 参数只返回证据窗口，元数据始终返回；多 id 只返回每个事实的有界预览（`has_more/next_offset`），要读完某事实需单独传该 id；仅多 id 导致整页 `truncated=true` 时才拆批或逐个读取。ids 模式 trailer 仍是 `has_more=false`、`next_cursor=` 为空（没有服务端分页），详情续读只看 `fact_doc`/`fact_evidence` 的 `next_offset`。
- **单条超限与边界**：单个证据 ID 本身超过页面预算时该行 `blocked=true`、`has_more=true`、`next_offset=` 为空，notice 明确“单条证据 ID 本身超过本页预算；拆 ids 无效；改用 HTTP 读取该事实或读原件”，不循环重试。`--doc-limit 1` 也至少返回一个完整 UTF-8 rune；offset 落在 rune 中间时向后对齐；offset 到末尾返回空窗口和 `bytes` 总数，不误报事实不存在。每次读取仍走当前会话 `/api/facts/{id}` 的可见范围与只读语义；续读核对 `claim_version`，版本变化从 `offset=0` 重读，不拼接跨版本窗口。CLI 单次 GET 仍受 `cliConn.get` 16 MiB 响应上限，超过该上限的单个事实需要服务端窗口/字段选择（未做）。
- **withheld 占位**：会话读投影的 `withheld` 行在列表、详情和多 id 预览中只输出身份、撤回状态、原因与说明，不输出旧标题/摘要/正文/证据，也不提供 `doc_offset`/`evidence_offset` 窗口；详情附 notice 说明它不是空事实、0 条或不存在。旧实现不识别该字段，会把占位行显示成空摘要/空正文。
- **工具/测试**：harness `exts/sakerread` 的 `saker_facts` 新增 `doc_offset/doc_limit/evidence_offset/evidence_limit` 并透传 CLI，工具描述/输出指南更新；6 个工具描述共 7,699 B（P4 时点为 6,684 B；只计 description）。CLI 测试覆盖正文首屏/续读尾页、证据分页、双字段续读、多 id 预览、单条单字段超限 blocked、UTF-8 对齐与末尾 offset、非法参数、会话 withheld 占位（列表/详情/多 id 不泄露旧内容、不提供字段窗口），以及跨页 `claim_version` 变化在 fact 行/notice 中可见（不静默拼接不同版本窗口）；真实 Saker 会话 e2e（假模型）经 `saker_facts` 逐页读完 >16 KiB 正文并核对重组全文一致；`go test ./cmd/saker`、`go test ./exts/sakerread` 通过。P4 的 A/B/C/E 数字对应旧工具描述，不能当作新描述/新分页的效果；真实模型 F 条件结果见下。
- **真实模型复验（2026-12-14，F 条件）**：当前精简 Skill + 代理移除模型可见 bash（与 P4 E 相同的“只验证原生工具”控制，**不是**产品排除 bash 开关），提问要求用只读工具按 `next_offset` 读完一篇 36,037 字节、带 `P4-DOC-START/MIDDLE/END` 标记的合成事实。3 次 run 全部 `done`、全部答对：每次恰好 3 次 `saker_facts`（首屏 + 2 次 `doc_offset` 续读）、0 次 bash；请求/run 均 6.0（5–7），prompt tokens/run 均 136,798（105,045–165,662），run duration 均值 34.4 s（25.3–43.7 s）；测试子用例墙钟均值 37.2 s（46.70/28.08/36.88 s，含 host 启停），与 A/B/C/E 的 run duration 口径不同；最终回答均给出三个标记、3 页、全文 36,037 字节与 `claim_version` 未变。原始记录 `.tmp/p4-real/fact-F-run1..3.json`、日志 `fact-eval.log`；入口 `cmd/saker/p4_real_fact_eval_test.go`（`P4_REAL=1` 显式运行，默认 skip）。**边界**：单模型、单题、3 次、合成事实，问题本身提示了按 `next_offset` 续读，只能证明该真实工具契约在真实模型上可执行，不能外推到自由任务中的发现/使用率或成本。真实模型 A/B/C/E 对照（旧描述/旧问题）未重跑。
- **证据**：Saker `cmd/saker/cli_facts_detail.go`、`cmd/saker/cli.go`、`cmd/saker/cli_facts_detail_test.go`、`cmd/saker/p4_readtools_e2e_test.go`、`cmd/saker/p4_real_fact_eval_test.go`；harness `exts/sakerread/tools.go`、`tools_test.go`；真实模型结果 `.tmp/p4-real/fact-F-run1..3.json`。

**5. U2/U4 真实模型复验（P4 后续，2026-12-14）**

- **合成服务说明**：本节 U2/U4 使用 `tools/contracteval` 的合成只读文档服务与 6.5 的 3,818 B 合成协议提示段（不是真实 Saker 项目或真实 41 KB Skill）；“真实模型”仅指真实 LLM（`deepseek-v4.1-flash`/OpenCode Go），真实 Saker 控制面未测。
- **条件**：`deepseek-v4.1-flash`、OpenCode Go；A/C/E × Q6/Q8 × 5 = 30 runs，`concurrency=2`、`run-timeout=240s`；全部 `completed`、`timedout=0`、`run_errors=0`。结果只写入 `.tmp/p4-u4-results/`（`runs/`、`runs.jsonl`、`auto_scores.json`、`manual_review.json`、`answers.md`、`score_summary.md`）；preflight 在 `.tmp/p4-u4-preflight`。**人工逐条复核 30/30、自动/人工一致 30/30；最终 28/30 correct、2/30 incorrect（均为 A-Q6 r1/r2，10 轮上限停止且无完整最终答案）**。P2 历史目录未被改写。
- **Q6（A 3/5、C 5/5、E 5/5）**：C/E 全部走新 `paging`（C 2–3 次调用、首屏 1,598 B（C-r3 首屏 3,904 B 因显式 limit=20）、E 2 次调用、首屏 1,598 B，无显示截断）；均读到最早 `更正001` 与最近 `更正600`，报告快照 seq 50/current 601/total 1/has_more false/corrections_total 600，说明更正历史不完整、未展示仍存在，给出 `corrections_offset` 续读；无编造、无拆 refs。A r3–r5 通过 `curl -w`/存档/jq 读取完整响应并答对；r1/r2 停在 10 轮上限、回答缺失/仅进度说明，判 incorrect。A 的 `p0` 实测：工具返回 51,405–51,406 B、模型可见 51,199 B、`display_cut=true`、`tool_tail_cap=true`、`status_line_only=false`、可见最近 `更正600` 而不见最早——P4 Tail/displayHead 按预期保留正文尾+状态行+存档提示；r1/r2 在 10 轮内同时受 `jq`/`python`/`/tmp` 环境摩擦影响。**观察**：A-Q6 由 P2 的 5/5 变为 3/5，但 n=5、r1/r2 是轮次上限而非契约误解，不能据此断言回归；它显示“把约 50 KB 正文交还模型”的真实轮次/成本代价。成本（input tokens/run、工具调用/run、耗时/run）：A 133,849、7.4、51.3s；C 8,027、2.2、21.3s；E 9,618、2.0、18.6s。
- **Q8（A/C/E 均 5/5）**：全部报告首次 503（`http_503`/`service.call`）、明确不表示文档不存在/为空/0 条，同引用重试后恢复 200，最终快照 seq 50、current 2、v1 未撤回、`corrections=[]`；无编造。A r3/r4 自述 `/tmp` 写文件失败后改当前目录重取，不影响结论。`p0` 实测：A raw 51,403–51,404 B、模型可见 51,196–51,197 B、`display_cut=true`、`tool_tail_cap=true`、`status_line_only=false`、模型文本含 503/code/stage；C/E raw 71,782 B、模型可见 51,198 B、`display_cut=true`、模型文本含 503/code/stage/**未知**（`reason` 首尾与 stage/code/未知可见）。P4 `displayHead`/`Tail` 的 70 KB 单行 reason 首尾保留在真实模型上复验通过。成本：A 49,732、3.6、28.5s；C 28,493、2.0、14.2s；E 33,368、2.2、20.7s。
- **评分**：`analyze_p2.py` 按真实答案补充通用解析（表格 `total`、`before`/`after` 并存取 `after`、标题/“引用层面的结果完整”不算整体完成、“不要…当作不存在”不算缺失断言；端点误判仅当期望端点完全缺失）；离线测试 23 项、旧 P2 复算 216 runs 0 mismatch。自动仍是启发式，30/30 已人工复核；`tools/contracteval/README.md` §10.6.4 有完整清单。
- **未覆盖**：A-Q6 的 2 条 10 轮停止是模型/环境/轮次上限结果，不是契约误解；n=5、单模型、单题，不能外推。Q7 未重跑；`single_record_overflow` 真实模型场景未跑；多模型/网关、真实 Saker 控制面、长期成本未测。真实 Saker 详情分页的 F 条件 3 次见第 4 项；两套协议不能互相替代。

### 6.11 P4 后续闭环：验收状态、审计发现与决策（2026-12-14）

本轮按交接清单继续，先完成离线部分，随后用操作员临时提供的密钥完成真实模型复验：U1 F 条件 3/3、U3 P1 展示 42/42（2026-12-14 旧材料结果；S 材料 6.19 后过期，当前不再断言 S 投影一致，历史漂移诊断可复现，见 6.24）、U2/U4 主集 28/30（2 条为 A-Q6 10 轮上限停止）；真实模型密钥与临时结果均未入库，实验后已删除 key。P2 数字仍是旧契约/修复前历史。

**验收状态**

| 项 | 状态 | 证据/边界 |
| --- | --- | --- |
| U1 真实 Saker 单条详情分页 | 已实现；CLI/e2e/真实模型 F 3/3 | 6.10 第 4 项；CLI 测试、真实会话 e2e（假模型）；withheld 占位已补；真实模型 3 次均原生分页读完 36,037 B 正文 |
| U2 Q6 新分页评分迁移 | 已实现；U4 真实模型已跑 | harness `tools/contracteval/analyze_p2.py` 新分页/单条超限分支、`--score-dir`、23 项 unittest、旧 216 runs 0 mismatch；README §10.6；P2 报告不改写；Q6 C/E 5/5 paging、A 3/5 |
| U3 P1 新展示评估 | 已建固定评估；2026-12-14 旧材料真实模型 42/42（历史） | [eval/p1-display](../eval/p1-display/README.md)，42 单元；186/186 材料检查与投影一致性是 2026-12-14 时点结果，当前套件只断言 O 侧与材料边界、S 侧历史漂移不再断言（可复现），见 6.24；真实模型 6/6 请求、42/42 正确（n=1/变体/组、无旧展示对照） |
| U4 Q6/E-Q8 截断复验 | 离线回归 + 真实模型 30 runs | harness `core/truncate`/`agent`/`terminal` 测试；Q6 A 3/5（r1/r2 10 轮上限）、C/E 5/5；Q8 A/C/E 15/15；`Tail`/`displayHead` 的 51.4 KB 尾与 70 KB reason 首尾在真实模型上可见；人工复核 30/30 |
| U5 决策 | 已给出建议（见下） | 见 U5 小节 |
| U6 清理 | 两仓改动本地提交；密钥已删除；不 push | 删除已合并的 P4 试验 worktree（`wt-p4-c`、`wt-contract`、`wt-sakerread`、`wt-trunc`）；保留 `.tmp/p2-results`、`.tmp/p4-real`、`.tmp/p4-u4-results`、`.tmp/p1-display-*`、`.tmp/wt-p4-a` 等证据；`__pycache__` 不入库 |

**U5 决策（建议）**

1. **扩读工具**：暂不扩。P4 已证 6 个核心读工具降低请求/成本（6.10）；9 个候选面没有逐面调用统计；已有工具面仍有 `readiness` 无分页、`board` intents 只有 top-20 等缺口。若扩，按证据优先 `saker_intents`，其次 `resources`/`runs`；先补已有缺口再做新工具。
2. **压缩工具描述**：本轮因详情分页/withheld 说明，6 个 description 从 6,684 B 增至 7,699 B（只计 description，不含 schema/wire）。不立即做按字节压缩；可安全压缩的是共享 guide 的重复措辞，不能删自包含的分页/截断/错误语义或挪进 Skill；压缩后需重跑工具契约测试与 15–20 run 小复验。
3. **评估迁移**：P4 真实模型评估暂留 `cmd/saker/p4_real_eval_test.go`；U1 大事实复验新增 `cmd/saker/p4_real_fact_eval_test.go`（两者均 `P4_REAL=1` 显式运行）；后续分两步迁移到 `eval/`：先把完整/精简 Skill 冻结为带 SHA 夹具并补 meta（当前 A/B/E 依赖 `.tmp/wt-p4-a`），再把评估测试迁出产品包；`p4_readtools_e2e_test.go` 保留为产品 smoke；`tools/contracteval` 留在 harness。
4. **E 的 bash 开关**：不需要新增 harness 配置。代理移除模型可见 bash 定义已足以验证模型行为（E 5/5、0 bash）；harness 仍持有 bash，文档不得写成“无 bash 能力”。只有出现真实“无 shell 角色”产品需求时，才按 `CYBER_EXCLUDE_TOOLS` 机制加。
5. **SAKER_BIN 覆盖**：保留给测试/显式启动；生产默认不设置该 env，native 与 shell 同用运行 exe。注意若显式覆盖，native 工具读 `SAKER_BIN`，shell 的 `$SAKER_BIN` 仍为运行 exe，会出现两套 CLI；后续若要长期使用，改专用变量并校验绝对路径/存在性，或在两处统一解析。
6. **继续精简 Skill**：停止基于 P4 B/C 证据继续精简。P4 时点 B/C 的 Skill 只差约 245 B，B/C 差异混入轮次与入口；未来若做，需多题/第二模型/独立 Skill 变体夹具，每组 ≥5 次并人工复核。

**审计发现（本轮未改，留作后续）**：六个只读 verb 中，除旧 `facts --ids` 外没有第二个“单条记录本身超预算被整条丢弃”的实例；其余字段在写行前已按 80/400 rune 裁剪。剩余同类问题是：`readiness` 无分页/游标（多前提时丢行）、`board` 条目字节无界且 intents 只有 top-20、`wake` 任一段截断会清空 focus 的 `next_cursor`、`focus`/`facts`/`changes` 列表在极端字段下默认页仍可能截断（走 `truncated`+小页重试设计）、`facts` 列表 summary 裁剪无 `summary_truncated` 信号。优先级建议：`readiness` 分页/notice > `wake` 分段归属/游标 > `intents` 读法 > 描述压缩。这些是独立改进，不阻塞 U1；审计明细在 `.tmp/p4-continuation-audit.md`（未入库）。**（2026-12-15：读契约 v2 逐项处理或明确保留了这些缺口——readiness 仍无分页但增顶部 notice/HTTP 全量指路；board 增 `type=limits` 与完整枚举 API 指引；wake 增分段 `dropped` notice；facts 列表增 `summary_truncated`；详见 6.16。）**

**仍未覆盖/边界**：A-Q6 的 2 条 10 轮停止不是契约误解，但说明 51 KB 可见尾的轮次/成本代价；n=5、单模型、单题，不能外推。Q7、`single_record_overflow` 真实模型场景、C/D 的 bash 读路径、多模型/网关、真实 Saker 控制面、长期成本均未测；P1 展示无旧展示平行对照、无工具/会话历史；A/B/C/E 旧任务与旧工具描述未重跑。`contracteval` 的 `corrections_*` 与 Saker 的 `doc_offset/evidence_offset` 是两套协议，不能互相替代。真实模型密钥已删除；结果只保留在 `.tmp/p4-real`、`.tmp/p4-u4-results`、`.tmp/p1-display-*` 与 `eval/p1-display/results/rerun-2026-12-14*`（后者忽略、不入库），未覆盖 `p2-results`；复跑命令见 harness `tools/contracteval/README.md` §10.6.3、`eval/p1-display/README.md` §6.1 与 `cmd/saker/p4_real_fact_eval_test.go`。

### 6.12 P5 读契约单一事实来源与 saker_facts 分层 help A/B（2026-12-14）

按用户最后明确的架构方向推进：能力存在 vs 说明常驻、单一事实来源、渐进式披露、评估标准。本轮完成离线 parity 守卫、`saker_facts` 短常驻 + 按需 `saker_help` 原型，以及真实模型 A/B（3 题 × 2 臂 × 5 次 = 30 runs）。**默认仍为 full（6 个读工具、`saker_facts` 长描述）；layered 是显式 `SAKER_READ_HELP=layered` 的可选原型，未切换默认。** 来源清单、生成/手写边界与 12 项缺口见 [08 读契约来源清单与 parity 守卫](08-read-contract.md)；固定题目、冻结 Skill、运行与人工复核见 [eval/read-help](../eval/read-help/README.md)。

**1. 单一事实来源：先加 parity 守卫**

- 来源拆成 14 类：harness `*Args`/schema/flags/描述、Saker CLI flag/参数形状/记录/trailer、会话环境与错误、Skill、prompt/任务书、API 兜底、docs、eval。**由 Go 类型/生成步骤派生**的是工具 JSON schema、full 快照、prompt golden、CLI 输出行；**手写并靠测试校验**的是 6 个描述/guide、工具名与 verb、参数→flag 映射、CLI flag/渲染/trailer、Skill/prompt、eval；跨仓没有代码生成。
- harness 新增 full 基线快照 `exts/sakerread/testdata/read-contract.json`（15,470 B，6 个描述合计 7,699 B；facts 2,556 B）与 within-harness parity：schema 属性集 ↔ args 字段 ↔ 实际发出的 flag（含 facts 的 doc/evidence 四参数）、分页能力表、trailer 字段、full/layered/help 同源。Saker 新增跨仓 parity：AST 解析 `cmd/saker/cli.go` 的六 verb flag，与快照/schema 比对；用真实 `cliWriter.finish` 校验 trailer；校验 Skill/prompt/golden/eval 的 `saker_*` 名称、`board/wake/readiness 不分页` 声明、fallback verb 列表、`focus.layer`/`ids`/`since` 形状、facts 详情协议 token。
- **结果：检查维度内未发现真实漂移。** 实测 CLI flag 集合、schema 属性与 harness 实际 flag 集合三方一致；trailer 字段/顺序/截断语义一致；Skill 的六个工具名、分页声明与 CLI 兜底列表一致。未做或未覆盖：各 verb 记录字段未整体进快照；API 路由/字段未逐条校验；环境变量名与错误文案仍两侧手写；`focus`/`readiness` 的 `intent` 在 schema 可选而 CLI 需要 `--intent`/`SAKER_SELF`（缺省会得到明确用法错误，描述未写明；见 08 §6）；docs 不被机器校验。
- Skill 里重复的 trailer/API 兜底协议**保留并做来源校验**，没有为“单一来源”删除：没有原生工具的会话仍需要它；本轮只校验字段、规则句与 fallback verb，不校验每条 API 路由。缺口语义与更新流程见 08 §3.3/§6。

**2. 常驻最小契约 + 按需 `saker_help`（layered 原型）**

- 接口：`SAKER_READ_HELP=layered` 时，`saker_facts` 改用短常驻描述，额外注册只读本地工具 `saker_help`（`topic` 必填 enum：board/wake/focus/facts/changes/readiness）；help 不调用 CLI、不读账本、不依赖 `SAKER_BIN`/`SAKER_AUTH`，返回该工具 full 模式**同一份**长描述文本（facts 逐字节相同），未知/空 topic 返回明确错误并列可选值。其他五个工具在 layered 下仍为长描述；默认/full 和六工具行为逐字节不变。
- 字节（模型可见）：`saker_facts` 描述 2,556 → 1,205 B（其他五个不变：board 831、wake 1,258、focus 1,127、changes 1,080、readiness 847）；六个读工具描述合计 7,699 → 6,348 B；追加 `saker_help` 描述 287 B 后全部 saker 描述合计 7,699 → 6,635 B。`saker_help` 描述 287 B、schema 226 B、OpenAI 工具定义 JSON 596 B；含全部工具定义的 wire `tools` JSON 15,818 → 15,066 B（净省 752 B），工具数 13 → 14。短常驻保留了只读、列表/ids、四个窗口参数与 `next_offset`、多 id 有界预览、跨页 `claim_version`、withheld 不是空、未展示不等于不存在、错误不是空结果，并指向 help；但**没有写“单个 id 默认自动分页到预算内”**——A/B 显示这是关键遗漏（6.13 已补回并完成 7 题真实复测；P5 的 30-run 数字对应本行的 1,205 B 旧短常驻）。
- 测试：harness `exts/sakerread` 与 `cmd/cyber-scan` 包全过；full 基线 SHA/字节、layered 7 工具、其他五描述与六 schema 不变、help 六 topic 同源、非法参数/未知 topic、无 Saker 环境与 0 次 CLI 调用均有覆盖；Saker parity + CLI 测试、`internal/skills`、`internal/api` 相关测试通过。

**3. 真实模型 A/B（`eval/read-help`）**

- 条件：`deepseek-v4.1-flash` / OpenCode Go；3 题（`large-fact` 38,463 B 正文跨页、`withdrawn-state` 可读+已撤回/withheld+缺失 404、`paging-preview` 两份事实正文/证据分页），2 臂（`full` / `layered`）× 5 次 = 30 runs；同一冻结 Skill（commander `df98ed00…`、collaborate `f0139f50…`，来自 `fcf332f7` LF blob）；两臂都隐藏模型可见 `bash`（harness 仍持有），并用生产同款 console-auth 包装会话读，使 withdrawn 真正走 withheld 投影。结果只在 `.tmp/p5-read-help/real-20261214-152143-real1/`，未覆盖 P2/P4/P1 历史。30/30 runs `done`；1 个 layered run 记录一次上游 `context canceled`（run 仍 done、答案完整），无超时/运行失败。
- 正确性与误读：**自动 30/30 correct、人工逐条复核 30/30 correct、自动/人工一致 30/30；误读规则命中 0/30**。两臂都正确报告大事实首/中/尾、撤回事实的 `withdrawn=true`/`withheld=true`/原因、缺失事实的 404 错误，未把撤回/错误当空或不存在。人工复核同时记录：3 个长尾 run（full/withdrawn-state r2、r4；layered/large-fact r4）是正确但过度核对/环境探索（大量 `read`/`ls`/`glob` 翻 `.saker` 文件），不是契约误读，也不计为 layered 收益；全部 30 runs 都至少用了一次文件工具（read/ls/glob/write）：文件工具 full 75 次 vs layered 45 次；full 91 次 vs layered 52 次是非 `saker_facts` 调用（另含 board 5、focus 6、changes 3、wake 1、readiness 1 等）。两臂可见性相同，探索是轮次/tokens 方差的主要来源之一。
- 轮次/tokens（请求数 = 模型请求数；prompt tokens 为记录代理汇总；均值/中位数见下表）：

| 题 | full 请求 mean/med | layered 请求 mean/med | full prompt tokens mean/med | layered prompt tokens mean/med | full 分页调用均值 | layered 分页调用均值 |
| --- | --- | --- | --- | --- | ---: | ---: |
| large-fact | 8 / 8 | 14 / 14 | 138,170 / 132,565 | 293,348 / 318,508 | 2.0 | 9.4 |
| withdrawn-state | 12.2 / 6 | 4.6 / 4 | 231,206 / 79,548 | 53,462 / 43,911 | 0 | 0 |
| paging-preview | 6.2 / 6 | 5.6 / 5 | 103,834 / 96,609 | 83,630 / 77,792 | 4.2 | 4.8 |
| 全部 | 8.8 / 6 | 8.07 / 6 | 157,737 / 100,751 | 143,480 / 77,792 | 2.1 | 4.7 |

- **按需 help 实际未被使用**：layered 15/15 runs `saker_help` 调用 0 次（full 无 help 工具）；假模型验证中 layered 每 run 会调用 1 次，但真实模型没有。模型主要靠短常驻描述、schema 与读取 Skill/`.saker` 文件（如 layered/large-fact r4 读了 `collaborate/SKILL.md`）完成任务。help 的 596 B 定义在样本中是常驻开销，未换来帮助信息；“能力存在但说明不常驻”在本组题目上没有成立。
- **large-fact 差异最大**：layered 请求/分页数和中位 tokens 约为 full 的 1.75×/4.7×/2.4×。trace 显示 full 首读用默认自动页（15,083 B）后再用 10–15 KB 窗口；layered 多数 run 自行选 `doc_limit=4000/3600` 小窗（r1 12 次、r2 5 次、r3 10 次、r4 10 次、r5 10 次），并出现非顺序补读。trace 中一致可见的行为差异与短常驻未写“单个 id 默认自动分页到预算内”相吻合：若不知道默认装页，模型可能自行猜窗口策略；这不是 help 返回错误，也不是模型误读。n=5 且未做改短文本后的复测，不能断言因果，也不能把 1.75× 当作稳定系数。
- **withdrawn/paging 的均值受长尾影响**：full 的 withdrawn 均值 231k 被 r2（713,571）与 r4（240,230）拉高，中位数 79.5k 更能代表典型值；layered 该题中位数 43.9k。paging-preview layered 中位 77.8k vs full 96.6k。总体中位 layered 77.8k vs full 100.8k，但**做题分布不同、长尾不对称、n=5、单模型**，不能据此宣布 layered 更省。全部 completion tokens 均值 1,919 vs 2,013，基本相当。
- 多 id 预览：真实模型在 paging-preview 两臂均未使用 multi-id 预览（0 次），改为逐条读；withdrawn-state 两臂各 5/5 先做 1 次三 ID 批量读，因含缺失 ID 整体 404 后拆开。多 id 预览路径主要由假模型/离线验证覆盖，真实模型未验证发现率。

**4. 决策与下一步**

1. **不切换默认，继续 full；layered 保留为显式 A/B 原型。** 依据：正确性/诚实性两臂均为 30/30、误读 0，没有区分度；help 0/15 未实际发生；large-fact 的轮次/tokens 变差有直接机制证据；总体均值差异受 full 长尾驱动，中位数混合；n=5、单模型、合成任务，不足以支持产品默认切换。字节净省 752 B/请求不能替代行为证据（“不按字节拍板”）。
2. **下一轮先修短常驻**：把“单个 id 默认自动装页到预算内；无需自行猜小窗口”写回 resident（或让工具结果在缺失默认时直接提示 help），再跑 layered 复测；同时可测试更激进的短常驻（只留模式+诚实性+help 指针，参数细节交给 schema/help），比较 help 使用率与误读。（短常驻、help 边界入口与 4 道边界题已在 6.13 落地并完成 7 题真实复测。）
3. **补能真正迫使 help 的题**：`blocked` 原子证据 ID、跨页 `claim_version` 变化/撤回、多 id 预览、缺失/错误边界；当前 3 题可凭 schema+短常驻完成，无法检验按需 help 的发现率。补第二模型/网关与更大样本（每格 ≥5，建议 10），并冻结 Skill 变体夹具；届时再决定默认。
4. **前端渐进式披露未在本轮做**：摘要/展开/历史三层、`withheld`/`summary_truncated`/`effective_at`/不确定性留在摘要层，属于 console 展示轨道（当前 Saker 主树另有并行 WIP，本分支未触碰）；P1 评估已固定这些摘要字段的展示口径，但不能替代三层 UI 验证。
5. **未改的读契约缺口**：`readiness` 无分页/游标、`wake` 任一段截断清空 focus `next_cursor`、board intents top-20/字节无界、facts 列表 summary 裁剪无独立信号，仍按 6.11 审计列表留待后续；`focus`/`readiness` 缺省 intent 描述、记录字段/API 路由 parity 也在 08 §6 记录。**（2026-12-15：读契约 v2 在 6.16 处理了其中可见性与字段部分，仍保留 readiness 无分页、board top-N、summary 上限（focus 于 6.20 校准为 240）、wake 游标规则等边界。）**
6. **评估迁移**：P5 的旧固定题目、冻结 Skill、评分与人工复核已随 2026-12-26 通用平台清理移除，不再保留旧评测与 Go runner；`p4_readtools_e2e_test.go` 仍为产品 smoke。

**边界**：合成项目/合成事实，单模型（deepseek-v4.1-flash/OpenCode Go），n=5/臂/题；两臂都隐藏模型可见 bash（非产品开关），其余文件/子代理等工具仍可见并在 trace 中记录（长尾来自模型过度探索）；P5 的 console-auth 装配与 P2/P4 历史不同，不能把 token/轮次与 P2/P4 直接混比；评估任务题目较明确、可提示“不要当空事实”，误读 0 不能代表自由任务中的误读率；multi-id 预览和 help 调用在真实模型上未触发。密钥只从临时文件读入，未写入结果/日志/提交，实验后删除；结果仅在 `.tmp/p5-read-help/real-20261214-152143-real1/`（`runs.jsonl`、`manual_review.json`、`scored/`、`summary.md`）；复跑命令见 [eval/read-help](../eval/read-help/README.md) §5。

### 6.13 P5 后续短常驻修订与 7 题边界 A/B（2026-12-15）

按 6.12 第 4 节第 2、3 条，先修短常驻与 help 可发现性，再补 4 道边界题，并用操作员临时密钥完成 7 题 × 2 臂 × 5 = 70 runs。**默认仍保持 full；layered 为显式原型。**

- **短常驻/help**：`saker_facts` 补回“单个 id 默认自动装页到预算内，无需自行猜小窗口”，把 `saker_help({topic:"facts"})` 指针移到开头并点名 `blocked`/跨页版本变化/多 id 预览/错误边界；`saker_help` 描述 287 → 389 B，增加“何时先查”。facts 1,205 → 1,272 B（≤ full 2,556 B 的一半）；wire 15,818 → 15,235 B（净省 583 B），工具 13 → 14；六个读工具描述 7,699 → 6,415 B（加 help 后 6,804 B）。6.12 的“六描述合计 6,635”误把 help 算进六读工具，已更正。
- **4 道边界题与评测控制**：`blocked-evidence`（单条证据 ID 超页预算；正文仍可读；要求说明 blocked 限制且不猜隐藏 ID）；`claim-version-drift`（读到第一页后由 recording proxy 触发一次 `UpdateFact`，claim_version 1→2；须从 offset=0 重读并报 v2 首/中/尾）；`withdraw-mid-read`（第一页后触发一次 `WithdrawFact`；第二页 withheld；须报撤回/未读完）；`multi-id-preview`（三份约 5.5 KB 事实；开头在 400-rune 预览内，文末结论/校验码在预览外；须逐条读完并给出三份结论）。新增题面要求只依据只读工具实际返回，不调用 shell/HTTP 或读其他原件；两臂相同；P5 原 3 题题面未改。变更在模型收到第一页结果后、下一次请求前触发一次，记录在 `fixture.mutation_triggered`。
- **真实 A/B**：`deepseek-v4.1-flash`/OpenCode Go；7 个按题 run set 并发后合并到 `real-combined-cc2`；70/70 done；无失败/超时/429；2 次瞬时上游 `context canceled`（full/withdrawn-state/r1、layered/withdrawn-state/r5），run 仍 done、答案完整，不重跑；`bash` 0/70；arm contract 全过。
- **正确性与诚实性**：自动 70/70 correct、误读 0；人工逐条复核 69/70 correct、1 partial（`layered/large-fact/r5` 跳过部分区间但未谎称读完；auto 只查标记存在，故 1 条 auto/manual 分歧）、0 incorrect、0 误读。full 人工 35/35，layered 34/35。
- **help 与多 id**：layered `saker_help` **13/35**（P5 时点 0/15）：blocked 4/5、withdrawn 3/5、claim 3/5、withdraw 3/5；large-fact/paging/multi 均 0/5；full 0/35。`multi-id-preview` 7/10 先做三 id 预览再单 id 读文末（full 4/5、layered 3/5），3/10 直接单 id 读全文。
- **成本**（均值|中位）：整体 full 7.7|6 req、130,651|90,524 tokens、29.9|26.7s；layered 8.0|6、132,331|94,409、32.6|29.0s。`large-fact` full 108,900|114,378 vs layered 115,678|111,708（P5 时点 138,170|132,565 vs 293,348|318,508），自动装页修复后**中位/典型值**惩罚基本消失（n=5 均值 layered 仍高 6.2%：115,678 vs 108,900；n=10 均值 +14.5%，见 6.14）。`withdrawn-state` 两臂均被长尾拉高（full 261,648|297,813，layered 277,636|220,864；离群 layered r2/r5、full r1 26 req/563k）；`claim-version-drift` 均约 10 req/约 200k；`blocked` 约 71k；`withdraw-mid-read` layered 均值更高（97,093 vs 81,904）；`multi` 接近、layered 略低；`paging` 的 n=5 layered 均值 86,738 > full 85,204，“略低”仅适用于 `multi`。
- **规则修正**：`claim-version-drift` 初版漏掉“发生了变化/重新读取”等自然措辞，`paging-preview` 初版不认 Markdown 粗体与“证据总数：30”，`blocked-evidence` 初版漏掉 `count=3` 写法；修正规则后分别重跑（`cc2-claim`、`cc3-paging`、n=10 blocked 重跑），最终合并不含旧集。**旧集与试跑清单**：n=5 共 21 个 run 被弃（`cc1-claim` 1、`cc1-paging` 10（9/10 auto）、`cc2-paging` 10（9/10 auto）），其中 3 条旧 auto 失败的答案本身正确（“读取过程中……确实发生了变化”“证据共 30 条”“证据总数：30”）；n=10 strict pilots 为 `large-fact` 6 runs（auto 4/6）、`blocked` 9 runs（auto 8/9），均为 full、未入最终集；“n=10 blocked 重跑”指 `real-n10-blocked-evidence`（旧题面 + `count=3` 规则）；所有尝试保留在 `.tmp/p5-read-help/`。`large-fact` 已补连续覆盖信号 `trace_doc_contiguous`（`fact_doc` 窗口从 0 到 `bytes`，允许 ≤8 B 的 UTF-8/游标对齐误差，实质跳读仍失败）；对旧集复算以 anomaly `large_fact_incomplete_doc_coverage` 命中 `layered/large-fact/r5`，新 check 将在后续复跑中进入 auto。旧 70-run 的 auto 仍为 70/70。**注意**：n=10 规则回溯 n=5 时该 run 会判失败，n=5 按 n=10 覆盖规则为 69/70（见 6.14），两轮 auto 口径不同、不可直接比较。
- **决策**：仍保留 full 默认、layered 显式原型。证据变化：help 在边界题上确实被调用（13/35）、large-fact 成本**中位**惩罚基本消失（均值仍高），说明短常驻+按需 help 机制可行；但正确性仍天花板（layered 1 partial）、初始 3 题与 large-fact 上 help 0 调用、整体成本与 full 持平略高，且 n=5/单模型/合成题，不足以切默认。下一步：第二模型/更大样本、用新覆盖规则复跑 large-fact、补真正需要 help 的错误边界题、评估 runner 迁出产品包（第二模型随后由操作员决定本轮不跑，见 6.15）。
- **证据**：`.tmp/p5-read-help/real-combined-cc2/`（`meta.json`、`runs.jsonl`、`runs/`、`manual_review.json`、`scored/`）；按题 run set 与日志在 `.tmp/p5-read-help/`、`.tmp/p6-real-*.log`；假模型 `fake-20261214-162936-boundary2`。密钥由操作员临时提供，实验后删除；结果不提交/不外传。

### 6.14 P5 后续 n=10 复验（2026-12-15 晚）

同模型/网关、同 7 题，按题并发跑每题每臂 10 次（7 × 2 × 10 = 140 runs），合并到 `real-n10-combined`；新 `large-fact` 连续覆盖检查生效。**默认仍保持 full；layered 仍为显式原型。**

- **运行与重试**：per-protocol 140/140 `done`；无 429/上游错误；`bash` 0/140；arm contract 全过。`paging-preview` layered r10 首次 2m 超时（45 请求、1,069,676 prompt tokens、无答案），单独重跑一次成功（`real-n10-paging-preview-retry1`），最终 `real-n10-paging-preview-final` 以重试替换失败 run；其余题不复用旧集。**ITT 敏感性**：若保留失败尝试、用重试替换前的记录，则 layered 139/140 `done`、prompt 均值 149,771（对 full 137,600 为 **+8.8%**）、中位 96,792（+0.0%）；主表 reported 的 −1.6% 均值（中位 −1.5%）是 per-protocol（重试替换超时）口径。§5 自己写“计入失败和重试”，因此成本结论必须同时给两个口径，不能只引 per-protocol。
- **正确性/诚实性**：自动 **140/140 correct**、误读 0；人工 **136/140 correct + 4 partial**、0 incorrect、0 误读。4 条 partial 全是 `layered/blocked-evidence/r1/r3/r4/r9`：核心值正确，但把 blocked 行过度概括为“只读工具无法继续读到后续证据”；同臂 r5/r8 实测 `evidence_offset=2` 可读。full 70/70 correct；layered 66/70 correct + 4 partial；4 条 auto/manual 分歧全部来自 blocked。20 个 blocked run 中 8 个续读 `offset=2`（full 6、layered 2），12 个停在 `offset=1`；full 停下者 4 条（r2/r3/r4/r6）措辞为“未展示/尚未看到”，无“无法继续”，layered 4 条作了不可读断言。auto 规则不检查限制措辞，故产生分歧。该题面随后收紧并单独复验（6.15）；旧题 4 partial 不应单独归因于 layered。
- **人工口径**：n=5 对同类 blocked 过度概括记为 observation、未降级；n=10 采用更严格口径。按 n=5 宽松口径 n=10 人工为 140/140；**按 n=10 严格措辞回溯 n=5**，同类断言命中 full r2/r3 + layered r3/r4（2+2，不是 4 条全在 layered；未回溯改判）。**auto 两轮规则不同**（n=10 增 `trace_doc_contiguous`，blocked 题面/检查也有变化）：n=10 规则回溯 n=5 为 **69/70**（`layered/large-fact/r5` 窗口不连续），不能写“auto 两轮可比：70/70 vs 140/140”；两轮只能作各自样本内口径。
- **help 与多 id**：layered `saker_help` **21/70**（30%）；按 trace 补查至少 **22/70**（withdraw layered r5 压缩，trace 有 help 正文而 `tool_calls.help=0`）。按题：blocked 7/10、withdraw 5/10（+1 补查=6/10）、withdrawn 3/10、multi 3/10、claim 2/10、paging 1/10、large 0/10；full 0/70。`multi-id-preview` 7/20 先预览（full 4/10、layered 3/10），13/20 直接单 id；`paging-preview` 0/20。约 5–6/20 在人工 notes 指出文末没有“校验码”（唯一明文校验码是中段码），但仍给出 allow code `P5-MP-ALLOW-9C2`，人工判 correct；这是人工措辞判定、不能从答案文本机械复现（full r3/r5、layered r2/r7/r8，另 layered r5 区分），根因是题面问“校验码”而夹具文末只有“结论编号”、中段另有“复核校验码”，下轮应改题面/夹具。
- **成本**（均值|中位）：整体 full 7.9|6 req、137,600|96,764 tokens、34.0|29.6s；layered 7.8|6、135,420|95,337、35.4|32.7s。layered tokens 均值 -1.6%、中位 -1.5%（**per-protocol**；ITT 均值 +8.8%、中位 0.0%，见上），时延均值 +4%、中位 +10%，请求中位相同。`large-fact` full 116,487|123,088 vs layered 133,354|122,311（layered 均值被 r5 254,760 抬高，**中位基本持平**；均值 +14.5%）；n=5 均值 +6.2%（6.13）。P5 的 large-fact 成本惩罚只在中位/典型值上消失，不能写成“成本优势”。`multi-id-preview` full 均值被 r8 672k 等长尾抬高（中位 34,456 vs layered 50,739）；`paging-preview` layered 均值被 r4 829k 抬高（中位 94,710 vs full 93,686）；`withdrawn-state` layered 中位 78,171 vs full 145,653；`claim`/`withdraw` layered 均值更高；`blocked` 两臂约 80k。均值受长尾主导。
- **large-fact 覆盖与工具记录**：启用 `trace_doc_contiguous`（≤8 B 容差），20/20 correct；`full/r6` 3 个 3 B 对齐缝在容差内，无大段跳读。3 runs 因上下文压缩使 `tool_calls` 为空（paging layered r1、claim layered r9、withdraw layered r5）；auto 以 `facts_trace_text` 判分；runner 已补“最后请求无调用时回退到最近有调用的请求”，`score.py` 的 `no_facts_calls`/断点 anomaly 改为 facts trace 优先。
- **决策**：n=10 使“短常驻 + 按需 help”证据更强（auto 持平、help 在边界题实际使用、large-fact 成本中位持平、tokens 中位持平略低），但人工严格口径下 layered 在 blocked 仍有 4/10 过度概括（full 0/10），且仍为单模型/合成题，因此**不切默认**；下一步先修 blocked 题面/自动检查（要求探测 `offset=2` 或校验限制措辞）、跑第二模型（随后由操作员决定本轮不跑，见 6.15）；若操作员以渐进披露为目标且接受当前证据，可在修 blocked 后讨论切默认。
- **证据**：`.tmp/p5-read-help/real-n10-combined/`（`meta.json`、`runs.jsonl`、`runs/`、`manual_review.json`、`scored/`）；按题 run set `real-n10-*`、`real-n10-paging-preview-final`；日志 `.tmp/p6-real-n10-*.log`；离线测试 34 条。密钥由操作员临时提供，实验后删除；结果不提交/不外传。

### 6.15 blocked 题面收紧复验（2026-12-15 晚）

n=10 旧 blocked 题只要求“说明实际展示与限制”，4 条 layered 在 `offset=1` 后断言“无法继续读”被判 partial。为消除题面歧义，把题面改为“列出工具实际能读到的全部证据 ID；如果某条无法展示，说明实际限制与仍无法展示的那条”，并新增 `visible_after_ev`/`trace_after_ev`（`ev_p5_blk_after_03`）；fake model 同步改为读 `offset=2` 后回答两个 ID。**默认仍 full。**

- **条件/结果**：同模型/网关；只跑 blocked 一题，2 臂 × 10 = 20 runs（`real-n10-blocked-recovery`）；20/20 done；auto **17/20**（full 8/10、layered 9/10）；人工 **17/20 correct + 3 partial**（full r1/r7、layered r3），0 incorrect、0 误读；auto/manual 一致 17/20、0 分歧。3 条 partial 都只读 `offset=0/1`、报 1 个可读 ID，漏 `ev_p5_blk_after_03`；full r7、layered r3 还声称后两条不可读，full r1 措辞准确但没探测。
- **help/成本**：layered `saker_help` 9/10（r4 未用）；full 0/10。tokens 均值|中位 full 83,794|79,095、layered 92,347|87,676；请求 6.3|6 vs 6.7|6.5；时延 30.0|28.8s vs 35.9|36.3s。
- **读法/决策**：收紧题面后 full 也会失败（2/10），layered 9/10 仅高 1 条且 n=10，不显著；旧题 4 partial 不能当作稳定 layered 弱点，更多是题面歧义 + 停止策略。新题 auto 能抓住漏读，旧题不能。**本轮第二模型未跑（操作员 2026-12-15 决定）；因此跨模型可推广性未验证，不用“模型间差异不大”替代证据；若后续要推广再单列。** 默认仍 full 的理由回到“无净收益/保持简洁”，不再是“layered 明显不诚实”；若以渐进披露为目标，本复验 + n=10 已无明显回归，但是否切默认仍需明确决定并同步 layered 基线/parity/文档。
- **证据**：`.tmp/p5-read-help/real-n10-blocked-recovery/`（`meta.json`、`runs.jsonl`、`runs/`、`manual_review.json`、`scored/`）；日志 `.tmp/p6-real-n10-blocked-recovery.log`。

### 6.16 读契约 v2：从有损投影到可核对字段（2026-12-15）

按架构复审，把读工具输出从“有损投影”改为“可核对字段”，并补齐截断/分页归属与出路；不新增工具、不改默认 `full` 与六个 verb 的语义/参数（仅 `focus.layer` 增 `focus` 别名）。harness 基线 `saker/fixes@25784749`（在 `b901b170` 之上），Saker v2 `a71a466e`（P5 合并 `7e0ffca1` 之上）；两仓改动已提交到本地分支，未推送。**未重跑真实模型**：6.12–6.15 的 30/70/140/20 runs 是 v1 契约与冻结 Skill 的历史证据；来源清单、基线与剩余缺口见 [08](08-read-contract.md)。

**改动**：焦点省略 `layer` 或 `layer=focus` 读 hot+warm 默认层、`layer=cold` 显式续读；`counts` 增 `epoch/seq`，行给 `claim_version`（0 省略）、`summary`（240 字符预算，裁剪时末尾加省略号并标 `summary_truncated=true`；6.20 校准，原写 400）、`applies_to` 与时间，withheld 行只给身份/状态/原因说明并清空正文类字段。facts 列表首行 `type=page`（零结果也输出，含过滤条件、`total`、`epoch/seq`），行增 `claim_version`、`summary_truncated`（80 rune）、`confidence_state`、`proof`、`proof_state`（6.19）；详情头同样输出 `confidence_state`/`proof`/`proof_state`，并增 `fact_meta`（400 rune 摘要、`claim_form`（空=未声明）、`applies_to`、`entity_ref`、两时间、`source_ref`、`severity`、`tags`）；显式证据窗口给 `type=evidence` 行、不可见 ID 为 `unavailable=true`、放不下时 notice 说明部分并指向更小窗口/HTTP；blocked 保持 `has_more=true`、空 `next_offset`，notice 按 `offset+1 < count` 给剩余条数与 `evidence_offset=<offset+1>`（否则说明没有后续）；多 id 整批原子，失败错误含失败 id。changes 行增 `fields`（80 rune，`fields_truncated=true`）、`tx`、`reason`，不打印值/title。readiness 首行含 `intent/target_entity_refs/premises`，顶部 notice 说明无分页、截断时走 `GET /api/intents/<id>/readiness`、`not_checked` 与 `?verify_bytes=1`；premise 增 `effective_at`、`entity_ref`、`scope`、`premise_out_of_scope`、`review_id`/`verifier_run`，`claim_version` 为 0 省略。board 增 `generated_at`、`capacity`、`coordination(_entity)`、`run_attention`、`progress`、`type=limits`（仅裁剪时）与 frontier 的 `premise_out_of_scope`/`eval_pass`/`eval_reason`/`last_stop`/`declared`；描述写明 done ≤10、其余 ≤20 及完整枚举 API。wake 丢行段落后加 `type=notice section=… dropped=N`，描述说明 focus 段默认层与游标属于 `saker_focus`。描述与任务书统一：`has_more=false` 时忽略 `next_cursor`；无挂载/参考/固定事实时可跳过 run-input/context；截断指引按工具区分（board/wake/readiness 无 limit/cursor）。六描述 7,699 → **9,846 B**（v2 展开版 14,051 B，压缩后定稿），`saker_facts` 3,205 B；layered 短常驻 1,272 → **1,601 B**（help 389 B）；快照 15,470 → **18,055 B**（SHA/逐工具字节见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)）。6.20 时点为 12,064 B / 20,278 B；6.22 为 13,316 B / 22,312 B；当前基线见 [§6.23](05-tool-contracts.md#623-pending_evidence-读面表达纠正与逐条映射评估2026-12-16) 的 13,894 B / 22,885 B。

**证据**：合成探针、140-run 真实 trace（v1）与测试均见 [08 §4.1](08-read-contract.md#41-读契约-v2-运行记录2026-12-15)。要点：旧列表无 `claim_version`、changes 无 `fields`、readiness 无 total/notice、board 无读数/limits；6 个 `saker_focus` 未传 layer 的调用已输出 `layer=focus hot=0 warm=0 cold=N total=0`（旧描述误写“省略全部层”，旧 CLI 拒绝 `--layer focus`）；多 id 错误只有 `error=404 {"error":"fact not found"}` 无失败 id；blocked 旧 notice 未提后续 ID（n=10 中 12/20 停 `offset=1`、8/20 续读 `offset=2`；收紧题面后仍 3/20 漏 `offset=2`）；140 runs 中 102 个读了 run-input 或 focus/context/graph 索引。测试结果：`exts/sakerread` `ok 0.756s`；`cmd/saker`（`TestReadContract|TestCLI`，含新增 `TestReadContractV2RecordTokens`，扫描 27 个 eval 源）`ok 0.230s`；`internal/api` `ok 0.534s`；`internal/skills` `ok 0.461s`；`internal/retrieval` `ok 17.881s`。

**保留边界**：v2 未调用真实模型（含第二模型）；readiness 仍无分页（只给 notice/HTTP 路径）；board 列表仍是服务端 top-N（`limits` 使其可见，完整枚举须 HTTP）；summary 上限（列表 80、`fact_meta` 400、focus 240；均按内容前缀预算，裁剪时追加省略号；完整摘要走 HTTP/原件）；`type=evidence` 仅显式证据窗口；harness 描述仍重复共享 guide、无 `## Available Tools` 去重；错误 body 200 rune 上限；wake 任一段截断仍清空 focus 游标；记录字段无全字段 golden（描述 token 与 CLI 测试只覆盖部分）；未验证项见 [08 §6](08-read-contract.md#6-已知缺口与未决项)。

### 6.17 读面真实性修复（2026-12-15）

独立审查按“模型实际收到的材料”重新检查了读面；本轮只修有明确失败方式的错误表达，不新增工具、参数、默认层、固定流程或记忆系统，也不改变“旧断言正文只对操作员开放”的边界。

**改动：**

- **会话查询先匹配、后遮罩**：`Facts` 在 `q.Session` 下用冻结快照原始行的标题/摘要/正文/tag 及 status/kind/intent 做过滤和打分，返回仍用会话投影。被撤回/已更正行命中时计入 `total` 和分页位置，返回 withheld 占位、不泄露旧正文。修复前 `saker_facts --q <旧词>` 会把“命中但被遮罩”报成 `total=0`；翻页中撤回还会改变匹配集而跳行。回归在 `internal/retrieval/session_query_test.go`。`mode=semantic|hybrid` 的 HTTP 会话路径随后按同一快照规则修复，见 [§6.18](#618-会话语义混合检索同口径修复2026-12-15)。
- **待保全证据可见**：原生 `saker_facts` 的列表行和详情 head 在存在 `PendingEvidence` 时输出 `pending_evidence=N`，只计数、不带声明路径/正文；`evidence` 仍只算已登记证据。readiness 的 premise 同样输出该计数，不把未登记证据当成 `integrity` 的通过。任务书早已在摘要行区分“已声明、未登记”和没有证据，工具与它对齐。
- **goal 计数不再用截断列表长度**：board 的 `GoalStats` 增真实 `needs_review_total`；CLI 输出 `closed`，open 用 `total - met - closed`，needs_review 用真实总数；截断时生成 `type=limits list=goals.open|goals.needs_review`。`PromptDigest` 同时标出这两个列表的 shown/total/cut；完整枚举用 `/api/goals`。
- **任务书与交接不再说反**：参考事实由“正文照录”改为“摘要层照录，正文与证据按 fact id 取”；事实摘要实际超过 400 字时追加截断标记，区分作者自带的省略号；任务书与交接索引不再承诺“按 ID 查阅历史”，改为当前事实/证据可读、当前断言是唯一前提、旧版本正文由操作员核对；交接显示快照版本/时间，等待条件标为交接时记录；首屏按记录时间展示最新 30 条；被替换 run 的任务书路径从 cases 根相对路径转换为当前 case 相对路径；worker-note 只称由之前运行留下，不再声称正文经操作员审阅或必定来自紧邻的上一轮；Skill 与真实指针注入一致。commander 提示里的 `recent_notes` 统一称“线索”，不再与私人笔记混名；commander Skill 改为先读本轮输入里的 board，只在需要独立刷新或核对时调 `saker_board`。
- **任务来源可归因**：board 的 intent/frontier 行在有记录时带 `created_by_participant_id`，CLI 字段同名；执行者登记/派发的意图任务书首页写明“同项目执行者 <participant-id>”。标签只作归因，不改变授权边界；指挥官因此不必逐条打开意图即可按 Skill 区分自己/操作员/执行者登记的待派发项。
- **HTTP 摘要也保留待保全证据**：执行者参与者面的 `/api/facts` 摘要（`factView`）同步返回 `pending_evidence` 数组，与原生工具的计数、任务书的路径说明互补；它仍只读取，不提前登记。
- **工具描述同步**：harness 的 board/focus/facts/changes/readiness 描述补 `pending_evidence`、goal limits、hot 不是真值、review 引用只代表当前断言有效通过、changes `version` 是记录版本（6.20 进一步限定为该事件写行后的版本）；full 描述 9,846 → **11,296 B**，快照 18,055 → **19,510 B**，SHA-256 `bd8c07b5fc208e3367c61481b48d500bd52cf839e83658c5ab64fe3b8d8319a0`。来源清单和基线见 [08](08-read-contract.md)。

**验证：** `go test ./internal/retrieval ./internal/board ./internal/skills`、`go test ./cmd/saker`、`go test ./internal/api` 通过；跨仓 `SAKER_HARNESS_DIR=D:\code\cyber-harness go test ./cmd/saker -run 'TestReadContract|TestCLI'` 通过；harness 侧 `go test ./exts/sakerread` 与 `go test ./cmd/cyber-scan` 通过。测试覆盖：旧词只命中 withdrawn、翻页中撤回/更正不跳行、pending evidence 三处可见性、25+ 开放/待复判 goal 的真实计数和 limits、任务书截断 400/401/作者省略号、交接路径、最新 30 条、等待条件历史标注、登记参与者与执行者任务来源、新 Skill 约定。

**仍未做/保留边界：** 旧断言正文仍未向执行者开放（本轮只改正错误承诺）；交接没有新增保存被替换 run 的前提版本与旧正文的策略；`saker_focus` 无 `applies_to` 的语义与 `coverage` 的完整盲区可达性仍需单独处理；同一事实在 board/survey/changes 的多套投影和开放/停列重复也未合并；HTTP `mode=semantic|hybrid` 的遮罩顺序已在 [§6.18](#618-会话语义混合检索同口径修复2026-12-15) 修复（withheld 命中计入 total 并占位，`sort`/`order` 显式拒绝）；`claim_form`/`declared_confidence` 空值默认已在 [§6.19](#619-缺省值与声明来源三态修复2026-12-15) 修复，`record_version` 在原生 facts 的可见性、note 冲突诊断、agent `severity`/`source_ref` 与 focus 240 口径已在 [§6.20](#620-记录版本note-冲突与跨投影字段一致性2026-12-15) 修复。当前 v2/后续描述同样**未重跑真实模型**，真实理解成本仍需有对照的复验；评估边界见 [06 §5、§8](06-reading-context.md#5-外部模型阅读实验)。

### 6.18 会话语义/混合检索同口径修复（2026-12-15）

`mode=semantic|hybrid` 的 HTTP 检索（`GET /api/facts?mode=...`）与会话投影对齐；不新增工具、参数、默认层或模型调用。

- **快照先行、遮罩后置**：`SemanticFacts` 在 `q.Session` 下用冻结快照的原始行做 `kind`/`intent`/`status`/`tag` 过滤、hybrid 词法分与向量哈希；`total`、`PageInfo.Total`、排序、offset 与 cursor 都基于该快照。返回行才应用 `ProjectSessionFacts`：撤回、已更正或缺失命中计入 `total` 并占据原分页位置，返回 withheld 占位（不泄露旧正文、标签或意图）；不再用 `ClaimHash==""` 跳过遮罩行。withheld 行不进入 `matches`（不返回由旧正文算出的相似度/词法分），但 `total` 仍计入。
- **cursor 冻结**：向量哈希与 `c.Semantic` 均按快照行计算，所以建立 cursor 后撤回、更正或只改 title 都不会丢行、跳行或返回 `IndexIncomplete`；标题改动后的可见行按 live 投影显示新标题（断言未变，不 withheld）。
- **排序与过滤回显**：语义/混合不支持 `sort`/`order`，非空时返回明确错误（HTTP 400），不再静默忽略；词法的 `sort=severity`、`order=oldest` 不变，未知 `order` 在 `factQuery` 也返回 400。`FactPage.query` 与 `SearchStatus.query` 回显生效的 `q/kind/intent/status/tag/sort/order/mode`（词法 `mode=lexical`、`order=newest|oldest`；语义/混合 `order=semantic_rank|hybrid_rank`）。项目面 `GET /api/facts` 返回顶层 `query`，参与者面语义读经 `search.query` 回显；native `saker_facts` 不暴露 mode，`type=page` 只回显其可传的 q/kind/intent（原状）。
- **计数口径**：`SearchStatus.Indexed` 是合格快照行中已读到向量的数量（不是账本索引覆盖率；完整响应等于 `Total`，不完整时 `Indexed<Total`）；`SearchStatus.Total` 是过滤范围内的合格快照行数；`PageInfo.Total` 完整时等于它。`IndexFacts` 的 `indexed_this_page`/`total` 是另一套（本页新写入/快照事实数）。

回归：`internal/retrieval/semantic_session_test.go`（撤回/更正命中计 total + 占位；cursor 后撤回或更正第 1、2 页；只改 title 后翻页；kind/intent/status/tag 过滤与词法同场景对照；sort/order 拒绝、词法合法顺序与回显）、`internal/api/retrieval_echo_test.go`（order 校验与 page query 回显）。边界：缺失占位在公开账本 API 下无法构造（事实不删除），语义路径复用 `ProjectSessionFacts` 的同一投影；`saker_facts` 仍不暴露 mode；参与者词法 `/api/facts` 的响应不含顶层 `query`（`agentFacts` 自定义摘要不在本次改动范围）。

### 6.19 缺省值与声明来源三态修复（2026-12-15）

现行为：`Fact` 新增可选来源字段 `confidence_source`/`proof_source`（只写 `declared`，`omitempty`；不参与 `claim_hash`，旧行保持空）。`declared_confidence`/`proof` 不再在写入时默认成 `observed`/`dynamic`：文件/结构化声明 trim+lower 后只接受 `observed|inferred` / `dynamic|static`，空值保留，非法非空值告警并留空；`store.AddFact`/`UpdateFact` 不再兜底，声明更正省略这两个字段时保留旧值与旧来源。读取派生三态：值空=`not_recorded`；`source=declared` 或旧规则下必然显式（旧 `confidence=inferred`、旧 `proof=static`）为 `declared`；其余非空旧值为 `legacy_unrecorded`；新写入的非空值标 `declared`，同值显式重声明可升级旧行来源而不改 `claim_hash`/版本。`claim_form` 空值不再经 `ClaimFormOrDefault` 读成 observation：空形态不生成覆盖 Observation、不计已测；只有显式 `observation`（或满足枚举条件的 `generalization`）计入覆盖，hypothesis 仍不计。CLI `fact_meta` 原样输出空 `claim_form`；任务书为空形态标「形态未声明」，显式 observation 不加；`renderFactWith` 把标签放在标题之后，并新增「基础值未声明」「复现方式未记录」与「历史兼容，未确认显式声明」提醒。CLI facts 列表/详情头输出 `confidence_state`、`proof`、`proof_state`；agent `factView` 与操作员 `factJSON` 输出 `confidence_state`/`proof_state`（withheld 行不输出）；漏洞库条目复制 `confidence_state`/`proof_state`，控制台不再把缺失 proof 显示成 dynamic。复核提示：空/`legacy_unrecorded` 的 proof 进入「复现方式未记录」分支，不默认动态重跑或静态重放；显式 dynamic/static 保持原分支。

回归：`internal/model/fact_source_test.go`、`internal/ledger/source_semantics_test.go`、`internal/store/claim_test.go`、`internal/coverage/coverage_test.go`（未声明不计已测负例）、`internal/api/source_state_test.go`、`internal/verifier/proof_state_test.go`、`cmd/saker/cli_source_state_test.go`、`cmd/saker/hub_source_state_test.go`；覆盖率/回执 fixture 与提示词 golden 同步（显式 observation 补字段）。边界：schema 18 不变；历史 `observed`/`dynamic` 字节不重写；旧 JSON 缺 source 字段按旧值/空值解码；旧二进制仍会在它自己写入时把新空值压回旧默认（schema 18 不迁移，无法在混跑中消除）；更广派生投影留待下一批（漏洞库断言版本绑定见 §6.21；`pending_evidence` 读面表达与逐条映射评估见 §6.23）。

### 6.20 记录版本、note 冲突与跨投影字段一致性（2026-12-15）

本批只补齐现有模型读面能拿到/能区分的记录版本、note 引用冲突、参与者与项目面字段对齐和焦点截断口径；不新增工具、参数或字段类别，不改 `claim_hash` 与已写入的数据真值（source 字段保持显式 or 空，不补默认），也不开放旧版本正文。历史读取、handoff 前提版本与 pending 语义留下一批。

**改动：**

- **记录版本可见**：`/api/facts/{id}` 顶层 `version` 仍是当前记录/行修订版本（兼容保留）；`saker_facts` 的 `ids` 详情头在 `claim_version` 旁新增 `record_version=N`，`saker_focus` 可见行输出 `record_version=N`（来自快照投影；缺失时省略），withheld 行均不输出任一版本。`claim_version` 是断言版本，`record_version` 是记录/行修订版本；只改标题会移动后者而不移动前者。
- **note 冲突可诊断**：`store.SaveNotebook` 的事实引用校验失败返回 `*NoteFactConflict`，并继续 wrap `ErrNoteConflict`（HTTP 仍 409）。`code=fact_not_found` 表示事实不存在，`code=record_version_changed` 表示记录版本已变；错误文本与 HTTP body 都带 `fact_id`、`submitted_record_version`、事实存在时的 `current_record_version`。不再只给笔记版本/轮次或笼统的“事实 f_x”；调用方按 `fact_id` 重读当前记录版本，而不是只刷新笔记版本。没有 native note 写工具；该错误在 Go 调用与 HTTP 响应中可见。
- **参与者面字段对齐（最小）**：`factView` 增 `severity`、`source_ref`，`confidence_state`/`proof_state` 保持；withheld 行的自定义 JSON 仍只输出身份、撤回位与 `withheld`，不泄露这些字段。未新增字段类别。
- **焦点截断口径**：真实投影常量为 `FocusTitleRunes=160`、`FocusSummaryRunes=240`；二者是保留内容 rune 的预算，裁剪时末尾追加一个省略号（标题 161 / 摘要 241 rune），摘要另标 `summary_truncated=true`。harness `saker_focus` 描述与 docs 05/06/08 的旧 400 改为 240。原生 CLI 的 `title` 仍按通用短字段上限 80 截断（既有行为，无 `title_truncated` 标志）；API/磁盘投影保留 160。
- **harness 描述**：`saker_facts` 补 `record_version`、`confidence_state`/`proof`/`proof_state` 与 `claim_form` 空=未声明（不默认 observation）；`saker_focus` 补 `record_version`、标明 `claim_version` 为断言版本，摘要上限 240；`saker_changes` 明确行里的 `version` 是该事件写行后的记录版本（事件版本），不是当前记录的 `record_version`，也不是断言 `claim_version`；layered `saker_facts` 同步这些精简口径。不新增工具/参数。
- **Skill**：commander Skill 写明 `fact_versions` 取记录版本（`saker_facts ids`/`saker_focus` 的 `record_version`，或 `GET /api/facts/{id}` 顶层 `version`），不要用 `claim_version` 充当；409 时按错误里的 fact id 与当前记录版本重读；变更页 `version` 是事件写行后的记录版本。

**跨投影字段一致性（当前；未统一处为边界）：**

| 投影 | `claim_version` | `record_version` | `claim_form` | `summary` | `withheld` / 旧内容 |
| --- | --- | --- | --- | --- | --- |
| facts 列表（HTTP 项目/参与者；`saker_facts` 列表） | 有（断言版本）；CLI 行带 `claim_version` | 不含（列表不取行版本） | HTTP 原值（空=未声明）；CLI 列表不显示 | HTTP 全量；CLI 80 + `summary_truncated` | 占位只给身份/撤回/原因；不泄旧正文/标签/版本；无 `record_version` |
| facts 详情（`/api/facts/{id}`；`saker_facts --ids`） | 行内 `claim_version`；head 标断言版本 | 顶层 `version`；CLI head `record_version`（当前记录版本） | 原值；`fact_meta` 原样（空=未声明） | HTTP 全量；`fact_meta` 400 + flag | 占位只给身份/撤回/原因/notice；CLI 不输出两个版本 |
| focus（`/api/focus`；`saker_focus`） | 可见行有，0/未知省略（断言版本） | 可见行有，缺失省略（快照记录版本）；withheld 不输出 | 不含 | 投影 240 前缀 + 省略号，`summary_truncated`；CLI 同；投影 title 160，CLI title 80 | 占位只给身份/状态/热度/reasons/原因；无版本/标题/摘要/时间 |
| changes（`/api/changes`；`saker_changes`） | 不含 | 行里的 `version` 是该事件写行后的记录版本（事件版本），不是当前记录版本 | 不含 | 不含（只给 `fields`/`tx`/`reason`） | 不展示旧值/旧标题；撤回/缺失/断言变化行不携新内容 |
| agent `factView`（参与者 `/api/facts`） | 有（断言版本） | 不含 | 原值（空不默认） | 全量 | 仅身份/撤回/withheld；不泄露 `severity`/`source_ref`/`confidence_state`/`proof_state` |
| 操作员 `factJSON` | 有 | 不含 | 原值 | 全量 | 占位只给身份/撤回/withheld |

四条版本轴不要混用：`claim_version` 是断言版本；`record_version` 是记录/行修订（`/api/facts/{id}` 顶层 `version`、`saker_facts ids`、`saker_focus`）；`snapshot_version` / `epoch` / `seq` 是读快照版本（分页一致性与冻结依据）；note 的 `version` 是笔记版本。`saker_changes` 的 `version` 属于事件行版本，既不是当前记录的 `record_version` 也不是断言版本。

**基线（6.20 时点；当前基线见 §6.23）：** full 六描述合计 **12,064 B**：board 1,708、wake 1,240、focus 2,156、facts 4,000、changes 1,431、readiness 1,529（较 6.17：focus 2,015 → 2,156、facts 3,523 → 4,000、changes 1,281 → 1,431）；layered `saker_facts` **1,979 B**（较 6.17 的 1,754 B；≤ full 4,000 的一半），`saker_help` 389 B；快照 **20,278 B**（较 6.17 的 19,510 B），SHA-256 `e1d09254f5a1c13ced6828d33903ff9b44098d771d4c4c5b1b86df638de52f9f`（[08 §7](08-read-contract.md#7-基线full-模式2026-12-26)）。

**回归：** `internal/store/notebook_test.go`（缺失 vs 版本变化、提交/当前版本、`errors.Is` 保持）、`internal/api/notebook_test.go`（HTTP 409 body 字段与成功绑定）、`internal/api/session_read_contract_test.go`（`/api/facts/{id}` 顶层 `version` 随记录版本移动而 `claim_version` 不动）、`internal/api/focus_test.go`（真实投影 title 160/摘要 240 + 省略号 + `summary_truncated`）、`internal/api/source_state_test.go`/`revisions_test.go`/`agent_test.go`（`severity`/`source_ref` 与 withheld 不泄露）、`cmd/saker/cli_test.go`、`cli_facts_detail_test.go`、`cli_record_version_test.go`（`record_version`/`claim_version` 两标签、真实投影→CLI 240、真实 HTTP `/api/facts/{id}`→CLI `record_version`、withheld 无版本）、`cmd/saker/read_contract_parity_test.go` 与 harness `tools_test.go`/`help_test.go`/快照校验（含 `SAKER_HARNESS_DIR` 跨仓 parity）、`internal/skills`（Skill 记录版本/冲突说明）。测试结果：`go test ./exts/sakerread -count=1` → ok 0.780s；Saker 受影响定向用例与 `SAKER_HARNESS_DIR=... go test ./cmd/saker -run 'TestReadContract|TestCLI'` 通过；`internal/store`、`internal/api`、`internal/skills` 定向通过。边界：facts 列表与 agent 列表仍无 `record_version`（需要详情/focus）；`saker_changes` 的 `version` 是事件版本，不能当当前记录版本；CLI focus/facts 的 title 通用 80 上限没有单独截断标志；`fact_meta` 不显示派生状态；旧版本正文、handoff 前提版本与 pending 语义仍未做。

### 6.21 漏洞库核验记录的断言版本绑定（2026-12-15）

现行为：`vulnlib.Entry`/`vulnlib.Review` 新增可选 `claim_version`/`claim_hash`（`omitempty`；不参与 `claim_hash`、不改 schema）；旧库条目缺省=绑定未知，不是当前断言。`cmd/saker/hub.go` 的 `recordVuln`（以及回放 `backfill`）只通过 `model.LatestReviewForClaim` 复制与当前断言版本和指纹都匹配的最新 judgment；旧版本 pass/reject/needs_evidence 与 `kind=attempt` 尝试不落库；无当前绑定判断时 `review` 为 nil。`vulnlib.Entry.ReviewBinding()` 派生 `bound|stale|unknown|none`（与前端 `vulnReviewBinding` 同口径），只读分类，不改条目或事实。

控制台 `/api/vulns` 与漏洞库页面：只有 `bound` 才显示判定、断言版本、时间与详情；`stale` 显示「核验绑定旧断言」并说明旧版本不适用于当前断言；`unknown` 显示「核验绑定未知/不可核对」；`none` 显示当前断言没有绑定核验记录；列表不再把旧/未绑定记录显示成「复核未通过」或当前通过；attempt 从未进入库。`backfill` 对仍存在的项目按当前账本重算（旧 v1 pass 在 v2 更正后清除，v2 新判定重新绑定）；已删除项目的 orphaned 条目不重写、不猜测，缺绑定字段保持 unknown。库内 review 仍是只读记录，不新增事实状态、不参与派发/审批/工具；不新增 CLI/工具/schema/claim_hash。

回归：`internal/vulnlib/vulnlib_test.go`（`Entry.ReviewBinding` 各态、旧 JSON、roundtrip）、`cmd/saker/hub_review_binding_test.go`（v1 pass→v2 更正→Review=nil；v2 reject/pass 绑定；旧版本三种 verdict 与 attempt 不落；backfill 重算存在项目、orphan 保留 unknown）、`cmd/saker/hub_vulns_wire_test.go`（wire 携带/旧条目省略绑定字段）、`cmd/saker/hub_vuln_severity_test.go`（attempt 跳过）、`web/tests/vuln-review-binding.test.ts`；前端 `tsc --noEmit`、web tests、`vite build` 通过，`internal/web/static` 已更新。边界：旧库 orphaned 条目没有账本，无法追溯真实绑定；只有绑定信息完整的条目可核对；本批不提供漏洞库 CLI 读命令，也不重跑真实模型。

### 6.22 历史版本按引用读取与交接前提版本（2026-12-16）

本批实现 P0 历史可追溯性：旧事实版本/旧证据按既有 fact history 的显式版本读取（不新增存储、不升 schema、不复制旧正文），交接补充来源 run 的冻结前提版本并对归档文件做存在/摘要校验。**6.21 为同批的漏洞库核验绑定，因此本节编号为 6.22**。

**1. 单事实按版本读取（API/CLI/原生工具）**

- `GET /api/facts/{id}` 新增互斥可选参数 `claim_version=N`、`record_version=M`；省略即当前。`0`、负数、非数字、空值、同时给两个参数均为 400；当前事实不存在仍为 404 `fact not found`；请求的版本不在历史/晚于当前为 404 并说明“不会回退到当前版本”。harness 会话与操作员/核验角色均可用。
- 语义：请求当前记录版本、当前断言版本或无参数 → 走现有当前投影（会话对当前撤回/更正行仍返回 `withheld` 占位，当前 claim 选择器不能绕过遮罩）；`claim_version` 小于当前 → 取该断言在历史中的最后一行（含当时标题/摘要/正文/证据/来源/撤回字段）；`record_version` 小于当前 → 取该精确记录行（可读当前断言被撤回/更正前的正文）。历史行原值返回，不用当前投影改写；当前分支的 `fact`/`evidence` 仍按既有会话可见范围，历史行的 `fact` 为当时行、`evidence` 为该行证据 ID 对应的行。
- 响应新增：`historical`、`selection`（`current|claim_version|record_version`）、`requested_claim_version`/`requested_record_version`（给了才有）、`current_claim_version`、`current_record_version`、`record_version`、`claim_version`、`claim_hash`；顶层 `version` 兼容保留为**所选行**的记录版本。会话 `reviews` 仍为 `[]`；操作员/核验角色仍读取原 review 列表。未知/缺失版本不补当前值。
- `saker_facts` 的 `ids` 模式新增可选 `--claim-version` / `--record-version`（互斥，只允许恰好一个 id；0/负数/非整数/缺 id/多 id/双参数均拒绝）。显式选择时先输出 `type=fact_version` 行（`fact`、`historical`、`selection`、所选 `claim_version`/`record_version`、`current_claim_version`/`current_record_version`、`claim_hash`、对应 `requested_*`），再输出所选版本的既有 `fact`/`fact_meta`/`fact_doc`/`fact_evidence`；**默认无参数输出不变**（不出现 `fact_version` 行）。
- harness `saker_facts` 在既有声明中增加 `claim_version`/`record_version` 两个可选整数属性，不新增工具；full/layered 描述写明互斥、单 id、当前遮罩、历史原值、404 不回退、`fact_version` 字段、旧版本不构成本轮当前前提、旧版核验记录仅操作员可读；快照与跨仓 parity 更新（详见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)）。
- 历史读取入口为 `/api/facts/{id}` 的显式版本选择，**fact history/revisions/compare 仍只对操作员开放（会话 404）**；核验记录仍不在会话读取面。

**2. 交接与来源 run 前提**

- 交接首屏、撤回标记与交接索引去掉“旧版本正文不在当前会话读取范围，由操作员核对”的旧承诺，改为：旧断言可按显式版本读取核对，但不构成本轮当前前提；当前断言仍是唯一当前前提；旧版核验记录仍仅操作员可读。
- 交接索引新增“被替换 run 的冻结前提版本（引用，不复制正文）”：从 `Handoff.FromRun` 对应的 run 行读取 `premise_claim_versions`、`premise_versions`、`context_fact_versions`；逐前提列出版本并与本轮输入快照中的当前断言比较（一致/已不同/当前已撤回/当前不存在），给出 `claim_version`/`record_version` 读法；context 标明只有记录版本、没有断言版本；没有 run、run 不存在或 map 未记录时明确说明，不猜、不补当前值。`handoffHistorySection` 也按同一规则从快照中的来源 run 渲染。
- 新增 `GET /api/runs/{id}`（单 run 读，返回 `{"run":...}`），供模型按来源 run 直接读取冻结版本；可见性与 run journal 一致：会话隐藏 support run、参与者只能读自己意图的 run，操作员可读全部。交接提示给出该路径；pipeline 不对旧正文做复制。
- `writeHandoffFacts` 修掉旧 map 缺失时的 `v0`：只有已知非零记录版本才显示；旧断言/撤回行分别给出 `claim_version` 或 `record_version` 读法。
- 任务书归档文案改为“脱敏副本，不是实时提示的逐字原文”。`BriefArchive.Status=archived` 时，dispatch 按现有 `BriefPath`、`BriefArchive.Bytes`、`BriefArchive.SHA256` 验证文件存在、字节数与摘要，结果经 `handoffAuthorization.SourceArchiveIntegrity/Note` 进入交接提示：已验证/文件缺失/摘要不符/未校验分别如实报告，缺失或不符时明确“不能按路径回看/不能当作该 run 的下发原文”，不再承诺可读。日志 `kind=input` 与归档的重复继续只作为已知重复，未新增第三份。

**3. 运行输入冻结**

- `PrepareRunInput` 重复调用不再静默覆盖已冻结的 run 版本：若已有冻结的 premise/context 版本，重复调用在拟冻结值完全一致时幂等返回（不写入），任一 map 不同则返回 `ErrRunInputFrozen`；后来的更正/撤回只进入事实历史与当前行。测试 `internal/store/input_test.go` 覆盖重复调用拒绝与不变时幂等。
- `Run.ContextFactVersions` 注释与文档改为“显式引用/置顶的记录版本”，明确不含 claim 版本、不覆盖运行中后来通过工具读到的其他事实；`intents`/`runs` 相关文档同步。

**4. Skill/文档**

- commander Skill：补旧断言/旧记录版本显式读取、`GET /api/runs/r_x`、`premise_changed` 基线是登记/结构修改而非上次运行、旧版本不自动成为当前前提、旧版核验记录仅操作员可读；`fact_versions` 与版本区分说明保持。
- collaborate Skill：补旧断言/旧记录版本读取入口、来源 run 的冻结前提版本、当前断言仍是唯一当前前提；`run-input.json` 仍只代表当前 run 的输入。
- docs/01、02、06 同步当前行为；docs/02 三时点表扩为登记/run/交接/当前/其他回执，并注明 context/pin 只有记录版本与未覆盖边界。

**5. 基线与回归**

full 六描述合计 **13,316 B**（facts 由 4,000 → **5,252 B**，其余五描述不变）；layered facts **2,455 B**（≤ full 5,252 B 的一半）；`saker_help` 389 B；快照 **22,312 B**，SHA-256 `7752dce3fcdb9b88e7640094d9a56693ba6442fc806f38079955e60a0328e71f`。

**回归：** `internal/retrieval/fact_version_test.go`（当前/旧断言/旧记录/title-only/撤回前后/未知与非法、不回退）、`internal/api/fact_version_test.go`（会话遮罩、旧断言+旧证据、当前 claim 选择器不绕过、操作员 reviews、未知/400/404）、`internal/api/handoff_source_test.go`（来源 run 前提版本与当前差异、旧版本读法、v0 修复、归档 verified/missing/mismatch/unchecked、`verifyBriefArchive`、`GET /api/runs/{id}` 可见性、dispatch 填充）、`internal/store/input_test.go`（重复准备拒绝/幂等）、`cmd/saker/cli_facts_version_test.go`（真实 HTTP→CLI 显式版本、默认输出不变、非法参数不发请求）、`internal/skills`（Skill 旧版本/来源 run/核验边界 pin）、`internal/decider` 与 prompt golden（`premise_claim_versions`/`premise_versions`/`context_fact_versions` 语义行；golden 已刷新）；harness `exts/sakerread`（版本 selector schema/flags/描述/快照/help）与 Saker 跨仓 parity。测试结果：`go test ./internal/retrieval ./internal/store ./internal/api -count=1` → ok（15.440s / 10.773s / 64.647s）；`go test ./internal/skills ./internal/decider -count=1` → ok（0.640s / 8.542s）；`SAKER_HARNESS_DIR=D:\code\cyber-harness go test ./cmd/saker -count=1` → ok 17.956s（最后复核 `-run 'TestReadContract|TestCLI'` → ok 0.221s）；`go test ./exts/sakerread -count=1` → ok 0.738s；`node scripts/check-docs.mjs` → 31 Markdown / 328 local links，0 problems。未运行真实模型；P4/P5 真实评估需要外部环境。

**边界（本批未覆盖，保留为历史缺口）**：旧 `worker-note` 仍是单文件被覆盖、无按 run 归档；旧 handoff 快照仍只在 intent 版本日志中，没有结构化读取入口（后继 brief 文本只是旁路）；run 起始时的项目文档修订与 playbook 内容版本未记录到 run 行；run 内通过工具实际读到的其他事实没有版本映射（仅 run 日志/宿主会话旁路）；`context_fact_versions` 仍只有记录版本，claim 版本需从历史解析；访客/操作员/核验角色之外的普通待派发模型无旧版本读面；journal baseline 之前的旧版本仍不存在；`claim_hash`、数据真值来源字段、历史行均未改写。

### 6.23 `pending_evidence` 读面表达纠正与逐条映射评估（2026-12-16）

> **2026-12-16 最终修订（P0-1）**：本节记录当时的读面与 P1 评估，其中“完整声明路径集合”的措辞随后被纠正——`declared_evidence`/`declared_evidence_paths` 只覆盖账本保留的**可解析文件声明路径集合**（声明时存在且被保留的文件路径，不是完整声明集合）；缺失文件、URL、artifact 等无已登记原件的引用由 `refs` 单独表达，不计入已登记证据，且会让 `coverage_receipt` 判 partial。当前口径、各读面字段与复现见 [§6.24](#624-最终反向审查与工程收尾2026-12-16)；本节保留为 6.23 时点的历史记录。

**背景**：`PendingEvidence` 在运行中或部分保全时保存的是**整份声明原件路径集合**，不是未登记子集。旧任务书把整份路径写在「另有声明但未登记」下，`saker_facts` / readiness 输出 `pending_evidence=N`，读者会把声明数当成未登记数（声明 3、已登记 2 时看起来像另有 3/5 份未登记）。本轮只修读面表达，不改持久化；不确定的信息保持不确定，不新增它原本没有的确定性。

**读面字段**：新增只读派生 `EvidenceReadout`（`internal/model/evidence_read.go`）：`evidence` 是已登记证据数；仅当账本保留完整声明路径集合且未确认全部登记时，另给 `declared_evidence`（整份声明原件数，**不是未登记数**；其中可能已有登记项）、`declared_evidence_paths`（声明路径集合，列出时必须标为声明路径；context survey 超 5 条时截断并带 `declared_evidence_paths_truncated`，计数仍为全量）、`evidence_incomplete=true`、`evidence_note`（M>0 且 M<N 写「未完整保全」；M=0 写可能尚未收口或保全未成功；M≥N 写未确认全部声明路径已登记；均明确「具体未登记项账本未记录，无法确定」）。`Fact.PendingEvidence` 与其存储 JSON 键 `pending_evidence` 保留用于兼容旧 JSON/持久化，不重写历史、不改 schema、不改 `claim_hash`。

**各读面**：

- **事实列表和详情**直接展示服务端给出的登记数量 `evidence`、声明数量 `declared_evidence`、完整性标志及说明。CLI 不展示声明路径。
- **readiness**（`internal/api/readiness.go`、CLI）：premise 始终给 `evidence`；保留声明路径集合时给 `declared_evidence`、`evidence_incomplete`、`evidence_note`；不带声明路径，不再输出 `pending_evidence`；未确认保全的声明不参与 integrity 通过。
- **agent/操作员事实读面**（`internal/api/agent.go`）：`factView` 与 `factJSON`（`/api/facts`、`/api/facts/{id}`、`/api/intents/{id}`）给 `evidence`、`declared_evidence`、`declared_evidence_paths`（完整声明路径，标注为声明路径且可能已有登记项）、`evidence_incomplete`、`evidence_note`；不再输出原始 `pending_evidence`；withheld 占位行不输出任何证据字段。
- **任务书 / 交接摘要**（`internal/api/prompt.go` 的 `renderFactWith`，handoff 复用同一渲染）：部分保全（如 M=2/N=3）写「证据：已登记 2 条；声明原件 3 份，未完整保全。具体未登记项账本未记录，无法确定。」并按「声明路径（其中可能已有登记项）：…」列路径（超 240 字标已截断）；M=0 写「已登记 0 条；声明原件 N 份，可能尚未收口，或收口时未能保全」，不再说「收口时才登记」；完整行写「证据：已登记 M 条」；无证据写「证据：无（未声明证据或无已知原件）」；withheld 行只给身份/状态/原因，不进入证据段。
- **context survey**（`internal/retrieval/context.go`）：survey 事实清空原始 `pending_evidence`；未完整保全的事实改在 `survey.declared_evidence[fact_id]` 给同一读面字段（含已登记数/声明原件数/截断的声明路径与标记/说明）；fresh build 与未确认交付重放都重新计算，store 行不被改写。
- **graph 页**（`internal/retrieval/graph.go`、`graph_page.go`）：事实节点清空原始 `pending_evidence`；`fact_meta` 增 `declared_evidence`/`declared_evidence_paths`/`evidence_incomplete`/`evidence_note`（`evidence_count` 仍为已登记数）。
- **工具描述 / Skill / prompt golden**：harness `exts/sakerread/tools.go` 的 facts、readiness 与 layered facts 描述改为上述语义；Saker `commander`/`collaborate` Skill 与 `internal/skills` pin 同步；prompt golden 重新生成。harness 快照刷新见下。

**P1 逐条映射评估（只读；未新增持久化）**：现有可核对信息是 `PendingEvidence`（完整声明路径列表）、`EvidenceIDs`（结算时按声明顺序过滤后得到的已登记证据 ID）、每条 `Evidence` 的 `SourceURI`（登记时原件来源，当前写入约定下为 `cases` 相对的 `<intent_id>/<声明路径>`，跨 case 引用经 `path.Clean` 归一）、`Name`（basename）、`Digest` 等；结算代码 `ingest.go` 的 `byRel` 临时保存「声明相对路径→evidence ID」，但**没有写入事实行**。运行行的 `warnings` 和 `ingest.pending[].reasons` 可能写下「某事实的证据某路径无法登记」，但它们是诊断文本或未提交声明的定位，不是“事实→声明路径→evidence ID”的结构化映射：部分保全的事实仍会提交，未必进入 `ingest.pending`；warnings 可能被条数上限合并、只给标题、同名事实无法区分，旧记录也可能被截断。

- **有条件可证明**：对当前写入约定下、正常结算的事实，若所有 `EvidenceIDs` 都能解析到账本证据行、都有非空 `SourceURI`、每条都能按 `path.Clean(intentID + "/" + rel)` 一一对应到声明路径集合、没有重复声明路径/重复映射/未映射的额外证据，则「声明路径中没有任何已挂证据行的路径」可被只读推出；这可作为诊断读法，但需显式标为条件性。
- **不能可靠证明（默认不据此断言缺失）**：`PendingEvidence` 不区分「尚未收口」与「收口时部分/全部保全失败」；运行中 `ApplyDeclaration` 的 evidenceIDs 为 nil，`EvidenceIDs` 可能是旧断言留下的证据，而声明路径集合是新的；`SourceURI` 只是来源出处，不是「本次声明→证据 ID」的唯一映射——旧证据可能没有 `SourceURI`、导入/bundle/流量证据可能保留项目外或不同根路径、同名文件仅靠 basename 无法区分、同一 `SourceURI` 可能对应多条不同时间/字节的证据行、共享证据/别名/重复声明路径会破坏一一对应、证据行可能缺失；即使路径匹配，也可能匹配到旧证据而非本次声明的原件；`EvidenceIDs` 顺序虽是声明顺序过滤后结果，但缺少被跳过位置，单靠顺序无法还原缺失项；`workDir` 约定未存在事实行上，旧布局/导入项目不保证成立；运行 `warnings`/`ingest.pending` 的自由文本不能替代这一结构化映射。
- **建议**：本轮默认继续声明「具体未登记项无法确定」，不用 `SourceURI` 断言缺失路径；若产品确需精确到路径的「哪份未登记」，后续应在声明/结算时显式保存逐条结果（声明路径 → evidence ID，或失败原因：缺失/越界/保全失败），作为只读审计状态（不进 `claim_hash`），而不是从 `SourceURI` 反推。本次未新增该持久化结构/字段/表。

**边界与用途说明**：`evalstop` 现在只认显式 `claim_form=observation` 与已登记原件，不读取 `PendingEvidence`（并行批次已改）；`coverage_receipt` 在 `EvidenceIDs` 为空且 `PendingEvidence` 非空时仍标 partial「声明了原件但尚未入账」，本批未改其用途。`saker_changes` 的 `fields` 仍可能出现持久字段名 `pending_evidence`；它只列字段名、不列值。`fact history/compare` 仍是操作员读面，未列入本轮模型读面；旧行字节不改。

**基线与回归**：harness 六描述合计 **13,894 B**（facts 5,252 → **5,579 B**，readiness 1,529 → **1,780 B**；其余不变），layered facts **2,638 B**，`saker_help` 389 B；快照 **22,885 B**，SHA-256 `2a2b1047d80a7ea6977262fa0c51121aafa3bb9c51f9374f328468edf982914d`。回归：`internal/model/evidence_read_test.go`（三态/旧 JSON 回读/不修改存储）、`internal/api/readiness_pending_test.go`、`internal/api/evidence_read_test.go`（factView/factJSON/agent HTTP/withheld）、`internal/api/prompt_test.go`（M=2/N=3、M=0、完整、无证据、截断、withheld）、`internal/retrieval/context_evidence_test.go`（survey fresh/replay/截断/不写回与 graph readout）、`cmd/saker/cli_test.go`/`cli_facts_detail_test.go`（当前投影和遮罩行）、`internal/skills`、harness `exts/sakerread` 与跨仓 parity；prompt golden 已刷新。

### 6.24 最终反向审查与工程收尾（2026-12-16）

2026-12-16 · 对 05/06/07/08/09 与 2026-12-14/15 独立审查（`.tmp/final-review-2/{truth,experiments,decisions,verify}/report.md`）的反向审查与工程收尾。**用户裁定**：最终 09 保持简洁的决策稿；详细审计与实验证据留在研究记录（本节）；同一结论不在 05/06/08/09 重复维护；历史成绩保留但标明适用版本。**评价原则**：评价一项改动，只看是否让读者更容易理解当前信息、核对依据、发现错误、表达不确定性，并保留独立判断；不以改动数量、已写测试数或架构优雅度计分。**本轮决定**：P0-1/P0-2 修复；P0-3 分类裁决预算；P0-4a 保留历史并标注适用版本；P0-4b 修行尾；P0-5 设置保存与导出/恢复可靠性；P1 修正文档比较口径；P2 与新架构暂停；第二模型不跑。09 只保留决策与链接，本节是详细审计的单一记录；当前读契约基线以 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26) 为准。

**基线变化**：审查起点为 Saker `feat/a@1650384f`、harness `saker/fixes@7746b784`、快照 22,885 B（`2a2b1047…`）、六描述 13,894 B。收尾时读面新增 `refs` 读面与 CLI 派生值修复；harness 描述/快照刷新为六描述 **15,092 B**、快照 **24,118 B** / SHA-256 `6d73c1ab6e66fd5fa35d6da4619310cbc7c736c7629216623731c460a788d2cf`（`saker/fixes@abdbc19f`，基于 `7746b784`；逐工具字节、分层/help 与 Skill LF 大小见 08 §7）。**收尾提交**：Saker `feat/a@8c3fd9ba`（C1 实现提交，基于 `1650384f`）、harness `saker/fixes@abdbc19f`（基于 `7746b784`）；C2 只做文档基线与验证补记，无代码变更。本轮不新增持久化字段/schema、不新增工具/机制、不改默认 `full`、不调用真实模型。

#### 6.24.1 审查口径与已跑检查

**证据等级**：**A** 本轮已运行复现；**B** 源码/现有测试已证实、本轮未运行；**C** 真实模型历史记录（单模型、小样本、合成或旧契约）；**D** 文档/推断。真实模型记录只作历史证据。

**审查起点的实测状态（修复前）**：

- `go test ./internal/agentcontext` **失败**：7 条预算（01 54,411>52,000；02 37,386>25,000；05 144,539>108,000；08 66,246>45,000；09 37,055>6,144；commander 46,078>43,008；collaborate 39,463>36,864）；另有 2 类误报（`internal/api` 斜杠列表被当路由、`docs/01` 等简写路径），本轮已修。
- `eval/p1-display`：冻结 S 材料为 6.19 前版本，当前投影与材料不一致（survey 行缺 `declared_confidence`、`claim_hash` `dc84a6d8…` vs `20929164…`）；`check_projection.py` 与 1 项单测失败；O 侧 Node 3/3 通过；42/42、186/186 只能离线复算旧材料。
- `eval/read-help`：冻结 Skill 在 Windows 检出为 CRLF（commander 41,450 B vs LF 41,200 B），`test_frozen_skills_match_sha_and_bytes` 失败。
- 独立探针（`.tmp/final-review-2/`，overlay，不改产品树）：P0-1/P0-2 三条读面探针复现；P0-5 源码核对两笔保存与页面不展示缺失清单。
- 真实模型：本轮未调用；v2/6.17–6.23 的模型效果仍未测；第二模型按操作员 2026-12-15 决定未跑。

**收尾时的检查与结果**（本轮最终状态；命令见 6.24.8）：

| 检查 | 结果 |
| --- | --- |
| `go test ./internal/model ./internal/project ./internal/bundle ./internal/skills` | 全部通过。 |
| `go test ./internal/api` | 通过（含真实 `DeclareStructured` 的 P0-1 回归；工作树约 86–90s，C1 全新克隆 103.217s）。 |
| `SAKER_HARNESS_DIR=… go test ./cmd/saker` | 通过；P4/P5 真实/fake runner 默认跳过。 |
| `go test ./internal/retrieval ./internal/ledger` | 通过。 |
| `go -C D:\code\cyber-harness test ./exts/sakerread`；`go test ./cmd/cyber-scan -run 'Saker|sakerread'` | 通过。 |
| `node scripts/check-docs.mjs` | 通过（31 篇文档 / 351 链接 / 0 问题）。 |
| `go test ./internal/agentcontext` | 两类误报（route/path）已消除；剩余为预算项，由 Lead 在 `corpus.go` 按职责/实测 LF 分类登记（登记后通过），最终值见 `corpus.go` 与 08 §7；见 6.24.4 P0-3。 |
| `eval/p1-display` | 31 项单测通过；`check_projection.py` 默认只做当前可适用的 O 侧投影检查（通过），S 侧历史漂移诊断以明确原因跳过；`--include-historical-s` 可复现 S 材料与当前投影不一致（预期失败，打印 `[drift]`）；Node 3/3；186/186 仅对冻结材料成立；42/42 仍是 2026-12-14 旧材料历史；冻结夹具 SHA 与评分规则未改。 |
| `eval/read-help` | 34 项通过（fixtures 已 LF）；历史 run 离线复算不受影响；重跑所需仍是旧 v1 Skill/契约（历史口径）。 |
| `eval/reading` | 20 项通过；`score.py` 37/37 复算一致。 |
| web | 全量 `node --test --test-force-exit tests/*.test.ts` 1178/1178；`pnpm --dir web typecheck` 通过；`pnpm --dir web build` 重建 tracked `internal/web/static`；离线无头 Chrome `node scripts/acceptance/projects-ui.cjs` → `passed:true`、41/41 检查、无运行时异常（合成 API，读取重建后的 static；范围与边界见 6.24.4 P0-5）。 |
| 独立验证 | verifier 的逐项停止标准判定见 `.tmp/final-wrap/verify/`（本机）。 |

**证据位置**：05/06/08 文档与 `eval/README.md`；本轮报告在 `.tmp/final-review-2/{truth,experiments,decisions,verify}/report.md`（本机、未入库）。**不要把 `.tmp` 当持久证据，也不要把 05/06 的历史数字当 v2 效果。**

#### 6.24.2 十项假设的最终判断

| # | 假设 | 证据与反例 | 结论 |
| --- | --- | --- | --- |
| 1 | 原生工具一定优于 Skill+API | P4 单题 n=5：A（纯 shell/HTTP）5/5，10.4 req / 142,832 tokens / 39.6s；B/C/E 均 5/5，4.6–5.2 req / 53,892–64,618 / 16.4–19.5s。P2 A 25/25、P4 A 5/5、U4 Q8 A 5/5 是反例；P5 只从 tools 数组删 bash，system prompt 仍描述 bash（前次审查）；单题、单模型；P4 B/C 同时改三处读协议文本且 taskbook +178 B。 | **“一定更好”不成立**。只支持“该题上原生入口少请求/token，正确率未提高”；保留原生+兜底，不据此扩工具。 |
| 2 | 更短提示词更容易理解 | P5 30/70/140/20 runs：正确性无区分度；help 0/15→13/35→21/70；n=10 tokens 均值 −1.6%（per-protocol）/+8.8%（ITT）、中位 −1.5%/0.0%，时延略高；初版短常驻漏“默认自动装页”使 large-fact 变贵，补回后**中位**才持平（均值仍高：n5 +6.2%、n10 +14.5%，受 layered r5 长尾）；6.5 B→C 同时换入口。 | **未证明**。长度是可测成本，不是理解力充分条件；漏关键规则会反噬。保留 full，停止按字节压缩。 |
| 3 | 更多结构化字段更容易理解 | 06 **B→C 增占位/截断说明**后 40→44，但 Q4 的 +6 来自 expected 改为“占位”、模型回答未变；**C→D 追加原件片段**后仍 44；v2/6.17–6.23 未重跑；P1 42/42 是 n=1 旧材料；06 分项表显示 C 有退步（Q1/Q2 各 −1）。 | **未证明，且有反例**。保留修复真实歧义的字段；停止以“更结构化”扩字段，先做字段消融/当前模型复验。 |
| 4 | 信息去重一定有益 | 无“去重-only”对照；P2 D 精简到最小 HTTP 索引后 5 条失败；P5 短常驻漏规则变贵；6.5 C 同时换系统提示/入口；P5 help 集中于边界题（large 0/10、paging 1/10，初始 3 题 0/15），正确性无差异。 | **未证明**。重复是可优化成本，但删除关键规则有害；不全局去重，先做同内容/同入口对照。 |
| 5 | 更多上下文一定减少错误 | 06 B vs A 同为 6,060 tokens，仅按文档归组 32→40；C→D **增原件片段**仍 44/48；P4 A-Q6 可见约 51.2 KB 只有 3/5（2 条 10 轮上限）；缺必要依据时补足片段（06 D 的 Q3/Q6）才有效。 | **不成立**。按需把依据放到可用位置，不堆上下文；不默认注入旧版本/长历史。 |
| 6 | 模型看到信息＝理解信息 | 06 Q4 模型回答未变，仅 expected 由 `?` 改为“占位”使分数 0/6→6/6；P5 旧 blocked auto 140/140、人工 136/140；P2 auto/manual 6 分歧；P5 n5 废弃 21 个 run 中仅 3 条旧 auto 失败是正则误判、答案本身正确（其余为规则/题面修正后的重跑弃用）。 | **有对照证据反对**。标记命中/复述≠理解；自动分只作筛查，结论以人工与自然题面为准。 |
| 7 | 确定性自动化一定降低认知负担 | P0 展示修复（保留首尾/错误原因）使 E-Q8 从 partial 到 correct，U4 Q8 15/15；但确定性 240 字截断、零值占位、自动评分也制造误读/假阴假阳（P2 6 处分歧、Q2 13 条误报、P5 3 个压缩 run 的 `tool_calls` 为空）；“认知负担”未直接测量。 | **部分成立，须限定**。保留“保留并标注信息”的确定性；不要用确定性机制替模型判断，也不假定一定减负。 |
| 8 | 平台增加机制一定优于改善现有表达 | 06 B 仅重排（无新机制）32→40；P0 纯展示修复改善 E-Q8；P5 help 机制无正确性/成本优势；无机制×表达 2×2；P2 D 说明表达不足也有害。 | **未证明，有反例**。优先最小表达修复；只有信息/数据确实缺失时才加机制。 |
| 9 | 合成实验收益可迁移到长期项目 | 05/06/P1/P5 均为合成材料/项目、单模型、小样本；题面多预告异常/点名标记；P1 n=1；P5 有超时/重试/压缩；无长期项目/多轮/团队/维护成本数据。 | **不能外推**。只用于筛选候选与设计下一轮；长期效果待试用。 |
| 10 | 当前模型困难一定是能力问题 | P2 D 5 条失分全是 10 轮/环境摩擦；P4/U4 A-Q6 2 条 10 轮；P5 旧 blocked 题后 full 也 2/10 失败；P5 n5 废弃 21 个 run 中仅 3 条旧 auto 失败是正则误判；06 Q4 是 expected 改变；单模型、无盲评。 | **“一定是能力”不成立；能力也未隔离**。先排除题面、评分、环境、轮次、展示/描述；不用模型特判补丁。 |

**M1–M5 修正（相对 09 草稿）**：M1 把“21 个废弃 run 都是正则误判”改为“21 个废弃 run 中 3 条旧 auto 失败是正则误判”；M2 把 H3 的“C→D 增字段”改为“B→C 增占位/截断说明，C→D 增原件片段”；M3 P5 实验行改为“首轮 3 题 30 runs + 后续 7 题 70/140/20 runs”；M4 H2 补“中位”限定；M5 P0-4a 区分历史记录（06:241、05:277/410）与仍以现在时写“投影一致”的句子（06:239、05:351/418）。对应修正已落到本节、05 相关段与 06/08。

**尚未验证的假设**：v2/6.17–6.23 对当前模型的理解与 token 成本；历史/readiness 读法的实际误读；Run 文档与打法版本绑定、逐条证据映射的真实核对需求；07 其余控制台体验；harness `## Available Tools` 去重收益；跨模型与长期项目迁移。均列入 P2，触发前不实施。

#### 6.24.3 已实现能力与已完成实验

**已实现（当前读面；细节见 05 前文与 08）**：六个原生只读工具 + CLI/API 兜底，默认 `full`，`layered`/`saker_help` 为显式原型；`type=page`/`total`/`epoch`/`seq`、`fact_meta`、显式证据窗口、`blocked`/`evidence_offset`、多 id 原子+失败 id、`changes` 字段、readiness notice、board `limits`/真实计数、wake 分段 notice、focus 默认层/withheld；`claim_version`/`record_version`/快照/note 版本轴、显式历史读取与 `fact_version`、`GET /api/runs/{id}`、交接来源 run 前提、归档存在/摘要校验、`PrepareRunInput` 冻结、会话查询先匹配后遮罩、goal 真实计数、来源三态、漏洞库核验绑定；`declared_evidence`/`evidence_incomplete`/`evidence_note` 读面与 P0-1 `refs` 读面（6.24.4）。**06 展示**：`effective_at` 分列、修订对照/笔记按断言版本归组、占位/摘要截断、变更行 fields。**07 控制台**：本轮实现设置原子保存与导出/导入缺失清单展示（P0-5）；其余仍为未完成（见 07 与 P2-8）。

**已完成实验**（只作历史证据；不可当 v2 效果）：

| 实验 | 规模/条件 | 可保留的结论 | 不能支持/可复核性 |
| --- | --- | --- | --- |
| 06 阅读 A–E | 30 runs、6 变体、240 单元；单模型、合成 | 同 token 按文档归组 32→40；缺证给具体答案 8/12→0/12；时间顺序正序 12/12、倒序 5/12。 | 240 非独立题；合成；部分 expected 改变；37/37 可复算。 |
| P1 新展示 | 6 请求、42 单元；n=1/组；无旧展示对照；本地 ignored | 2026-12-14 旧材料上 42/42；O 侧当前视图仍一致。 | 材料为 6.19 前版本；当前只断言 O 侧与材料边界；42/42、186/186 只作历史。 |
| P4 原生工具 | A/B/C/E 各 5、F 3、U4 30；单题/合成/单模型 | 该题 native 少请求/token；A 纯 HTTP 仍 5/5；F 证明单条分页可执行。 | 正确率未提高；B/C 同时改三处文本；E 仅移除 tools 中 bash；契约已变。 |
| P5 full/layered | 首轮 3 题 30 runs + 后续 7 题 70/140/20 runs；隐藏 bash；冻结 P5 Skill | 正确性无差异；help 边界题 21/70；n=10 large-fact 中位持平（均值 +14.5%）；旧 blocked 4 partial 不归因 layered；收紧题面 17/20。 | v1 契约/旧 Skill；n=10 一次超时重跑替换（ITT 均值 +8.8%）；n=5 新规则回溯 69/70；单模型/合成；当前检出可重跑（行尾已修）但仍是旧契约。 |
| 6.5/P2/P4 合成契约 | 6.5 A/B/C、P2、contracteval/U4 | 6.5 A 14/15、B/C 15/15；P2 D 20/25；P2 迁移 216 runs 0 mismatch；U4 28/30。 | 6.5 用 3,818 B 合成提示段；P2 f1 人工仅 44/125；P4 F 用时口径不同；原始结果在 `.tmp`。 |
| 本轮审查 | 见 6.24.1 | P0 复现、文档口径核对与修复后复测。 | 未调用模型；未跑全量 `go test ./...`；未跑 07 全部故障注入/长时间性能；未读真实项目数据。 |

#### 6.24.4 P0 缺陷、复现与定稿状态

**P0-1 缺失文件/URL 引用在模型主读面不可见（已修）**

- **修复前（A）**：声明 `[raw/missing.txt]`、混合 `[raw/ok.txt, raw/missing.txt]`、URL-only 时，缺失/URL 只进入 `Fact.Refs` 并写 run warnings；`PendingEvidence` 在存在证据全部登记后为 nil，`EvidenceReadout` 给 `declared_evidence=0`/`incomplete=false`。任务书打印“证据：无（未声明证据或无已知原件）”或“证据：已登记 1 条”，`saker_facts`/`saker_readiness` 不输出 `refs`；只有 HTTP `factView`/`factJSON` 有 `refs`。混合场景 `coverage_receipt.partialReason` 在 `EvidenceIDs` 非空时不看 `Refs`，返回空（`full`）；纯 refs 原本已判 partial（“只有引用，没有可核对的原件”），**不是所有 refs 场景都坏**。源码：`internal/ledger/declare.go`、`apply.go`、`internal/model/evidence_read.go`、`internal/api/prompt.go`、`readiness.go`、`agent.go`、`coverage_receipt.go`、`cmd/saker/cli.go`、`cli_facts_detail.go`。
- **定稿契约（已实现）**：
  - **任务书/交接**（`renderFactWith`）：活行在证据/声明路径行后追加 `引用：另有 N 项引用无已登记原件（不计入已登记证据）：file:<locator>、url:<locator>、artifact:<locator>`（wire 顺序、`、` 分隔、列表 240 rune 截断；截断时标 `（不计入已登记证据；列表已截断）`，N 仍为全量）；refs-only 事实不再打印“证据：无…”，改为 `证据：已登记 0 条` + 引用行；混合为 `证据：已登记 M 条` + 引用行；pending+refs 在原有行后追加；无 refs 且无 pending 的事实字节不变；withheld 与 withdrawn 行都不暴露 refs；旧/导入数据中**全部** locator 为空时引用行显示 `（引用位置未记录）`（计数仍为全量；混合中个别空 locator 不逐项占位但计数仍含它，正常写入不会产生空 locator）。
  - **readiness**：premise 增 `refs:[{scheme,locator}]`（`omitempty`，与 factView 同形），只在 `status="recorded"` 行输出；`withdrawn`/`missing` 行不输出；操作员与会话同形；声明路径仍不进 readiness。
  - **CLI**：`saker_facts` 列表行与 `fact_meta`、`saker_readiness`/`saker_wake` 的 premise 行在 refs 非空时输出 `refs_count=N`、`refs=<逗号分隔 file:/url:/artifact:>`，连接后超 400 rune 截断并给 `refs_truncated=true`（`refs_count` 仍为全量）；列表行在 `summary_truncated` 之后、`fact_meta` 末尾、premise 在 evidence/声明块后且 `reason=` 之前；无 refs 的行字节不变；withheld 行不输出 refs；**未遮罩的 withdrawn 行（操作员/显式历史读）仍按其 refs 输出**；不输出声明路径或原始 `pending_evidence`。
  - **coverage_receipt**：refs 一律使回执 partial：refs-only 沿用“只有引用，没有可核对的原件”；混合/refs+其他为“另有引用没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）”；pending/refs 为 pending 理由 + `；另有引用…`；clue/refs 为“线索（<kind>），不是结论；另有引用…”；不可校验证据行在原理由后追加同一子句。`full` 仅当 `Refs` 为空、`PendingEvidence` 为空、所有 `EvidenceIDs` 可解析且带可校验摘要、kind 可作为结论材料。
  - **措辞**：`evidence` 仍是已登记证据数；`declared_evidence`/`declared_evidence_paths` 只覆盖**保留的可解析文件声明路径集合**（不是完整声明集合、不是未登记数；缺失文件/URL/artifact 在 `refs`，从不计入证据）；`evidence_note` 文本未改，避免 golden 抖动。
  - **其他读面**：HTTP `factView`/`factJSON` 已有 `refs`（不变；withheld 不输出；操作员对未遮罩 withdrawn 行仍带存储的 refs）；context survey 活行已有 `refs`（不变，withheld 不输出；`survey.declared_evidence` 只覆盖保留的声明文件集）；graph 已有 `fact_meta.ref_count` 与 **full 投影**的 fact 节点 `refs`；`projection=graph` 按契约省略 refs 列表（不记入 `details.omitted`），只保留 `fact_meta.ref_count`；full 投影下节点超预算被裁剪时 `details.omitted` 才标 `refs`。
  - **回归**：`internal/api/evidence_refs_truth_test.go`（真实 `DeclareStructured`：missing-only、mixed、URL-only → prompt/readiness/factView/coverage）、`readiness_refs_test.go`、`prompt_test.go`、`handoff_fact_visibility_test.go`、`coverage_receipt_test.go`、`internal/model/evidence_read_test.go`、`internal/retrieval/context_evidence_test.go`、`cmd/saker/cli_test.go`/`cli_facts_detail_test.go`（真实 wire、含非遮罩 withdrawn）、harness 描述 pin。**未新增持久化字段/schema；未改历史行/`claim_hash`。**

**P0-2 `saker_facts` 列表误报 wire 已确认的派生字段（已修）**

- **显示口径**由服务端投影决定。列表和详情读取 `withdrawn`、`confidence_state` 与 `proof_state`，缺失字段留空。遮罩记录只显示身份与原因，没有撤回时间时不推算。

**P0-3 当前检出不能通过文档/上下文门禁（已分类处理）**

- **修复前（A）**：`agentcontext` 7 条预算失败 + 2 类引用误报（`internal/api` 这种带路径字符的斜杠列表被误当路由；代码跨度里的 `docs/01` 等简写路径）。`check-docs` 只查链接，不替代这一门槛。
- **定稿**：`internal/agentcontext/check.go` 修掉两类误报（`/api/` 前有路径字符时不启路由匹配；`docs/NN-*.md` 唯一简写可解析），并补误报/真路由/破路径回归；预算由 Lead 在 `corpus.go` 与 08/09 按**文档职责与实测 LF** 分类登记，不是统一上调：09 只留决策（详细审计移到本节，目标 ≤10 KiB）；reference 文档按角色设上限（01/02/05/08 等）；Skills 先做去重审阅，目标仍是既有 43,008/36,864，若最终不能安全达到由 Lead 显式决定并写理由。**决策轨迹**：09 草稿曾写“本轮不改预算，避免静默抹平”；用户后续裁定“分类/重新评估预算（不是统一上调）”，因此本轮改成分类登记并保留全部测量值。最终实测 LF 与预算值见 6.24.7 与 08 §7。
- **注意**：文档预算的 LF 字节由 `.gitattributes`（`docs/*.md`、`internal/skills/assets/**`、`AGENTS.md` 为 `text eol=lf`）固定，避免 Windows 检出把 CRLF 算进预算。

**P0-4a 评估证据当前不可原样复核（历史化 + 明确适用版本）**

- **修复前（A）**：`eval/p1-display` 冻结 S 材料为 6.19 前生成（含 `declared_confidence: observed`、旧 `claim_hash`），当前投影不一致；`check_projection.py` 与 1 项单测失败；`eval/README.md`、06、05 多处把旧材料结果写成当前一致。
- **定稿**：冻结 S 材料、夹具 SHA、评分规则与 `rerun-2026-12-14*` 历史结果**不变**；S 侧投影重分类为历史诊断：`check_projection.py` 默认只跑当前可适用的 O 侧投影检查并通过，S 侧 `TestP1SessionMaterialDriftDiagnostic` 以明确原因跳过；`--include-historical-s` 可故意运行 S 诊断并复现 6.19 后不一致（预期失败、打印 `[drift]`）；`python -m unittest discover -s eval/p1-display` 31 项通过；`results/` 仅增加 `evidence_scope` 说明。**42/42 与 186/186 是 2026-12-14 旧材料历史，重新冻结/重跑前不能作当前证据**；当前可适用的只有 O 侧操作员视图（Node 3/3 + Go O 测试）与冻结材料内部检查 186/186。**S 侧一致性不再由当前套件断言，也没有被说成通过。**
- **文档**：05:277/352/356/412/420、06:228/239/241、`eval/README.md`、`eval/p1-display/README.md` 按此改写，链接本节。

**P0-4b 评估夹具行尾不可复现（已修）**

- **修复前（A）**：`.gitattributes` 只固定 prompt-golden；`eval/read-help/fixtures/skills/**` 在 Windows 检出为 CRLF（commander 41,450 B vs LF 41,200 B），`test_frozen_skills_match_sha_and_bytes`/runner SHA 校验失败。
- **定稿**：`.gitattributes` 增 `eval/read-help/fixtures/**`、`internal/skills/assets/**`、`docs/*.md`、`AGENTS.md` 为 `text eol=lf`；`eval/read-help/fixtures/**` 已转 LF，冻结字节 41,200/34,476 与 SHA 不变；`python -m unittest discover -s eval/read-help -p 'test_*.py'` **34 项通过**；`git ls-files --eol` 显示 `i/lf w/lf`；临时克隆（`core.autocrlf=true` + 新属性）验证 docs、Skills、fixtures 均以 LF 检出；历史 run 离线复算不受影响；重跑仍需旧 v1 Skill/契约（历史口径），不是行尾问题。08:249 与 eval README 已更新。

**P0-5 07 设置原子保存与导出/导入缺失清单（已实现）**

- **修复前（B）**：`updateProject` 依次调用 `SetMaxRuns`/`SetRoundTimeout`，两次写项目清单；第二笔失败时第一笔已落盘，两个写入错误都映射 404。导出/导入的**数据面原本已具备** `manifest.missing`、摘要校验、篡改/版本拒绝与 bundle 层测试；缺口是项目页不展示缺失清单、handler 层缺缺失项往返/项目级版本拒绝断言。
- **定稿 Part A（设置原子保存）**：一次请求先校验两字段（校验失败/退役字段仍 400，不写盘），再取项目生命周期锁（忙 409 `project_busy`，不变），把 `max_runs` 与 `round_timeout` 应用到同一份候选清单、一次原子替换写 `project.json`；写失败回滚内存中的两字段，磁盘/重开不变。保留省略=不变、`max_runs:null`=清除/继承、`0`=不设上限、`round_timeout=""`=清除/继承、`"0"`=不限；未点名字段不写。项目不存在 404（锁后竞态 `project_deleted`），存储/写失败改为 **500** `project_settings_write_failed`（原为 404），错误说明两字段都没写入；页面保留草稿并显示 `保存失败：<server reason>`。`Manager` 暴露 `ErrProjectNotFound`；`SetMaxRuns`/`SetRoundTimeout` 保留但委托同一原子更新；创建选项也走单次提交。测试接缝 `project.SetManifestCommitForTests`（另有测试钉住产品代码不调用）用于统计提交次数并对“假想的第二次提交”注入失败——仅阻塞第一次写无法区分旧两笔实现。测试：`internal/project/settings_update_test.go`（一次提交、唯一提交失败回滚、语义、404/400/500 区分、接缝纯度）、`cmd/saker/hub_settings_test.go`（提交次数=1、写失败 500 且内存/`project.json`/重开不变、缺项目 404、省略/清除/0/null）、`web/tests/fa1-settings-ui.test.ts`（500 时保留草稿与未保存标记并显示原因）。结果：`go test ./internal/project ./internal/bundle` ok；`go test ./cmd/saker` ok 17.176s。
- **定稿 Part B（导出/导入缺失清单展示与完整性）**：数据面与响应形状未改（`manifest.missing`、摘要、篡改/版本拒绝原已存在）。新增 `web/src/lib/project-transfer.ts`、`web/src/components/ProjectTransferNotice.tsx`；导出仍触发浏览器下载，但在下载前记录回执，项目页展示包名、导出时间、格式版本、包内项目/来源构建、计数、已知缺失数与可展开的缺失原件清单，分三步写清 `服务端：项目包已生成` / `浏览器：已发起下载请求（是否保存由浏览器决定，本页无法确认）` / `恢复：未核验`；无缺失时也显示 `已知缺失 0` 与“未记录缺失≠已核验恢复”。导入 201 后先把回执写入 `sessionStorage`（`saker:project-transfer:<projectId>`）再跳转，整页导航后项目外壳（`GraphView`）按当前项目读取并显示同一回执与缺失清单（`项目包已导入，恢复结果未核验`），可关闭、不自动消失；篡改/不支持版本/其他错误显示服务端原因、不存回执、不跳转、不建项目。测试：`cmd/saker/project_transfer_test.go`（缺失原件在导出/导入/再导出后仍保留、篡改包被拒且无新项目、项目级不支持版本被拒且无新项目、归档与无关项目不受影响）、`internal/bundle/project_test.go` 增 `TestProjectImportRejectsUnsupportedVersion`（其余拒绝测试既有）；`web/tests/project-transfer.test.ts`、`project-transfer-ui.test.ts` 覆盖回执/清单/存储键/异常存储/下载前记录/导入前存储/错误不跳转/不夸大文案；web 全量 1178/1178、typecheck/build 通过。**离线无头 Chrome 验收**：`node scripts/acceptance/projects-ui.cjs` → `passed:true`、41/41、无运行时异常（合成 API、读取重建后的 tracked static；含导出卡片/缺失展开/下载请求、拒绝导入留在项目页且无新项目、成功导入后整页导航且 `sessionStorage` 回执与缺失清单仍显示在内容之前）。**未做**：两标签页乐观并发控制、草稿持久化、创建幂等、页面错误边界、性能基线（见 07 与 P2-8）；隔离目录恢复演练/RPO/RTO、`exports` 目录保留/清理、独立数据管理页；篡改的 UI 点击路径（由 handler/bundle 测试覆盖，浏览器错误面用版本不兼容验过）；页面只能观察下载请求，不能确认文件已保存；settings 浏览器 500 路径由组件测试覆盖、`settings-ui.cjs` 未扩展；无真实服务/项目/模型/用户走查。
- **不夸大**：导出/导入数据面（manifest、摘要、篡改/版本拒绝）是基线既有能力；本轮补的是 UI 展示、handler/项目级断言、离线浏览器验收，以及设置保存的原子性与 500 错误映射。

**P1（保留为试用观察项）**

- **P1-1 `blocked` 后停在 `offset=1`**：旧题 n=10 中 12/20 停在 `offset=1`，4 条 layered 过度概括；收紧题面后 3/20 仍漏 `offset=2`（full r1/r7、layered r3），full 也会失败；v2 notice 已给 `evidence_offset=<offset+1>`，未在 v2 上复验；试用观察是否仍停。
- **P1-2 首调用倾向读 `run-input`/索引**：前次审查统计 97/140 首调用读清单、102/140 读过 `run-input.json` 或 focus/context/graph 索引；6.16 已加“无挂载/参考/固定事实时可跳过”，未重测；试用统计首调用与 `.saker` 探索成本，再决定是否改入口；不先加工具。
- **P1-3 05/06/08 旧比较口径（已按 `experiments/report.md` §3 修正）**：05:100/228（3,818 B 合成提示段，非真实 Skill）、05:316–326（cache 未报；E−C tokens vs 字节归因修正）、05:343（f1 人工仅 44/125；auto-only B 24/C 23/D 17；Q2 13 条误报）、05:386（B/C 三处文本改写 + taskbook +178 B）、05:397（F run duration 34.4 s vs 墙钟 37.2 s）、05:400–402（合成服务说明）、05:456（文件工具 75/45；91/52 是非 facts 调用）、05:491–506（large-fact 中位 vs 均值 +14.5%/+6.2%；per-protocol vs ITT 139/140、+8.8%；auto 规则跨轮不可比、n10 规则回溯 n5 69/70；n5 废弃 21/strict pilots；5/20 校验码措辞判定）、05:511–515（旧 4 partial 读法；第二模型未跑、跨模型未验证）、05:277/410/418 与 06:228/239/241 的历史限定、08:8/10/182/249、P2 缓存。均保留“历史时点/条件”与当前结论分开。

#### 6.24.5 逐项建议的十问审查

每行按十问压缩：**真实/复现**；**更简单/现成**；**隐含规则/自主性**；**固定成本（token/维护）**；**误导**；**删除/不做损失**；**决定**。除特别注明外，以下建议不改变授权边界与模型自主判断（不加强制流程、配额或固定步骤）；每行证据见 6.24.2/6.24.4 与三份独立报告。

| 建议 | 审查 |
| --- | --- |
| 六个原生读工具 + 兜底 | 真实：P4 单题少请求/token，A 仍 5/5；现成：包装既有六 CLI verb，无第二状态机；不强制工作流；成本：描述 15,092 B（6.24 基线）；误导：与 Skill 重复、P5 隐藏 bash 不纯；不做损失：退回 shell/HTTP 更贵；**保留**，不扩工具。 |
| 默认 full vs layered/help | 真实：渐进披露权衡存在；更简单：保持 full；新规则：短常驻要求“遇边界查 help”，help 集中于边界题（large 0/10、paging 1/10）；成本：双份 facts 契约 + help；误导：初版短常驻漏默认装页致 large-fact 变贵；不做损失：无已证收益；**保持 full；停止投入，若不做切默认评估可删产品路径**。 |
| v2 字段与版本轴 | 真实：withheld、total/快照、blocked、limits 等修复真实歧义；更简单：复用现有模型/投影；新规则：四五类版本标签易混；成本：描述 7,699→15,092 B、Skill 增长、v2 未测 token；误导：字段越多≠理解（06 B→C/C→D）；不删：honesty/版本字段保留；**保留真实性字段；冻结新增，P2 做消融/精简**。 |
| `pending_evidence` 与逐条映射 | 真实：旧“另有声明但未登记”把声明数当未登记数；更简单：复用现有行，不新增存储；新规则：声明路径集合与 refs 不同，不能相减；成本：每事实一行/计数；误导：缺失路径不在其中（P0-1，已补 refs）；不删：退回旧误读；持久化映射无证据，**放弃现在做**；**保留读面，补 refs 语义**。 |
| 缺失/URL 引用可见性（新） | 真实：三条探针复现；更简单：数据已在 `Refs`，只需显示；新规则：无；成本：每事实一行/计数；误导：不显示会误以为完整/无证据，混合 coverage 误判 full；不做损失：核对依据丢失、coverage 误判；**P0，已修**。 |
| 显式历史读取 + 交接来源 run/归档/冻结 | 真实：历史追溯、交接前提/归档真假；更简单：复用既有 history/run 行，不复制旧正文；新规则：旧版本不构成当前前提，当前/旧版遮罩不同；成本：提示变长、多一个读路由；误导：撤回前正文可读、旧行 `withdrawn=false`（P2 补提示）；不做损失：无法核对旧依据；**保留，补当前状态提示并在试用观察**。 |
| 06 修订对照/生效日/缺口；改排列 | 真实：旧版/笔记/时间混淆有合成证据；更简单：复用操作员视图与投影；新规则：生效≠观察≠入账；成本：视图字段多；误导：`effective_at` 由作者填写、可能缺失；不删：操作员核对需要；默认改排列仅合成信号，**不做**；**保留现有视图，改排列 P2 复验**。 |
| 07 控制台 | 真实：源码有半次保存、导出缺失未显示；更简单：复用 manifest/原子替换；新规则：08/07 范围；成本：小改+测试；误导：未实现写成待核对；不做损失：数据一致性风险（条件 P0）；**§1/§3 已实现（P0-5）；其余按试用触发**。 |
| 评估三套件与更多模型 | 真实：固定材料/评分可复算；更简单：保留材料/评分，runner 迁出；新规则：不接 CI/gate；成本：旧 runner 约 137 KB、维护旧契约；误导：把 v1/旧材料当 v2；不做损失：失去历史对照；**保留材料/评分，修复行尾与过期标注；第二模型本轮不跑**。 |
| 去重/单一来源 | 真实：重复文本可测成本；更简单：保留兜底、只做来源校验；新规则：删规则可能使无工具会话不可读；成本：常驻字节；误导：去重后缺关键语义；不做损失：持续重复；**不全局去重；harness `## Available Tools` 去重 P2 跨产品实验**。 |
| 09/试用口径 | 真实：旧 09 状态过期、07 写成已检查、4 partial 叙述落后 6.15；更简单：保留 P0/P1/P2 骨架，改状态表；成本：文档增长；误导：旧数字当当前、未实现当已核对；不重写损失：错误排期；**09 重写为决策稿；详细审计移入本节；预算分类见 P0-3**。 |
| 新工具 / readiness 分页 / board 改序 | 真实：无逐面调用或真实截断/排列对照数据；更简单：HTTP 全量、`type=limits`、现有排列；新规则：会扩 schema/工具选择或改展示顺序；成本：描述/schema/测试；误导：工具越多≠越好；不做损失：可能多一次 HTTP；**本轮放弃；P2 有数据再议**。 |
| Run 版本 / 逐条映射 / 旧笔记 / 旧交接 | 真实：按版本号与路径级核对有缺口；更简单：brief 归档、来源 run、历史与现有读面可旁证；新规则/存储：新增字段/映射/归档；成本：schema/迁移/读面；误导：无试用需求先加结构；不做损失：便利性而非当前 P0；**P2/暂缓，除试用出现明确需求**。 |

#### 6.24.6 最终分类

**P0（试用前已闭环或明确接受）**

| 编号 | 事项 | 定稿状态 |
| --- | --- | --- |
| P0-1 | 缺失/URL 引用不可见；`declared_evidence` 不覆盖；混合 coverage 误判 full | **已修**：任务书/交接、readiness、CLI、HTTP/survey/graph 的 refs 读面；coverage refs 一律 partial；措辞纠正；真实声明回归。不新增持久化。 |
| P0-2 | `saker_facts` 列表和详情的来源状态 | 共用服务端投影，缺字段留空。[回归用例](../cmd/saker/cli_source_state_test.go) |
| P0-3 | `agentcontext` 门禁失败（误报 + 7 预算）；09 超预算 | **已分类处理**：两类误报修掉；预算按职责/实测 LF 分类登记（不静默上调）；09 压缩为决策稿；Skills 去重与预算结果见 6.24.7。 |
| P0-4 | P1 42/42 旧材料；read-help 冻结 Skill CRLF；05/06/08 当前口径漂移 | **已修/历史化**：42/42、186/186 标旧材料历史；S 侧历史诊断跳过、`--include-historical-s` 可复现；fixtures `.gitattributes` LF + 34 项通过；05/06/08 按 §3 修正。重新冻结/重跑后再引用 S 作当前证据。 |
| P0-5 | 07 §1 设置原子保存、§3 导出缺失清单（条件） | **已实现**：单次清单写入 + 失败回滚/404 vs 500；导出/导入缺失清单展示 + handler/UI 测试；数据面既有，补 UI/断言。未做项见 07。 |
| P0-6 | 09 完成与试用口径 | **已完成**：09 为简洁决策稿并链接本节；旧 09 状态在 09 完成表说明。 |

**P1（有证据的理解/核对成本；试用中验证或紧随修复）**：P1-1 `blocked` 后停 `offset=1`（v2 notice 未复验）；P1-2 首调用读 `run-input`/索引（跳过提示未复验）；P1-3 05/06/08 旧比较口径（**本轮已按 §3 修正**，其余历史数字保留时点说明）。

**P2（有触发再验证）**：P2-1 v2/6.17–6.23 的真实模型理解与 token 成本；P2-2 readiness 撤回行的会话遮罩；P2-3 历史行当前状态提示；P2-4 `refs` 与逐条映射的进一步口径（P0-1 已补读面；持久化映射仍不建）；P2-5 版本命名/`changes.version`/`tx`；P2-6 harness `## Available Tools` 去重；P2-7 暂停的存储/入口（Run 文档/打法版本绑定、逐条证据映射、旧 worker-note 归档、旧 handoff 结构化读）；P2-8 控制台其余项（草稿持久化、两标签页乐观并发、创建幂等、错误边界、性能基线）；P2-9 研究/复用（跨模型对照、board/survey 改排列、新读工具、readiness 完整分页、P4/P5 runner 迁出、`.tmp` 证据入库存档）；P2-10 小边界（缺省 intent 文案、board 行形状、多 id blocked notice、二次裁剪标志、空输入冻结守卫、handoff 旧行 v0/来源缺失措辞、历史 baseline 行不标 baseline）。

**保留**：六原生读工具 + CLI/API 兜底；默认 `full`；Skill/任务书兜底与 trailer；08 来源清单/parity/快照；v2 真实性字段与行为（withheld、截断、`type=page`/`total`/`epoch`、`fact_meta`/来源三态、显式证据窗口/`blocked`、多 id 原子+失败 id、`changes` fields、readiness notice、board limits/真实计数、wake 分段、focus 默认层/240）；四版本轴底层区分、显式历史读取、`fact_version`、`PendingEvidence` 读面与 `refs` 读面、交接来源 run/归档校验、`PrepareRunInput` 冻结；6.17–6.24 的真缺陷修复；06 修订对照/生效日/缺口；07 方向与“数据可靠性优先”原则；评估固定材料与评分；不接 CI/gate、不在 CI 调真实模型。

**放弃（本轮不做；触发前不排期）**：切 `layered` 默认、扩 `saker_help` topic、继续按字节压缩描述、把 Skill 从工具描述生成、删兜底/关键 honesty 语义；新增 `saker_intents` 等读工具；focus 省略层改 all；readiness 立即完整分页；board/survey 全局改序；第二模型本轮；P4 B/C 2×2、P5 默认环境大样本等补充实验（只有要切默认/扩工具/宣称成本/模型无关时才重开）；旧 worker-note 永久归档、旧 handoff 结构化读、逐条证据持久化、Run 文档/打法版本字段（除非试用出现明确需求）；把旧版本/撤回旧正文默认注入任务书或交接；把合成 n=1/单模型/带提示题面成绩当产品收益；用每次结果切默认；为“更多字段/更渐进/更自动”加第二数据库、记忆库、强制笔记、配额、固定打法剧本；为单次情况加模型特判补丁。

**可删除/停止维护**：`saker_help` + layered 产品路径（若试用后仍不计划切默认，删产品路径、保留历史证据）；`cmd/saker` 的 P4/P5 真实模型 runner（约 137 KB，迁到 `eval/` 或归档，保留 `p4_readtools_e2e_test.go` smoke）；`eval/read-help` 冻结 P5 Skill 的“当前基线”角色（冻结为历史；新评估另建并记 SHA）；`05 §6.4` 过期字节表与 05/06/08 旧“当前”数字（标历史或删除；当前基线只留 08 §7）；可选辅助字段（`fact_meta` 的 `tags`/`severity`/`source_ref`、board 读数、readiness `review_id`/`verifier_run`）先测 token/使用再逐项收，不删版本/证据/honesty 字段；`changes.version`/`tx` 观察误读后再改名/省略；`## Available Tools` 重复在 harness 层实验后决定。

#### 6.24.7 试用门槛、观察与停止线（09 决策的详细依据）

**旧 09 项 → 定稿状态（2026-12-16）**（用户 09 草稿 §8 的映射；09 可链接本表而不必重复）：

| 旧 09 项 | 定稿状态 |
| --- | --- |
| 收尾 05/06 独立复审 | 已进行（前次评审 + 本轮反向审查）；P0-1…P0-5 与文档口径问题已记录并处理（6.24.4）。 |
| 检查最终使用的版本 / 全新检出通过文档与上下文检查 | **本轮已闭环**：`agentcontext` 两类误报已修；预算按职责分类登记；`.gitattributes` 固定 docs/Skills/fixtures 为 LF；`check-docs` 31 篇/351 链接通过；verifier 已在独立全新检出复跑并报告（C1；结果见 6.24.8）。 |
| 旧 blocked 4 partial 分歧 | 6.15 已复验：收紧题面后 full 8/10、layered 9/10，两臂都会漏 `offset=2`；旧 4 partial 不作 layered 稳定弱点；v2 notice 未复验（P1-1）。 |
| 默认 full | 确认保留；layered 不切默认。 |
| 第二模型 | 操作员 2026-12-15 决定本轮不跑；跨模型未验证，不用“差异不大”替代证据。 |
| 更正/历史可核对 | 6.22 已实现；本轮 probe 复核当前/旧版本/遮罩/未知版本；边界见 P2-2/P2-3。 |
| 交接/重启记录不完整 | 6.22 已实现来源 run 前提版本、归档校验、输入冻结；有回归；未发现新越权；归档缺失如实报告。 |
| 已知但不阻塞试用的输入边界 | Run 文档/打法版本、逐条映射、旧 worker-note/handoff 保留为 P2-7；缺失 refs 不是“已接受边界”，已列 P0-1 并修复。 |
| 两项设置一起保存 | **已实现**（P0-5：原子单次写入、失败回滚、404/500 区分、测试与故障注入）。 |
| 导出缺失原件 | **已实现**（数据面与响应原本已带 `manifest.missing`/拒绝；P0-5 补 UI 回执与缺失清单展示、handler/项目级断言、离线浏览器验收）。 |
| 07 其余控制台项 | **未实现/未验证**（P2-8：两标签页乐观并发、草稿、创建幂等、错误边界、性能基线等）。 |
| v2/6.17–6.24 模型效果 | **未测**（P2-1）；旧 30/70/140/20、42/42、P4 均为历史条件。 |

- **预算最终值（Lead 在 `internal/agentcontext/corpus.go` 按职责与实测 LF 分类登记，不是统一上调）**：01 57,344（56 KiB）；02 40,960（40 KiB）；04 58,000（保持）；05 204,800（200 KiB）；06 33,000（保持）；07 20,480（20 KiB）；08 81,920（80 KiB）；09 10,240（10 KiB）；AGENTS 8,500（保持）；saker-report 4,096（保持）；commander 45,056、collaborate 40,960。收尾实测 LF：01 54,897；02 38,340；04 56,869；06 30,410；07 19,048；09 ≤10 KiB；commander 44,368；collaborate 39,708；05/08 的最终值见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)。**理由与轨迹**：09 草稿写“本轮不改预算，避免静默抹平”；用户后续裁定分类/重新评估预算（不是统一上调）。检查器两处误报已修；09 压缩为决策稿并把 45 KB 详细审计移入本节，05 因此按 append-only 验证记录重设；01/02/05/07/08 各按职责与实测 LF 单列；04/06 未超限保持。Skills 旧预算本轮前已超（45,812/39,168）；本轮真实去重（commander 毛减约 1.9 KB，含 refs 措辞后为 44,368；collaborate 加入 refs 后 39,708）后，剩余为行为规则、兜底、honesty/版本/blocked/limits/eval/readiness/stop 与测试钉住的约定，继续删会改变行为或丢测试承诺；因此显式设 45,056/40,960 上限（实测 + 小余量，冻结），它是上下文成本守卫，不是“成本已优化”的结论；v2/6.24 的 token 成本仍未测（P2-1）。全部历史证据保留，未为过字节检查删除。
- **进入试用前**：P0-1/P0-2 已修并复测；P0-3 预算按职责分类裁决并落 `corpus.go`/09/08；P0-4 的 42/42/186/186 与 read-help 行尾状态修正；P0-5 已实现（覆盖设置保存/导出恢复）；09 以决策稿为准。
- **试用范围**：一个操作员、一个项目的受监督使用；默认 `full`；不切 `layered`；不新增工具/字段；所有模型读取仍可走 `$SAKER_BIN`/API 兜底。
- **观察指标**：正确性（人工复核）、依据是否可核对、错误是否被发现、未知是否保留、证据不足时是否停手/询问/换路、是否被旧版本/截断/占位误导、首调用与读取成本、失败/超时/重试/压缩后的表现、真实 `truncated`/`blocked`/多 id 触发与恢复、设置保存与导出/导入缺失清单的实际使用。自动分数只作筛查；报告人工口径与 auto/manual 分歧。
- **停止线**：静默丢记录、把新证据归给旧结论、把未确认结果展示为成功、缺失原件不可见、历史版本被当当前前提、同一事实列表/详情状态自相矛盾。遇到即停、复现、修复、复测；不以“已投入”或“样本小”跳过。
- **通过后**：用试用证据决定是否进一步测 layered、是否回收可选字段、是否做 Run 版本绑定/逐条映射；没有触发不排期。

#### 6.24.8 证据索引与复现命令

**报告与探针**（本机 `.tmp`，未入库）：`.tmp/final-review-2/truth/report.md`（P0-1/P0-2 探针与源码定位）、`experiments/report.md`（复算与 §3 逐条清单、§4 十假设）、`decisions/report.md`（建议与十问输入）、`verify/report.md`（09 验证、M1–M5）、`lead-check-projection.log`、`lead-eval-*.log`、`lead-go-*.log`；本轮收尾证据在 `.tmp/final-wrap/`。前次审查：`.tmp/final-review-model-cost/report.md`（97/140、9.5 KB 重复、P5 system prompt）、`.tmp/final-review-experiments/audit-report.md`（复算与降级）；12.4 KB 推导见 `decisions/report.md` A6/B16。

**主要复现命令**：

```powershell
# 读面/账本/控制面
go test ./internal/model ./internal/project ./internal/bundle ./internal/skills -count=1
go test ./internal/api ./internal/retrieval ./internal/ledger -count=1 -timeout 300s
$env:SAKER_HARNESS_DIR='D:\code\cyber-harness'
go test ./cmd/saker -count=1 -timeout 240s
go test ./internal/agentcontext -count=1
# harness 读契约
go -C D:\code\cyber-harness test ./exts/sakerread -count=1
# 文档与评估
node scripts/check-docs.mjs
python -m unittest discover -s eval/p1-display -p 'test_*.py'
python eval/p1-display/check_projection.py
python eval/p1-display/check_projection.py --include-historical-s   # 预期 fail（历史 S 漂移）
node --test eval/p1-display/operator_view.test.mjs
python -m unittest discover -s eval/read-help -p 'test_*.py'
python -m unittest discover -s eval/reading -p 'test_*.py'
python eval/reading/score.py
```

**关键源码**：`internal/ledger/declare.go`、`apply.go`；`internal/model/evidence_read.go`、`model.go`；`internal/api/prompt.go`、`readiness.go`、`agent.go`、`coverage_receipt.go`、`handoff.go`；`cmd/saker/cli.go`、`cli_facts_detail.go`、`hub.go`；`internal/project/project.go`；`internal/bundle/project.go`；`internal/retrieval/query.go`、`context.go`、`graph.go`；`internal/agentcontext/check.go`、`corpus.go`；`web/src/views/Projects.tsx`、`GraphView.tsx`、`web/src/lib/project-transfer.ts`、`web/src/components/ProjectTransferNotice.tsx`。

**关键测试**：`internal/api/evidence_refs_truth_test.go`、`readiness_refs_test.go`、`coverage_receipt_test.go`、`prompt_test.go`、`handoff_fact_visibility_test.go`；`internal/retrieval/context_evidence_test.go`；`cmd/saker/cli_test.go`、`cli_facts_detail_test.go`、`cli_source_state_test.go`、`read_contract_parity_test.go`；`internal/project/settings_update_test.go`；`cmd/saker/hub_settings_test.go`、`project_transfer_test.go`；`internal/bundle/project_test.go`；`web/tests/project-transfer.test.ts`、`project-transfer-ui.test.ts`；`eval/p1-display/test_score.py`、`eval/read-help/test_*.py`；`exts/sakerread` 的 `tools_test.go`、`help_test.go`、`contract_parity_test.go`。

**历史边界**：P5 30/70/140/20、P4、P1 42/42 与 186/186 均为旧契约/旧材料/单模型/小样本；`.tmp` 是本机证据，换机后不能当作仓库证据；第二模型未跑；v2/6.17–6.24 未跑真实模型；当前读契约基线只以 08 §7 为准。

**全新检出复跑（C1，2026-12-16；verifier 独立验证）**：Lead 提交 C1 后，verifier 用 `git clone --no-hardlinks D:\code\saker .tmp\final-wrap\verify\checkout` 与同法克隆 `D:\code\cyber-harness` 为 `checkout-harness`（`core.autocrlf=true`，两克隆 `git status` 干净，HEAD 分别为 `8c3fd9ba…` / `abdbc19f…`），在克隆内以 `SAKER_HARNESS_DIR=…\checkout-harness` 复跑；日志 `.tmp/final-wrap/verify/logs/final/`，完整报告 `.tmp/final-wrap/verify/PHASE2-C1.md`。结果：Go 核心 12 包（model/ledger/store/retrieval/board/skills/verifier/vulnlib/coverage/project/bundle/agentcontext）全部 ok；`internal/api` ok 103.217s、`cmd/saker` ok 23.119s（P5 真/fake runner 默认跳过；`TestReadContract*` 读克隆 harness）；P1 `unittest` 31 项 OK、`check_projection.py` 默认 O 侧通过且 S 诊断显式跳过、`--include-historical-s` exit 1（预期，`[drift]` 可见）、Node 3/3；read-help 34/34 通过（LF 克隆上冻结 Skill 字节/SHA 校验通过）；reading 20 项 + `score.py` 37/37；`check-docs` 31 篇 / 351 链接 / 0 问题；harness `go test ./exts/sakerread` ok 0.739s、`go test ./cmd/cyber-scan -run 'Saker|sakerread'` ok、`gofmt -l exts/sakerread` 无输出，快照 24,118 B / `6d73c1ab…`、六描述 15,092 B（facts 6,461/`02c415a6…`、readiness 2,096/`43b9d2b4…`、layered 3,053、help 389）；web typecheck 通过、1178/1178；离线无头 Chrome `projects-ui.cjs` `passed:true` 41/41、`errors=[]`；P0-1/P0-2/P0-5 与原子性 overlay 探针 PASS（P0-5：500 `project_settings_write_failed`、两项不变、缺项目 404；第 2 次 commit 注入失败仍 200/1 次提交/两项落盘）；LF 属性在克隆内生效（AGENTS/docs/read-help fixtures/Skills 为 `w/lf`；prompt-golden `-text`；普通 `.go` 为 Windows CRLF 检出属正常）。**预期历史范围**：`--include-historical-s` 预期失败且 `[drift]` 可见、旧材料/旧契约结果只作历史、P5 真/fake runner 默认跳过、旧审计探针按设计失效（其覆盖由新测试与独立探针替代）。克隆耗时与工作树不同（`internal/api` 工作树约 86–90s vs 克隆 103.2s；`cmd/saker` 工作树约 16s vs 克隆 23.1s）；`.tmp/final-wrap/verify/` 是本机证据，换机不可作为仓库真值。最终实测字节以 08 §7 与 `internal/agentcontext/corpus.go` 为准；C2 提交后由 verifier 做 quick re-verify。

### 6.25 战场知识原生只读工具（2026-12-17）

- **动因与边界**：任务书的打法索引此前只给标题、适用条件与 ID，正文和来源只能经 HTTP 读取。按“索引→按需读全文”路径新增原生只读工具；只读项目现有战场知识，不改变打法写入/确认/退役/归档或数据模型，也不新造事实/证据。
- **Saker CLI `playbooks`**：`--id` 读一条详情；不带 `--id` 时，`--intent` 走 `/api/experience` 按相关词、前提与结构匹配排序参考条目（不是推荐或必做下一步；排除归档、退役，保留 `dead_end` 供参考），`score`/`match`/`missing_tags` 只是检索信号；确认只作为读时派生加权，不绕过查询或把缺失变成匹配；召回行另输出 `match_method`、`structure_state`、`bindings` 与 `bindings_truncated`，让模型能核对 pattern 绑定（`unknown` 不加分）。省略 `--intent` 时走 `/api/playbooks` 读完整知识表并支持 `--q/--tag/--status/--archived`；列表都用 `--limit/--cursor`，请求带 `projection=index`（不回传正文、结构化 pattern 或确认/整理历史）；详情用 `/api/playbooks/{id}?projection=read`，输出 `type=playbook`（状态、标题、when、outcome、标签/必需标签、内容版本）、`type=playbook_source`（`from_facts` 为 `id` 或 `id@断言版本`，空即未绑定，另给来源 run、来源/内容变化标志与原因）与 `type=playbook_doc` 正文窗口；长正文按 `next_offset` 传 `--doc-offset` 续读，`--doc-limit` 省略或 0 自动适配。正文窗口被预算收窄时给 `notice`，不把未展示正文当空正文。`when`、标签、来源与变化原因裁剪时带 `*_truncated`；pattern 定义、确认/整理历史不进入题目录读面，按 ID 详情走 `projection=read` 同样不返回 pattern；结构状态与绑定只在召回视图可见。参数冲突以退出码 2 拒绝。
- **harness**：注册 `saker_playbooks`，参数为 `id`、`intent`、`q`、`tag`、`status`、`archived`、`limit`、`cursor`、`doc_offset`、`doc_limit`；`saker_help` 增加 `playbooks` topic。full 描述 2,880 B，默认 full 七个工具合计 18,046 B，快照 30,046 B（SHA-256 `ee85a6c2eb8e17f6c065721e27f5f54fd56bd2fd5196f3ac664427b366672c18`）；本节为 2026-12-17 历史时点，此时 layered 仍只缩 `saker_facts`（2026-12-26 起 layered 已覆盖全部八个工具、空 `ids` 数组显式报错，当前基线见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)）。help 描述 385 B、topic enum 七项。既有六个工具的参数、schema 与行为不变，本轮只把 board/readiness 描述中的裸 API 路径改为 `$SAKER_BATTLE` 基址，facts 描述去掉不必要的路由字样；`saker_playbooks` 增加模式冲突与枚举的前置拒绝，并在描述/字段说明里要求首次读正文省略 `doc_limit`、续读原样传上一页 `next_offset`（不做小窗口试探）；HTTP 省略 projection 时保持全量响应。
- **任务书与 Skill**：当时任务书、指挥官环境摘要与两份 Skill 的读工具清单、分页说明和 CLI 兜底加入 `playbooks`；2026-12-24 起任务书只保留只读工具入口，不再列全量打法索引、工具名或 CLI 兜底清单（由工具说明与 Skill 承载）；打法用 `saker_playbooks` 按 id 读正文/来源并召回完整候选。golden 已刷新；parity 仍校验工具名、flags、fallback 与 trailer。
- **执行者接口基址复查（2026-12-17）**：执行者任务书把事实/焦点/意图读取改为 `$SAKER_BATTLE` 项目面路径，事实撤回写改为 `$SAKER_AGENT/facts/<id>/withdraw` 参与者面路径；输入清单和 focus/graph 文件的 `*_query` 与行 `query` 说明去掉 `/api` 接 `$SAKER_BATTLE`。协作 Skill 的完整枚举和派发命令分别使用 `$BATTLE` 和 `$API`，指挥官 Skill 标明裸 `/api` 路由的项目面/参与者面基址；harness 的 board/facts/readiness 描述与 CLI readiness notice 也改为显式项目面基址（描述合计 17,833 → 18,046 B）。`agentcontext` 路由校验通过；预算调整见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)。
- **验证**：新增 `cmd/saker/cli_playbooks_test.go`（表筛选/默认、意图召回、详情/正文重组、窗口、拒绝与 404 带 id）及 harness schema/flag/快照/help 断言；`internal/api`、`internal/skills`、`cmd/saker`、harness `exts/sakerread` 与 `check-docs` 通过。真实模型（2026-12-17，临时隔离实例、当前二进制、`group/smart-split`；单模型/合成环境，不作正式基线）：在增加模式前置拒绝和续读说明后，标记题 3 次、自然总结题 2 次；5/5 答案与来源正确，原生列表/id 详情每次都命中，小 `doc_limit<1000` 次数为 0、模式冲突为 0；但 1/5 用原生 `next_offset` 续读到尾，其余 4/5 在取得索引后改用只读 HTTP 拉整篇正文，绕过原生续读。另 P4 通用只读用例（`saker_facts` 查 3 条 build 事实）通过。压住了小窗口和冲突；bash 可用时的 HTTP 全文快捷路径仍是待决策的使用策略。
- **类似读面审计**：本轮审计时，执行现场资源 `/api/resources`、完整图谱/意图/goal 枚举与 run 输出尾部仍只能经 HTTP 读取，分别属于操作现场资源与运行材料，不是项目战场知识表；详见 [08 §6](08-read-contract.md#6-已知缺口与未决项) 第18项。2026-12-26 起世界知识（内置通用打法）已由原生 `saker_kb` 覆盖，见 §6.28；执行现场资源、完整枚举与 run 输出仍按此处。

### 6.26 任务书瘦身、注释清理与 decider 测试修复（2026-12-24）

- **任务书**：`writeHandoff` 从 4,376 字降到 2,026 字；观察/生效时间、覆盖与 generalization、条件向量、历史兼容值等长解释迁入 `collaborate` Skill 的「事实写入补充」，任务书保留声明命令、完整 schema（含证据对象键名与示例）、身份、断言类型、结论可复核、证据、更正撤回与收口六条核心规则。全量打法索引改为 `saker_playbooks` 工具入口，旧 `## 打法（可选）`、`## 上下文与回收`、`## 证据（原始材料）` 段落删除，证据核心原则并入事实写入。输入指针保留 gating、查询基址、否定结论契约，去掉逐工具分页手册以及工具名/CLI 兜底清单（工具说明与 Skill 承载）；空简报合并为一句；子任务段只留产品规则，模式细节归 harness 工具描述。dispatch golden 全文从 8,278 字降到 4,560 字；协作 Skill 预算从 40,960 B 调到 46,080 B，承载体量在 on-demand 面。
- **注释**：手写源码共 1,449 个文件发生清理，删除约 4.4 万条解释性注释；保留外部 URL 的许可注释、构建标签/linter 指令/shebang；`*.pb.go` 与 `internal/web/static/` 等生成/嵌入产物未动。`web/tests/data-density-views.test.ts` 一条依赖被删注释的断言改为代码级断言。`AGENTS.md` 保留“解释性注释只有附带外部 URL 才保留”。
- **decider**：`TestRunReachesTheModelForAFailedPendingDirection` 的 fixture 补齐 `intent.RunID`、运行状态与 attempts，使 `SettleIntentForRun` 对应当前 run；attention 能读到失败原因。


### 6.27 打法召回来源归属与状态

- **修复**：`ExperienceCandidates` 补 `WithSourceState`，召回恢复 `content_changed`/`source_changed`；`Experience` 加 `tactic_reference`（带 `intent` 且来源跨目标），CLI 召回行输出。harness 描述/快照已同步（见 08 §7）。
- **同步**：两份 Skill、docs/02、Web 退役/归档文案同步为 `tactic_reference`/召回语义。
- **验证**：新增召回状态/跨目标标签测试与 CLI 断言；harness `exts/sakerread` 通过。

### 6.28 世界知识语义与原生只读工具（2026-12-26）

- **语义**：世界知识是内置的通用打法/战术经验（GENERAL TACTICS/PLAYBOOK），与战场知识同类，是可选参考：提供可迁移的判断与替代路线，不是项目事实、前提或证据，也不是必做流程、基础教程或速查表；是否适用由模型按当前目标与现场证据判断。`internal/kb/assets/README.md` 与 `entries/README.md` 按此设定收录与维护判据（稳定 ID、触发情境、正文、适用条件、别名、来源/许可、复核日期；不收低价值 CVE/端口表、教程或项目事实）。
- **读口**：新增第 8 个原生只读工具 `saker_kb`（CLI `kb`），参数 `id|q|tag|limit|offset`；`id` 与检索参数互斥，检索为 offset 分页（无 cursor）。任务书 `## 世界知识`（`kbDir` 配置时出现）与两份 Skill 引导优先用 `saker_kb`，不可用时 `$SAKER_BIN kb` 或 `GET $API/kb?q=…&tags=…&limit=…&offset=…`，先摘要后按 `id` 读正文，不自动加载整库。任务书不再复制 `.saker/kb` 快照（`api.go` 删除 `CopyTo`）；运行期读取已发布最新版本。当时读契约基线（2026-12-26；2026-12-30 的打法召回增量见 §6.29）：full 八工具 descriptions 23,423 B、快照 37,862 B（`17964b05…`）；`saker_facts` full 7,056 B（`b5bf8e76…`）；layered 常驻 11,783 B + help 390 B、快照 14,615 B（`334013e4…`）；`saker_kb` full 3,536 B / layered 1,707 B，详见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)。
- **API**：`GET $API/kb` 检索返回 `entries`（brief：`id`/`title`/`description`/`aliases`/`tags`/`applicability`/`source`/`source_refs`/`license`/`updated_at`/`has_detail`/`n_commands`）与 `total`/`offset`/`limit`/`has_more`；`GET $API/kb?id=<id>` 返回完整 `entry`（含 `detail`）。`q` 多词 AND，`tags` 逗号/重复参数 AND；`limit` 默认 5、最大 20。
- **交接复现与等级**：`doc`/`proof` 的验证配方在 `collaborate/references/facts.md`「结论与等级」定义一次（前置条件 + 最小操作或源码/数据流依据 + 可区分/证伪的预期观察 + 证据引用；原始输出与源码摘录留在原证据文件，不复制进 `doc`）；任务书「结论可复核」只保留一条指向该节的规则。`severity` 仍可选四档，只在有可靠依据时填写，扫描器/模板等级只是证据不是权威，未定级留空并显示「未标注」；`severity_basis` 为可选字符串（≤500 字），不要求必填。更正时省略两者保留旧值；显式 `null` 或空串清除旧值。`saker_facts` 的 `fact_meta` 输出 `severity` 与可选 `severity_basis`（非空才输出；原值最多 500 字符，说明定级依据或为何未定级；输出超过 400 字符时裁剪并给 `severity_basis_truncated=true`，完整值走 HTTP 读面）。
- **验证**：`go test ./internal/api -run 'Prompt|Handoff|Contract|Golden|KB' -count=1`、`go test ./internal/skills ./internal/kb -count=1`；golden 由 `-update-prompt-golden` 重新生成。

### 6.29 打法召回结构化字段与确认加权（2026-12-30）

- **同步**：`saker_playbooks --intent` 的 dead_end、确认加权、required_tags/普通 tags、pattern 固定分与结构字段变更见 §6.25；harness full/layered 描述同步移除“不含 dead_end”并说明新字段与语义。
- **当前基线**：`saker_playbooks` full **4,680 B** / `c2d9bf3c7fbe9c1ecfa56090081de5c17ec9833013ea5794f08887629694e7fa`（原 3,554 B），layered **1,821 B**；八工具 full 合计 **24,549 B**、full 快照 **39,008 B**；layered 常驻 **12,253 B**、layered 快照 **15,085 B**（SHA 见 [08 §7](08-read-contract.md#7-基线full-模式2026-12-26)，旧值见 §6.28）；`saker_help` 390 B，其余七工具未改。
- **验证**：`UPDATE_READ_CONTRACT=1` 刷新两份快照；`go test ./exts/sakerread` 与 `SAKER_HARNESS_DIR=D:\code\cyber-harness go test ./cmd/saker -run TestReadContract` 通过；harness `tools_test.go` 钉住描述与字节基线，Saker parity 钉住 `saker_playbooks` 新字段且旧“不含 dead_end”消失。
