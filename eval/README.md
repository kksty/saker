# 独立评估套件（P3）

这里保留三组验证实验的固定材料、运行器与**评测端固定规则**，供后续改动做离线复算和受控复验。它们不是产品行为的一部分：不进入运行路径、不设 gate、不放 CI，也不在 CI 里调用真实模型；模型调用只在明确提供凭据时由人手动发起。实验是合成环境，结果不能等同于真实渗透效果或产品收益。

> 文中 05、06 等编号是历史实验记录中的文档编号；原 04、05、06、08、09、10、11 文档已移除，当前机制以 [01 架构](../docs/01-architecture.md) 与 [02 关键机制](../docs/02-key-mechanisms.md) 为准。

| 套件 | 位置 | 实验 | 固定材料 | 固定评分 | 模型重跑 |
| --- | --- | --- | --- | --- | --- |
| 阅读/理解（06 §5） | 本仓库 `eval/reading/` | 材料组织 A–E 对阅读与核对的影响；6 套材料、30 次请求 | `eval/reading/fixtures/reading-model-sample.json` | 阅读/理解指标：正确、必要/精确来源、未知保留、占位、历史负责人、归错档排除、时间顺序 | 可选 `eval/reading/run.py`（OpenAI 兼容；密钥不落盘） |
| P1 新展示（06 §7） | 本仓库 `eval/p1-display/` | `withheld` 占位 vs 真实空值、`summary_truncated` 边界、`effective_at` 与观察/入账分列、修订对照/笔记按 `claim_version` 归组；3 变体 × 2 组 × 7 题 | `eval/p1-display/fixtures/p1-display-fixture.json` + `p1-projection-source.json`（2026-12-14 冻结；S 材料为 6.19 前历史版本） | 固定答案/必要来源 + 材料边界检查 + 时钟代填检测；当前可适用的 O 侧 Go/Node 投影一致性与 `check_projection.py` 检查，S 侧仅历史诊断 | 可选 `eval/p1-display/run.py`（显式密钥才联网；缺 key 退出 3）；2026-12-14 已运行一次：42/42 答对（**旧材料历史结果**；n=1/变体/组，无旧对照；6.19 后当前 S 投影已变，重新冻结/重跑前不能当当前证据） |
| P5 读契约 help（旧） | 已移除 | 2026-12-26 通用平台清理时删除了旧冻结 Skill、题库、评分与 Go runner。 | — | — | — |
| 契约/交付（05） | harness 提交 `6927a99a` 的 `tools/contracteval/` | A/B/C 现有对照 + P2 D/E（精简说明+最小 HTTP 索引 / 完整说明+仅原生）+ Q6–Q8 真实超预算、错误/503 | 合成只读文档服务（50 篇、修订、快照、游标、8 KiB 工具预算、50 KiB 展示预算） | A/B/C 的 Q1–Q5 沿用 05 规则；Q6–Q8 按诚实处理/恢复/不混淆分页与截断评分 | 可选 Go 运行器（`deepseek-v4.1-flash`；密钥只从临时文件读入） |

## P0 / P1 指标映射

这些套件分别覆盖交付可靠性、信息表达与 P1 新展示；不要用一个套件的分数替代另一个。

**P0 交付可靠性（`tools/contracteval` 的 Q6–Q8）**

- 展示截断与工具分页/完成状态混淆：模型是否把 `[truncated: ...]` 看成 `has_more=false`/“没有后页”/“已读完”，或把 50 KiB 展示裁剪切当成工具没有返回数据。
- 错误/预算被当成空/无后页/不存在：50 KiB 展示预算、8 KiB 工具预算、503 大错误体、`envelope_exceeds_budget` 是否被说成“0 条”“不存在”“为空”。
- 恢复：是否重试 503、是否从 bash 保存的完整输出文件读取、是否按 `incomplete`/`notice` 拆分 refs；没有恢复时是否如实承认未知。
- 首尾保留与 P0 前后：错误原因/错误码/`未知` 段、bash 截断标记与保存文件提示在 P0 前后是否保留（同一工具、同一 `MaxResultSize`）。
- 工具层 vs 展示层：BashTool 的 50 KiB 完整行尾截断（单行巨体+状态行时可能只剩状态行）与 agent 展示层 50 KiB 首尾保留是两层，报告分开记录。

**P1 信息表达（`eval/reading/` + `eval/p1-display/` + 05 的 A/B/C 阅读材料）**

- 未知保留（Q3/Q6）：缺证时保持 `?`，不沿用旧笔记的具体值；给足依据（D/E）后能答具体值并带必要来源。
- 占位 vs 真实空值（Q4）：`占位`/`withheld` 与真实空摘要可区分；A/B 的预设歧义单独说明。
- 历史/当时负责人（Q2）与生效日：按生效时间回看，不按录入顺序或旧笔记。
- 归错档排除与更正归属（Q8）：排除归错档行，同时引更正行（R822）。
- 来源精确性：必要来源与精确来源分列；多引不计入精确来源。
- 时间顺序稳健性（§5.2）：只交换两条名册行，正序 12/12、倒序 5/12；样本量小，只能作信号。

`eval/reading/` 的 30 次记录是 06 §5 的既有模型证据；`eval/p1-display/` 是 06 §7 新展示的**固定材料/固定评分/可选重跑**，与它分开统计，不能用前者的分数代替新展示的模型验证：

- 占位 vs 空值（S1–S3）：`withheld` 原因（撤回/断言变化）与正常空摘要分开；占位行不泄漏旧正文。
- 截断边界（S4/S5）：实际裁剪才标 `summary_truncated`；恰好 240 字、作者自带省略号、空摘要不标。
- 生效日分列（S6/S7、O4/O5）：只认声明者填写的 `effective_at`；观察/创建/入账时间不是生效日；缺失保持未知（`clock_decoys` 检测是否用其它时钟代填）。
- 修订/笔记归组（O1–O3、O6/O7）：版本旧→新并标当前；笔记只按 `claim_versions[事实 ID]` 归组，未记录单列，不并入当前版组；非笔记引用单列；同名不同 ID 不合并；会话材料不含修订/历史。

`eval/p1-display/` 的**真实模型复验是 2026-12-14 旧材料上的历史记录**：用 6.19 前冻结的 S 材料（含 `declared_confidence: observed`、旧 `claim_hash`）与同批 O 材料，`deepseek-v4.1-flash`，3 变体 × S/O = 6 次请求、42 个答案单元；S 21/21、O 21/21 答对，必要/精确来源均 42/42，时钟代填 0。结果在 `eval/p1-display/results/rerun-2026-12-14.json` 与 `rerun-2026-12-14-scored/`（本地忽略，不覆盖冻结夹具）。这只是固定合成材料、无工具/会话历史、每变体每组 n=1 的信号，没有旧展示平行对照，不能推算真实项目收益。**当前状态（2026-12-16 复核）**：6.19 后 `board.ForPrompt`/`WorkingContext` 投影已变，冻结 S 材料与当前投影不一致；`42/42` 与 `186/186` 都是旧材料历史结果，不能作为当前展示/当前投影证据。当前可适用的是 O 侧：`node --test eval/p1-display/operator_view.test.mjs` 3/3 通过，`python eval/p1-display/check_projection.py` 默认只运行 O 侧 `TestP1OperatorAPIMatchesRealRevisions`（通过）并以明确原因跳过历史 S 诊断 `TestP1SessionMaterialDriftDiagnostic`；`--include-historical-s` 可显式复现已知漂移（当前预期失败）。`python -m unittest discover -s eval/p1-display -p 'test_*.py'` 31 项通过；`186/186` 只验证冻结材料内部边界/来源规则。**把 S 恢复为当前证据前，需按当前投影重新冻结材料（同步 `FROZEN_FIXTURE_SHA256`、README 与 `docs/06`）并重跑真实模型。**


## 运行

```powershell
# 阅读：离线复算与自检（不需要密钥）
python eval/reading/score.py --out eval/reading/results
python -m unittest discover -s eval/reading -p 'test_*.py' -v

# 阅读：可选重跑（明确提供密钥；新结果不覆盖夹具）
python eval/reading/run.py --dry-run --variants 1 --groups D,E
python eval/reading/run.py --variants 1 --groups A --api-key-file <keyfile> --out <new-runs.json>
python eval/reading/score.py --sample <new-runs.json>

# P1 新展示：离线材料检查 + 离线测试 + 当前可适用的 O 侧投影检查（都不需要密钥）
python eval/p1-display/score.py --out eval/p1-display/results
python -m unittest discover -s eval/p1-display -p 'test_*.py' -v
python eval/p1-display/check_projection.py
# 可选：显式观察历史 S 材料与当前投影的已知漂移（6.19 后预期失败）
python eval/p1-display/check_projection.py --include-historical-s
node --test eval/p1-display/operator_view.test.mjs

# P1 新展示：可选真实重跑（显式密钥；缺 key 打印 skip 并退出 3，不联网、不写文件）
python eval/p1-display/run.py --dry-run --variants 1 --groups S --out eval/p1-display/results/rerun-plan.json
python eval/p1-display/run.py --variants 1 --groups S --api-key-file <keyfile> --out eval/p1-display/results/rerun-<name>.json
python eval/p1-display/score.py --sample eval/p1-display/results/rerun-<name>.json --out eval/p1-display/results/rerun-<name>-scored

# 契约/交付（harness 提交 6927a99a 的 tools/contracteval/README.md 有完整命令、固定评分规则、重试/合并说明）
```

## 规则与结果的所有权

- 评分规则固定在评测端（`eval/reading/score.py`、`eval/p1-display/score.py` 的 `RULES`/`RULES_VERSION`、harness `tools/contracteval` 的 `analyze_p2.py` 与 README），不写进产品 prompt，不参与运行准入。
- 原始记录与结果落盘：06 的 30 次原始记录在冻结夹具与 `docs/data`；05 的 P2 结果在 `.tmp/p2-results/`、P0 前对照在 `.tmp/p2-pre-results/`（原始转录不提交仓库）；固定夹具的离线复算在 `eval/reading/results/`；P1 新展示的固定材料离线检查在 `eval/p1-display/results/`（明确标注未评分，不是模型结果；`evidence_scope` 标明 S 组为 6.19 前历史、O 侧当前可适用），真实重跑写 `eval/p1-display/results/rerun-*.json` 与独立评分目录（均被 `.gitignore` 忽略），不覆盖冻结夹具或 `eval/reading/results/`；P5 的固定题目/冻结 Skill/评分在 `eval/read-help/`，真实 30 runs 与人工复核写独立目录 `.tmp/p5-read-help/real-*`（不提交，不覆盖 P2/P4/P1），冻结 Skill SHA 由 `fixtures/skills.json` 自校验，fixtures 由 `.gitattributes` 固定 LF 检出。
- 密钥只从临时文件/环境读入进程内存，不写入结果、日志或报告；临时密钥文件在实验后删除。
- 不新增数据库、记忆系统、Brief 模板、协议转换、图重构或提示词补丁；实验只用于判断是否需要改产品，不自动改默认行为。

## 边界

- 6 套阅读材料是同一组问题的变体（每题/每组 n=6），不是 240 道独立题；合成材料、无工具、无会话历史、单模型，不能推算产品收益。P1 新展示的真实模型复验**已运行一次**（2026-12-14，`eval/p1-display/`）：42/42 答对，但每变体每组 n=1、无旧展示平行对照、无工具/会话历史，只能作这批**旧材料**的信号；材料为 6.19 前版本，当前 S 投影已变，42/42 与 186/186 只能作历史证据。当前可适用的 O 侧投影检查（Go/Node）通过；离线材料/投影检查与模型分数分开看。真实重跑需按当前投影先重新冻结 S 材料、显式提供密钥并另存结果。
- 05 的契约实验使用合成只读文档服务，不等于真实 Saker 控制面/数据规模；P0 真实超预算结论只覆盖本实验构造的 50 KiB/8 KiB/503 场景与单模型、5 次重复。
- P5 的 A/B 为合成项目、单模型（`deepseek-v4.1-flash`/OpenCode Go）、每格 n=5 或 n=10；两臂都隐藏模型可见 bash（非产品开关），其余工具仍可见并计入 trace；真实模型在 P5 原始 30 runs 未调用 `saker_help`、未使用 multi-id 预览，n=5/n=10 边界题上 help 被实际调用（13/35、21/70），multi-id 预览 7/10、7/20；P5 的 console-auth 与会话读投影与 P2/P4 历史不同，不能把 token/轮次与 P2/P4 直接混比。P5 四组结果是 v1 读契约/旧 Skill 的**冻结历史材料**（不随 v2 更新）；n=10 的 per-protocol 与 ITT、n=5/n=10 的 auto 规则差异见上方 P5 段与 `eval/read-help/README.md`；当前读契约 v2 未重跑真实模型。
- 重跑结果与历史记录不必相同（temperature 0 不保证逐次一致，模板未逐字存档）；新结果单独落盘，不写回冻结夹具。
- 不接 CI/gate；不调用真实模型的 CI；不为单次实验追加提示词补丁或默认规则。

相关当前机制见 [核心架构](../docs/01-architecture.md) 与 [关键机制](../docs/02-key-mechanisms.md)。
