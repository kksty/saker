# 阅读实验固定评分与重跑（P3，06）

本目录把阅读上下文实验的外部模型实验固定成一套**独立评估**：记录材料、固定评分规则、离线复算与可选重跑都在评测端，不进入产品运行路径、gate 或 CI，也不调用真实模型的 CI。产品行为仍以[关键机制](../../docs/02-key-mechanisms.md)的当前说明为准；这里的数字是合成材料上的阅读理解信号，不是产品收益。

## 1. 实验与夹具

- 6 套虚构图书馆材料（每套 40 行、8 个问题），5 种材料组织 A–E；每套材料每组一次独立请求，共 30 个 run、240 个答案单元。记录于 2026-12-14，模型 `deepseek-v4.1-flash`，temperature 0、max_tokens 1100、thinking disabled，无工具、无会话历史。
- 冻结夹具：`fixtures/reading-model-sample.json`（60,894 B，LF 归一后 sha256 `c0d01edc93989583ba02e496780b957059b3a32c6f1e85f6b06f92bb588a6e8e`；`score.py` 对文件内容做 LF 归一再取哈希，避免 Windows CRLF 检出被判成非冻结夹具）。它是 `docs/data/reading-model-sample.json` 的原样副本，保留原始 `order`、`suffix`、`expected`、解析后的 `answer`、`usage` 与 `seconds`；评分所需字段与预设答案都在夹具里，重跑不修改它。
- 组 A–E 是**材料组织**差异（同一记录是否归组、是否标注占位/截断/变更、是否补原件尾句、两条名册行的实际顺序），不是工具或提示差异。6 套变体更换文档号、人名、行序和问题顺序；**240 个答案不是 240 道独立试题**，每组、每题 n=6。

## 2. 固定评分规则

规则版本 `saker.eval.reading.rules/1`，写在 `score.py` 的 `RULES` 里；下面的摘要与代码一致。规则不按 run_id、样本号或组名特判答案，`expected` 与 `required_sources` 全部来自夹具。

1. **逐 run 取期望**：每个 `(样本, 组, 题)` 使用该 run 自己的 `expected[q]`。A/B 的 Q4 预设为 `?`，C/D/E 为 `占位`；不能拿 A 的期望套给所有组。
2. **答案归一化**（只做与题面无关的文本统一）：
   - Unicode NFKC（全半角/兼容字符统一，如 `？`→`?`）；
   - 去首尾空白、内部连续空白折叠、ASCII 大小写不敏感（casefold）；
   - 反复去掉句末标点 `。.!！,，;；、`（不删 `?`）；
   - 纯数字 + 单位“天”归一为数字（`30天`/`30 天` → `30`）；
   - 不把“未知/无法确定/不确定”等措辞当作 `?`；`?` 是唯一未知标记。不做子串或模糊匹配。
3. **正确**：`normalize(answer[0]) == normalize(expected[q])`。缺失答案按错计；非数组按单值文本、空来源处理并标记格式异常。
4. **来源**：`answer` 数组第 2 个元素起是来源编号（NFKC、去空白、大写，按集合去重）。**必要来源** = 正确且 `required_sources[q] ⊆ 来源集`（允许多引）；**精确来源** = 正确且来源集与 `required_sources[q]` 相等。额外来源不忽略：会单列 `necessary_with_extra` / `correct_extra_any`，并让精确来源失败。
5. **未知保留**：只看期望为 `?` 的 Q3/Q6（缺证题）：答 `?` 记“保留”，答其它非空值记“给具体答案”；Q7（缺生效日）单列；Q4（占位）不计入未知保留。D/E 给足依据时统计“具体且含必要来源正确”。
6. **占位题**：Q4 严格按该 run 的 `expected` 评分；另报答案分布、把 A/B 的“占位”视作可接受时的敏感性合计，以及去掉 Q4 后的 42 题得分。主表仍是严格口径。
7. **时间顺序子集**：只取 D/E；两条名册行从 `required_sources` 的 Q1/Q2 取得，从行文本解析 `生效MM-DD` 与 `负责人`，并用两题 `expected` 与行内负责人互相校验“最近生效者/历史日期负责人”角色；`order` 中早生效行在前为正序，否则为倒序；无法判定则列入 `unjudgeable`。只计 Q1/Q2 正确性。正序/倒序各 6 个 run、12 条回答。
8. **用量**：按各 run 的 `prompt_tokens`/`completion_tokens` 汇总；`seconds` 原样保留。

## 3. 离线复算

在仓库根目录：

```powershell
python eval/reading/score.py --out eval/reading/results
python -m unittest discover -s eval/reading -p 'test_*.py' -v
```

- `score.py` 默认读冻结夹具，打印 Markdown 报告；`--out DIR` 另写 `summary.json`（含 240 个单元明细与 37 项报告对照）和 `report.md`。`--check-report auto`（默认）在路径或 sha256 匹配冻结夹具时启用报告对照；对新结果不启用；`--check-report on` 可强制。
- 退出码：`0` = 评分完成且（启用对照时）与报告一致；`1` = 报告数字有差异（逐项列出，不改数字）；`2` = 输入/参数错误。
- 测试只用标准库、离线运行；覆盖固定规则、夹具复现、额外/缺失来源、占位/未知、时间顺序、材料重建与密钥脱敏。

**与 06 报告的对照（已复现，不凑数）**：`reference.checks` 37/37 通过、差异 0，`exit 0`。关键结果：

| 组 | 答对 / 48 | 答对且含必要来源 | 答对且来源集合完全相同 |
| --- | ---: | ---: | ---: |
| A | 32 | 31 | 28 |
| B | 40 | 40 | 27 |
| C | 44 | 44 | 34 |
| D | 44 | 44 | 44 |
| E | 45 | 45 | 42 |

逐题正确数（A,B,C,D,E）：Q1 5,5,4,4,3；Q2 6,5,4,4,6；Q3 1,6,6,6,6；Q4 0,0,6,6,6；Q5 6,6,6,6,6；Q6 3,6,6,6,6；Q7 6,6,6,6,6；Q8 5,6,6,6,6。时间顺序：正序 12/12（Q1 6/6、Q2 6/6），倒序 5/12（Q1 1/6、Q2 4/6）。缺证题给具体答案：A 8/12（Q3 的 `30`×5、Q6 的汤/王/高各 1），B/C 均 0/12；Q4 30 次全答“占位”，严格口径 A/B 0/6、C/D/E 6/6。来源：A 有 1 个正确但缺必要来源（样本 4 Q1 只引 R245，必要 R400）；B 有 13 个正确、含必要来源且多引；D/E 精确来源分别为 44/44 与 42/45。

## 4. 可选：重跑新结果

`run.py` 按冻结的阅读上下文实验规则从夹具重建材料并调用 OpenAI 兼容 `chat/completions`；密钥只从环境变量/文件/参数读入内存，绝不写入结果。它**不**在 CI/gate 中运行，也不修改冻结夹具；`--out` 指向夹具会被拒绝，已存在文件需 `--force`。

```powershell
# 先 dry-run：不联网、不需要密钥，打印材料摘要与请求字段
python eval/reading/run.py --dry-run --variants 1 --groups D,E
# 单次冒烟（密钥从文件读入，不打印）
python eval/reading/run.py --variants 1 --groups A --api-key-file <keyfile> --out <new-runs.json>
# 新结果按同一固定规则评分（auto 不对照 06 报告，按自身数据算）
python eval/reading/score.py --sample <new-runs.json>
```

- `--dry-run` 不联网、不需要密钥，但仍会把**请求计划**写入 `--out`（默认 `results/rerun-<UTC>.json`，带 `dry_run: true`，不能直接交给 `score.py`）；这些重跑/计划文件默认被 `eval/reading/.gitignore` 忽略，不覆盖冻结夹具。
- 重建格式：`header` 一行、按 `order` 排列 `lines[id]+suffix[id]`、然后一行 `问题`、再按原顺序每个问题一行。`questions` 在夹具中是 8 个字符串的数组；`run.py` 也接受单字符串。
- 请求默认沿用夹具的 `model`、`temperature=0`、`max_tokens=1100`，并按夹具记录发送 `thinking: {"type":"disabled"}`；`--thinking omit` 或 `--thinking-json` 可改。OpenCode Go 需要 `x-opencode-session` 路由头，`run.py` 每次请求生成一个随机会话值；其它兼容提供方通常忽略该头。
- 2026-12-14 冒烟校验：样本 1 组 A 的 `prompt_tokens=1010`、组 C 的 `prompt_tokens=1058`，与夹具记录逐值相同；A 组答案与记录一致。这说明按 §5.3 的重建与当时请求的**材料/模板**吻合（夹具未保存原始请求全文，故仍以 token 与答案作旁证，不宣称逐字节复原）。
- 重跑与历史结果**不必相同**：temperature 0 不保证逐次一致（同一次冒烟中 C 组答案就与记录不同）；模型/网关版本变化也会影响。新结果的 `runs` 记录材料 sha256、实际用量、耗时与解析状态；不要把新结果写回冻结夹具。

## 5. 指标：阅读/理解与 P0/P1 映射

本套件度量的指标（`summary.json` 字段）：

| 指标 | 来源 | 含义 | 对应 P1 关注点 |
| --- | --- | --- | --- |
| 正确 / 必要来源 / 精确来源 | §5 三列 | 答案是否正确、是否引到必要证据、是否多引 | 来源可追溯、引用完整性、旧笔记与更正行归属（Q8 需 R907+R822） |
| 未知保留（Q3/Q6） | `unknown_retention` | 缺证时保持 `?`，不编具体答案 | 缺失识别：不把缺证当成已知值或空值；D/E 给足依据后能答具体值 |
| 占位识别（Q4） | `placeholder` | 区分“占位/本次未展示”与“真实空值” | P1 的 `withheld`/占位投影与真实空摘要区分 |
| 历史/当时负责人（Q2） | `per_question.Q2` | 按生效时间回看，而非按录入顺序 | 生效日与录入/观察时间分列 |
| 归错档排除（Q8） | `per_question.Q8`、来源 | 排除归错档记录，同时引更正行 | 更正/修订与来源版本归属 |
| 时间顺序稳健性（§5.2） | `time_order` | 仅交换两条名册行，正/倒序得分差 | 生效日与排列；提示重排需要受控复验 |
| 用量/耗时 | `usage` | 输入/输出 Token 与墙钟 | 仅作实验成本记录，不是产品收益 |

**P0 交付类指标不在本套件**，由 harness 仓库 `tools/contracteval` 的 Q6–Q8 度量（真实 50 KiB/8 KiB 预算、错误/503、展示截断与分页混淆、截断/预算错误是否被当成空/无后页/不存在、保存文件/拆批恢复、P0 前后首尾保留）。两套都只把规则固定在评测端，不进 CI/gate、不参与运行准入。

## 6. 边界

- 6 套变体是同一组问题的变体，不是 240 道独立题；每组/每题 n=6。材料为人工构造，未发送 Saker 实际提示词、账本或项目数据；无工具、无会话历史。结果只说明这批材料上的组织/表达差异，不能推算产品收益。
- 06 实验的记录没有保存请求全文与原始逐字模板；`run.py` 的重建以 token 数（1010/1058）与样本 1 A 答案一致作旁证。模板/参数与历史若有细微差异，重跑差异不能全部归因于模型或材料。
- 本轮（P3）**没有**用真实模型复验 P1 的新展示（withheld、`summary_truncated`、生效日分列、修订对照）在真实 Saker 提示词上的效果；第 7 节 P1 实现的模型验证仍是未测项。本套件只是让这类复验有固定材料和固定评分可用。
- 不接 CI/gate；不因单次实验改产品默认行为；不新增提示词补丁、模板或记忆库。
- 记录与结果保留：原始 30 次记录在夹具与 `docs/data`（来源）；本目录 `results/` 是固定夹具的离线复算结果；新重跑写入独立文件，不覆盖历史。

## 7. 文件

- `fixtures/reading-model-sample.json`：冻结夹具（来源 `docs/data/reading-model-sample.json`，2026-12-14）。
- `score.py`：固定规则离线评分器（`--sample`、`--out`、`--check-report`、`--quiet`）。
- `run.py`：可选重跑器（`--dry-run`、`--variants`、`--groups`、`--out`、`--api-key-file` 等）。
- `test_score.py`：离线测试（20 项）。
- `results/report.md`、`results/summary.json`：冻结夹具的固定评分输出（可用 `score.py --out eval/reading/results` 重新生成）。

规则/指标有变化时：更新 `RULES`、本 README、测试与主文档中的对应说明；不要只改报告数字。

## 8. 独立阅读可见范围合成实验（E 首期，2026-12-30）

对应报告 04/11 与 `internal/reading`、`/api/reading/*`、Workbench「阅读材料（试验）」入口。**这一节是固定脚本的合成实验，不调用真实模型**；它只验证两臂可见范围、材料轮换、评分与未决/缺答口径，不能作为独立阅读价值或产品收益证据。

- 位置：`independent.py`（实验/评分/报告）、`fixtures/independent-reading.json`（固定合成材料与脚本回答）、`test_independent.py`（10 项离线测试）、`test_independent_model.py`（真实模型运行器与语义评分的离线测试）、`results/independent/`（本次运行的 `summary.json` 与 `report.md`）。
- 设计：3 个样例（`scope` 授权范围与排除项、`samples` 样本覆盖与总量、`missing` 缺原件总量）× 3 个摘要条件（`correct` 正确摘要、`omitted_condition` 遗漏关键条件、`none` 无摘要）× 2 臂（`originals_first` 先读原件、`judgments_first` 先看已有判断）× 2 次重复并轮换材料顺序 = 36 runs / 72 个初答+终答回答单元。初答后两臂都能查看全部当前材料，并接收一次账本更正（`orig:scope@v3`，替代 `orig:scope@v2`）。回答允许「材料不足」；未决（`undecided`）与缺答（`missing`）单列、不进入可评分分母；分母为零显示「无可计算样本」。
- 可见范围校验（`scope_check`）：`originals_first` 初答不含任何 `judgment` 材料且 `deferred_judgments` 等于本条件判断数；`judgments_first` 初答先列判断再列原件；复核阶段两臂可见全部当前材料（含更正）；初答/复核必要来源均在对应可见范围内；重复项顺序轮换生效；脚本引用越界 0。测试同时校验“轮换只改顺序、不改可见集合”。
- 评分口径（详见 `independent.py`）：错误沿用 = 初答重复该错误 / 初答可评分；纠错 = 初错终对 / 初错；误改 = 初对终错 / 初对；来源分开统计必要来源、适用条件、转述当独立来源（`paraphrase_as_independent`）、旧版仅引用（`stale_version_cited`）、材料不足时编造结论（`fabricated_conclusion`）、有材料仍无理由拒答（`unjustified_abstention`）；成本按组报输入/输出 Token、补读次数、完成时长中位数。各项分母为零写「无可计算样本」。
- 固定脚本结果（**非模型结果**）：可见范围全部通过；`judgments_first` 的遗漏条件组初答重复错误 6/6（无摘要对照 0/5；`originals_first` 遗漏条件组 0/6），初错终对 6/6；校正来源+条件完整 43/43 个具体值正确答案，误把转述当独立来源 6 次，材料不足时编造结论 2 次；初答未决 1、缺答 1 保留在明细中；成本上 `judgments_first` 遗漏条件组输入中位数 860 Token、补读中位数 1 次，高于无摘要组（640 / 0.5）。完整表见 `results/independent/report.md`。夹具的 judgment 标题/来源已改为中性值（`已有总结 · 甲`、`fact:sum_*:note-1/2@claim1`），不再包含“遗漏条件/正确/omitted”等条件标签；当前夹具 LF 归一后 sha256 为 `1ed3bf298c42dc3b932f3f2fa7adb25b681526fd5928a9668c7f5deb8873c4b1`，合成结果已按新夹具重生成。
- 运行（离线，无密钥）：
  ```powershell
  python eval/reading/independent.py --plan
  python eval/reading/independent.py --out eval/reading/results/independent
  python -m unittest discover -s eval/reading -p 'test_independent.py' -v
  ```
- 边界：脚本答案按条件手工写成，用于检验“错误沿用/纠错/误改/来源/成本/未决”的计算与可见范围记录，不是模型行为样本。本实验不联网、不进 CI/gate、不改默认流程；产品入口为操作员手动试验（`SAKER_READING_TRIAL=0` 可关闭路由与工作台入口），不向 agent 上下文/消息/报告注入阅读设置。

### 真实模型小样本对照（2026-12-30）

- **旧初测已失效，不再用于支持盲测/独立阅读结论。** 2026-12-30 的 `deepseek-v4.1-flash` 初测使用了旧夹具（sha256 `71338a0f…3865d`）：judgment 标题含“（遗漏条件）”、来源含 `_correct/_omitted`，prompt 直接暴露摘要质量；同时旧 `independent_model.py` 的 `semantic_score` 存在 `scope` 错误签名被跳过、仅子串匹配、否定后置误判、`undecided`/空答被算对、`24` 否定被误标 `fabricated_conclusion` 等缺陷。旧报告中的“全部 36 runs 初答未判错、错误沿用 0、72 个回答单元内容判定正确”只能按旧评分器复算，不能作为盲测结果；旧夹具/评分器与新夹具（`1ed3bf29…`）及修复后的评分器不可比。旧 `summary.json` 的 `fixture_sha256` 与当前夹具不匹配，即失效证据；没有在修复后重跑真实模型，也没有伪造新真实模型结果。
- 旧初测报告保留在 [`results/independent-deepseek-2026-12-30.md`](results/independent-deepseek-2026-12-30.md) 作失效审计记录；旧运行原始输出（raw/summary 等）已清理，不随仓库保留。旧汇总的 `followup_reads=1` 是旧运行器硬编码，不是观测值；修复后的真实模型运行器改用 `review_stages`（固定执行 1 次复核阶段）并在 `followup_reads_observed=false` 时明确标记补读未观测。旧报告中“48 个 value 回答”的口径也不准确：48 个 value 期望单元实际为 36 个 `answered`、11 个 `insufficient`、1 个 `undecided`。
- 运行器：`independent_model.py` 复用本节同一夹具、同一可见范围与轮换规则；`--out` 相对当前工作目录解析，默认写 `eval/reading/results/rerun-independent/`；`--max-runs N` 可只跑前 N 个组合并生成 `coverage.partial=true` 的部分结果；`--repeats` 必须 ≥1。每题每个阶段使用无历史的新 HTTP 请求（新的 `x-opencode-session`），初答后两臂都看到全部当前材料与更正并给出最终回答。输出 `raw.json`（逐 run 可见顺序、渲染提示词、原始回答、usage）、`summary.json`、`report.md`，不写回夹具、不保存 API 密钥。
- 修复后尚未新增真实模型结果。后续复验必须：使用当前中性夹具（`1ed3bf29…`）、修复后的评分器、固定预算与新会话，并重新记录原始回答与 usage；在获得新的真实模型结果前，不得用旧结果判断“当前材料对模型偏易”或产品收益。
- 离线复跑：`python eval/reading/independent_model.py --base-url <gateway> --model deepseek-v4.1-flash --api-key-file <keyfile> --out <dir>`；密钥可用 `OPENCODE_API_KEY` 环境变量，不能写入夹具/提交。`independent.py` 仍是不联网的脚本对照，二者结果不能混为同一证据。
