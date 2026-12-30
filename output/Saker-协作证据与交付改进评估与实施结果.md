# Saker 协作、证据与交付改进：评估与实施结果

评估对象：`output/Saker-协作证据与交付改进实施报告.md`（2026-12-30）

实施基线：工作区基于 `85241e4e`，起始工作树无代码改动。报告当时核对的是 `4cf5e3bb`；本报告中的实施结果以本次完成后的工作树为准。

实施提交：`0057eae9`（功能实现）与 `3177cf25`（真实模型独立阅读对照运行器、测试与初测记录）。

## 01 评估结论

原报告的五项判断成立，建议的实施次序也已落实：

- 先统一材料用途的解释并打通零发现报告（A、B）；
- 把历史只读查阅与当前交付分开，历史差异按冻结快照计算（C）；
- 为需要推导依据的断言增加显式前提版本，并接入对照、图谱与报告（D）；
- 独立阅读坚持“记录展示事实、不声称盲读”，先以合成材料验证可见范围（E）。

实施中确认或修正了以下边界：

| 报告中的问题 | 评估与处理 |
| --- | --- |
| 只有 `vuln`/`cred` 才能出报告 | 保留“发现”只来自未撤回 `vuln`/`cred`；另设 `basis`（可核对原件的 `source`/`artifact` 等评估依据）。至少有 findings 或 basis 一条才可生成；零发现时 `findings.json=[]`，正文仍写范围、结果、证据、局限和未知。仅计划、仅线索、无材料不生成评估结论。 |
| 线索有原件与原件被改动都只显示“部分材料” | 统一由 `internal/material` 判断：线索是 `clue_only`（用途受限），原件校验失败是 `evidence_integrity`（完整性失败），分开给码与说明；验收、覆盖回执、独立复核、报告预检与 `/uses` 共用。 |
| 验收读取后所引断言被更正，旧说明可能落到新版 | 验收改为“读取草稿 → 写回核对”。草稿冻结目标/文档修订、断言版本与原件字节摘要；写回带 `expected`（兼容旧调用）时任一变化返回 409 变化清单、不盖章，旧回执保留。 |
| 报告把“发现数”当生成条件，旧报告因无关账本变化不可读 | 预检、生成、快照、证据复制、提示词与校验共用 `report.Collect`；历史查阅走只读独立接口，可读 stale 的完整报告；当前交付仍走原 `/file` 并保持保护。 |
| 内容摘要变化无法区分无关意图和依据变化 | 新报告按冻结快照计算相关差异：无关意图不再使当前交付失效；新增可收录发现、引用更正/撤回/原件变化、范围或目标变化、直接前提变化、交付损坏使当前版本需重新判断；历史正文始终按完整性与权限提供。 |
| 意图的 `from_fact_ids` 不能说明事实推导依据 | 新增事实级 `premises`（`fact_id` + `claim_version`），保留意图的 `from_fact_ids` 语义；省略保留、`[]` 清空、旧断言未记录保持未知，前提进入 `claim_hash`，旧断言不加字段不改指纹。 |
| 独立阅读可能让摘要影响判断，也可能增加成本 | 项目入口做成仅操作员可用的可退出试验，默认不进入任务书/上下文/消息/报告；合成材料验证可见范围、顺序、更正、消息投递、共同原件与恢复未知。补跑 `deepseek-v4.1-flash` 真实模型初测后，当前材料对其偏易、无错误沿用样本，只能证明机制跑通，不能证明收益。 |

### 关键取舍

1. **零发现报告的门槛是“可核对评估依据”，不是“有任意事实或线索”。** 线索只能解释范围与局限；只有线索、计划或读取失败时，预检返回 `can_generate=false` 与缺口，不生成“已完成评估”的表述。
2. **覆盖回执仍不重算字节，验收/报告/`/uses` 会重算字节。** 覆盖回执是对盖章当时账本材料的记录，老口径“本次未重算字节”保留；原件被改动后，新验收会被拒绝、报告校验失败、`/uses` 显示 `evidence_integrity`。这样既不重写历史回执，也不把已坏原件当可用材料。
3. **当前交付与历史查阅分开。** 旧 `/api/reports/{id}/file` 仍是当前交付，stale/incomplete/损坏时拒绝；新增 `/history` 与 `/history/file` 用于查阅当时的冻结材料与差异，stale 且完整时可读，损坏副本仍拒绝。旧测试行为未被破坏。
4. **旧报告没有冻结快照时不冒险放行。** 只有带完整快照的新报告能按“相关差异”容忍无关意图；缺快照的旧报告仍按整体摘要变化判断为不可确认当前一致，并在历史中标未知。
5. **间接前提只展示，不自动阻止当前交付。** D 直接引用 A@1、F 引用 D@1 时，A 更正会分别显示 D 的直接前提变化和 F 经 D 的间接关联；间接关联 `affects_current=false`，交给读者判断；报告若直接引用 D 则仍被阻塞重新核对。实现期间还修复了“线索作为中间前提时未冻结其原件摘要而被误报证据变化”的问题。
6. **E 保留为操作员手动试验，不转正为默认流程。** `SAKER_READING_TRIAL=0|false|off` 可关闭入口；真实模型初测已完成（36 runs / 72 回答单元，全部初答未判错、错误沿用 0、越界 0），但当前合成材料对模型偏易，仍需更难材料与更大样本才能判断收益。

## 02 实施结果

### A. 材料用途与目标验收

- 新增 [`internal/material`](../internal/material/material.go)：五用途 `registration` / `acceptance` / `coverage` / `review` / `report` 的统一判断，包含 `allowed`、`state`、`code`、原因、逐原件健康状态与缺口。
- `GET /api/facts/{id}/uses` 返回五用途；`GET /api/facts/{id}` 对未遮罩事实附带 `material`；`GET /api/goals/{id}/acceptance?from=…` 返回可写回的验收草稿；`POST /api/goals/{id}/complete` 接受可选 `expected`。完整契约见 [`output/A-材料用途与验收契约.md`](./A-材料用途与验收契约.md)。
- `source` / `artifact` 可支持特定验收，但不自动进入独立复核队列；`ReviewEligible` 仍只接收未撤回 `vuln`/`cred`。线索带原件仍为 `clue_only`；原件被改动为 `evidence_integrity`，两类错误不再混同。
- 覆盖回执项新增 `reason_code`、`fact_claim_version` 与假设性质字段；`claim_form=hypothesis` 或 `declared_confidence=inferred` 的材料带 `assumption`、`assumption_label` 与原因说明，显示为假设/推断而非已观察结果。
- 验收冲突返回 `409 acceptance_changed`，`changes` 覆盖 `goal_id` / `from` / `goal_revision` / `document_revision` / `claim_version` / `evidence_digest`；无 `expected` 的旧调用保持兼容。

### B. 零发现报告

- 新增 [`report.Collect`](../internal/report/selection.go)：把账本分区为 `findings`、`basis`、`clues`、`withdrawn`，并给出 `counts`、`gaps`、`block_code`。预检、生成、快照、证据复制、撰写提示与校验共用同一份结果。
- `GET /api/reports/precheck` 保留旧字段，新增 `can_generate`、`blocked_reason`、`block_code`、`material`、`gaps`；`evidence=1` 扫描 findings 与 basis 的必需原件。
- 快照新增 `basis_facts`、`clues`、`gaps`、`scope_meta`、`counts`、`role`、`state`、`code`、`reason`、`claim_hash`、`premises`/`premises_recorded`，保留 `facts`、`goals`、`scope`。
- 交付校验从 9 项扩展为 11 项，新增 `scope_materials` 与 `material_counts`；零发现报告 `findings=[]` 合法但须有可核对 basis 且计数一致；旧快照无 `counts` 时兼容。
- 重写 [`saker-report` 技能](../internal/skills/assets/saker-report/SKILL.md)（保持在 4096 字节上下文预算内），明确零发现正文结构、材料分列、空清单与“未发现不能推出不存在”。
- 相关复现：`TestZeroFindingReportFromVerifiableSourceMaterial`、`TestZeroFindingReportRefusesWhenOnlyPlanExists`、`TestZeroFindingReportRefusesClueOnlyMaterial`、`TestZeroFindingReportRefusesMissingOrAlteredOriginal`、`TestValidateZeroFindingReportChecksMaterialCountsAndBasisCopies`，以及 API 预检测试。

### C. 历史查阅与当前交付

- 新增 `GET /api/reports/{id}/history` 与 `GET /api/reports/{id}/history/file?path=`；旧 `/file` 继续只做当前交付。列表/详情新增 `history_available`、`delivery_available`、`latest`、`consistent`、`integrity`、`reason`、`detail`。
- 历史返回 `integrity`（交付摘要、快照、校验记录、证据副本）、`current`（当前是否可交付/最新/一致及原因）、`changes`（范围、目标回执、引用事实、核验附注、显式前提、新发现/材料/意图、未知项）与 `summary`；所有数组恒为 `[]`。
- 新增无关意图仅记 `new_intents`，不阻止当前交付；新增可收录发现进入 `new_findings` 并阻止最新交付；核验附注变化只记 `review_updates`；间接前提变化只提示。
- 交付副本损坏/缺失时显示完整性诊断，`/history/file` 与 `/file` 都拒绝损坏内容；历史评估不重写 `report.json`、`index.md`、`findings.json`、`snapshot.json`、回执或核验意见（测试逐字节比较）。
- 相关复现：`TestReportHistoryKeepsUnrelatedIntentCurrentAndFlagsNewFindings`、`TestReportHistoryShowsWithdrawnCitedFactWithoutRewritingReport`、`TestReportHistoryShowsCorrectedAssertionAndChangedOriginal`、`TestReportHistoryShowsVersionUnknownForLegacyFindings`、`TestReportHistoryReportsDamagedDeliveryAndRefusesContent`、`TestReportHistoryShowsDirectAndIndirectPremiseChanges`、`TestReportHistoryKeepsCurrentDeliveryWhenOnlyIndirectPremiseChanged`、`TestReportHistoryPathAndSurfaceBoundaries`。
- 前端 [`Reports.tsx`](../web/src/views/Reports.tsx) 与 [`report-trace.ts`](../web/src/lib/report-trace.ts) 完成“历史查阅 / 当前交付”切换、三块核对、零发现态与 B 预检新字段适配；损坏副本不提供正文入口。

### D. 显式推导前提

- 声明结构支持可选 `premises` 三态（省略 / 显式空 / 非空）；文件行省略沿用上一行、`[]` 清空；事实的 `from_fact_ids` 仍忽略并告警，意图语义不变。
- 只接受同项目、未撤回、已落账的具体版本；拒绝自引（含历史版本）、0 版、不存在的事实/版本、同事实多版本、同批新增/更正声明身份；错误点名 fact_id、版本与原因，绝不改绑最新版；引用历史版保留当时版本并告警当前版本。
- `premises` 排序去重后与 `premises_recorded` 进入 `claim_hash`；改换前提生成新 `claim_version`，重交幂等；旧断言不补字段、不改旧指纹、旧核验仍只匹配旧版。`store.FactAtClaim` 可读取当前/历史具体版本，缺失返回未找到。
- 事实对照新增 `fact_premise`、两侧 `premises` 状态、`indirect.premise_paths` 与 `PremiseImpactOf`；未记录前提显示“未记录推导依据/无法判断”。图谱与 SQLite 关系索引新增事实→事实 `premise` 边，可增量和重建。
- 报告快照保存 `premises`/`premises_recorded`，历史差异展开直接和间接路径；前端事实详情、对照与图谱已展示前提版本与状态。完整接口说明见 [`docs/11-collaboration-evidence-delivery.md`](../docs/11-collaboration-evidence-delivery.md)。
- 相关复现：`TestClaimHashPremisesChangeVersionAndKeepLegacyFingerprint`、`TestPremisesOmittedEmptyClearedAndReorderedAreIdempotent`、`TestPremisesValidationRejectsWithoutRebinding`、`TestPremisesInSameBatchAreRejectedAndFixedByNewBatch`、`TestCompareExplicitPremisesShowDirectVersionChangeAndIndirectPath`、`TestGraphRelationsAndSQLiteNeighborhoodIncludeFactPremiseEdges`。

### E. 独立阅读试验

- 新增 [`internal/reading`](../internal/reading/reading.go)、`/api/reading/*` 与 Workbench「阅读材料（试验）」入口；仅操作员可见，`SAKER_READING_TRIAL=0|false|off` 可关闭，记录以独立文件保存在项目 `reading/sessions/`，重启可读。
- `originals` 视图只在响应中呈现项目原文、约束、授权边界、意图与验收、选定原件和更正，暂缓判断；`judgments` 视图按作者展示已有判断与原件。选择 `selections[]` 与实际展示 `displays[]` 分开，记录类别、版本、顺序与时间。
- 首次判断自愿保存；改判保留原文与理由；恢复会话缺历史时 `prior_displays`/`blind_read`/`first_judgment_state` 标未知，不声称盲读。更正与撤回以追加材料显示，不改已展示顺序；定向消息仍按原有 IOA 收件人与游标规则送达，不延迟、不向其他收件人泄露。
- 共同原件按证据 ID 或内容摘要只列一次，保留各作者判断；引用次数不换算可信度，并说明摘要相同不能证明采集独立、摘要不同可能是同一原件节选。
- 合成实验 36 runs / 72 个初答+终答单元，仅验证可见范围与计算口径；结果报告见 [`output/E-独立阅读试验-证据.md`](./E-独立阅读试验-证据.md)、[`eval/reading/results/independent/report.md`](../eval/reading/results/independent/report.md)。
- 真实模型初测（2026-12-30）：新增 [`independent_model.py`](../eval/reading/independent_model.py)，复用同一夹具、顺序与轮换，以 `deepseek-v4.1-flash`（thinking=disabled、temperature=0）跑 36 runs / 72 个回答单元。所有组初答均未判错（未决/缺答 0），错误沿用 0、初错终对无样本、初对终错 0；72 个回答单元内容判定正确，其中 48 个 value 回答满足条件并引用必需原件；把判断当独立来源 0、越界引用 0、请求/解析错误 0。输入 token 中位数约 1226–1357/run，输出约 174–194/run。结果见 [`eval/reading/results/independent-deepseek-2026-12-30.md`](../eval/reading/results/independent-deepseek-2026-12-30.md) 与 `output/E-deepseek-real/`。当前材料偏易，不能据此判断独立阅读是否减少错误沿用；继续保留为可退出试验，不转正。

## 03 验收对照

| 编号 | 预期可观察结果 | 本次结果 |
| --- | --- | --- |
| A1 | 同一源码原件作为 `source`/`artifact` 均可支持相应验收，均不自动进入独立复核队列 | 通过；`TestSameSourceOriginalSupportsSourceAndArtifactAcceptanceWithoutReview` |
| A2 | 线索有原件、验收前原件被改：分别提示用途受限与原件校验失败 | 通过；`TestClueWithOriginalAndAlteredOriginalGiveDistinctAcceptanceReasons`、`TestCoverageReceiptMarksHypothesisNature` |
| A3 | 验收读取后断言更正：列变化版本、不盖到未核对新版、旧回执保留 | 通过；`TestAcceptanceCorrectionAfterReadReturns409AndKeepsOldReceipt` 及目标/文档/原件变化测试 |
| B1 | 有可核对材料、无发现、总量未知：可生成零发现报告，空清单，正文说明材料与未知范围 | 通过；`TestZeroFindingReportFromVerifiableSourceMaterial` |
| B2 | 仅计划、仅线索或原件读取失败：说明缺口，不生成无依据零发现 | 通过；四个零发现拒绝/线索测试与 API 预检 |
| C1 | 新增无关意图历史可读且不误报；新增相关发现只有它提示未收录 | 通过；`TestReportHistoryKeepsUnrelatedIntentCurrentAndFlagsNewFindings` |
| C2 | 引用撤回、旧版缺版本、交付副本损坏：分别展示，原报告不改写 | 通过；撤回/缺版本/损坏/范围测试 |
| D1 | A 更正后，D 显示直接前提变化，F 显示经 D 的间接路径，E 不受影响；未记录前提不推断 | 通过；`TestCompareExplicitPremisesShowDirectVersionChangeAndIndirectPath` 与历史前提测试 |
| D2 | 省略保留、`[]` 清空、排序去重幂等、改换产生新版、非法版本/自引/同批互引拒绝 | 通过；`TestPremisesOmittedEmptyClearedAndReorderedAreIdempotent`、`TestPremisesValidationRejectsWithoutRebinding`、`TestPremisesInSameBatchAreRejectedAndFixedByNewBatch` |
| E1 | 先原件后展开判断，期间更正和定向消息正确投递、顺序保留、更正不隐藏 | 通过；`TestReadingE1CorrectionsAndDirectedMessagesStayVisibleAndOrdered` |
| E2 | 恢复会话缺历史标未知；三人共享原件只列一次、保留分歧判断 | 通过；`TestReadingE2SharedOriginalOnceAndDivergentJudgmentsKept`、`TestReadingE2ResumeWithoutHistoryMarksPriorDisplaysUnknown` |

## 04 隔离验证记录

所有验证使用临时目录、合成文件与进程内请求，未访问真实评估对象，未调用外部模型。

| 验证 | 命令 | 结果 |
| --- | --- | --- |
| 全量 Go 测试 | `go test ./... -count=1 -timeout 600s` | 全部包通过（含 `internal/api` 约 119s、`internal/retrieval` 约 43s、`internal/store` 约 34s） |
| 语料与预算 | 包含在全量中的 `internal/agentcontext` | 通过；`docs/01` 在 65,536 B、`docs/02` 在 45,056 B、`saker-report` 技能在 4,096 B 预算内 |
| 前端类型检查 | `web/node_modules/.bin/tsc.cmd --noEmit` | 通过 |
| 前端测试 | `node --test --test-force-exit "tests/*.test.ts"`（在 `web/`） | 1284 passed / 0 failed，含新增报告历史 16 项、前提 11 项、阅读 8 项 |
| 前端构建 | `pnpm --filter @saker/web build` | 通过，已更新 `internal/web/static` 嵌入资源 |
| 阅读实验测试 | `python -m unittest discover -s eval/reading -p 'test_*.py'` | 30 项通过（其中新增独立阅读 10 项） |
| 阅读实验重跑 | `python eval/reading/independent.py --out eval/reading/results/independent` | 36 runs / 72 回答单元；可见范围通过；脚本指标仅作口径验证 |
| 真实模型初测 | `python eval/reading/independent_model.py --model deepseek-v4.1-flash --repeats 2 --workers 4 --out output/E-deepseek-real` | 36 runs / 72 回答单元；请求/解析错误 0，越界 0；全组初答未判错、错误沿用 0，当前材料偏易 |

## 05 边界与未决

- **真实模型初测不能证明收益**：已用 `deepseek-v4.1-flash` 完成 36 runs / 72 回答单元（`thinking=disabled`、`temperature=0`、单 run 输入上限 8000 / 输出上限 800 token、2 次轮换）；所有组初答未判错，错误沿用 0、初错终对无样本。当前合成材料对该模型偏易，无法估计“先看原件”是否减少错误沿用或误改。需更难、更接近真实协作的材料与更多模型/更大样本复验后，才决定是否保留或转正；现阶段不建议把阅读入口转为默认流程或 agent 自动入口。
- **旧报告能力边界**：没有 `snapshot.json` 或冻结版本信息的旧报告无法按相关差异判断，仍保守地按整体摘要变化处理；其历史正文/诊断可读，但不能声称与当前一致。
- **间接前提的取舍**：当前仅直接前提变化阻止当前交付，间接关联列出供判断。如果后续实证要求“间接变化也必须重新交付”，只需调整历史判定并更新对应测试，不必改变写入与对照契约。
- **报告列表成本**：`listReports` 会逐份评估历史并校验被引原件；报告数量很大时可再加缓存，本次先保证正确性与历史不被改写。
- **验收写回并发**：草稿核对覆盖“读取后、写回前”的先后变化；API 层检查与 store 盖章之间若发生并发写入，store 仍以当前事实校验并保留历史回执，当前未新增分布式锁或事务级 CI。
- **E 的试验开关**：默认只提供操作员手动入口；开关关闭时路由 404，记录保留。

## 06 核对入口

- 代码：`internal/material`、`internal/report`、`internal/reading`、`internal/api/{acceptance,report_history,reading}.go`、`internal/ledger/premise_validation.go`、`internal/retrieval/{compare,premises,premise_impact}.go`。
- 文档：[`docs/11-collaboration-evidence-delivery.md`](../docs/11-collaboration-evidence-delivery.md)、[`docs/01-architecture.md`](../docs/01-architecture.md) 第 8 节、[`docs/02-key-mechanisms.md`](../docs/02-key-mechanisms.md) 第 2 节与报告交付检查、[`docs/09-state-models.md`](../docs/09-state-models.md)。
- 证据：[`output/A-材料用途与验收契约.md`](./A-材料用途与验收契约.md)、[`output/E-独立阅读试验-证据.md`](./E-独立阅读试验-证据.md)、[`eval/reading/results/independent/report.md`](../eval/reading/results/independent/report.md)。
