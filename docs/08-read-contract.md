# 读契约来源清单与 parity 守卫（P5 → 读契约 v2 → 读面真实性修复，2026-12-15）

2026-12-30 基线：`sakerread` 的 `layered` 模式覆盖全部八个工具（含 `saker_kb`），常驻工具说明 12,253 B，加 `saker_help` 390 B；完整规则按主题走 `saker_help`。Saker 宿主环境默认设置 `SAKER_READ_HELP=layered`；显式传 `full` 仍可回退到完整常驻说明。当前 `full` 八工具 descriptions 为 24,549 B、快照 39,008 B（`3ea48af5…`）；`layered` 快照 15,085 B（`a74e5418…`），两份快照都有跨仓守卫。下文关于“默认 full、只有 facts 缩短”的数字与描述是当时的历史基线；2026-12-25 的中间值已由本基线取代。

读契约是模型和操作员看到的“读账本”那一面，分布在两个仓库：

- **harness（`D:\code\cyber-harness`，`exts/sakerread`）** 拥有模型可见的 8 个原生只读工具：工具名、JSON schema、参数到 CLI flag 的映射、工具描述（含 `saker_facts` 长描述与 layered 短常驻）、执行与错误文本边界。
- **Saker（本仓库）** 拥有只读 CLI（`saker board|wake|focus|facts|changes|readiness|playbooks|kb` 的 flag、输出记录、trailer）、`SAKER_BIN` 等会话环境、把模型引到这些工具的 Skill / 任务书 / prompt、以及评估代码。

2026-12-17 增补：新增第 7 个原生只读工具 `saker_playbooks`（战场知识：按意图相关词与条件匹配排序参考条目、全表列表、按 id 读正文与来源），详见 [05 §6.25](05-tool-contracts.md#625-战场知识原生只读工具2026-12-17)。2026-12-26 增补：新增第 8 个原生只读工具 `saker_kb`（内置世界知识/通用打法：摘要检索与按 id 读正文；offset 分页），详见 [05 §6.28](05-tool-contracts.md#628-世界知识语义与原生只读工具2026-12-26)。下文中 P5/v2 的旧工具数按当时历史口径保留；当前为 8 个工具。

本文件记录三类工作：P5（2026-12-14）把来源盘清并加一组可离线运行的 parity 测试；读契约 v2（2026-12-15）在不新增工具、不改默认 `full` 的前提下，把读工具输出从有损投影改成可核对字段并补齐截断/分页归属与可执行出路（[05 §6.16](05-tool-contracts.md#616-读契约-v2从有损投影到可核对字段2026-12-15)）；独立审查后的读面真实性修复（2026-12-15）修正了会话检索的假否定、待保全证据、goal 计数以及任务书/交接中的错误承诺（[05 §6.17](05-tool-contracts.md#617-读面真实性修复2026-12-15)）。6.18–6.20 继续修正会话检索遮罩顺序、来源三态、记录版本可见性、note 冲突诊断与焦点截断口径（[05 §6.20](05-tool-contracts.md#620-记录版本note-冲突与跨投影字段一致性2026-12-15)）；6.22 增加历史版本按引用读取与交接前提版本；6.23 纠正 `pending_evidence` 的读面表达（声明路径集合不是未登记清单），并记录逐条映射的 P1 评估（[05 §6.23](05-tool-contracts.md#623-pending_evidence-读面表达纠正与逐条映射评估2026-12-16)）；6.24 是最终反向审查与工程收尾：P0-1 引用读面（`refs` 在任务书/交接、CLI、readiness、coverage 可见）、P0-2 CLI wire 派生值、P0-5 设置原子保存与导出/导入缺失清单，以及当前基线复测（[05 §6.24](05-tool-contracts.md#624-最终反向审查与工程收尾2026-12-16)）；6.28 新增原生 `saker_kb` 与“世界知识=通用打法”语义（[05 §6.28](05-tool-contracts.md#628-世界知识语义与原生只读工具2026-12-26)）。当前 Saker 宿主默认 `SAKER_READ_HELP=layered`（全部八个读工具短常驻 + `saker_help`），显式 `full` 回退到八个工具的完整常驻描述；layered 的 A/B 历史与整合结果见 [05 §6.12–6.15](05-tool-contracts.md#612-p5-读契约单一事实来源与-saker_facts-分层-help-ab2026-12-14)。

**历史基线（2026-12-15，6.20 后，仅作历史）**：6 个 full 描述合计 12,064 B（v2 时点 9,846 B；6.17 后 11,296 B），其中 `saker_facts` 4,000 B、`saker_focus` 2,156 B、`saker_changes` 1,431 B；layered 短常驻 1,979 B、`saker_help` 描述 389 B；full 快照 `exts/sakerread/testdata/read-contract.json` 20,278 B，SHA-256 `e1d09254f5a1c13ced6828d33903ff9b44098d771d4c4c5b1b86df638de52f9f`。**当前基线以 [§7](#7-基线full-模式2026-12-26) 为准。** 六个 verb 的 CLI flag 集合、schema 属性、harness 实际发出的 flag 集合仍三方一致；trailer 四个字段/顺序未变；当前 Skill/prompt 已同步，冻结的 `eval/read-help` 夹具与历史结果保持 P5 原样。

## 1. 改动

### 1.1 P5（2026-12-14）：来源清单与 parity 基线

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| harness | `exts/sakerread/contract_parity_test.go` | full 模式快照校验；schema↔args↔flags 的 within-harness parity；facts doc/evidence 四参数；分页能力表；描述 trailer 字段 |
| harness | `exts/sakerread/testdata/read-contract.json` | 默认 full 模式读契约快照（P5 时点 15,470 B，`saker-read-contract/1`；v2 后 18,055 B） |
| Saker | `cmd/saker/read_contract_parity_test.go` | 跨仓 parity：AST 取 CLI flags、真实 `cliWriter.finish` trailer、Skill/eval 名称全覆盖、prompt/golden 已出现名称校验、分页声明、fallback verb、参数值形状、facts 详情协议 token |
| Saker | `docs/08-read-contract.md` | 本文件：来源清单、生成/手写边界、实际运行记录、已知缺口 |

P5 未改 `exts/sakerread/tools.go`、`tools_test.go`、help 实现文件、`cmd/saker/cli.go`、Skill、prompt、评估文件与历史结果；只做来源盘点与 parity 守卫。

### 1.2 读契约 v2（2026-12-15）：从有损投影到可核对字段

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| harness | `exts/sakerread/tools.go` | 六个 full 描述重写为 v2 契约（focus 默认层/withheld、facts `type=page`/`fact_meta`/`type=evidence`/blocked 后续 offset/多 id 原子、changes fields、readiness 字段/notice、board limits/读数、wake 分段 notice、`has_more=false` 忽略游标）；`focus.layer` enum 增 `focus`；layered 短常驻同步；不新增工具 |
| harness | `exts/sakerread/tools_test.go`、`help_test.go`、`contract_parity_test.go` | 新增 `TestToolDescriptionsStateTheReadContractV2`、`TestReadContractSnapshotFocusLayerEnumIncludesFocus`；更新 full 基线字节/SHA、layered 诚实语义与同源断言 |
| harness | `exts/sakerread/testdata/read-contract.json` | 刷新 full 快照（18,055 B；SHA 见上） |
| Saker | `cmd/saker/cli.go`、`cli_test.go` | focus 默认层/withheld/摘要、facts page/flag、changes fields、readiness 字段/notice、board 读数/limits/frontier、wake 分段 notice、多 id 错误含 id；`cliFail` 保留包装错误文本 |
| Saker | `cmd/saker/cli_facts_detail.go`、`cli_facts_detail_test.go` | `fact_meta`、显式证据窗口的 `type=evidence`/`unavailable`/部分 notice、blocked 后续 offset、多 id 失败即整批失败 |
| Saker | `internal/api/focus.go`、`internal/retrieval/focus.go`、`internal/api/focus_withheld_test.go` | 会话 focus 对 changed/withdrawn/missing 行的 `withheld` 占位与字段清理；磁盘 `redactFocusProse` 同源 |
| Saker | `internal/api/prompt.go`、`internal/api/prompt_contract_test.go`、`internal/api/testdata/prompt-golden/dispatch-and-commander.json` | 无挂载/参考/固定事实时可跳过 run-input/context、优先原生读工具；截断指引按工具区分；golden 更新 |
| Saker | `internal/skills/assets/{commander,collaborate}/SKILL.md`、`internal/skills/skills_test.go`、`cmd/saker/read_contract_parity_test.go` | 当前 Skill 同步 v2 读法；新增 `TestReadContractV2RecordTokens` 把描述里的 v2 token 与 CLI 输出源码对接 |
| Saker | `docs/01-architecture.md`、`docs/02-key-mechanisms.md`、`docs/04-harness-design.md`、`docs/05-tool-contracts.md`、`docs/06-reading-context.md`、`docs/08-read-contract.md`、`docs/09-state-models.md`、`eval/read-help/README.md` | 当前行为、历史口径与基线说明 |

v2 未改：6 个工具名/verb/顺序、CLI 六个读 verb 的 flag 集合（focus 参数值增 `focus` 别名）、trailer 四字段与顺序、默认 `full`、`saker_help` 机制、未新增 readiness 分页、未改 `## Available Tools` 去重、未改冻结的 `eval/read-help` 夹具与历史 P5 结果；**未调用真实模型**。

### 1.3 读面真实性修复（2026-12-15，独立审查后）

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| Saker | `internal/retrieval/query.go`、`session_query_test.go` | 会话查询先按冻结快照的原始字段匹配/排序，再遮罩；被遮罩的命中仍计入 `total` 和分页位置，返回占位行不泄露旧正文 |
| Saker | `cmd/saker/cli.go`、`cli_facts_detail.go`、`internal/board/board.go`、`prompt_digest.go`、`internal/api/readiness.go` | 原生事实列表/详情 head 与 readiness 在非零时输出 `pending_evidence=N`；goal counts 用真实总数并输出 `closed`、`goals.open`/`goals.needs_review` 的 `type=limits` |
| Saker | `internal/api/prompt.go`、`internal/api/handoff.go`、`internal/api/api.go`、`internal/api/agent.go` 的 facts 摘要、`internal/board/board.go`、`cmd/saker/cli.go`、`internal/decider/decider.go`、`internal/skills/assets/{commander,collaborate}/SKILL.md` | 修正“正文照录”、任务书摘要截断标记、旧历史正文的可读性承诺、交接任务书路径、交接最新 30 条、交接等待条件的历史定性、worker-note 注入契约、登记参与者/执行者任务来源、线索用词与 HTTP 摘要的待保全证据 |
| harness | `exts/sakerread/tools.go`、相关测试与快照 | 描述同步 `pending_evidence`、goal 计数/limits、hot 不是真值、review 引用只代表通过、changes 的 `version` 是记录版本；快照刷新到 19,510 B（6.20 后 20,278 B） |

本轮不新增工具、参数、schema、默认层或模型调用规则；不改变旧版本正文只对操作员开放的产品边界。若要让执行者读取旧断言正文、保存旧正文快照或统一所有读面为单一记录形状，仍需先做产品决定。

### 1.4 记录版本、note 冲突与跨投影一致性（2026-12-15，6.20）

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| Saker | `cmd/saker/cli_facts_detail.go`、`cli_facts_detail_test.go`、`cli_record_version_test.go` | `saker_facts --ids` 的 fact 头在 `claim_version` 旁输出 `record_version`（取自 `/api/facts/{id}` 顶层 `version`）；withheld 行不输出任一版本；真实投影→CLI 焦点测试验证 240 前缀 + 省略号与 `record_version` |
| Saker | `cmd/saker/cli.go`、`cli_test.go` | `saker_focus` 可见行输出 `record_version`（缺失省略）；CLI 的 title 仍按通用 80 短字段上限，summary 保留投影 240（防御性长字段上限 400 只在绕过投影的 fixture 中触发） |
| Saker | `internal/api/agent.go`、`agent_test.go`、`source_state_test.go`、`revisions_test.go` | 参与者 `factView` 增 `severity`/`source_ref`，保留 `confidence_state`/`proof_state`；withheld 不泄露这些字段 |
| Saker | `internal/store/notebook.go`、`notebook_test.go`；`internal/api/api.go`、`notebook_test.go` | 事实引用校验失败返回 `*NoteFactConflict`（仍 wrap `ErrNoteConflict`、HTTP 仍 409），区分 `fact_not_found` 与 `record_version_changed`，带 fact id、提交/当前记录版本；HTTP body 同步字段 |
| Saker | `internal/skills/assets/commander/SKILL.md`、`internal/skills/skills_test.go` | `fact_versions` 用 `record_version`（facts ids/focus 或 `/api/facts/{id}` 顶层 `version`），不用 `claim_version` 猜；409 按 fact id/当前记录版本重读；changes `version` 是事件写行后的记录版本 |
| harness | `exts/sakerread/tools.go`、`tools_test.go`、`help_test.go`、`testdata/read-contract.json`；Saker `cmd/saker/read_contract_parity_test.go` | facts/focus/changes 描述与 layered 短常驻同步；描述字节/SHA、layered 字节、快照刷新；跨仓 token/快照校验更新 |

本批不改 `internal/retrieval/semantic.go` 的 6.18 实现、不开放旧版本正文、不改 `claim_hash`/数据真值语义、不新增工具/参数；`record_version`/`claim_version`/`snapshot_version`（epoch/seq）/note `version` 的区分与跨投影表见 [05 §6.20](05-tool-contracts.md#620-记录版本note-冲突与跨投影字段一致性2026-12-15)。历史读取、handoff 前提版本与 pending 语义留下一批。

### 1.5 历史版本按引用读取与交接前提版本（2026-12-16，6.22）

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| Saker | `internal/store/fact_read.go`、`internal/retrieval/fact_version.go` | 在同一把锁下读取当前事实与版本日志；按 `claim_version`（该断言最后一行）或 `record_version`（精确行）选择历史版本；当前选择保持当前投影，未知/缺失版本 404 且不回退；不写账本 |
| Saker | `internal/api/api.go`、`fact_version_test.go` | `GET /api/facts/{id}` 增加互斥 `claim_version`/`record_version` 与 `historical`/`selection`/`requested_*`/`current_*`/`record_version`/`claim_version`/`claim_hash`；会话仍 `withheld` 当前行、`reviews=[]`，历史行原值返回且带当时证据；操作员保留 reviews；新增 `GET /api/runs/{id}` 单 run 读 |
| Saker | `cmd/saker/cli.go`、`cli_facts_detail.go`、`cli_facts_version_test.go` | `facts --ids` 增加 `--claim-version`/`--record-version`（互斥、单 id、正数）；显式选择输出 `type=fact_version` 行与所选版本详情；默认输出不变；非法参数不发起请求 |
| Saker | `internal/api/handoff.go`、`handoff.go` 相关测试 | 交接首屏/撤回标记/索引改口：旧断言可按显式版本核对但不构成本轮当前前提，旧版核验记录仅操作员；新增来源 run 冻结前提版本段（断言/记录版本 + 当前差异 + 读法，不复制正文）；`writeHandoffFacts` 不再把缺键打成 v0；归档改称“脱敏副本”，按 `BriefArchive` 摘要/字节校验文件并报告 verified/missing/mismatch/unchecked |
| Saker | `internal/store/input.go`、`input_test.go`；`internal/model/model.go` | 重复 `PrepareRunInput` 不再覆盖已冻结版本：不变时幂等，拟冻结值变化时 `ErrRunInputFrozen`；`context_fact_versions` 注释改为显式选择的记录版本 |
| Saker | `internal/skills/assets/{commander,collaborate}/SKILL.md`、`internal/skills/skills_test.go`；`internal/decider/decider.go`、prompt golden；`docs/01-architecture.md`、`docs/02-key-mechanisms.md`、`docs/06-reading-context.md` | Skill/prompt/文档说明旧版本显式读取入口、当前断言仍是唯一当前前提、来源 run 版本、context 仅记录版本与未覆盖边界 |
| harness | `exts/sakerread/tools.go`、`contract_parity_test.go`、`tools_test.go`、`help_test.go`、`testdata/read-contract.json` | `saker_facts` 增加两个可选整数属性与描述/layered；互斥双参数、单 id、0 校验；快照/字节/哈希/快照属性与 flags 刷新；`readContractAllFlags` 以单参数样本并集记录互斥 flag，不要求一次调用同时发出两者 |

本批不新增工具/实体/表/固定流程，不改 `internal/retrieval/semantic.go`、`claim_hash`、数据真值来源字段与历史行；不复制旧正文。仍保留：旧 `worker-note`、旧 handoff 结构化读取、run 起始文档修订、playbook 内容版本、run 内实际读取的版本映射未见新记录；fact history/revisions/compare 仍只对操作员开放。

### 1.6 `pending_evidence` 读面表达纠正与逐条映射评估（2026-12-16，6.23）

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| Saker | `internal/model/evidence_read.go`、`evidence_read_test.go`、`model.go` | 只读派生 `EvidenceReadout`（`evidence`、`declared_evidence`、`declared_evidence_paths`、`evidence_incomplete`、`evidence_note`）；`PendingEvidence`/旧 JSON 键保留且不回写；明确声明路径集合不是未登记子集、计数不可相减 |
| Saker | `internal/api/readiness.go`、`readiness_pending_test.go` | readiness premise 输出 `evidence`/`declared_evidence`/`evidence_incomplete`/`evidence_note`，不再输出 `pending_evidence`；声明路径不进 readiness |
| Saker | `internal/api/agent.go`、`evidence_read_test.go`、`tools_test.go` | `factView`/`factJSON` 输出声明路径与计数/说明，不再输出原始 `pending_evidence`；withheld 行不输出任何证据字段 |
| Saker | `internal/api/prompt.go`、`prompt_test.go`、`testdata/prompt-golden/dispatch-and-commander.json` | 任务书/交接事实行按 M=0、部分保全、完整、无证据分别表述；声明路径标「其中可能已有登记项」；M=0 不再说「收口时才登记」；withheld 行不进入证据段；prompt golden 刷新 |
| Saker | `internal/retrieval/context.go`、`query.go`、`context_evidence_test.go`、`graph.go`、`graph_page.go` | context survey 清空原始字段并在 `survey.declared_evidence` 给读面；声明路径截断 5 条时保留全量计数与截断标记；graph 节点清空原始字段，`fact_meta` 给同一读面 |
| Saker | `cmd/saker/cli.go`、`cli_facts_detail.go`、`cli_test.go`、`cli_facts_detail_test.go` | facts 列表/详情头与 readiness 输出新字段，不输出 `pending_evidence`/声明路径 |
| Saker | `internal/skills/assets/{commander,collaborate}/SKILL.md`、`internal/skills/skills_test.go` | 说明声明路径未完整保全时的含义、不能指出具体未登记项、不能相减猜缺失项；更新 pin |
| harness | `exts/sakerread/tools.go`、`tools_test.go`、`help_test.go`、`testdata/read-contract.json` | facts/readiness/layered 描述改为 declared-evidence 语义并刷新快照、字节/SHA 与 layered 上限检查 |
| 文档 | `docs/01-architecture.md`、`docs/02-key-mechanisms.md`、`docs/05-tool-contracts.md` §6.23、本文件 | 当前读面口径、evalstop/coverage_receipt 的 pending 用途与 P1 逐条映射边界 |

本批不新增工具、参数、schema、持久化结构/字段/表；不改 `PendingEvidence` 存储、`claim_hash` 与历史行；`evalstop`/`coverage_receipt` 的 pending 用途不在本批改动范围内（见 §6 第 16 条与 [05 §6.23](05-tool-contracts.md#623-pending_evidence-读面表达纠正与逐条映射评估2026-12-16)）。

### 1.7 引用读面与 CLI 派生值（2026-12-16，6.24）

最终反向审查发现 P0-1（缺失文件/URL 引用只在 HTTP `factView` 可见）与 P0-2（CLI 列表对 wire 已确认的派生值重算而误报）；本轮补读面、不改持久化。详细审计与修复前后状态见 [05 §6.24](05-tool-contracts.md#624-最终反向审查与工程收尾2026-12-16)。

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| Saker | `internal/model/evidence_read.go`、`model.go`、`evidence_read_test.go` | 读面语义澄清：`evidence` 是已登记证据数；`declared_evidence`/`declared_evidence_paths` 只覆盖保留的**可解析文件声明路径集合**（不是完整声明集合、不是未登记数）；缺失文件/URL/artifact 由 `refs` 单独表达，从不计入证据；`evidence_note` 文本未改 |
| Saker | `internal/api/prompt.go`、`prompt_test.go`、`handoff_fact_visibility_test.go`、`evidence_refs_truth_test.go` | 任务书/交接在证据/声明行后追加 `引用：另有 N 项引用无已登记原件（不计入已登记证据）：file:…、url:…、artifact:…`（240 rune 列表截断、N 为全量）；refs-only 打印 `证据：已登记 0 条` + 引用行；无 refs/pending 的事实字节不变；withheld 与 withdrawn 行都不暴露 refs；真实 `DeclareStructured` 回归覆盖 missing-only/mixed/URL-only |
| Saker | `internal/api/readiness.go`、`readiness_refs_test.go` | premise 增 `refs:[{scheme,locator}]`（`omitempty`，与 factView 同形），只在 `status="recorded"` 行输出；`withdrawn`/`missing` 行不输出；操作员/会话同形；声明路径仍不进 readiness |
| Saker | `internal/api/coverage_receipt.go`、`coverage_receipt_test.go` | refs 一律使回执 partial：refs-only 沿用“只有引用，没有可核对的原件”；混合/refs+其他为“另有引用没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）”；pending/refs、clue/refs、不可校验证据行在原有理由后追加同一子句；`full` 仅当 `Refs` 为空、`PendingEvidence` 为空、所有 `EvidenceIDs` 可解析可校验且 kind 可作结论材料（修复前混合场景误判 `full`；纯 refs 原本已 partial） |
| Saker | `internal/retrieval/context.go`、`query.go`、`graph.go`、`context_evidence_test.go` | 仅注释/测试：survey 活行已有 `refs`、withheld 不输出，`survey.declared_evidence` 只覆盖保留的声明文件集；graph `fact_meta.ref_count` 与 **full 投影** fact 节点 `refs`（`projection=graph` 按契约省略 refs 列表、不记入 `details.omitted`，只保留 `fact_meta.ref_count`；full 投影超预算裁剪时 `details.omitted` 才标 `refs`）；无新字段 |
| Saker | `cmd/saker/cli.go`、`cli_facts_detail.go`、`cli_test.go`、`cli_facts_detail_test.go`、`cli_source_state_test.go` | P0-1：列表行 `summary_truncated` 后、`fact_meta` 末尾、readiness premise 的 evidence/声明块后（`reason=` 之前）在 refs 非空时输出 `refs_count=N`、`refs=<逗号分隔 file:/url:/artifact:>`、截断时 `refs_truncated=true`（连接后 400 rune、计数全量）；无 refs 行字节不变；withheld 不输出 refs，未遮罩的 withdrawn 行（操作员/显式历史读）仍按 refs 输出；不输出声明路径/`pending_evidence`。P0-2：列表行/详情头/withheld 行优先用 wire 的 `withdrawn`/`confidence_state`/`proof_state`，缺失字段留空；`withdrawn_at` 不合成；显式 observed/dynamic 列表与详情都打印 `declared` |
| harness | `exts/sakerread/tools.go`、`tools_test.go`、`help_test.go`、`testdata/read-contract.json` | facts/readiness/layered 描述补 refs 字段、紧凑格式、400 字符截断、不计入证据、withheld vs 未遮罩 withdrawn 区别、及其余读投影派生值；快照刷新为 24,118 B / `6d73c1ab…`（见 §7） |
| Saker | `internal/skills/assets/{commander,collaborate}/SKILL.md`、`internal/skills/skills_test.go` | 同步 refs 读面与 `declared_evidence` 口径；保留既有行为规则与 pin |
| 文档 | `docs/01-architecture.md`、`docs/02-key-mechanisms.md`、`docs/05-tool-contracts.md` §6.23/§6.24、本文件 | 当前读面口径、P0 修复与历史边界 |

本批不新增工具、参数、schema、持久化结构/字段/表，不改历史行/`claim_hash`；操作员 `GET /api/facts/{id}` 对未遮罩 withdrawn 行仍带存储的 refs（既有行为，未改）；只有 prompt/handoff/readiness/withheld 读面按上述规则不暴露 refs。

## 2. 来源清单

| # | 来源 | 拥有什么事实 | 如何派生 / 校验 | 当前缺口 |
| --- | --- | --- | --- | --- |
| 1 | harness `exts/sakerread/tools.go` 的 `*Args` 结构体 + `coretool.Def`/`SchemaOf` | 参数名、JSON 类型、可选性、`focus.layer` enum（`hot,warm,cold,focus`）与默认层描述、`ids` 为 string 数组、`doc_*`/`evidence_*` 与 `claim_version`/`record_version` 为 integer、`additionalProperties=false` | **生成**：由 Go 结构体经 `coretool.Def`/`SchemaOf`（jsonschema Reflector）生成，enum 来自 tag。harness `TestReadContractSchemaPropertiesMatchFlags` 校验 schema 属性集 == args 字段集、`required` 为空；快照保存完整 schema；`TestReadContractSnapshotFocusLayerEnumIncludesFocus` 与 `TestFocusSchemaCarriesTheLayerEnum` 锁定 enum 与“省略/focus=hot+warm”描述 | 条件约束无法表达（facts 的四个详情窗口与两个版本选择器只能与恰好一个 `ids` 一起用、两个版本选择器互斥；playbooks 的 `doc_offset`/`doc_limit` 只能与 `id` 一起用）；跨仓不生成 Saker flag |
| 2 | harness `tools.go` 的 `*Flags` + `decodeArgs` | 每个参数发出的 `--flag`；未知参数被拒绝；`limit`/`--since` 的 0 与负值语义；`focus.layer` 接受 `focus` 并原样透传；版本选择器 0/负数/互斥/多 id 在运行 CLI 前拒绝 | **手写**：`wakeFlags`/`focusFlags`/`factsFlags`/`changesFlags`/`playbooksFlags`/`kbFlags`/`readinessFlags`/`appendFactDetailFlags`/`appendLimit`。`TestReadContractSchemaPropertiesMatchFlags` 逐属性发单参数检查（版本选择器自动带一个 id）、全参数样本检查不发出 schema 外 flag、重复 flag 检查；`readContractAllFlags` 从单参数样本并入互斥的 `--record-version`；快照记录 `flags`；`TestReadContractFactsVersionSelectors` 锁定拒绝组合 | flag 值编码跨仓各写一份（`ids` 逗号串、`since`/版本十进制 uint64、字符串 trim）；没有共享 codec |
| 3 | harness `tools.go` 工具名/verb/注册顺序 | 8 个 `saker_*` 名、对应 CLI verb、顺序 board,wake,focus,facts,changes,readiness,playbooks,kb | **手写**常量 + `newTools`。harness 快照测试锁顺序与 verb 映射；Saker `TestReadContractToolNamesInSkillsPromptsAndEval` 扫 Skill/eval 并核对 prompt/golden 已出现的名称 | 没有生成式名称 enum；靠快照 + 两侧测试约束 |
| 4 | harness `tools.go` 描述常量（含 `factsToolDescription` 长描述、`factsLayeredDescription` 短常驻与 `help.go` 的 `helpToolDescription`） | 参数说明、分页/截断/错误语义、四行 trailer、facts 列表 page/`fact_meta`/显式证据行/blocked 续读、多 id 原子失败、changes fields、readiness 字段/notice、board top-N/`limits`/读数、wake 分段 notice 与游标归属、`has_more=false` 忽略游标、6.24 的 refs 字段与读投影派生值 | **手写**。快照记录 full 完整文本 + `description_bytes` + `description_sha256`；harness 快照测试逐字节校验；`TestToolDescriptionsStateTheReadContractV2` 钉住八描述的 v2/playbooks/kb 语义 token；`TestReadContractDescriptionsCarryTrailerFields` 检查四个 trailer 字段；`TestReadContractHelpMirrorsFullDescriptions` 校验 layered 下 `saker_help(topic)` 返回同一份 full 描述、facts 等常驻变短且八个 schema 不变；Saker `TestReadContractV2RecordTokens` 把描述里的 v2 token 与 CLI 输出源码对接 | 散文只能做 token 级校验；预算常量（16/32 KiB、默认 10 行、evidence 预留）不在描述里；完整记录字段布局/顺序不在快照；共享 trailer/错误指南在八个描述里重复，未去重 |
| 5 | Saker `cmd/saker/cli.go` 的 8 个读 verb handler（含 `kb`）与 `newCLIFlags` | 每个 verb 的 `flag.FlagSet` 定义；facts 另有 `--claim-version`/`--record-version`；公共连接 flag `--base/--token/--project` | **手写**。Saker `TestReadContractCLIFlagsMatchSnapshotSchema` 解析 `cli.go` AST：从 `runCLIWithIO` 的 switch 取 verb→handler，从 handler 内 `fs.String/Int/...Var` 取 flag 名；与快照 `flags`、schema 属性（snake_case→kebab-case）比对；只忽略公共三 flag，且公共集合被锁定为 `{base,token,project}` | AST 只跟 handler 内 `fs.*` 字面量注册，helper 里注册 flag 需扩展解析器；`reviews`/`declare` 有意不在原生集合（见 §6） |
| 6 | Saker `cli.go` 的参数值形状（layer switch、ids split、since 解析） | `focus.layer` 接受 `focus/hot/warm/cold`（省略与 `focus` 同义）；`--ids` 逗号分隔；`--since` 解析为 uint64 | **手写**。`TestReadContractCLIArgumentShapes`：用 AST 取 `cliFocus` 的 `switch layerName` case 集合，与快照 enum 比对（v2 两边都含 `focus`）；断言 `ids` schema 为 string 数组且 CLI 用 `strings.Split(*ids, ",")`；断言 `since` 为 integer 且 CLI 用 `strconv.ParseUint(s, 10, 64)` | 其余标量只由各自单测覆盖，没有完整的 schema type ↔ flag kind 表 |
| 7 | Saker `cli.go` 与 `cli_facts_detail.go` 的输出记录 | 每行 `type=…` + 固定顺序 `key=value`；v2 新增/变更的记录：`page`、`fact_meta`、`type=evidence`、`limits`、`capacity`/`coordination`/`coordination_entity`/`run_attention`/`progress`、分段 `notice`、withheld 行、`fields`/`tx`/`reason`、readiness 行字段；6.28 增 `kb_page`/`kb`/`kb_command`/`kb_detail`；6.24 增 `refs_count`/`refs`/`refs_truncated`（列表行、`fact_meta`、readiness premise）与列表/详情优先读 wire 派生的 `withdrawn`/`confidence_state`/`proof_state`；facts 详情 `fact_doc`/`fact_evidence`/`next_offset`/`blocked`/`unavailable`/续读 notice；6.22 显式版本选择先输出 `type=fact_version` 行（`historical`/`selection`/所选与 `current_*` 版本/`claim_hash`/`requested_*`）；多 id 错误带失败 id | **手写**：`cliRecord`/`cliRecordText`/`cliRecordProse`/`cliField`/`cliLongField` 与 `renderBoard`/`renderFocus`/`renderFacts`/`renderChanges`/`renderReadiness`/`renderFactDetails` 等。Saker `TestReadContractFactsDetailProtocol` 与新增 `TestReadContractV2RecordTokens` 做 token 级交叉检查；6.22 另有 `TestCLIFactsExplicitVersionRead`/`TestCLIFactsVersionFlagsInvalid` 覆盖选择行、默认输出不变与非法参数；其余由 `cli_test.go`、`cli_facts_detail_test.go` 逐字段锁定 | 记录字段本身没有“全字段 golden/快照”：`TestReadContractV2RecordTokens` 只查描述 token 出现在 CLI/详情源码中，不校验顺序/组合/边界值；逐字段与顺序靠 Saker CLI 测试，跨仓只覆盖部分 token |
| 8 | Saker `cli.go` 的 `cliWriter.finish` 与输出预算常量 | 末尾固定四行：`truncated`、`dropped`、`has_more`、`next_cursor`（按此顺序）；截断时 `next_cursor` 清空而 `has_more` 保留；完整页原样透传游标；默认页 10 行、单页 16 KiB、wake 32 KiB；wake 分段丢行追加 `type=notice section=… dropped=N`（预留 128 B，不改游标规则） | **手写**。Saker `TestReadContractCLITrailerMatchesSnapshot` 直接用真实 `newCLIWriter`/`finish` 生成三种情形（完整非分页、完整分页、显示截断），解析真实输出 key/顺序/值与快照 `trailer.fields`、描述里的四个字段比对；`TestCLIWakeSectionDropNotices` 覆盖分段归属；harness 快照锁 `trailer.fields`；描述必须写出四个字段 | 预算常量与默认页大小不在快照/描述中；`wake` 的 trailer 游标来自 focus 段服务端分页（wake 自身无 limit/cursor），任一段显示截断仍清空该游标，见 §6 |
| 9 | Saker `internal/aopexec/sessionenv.go` + harness `exec.go` | `SAKER_BIN`/`SAKER_AUTH`/`SAKER_BATTLE`/`SAKER_SELF` 等 per-turn 环境；非 0 退出保留 exit code/stderr；缺环境、超时、取消的明确错误；多 id 失败时错误文本含失败 id | **手写**两侧。harness `exec_test.go` 覆盖 argv/env/cwd/exit/超时；`p4_readtools_e2e_test.go` 真实会话冒烟；描述 `errorGuide` 说明错误不入空结果；Saker `TestCLIFactsByIDErrorNamesFailedID` 覆盖带 id 的包装错误 | 环境变量名、错误文案与 `error=<status> <body>` 形状跨仓手写，无结构性 parity；单个错误 body 仍被 `cliConn.get` 裁到 200 rune（§6） |
| 10 | Skill：`internal/skills/assets/commander/SKILL.md`、`collaborate/SKILL.md` | 读工具入口/发现、名称、`board/wake/readiness 不分页`、trailer 读法、`$SAKER_BIN`/`$SAKER_BATTLE` 兜底、判断与协作规则；v2 同步 focus 默认层/withheld、facts page/`fact_meta`/evidence 行/blocked 多 id、changes fields、board limits/读数、readiness 字段/notice、run-input 可跳过；6.22 同步旧断言/旧记录版本显式读取、`GET /api/runs/<id>`、当前断言仍是唯一当前前提、旧版核验记录仅操作员；6.24 同步 `refs`/`refs_count`/`refs_truncated` 读面与 `declared_evidence_paths` 口径（保留声明文件集，不含缺失/URL/artifact 引用）；6.28 加入 `saker_kb`、offset 分页与“世界知识=通用打法”语义 | **手写**。既有 `internal/skills/skills_test.go` 逐句 pin，v2、6.22 与 6.28 新增若干断言；`TestReadContractToolNamesInSkillsPromptsAndEval`（Skill/eval 八个名称全覆盖，prompt/golden 只校验已出现名称均注册）、`TestReadContractSkillPaginationAndFallback`（不分页声明↔schema 的 limit/cursor；kb 的 limit/offset；trailer 规则；fallback verb 列表 ⊆ CLI 读 verb 且覆盖八个） | trailer/API 兜底协议与 v2 细节仍与工具描述重复保留（无 native 工具时必需）；API 路由清单未逐条校验；冻结的 `eval/read-help` Skill 仍是 P5 版本（历史对照，不改） |
| 11 | Saker 控制面读 API 与 API 兜底协议：`internal/api` 读 handler + Skill/prompt 中的 `$SAKER_BATTLE` 与 curl 路由 | `/board`、`/focus`、`/facts`、`/facts/{id}`（含 `claim_version`/`record_version` 显式历史读取、`historical`/`selection`/`current_*` 与所选版本证据）、`/changes`、`/intents/{id}/readiness`（含 `target_entity_refs`、`effective_at`、`review_id`/`verifier_run`、`premise_out_of_scope` 与 `?verify_bytes=1`）、`/runs`、`/runs/{id}`、`/state` 等读路由、字段、权限与 404 面；无 native 工具会话的 URL 兜底入口 | **手写**两侧（Saker handler + Skill/prompt 文案）。handler 由 `internal/api` 单测与 `cmd/saker` 的 httptest 路由 fixture 间接覆盖；v2 新增 `internal/api/focus_withheld_test.go`，6.22 新增 `fact_version_test.go`（会话/操作员、旧断言/记录版本、遮罩不回退、未知/非法）与 `handoff_source_test.go`（来源 run 版本、归档校验、`GET /api/runs/{id}`、dispatch 填充）；parity 只校验 CLI 兜底 verb 与工具名，不逐条校验 Skill 里的 API 路由/字段 | API 路由与字段清单未进快照/守卫；Skill 的路由句与 handler 漂移只能靠 `skills_test.go` 的少量 pin 与 `internal/api` 测试发现；未纳入 parity |
| 12 | 任务书 / prompt：`internal/api/prompt.go`、`commander.go`、`internal/api/testdata/prompt-golden/dispatch-and-commander.json` | 执行者/指挥官 prompt 中的战场只读入口与查询/否定契约；工具名、CLI/API 兜底与按工具区分的截断指引在 Skill/工具说明；golden 是生成后的完整 prompt 契约 | **手写句 + 生成 golden**：prompt 由代码拼装；golden 由 `go test ./internal/api -run TestPromptGoldenContract -update-prompt-golden` 生成并由 `prompt_golden_test.go` 锁定；`prompt_contract_test.go` 固定入口句、run-input 指针与截断指引。parity 扫描 prompt.go、commander.go（子集）与 golden，只校验出现名称均已注册；八个名称全覆盖由 Skill 承担 | golden 需在 prompt 改动后显式再生成；parity 只查名称，句子语义由 prompt 测试负责 |
| 13 | 评估：`cmd/saker/p4_*`、`eval/` | 评估中伪造/期望的原生工具调用名、A/B 任务与夹具 | **手写**。parity 扫描 `cmd/saker` 下 `p4_*` 与 `eval/` 文本文件（Go 文件走 AST 只取字符串字面量，跳过 struct tag 与注释；`eval/**/results/` 是产物不扫描）；允许快照的八个工具、`saker_help`（layered A/B）、`saker_bin`（P4 的 bash 启发式）与 `saker_tools`（P5 工具清单字段），以及以 `<已注册工具>_`、`saker_help_`、`saker_tools_` 开头的指标字段（如 `saker_facts_paged`、`saker_help_topics`）；其它 `saker_*` 名称即失败 | eval 只查工具名称，不校验冻结 Skill 与当前 Skill 字节；P5 旧评估与冻结 Skill 已在 2026-12-26 删除，历史结果只作历史证据 |
| 14 | 文档：`docs/01-architecture.md` §7、`docs/04-harness-design.md` §exts/版本证据、`docs/05-tool-contracts.md` §6.10–6.28、本文件 | 读工具架构、扩展归属、验证历史与描述字节数、来源清单、当前基线（6.28 / §7） | **手写** | 不被机器校验；[05](05-tool-contracts.md) 含历史数字与未建候选 `saker_intents`；快照更新时需同步更新本文件第 7 节与 [05 §6.28](05-tool-contracts.md#628-世界知识语义与原生只读工具2026-12-26) |

### 2.1 哪些是 Go 类型/schema 生成，哪些是手写靠测试校验

- **由 Go 类型或生成步骤派生**：harness 的工具 JSON schema（`*Args` 结构体 → `coretool.Def`/`SchemaOf`）；`read-contract.json` 快照（从真实工具定义、schema、实际发出的 flags 生成）；prompt golden（从 `BuildPrompt` 生成）；CLI 输出行（JSON 解码到 `model`/`retrieval` 类型后由 render 函数格式化）。
- **手写、由测试校验**：8 个工具描述与共享 guide；工具名/verb/顺序；参数→flag 映射；CLI 的 flag 注册、值校验、渲染、trailer；`SAKER_BIN` 环境构造与错误文本；commander/collaborate Skill；prompt 中的工具入口句与截断指引；评估中的工具调用与断言；文档。
- **跨仓没有代码生成**：两侧靠 `read-contract.json` 快照 + 各自测试对接。快照仍是唯一被两侧共同读取的契约产物；harness 测试保证它等于真实工具，Saker 测试保证 CLI/Skill/prompt/eval 与它一致。v2 新增的 `TestReadContractV2RecordTokens` 把描述 token 与 CLI/详情渲染源码做交叉检查，但记录字段布局仍不在快照内。

## 3. parity 守卫做了什么

### 3.1 harness 侧（`exts/sakerread/contract_parity_test.go`、`tools_test.go`、`help_test.go`）

1. `TestReadContractSnapshotMatchesFullModeTools`：默认 full 模式 8 工具；按固定顺序与 verb 映射；从真实 `Description()`/`Definition()`/`flags` 重建快照并与 `testdata/read-contract.json` 逐字节比较；`UPDATE_READ_CONTRACT=1` 时更新快照。
2. `TestReadContractSnapshotIsSelfConsistent`：校验快照里的描述 SHA/bytes、schema 类型、属性集、flags 集合、分页表、trailer 字段。
3. `TestReadContractSchemaPropertiesMatchFlags`：每个 schema 属性单独发参数（facts 的 `doc_*`/`evidence_*` 与 `claim_version`/`record_version` 自动带上一个 `ids`），必须只发出对应 `--flag`；全参数样本发出的 flag 必须恰等于 schema 属性集（互斥的 `record_version` 由 `readContractAllFlags` 从单参数样本补入）；schema 属性集必须等于 Go args 字段集；`required` 为空。
4. `TestReadContractFactsDetailWindows`：四个窗口属性为 integer、各自映射到对应 flag；多 id 或缺 id 时 mapper 拒绝。`TestReadContractFactsVersionSelectors` 另锁两个版本属性为 integer、单 id 映射、0/多 id/缺 id/双参数被拒绝。`TestReadContractPlaybooksDetailWindows` 锁 `doc_offset`/`doc_limit` 需 `id`。
5. `TestReadContractPaginationCapabilities`：board/wake/readiness 无 `limit`/`cursor`/`offset`；focus/facts/changes/playbooks 有 `limit`/`cursor`；`kb` 有 `limit`/`offset` 且无 `cursor`（`server_paged=true, offset_arg=true`）；facts 另有四个详情窗口，playbooks 另有 `doc_offset`/`doc_limit`。
6. `TestReadContractDescriptionsCarryTrailerFields`：每个工具描述写出四个 trailer 字段；快照测试还要求 `type=…` 与末尾四行 trailer 的表述。
7. `TestReadContractHelpMirrorsFullDescriptions`：full 模式不暴露 `saker_help`；layered 只多这一个工具，topic enum 为八个读 verb（board/wake/focus/facts/changes/readiness/playbooks/kb）；每个 topic 返回 full 模式对应工具的完整描述（facts、kb 逐字节相同）；layered 的八个常驻描述为各自短版，八个 schema 与 full 相同。
8. `TestToolDescriptionsStateTheReadContractV2`（v2 新增，后续含 playbooks）：各描述必须分别写出 focus 默认层/withheld/`summary_truncated`、facts `type=page`/`fact_meta`/`type=evidence`/`unavailable`/blocked 后续 offset/多 id 原子、changes `fields`/`tx`/`reason`/`fields_truncated`、readiness 首行/notice/`not_checked`/`verify_bytes=1`、board `limits`/读数/API 枚举、wake 分段 notice 与游标归属；6.24 增 refs 字段（`refs_count`/`refs`/`refs_truncated`）与读投影派生值语义；`TestKBDescriptionStatesOptionalWorldKnowledgeAndOffsetPagination` 另锁 `saker_kb` 的通用打法语义、摘要/offset 分页与正文 HTTP 兜底。
9. `TestReadContractSnapshotFocusLayerEnumIncludesFocus`（v2 新增）：快照 `focus.layer` enum 为 `hot,warm,cold,focus`，description 写明“省略或 focus”“hot+warm”“不含 cold”“cold 用 layer=cold”。
10. `TestFocusSchemaCarriesTheLayerEnum`、`TestArgumentsMapToReadVerbFlags`（含 `{"layer":"focus"}` 回传）、`TestInvalidArgumentsAreRejectedBeforeRunningTheCLI`：schema/flag/非法参数边界。
11. `TestLayeredFactsDescriptionKeepsHonestySemantics`（v2 扩展）：layered 短常驻必须短于 full 一半（6.24 实测 3,053 vs 6,461 B），并包含 trailer、blocked、多 id 原子、`type=page`、`summary_truncated`、`type=evidence`、`declared_evidence`/`evidence_incomplete`/`evidence_note`、`refs_count`/`refs`/`refs_truncated`、`has_more=false 时忽略 next_cursor`、`evidence_offset=<offset+1>`、`record_version`、来源状态、`claim_form 空=未声明`、6.22 的 `fact_version`/`current_claim_version`/历史版本非当前前提，以及 6.23 的「具体未登记项账本未记录、无法确定」等语义。
12. `TestToolDescriptionsPinTheReadContractClarifications`（真实性修复新增）：钉住 goal 真实计数与 `goals.open`/`goals.needs_review` limits、`declared_evidence=N`/`evidence_incomplete=true`/`evidence_note` 与「不得用两数相减推断未登记数量」、refs 字段/紧凑格式/400 字符截断/withheld 与未遮罩 withdrawn 的区别/读投影派生值与不合成 `withdrawn_at`、hot/missing/applies_to 的语义、review 引用只代表当前断言有效通过、changes 的 `version` 是记录版本；与只查 token 的 v2 测试分开，防止只留下字段名而删掉解释。

### 3.2 Saker 侧（`cmd/saker/read_contract_parity_test.go`）

1. `TestReadContractCLIFlagsMatchSnapshotSchema`：AST 解析 `cli.go`（`runCLIWithIO` switch → handler；`fs.*` 注册 flag）；公共 `newCLIFlags` 必须恰为 `base/token/project`；快照 verb ∈ `cliVerbNames`（只允许多出 `reviews`/`declare`）；每个工具三方集合一致：CLI 声明 flags == 快照 `flags` == schema 属性 snake→kebab。
2. `TestReadContractCLITrailerMatchesSnapshot`：真实 `newCLIWriter`/`finish` 三种情形；四行 key 顺序等于快照 `trailer.fields`；截断时 `next_cursor` 为空、`has_more` 保留；每个工具描述含四个字段与 `type=…`/末尾固定四行 trailer。
3. `TestReadContractToolNamesInSkillsPromptsAndEval`：两个 Skill、`prompt.go`、golden 必须覆盖全部八个已注册工具且不得出现未注册名；`p4_*`/`p5_*.go` 与 `eval/` 文本允许八个工具 + `saker_help` + `saker_bin` + `saker_tools` 及指标字段名，其它未注册名报错。2026-12-15 测试日志 `scanned 27 eval sources`。
4. `TestReadContractSkillPaginationAndFallback`：两个 Skill 的 `board/wake/readiness 不分页` 原句与 schema 无 `limit`/`cursor`/`offset` 一致；focus/facts/changes/playbooks 有 `limit`/`cursor`，`kb` 有 `limit`/`offset` 且无 `cursor`；Skill 写出四个 trailer 字段与“截断→`next_cursor` 为空 / 完整页原样传给 `cursor` / 换小 `limit` 重试”规则；commander Skill 与 `prompt.go` 的 CLI 兜底 verb 列表是真实 CLI 读 verb 且覆盖八工具。
5. `TestReadContractCLIArgumentShapes`：`focus.layer` schema enum 与 CLI switch 取值集合一致（v2 两边都含 `focus`）；`facts.ids` 为 string 数组且 CLI 按逗号 split；`changes.since` 为 integer 且 CLI 以 uint64 解析。
6. `TestReadContractFactsDetailProtocol`：facts 长描述承诺的 P4 详情协议名（`fact_doc`、`fact_evidence`、`next_offset`、`blocked=true`、`withheld=true`、`claim_version`、`doc_offset`、`doc_limit`、`evidence_offset`、`evidence_limit`、`has_more`、`next_cursor`）与 6.22 的 `fact_version`/`historical`/`selection`/`current_claim_version`/`current_record_version` 仍在 CLI 渲染器与续读提示里出现。6.22 另有 `cmd/saker/cli_facts_version_test.go` 覆盖真实 HTTP→CLI 的显式版本读取、当前遮罩、默认输出不变与非法参数。
7. `TestReadContractV2RecordTokens`（v2 新增；6.24 扩展）：描述里的 v2 token（`type=page`、`fact_meta`、`type=evidence`、`unavailable=true`、`evidence_offset=<offset+1>`、`整批原子`、`withheld_reason`、`fields_truncated=true`、`tx`、`reason`、`premises`、`not_checked`、`verify_bytes=1`、`type=limits`、`generated_at`、`capacity`、`coordination`、`run_attention`、`progress`、`type=notice section=`、6.24 的 `refs_count`/`refs=`/`refs_truncated=` 等）必须仍出现在对应工具描述；且这些 token 必须仍出现在 `cmd/saker/cli.go` / `cli_facts_detail.go` 的输出源码里。它只防“一侧改名、另一侧仍承诺”，**不校验字段顺序/组合/边界值**。

定位 harness：优先 `SAKER_HARNESS_DIR`；未设置时从测试工作目录向上逐级找 `cyber-harness`（普通 sibling 布局或 `.tmp/wt-*` 隔离工作树都能找到）。找不到时 `t.Skip` 并写明原因；显式 `SAKER_HARNESS_DIR` 指向的目录缺快照则直接失败。

### 3.3 快照格式（`testdata/read-contract.json`）

- 顶层：`schema`（`saker-read-contract/1`）、`mode`（`full`）、`source`、`trailer.fields`、`tools[]`。
- 每个工具：`name`、`verb`、`description`（完整原文）、`description_bytes`、`description_sha256`、`pagination`（`server_paged`/`limit_arg`/`cursor_arg`/`offset_arg`，facts 另有 `detail_windows`）、`required`、`properties`（args 结构体顺序）、`flags`（全参数样本实际发出的 flag，加上互斥备选版本选择器的单参数样本，排序去重后记录）、`schema`（生成的完整 JSON schema）。
- 分页能力由 schema 派生（`limit` 与 `cursor` 或 `offset` 同时存在即 `server_paged`；`kb` 为 `offset_arg`、无 `cursor`），并由测试锁定基线表；描述变更、schema 变更、flag 变更都会使快照失配。
- 记录字段（每行 `type=…` 的字段表/顺序）不在快照里；`focus.layer` enum 与默认层描述在 schema 里，并被专门测试锁定。

#### 更新流程

1. 在 harness 有意改 full 模式契约（描述/schema/flag/分页）后，运行
   `UPDATE_READ_CONTRACT=1 go test ./exts/sakerread -run TestReadContractSnapshotMatchesFullModeTools -count=1`；
2. 审阅快照差异（描述字节/SHA、属性、flags、分页）与本文件第 7 节基线；
3. 同步 Saker：CLI flag/值形状/渲染/trailer、Skill/prompt/eval、必要时 [05](05-tool-contracts.md) 与本节；
4. 跑 `go test ./exts/sakerread -count=1` 与 `SAKER_HARNESS_DIR=<harness> go test ./cmd/saker -run 'TestReadContract|TestCLI' -count=1 -timeout 240s`；
5. 不要为了消除 Saker 侧失败而单方面刷新快照；两侧一起改才刷新。
6. v2 之后：改读记录字段时同步检查 `TestReadContractV2RecordTokens`、`TestToolDescriptionsStateTheReadContractV2`、`cli_test.go`/`cli_facts_detail_test.go`，并更新本文件 `§2`/`§6`/`§7` 与 `05 §6.16` 的边界说明。

## 4. 实际运行命令与结果（2026-12-15）

### 4.1 读契约 v2 运行记录（2026-12-15）

环境：Windows + PowerShell，Go 1.27.3；Saker worktree `D:\code\saker\.tmp\wt-readfix`（分支 `feat/read-contract-final`，P5 合并 `7e0ffca1` 之上完成 v2，提交 `a71a466e`）；harness `D:\code\cyber-harness`（`saker/fixes@25784749`，在 `b901b170` 之上完成 v2）。两仓改动已提交到本地分支、未推送；未调用真实模型。

**harness 快照与测试**

```powershell
cd D:\code\cyber-harness
$env:UPDATE_READ_CONTRACT='1'
go test ./exts/sakerread -run 'TestReadContractSnapshotMatchesFullModeTools' -count=1 -v
Remove-Item Env:\UPDATE_READ_CONTRACT
go test ./exts/sakerread -count=1
```

结果：`updated testdata/read-contract.json (17846 bytes)`（v2 过程中的中间值；v2 最终快照为 18,055 B / SHA `b2248cc5b17640144c60db661a2ca3e909e442a34138307e3f9a0b4ebd30d6f6`，见 §7 历史行；提交 `25784749`）；`go test ./exts/sakerread -count=1` → `ok github.com/chainreactors/cyber/exts/sakerread 0.756s`（harness-desc 记录 0.754s；gofmt/go vet 干净）。

**Saker parity + CLI + API/Skill/retrieval**

```powershell
cd D:\code\saker\.tmp\wt-readfix
$env:SAKER_HARNESS_DIR='D:\code\cyber-harness'
go test ./cmd/saker -run 'TestReadContract|TestCLI' -count=1 -timeout 240s
Remove-Item Env:\SAKER_HARNESS_DIR
go test ./internal/api -run 'TestPrompt|TestFocusSessionWithholds|TestFocusOperatorReadIsNotWithheld|TestWriteFocusRedacts|TestReadiness' -count=1 -timeout 180s
go test ./internal/skills -count=1
go test ./internal/retrieval -count=1 -timeout 180s
```

结果：

- `ok github.com/kksty/saker/cmd/saker 0.230s`；`TestReadContract` 7 项（含新增 `TestReadContractV2RecordTokens`）与既有 `TestCLI*` 全过；日志 `scanned 27 eval sources for native tool names`。
- `ok github.com/kksty/saker/internal/api 0.534s`（prompt / focus withheld / readiness 定向；`-run 'TestCLI'` 与 `internal/api` 的 2026-12-15 早前定向跑为 `cmd/saker` 0.153s、`internal/api` 0.190s）。
- `ok github.com/kksty/saker/internal/skills 0.461s`。
- `ok github.com/kksty/saker/internal/retrieval 17.881s`。

**合成探针**：`.tmp/final-review-lead/probe_v2.py` 用假 HTTP 端点 + 当前 `saker.exe` 跑六 verb，输出存 `.tmp/docs-read/probe_v2.out`。观察到：facts 列表首行 `type=page … total=7 epoch=ep seq=9`、行含 `claim_version=2`/`summary_truncated=true`；单 id 有 `fact_meta` 与 `fact_doc`/`fact_evidence`；显式证据窗口有 `type=evidence` 两行与 `evidence_offset=2` 续读 notice；changes 行含 `fields=summary,doc`、`tx=tx-1`；readiness 首行 `premises=2` 与顶部 notice、缺失 premise 时间为空；board 有 `capacity`/`coordination`/`run_attention`/`progress` 与 5 条 `limits`；focus 省略 layer 输出 `layer=focus hot=1 warm=1 cold=3 total=2 epoch=ep seq=9`，withheld 行只给身份/状态/原因/说明，`has_more=false` 时 `next_cursor=focus-x` 仍打印（watermark，应按描述忽略）。命令：`python D:\code\saker\.tmp\final-review-lead\probe_v2.py`（只读；不联网、不读写账本）。

**真实 trace 复核（不重跑模型）**：用既有 `.tmp/p5-read-help/real-n10-combined/runs/`（140 runs，v1 输出）核对：6 个 run 调 `saker_focus` 未传 `layer`（其中 4 个另传 `layer=cold`；trace 已输出 `layer=focus hot=0 warm=0 cold=N total=0`，旧描述误写“省略表示全部层”）；旧 CLI 拒绝 `--layer focus`（探针错误 51 B）；`withdrawn-state` P5 30-run 两臂各 5/5 三 id 批量读只得到 `error=404 {"error":"fact not found"}`（无失败 id）；`blocked-evidence` 旧 notice 未提后续 ID，n=10 中 12/20 停在 `offset=1`、8/20 续读 `offset=2`，收紧题面后仍有 3/20 漏 `offset=2`（6.14/6.15）；旧列表行无 `claim_version`、changes 的 `update` 行无 `fields`、readiness 无 total/notice、board 无 `generated_at`/读数/`limits`；140 runs 中 102 个读了 `run-input.json` 或 focus/context/graph 索引（run-input 105 次、focus.json 37、context.json 31、graph.json 14），而题面未挂载事实。细节与边界见 [05 §6.16](05-tool-contracts.md#616-读契约-v2从有损投影到可核对字段2026-12-15)。

**未做**：真实模型（含第二模型）未在 v2 上运行；P5 冻结夹具/Skill 未改；未做 05 §6.16 边界项的真实模型发现率验证。

### 4.2 P5 时点记录（2026-12-14，历史）

以下数字是 P5 时点（v1 契约，15,470 B 快照 / 7,699 B 描述）的记录，保留作历史；不能当作 v2 当前基线。

- 生成快照：`updated testdata/read-contract.json (15470 bytes)`；快照 15,470 B，SHA-256 `16b0d33f856fb1145b38aebb0dc33123d9450a03fe16fddf6135598e9eb46353`；`TestReadContract` 全组 PASS。
- harness：`go test ./exts/sakerread -count=1` → `ok 0.762s`。
- Saker：`go test ./cmd/saker -run 'TestReadContract|TestCLI' -count=1 -timeout 240s` → `ok 0.140s`；名称扫描当时覆盖 24 个 eval 源，`eval/read-help` 定稿后 27 个。另 `go test ./internal/skills` → `ok 0.370s`；`internal/api` 相关 → `ok 0.110s`。
- 守卫反例：改快照 `description_bytes`、去掉 facts 的 `--doc-offset`、给 `trailer.fields` 增补字段、把测试二进制放到无 `cyber-harness` 祖先的临时目录，分别触发失败/SKIP；均未留在仓库。
- P5 基线（历史）：快照 15,470 B / SHA `16b0d33f…`；描述合计 7,699 B：board 831 `eac922b5…`、wake 1258 `7d30a772…`、focus 1127 `9e00c684…`、facts 2556 `597024f1…`、changes 1080 `c00b8ace…`、readiness 847 `c40d5ca2…`；CLI flags 与 v2 相同（除 layer 值增 `focus`），board/wake/readiness 无 limit/cursor，focus/facts/changes 分页。

### 4.3 历史版本按引用读取与交接前提版本运行记录（2026-12-16，6.22）

环境：Windows + PowerShell，Saker `8a3389b8` 之上工作树、harness `47f41ac3` 之上工作树；未提交、未调用真实模型。

- 快照刷新：`UPDATE_READ_CONTRACT=1 go test ./exts/sakerread -run TestReadContractSnapshotMatchesFullModeTools -count=1` → ok；快照 22,312 B / SHA `7752dce3…`，facts 描述 5,252 B / SHA `e45d8c5c…`。
- harness：`go test ./exts/sakerread -count=1` → ok 0.738s。`TestReadContractFactsVersionSelectors` 锁定版本属性为 integer、单 id 映射、0/多 id/缺 id/双参数拒绝；`readContractAllFlags` 将互斥的 `record_version` 从单参数样本并入快照 flags 集合。
- Saker：`SAKER_HARNESS_DIR=D:\code\cyber-harness go test ./cmd/saker -count=1` → ok 17.956s（最后复核 `-run 'TestReadContract|TestCLI'` → ok 0.221s）；`go test ./internal/retrieval ./internal/store ./internal/api -count=1` → ok（15.440s / 10.773s / 64.647s）；`go test ./internal/skills ./internal/decider -count=1` → ok（0.640s / 8.542s）。`go test ./internal/api -run TestPromptGoldenContract -update-prompt-golden` 刷新 commander prompt golden（新增 `premise_versions`/context 仅记录版本/旧断言显式读取说明）。
- 文档：`node scripts/check-docs.mjs` → 31 Markdown / 328 local links，0 problems。
- 边界：`fact history`/`revisions`/`compare` 仍对会话 404，旧版核验记录仍仅操作员可读；默认版本读取与旧版本读取分开；交接只引用 run 的版本，不复制旧正文；旧 `worker-note`、旧 handoff 结构化读取、run 起始文档修订、playbook 内容版本、run 内实际读取的映射未新增归档。未运行真实模型。

### 4.4 最终反向审查与工程收尾运行记录（2026-12-16，6.24）

环境：Windows + PowerShell；Saker `feat/a@8c3fd9ba`（C1 实现提交，基于 `1650384f`）、harness `saker/fixes@abdbc19f`（基于 `7746b784`）；本节为提交前工作树实测，C1 全新克隆复跑见 05 §6.24.8；未调用真实模型。

- **快照刷新**：`UPDATE_READ_CONTRACT=1 go test ./exts/sakerread -run TestReadContractSnapshotMatchesFullModeTools -count=1` → `updated testdata/read-contract.json (24118 bytes)`；快照 24,118 B / SHA-256 `6d73c1ab6e66fd5fa35d6da4619310cbc7c736c7629216623731c460a788d2cf`；六描述合计 15,092 B、layered facts 3,053 B（逐工具见 §7）。
- **harness**：`go test ./exts/sakerread -count=1` → ok；`go test ./cmd/cyber-scan -run 'Saker|sakerread' -count=1` → ok；`gofmt -l exts/sakerread` 无输出。
- **Saker**：`SAKER_HARNESS_DIR=D:\code\cyber-harness go test ./cmd/saker -count=1` → ok 15.999s；`-run 'TestReadContract|TestCLI'` → ok（read-truth-cli 复核）；`go test ./internal/api -count=1` → ok 86.051s（含真实 `DeclareStructured` 的 refs 回归）；`go test ./internal/model ./internal/project ./internal/bundle ./internal/skills -count=1` → 全部 ok；`go test ./internal/retrieval ./internal/ledger -count=1` → ok（read-truth-api 复核；retrieval 17.5s / ledger 3.9s）。
- **文档/评估**：`node scripts/check-docs.mjs` → 31 篇 / 351 链接，0 问题；`eval/p1-display` 31 项通过、`check_projection.py` 默认 O 侧通过且 S 历史漂移诊断跳过、`--include-historical-s` 预期失败、Node 3/3；`eval/read-help` 34 项通过；`eval/reading` 20 项通过 + `score.py` 37/37。
- **未做**：真实模型；第二模型；全量 `go test ./...`；长时间性能/浏览器全量验收；真实项目数据。P0-5 的浏览器验收状态见 [05 §6.24](05-tool-contracts.md#624-最终反向审查与工程收尾2026-12-16)。

## 5. 复核清单（给后续改契约的人）

- 改 harness `*Args`/`*Flags`/描述：先跑 harness 包；快照失败时判断是有意变更还是漂移；同步更新 `TestToolDescriptionsStateTheReadContractV2` 与 §7 基线。
- 改 Saker `cli.go` 的读 verb flag 或输出记录：跑 Saker parity 与 CLI 测试；若新增/删除 flag，必须同步快照与 Skill 的 fallback 列表；若改 v2 记录字段/token，同步 `TestReadContractV2RecordTokens`、描述与 §2/§6。
- 改 Skill 工具名、分页声明、trailer 规则、fallback 列表或 v2 读法：跑 `internal/skills`、`internal/api` 与 Saker parity；注意 `skills_test.go` 已有大量逐句 pin，新增改动按同风格补。**不要改冻结的 `eval/read-help` Skill/夹具**；要评估新 Skill/新输出需另建评估变体并注明口径。
- 改 prompt：重新生成 golden 并跑 `internal/api`；parity 会校验 golden 中出现的工具名称均已注册；八个名称全覆盖与按工具截断指引由 Skill 承担，run-input 可跳过有专门断言。
- 改 eval 或新增 `p5_*` 文件：确保只引用已注册工具、`saker_help` 或既有 `saker_bin` 例外；旧 P5 评估与冻结 Skill 已删除，历史结果只作历史证据。
- 新增读 verb 或把 `reviews`/`declare` 纳入原生工具：需要同时更新快照、`readContractNonNativeCLIVerbs`、Skill/prompt、[05](05-tool-contracts.md)/本文件。
- 改快照后：更新本文件 §7 的字节/SHA 表与 05 §6.16 中引用的数字；历史 P5 数字仅在 §4.2 保留时点说明。

## 6. 已知缺口与未决项

1. **CLI verb 集合与原生工具集合有意不同**：CLI 有 10 个 verb（`board/focus/facts/changes/playbooks/readiness/reviews/wake/declare/kb`），原生工具是 8 个。`reviews` 是操作员复核面（会话凭据访问 `/api/reviews` 按设计 404，CLI 有 `--fact` 回退读事实详情），`declare` 是写 verb。守卫锁定“八个原生 + reviews + declare”的集合；新增读 verb 会失败，需显式决定是否扩工具（[05 §6.11 U5](05-tool-contracts.md#611-p4-后续闭环验收状态审计发现与决策2026-12-14) 建议若扩优先 `saker_intents`，未做；`saker_playbooks` 是 2026-12-17 显式扩入的战场知识读口，`saker_kb` 是 2026-12-26 显式扩入的内置世界知识/通用打法读口）。
2. **`wake` 的“不分页”是“无分页参数”**：`saker_wake` 没有 `limit`/`cursor`；trailer `has_more`/`next_cursor` 来自 focus 段的服务端分页，游标属于 `saker_focus`、不能传回 wake。v2 增加分段 `dropped` notice 与重读指引，但**任一段显示截断仍清空 focus 的 `next_cursor`**（trailer 规则未改）。如果将来让 wake 自己分页或改游标规则，需要同时改 schema、描述、Skill 与快照。
3. **`focus`/`readiness` 的 `intent` 在 schema 里可选，但 CLI 需要 `--intent` 或 `SAKER_SELF`**：执行者会话的 per-turn 环境带 `SAKER_SELF`；指挥官会话没有意图，`SAKER_SELF` 为空，省略 intent 调用会得到 CLI 的明确用法错误（`--intent 必填（或设置 SAKER_SELF）`），不会被当成空结果。2026-12-26 已补齐 `wake`/`focus`/`readiness` 的 schema 与描述：`intent` 仅当 `SAKER_SELF` 非空时可省略，为空时必填且缺省会报错。
4. **facts 详情窗口与版本选择器的条件约束**：`doc_offset/doc_limit/evidence_offset/evidence_limit` 与 `claim_version`/`record_version` 只在恰好一个 `ids` 时有效，两个版本选择器还互斥；JSON schema 无法表达；harness 在调用 CLI 前拒绝，CLI 也拒绝（`TestCLIFactsDetailPagingFlagsNeedOneID`、`TestCLIFactsVersionFlagsInvalid`）。两侧行为一致，但契约一部分靠文字与运行时校验，不靠 schema。`type=evidence` 行只在显式证据窗口输出；默认自动页只给证据 ID，`unavailable=true` 只覆盖显式窗口里不可见的 ID。
5. **参数值形状只部分交叉校验**：已校验 `focus.layer` 枚举（含 `focus`）、`ids` 逗号串、`since` uint64；其余标量只是各自测试。没有共享的 codec/类型生成。
6. **记录字段 golden 仍只覆盖部分**：快照含 trailer、描述全文、schema、flags 与分页表，但不含 board/focus/changes/readiness/wake 的逐字段记录布局与顺序；`TestReadContractV2RecordTokens` 只检查核心 v2 token 在描述与渲染源码中出现，`TestToolDescriptionsStateTheReadContractV2` 只检查描述关键字；其余字段/组合/边界由 Saker `cli_test.go`、`cli_facts_detail_test.go` 与 `internal/api` 测试约束。若要“每行记录字段”成为跨仓契约，需要把记录字段表纳入快照或新增全字段 golden。
7. **错误文本与环境约定**：`SAKER_BIN` 等变量名、错误文案（“没有 Saker 只读环境”“参数无效”“仅 Saker 会话可用”）是两侧手写；`exec_test.go` 与 `p4_readtools_e2e_test.go` 覆盖行为，但没有结构化 parity。v2 让多 id 失败错误文本带失败 id，但**单个错误 body 仍被 `cliConn.get` 裁到 200 rune**；控制面当前错误都短，长错误且关键信息靠后仍可能被裁。`SAKER_BIN` 显式覆盖时 native 与 shell 可能指向不同 CLI 的历史注意项见 [05 §6.11 U5](05-tool-contracts.md#611-p4-后续闭环验收状态审计发现与决策2026-12-14)。
8. **Skill 文案重复是有意保留**：trailer 规则、v2 读法与 `$SAKER_BIN`/`$SAKER_BATTLE` 兜底在 Skill、工具描述与 API 之间重复；没有原生工具的会话仍需要，未删除，只做来源校验。v2 描述更详细后，Skill 与描述的重复有所增加；API 路由清单仍未逐条纳入校验。
9. **layered 描述与 `saker_help`**：2026-12-30 起 `SAKER_READ_HELP=layered` 为全部八个读工具提供短常驻描述（合计 12,253 B），`saker_help` 仍返回对应 full 描述；full 描述合计 24,549 B、快照 39,008 B，见 §7 与 `TestReadContract*`。以下为历史字节记录：6.24 时 layered 只缩 `saker_facts` 到 3,053 B，full facts 6,461 B、快照 24,118 B；2026-12-15 的 v2 压缩把 full facts 从 4,310 B 压到 3,205 B、layered 短常驻从 2,068 B 压到 1,601 B；后续真实性修复使 full facts 为 3,523 B、layered 为 1,754 B；6.20 后 full facts 为 4,000 B、layered 为 1,979 B；6.22 后 full facts 为 5,252 B、layered 为 2,455 B；6.23 后 full facts 为 5,579 B、layered 为 2,638 B。A/B 历史结果（[05 §6.13](05-tool-contracts.md#613-p5-后续短常驻修订与-7-题边界-ab2026-12-15)、[§6.14](05-tool-contracts.md#614-p5-后续-n10-复验2026-12-15-晚)、[§6.15](05-tool-contracts.md#615-blocked-题面收紧复验2026-12-15-晚)）仍对应 v1 契约与 P5 时点字节。P5 冻结 Skill 的行尾已由 `.gitattributes`（`eval/read-help/fixtures/**`、`internal/skills/assets/**`、`docs/*.md`、`AGENTS.md` 设为 `text eol=lf`）固定为 LF：fixtures 已转 LF，冻结字节 41,200 / 34,476 与 SHA 不变，`eval/read-help` 34 项测试在当前检出通过；历史 run 的离线复算不受影响，重跑所需的仍是旧 v1 Skill/契约（历史口径），不是行尾问题。见 [05 §6.24](05-tool-contracts.md#624-最终反向审查与工程收尾2026-12-16) 与 eval/read-help README。
10. **评估扫描的例外与规则**：`saker_bin` 是 `p4_real_eval_test.go` 中识别 `$SAKER_BIN` bash 兜底的字符串启发式，`saker_tools` 是 P5 评估记录工具清单的字段名，二者都不是工具名，明确允许；以已注册工具名、`saker_help` 或 `saker_tools` 加 `_` 开头的指标字段也允许。Go 评估文件按 AST 只扫描字符串字面量并跳过 struct tag 与注释；`eval/**/results/` 视为评估产物不扫描。`eval/read-help` 定稿后扫描源为 27 个；以后新增评估文件时数量会变，以测试日志为准。
11. **读取契约校验**由 `TestReadContract` 对照快照检查字段与描述。文档检查覆盖链接、路径与篇幅，当前快照见下文第 7 节。
12. **读契约仍保留的产品边界**：readiness 无分页（只加 notice 与 HTTP 全量路径）；board 列表是服务端 top-N（`done` ≤10、其余 ≤20；`limits` 使其可见，完整枚举须 HTTP）；summary 上限（facts 列表 80 rune、`fact_meta` 400 rune、focus 240 rune；各为保留内容前缀预算，裁剪时末尾再加省略号，完整摘要走 HTTP/原件）；`type=evidence` 仅在显式证据窗口；harness 描述仍重复共享 guide 且无 `## Available Tools` 去重；错误 body 200 rune 上限；wake 任一段截断清空 focus 游标。goal 列表的 top-N 计数已用真实总数并进入 `type=limits`；会话 facts 词法查询的 status/q/kind/intent/tag 均按冻结快照匹配；`mode=semantic|hybrid` 的 HTTP 会话路径也已改为在冻结快照原始行上做资格、kind/intent/status/tag 过滤、向量检索、total 与分页，返回行再按会话投影（withheld/已更正命中计入 total 并返回占位；cursor 建立后撤回、更正或只改 title 不丢行、不返回 `IndexIncomplete`）。语义/混合不支持 `sort`/`order`，非空时显式 400；`FactPage.query` 与 `SearchStatus.query` 回显生效的 q/kind/intent/status/tag/sort/order/mode（参与者面语义经 `search.query`；参与者面词法 `/api/facts` 与 native `saker_facts` 不返回顶层 `query`，后者也不暴露 mode）。`SearchStatus.indexed` 是已读到向量的合格快照行数，不是账本索引覆盖率；完整响应中它等于 `SearchStatus.total`。测试见 `internal/retrieval/semantic_session_test.go`、`internal/api/retrieval_echo_test.go` 与 [05 §6.18](05-tool-contracts.md#618-会话语义混合检索同口径修复2026-12-15)。记录版本与 note 冲突（6.20）：`saker_facts --ids` 头同时给 `claim_version`（断言版本）与 `record_version`（当前记录版本），`saker_focus` 可见行给 `record_version`，withheld 行不给；facts 列表与 agent 列表仍不返回 `record_version`（需详情/focus）；`saker_changes.version` 是该事件写行后的记录版本（事件版本），不是当前记录版本/断言版本；`PUT /api/state` 的 `fact_versions` 失败返回 409，区分 `fact_not_found`/`record_version_changed` 并带 fact id、提交/当前记录版本；CLI focus/facts 的 `title` 仍受通用 80 短字段上限（无独立截断标志），focus 投影 title 上限 160、summary 240；note 没有 native 写工具，结构化冲突在 Go 错误与 HTTP body 可见。测试见 `cmd/saker/cli_record_version_test.go`、`internal/api/notebook_test.go` 与 [05 §6.20](05-tool-contracts.md#620-记录版本note-冲突与跨投影字段一致性2026-12-15)。仍在的低优先边界是：多 id 预览中单条证据被卡时只有 `blocked=true`、不单独给 notice（需先单独传该 id）；`tx`/`reason`/evidence `name` 等长字段裁到 80/400 时只有省略号、没有逐字段 `*_truncated` 标志；`title` 及 `blocked`/`premise_changed` 等 ID 列表仍是 80 rune 裁剪，没有独立截断标志。见 [05 §6.16](05-tool-contracts.md#616-读契约-v2从有损投影到可核对字段2026-12-15) 与 [§6.17](05-tool-contracts.md#617-读面真实性修复2026-12-15)。
13. **未重跑真实模型 / 无第二模型**：v2 与 6.17–6.23 都没有调用真实模型；P5 的 30/70/140/20 runs 是 v1 契约与冻结 Skill 的历史证据；第二模型按操作员决定未跑。当前 Skill 已更新到 v2 + 6.17–6.24（含 refs 读面），但冻结的 `eval/read-help` Skill 仍是 P5 版本；这些批次的真实模型效果、`unavailable`/证据行/分段 notice/`limits`、新的形态/来源提醒、`record_version` 与 note 409 字段、refs 读面的理解成本均未知。
14. **漏洞库镜像核验绑定（非 native 读契约，2026-12-15）**：实例级漏洞库（`/api/vulns`、控制台 Vulnerabilities 页）不属于 native 读 verb，但同属模型判断的操作员读面：`Entry`/`Review` 携带可选 `claim_version`/`claim_hash`，镜像只复制绑定当前断言（两字段均匹配）的最新 judgment，旧版本判定与 attempt 不落库；旧库条目缺绑定字段显示「绑定未知」，不显示为当前通过/失败；`backfill` 只对仍存在的项目按当前账本重算，已删除项目的 orphaned 条目不猜。没有新增 CLI 读命令、工具、审批或派发语义；旧库条目无账本时无法追溯其真实绑定，见 [05 §6.21](05-tool-contracts.md#621-漏洞库核验记录的断言版本绑定2026-12-15)。
15. **历史版本读取的边界（6.22）**：`GET /api/facts/{id}` 的显式版本选择只读既有 fact history；当前记录/当前断言仍走当前遮罩，未知/基线前缺失不回退当前。`fact history`/`revisions`/`compare` 仍只对操作员开放（会话 404），旧版核验记录仍仅操作员可读；`claim_version` 读取的是断言版本的最后一条历史行，`record_version` 读取的是精确记录行，两者不能混用。交接只引用来源 run 的 `premise_claim_versions`/`premise_versions`/`context_fact_versions` 并标当前差异，不复制旧正文；`context_fact_versions` 只有记录版本，需从历史解析 claim 版本；来源 run 缺失、map 未记录、当前事实缺失均如实标未知。旧 `worker-note`、旧 handoff 结构化读取、run 起始项目文档修订、playbook 内容版本与 run 内实际读取的其他事实仍无版本归档；`prepareRunInput` 的不变重复调用幂等、拟冻结值变化时拒绝，不再覆盖已冻结版本。
16. **`pending_evidence` 逐条映射的边界（6.23，6.24 补 refs 口径）**：`PendingEvidence` 保存保留的可解析文件声明路径集合（6.24 起不再称“完整声明路径集合”）；缺失文件/URL/artifact 引用由 `refs` 单独表达，不计入证据；`EvidenceIDs` 是已登记证据，`Evidence.SourceURI` 只是登记来源（当前约定下为 case 相对的 `<intent>/<声明路径>`，导入/流量/旧证据可能缺失或来自其他根）。运行 `warnings` 与 `ingest.pending[].reasons` 可能在自由文本里点名失败路径，但不是“事实→路径→evidence ID”的结构化绑定：部分保全的事实仍会提交，未必出现在 pending；警告可能被上限合并、仅给标题，同名事实无法区分。仅在「所有证据行可解析、`SourceURI` 一一严格对应声明路径、无重复/额外证据、全部已结算」等条件下，才可只读推出没有已挂证据行的声明路径；当前事实行不区分尚未收口与收口失败，运行中可能保留旧断言的 `EvidenceIDs`，同一 `SourceURI` 可能有不同字节/时间多条行，同名/共享/别名/导入/旧布局都会破坏反推。因此默认不把未经证明的声明路径断言为缺失，读到的是 `declared_evidence`、`evidence_incomplete` 与「具体未登记项账本未记录，无法确定」；若产品需要精确到路径的未登记清单，后续应在声明/结算时显式保存逐条结果（路径→evidence ID 或失败原因，不进 `claim_hash`），本批未新增持久化。`saker_changes.fields` 仍可能出现持久字段名 `pending_evidence`（只列字段名，不列路径/值）；`evalstop` 已不读取 pending 作为原件，`coverage_receipt` 只把未确认保全计为 partial、不推断路径；见 [05 §6.23](05-tool-contracts.md#623-pending_evidence-读面表达纠正与逐条映射评估2026-12-16)。**6.24 起**：`refs` 非空即让 coverage 判 partial（混合 evidence+refs 不再误判 full；refs-only 原本已 partial）；`declared_evidence_paths` 只覆盖保留的可解析文件声明路径集合。
17. **`refs` 读面的边界（6.24，P0-1）**：`refs` 是缺失文件/URL/artifact 等无已登记原件的引用，不计入 `evidence`，也不是完整保全/完整声明的证明；`refs_count` 总是全量，`refs` 紧凑列表连接后按 400 rune 截断并给 `refs_truncated=true`（列表行/`fact_meta`/readiness premise 同口径）。**任务书/交接**：withheld 与 withdrawn 行都不暴露 refs；**readiness**：仅在 `status="recorded"` 行输出 `refs` 数组，withdrawn/missing 不输出；**CLI/HTTP facts**：withheld 行不输出 refs，未遮罩的 withdrawn 行（操作员/显式历史读）仍按其 refs 输出（操作员 `GET /api/facts/{id}` 既有行为未改）；**survey/graph**：活行已有 refs/`ref_count`，withheld 不输出；graph 的 fact 节点 `refs` 只在 full 投影出现，`projection=graph` 按契约省略 refs 列表（不记入 `details.omitted`）只保留 `fact_meta.ref_count`；full 投影下节点超预算裁剪时 `details.omitted` 才标 `refs`。声明路径仍不进 readiness/CLI 列表。看到 refs 不等于没有证据、也不代表声明路径已全部保全；具体未登记项仍无法确定。见 [05 §6.24](05-tool-contracts.md#624-最终反向审查与工程收尾2026-12-16)。

18. **native 读口之外的模型读面（2026-12-26）**：`saker_playbooks` 覆盖项目战场知识，`saker_kb`（CLI `kb`）覆盖内置世界知识/通用打法（摘要检索 `q/tag/limit/offset`，按 `id` 读正文），二者与 `saker_facts` 的项目事实读面分开。执行现场资源（`/api/resources?intent=`）、完整图谱/意图/goal 枚举和 run 输出/尾部仍由 Skill/prompt 指到 HTTP API，分别属于操作现场资源与运行材料；漏洞库仍仅操作员可读，不是 native 读口缺口。相关历史见 [05 §6.25](05-tool-contracts.md#625-战场知识原生只读工具2026-12-17) 与 [§6.28](05-tool-contracts.md#628-世界知识语义与原生只读工具2026-12-26)。

## 7. 基线（full 模式，2026-12-26）

快照：`cyber-harness/exts/sakerread/testdata/read-contract.json`，**39,008 B**，SHA-256 `3ea48af50a8c4443a99100d497da6e8d858f54d16b84247c0846d487b3fce17c`，`schema=saker-read-contract/1`，`mode=full`；layered 快照 **15,085 B**，SHA-256 `a74e541831958f87844f39a427d38929aa47f4ab2fe51855b7b0453817fdb9e7`。核对版本为 2026-12-30 的 `saker_playbooks` 召回读契约增量。Windows 工作树按 LF 归一后核对快照。

| 工具 | verb | 描述字节 | 描述 SHA-256 | CLI flags（快照/CLI 一致） | 分页能力 |
| --- | --- | ---: | --- | --- | --- |
| `saker_board` | board | 1762 | `467ba9b4f1f583de8cb48581f627fce070abba4daa675a61cc9eea487372b5be` | （无） | 无 limit/cursor，不分页；列表为服务端 top-N，`type=limits` 标出被裁剪项 |
| `saker_wake` | wake | 1270 | `53363b89e5a16bcb04577da4d0710e0ecff71f054948a6910696be9841877c0b` | `--intent` | 无 limit/cursor；trailer 游标来自 focus 段，属于 `saker_focus` |
| `saker_focus` | focus | 2603 | `552cb08720d5b754277957d8f566b79fc8874113d8c79975c2fee3a24bdaf41b` | `--intent --layer --limit --cursor` | 分页；`layer` enum `hot,warm,cold,focus`（省略/focus=hot+warm）；摘要 240、可见行 `record_version` |
| `saker_facts` | facts | 7056 | `b5bf8e76f575994e89b77d501529ecfd0ec1e190b2cd42858a29f46ed0904e25` | `--ids --q --kind --intent --limit --cursor --doc-offset --doc-limit --evidence-offset --evidence-limit --claim-version --record-version` | 列表分页；空 `ids` 数组报错、不降级列表；单 id 详情窗口四参数 + 互斥历史版本选择器；显式证据窗口给 `type=evidence`；ids 头 `record_version`；显式版本先给 `fact_version`；`fact_meta` 含 `severity` 与可选 `severity_basis`（非空才输出；最多 500 字符，输出超过 400 字符时裁剪并给 `severity_basis_truncated=true`，完整值走 HTTP）；`declared_evidence`/`evidence_incomplete`/`evidence_note` 说明保留声明文件集未完整保全，`refs_count`/`refs`/`refs_truncated` 说明无已登记原件的引用（400 rune 截断、不计入证据）；列表/详情头 `withdrawn`/`confidence_state`/`proof_state` 取读投影 |
| `saker_changes` | changes | 1431 | `664d71033697097253b1191b8218b41d87df6978d7ebf9d2bfbd5d9f6af7ce21` | `--since --limit --cursor` | 分页；行含 `fields`/`tx`/`reason`；`version` 为事件写行后的记录版本 |
| `saker_readiness` | readiness | 2211 | `d84d669a7403e42a156af7629fda176a4fe37b97297b2856130fd72417fdd1f7` | `--intent` | 无 limit/cursor，不分页；顶部 notice 指路 HTTP 全量；premise 给 `evidence`、声明路径未完整保全的计数/说明与 `refs`（仅 `recorded` 行；`refs_count`/`refs`/`refs_truncated`，不计入证据） |
| `saker_playbooks` | playbooks | 4680 | `c2d9bf3c7fbe9c1ecfa56090081de5c17ec9833013ea5794f08887629694e7fa` | `--id --intent --q --tag --status --archived --limit --cursor --doc-offset --doc-limit` | 不带 id：列表分页（`intent` 走 `/api/experience` 按相关词与条件排序，不是推荐；含 dead_end 供参考、不禁用重试，仍排除 archived/retired；否则全表筛选 `q/tag/status/archived`）；带 id：详情，`doc_offset/doc_limit` 读正文窗口；`status` 读面派生；匹配行增 `match_method`/`structure_state`/`bindings`/`bindings_truncated`，带 `source_changed`/`content_changed`、`tactic_reference`、`score`/`match`/`missing_tags`；正文与来源按 id 读、按 `next_offset` 续读 |
| `saker_kb` | kb | 3536 | `e1bf156ef178364f26cbac4b65e463d3990b4e654cf8407f1425a71d64f0d031` | `--id --q --tag --limit --offset` | 世界知识（通用打法）：可读取，是否查询、采用由模型判断；`id` 与检索参数互斥；检索为摘要 + offset 分页（`limit` 默认 5、最大 20；`has_more`/`next_offset`，无 cursor），正文与命令按 `id` 读；列表/摘要字段按长短字段上限裁剪并带对应 `*_truncated=true`（完整来源、适用条件或正文改 HTTP）；正文超预算时改为 HTTP 读全文 |

full 描述合计 **24,549 B**。layered（`SAKER_READ_HELP=layered`）：八个工具全部使用短常驻描述，合计 **12,253 B**（board 894、wake 1083、focus 1282、facts 3360、changes 1043、readiness 1063、playbooks 1821、kb 1707）；`saker_help` 返回对应 full 描述，八个 schema 与 full 相同。公共连接 flag：`--base`、`--token`、`--project`（`newCLIFlags`，不进入模型 schema）。trailer 字段顺序：`truncated`、`dropped`、`has_more`、`next_cursor`。

**Skill 与文档 LF 字节（28bf6d27 历史快照，含当时的 07 和 09，当前文件以仓库实测为准；docs/*.md、AGENTS.md、`internal/skills/assets/**`、`eval/read-help/fixtures/**` 由 `.gitattributes` 固定 LF）**：

| 文件 | LF 字节 | 预算 | 说明 |
| --- | ---: | ---: | --- |
| commander Skill | 44,368 | 45,056 | 旧 43,008 本轮前已超；真实去重 + refs 后设上限（守卫，非成本已优化） |
| collaborate Skill | 39,708 | 40,960 | 旧 36,864 本轮前已超；加入 refs 并部分去重后设上限 |
| saker-report Skill | 3,535 | 4,096 | 不参与读契约 |
| AGENTS.md | 8,174 | 8,500 | 约束原文 |
| docs/01 | 54,897 | 57,344 | reference（架构，56 KiB） |
| docs/02 | 38,340 | 40,960 | reference（机制，40 KiB） |
| docs/04 | 56,869 | 58,000 | harness 设计（本轮未改，保持） |
| docs/05 | 201,843 | 204,800 | append-only 验证记录（含 §6.24 详细审计，200 KiB） |
| docs/06 | 30,410 | 33,000 | 阅读实验记录（保持） |
| docs/07 | 19,048 | 20,480 | 控制台可靠性（6.24 更新 §1/§3，20 KiB） |
| docs/08 | 79,048 | 81,920 | 本文件（来源清单与当前基线，80 KiB） |
| docs/09 | 10,161 | 10,240 | 决策稿（10 KiB；详细审计在 [05 §6.24](05-tool-contracts.md#624-最终反向审查与工程收尾2026-12-16)） |

**预算口径**：这不是统一上调。两处 `agentcontext` 误报（`/api/` 路径字符、`docs/NN-*.md` 简写）已修；09 压缩为决策稿并把 45 KB 详细审计移入 [05 §6.24](05-tool-contracts.md#624-最终反向审查与工程收尾2026-12-16)；01/02/05/07/08 各按职责与实测 LF 单列；04/06 未超限保持。Skills 旧预算本轮前已超，真实去重后剩余为行为规则、兜底、honesty/版本/blocked/limits/eval/readiness/stop 与测试钉住的约定；45,056/40,960 是显式守卫上限，不宣称成本已优化，v2/6.24 token 成本仍未测（P2-1）。完整理由见 `internal/agentcontext/corpus.go` 与 [05 §6.24.7](05-tool-contracts.md#6247-试用门槛观察与停止线09-决策的详细依据)。

**2026-12-17 预算调整**：用户明确允许适当上调文档与 Skill 预算，当前 `internal/agentcontext/corpus.go` 为 commander Skill 46,080、docs/02 41,984、docs/05 208,896、docs/08 83,968、docs/09 13,312（其余沿用），上表预算列是 28bf6d27 历史值。原因是 6.25 增补后 commander Skill 与 docs/05 仅余 4 B / 1 B，且 docs/09 实测 12,605 B 已超出原 10 KiB；这是按角色审查后的调整，不是统一放宽，04/06 等未超限项仍保持原上限。

**2026-12-24 预算调整**：任务书瘦身把声明语义迁到 on-demand 的 `collaborate` Skill，其预算从 40,960 B 调到 46,080 B（当时 44,989 B）；dispatch golden 从 8,278 字降到 4,560 字（`writeHandoff` 4,376 → 2,026 字）。该调整不改变其他语料上限。

**2026-12-26 预算调整**：docs/01 从 57,344 B 调到 59,392 B（当前 57,577 B），docs/04 从 58,000 B 调到 60,000 B（当前 59,473 B），docs/05 从 208,896 B 调到 212,992 B（当前 209,089 B），docs/09 从 13,312 B 调到 26,624 B（当前 24,167 B）；分别用于当前任务文档/覆盖清单契约、harness 合并后的当前状态表、读契约与最终审计记录、七条链路的有限状态模型与核心流程图。其余语料上限不变。

历史 P5 基线（2026-12-14）：快照 15,470 B / SHA `16b0d33f856fb1145b38aebb0dc33123d9450a03fe16fddf6135598e9eb46353`；描述合计 7,699 B（board 831、wake 1258、focus 1127、facts 2556、changes 1080、readiness 847）；见 §4.2。

历史 v2 基线（2026-12-15 读面真实性修复前）：快照 18,055 B / SHA `b2248cc5b17640144c60db661a2ca3e909e442a34138307e3f9a0b4ebd30d6f6`；描述合计 9,846 B（board 1372、wake 1240、focus 1625、facts 3205、changes 1147、readiness 1257）。

历史 6.17 基线（记录版本/焦点 240 校准前）：快照 19,510 B / SHA `bd8c07b5fc208e3367c61481b48d500bd52cf839e83658c5ab64fe3b8d8319a0`；描述合计 11,296 B（focus 2015、facts 3523、changes 1281；board/wake/readiness 同上）；layered facts 1,754 B。

历史 6.20 基线（6.22 历史版本读取前）：快照 20,278 B / SHA `e1d09254f5a1c13ced6828d33903ff9b44098d771d4c4c5b1b86df638de52f9f`；描述合计 12,064 B（facts 4,000 B）；layered facts 1,979 B。

历史 6.22 基线（6.23 读面纠正前）：快照 22,312 B / SHA `7752dce3…`；描述合计 13,316 B；layered facts 2,455 B。

历史 6.23 基线（6.24 refs 读面前）：快照 22,885 B / SHA `2a2b1047d80a7ea6977262fa0c51121aafa3bb9c51f9374f328468edf982914d`；描述合计 13,894 B（board 1708、wake 1240、focus 2156、facts 5579、changes 1431、readiness 1780）；layered facts 2,638 B。
