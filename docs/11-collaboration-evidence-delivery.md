# 协作、证据与交付：当前实现

本文记录 A–E 五批改动的当前行为、接口与验证边界。业务判断仍归模型和人；平台只整理材料、冻结版本、说明差异与缺口，不替读者裁定真伪。

## 1. 材料用途与目标验收（A）

[`internal/material`](../internal/material/material.go) 对每条事实给出五个用途的判断：`registration`、`acceptance`、`coverage`、`review`、`report`。每个判断含 `allowed`、`state`、`code` 与说明；`GET /api/facts/{id}/uses` 返回完整判断，`GET /api/facts/{id}` 对未遮罩事实附带 `material`。

- `source`、`artifact`、`host`、`service`、`access`、`loot` 等可核验材料可支持具体验收；不因带有源码原件而自动进入独立复核队列。独立复核只接收未撤回的 `vuln` / `cred`。
- 线索（如 `note`）即使带完整原件也仍是线索：验收给出 `clue_only`，说明“用途受限（线索）”，不能当作结论；原件字节被改动或无法读取时给出 `evidence_integrity`，说明“原件校验失败”。两个原因不合并。
- 验收按目标读取的材料：`GET /api/goals/{id}/acceptance?from=f1&from=f2` 返回 `goal_revision`、`document_revision`、`from_claim_versions`、`evidence_digests`（读取时对原件字节计算的 SHA-256）、`coverage_receipt`、`materials` 与 `expected`。
- `POST /api/goals/{id}/complete` 可带 `expected`（原样传回读取结果中的 `expected` 或整份草稿）。写回前核对目标修订、任务文档修订、引用事实、断言版本与原件摘要；任一变化返回 `409`、`code=acceptance_changed` 与 `changes` 列表，且不盖章。无 `expected` 的旧调用保持兼容，但仍做逐字节原件校验。
- 验收材料不合格返回 `400` 与 `code`、`fact_id`、`material`、`materials`。`complete` 与 `/met` 共用这一判断。目标完成回执另记 `from_claim_versions` 与覆盖回执；历史回执不被重写，后续变化由 `receipt_stale` / `receipt_changed` 表示。
- 覆盖回执保留“本次未重算字节”的口径：充分项记 `reason_code=registered`，部分项记 `clue_only`、`references_only`、`references_also`、`evidence_missing`、`evidence_pending`、`no_evidence`、`withdrawn` 等，并带 `fact_claim_version`。`claim_form=hypothesis` 或 `declared_confidence=inferred` 的材料在回执中携带 `assumption`、`assumption_label` 与说明，不能显示成已观察结果。

## 2. 零发现报告（B）

[`internal/report/selection.go`](../internal/report/selection.go) 的 `Collect` 是预检、生成、快照、证据复制、撰写提示与交付校验共用的唯一材料选择。

- 分区：`findings`（可收录 `vuln`/`cred`）、`basis`（可核对评估依据，如 `source`/`artifact`/`host`/`service`/`access`）、`clues`（仅解释范围与局限）与 `withdrawn`。`basis_eligible = findings + basis`。
- 有原件且可核对的 `findings` 或 `basis` 至少一条才可生成；没有可收录发现时可以生成零发现报告，`findings.json` 为 `[]`。仅计划、仅线索、没有事实，或必需原件缺失/无摘要/被改动/不可读时拒绝生成，并把 `block_code`、`blocked_reason` 与 `gaps` 返回给预检，不把读取失败写成零发现。
- `GET /api/reports/precheck` 保留 `reportable`、`withdrawn`、`cited`、`unreported` 等旧字段，新增 `can_generate`、`blocked_reason`、`block_code`、`material{findings,basis,clues,withdrawn,finding_candidates,basis_eligible,total}` 与 `gaps[]`；`evidence=1` 的扫描范围覆盖 findings 与 basis 的必需原件。
- 冻结快照保留 `scope`、`facts`、`goals`，新增 `basis_facts`、`clues`、`gaps`、`scope_meta` 与 `counts`；每条事实带 `role`（finding / basis / clue）、`state`、`code`、`reason`、`claim_hash`、`premises` / `premises_recorded`。`facts` 中 `role=clue` 与 `clues` 不进入发现清单。快照冻结范围、文档修订、目标与覆盖回执、证据摘要与条件。
- 报告体例见 [`saker-report`](../internal/skills/assets/saker-report/SKILL.md)：零发现正文仍须写清范围与材料、已观察结果、证据与可复查性、局限与未覆盖、空发现清单；未达成或未验收目标照实列出，未发现不能推出不存在，没有枚举清单写“验收总量未知”。
- [`validate.go`](../internal/report/validate.go) 检查 11 项：`findings_json`、`fact_exists`、`finding_coverage`、`finding_claim_versions`、`evidence_inside`、`evidence_copies`、`finding_reviews`、`finding_fields`、`report_body`、`scope_materials`、`material_counts`。零发现报告的 `findings=[]` 合法，但必须有可核对 basis，`counts` 与冻结列表、原件摘要及范围材料一致；旧快照无 `counts` 时按旧语义兼容。生成报告不修改目标或覆盖回执。

## 3. 历史查阅与当前交付（C）

历史只读查阅与当前交付是两个操作：

- `GET /api/reports/{id}/history` 对任意非 draft 报告返回诊断与三项核对：`integrity`（交付文件、快照、校验记录、原件副本摘要）、`current`（当前能否作为最新版本交付及原因）、`changes`（范围、目标回执、引用事实、核验附注、显式前提、后来新增的发现/材料/意图与未知项）以及 `summary`。
- `GET /api/reports/{id}/history/file?path=` 读取冻结的历史文件；stale 报告在交付完整时仍可读。draft、校验未通过、交付副本被改动/缺失、无法核对或无交付摘要时返回 `409` 并给出诊断，不提供损坏内容，也不回退到工作目录。路径越界 `403`，文件缺失 `404`。这些路由只在控制台（操作员）接口提供，不给受限会话增加旧内容入口。
- 当前交付仍走 `GET /api/reports/{id}/file`：仅在交付完整且当前有效时提供；stale / `incomplete` / 损坏副本拒绝，保留 `checks.json` 例外。`GET /api/reports` 与 `GET /api/reports/{id}` 保留原字段，另给 `history_available`、`delivery_available`、`latest`、`consistent`、`integrity`、`reason`、`detail`。
- 相关差异按冻结快照计算：新增无关意图只列入 `new_intents`，不阻止当前交付；新增可收录发现进入 `new_findings`（`status=not_included`）并阻止当前交付作为最新版本；引用事实更正、撤回、缺失、原件变化、范围/文档修订变化、直接显式前提变化、目标验收变化、交付完整性异常也阻止当前交付；核验附注变化只记 `review_updates`，不改变旧版事实；间接前提变化列在 `premises`（`relation=indirect`, `affects_current=false`）供读者判断，不自动阻止当前交付。
- 旧报告缺版本依据、缺冻结摘要或无法核对快照时，保留可读的历史并标记 `unknown` 与 `consistent=false`，不声称已与当前账本一致；缺快照且整体摘要变化的旧报告仍按旧规则阻止当前交付。

## 4. 显式推导前提（D）

- 事实声明的可选字段 `premises` 是 `[{"fact_id":"f_…","claim_version":N}]`，与意图的 `from_fact_ids` 分开；事实行的 `from_fact_ids` 仍被忽略并告警。前提不自动补足本条断言缺少的原件。
- 只接受同项目、未撤回、已落账的具体版本。自引（含自身历史版本）、版本 0、不存在的事实或版本、同一事实多版本，以及同批新增/更正的声明身份（同批互引）均被拒绝；错误指明 `fact_id`、请求版本与原因，绝不改绑最新版。引用历史版本时保留当时版本，声明回执与对照告警“当前已到 vN”。
- 省略 `premises` 保留既有前提；显式 `[]` 清空并记为已记录空；旧断言未记录时保持未知。排序去重后，`premises` 与 `premises_recorded` 一起进入 `claim_hash`：新增或改换前提产生新的 `claim_version`，原样重交幂等；旧断言不补字段、不改旧指纹，旧核验意见仍绑定旧断言。
- 对照 `GET /api/facts/{id}/compare`：直接引用区新增 `fact_premise`，带前提的引用版本；两侧给出所选版本的 `premises`、`premises_recorded` 与状态（`current` / `changed` / `withdrawn` / `missing_fact` / `missing_version`）；`indirect.premise_paths` 只沿显式 `fact → fact` 前提边，经中间事实标为间接；未记录前提写“未记录推导依据/无法判断”，不按时间、摘要或正文提及补写。
- 图谱为显式前提生成 `fact:<前提> → fact:<派生>` 的 `premise` 边（与 `fact → intent` 的意图前提按目标区分），SQLite 关系索引增量维护并可重建。`retrieval.PremiseImpactOf` 仅按显式前提列出直接与间接影响；E 只引用 C 时不出现在 A→D→F 的受影响项中。
- 报告快照保存每条事实的 `premises` / `premises_recorded`，历史差异按冻结断言版本展开直接与间接前提路径。

## 5. 独立阅读试验（E）

独立阅读是控制台的手动试验入口，默认不进入任务书、上下文投递、消息、报告或 gate；`SAKER_READING_TRIAL=0|false|off` 可关闭全部阅读路由与工作台入口，已保存记录保留。路由仅操作员可见，沿用现有权限与原件校验。

| 路由 | 作用 |
| --- | --- |
| `GET /api/reading/status` | 试验开关状态 |
| `POST /api/reading/sessions` | 创建会话；可选择 `originals` 或 `judgments`，也可先不选择 |
| `GET /api/reading/sessions/{id}` | 读取当前记录；刷新时追加账本更正，并记录实际展示顺序 |
| `POST /api/reading/sessions/{id}/reveal` | 切换或展开材料，分别记录“选择”与“已展示” |
| `POST /api/reading/sessions/{id}/judgment` | 自愿保存首次判断；已存在返回 `409` |
| `POST /api/reading/sessions/{id}/revise` | 改判；保留原文与理由，无首判返回 `409` |
| `GET /api/reading/materials?fact=` | 只读列出共享原件与按作者分组的判断，不建立会话 |

- “先看原件”（`originals`）展示项目原文、内置约束、授权边界、意图与验收、选定原件与来源、更正；`judgment` 类材料不出现在响应 JSON 中，只报暂缓数量。切到“查看已有判断”（`judgments`）后按作者分组展示判断，再列原件；后续可随时切换，已展示历史保留。
- 展示记录 `displays[]` 记 `category`、`version`、`order`、`shown_at` 与触发方式；选择记在 `selections[]`。首次判断缺失或恢复会话缺历史时，`prior_displays`、`blind_read`、`first_judgment_state` 标为未知，不声称完成盲读。
- 更正与撤回以 `correction` 材料追加，不隐藏、不改变已展示顺序；定向消息仍由既有 IOA 收件箱按原规则送达并推进游标，阅读会话只按收件人记录投递与 `body_shown:unknown`，不延迟或阻断，也不向其他收件人泄露。
- 共同原件按证据 ID 或内容摘要只列一次，保留引用它的判断与作者；引用次数不换算可信度。摘要相同只提示内容可能重复，不能证明采集独立；摘要不同可能是同一原件不同节选，来源关系未知。
- 合成实验见 [`eval/reading/README.md`](../eval/reading/README.md) 第 8 节与 `eval/reading/results/independent/`：3 样例 × 3 摘要条件 × 2 臂 × 2 轮换 = 36 runs，验证可见范围、轮换、评分与未决/缺答口径。它是固定脚本，不是真实模型结果。
- 真实模型初测（2026-12-30）：[`independent_model.py`](../eval/reading/independent_model.py) 复用同一夹具与可见范围规则，使用 `deepseek-v4.1-flash` 完成 36 runs / 72 个回答单元（2 次轮换）。报告见 [`eval/reading/results/independent-deepseek-2026-12-30.md`](../eval/reading/results/independent-deepseek-2026-12-30.md)，运行输出与原始记录在工作区 `output/E-deepseek-real/`。本轮所有组初答均未判错，错误沿用为 0、初错终对无样本；72 个回答单元中没有内容错误、越界引用或请求/解析错误。当前合成材料对该模型偏易，因此只说明机制可用与提示词/评分口径能跑通，不能证明独立阅读降低错误沿用；入口继续保留为操作员手动、不可自动进入的试验，是否转正需更难材料、更多模型和更大样本的复验。

## 6. 验证入口

- 后端：`go test ./internal/material ./internal/model ./internal/ledger ./internal/store ./internal/retrieval ./internal/report ./internal/reading ./internal/api`；文档语料预算：`go test ./internal/agentcontext`。
- 前端：在 `web/` 运行 `node --test --test-force-exit "tests/*.test.ts"` 与 `node_modules/.bin/tsc --noEmit`；`pnpm --filter @saker/web build` 更新 `internal/web/static`。
- 合成阅读实验：`python eval/reading/independent.py --plan`、`python eval/reading/independent.py --out eval/reading/results/independent`、`python -m unittest discover -s eval/reading -p 'test_independent.py' -v`。
- 全部样例使用临时目录、合成文件与进程内 HTTP；未访问真实评估对象，未调用外部模型。
