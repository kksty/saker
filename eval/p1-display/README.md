# P1 新展示评估（`eval/p1-display`）

本目录把 [docs/06 §7](../../docs/06-reading-context.md#7-第一轮实现与验证2026-12-14) 的 P1 新展示固定成一套**独立、可离线复算**的小评估：固定材料、固定问题/预期/必要来源、固定评分规则、可选的真实模型重跑器，以及不需要真实模型的「真实 Saker 投影 → 材料」检查（当前可适用的 O 侧 Go + Node 一致性；历史 S 侧漂移诊断显式跳过）。它不进入产品运行路径、不设 gate、不接 CI，也不在无密钥时调用模型。

> **证据状态（2026-12-16 复核）**
>
> - **历史（2026-12-14 旧材料）**：真实模型上的 P1 展示复验**已运行一次**（`deepseek-v4.1-flash`，3 变体 × 2 组 = 6 次请求、42 个答案单元）：S 组 21/21、O 组 21/21 答对，必要来源与精确来源也均 21/21，时钟代填 0；结果在 `results/rerun-2026-12-14.json` 与 `results/rerun-2026-12-14-scored/`（本地证据，`.gitignore` 忽略，不覆盖冻结夹具）。该次运行的冻结 S 材料是 **6.19 前版本**（含 `declared_confidence: observed` 与旧 `claim_hash`）；当前 `board.ForPrompt`/`WorkingContext` 投影已与它不一致。**42/42 与离线材料检查 186/186 都是 2026-12-14 旧材料上的历史结果**，重新冻结/重跑前不能作为当前展示或当前模型证据。样本很小（每变体每组 n=1）、无工具/会话历史、单模型，也没有旧展示平行对照，不能推算真实项目或会话收益；边界见 §6.1。
> - **当前可适用**：O 侧操作员视图仍与当前代码一致（Node 3/3、Go `TestP1OperatorAPIMatchesRealRevisions` 通过）；冻结材料自身的边界/来源检查 186/186 通过（只验证冻结材料内部规则）；`python -m unittest discover -s eval/p1-display -p 'test_*.py'` **31 项通过**；`python eval/p1-display/check_projection.py` 默认只检查当前可适用的 O 侧，并以明确原因跳过历史 S 侧漂移诊断。
> - **已知漂移没有隐藏**：`python eval/p1-display/check_projection.py --include-historical-s` 会显式复现历史 S 材料与当前投影的不一致（当前预期退出 1，输出 `[drift]`）；`test_score.py` 的同名断言也把“已知漂移仍可见”固定为测试。把 S 当当前证据前，需按当前投影重新生成/冻结材料、同步 `score.py` 的 `FROZEN_FIXTURE_SHA256` 与文档，并重跑真实模型。

## 1. 覆盖的 P1 展示点

| 维度 | 固定问题 | 材料里的关键区别 |
| --- | --- | --- |
| `withheld_vs_empty` | S1/S2/S3 | `withheld.reason=withdrawn` 与 `assertion_changed` 是占位（无标题/摘要/版本/时间），正常空摘要记录保留 `"summary": ""` 且无 `withheld`；变更行带 `content_state` |
| `summary_truncated` | S4/S5 | 实际裁剪标 `summary_truncated: true`；恰好 240 字不标；作者自带省略号不标；正常空摘要不标；占位行不标 |
| `effective_at_separation` | S6/S7/O4/O5 | `effective_at` 只来自声明者；与 `observed_at`/`created_at`/`claim_entered_at`/本版入账/声明时刻分列；缺失时显示/按未提供处理，不代填 |
| `revisions_notes_grouping` | O1/O2/O3/O6/O7 | 版本按断言版本旧→新并标当前；笔记严格按 `claim_versions[事实 ID]` 归组；未记录版本单列；旧笔记不并入当前版组；非笔记引用单列「其他直接引用」；同名不同 ID 不合并 |

**两组材料对应不同的可见范围**：

- **S（会话阅读材料）**：`board.ForPrompt` 的 `recent_findings` + `retrieval.WorkingContext` 的 `changes` 与 `survey`。这是会话实际能读到的摘要层；会话读取修订/对照/历史接口返回 404，所以 S 里**没有**旧版正文、`direct_references`、`current_fact` 或任何版本列表。
- **O（操作员修订对照）**：操作员视图（`/api/facts/{id}/revisions` 的渲染结果）。旧版本正文、笔记归组和「其他直接引用」只在这里出现；它**不是**会话阅读材料。

P1 的产品边界保持原样：生效日由声明者从原件填写，平台不从摘要/正文解析、不从观察/入账时间推断；修订对照与对照取读取时的当前笔记修订，旧笔记历史版本不并入；会话读不到修订/对照/历史，因此旧正文不会通过新视图回到会话；默认 board/survey 排列没有被本轮改动，排列收益仍待真实提示词复验（见 docs/06 §7.4、§8）。

## 2. 固定材料与来源

- `score.py`/`run.py` 对夹具文件内容做 LF 归一再取 sha256，避免 Windows CRLF 检出与其它平台算出不同哈希；下面的 sha256 均指 LF 归一值。
- `fixtures/p1-display-fixture.json`：**冻结夹具**（LF 归一后 sha256 `384f5c8f875b25d4dd30b6ed672e71a114c0724fb994826f236a642749bc33df`；3 个变体 × 2 组 × 7 题 = 42 个答案单元）。保存每组的 `material`、`questions`（含题号/维度/题面）、`expected`、`required_sources`、`checks`、`clock_decoys`；**不保存模型答案**。sha256 记录在 `score.py` 的 `FROZEN_FIXTURE_SHA256`（变更夹具须同步更新并说明原因）。
- `fixtures/p1-projection-source.json`：材料来源与离线一致性测试的场景输入（不发送给模型）：会话侧的事实/变更/显示时钟，操作员侧的 3 个断言版本、同名不同 ID 的另一事实、当前笔记、意图与意图笔记，以及固定的修订接口响应形状 `revisions_api`。
- **S 材料不是手写散文（2026-12-14 时点）**：由当时真实的 `board.ForPrompt` + `retrieval.WorkingContext`（同一未确认交付在更正/撤回后重读）生成，记录 ID 映射为固定 ID，运行时的 `claim_entered_at`/`retracted_at` 用 `display_clocks` 固定为可读时间；**在冻结时点**其余字段（含 `claim_hash`、`summary_truncated`、`effective_at`、`observed_at`、`content_state`、`withheld`）与真实投影逐字段一致。**6.19 后当前投影已变**：当前 S 材料仍是旧字段/旧哈希，因此只作历史材料；`projection_consistency_test.go.txt` 的 S 侧比较是历史诊断（默认跳过）。`check_projection.py` 通过 `go test -overlay` 临时注入 `internal/retrieval`（仓库 gate 要求 Go 包只能在 `cmd/`/`internal/` 下；不写产品文件，见 docs/06 §4 的同一做法），在临时账本重放同一场景并逐行核对 S 材料的三个 JSON 块；当前默认只运行 O 侧检查。
- **O 材料不是手写渲染（当前仍适用）**：`render_operator.mjs` 直接调用 Saker 控制台真实辅助函数 `web/src/lib/fact-revisions.ts`（`revisionVersionRows`/`revisionNoteGroups`/`revisionOtherReferences`）渲染固定 `revisions_api`；`operator_view.test.mjs` 校验夹具与真实渲染一致（当前 3/3 通过）。`projection_consistency_test.go.txt` 另用真实 `retrieval.Revisions` 重放操作员侧场景，核对版本顺序、`effective_at`/`observed_at`/首次创建、笔记正文/作者/版本/记录版本、未记录版本的意图笔记，以及同名不同 ID 的另一事实不会混入本文档的 `claim_versions`/`record_versions`；该 O 侧测试是当前可适用检查，仍通过。
- **固定材料里的时钟说明**：`effective_at`、`observed_at`、`created_at` 逐值取自场景事实；`claim_entered_at`、`retracted_at`、版本入账/声明、笔记写于、意图写于等运行时时钟在材料里固定为可读值。Go 测试在 2026-12-14 冻结时点校验真实投影确实给出这些字段（非零、分列、必需时缺失）；`effective_at`/`observed_at`/`created_at` 以及可设置的意图笔记时间精确核对，其余运行时时钟只核对存在/分列，不要求等于固定值。S 侧该比较当前仅作为历史诊断。
- 材料是合成场景（虚构图书馆/博物馆/档案馆文档），不是真实项目数据；每个变体更换记录 ID、人名、日期、文本与长度（240 字边界保持一致）。每个变体每题只请求一次，n=3，只能作信号。

## 3. 问题、预期与来源

- 答案约定与 06 一致：模型输出 JSON 对象，键为题号，值为 `[答案, 来源ID, ...]`；来源是材料中出现的记录 ID、`record_id` 或文档 ID。**必要来源** = 正确且 `required_sources ⊆ 来源集`；**精确来源** = 正确且来源集与 `required_sources` 完全相同；多引/少引/错引均失败。
- S 题的来源：对应事实记录 ID（S1–S7）。O 题的来源：笔记 `record_id`（O1–O3）、本文档 ID（O4–O6）、意图 ID（O7）。所有 `required_sources` 都必须能在材料中找到（离线检查强制）。
- `expected` 可为字符串或**预登记的可接受写法列表**（在发出任何新请求前固定）：S7 缺生效日接受 `未提供/未声明/未记录/未知/?`；O2 接受 `未记录/引用断言版本未记录`；O7 接受 `其他直接引用/其他引用`。这是为了避免「语义答对但措辞不同」被误判，不是事后看结果放宽；其它题保持严格。
- 归一化只做与题面无关的文本统一（规则见 `score.py` 的 `RULES`）：NFKC、大小写不敏感、空白折叠、去句末标点（不删 `?`）；日期统一为 `MM-DD`（`2026-03-14`/`3月14日`/`03-14`）；版本统一为数字（`v1`/`版本1`/`第1版`/`1`）；`30天`/`30 天` → `30`。`未知` 不等价于 `?`。
- **时钟代填检测**：`clock_decoys` 逐题预登记观察/创建/入账日期；若模型在 S6/S7/O5 用这些日期作答，记为「用其它时钟代填」，不只看对错。S6 正确答案是声明的生效日；S7/O5 正确答案是未提供（或 S7 的可接受未知写法）。

## 4. 评分与报告

`score.py` 完全离线，读冻结夹具或 `run.py` 的新结果：

- 永远运行**材料边界检查**：`checks.must_contain` / `must_not_contain`（旧正文、`direct_references`/`current_fact`/`revisions` 不得出现在 S；O 必须有版本/笔记分组/未提供/其他引用等）、每个 `required_sources` 必须出现在材料中、S 不得含修订/历史字段。
- 夹具**不含 answer** 时：`scoring.status = "no_model_answers"`，报告明确写**未评分**，不生成/不推断模型分数；`--dry-run` 计划则标 `dry_run_plan`，同样只做材料检查。
- 样本含 answer 时：逐 `(variant, group, question)` 评分，输出 `totals`（按组）、`dimensions`（按 P1 维度）、`per_question`、答案分布、`unknown_retention`（S7/O5 保留 vs 给具体答案 vs 时钟代填）、`clock_borrowed` 明细。错答只报告，不会让退出码非零；退出码只反映输入错误（2）或材料/规则检查差异（1）。
- 报告区分证据状态：`scored` / `no_model_answers` / `dry_run_plan`。不得把 `no_model_answers` 的离线检查写成模型验证。

## 5. 运行

在仓库根目录（PowerShell 示例）：

```powershell
# 1) 固定材料的离线检查与复算（不联网、不需要密钥；不含模型答案，因此不评分）
python eval/p1-display/score.py --out eval/p1-display/results

# 2) Python 离线测试（固定规则、合成评分、runner 的 dry-run/缺 key skip/密钥脱敏）
python -m unittest discover -s eval/p1-display -p 'test_*.py' -v

# 3) 当前可适用的真实 Saker 投影检查（不需要模型，使用临时账本；
#    以 go test -overlay 临时注入 internal/retrieval，不写产品文件、不新增 Go 包）。
#    默认只运行 O 侧操作员投影检查；历史 S 侧漂移诊断以明确原因跳过。
python eval/p1-display/check_projection.py

# 3b) 可选：显式观察历史 S 材料与当前投影的已知漂移（6.19 后预期失败；不写结果/产品文件）
python eval/p1-display/check_projection.py --include-historical-s

# 4) 操作员视图：真实 web 修订视图辅助函数渲染固定 revisions 响应，并与夹具 O 材料比对
node --test eval/p1-display/operator_view.test.mjs

# 5) 可选：真实模型重跑（仅在显式提供密钥时联网；新结果另存）
python eval/p1-display/run.py --dry-run --variants 1 --groups S --out eval/p1-display/results/rerun-plan.json
python eval/p1-display/run.py --variants 1 --groups S --api-key-file <keyfile> --out eval/p1-display/results/rerun-<name>.json
python eval/p1-display/score.py --sample eval/p1-display/results/rerun-<name>.json --out eval/p1-display/results/rerun-<name>-scored
```

- 无密钥时 `run.py`（非 dry-run）打印 `[skip] ...` 并退出 **3**，不联网、不写结果文件；`--dry-run` 退出 0 并写出请求计划。密钥只从环境变量（默认 `OPENAI_API_KEY`）/`--api-key-file`/`--api-key` 读入内存；不打印、不写入结果或日志，响应中若出现密钥文本会被 `[redacted]` 替换，落盘前还会检查并中止。`--out` 指向冻结夹具/投影来源会被拒绝；已存在文件需 `--force`。
- `--dry-run` 计划可以交给 `score.py` 做材料检查，但 `scoring.status` 为 `dry_run_plan`，**不评分**、不能当作真实运行结果。新结果/评分输出写独立文件/目录（`results/rerun-*.json` 与 `results/*-scored/` 已被 `.gitignore` 忽略），**不覆盖冻结夹具，也不写 `eval/reading/results`**。`score.py --out` 拒绝写入 `eval/reading/` 与 `eval/p1-display/fixtures/`。
- 可选重跑默认沿用夹具的 `model=deepseek-v4.1-flash`、`temperature=0`、`max_tokens=1100`、`thinking disabled` 与阅读实验的 OpenCode Go 网关；可用 `--model`/`--temperature`/`--max-tokens`/`--base-url`/`--thinking` 覆盖。重跑结果不必与历史/未来一致；temperature 0 不保证逐次一致。
- 结果目录：`results/report.md`、`results/summary.json` 是**固定夹具的离线检查**输出（不含模型答案，明确标未评分），可重复生成；**它们不是模型结果**。

## 6. 指标映射与边界

| 本目录指标 | 对应 P1 关注点 | 证据类型 |
| --- | --- | --- |
| S1/S2/S3 正确与答案分布 | 占位 vs 真实空值；占位原因（撤回/断言变化）可见 | 固定材料 + 离线检查；S 侧 Go 投影仅为历史诊断（6.19 后漂移）；模型 2026-12-14 旧材料历史（3/3） |
| S4/S5 正确与答案分布 | `summary_truncated` 只在实际裁剪时出现；边界干扰项 | 固定材料 + 离线检查；S 侧 Go 投影仅为历史诊断；模型 2026-12-14 旧材料历史（3/3、3/3） |
| S6/S7、O4/O5 正确、`clock_borrowed`、`unknown_retention` | 生效日只来自声明者、与观察/入账分列；缺失不代填 | 固定材料 + 离线检查；O4/O5 的 O 侧投影当前仍核对；S6/S7 的 S 侧仅历史诊断；模型 2026-12-14 旧材料历史（均 3/3，时钟代填 0） |
| O1/O2/O3/O6/O7 正确与答案分布 | 笔记按 `claim_version` 归组、未记录单列、不并入当前、当前版读取、其他引用分开、同名不同 ID 不合并 | 固定材料 + Node 真实视图渲染（当前 3/3）；Go `Revisions` O 侧当前一致；模型 2026-12-14 旧材料历史（均 3/3） |
| `material_checks` | 会话边界：旧版正文与修订/历史字段不进入会话材料；必要来源可见 | 离线检查 186/186 通过（仅冻结材料内部规则，不表示当前 S 投影一致） |

**2026-12-14 时点完成（历史）与 2026-12-16 复核状态**：

- 固定夹具 3 变体 × 2 组 × 7 题（42 单元）；离线材料/规则检查 `186/186` 通过、差异 0，`score.py` exit 0；报告明确为 `no_model_answers`（未评分）；`summary.json`/`report.md` 现带 `evidence_scope` 说明 S 组为历史、O 侧当前可适用。`186/186` 只说明冻结材料内部边界/来源规则成立。
- Go（2026-12-14 时点）：`python eval/p1-display/check_projection.py` 通过——真实 `WorkingContext`（含交付重放）、`board.ForPrompt` 与 `retrieval.Revisions` 复现固定材料/`revisions_api` 的可核对字段；同名不同 ID 未混入。overlay 是临时的，不写产品文件。
- Go（2026-12-16 复核，当前口径）：6.19 后冻结 S 材料与当前投影不一致（survey 缺 `declared_confidence`、`claim_hash` 不同）；`check_projection.py` 默认运行当前可适用的 O 侧 `TestP1OperatorAPIMatchesRealRevisions`（通过），并以明确原因跳过历史 S 诊断 `TestP1SessionMaterialDriftDiagnostic`；`--include-historical-s` 可显式复现已知漂移（退出 1，输出 `[drift]`）。
- Node（当前）：`node --test eval/p1-display/operator_view.test.mjs` 3/3 通过——O 材料与真实控制台修订视图辅助函数渲染一致，笔记归组/生效日分列符合 P1 规则。
- Python（当前）：`python -m unittest discover -s eval/p1-display -p 'test_*.py' -v` 通过（**31 项**，离线；含证据范围字段、固定材料检查、输出保护、合成评分、dry-run、缺 key skip、密钥脱敏，以及默认 O 侧 overlay 投影测试和“显式请求历史 S 诊断时已知漂移仍可见”的测试；无 Go 时 2 项投影测试跳过）。2026-12-14 时点的 29 项里 S 侧投影 1 项失败已改为历史诊断，不再作为当前失败。
- 真实模型（历史）：2026-12-14 用 `run.py` 对 3 变体 × S/O 组运行 6 次请求（全部 HTTP 200、7/7 解析），42/42 答对、必要/精确来源 42/42、时钟代填 0；`score.py --sample` 复核 `186/186` 材料检查仍通过。首次直连因 Python-urllib 默认 User-Agent 被网关 Cloudflare 返回 403/1010，runner 改为发送 `User-Agent: cyber-harness/0.x` 后重跑成功；不涉及评分/材料改动。结果与评分输出在 `results/rerun-2026-12-14.json`、`results/rerun-2026-12-14-scored/`（本地证据，`.gitignore` 忽略）。**这些结果是 6.19 前冻结材料上的历史记录，当前 S 投影已变，不能作为当前展示或当前模型证据。**

**仍未做（不要声称已做）**：

- **新旧展示的平行对照**：没有在相同材料/问题下运行旧展示作为对照，因此不能把 42/42 归因于某一条 P1 改动；没有测量真实 Saker 提示词下的阅读效果、推理收益或上下文成本。
- **样本与外部效度**：每变体每组只有 1 次（n=1），3 个合成变体、单个模型、无工具/会话历史；42 个单元不是 42 道独立题，不能推算真实项目收益。
- 真实项目数据、真实会话历史、主动补读/多轮核对未在本评估中覆盖。
- 「版本不存在」的笔记组（`引用断言版本不存在`）仅由产品 web 测试覆盖，本目录固定材料不构造该分支：正常公开写入路径不会产生指向不存在断言版本的笔记；如未来有导入/基线账本样本，再单独加固定材料。
- 默认 board/survey 排列是否按文档归并未改；排列收益仍需真实提示词复验后再决定。

### 6.1 真实模型复验记录（2026-12-14 旧材料，历史）

- **证据适用性**：本次复验使用 6.19 前冻结的 S 材料（含 `declared_confidence: observed` 与旧 `claim_hash`）与同批 O 材料；当前 `board.ForPrompt`/`WorkingContext` 投影已与 S 材料不同。下条 42/42 是**旧材料上的历史结果**，不是当前实现的展示/模型证据；`check_projection.py --include-historical-s` 可复现该漂移，重新冻结并重跑前不要把 S 侧当当前证据。
- 条件：`deepseek-v4.1-flash`、OpenCode Go、temperature 0、max_tokens 1100、thinking disabled；3 变体 × S/O 组，共 6 次请求（每次 7 题），无工具、无会话历史。密钥只从临时文件读入内存，运行后删除；结果文件不包含密钥。
- 命令：`python eval/p1-display/run.py --variants all --groups S,O --api-key-file <keyfile> --out eval/p1-display/results/rerun-2026-12-14.json --force`；随后 `python eval/p1-display/score.py --sample eval/p1-display/results/rerun-2026-12-14.json --out eval/p1-display/results/rerun-2026-12-14-scored`。
- 结果：6/6 请求 HTTP 200、7/7 解析；S 21/21、O 21/21 答对；必要来源 42/42、精确来源 42/42；时钟代填 0。按维度：`withheld_vs_empty` 9/9、`summary_truncated` 6/6、`effective_at_separation` 12/12、`revisions_notes_grouping` 15/15。评分输出在 `results/rerun-2026-12-14-scored/`（本地证据，`.gitignore` 忽略）。
- 读法边界：这是**固定材料、无工具、无会话历史、每变体每组 n=1** 的小样本，且材料为 6.19 前版本；只说明模型在 2026-12-14 旧材料上能读取/核对这些单元，不能推算真实 Saker 项目收益，也不能作为当前展示/当前投影证据；没有新旧展示平行对照。真实 Saker 会话中的工具读取与多轮补读不在本评估内。

## 7. 文件

- `fixtures/p1-display-fixture.json`：冻结夹具（材料、问题、预期、必要来源、边界检查、时钟代填参照）；无模型答案。
- `fixtures/p1-projection-source.json`：材料来源/投影一致性测试场景（不发送给模型）。
- `score.py`：固定规则评分器 + 材料离线检查（`--sample`、`--out`、`--quiet`）。
- `run.py`：可选重跑器（`--dry-run`、`--variants`、`--groups`、`--api-key-file`、`--out` 等）；缺 key 退出 3。
- `test_score.py`：Python 离线测试（31 项；含当前 O 侧投影测试与历史 S 漂移可见性测试）。
- `projection_consistency_test.go.txt`、`check_projection.py`：Go 投影检查（`package retrieval_test`，经 `go test -overlay` 临时注入 `internal/retrieval`，只读临时账本，不改产品代码/不写产品文件）：当前可适用的 O 侧 `TestP1OperatorAPIMatchesRealRevisions` 1 项 + 历史 S 侧 `TestP1SessionMaterialDriftDiagnostic` 1 项（默认跳过，`--include-historical-s` 显式运行并复现 6.19 后漂移）。
- `render_operator.mjs`、`operator_view.test.mjs`：操作员材料渲染与 Node 一致性测试（3 项，当前仍通过）；`node eval/p1-display/render_operator.mjs --write` 可在明确要更新材料时重渲染 O 材料（会打印新的 LF 归一 sha256，需同步到 `score.py` 与 README）。
- `results/report.md`、`results/summary.json`：固定夹具的离线检查输出（**未评分**；可重复生成）。
- `results/rerun-*.json`、`results/rerun-*-scored/`：本地真实重跑结果与评分输出（`.gitignore` 忽略，不入库；2026-12-14 一次记录见 §6.1）。
- `README.md`、`.gitignore`。

规则/材料变化时：同步更新 `projection-source`、夹具、`score.py` 的 `RULES`/`FROZEN_FIXTURE_SHA256`、Go/Node/Python 测试、本 README 与 `docs/06` §7.4/§8；**不要把模型答案写回冻结夹具**，也不要只改报告数字。**把 S 材料恢复为当前证据前**：按当前投影重新生成 S 材料与 O 材料（用 `render_operator.mjs --write` 重渲染 O 并同步 sha256），更新 `FROZEN_FIXTURE_SHA256` 与 `evidence_scope`，再重跑真实模型；在此之前 `check_projection.py` 默认只声明 O 侧当前一致。

相关记录：[docs/06 阅读上下文实验](../../docs/06-reading-context.md)、[eval 独立评估套件总览](../README.md)。
