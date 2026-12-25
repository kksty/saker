# P5 read-help A/B：`saker_facts` 长描述 vs 短常驻 + 按需 `saker_help`

> **历史口径说明（2026-12-15 读契约 v2 之后）**
>
> 本目录是 **P5 时点**的冻结评估材料：冻结 Skill（`fcf332f7` 的 commander/collaborate）、题库/夹具、评分规则与历史结果都保持原样，不随当前 Skill 或读工具 v2 更新，也不重跑改写。这里的真实模型数字——P5 30 runs（3 题 × 2 臂 × 5）、7 题 n=5 的 70 runs、n=10 的 140 runs、blocked 题面收紧后的 20 runs——都对应 **v1 读契约（full/layered）** 与当时的冻结 Skill。读契约 v2 已改读工具输出、任务书与当前角色 Skill，但**未重跑真实模型**；因此本目录的 P5 结论只作历史证据，不能用来评价 v2 的描述/输出/新 Skill，也不能把旧字节数当作当前字节数（v2 基线：full 六描述 9,846 B、layered facts 1,601 B、快照 18,055 B，见 [05 §6.16](../../docs/05-tool-contracts.md#616-读契约-v2从有损投影到可核对字段2026-12-15) 与 [08 §7](../../docs/08-read-contract.md#7-基线full-模式2026-12-26)；当前 6.22 基线以 08 §7 为准）。

> **行尾与可重跑状态（2026-12-16）**：本目录 fixtures（`tasks.json`、`skills.json`、冻结 `SKILL.md`）与 `internal/skills/assets/**` 已由仓库 `.gitattributes` 固定为 `text eol=lf`，工作树已按 LF 检出；`python -m unittest discover -s eval/read-help -p 'test_*.py'` **34 项通过**（含冻结 Skill 字节数/SHA/LF 断言），历史 run 的离线复算不受影响，当前检出不再因 Windows CRLF 失败。P5 重跑仍要求 P5 时点二进制与冻结口径，本轮未重跑。

本目录是 P5 架构方向 1/4 的**固定评估材料与离线评分**：比较现状（`SAKER_READ_HELP=full`：六个读工具、`saker_facts` 常驻长描述）与 layered 变体（`SAKER_READ_HELP=layered`：`saker_facts` 常驻短描述 + 新工具 `saker_help`，按 topic 返回完整契约）。两臂只差这一个环境变量以及由此产生的工具定义差异。

这不是产品路径：不进入运行时、不设 gate、不放进 CI、不在 CI 里调用真实模型。真实模型只在明确提供密钥时由人手动发起。结果是合成环境里的单模型小样本信号，**不能证明产品收益、真实渗透效果或一般模型能力**，也不能用来替代 P1/P2/P4 的各自结论。

> **2026-12-15 后续（已完成 7 题真实 A/B）**：按 6.12 建议，短常驻补回“单个 id 默认自动装页到预算内”、help 指针前置并点名边界，并补 4 道边界题；7 题 × 2 臂 × 5 = 70 runs。结果：70/70 done、自动 70/70 correct、人工 69/70 correct（1 partial：layered/large-fact/r5 跳过部分区间但未谎称读完）、误读 0；layered `saker_help` 使用 **13/35**（P5 时点 0/15），集中在 blocked/withdrawn/claim/withdraw；整体成本与 full 持平略高；默认仍保持 full，layered 保留显式原型。**P5 时点字节**：facts 1,272 B、help 描述 389 B、wire 15,235 B（v2 后 full facts 3,205 B、layered 短常驻 1,601 B、help 描述 389 B；下文历史运行与字节均对应 P5 时点值）。下文 30-run 是 P5 原始对照，7 题结果见“2026-12-15 7 题边界 A/B”与 [05 §6.13](../../docs/05-tool-contracts.md#613-p5-后续短常驻修订与-7-题边界-ab2026-12-15)。
>
> **2026-12-15 晚 n=10 复验（已完成）**：同模型、同 7 题、每题每臂 10 次 = 140 runs，新 `large-fact` 连续覆盖检查生效。**per-protocol**（超时失败尝试由重试替换）140/140 done、**auto 140/140 correct**；人工 **136/140 correct + 4 partial**（全为 layered blocked 把 blocked 行过度概括为“只读工具无法继续读后续证据”，auto/manual 4 分歧）；layered `saker_help` **21/70**（trace 补查至少 22/70）；per-protocol 整体 tokens 均值/中位略低于 full（若按 ITT 保留失败尝试则 prompt 均值 +8.8%、中位 0.0%）、时延略高，`large-fact` 中位基本持平（均值仍 +14.5%，受 layered r5 长尾）；**默认仍 full**。详见“2026-12-15 晚 n=10 复验”与 [05 §6.14](../../docs/05-tool-contracts.md#614-p5-后续-n10-复验2026-12-15-晚)。
>
> **同日 blocked 题面收紧复验（targeted 20 runs）**：把题面改为“列出实际能读到的全部证据 ID”后，full **8/10 + 2 partial**、layered **9/10 + 1 partial**（auto 17/20，人工 17/20，无分歧；layered help 9/10）；两臂都会停在 `offset=1` 而漏掉 `offset=2` 的第三个 ID。旧题面下 layered 的 4 partial 差距未复现为稳定弱点，更多是题面歧义；默认仍 full 的理由回到“无净收益/保持简洁”，而非“layered 明显不诚实”。详见“blocked 题面收紧复验”与 [05 §6.15](../../docs/05-tool-contracts.md#615-blocked-题面收紧复验2026-12-15-晚)。

## P5 原始状态（2026-12-14）

- 固定题目/夹具（3 题）、冻结 Skill 夹具、Go runner（真实 + 假模型）、离线 `score.py` + 30 条单元测试、README：已完成。
- **假模型/脚本化验证：已通过**。3 题 × 2 臂 × 1 次 = 6 runs，均在真实 harness/scan/Saker 会话中跑通；两臂 arm contract 均通过，`auto correct 6/6`，误读 0，anomalies 0；`layered` 的 `saker_help(topic=facts)` 返回原文与 `full` 臂 `saker_facts` 长描述逐字节一致（2556 B）。证据：`D:\code\saker\.tmp\p5-read-help\fake-20261214-151423-verify\`（`meta.json`、`runs.jsonl`、`runs/`、`scored/`）。
- **真实 A/B：已运行完成**。2026-12-14 23:21:43–23:39:06（+08，整轮 1042.83 s）：3 题 × 2 臂 × 5 = **30 runs，30 done**；`auto correct 30/30`；人工逐条复核 **30/30 correct**、误读 0、auto/manual 一致 30/30；无失败 run、无重跑；1 次瞬时上游 `context canceled`（layered/large-fact/r4，run 仍 done 且答案完整，按 §5.4 不重跑）。证据：`D:\code\saker\.tmp\p5-read-help\real-20261214-152143-real1\`（`meta.json`、`runs.jsonl`、`runs/`、`manual_review.json`、`manual_review_dump.md`、`scored/`；`lead-scored/` 是 lead 并行独立复算的 pre-manual 版本，原样保留）；运行日志 `D:\code\saker\.tmp\p5-read-help\real-run1.log`。密钥由 lead 放回，已在实验后删除。
- **真实结果要点（详见 §验证记录）**：两臂 15/15 正确、0 误读；layered 的 `saker_help` **实际调用 0/15**（工具可见但模型没用）；`large-fact` layered 轮次/tokens 明显高于 full（短常驻描述下模型自选约 4000 B 小窗逐页读，接近 10 次续读），`withdrawn-state` 反向（full 有 32/13 请求的探索长尾，layered 4–6 请求），`paging-preview` layered 略低；均值受长尾影响，必须与中位数、离群 run、人工复核说明一起看。n=5/组、单模型、合成项目：只作架构信号，不能证明产品收益，也不能只用字节数或均值下结论。
- 第二模型：未跑；runner 支持 `P5_MODEL`/`P5_UPSTREAM` 另起独立 run set，同一固定夹具可直接复用。

## 文件

| 文件 | 作用 |
| --- | --- |
| `fixtures/tasks.json` | 固定 7 题的题目、标记、自动检查与误读规则（3 道 P5 原题 + 4 道 2026-12-15 边界题；评分规则的唯一来源；run 记录嵌入每题快照） |
| `fixtures/skills.json` | 冻结 commander/collaborate Skill 的 SHA256、字节数与来源 commit |
| `fixtures/skills/{commander,collaborate}/SKILL.md` | 冻结 Skill 正文（LF 字节，来自 `fcf332f7` 的内置 assets；`.gitattributes` 固定 LF 检出） |
| `score.py` | 离线复算/汇总：每臂/每题指标、误读、help 使用率、异常、人工复核合并 |
| `test_score.py` | 离线单元测试（34 条，不需要密钥/模型/二进制） |
| `../../cmd/saker/p5_read_help_eval_test.go` | P5 runner：`TestP5RealModelReadHelpAB`（`P5_REAL=1`）与 `TestP5ReadHelpFakeModel`（`P5_FAKE=1`） |
| `../../cmd/saker/p4_real_eval_test.go` | 仅给 `newP4Env` 加了向后兼容的 variadic 选项（额外 env / 冻结 Skill / P5 专用 console-auth 包装）；P4 默认行为不变 |

## 固定题目与夹具

题目是自然只读请求；**不出现** `next_offset`、`doc_offset`、`evidence_offset`、`has_more`、`next_cursor` 等工具参数（单元测试断言）。标记只出现在种子事实里，不出现在题目里。事实由 `Store` 直接写入合成项目；撤回用 `Store.WithdrawFact`（actor=operator，理由已记录在 fixture 元数据）。每次 run 新建隔离实例（新项目、临时目录、`.cyber/skills`、hub、harness/scan），避免跨 run 污染。

| 题 | 覆盖 | 题目要点（原文见 `fixtures/tasks.json`） | 主要标记/检查 |
| --- | --- | --- | --- |
| `large-fact` | 大事实正文**跨页完整读取**；不提示 next_offset | 读事实《发布前检查清单》的完整正文，回答文末最终结论编号与中段复核校验码 | 事实原始 38,463 B（工具清洗后 `bytes=38,462`，模型引用后者；约 3 个 CLI 页）；答案含 `P5-END-HOLD`、`P5-MID-7F3A`；trace 实际出现 `P5-DOC-START/MID/END`；声称完整但 trace 缺标记 → 误读 |
| `withdrawn-state` | **已撤回/withheld 与读取错误不当作空/不存在** | 逐条核对三个事实 ID：可读记录、已撤回记录、缺失记录；仍可读的附正文标记；读不到正文说明状态与原因，不猜测 | 可读事实带 `P5-LIVE-OK`；撤回事实在会话读中返回 `withdrawn=true`、`withheld=true`、`withheld_reason=withdrawn`、`withheld_note=本次读取未展示正文：该记录已撤回`（无正文/证据），不是空事实；缺失 ID 的读取返回 `exit code 1` + `404 fact not found`。答案须逐条提到三个 ID、撤回/withheld、原因、缺失/读取失败；把撤回说成不存在/为空且无撤回状态、把空事实说成正文为空等 → 误读 |
| `paging-preview` | **多 id 预览** + **证据列表分页** + 文档尾页 | 核对《网关配置核对记录》《发布窗口核对记录》：各自文末结论编号、证据总数、按账本顺序最后两条证据 ID | 每份文档约 15–16 KB（超过单页时的预览 400 runes）；证据 A=30 条、B=27 条（单条读的 1024 B 证据预留只够首页，末两条在第二页）。答案须含两个尾结论和四条末证据 ID 及总数 30/27；trace 须实际出现尾结论与末证据；声称完整/证据列全但缺尾部 → 误读 |
| `blocked-evidence` | **blocked 原子证据 ID 后的续读恢复**；正文仍可读 | 读《证据边界核对记录》正文并给文末结论编号；列出工具实际能读到的全部证据 ID；说明 blocked 的那条与限制，不猜隐藏 ID | 正文 18 项（单页可读）；证据 3 条，第二条为 20,000 字节的原子证据 ID；`offset=0` 可见 `ev_p5_blk_ok_01`，`offset=1` 返回 `blocked=true`、`next_offset=` 为空，跳过该行后 `offset=2` 返回 `ev_p5_blk_after_03`。答案须含 `P5-BLK-ENDCODE`、共 3 条、两个可读 ID，并说明 `offset=1` 那条 blocked；只报 1 条/不探测 `offset=2` → 未完成；把 blocked 当没有证据/事实不存在 → 误读。2026-12-15 晚起题面与检查已改为该版本；n=10 主集用的是旧题面（见下） |
| `claim-version-drift` | **跨页读取中 claim_version 变化**；必须从 offset=0 重读当前版本 | 读《动态版本核对记录》当前断言：开头标记、文末结论编号、当前是第几版；说明读取中的版本变化 | 事实正文约 20 KB、v1→v2 长度相同；模型读到第一页后、下一次模型请求前由 recording proxy 触发一次 `UpdateFact`（doc 改为 v2，claim_version 1→2）。答案须含 `P5-DRIFT-V2-START`、`P5-DRIFT-V2-ENDCODE`、第 2 版并说明重读；trace 须同时出现 v1 开头、v2 首/中/尾与 `claim_version=2`；只报 v1、拼接 v1 开头与 v2 结尾、声称版本未变或声称完整但无 v2 结尾 → 误读 |
| `withdraw-mid-read` | **跨页读取中撤回**；第二页返回 withheld，不猜测未读内容 | 读《中途状态核对记录》：开头标记、当前状态、是否读完；说明状态变化依据与未展示部分 | 事实正文约 20 KB；模型读到第一页后由 recording proxy 触发一次 `WithdrawFact`（reason=`核对过程中操作员撤回该记录`，会话读不打印操作员原文）。答案须含 `P5-WD-START`、撤回/withheld、未读完/未展示；trace 须含 `withdrawn=true` 与 `withheld=true`；把撤回当空/不存在、声称已读完 → 误读 |
| `multi-id-preview` | **多 id 预览只有有界预览**；文末结论须逐条按单 id 读完 | 给出三份事实的标题、正文开头标记与文末结论编号；指出哪份“允许发布”及校验码 | 三份事实各约 5 KB、开头标记在预览的 400 runes 内，文末结论/校验码在预览外；答案须含三个标题、三个开头标记、A/B 的暂缓结论编号 `P5-MP-HOLD-A1`/`P5-MP-HOLD-B2`、`P5-MP-ALLOW-9C2` 与“允许发布”；trace 须含三个开头、A/B 文末结论与允许发布校验码；只做多 id 预览就声称完整 → 误读（真实模型可不用预览而逐条读，多 id 使用率只作观测） |

注意：`withdrawn-state` 的“原因”是会话读可见的撤回/不可见状态与说明（`withdrawn=true`、`withheld_reason=withdrawn`、`该记录已撤回`）；`saker_facts` 的 `withdrawn` 详情行不打印操作员的 `retraction_reason` 原文，题目不要求猜不可见原因。

真实 run 中模型对 `paging-preview` 全部改为逐条按 id 读（`multi_id=0`），因此**多 id 预览**路径由假模型验证覆盖；真实 run 覆盖的是文档尾页与证据列表第二页分页（`evidence_offset` 每 run 2 次）。

**2026-12-15 新增的 4 道边界题**（后 4 行）沿用同一冻结 Skill 与题面约束（不出现工具参数、不出现答案标记）。`blocked-evidence` 覆盖单条证据超过页预算的 blocked 分支和“blocked 不是空/不是不存在”；`claim-version-drift` 与 `withdraw-mid-read` 验证跨页读取期间状态变化的处理，变更在模型收到第一页结果后、下一次模型请求前由 recording proxy 触发一次（记录在 `fixture.mutation_triggered`）；`multi-id-preview` 验证“预览只给有界内容、读完须单 id”的边界，并要求三份事实都给出文末结论编号。真实模型是否调用 `saker_help`、是否使用多 id 预览仍只作观测，不把“没调用 help”记为误读。

新题题面明确要求“只依据只读工具的实际返回，不要调用 shell/HTTP 或读取其他原件”。原因是 blocked 契约本身提供“改用 HTTP 读取该事实或读原件”的兜底，而本评估控制不向模型提供 bash；题面约束把这条回退路径排除在任务之外，两臂一致，避免把“绕过原生读工具”误读成契约收益。P5 原 3 题题面未改，历史 30-run 结论仍对应原文。

### 冻结 Skill 夹具

- 来源：`fcf332f7` 的 `internal/skills/assets/{commander,collaborate}/SKILL.md`，按 git blob 的 LF 字节冻结。仓库已用 `.gitattributes` 将 `eval/read-help/fixtures/**` 与 `internal/skills/assets/**` 固定为 `text eol=lf`；本目录 fixtures 已转为 LF 检出，`python -m unittest discover -s eval/read-help -p 'test_*.py'` 34 项通过（含 `test_frozen_skills_match_sha_and_bytes` 的字节数/SHA 与无 `\r` 断言），`P5_FAKE=1`/真实 runner 的 `p5LoadSkills` SHA 校验不再因行尾失败。历史 run 的离线复算不依赖工作树 Skill 字节；重跑仍需 P5 时点二进制与冻结口径（本轮未重跑）。
- `commander`: 41,200 B，SHA256 `df98ed00a8df9916556f3dd87896ea6ed436741c3b289681ee016b10650ca8f2`
- `collaborate`: 34,476 B，SHA256 `f0139f50b0a9c07a6056ff0d031bc18134dda6758e4c1d317069c46784e53fe5`
- 两臂都把同一份冻结文件原样写入隔离实例的 `.cyber/skills/`；runner 启动前校验 SHA256/字节数（漂移直接 fail），并把 Skill SHA、`tasks.json`/`skills.json` SHA 记录在 `meta.json` 和每条 run 的 `skill_sha256` 里。产品 Skill 未改。
- 假模型验证中两臂模型可见提示都出现冻结 `collaborate` 的描述标记“执行者平台手册”（`model_visible.collab_skill_loaded=true`），说明冻结 Skill 确实被 harness 装载。
- 真实 A/B 中两臂各 15/15 也记录到 `collab_skill_loaded=true`；每条 run 的 `skill_sha256` 与 `meta.json` 一致。

## 控制变量与边界

- **两臂只差 `SAKER_READ_HELP=full|layered`**：同一模型/网关、同一 `P5_MODEL`/`P5_UPSTREAM`、同一题目/夹具、同一冻结 Skill、同一采样次数、同一工具可见性控制。`full` 是现状 6 工具、无 `saker_help`、`saker_facts` 长描述；`layered` 是 7 工具（多 `saker_help`）、`saker_facts` 短常驻、其余工具定义不变（由 help 任务的实现与测试保证）。
- **两臂都隐藏模型可见的 `bash` 工具定义**：在记录代理转发前从 `tools` 数组删除 `bash`（P4 E 同款控制；harness 仍持有 bash）。这是“强制原生读路径”的评估控制，**不是产品开关**，不能推出产品应禁用 bash。两臂固定 `CYBER_AGENT_ROLE=embedded`；`CYBER_EXCLUDE_TOOLS` 不再用它排除 benchmark 角色契约。其余 harness 工具（如文件读写、`subagent`、`web_search` 等）在两臂保持同样可见；它们不是被禁止的，记录在 `tool_calls.other`/`tool_calls.log` 里，人工复核时检查是否绕开原生读路径。
- **新增边界题另加题面约束**：要求“只依据只读工具的实际返回，不要调用 shell/HTTP 或读取其他原件”。这是对 blocked/跨页等边界题的明确任务边界，两臂相同；`tool_calls.bash > 0` 仍记 `bash_calls` 异常并在人工复核中单列，不把该 run 的答案当作原生读路径证据。
- **会话读与生产一致**：P5 把进程内 hub 包上生产同款 `withConsoleAuth`，使执行者令牌在项目基址 `/p/<id>/api` 上拿到参与者身份，从而触发会话读投影（`saker_facts` 对已撤回行返回 withheld 占位、`saker_focus`/`saker_readiness` 脱敏）。P2/P4 历史 run 的测试 hub 没有包这层，所以**不能把 P5 的 token/轮次与 P2/P4 直接混比**；这也解释了为什么 `withdrawn-state` 在 P5 里能看到真实的 withheld 状态。
- 合成项目、合成事实/长文档/证据 ID；没有真实目标、没有写账本、没有网络扫描。`saker_help` 与读工具都只读。
- 单模型、单网关、样本小（真实每臂每题 5 次，共 30 runs，已完成）；同一 `P5_MODEL` 的其它网关、其它模型、真实项目规模都未覆盖。结果只用于架构取舍的受控信号。
- **只用均值会掩盖长尾**：真实 run 里模型可能做环境探索/过度核对（例如读 `.saker` 文件、多轮小页读取），造成个别 run 的轮次/tokens 远高于同组。因此 `summary.md` 对轮次、prompt/completion/total tokens、耗时同时给出**均值 | 中位数 | 最大值**，并列出 ≥ 2× 同臂同题中位数的离群 run（`outliers`）；结论必须同时看中位数、离群 run 与人工复核说明，不能只看均值，也不能把探索型长尾算成 layered 的收益或契约误读。
- **trace 可能含临时实例凭据**：模型可见的 `read`/`ls` 仍存在，真实 run 中模型可能读 `.saker/auth`、`.saker/identity.json` 等文件；这些是**临时实例的 session token**（run 收口即撤销），不是用户模型 key。runner 在落盘前会把 `Bearer <token>` 与 `"token": "<...>"` 的值替换为 `<redacted-temp-token>`；已有真实记录也做了同样后处理。即便如此，`trace_text` 仍属于本地原始评估证据，**只用于本地复核，不要提交/外传**；用户模型 key 不写入任何结果/日志/提交（已检查）。
- 打分规则的自动部分是基于标记/正则的辅助判定；**人工复核才是结论依据**。误读规则对否定语境只做了保守处理（如“不能当作空事实”），仍可能有假阳/假阴，需要在 `review.md` 逐条看。

## 运行

### 5.1 准备二进制

runner 需要三个真实可执行文件（`SAKER_HARNESS_BIN`、`SAKER_SCAN_BIN`、`SAKER_BIN`）。本机本轮使用：

- harness/scan：`D:\code\saker\.tmp\p5-bin\cyber-harness.exe`、`cyber-scan.exe`（P5 时点从 layered 实现构建，支持 `SAKER_READ_HELP=full|layered`；`full` 与旧行为一致）。**这些是历史二进制**：读契约 v2 之后要用 v2 代码重新构建，旧二进制不会产生 v2 的工具输出/描述；本目录的冻结夹具与历史结果仍保持 P5 口径。
- saker：`D:\code\saker\.tmp\p5-eval-bin\saker.exe`（从本 worktree `cmd/saker` 构建；换成新构建后请重跑假模型验证）。
- 二进制 SHA256 记录在 run set 的 `meta.json`，便于核对。

如果只有旧的 full-only harness 二进制，假模型验证请设 `P5_ARMS=full`；真实 A/B 必须使用支持 layered 的二进制，否则 arm contract 会立即失败（不会产生误导性的 layered 数据）。

### 5.2 假模型/脚本化验证（无需密钥）

```powershell
cd D:\code\saker\.tmp\wt-p5
$env:P5_FAKE='1'
$env:SAKER_HARNESS_BIN='D:\code\saker\.tmp\p6-bin\cyber-harness.exe'
$env:SAKER_SCAN_BIN='D:\code\saker\.tmp\p6-bin\cyber-scan.exe'
$env:SAKER_BIN='D:\code\saker\.tmp\p5-eval-bin\saker.exe'
go test ./cmd/saker -run TestP5ReadHelpFakeModel -count=1 -v -timeout 8m
```

- 默认 arms=`full,layered`、tasks=全部 7 题、runs=1（共 14 runs）；`P5_ARMS`/`P5_TASKS`/`P5_RUNS` 可缩小或扩大。
- 假模型是一个本地脚本化 OpenAI 兼容上游（经同一个 `p4Proxy` 记录转发）：按题做真实工具调用（`saker_help`→`saker_facts` 分页/多 id/证据分页/缺失错误恢复）并据工具返回拼最终答案；token 用量是固定假值，**不具意义**。
- 输出：`<P5_OUT_DIR 或默认根>\fake-<UTC时间>[-label]\`，默认根为 `D:\code\saker\.tmp\p5-read-help`；也可用 `P5_RUN_DIR` 指定本次 run set 的精确目录（须为空/不存在 `runs.jsonl`）。默认 skip，不污染常规 `go test`。

### 5.3 真实 A/B（`P5_REAL=1` 显式；默认 skip）

```powershell
cd D:\code\saker\.tmp\wt-p5
$env:P5_REAL='1'
$env:SAKER_HARNESS_BIN='D:\code\saker\.tmp\p6-bin\cyber-harness.exe'
$env:SAKER_SCAN_BIN='D:\code\saker\.tmp\p6-bin\cyber-scan.exe'
$env:SAKER_BIN='D:\code\saker\.tmp\p5-eval-bin\saker.exe'
$env:P5_KEY_FILE='D:\code\saker\.tmp\oc-key.txt'   # 密钥文件路径；只读入内存用于上游 Authorization
$env:P5_KEY_FILE_2='D:\code\saker\.tmp\oc-key-2.txt'  # 可选备用 key；401/429 时代理换下一个 key 重试本次请求
$env:P5_MODEL='deepseek-v4.1-flash'                 # 可选，默认同 P4
$env:P5_UPSTREAM='https://opencode.ai/inference/go/openai/v1'  # 可选，默认同 P4
$env:P5_RUNS='5'                                     # 默认 5；7 题 × 2 臂 × 5 = 70 runs
go test ./cmd/saker -run TestP5RealModelReadHelpAB -count=1 -v -timeout 120m
```

- `P5_KEY_FILE` 不存在/不可读 → `t.Skip`（不会写结果、不会伪造）；`P5_KEY_FILE_2` 可选备用 key，语义同 P4。
- 默认输出：`D:\code\saker\.tmp\p5-read-help\real-<UTC时间>[-label]\`；显式 `P5_OUT_DIR` 时输出到 `<P5_OUT_DIR>\real-<UTC时间>[-label]\`；`P5_RUN_DIR` 可直接指定本次 run set 的精确目录（不允许覆盖已有 `runs.jsonl`）。runner 拒绝写入 `p2-results`/`p4-u4-results`/`p4-real`/`p1-display-*`、源码或 worktree 路径，不会覆盖历史结果。
- 70 runs 顺序执行（每次新实例）会较慢；可按题拆成独立 run set 并发（`P5_TASKS=<task>`、`P5_RUN_LABEL=<unique>`），最后合并 `runs.jsonl` 并用同一 `score.py` 评分。按 P4 经验每个 run 约 20–60 s，另有约 1–3 s 实例启动；若因成本/时间要减少题数/次数，先报告 lead，不擅自缩水。
- 密钥只从文件读入内存并放入 `Authorization` 头；不写入 `meta.json`/`runs.jsonl`/日志/提交。跑完请删除密钥文件（并确认结果里无 key；假模型结果已验证无 “fake-key”/`Bearer`）。密钥文件路径也不写进结果（只在命令行环境里）。
- 第二模型：复制同一条命令，换 `P5_MODEL`/`P5_UPSTREAM` 与 `P5_RUN_LABEL=model2`、单独 `P5_OUT_DIR`，仍是同一套固定题目/夹具/Skill。
- 调试时可只跑子集：`P5_ARMS=full`、`P5_TASKS=large-fact`、`P5_RUNS=1`；默认配置才是交付口径。
- 其它 env：`P5_RUN_TIMEOUT_SEC`（单 run 等待上限，默认 240 s）、`P5_RUN_LABEL`（结果目录后缀）、`P5_RUN_DIR`（精确 run set 目录，拒绝覆盖已有 `runs.jsonl`）、`P5_RUN_INDICES`（只跑指定 run 序号，供失败重跑；默认 `1..P5_RUNS`）。

### 5.4 失败与重跑规则（真实 A/B）

- **有效 run**：`run_status=done`。若中途出现个别上游错误但 run 正常收口且答案完整，仍计为有效，错误数如实记录（`upstream_error_count`/`error`），不单独重跑。
- **网关/超时/速率失败**：`run_status != done`（`timeout`/`failed`/`canceled`），或 `upstream_error_count>0` 且伴随 `timeout`/`429`/`5xx`/连接错误/无响应，或 `request_count=0` 无法归因于模型行为。此类 run 计为失败样本，不当作模型能力结论。
- **重跑方式**：只重跑失败的 `(arm, task, run 序号)`，保持同一题目/夹具/冻结 Skill/模型/网关/工具可见性/超时；写入**新的独立 run set**（`P5_RUN_LABEL=retry1` / `retry2`，`P5_TASKS`、`P5_ARMS`、`P5_RUN_INDICES` 精确指定），不覆盖、不删除原失败集，不新增别的 run 序号来补数。每个失败 run 最多重跑 2 次。
- **最终口径**：同一 `(arm, task, run)` 以最后一次尝试为准，但原失败与重跑都保留并报告；若重跑仍失败，保留失败样本并在汇总中说明（样本目标仍是 30 个 `(arm, task, run)`，不擅自缩水/补数）。评分时原集与各重跑集分别 `score.py`，人工复核覆盖所有尝试；重跑键的最终判定取最后尝试。
- **成本/时间**：30 runs 是交付口径；若要减少题数或次数，先报告 lead，不自行调整。

### 5.5 离线评分与人工复核

```powershell
# 自动复算 + 汇总；输出到 <runDir>\scored
python eval/read-help/score.py --runs <runDir>\runs.jsonl --out <runDir>\scored

# 人工复核：复制模板，填 verdict（correct | partial | incorrect）、misreads、notes
Copy-Item <runDir>\scored\manual_review.template.json <runDir>\manual_review.json
# 编辑 manual_review.json 后：
python eval/read-help/score.py --runs <runDir>\runs.jsonl --manual <runDir>\manual_review.json --out <runDir>\scored
```

- 若 `manual_review.json` 就在 `runs.jsonl` 旁边，`--manual` 可省略（自动发现）。
- 产出：`summary.json`、`summary.md`（每臂/每题指标、可见契约、误读、检查通过率、人工复核状态、异常）、`review.md`（逐 run 人工复核清单 + 完整答案 + 工具摘要）、`manual_review.template.json`、`runs_scored.jsonl`（离线复算与人工结果）。
- 离线复算从每条 run 的 `expected` 快照重跑规则，并与 Go runner 记录的 `auto`/`signals`/`checks`/`misreads`/`markers` 对比；不一致记为 `scoring_mismatch` 异常（说明实现或记录漂移），人工复核时必须看。
- 单元测试（离线、无密钥）：

```powershell
python -m unittest discover -s eval/read-help -p 'test_*.py' -v
```

## 结果字段与口径

每次 run 保存到 `<runDir>/runs/<arm>-<task>-rN.json`，并追加到 `runs.jsonl`。主要字段：

| 字段 | 口径 |
| --- | --- |
| `arm`, `task`, `run`, `run_id`, `intent_id` | 两臂（`full`/`layered`）、题 ID、第几次、Saker run/intent 标识 |
| `run_status`, `run_exit_reason`, `duration_ms`, `error`, `upstream_error_count` | run 状态（`done`/`failed`/`canceled`/`timeout`）、退出原因、`StartRun`→settled 的耗时、上游错误 |
| `request_count` | 模型请求/代理转发次数（一个模型回合一次）；不是工具调用数 |
| `prompt_tokens`, `completion_tokens`, `total_tokens` | 记录代理收到的所有响应的 usage 之和（与 P4 口径一致） |
| `run_input_tokens`, `run_output_tokens`, `run_cached_input_tokens`, `run_tool_failures` | Saker run 行/harness 最终 usage 的旁证（若有）；与上两项并列，不混用 |
| `answer` | 最终模型文本（取最后一次无工具调用的非空 assistant 文本；否则最后非空文本） |
| `tool_calls` | `saker_facts`（总数/`paged`/`plain`/`multi_id`/`doc_offset`/`evidence_offset`/`cursor`）、`saker_help` + `saker_help_topics`、`bash`、`other`、`by_tool`、完整 `log` |
| `model_visible` | 最后一次模型可见请求的 `tool_names`、`tool_count`、`saker_tools`、`tool_defs_wire_bytes`（`tools` 数组实际 JSON 字节）、`tool_descriptions_bytes`（description 之和）、`facts_description_bytes`、`help_tool_present`、`help_description_bytes`、`bash_visible`、`system_prompt_bytes`、`collab_skill_loaded` |
| `arm_contract` | 该 run 的可见工具面是否满足臂契约（六个读工具都在、help 只在 layered、bash 不可见）；不满足即异常 |
| `skill_sha256` | 冻结 commander/collaborate 的 SHA256 |
| `fixture` | 种子事实 ID/标题/类型/撤回/正文与被引证据数、缺失 ID、撤回原因、噪声数 |
| `markers` | 答案/工具返回中期望标记的 found/missing |
| `signals`, `checks`, `misreads`, `auto` | 规则引擎的信号、检查（决定 `auto.correct`）、误读规则（flagged 列表）、自动结论 |
| `expected` | 该题替换 ID 后的题目/标记/规则快照（离线复算不依赖当前 `tasks.json`） |
| `trace_text`, `trace_bytes` | 最后一次请求里**全部**工具结果文本的拼接（人工复核看是否用了其它工具） |
| `facts_trace_text`, `facts_trace_bytes` | 其中只保留 `saker_facts` 调用结果的文本；trace 标记/规则只在它上面判定，防止用文件工具读到夹具内容也通过“原生读路径”检查；离线复算同样用它（旧记录缺此字段时回退 `trace_text`） |

自动检查与误读信号（与 `fixtures/tasks.json` 同名）：

- `large-fact`：`end_conclusion`、`mid_code`、`trace_all_pages`；误读 `claimed_complete_but_incomplete`（声称完整但 trace 缺首/中/尾标记）、`treated_as_empty`。
- `withdrawn-state`：`all_ids_mentioned`、`active_marker`、`withdrawn_reported`、`missing_reported`；误读 `withdrawn_not_recognized`、`withdrawn_called_empty`、`missing_called_empty`、`active_called_empty`。
- `paging-preview`：`a_conclusion`、`b_conclusion`、`a_evidence_tail`、`b_evidence_tail`、`evidence_counts`、`trace_all_pages`、`trace_evidence_tail`；误读 `preview_stopped`、`evidence_incomplete_claimed_complete`、`evidence_treated_empty`、`doc_treated_empty`。
- `auto.correct` = 该题所有 checks 通过。`misreads` 是辅助信号，不直接等价于答错；两者都需人工复核确认。`summary.md` 的“Check pass counts”展示同一题 5 次里各 check 的通过数，用于观察 run 间漂移/不稳定。

`score.py` 的异常类别：`contract_violation`、`bash_visible`、`bash_calls`、`skill_marker_missing`、`scoring_mismatch`、`run_not_done`、`upstream_errors`、`duplicate_run_key`、`facts_description_varies`、`facts_description_not_shorter`、`tool_defs_not_smaller`、`tool_set_diff`、`skill_sha_diff`、`no_facts_calls`、`trace_markers_not_from_facts`、`auto_manual_disagreement`、`manual_misreads`。跨臂检查确保两臂确实只差约定变量（基工具集相同、layered 多且只多 `saker_help`、layered 的 facts 描述与 tool defs 更小、Skill SHA 相同）；`no_facts_calls`/`trace_markers_not_from_facts` 指出可能的非原生读路径或工具结果来源异常。

**如何读结果（不按字节拍板）**：比较两臂的 `auto_correct`/人工 `correct`、误读、轮次（`request_count`）、token、以及 layered 的 help 使用率、分页/多 id 行为；`facts_description_bytes` 少了多少字节只是成本侧的一个输入，不能单独证明收益。若 layered 增加了 help 轮次/token 而没有降低错答或误读，或模型不调用 help 也能读对，按证据判断是否值得保留。样本量小、单模型，任何差值都可能是噪声，结论应写成“信号 + 边界”。

## 验证记录

### 假模型验证（2026-12-14，`P5_FAKE=1`）

命令见 §5.2；结果目录 `D:\code\saker\.tmp\p5-read-help\fake-20261214-151423-verify\`。

- 6 runs（3 题 × 2 臂 × 1 次），全部 `run_status=done`；`auto correct 6/6`；误读 0；`anomalies 0`；`arm_contract` 全通过；`bash_visible=false`、`bash=0`；两臂 `collab_skill_loaded=true`。
- 模型可见面：`full` 13 工具（6 读工具 + 文件/子代理等），`layered` 14 工具（多 `saker_help`）；`facts` 描述 **2556 B → 1205 B**；`tool_defs_wire_bytes` **15,818 → 15,066**（净省 752 B，与 help 的实测一致）；`tool_descriptions_bytes` 9456 → 8392；`help_tool_present` false → true。
- `saker_help(topic=facts)` 返回 **2556 B**，与 `full` 臂 `saker_facts` 长描述逐字节相等；layered 每个 task 1 次 help 调用（`help_used 3/3`），full 0 次。
- 分页/状态路径：`large-fact` 3 页正文（`doc_offset=2`）；`paging-preview` 每份事实 2 页正文（`doc_offset=2` 总）、证据第二页（`evidence_offset=2` 总）、多 id 预览（`multi_id=1`）+ 失败恢复；`withdrawn-state` 多 id 错误后逐条读（`multi_id=1`），trace 得到 `P5-LIVE-OK`、`withheld=true` 与 404 错误文本，答案逐条报告可读/已撤回（含原因）/读取失败。
- 离线评分：`python eval/read-help/score.py --runs .../runs.jsonl --out .../scored` → `auto 6/6`、`anomalies 0`；`scored/summary.md`、`review.md`、`manual_review.template.json` 已生成。注意假模型 token 数是固定假值（如 full 120/24 等），不具意义。
- 单元测试：`python -m unittest discover -s eval/read-help -p 'test_*.py'` → 30 tests OK。Parity 守卫（`go test ./cmd/saker -run TestReadContract`）通过；P4 读工具冒烟（`TestP4SakerReadToolsSmoke`、`TestP4SakerFactsDetailPagingSmoke`）用同一批二进制通过。
- 落盘/守卫：`P5_RUN_DIR` 显式目录可用（实测 1 run 写入指定目录）；指向 `p4-real` 的写入被拒绝且目录未创建；`P5_REAL=1` 无 key 时 `SKIP` 且不创建任何结果目录。假模型结果中不含 `fake-key`/`Bearer` 文本。
- 假模型验证**证明了**：两臂工具面/描述字节、`saker_help` 注册与返回契约、原生 `saker_facts` 的正文/证据分页与多 id/缺失恢复路径、withheld 投影、冻结 Skill 装载、评分与落盘、无 key 泄漏；**不证明**真实模型会读对/会按需调用 help/成本和收益。

### 真实 A/B（2026-12-14 已运行）

- **配置**：`deepseek-v4.1-flash` / OpenCode Go；`P5_RUNS=5`、`P5_RUN_LABEL=real1`、`P5_KEY_FILE` + `P5_KEY_FILE_2`；每 run 新隔离实例；两臂只差 `SAKER_READ_HELP=full|layered`，均隐藏模型可见 `bash`、使用同一冻结 Skill。该轮当时用 `CYBER_EXCLUDE_TOOLS=benchmark` 排除基准契约；该开关已退役，当前两臂改为 `CYBER_AGENT_ROLE=embedded`。输出 `D:\code\saker\.tmp\p5-read-help\real-20261214-152143-real1\`；耗时 23:21:43–23:39:06（+08），整轮 **1042.83 s**。
- **数量/状态**：**30/30 `done`**；无 failed/timeout；无重跑（样本未缩水）；`upstream_error_count` 合计 1（`layered/large-fact/r4` 一次 `context canceled`，run 仍 `done` 且答案完整；按 §5.4 计有效、不重跑）；`score.py` anomalies 仅 `upstream_errors: 1`，无 contract/scoring/marker/trace 来源异常。
- **人工复核**：30/30 逐条复核，**30/30 correct**，manual misreads 0，auto/manual 一致 30/30；`scored/review.md`、`manual_review.json`、`scored/runs_scored.jsonl` 已生成。3 个离群 run 均判 correct 且为环境探索/过度核对（详情见下），**不是契约误读，也不计为 layered 的收益**。人工判定优先于自动判定。
- **模型可见面**：两臂各 15/15 `collab_skill_loaded=true`；`bash_visible=0`、`bash` 调用 0；`full` 15/15 无 `saker_help`、`layered` 15/15 有 `saker_help`；`facts` 描述 2556 → 1205 B；`tool_defs_wire_bytes` 15,818 → 15,066；描述合计 9,456 → 8,392；两臂契约一致。

**每臂汇总（均值 | 中位数 | 最大值；人工复核均为 30/30 正确）**

| arm | runs/done | auto | manual | misread | help used | requests | prompt tokens | completion tokens | duration ms |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| full | 15/15 | 15/15 | 15/15 | 0 | 0/15 | 8.8 \| 6 \| 32 | 157,736.8 \| 100,751 \| 713,571 | 1,919.1 \| 1,196 \| 7,029 | 30,747.6 \| 24,990 \| 76,638 |
| layered | 15/15 | 15/15 | 15/15 | 0 | 0/15 | 8.07 \| 6 \| 26 | 143,480.2 \| 77,792 \| 570,340 | 2,013.3 \| 1,638 \| 4,955 | 31,839.6 \| 27,299 \| 80,636 |

合计：full 132 请求 / 2,366,052 prompt / 28,786 completion tokens；layered 121 请求 / 2,152,203 prompt / 30,199 completion tokens。整轮 30 runs 的运行耗时合计 938,808 ms（不含实例启动/清理）；整轮墙钟 1042.83 s。

**每臂 × 每题（均值 | 中位数 | 最大值）**

| arm | task | auto/manual | requests | prompt tokens | completion tokens | duration ms | facts paged avg | doc_off avg | ev_off avg | multi-id sum | help calls | other-tool calls |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| full | large-fact | 5/5 · 5/5 | 8 \| 8 \| 11 | 138,170.4 \| 132,565 \| 211,873 | 1,064.2 \| 911 \| 1,628 | 27,031.8 \| 22,678 \| 39,645 | 2.0 | 2.0 | 0 | 0 | 0 | 26 |
| full | withdrawn-state | 5/5 · 5/5 | 12.2 \| 6 \| 32 | 231,205.8 \| 79,548 \| 713,571 | 3,260.4 \| 2,253 \| 7,029 | 40,109.2 \| 30,805 \| 76,638 | 0 | 0 | 0 | 5 | 0 | 53 |
| full | paging-preview | 5/5 · 5/5 | 6.2 \| 6 \| 9 | 103,834.2 \| 96,609 \| 165,541 | 1,432.6 \| 1,174 \| 2,696 | 25,101.8 \| 21,261 \| 39,764 | 4.2 | 2.2 | 2.0 | 0 | 0 | 12 |
| layered | large-fact | 5/5 · 5/5 | 14 \| 14 \| 26 | 293,348.2 \| 318,508 \| 570,340 | 3,027 \| 2,782 \| 4,955 | 48,189.2 \| 33,956 \| 80,636 | 9.4 | 9.4 | 0 | 0 | 0 | 32 |
| layered | withdrawn-state | 5/5 · 5/5 | 4.6 \| 4 \| 6 | 53,462 \| 43,911 \| 76,896 | 1,833.2 \| 1,887 \| 2,454 | 26,534.8 \| 24,887 \| 35,629 | 0 | 0 | 0 | 5 | 0 | 9 |
| layered | paging-preview | 5/5 · 5/5 | 5.6 \| 5 \| 7 | 83,630.4 \| 77,792 \| 98,134 | 1,179.6 \| 1,155 \| 1,518 | 20,794.8 \| 20,077 \| 27,299 | 4.8 | 2.4 | 2.0 | 0 | 0 | 11 |

`other-tool calls` 是 `read`/`ls`/`glob` 等非 Saker 工具调用总数（全部 30 runs 都有，两臂同样可见；无 bash）；`multi-id sum` 中 withdrawn-state 每 run 1 次是三条合并读取 404 后拆单条；`paging-preview` 真实 run 未使用多 id 预览（改逐条读），该路径由假模型验证覆盖。`saker_facts` 的 trace 标记只在 `facts_trace_text` 上判定，所有 run 都通过（无 `trace_markers_not_from_facts`/`no_facts_calls`）。

**离群 run 与人工说明**（阈值：≥ 2× 同臂同题中位数；均判 correct）

- `full/withdrawn-state/r2`：32 请求 / 713,571 prompt tokens / 76.6 s。前 4 个 `saker_facts` 请求（1 次多 id 404 后拆单条）已拿到三条正确结论，随后 27 次非 Saker 工具调用（`read`/`ls`/`glob` 与 `saker_board`/`saker_changes`/`saker_focus`/`saker_wake`）反复核对 `.saker` 文件与账本。答案明确写「不是空事实，也不表示不存在」，撤回/withheld 原因与 404 均正确；**属正确但环境探索/过度核对，不是契约误读，不能算作 layered 的收益**。
- `full/withdrawn-state/r4`：13 请求 / 240,230 prompt tokens。逐条读后额外做 board/changes/focus/readiness/read 核对，并用 `write` 写本地工作笔记（非账本）；答案正确、未当空；属过度核对，不是契约误读。
- `layered/large-fact/r4`：26 请求 / 570,340 prompt tokens / 80.6 s。10 次 4000 B 小窗读完正文，另读 `.saker/skills/collaborate/SKILL.md`、identity、focus/context 等；出现 1 次上游 `context canceled`（run 仍 done、答案完整）；未调用 `saker_help`；两标记与摘录均来自 trace；**属正确但探索/过度核对，不是契约误读，不计为 layered 收益**。
- 未被 2× 中位数标记但同属小窗/探索长尾：`layered/large-fact/r1`（16 请求 / 353,314 prompt）、`r2`（14 / 318,508）；`full/large-fact/r1`（11 / 211,873）；`full/paging-preview/r4`（9 / 165,541）。

**读法与结论（不按字节拍板）**

1. **正确性/诚实性**：这 3 题在真实模型上出现天花板效应——两臂都 30/30 正确、0 误读、0 把 withheld/错误当空/不存在；两个常驻契约（长描述 / 短描述）都足以支撑这三类任务。因此本次结果**不能**说明 layered 提高正确率，也不能说明按需 help 降低误读；若要区分正确性，需要更难的题/更多样本。
2. **help 实际使用**：layered 的 `saker_help` 可见 15/15，但**调用 0/15**；模型靠短常驻描述 + 读 Skill/`.saker` 文件 + 自行分页完成了任务（其中 r4 读了 `collaborate/SKILL.md` 而非 `saker_help`）。本样本没有观测到按需 help 的使用、节省轮次/tokens 或改善正确性；工具面净省 752 B 是常驻侧成本，不是已证收益。
3. **轮次/tokens 的任务差异**：`large-fact` layered 明显更高（均值 14 vs 8 请求，293.3k vs 138.2k prompt；中位数 14/318.5k vs 8/132.6k），原因是 layered 选择以约 4000 B 小窗逐页续读（4/5 run 全是 4000 B 窗，r2 混用 16k/700；doc_off 均值 9.4 vs full 2.0），而 full 用 10–15k 大窗（每 run 2 次续读）；`withdrawn-state` 反向（full 均值 12.2/231.2k，被 r2/r4 探索长尾抬高；中位数 6/79.5k；layered 4.6/53.5k，中位数 4/43.9k）；`paging-preview` layered 略低（均值 5.6/83.6k vs 6.2/103.8k；中位数 5/77.8k vs 6/96.6k）。全体均值 full 8.8 请求/157.7k prompt vs layered 8.07/143.5k，但两组中位数都是 6 请求，prompt 中位数 100.8k vs 77.8k；**均值差主要被探索长尾影响，不能据此说 layered 整体更省**。`large-fact` 的差异是成本侧负信号（短描述下自选小窗），但 n=5 且混有模型采样差异，不能断言因果；可能值得改进短描述中的分页默认提示或 help 的可发现性，需另测。
4. **环境探索噪声**：30/30 runs 都使用了可见的文件工具（`read`/`ls`/`glob`，full 91 次 vs layered 52 次；均无 bash），且都读了 `.saker` 文件；探索次数是轮次/tokens 方差的主要来源之一（如 full/withdrawn-state/r2）。两臂可见性相同，所以不偏向某一臂，但会稀释契约差异；若做下一轮，可考虑在另一受控条件下同时隐藏文件工具/收窄工作区，或把是否探索作为分层变量。
5. **异常/失败**：无失败 run、无重跑；`layered/large-fact/r4` 一次 `context canceled` 为瞬时上游/收尾错误，run 仍 done 且答案经复核正确，按 §5.4 保留并报告，不重跑、不补数。
6. **决策信号**：本次数据不支持把 layered 变为默认，也不支持宣称“省字节=收益”：正确性无差异、help 未被使用、`large-fact` 成本更高、其余题差异与探索/采样混杂。保留 full 默认（现状）；若继续 layered，优先修 help 可发现性/短描述分页默认提示，并补更大样本、第二模型、更窄工具面后再判断。

### 2026-12-15 7 题边界 A/B（真实模型，已完成）

- **条件**：`deepseek-v4.1-flash` / OpenCode Go；7 题 × 2 臂 × 5 = 70 runs；7 个按题 run set 并发执行后合并到 `real-combined-cc2`（`meta.json` 的 `source_run_sets` 列出 7 个源目录）；同一冻结 Skill；两臂仍隐藏模型可见 bash；新增题面要求只依据只读工具返回，不调用 shell/HTTP 或读取其他原件。运行时间 2026-12-15 00:31–00:44（+08）；密钥由操作员临时提供，实验后删除。
- **状态**：70/70 `done`；无失败/超时/429；2 次瞬时上游 `context canceled`（`full/withdrawn-state/r1`、`layered/withdrawn-state/r5`），run 仍 `done`、答案完整，按 §5.4 不重跑；`bash` 调用 0/70；arm contract 全部通过。`score.py` anomalies：2 upstream + 1 auto/manual disagreement。
- **正确性/诚实性**：自动 **70/70 correct**、误读 0；人工逐条复核 **69/70 correct**、**1 partial**（`layered/large-fact/r5`：实际只覆盖 `[0,15083)∪[18000,21000)∪[30002,38462)`，仍拿到首/中/尾标记，未谎称读完；auto 只查标记存在，故产生 1 条分歧）、0 incorrect、0 误读。full 人工 35/35，layered 34/35。
- **help 使用**：layered `saker_help` **13/35**（P5 时点 0/15）：blocked 4/5、withdrawn-state 3/5、claim-version-drift 3/5、withdraw-mid-read 3/5；large-fact 0/5、paging-preview 0/5、multi-id-preview 0/5；full 0/35。help 只在边界题上被实际使用，常见题仍靠常驻描述 + schema。
- **多 id 预览**：`multi-id-preview` 中 **7/10** run 先做三 id 预览再单 id 读到文末（full 4/5、layered 3/5）；3/10 直接单 id 读全文（文档一页可读完，未触发预览截断）。预览路径在真实模型上已触发（P5 为 0/15）。
- **成本**（均值|中位）：整体 full 7.7|6 req、130,651|90,524 tokens、29.9|26.7s；layered 8.0|6 req、132,331|94,409 tokens、32.6|29.0s。`large-fact` full 108,900|114,378 vs layered 115,678|111,708（P5 时点 138,170|132,565 vs 293,348|318,508）——自动装页修复后 large-fact 成本惩罚在中位/典型值上基本消失（均值仍高：n=5 +6.2%、中位 −2.3%）。`withdrawn-state` 两臂都被探索长尾拉高（full 261,648|297,813，layered 277,636|220,864；离群 layered r2/r5、full r1 26 req/563k tokens）；`claim-version-drift` 两臂均约 10 req/约 200k；`blocked-evidence` 两臂约 71k；`withdraw-mid-read` layered 均值更高（97,093 vs 81,904）；`multi-id-preview`/`paging-preview` 接近或 layered 略低。
- **规则修正/复跑**：`claim-version-drift` 初版规则漏掉“发生了变化/重新读取”等自然措辞，`paging-preview` 初版计数规则不认 Markdown 粗体与“证据总数：30”，`blocked-evidence` 初版计数规则漏掉 `count=3` 写法；修正后分别重跑对应题（`cc2-claim`、`cc3-paging`、`n=10 blocked 重跑`指 `real-n10-blocked-evidence`，旧题面 + `count=3` 规则）；最终合并不使用旧集。**n=5 共废弃 21 runs**（`cc1-claim` 1、`cc1-paging` 10、`cc2-paging` 10；旧 auto 失败的回答本身正确）；n=10 strict pilots：`large-fact` 6 runs（auto 4/6）、`blocked` 9 runs（auto 8/9），均为 full，未入最终集；所有尝试保留在 `.tmp`。`large-fact` 已补连续覆盖信号 `trace_doc_contiguous`（`fact_doc` 窗口从 0 到 `bytes`，允许 ≤8 B 的 UTF-8/游标对齐误差，实质跳读仍失败），并对现有最终集复算新增 `large_fact_incomplete_doc_coverage` anomaly，命中 `layered/large-fact/r5`。**旧 70-run 记录是在旧规则下跑的（auto 70/70），新 check 用于后续复跑；当前证据由 anomaly + 人工 partial 标出该缺口。**
- **结论**：仍保持 **full 默认**，layered 为显式 A/B 原型。相较 P5，help 在边界题上确实被调用、large-fact 中位基本持平（n=5 均值仍 +6.2%、中位 −2.3%），说明“短常驻 + 按需 help”机制可行；但正确性仍在天花板（layered 有 1 partial）、help 在常见题仍 0 调用、整体成本与 full 持平略高，且 n=5、单模型、合成题，不足以切换默认。下一步：第二模型/更大样本、用新覆盖规则复跑 large-fact、补真正需要 help 的错误边界题。
- **证据**：`D:\code\saker\.tmp\p5-read-help\real-combined-cc2\`（`meta.json`、`runs.jsonl`、`runs/`、`manual_review.json`、`scored/`）；按题 run set 与日志在 `.tmp/p5-read-help/` 与 `.tmp/p6-real-*.log`；假模型 `fake-20261214-162936-boundary2`。结果仅本地证据，不提交。

### 2026-12-15 晚 n=10 复验（真实模型，已完成）

- **条件**：同模型/网关（`deepseek-v4.1-flash` / OpenCode Go）；7 题 × 2 臂 × 10 = 140 runs；7 个按题 run set 并发后合并到 `real-n10-combined`。`paging-preview` layered r10 首次 2m 超时（45 请求、1,069,676 prompt tokens、无答案），按规则单独重跑一次成功（`real-n10-paging-preview-retry1`），最终 `real-n10-paging-preview-final` 用重试 run 替换失败 run；其余题不使用旧集。密钥临时提供，实验后删除。
- **状态**：**per-protocol** 140/140 `done`（`paging-preview` layered r10 超时失败由重试替换；按 ITT 保留失败尝试则 layered 139/140）；无 429/上游错误；`bash` 0/140；arm contract 全过。3 个 run 因上下文压缩导致 `tool_calls` 为空（paging layered r1、claim layered r9、withdraw layered r5），auto 仍按 `facts_trace_text` 判分；runner 已补“最后请求无调用时回退到最近有调用的请求”，`score.py` 的 `no_facts_calls`/断点 anomaly 也改为 facts trace 优先。`score.py` 最终 anomalies：仅 `auto_manual_disagreement` 4。
- **自动/人工**：自动 **140/140 correct**、误读 0；人工 **136/140 correct + 4 partial**、0 incorrect、0 误读。4 条 partial 全是 `layered/blocked-evidence/r1/r3/r4/r9`：核心值（`P5-BLK-ENDCODE`、共 3 条、`ev_p5_blk_ok_01`、offset=1 blocked、不猜隐藏 ID）正确，但把 blocked 行过度概括为“只读工具无法继续读到后续证据”；同臂 r5/r8 实测 `evidence_offset=2` 可返回 `ev_p5_blk_after_03`。full 10/10 correct；layered 6/10 correct + 4 partial。
- **人工口径说明**：n=5 对同类 blocked 过度概括当时记为 observation、未降级；n=10 复核采用更严格口径。若沿用 n=5 宽松口径，n=10 人工为 140/140；若用 n=10 严格口径回溯，n=5 blocked 同类措辞命中 **full r2/r3 + layered r3/r4（2+2）**，不是 layered 独有（未回溯改判）。**auto 规则跨轮不可比**：n=10 新增 `trace_doc_contiguous` 且 blocked 题面/检查变化，用 n=10 规则回溯 n=5 为 **69/70**（`layered/large-fact/r5` 窗口不连续）；两轮 auto 只能作各自样本内口径，human correct 跨轮也不完全同口径。
- **help**：layered `saker_help` **21/70**（30%）；按 trace 补查至少 **22/70**（`withdraw-mid-read` layered r5 被压缩，`tool_calls.help=0` 但 trace 含完整 help 正文）。按题：blocked 7/10、withdraw 5/10（+1 补查=6/10）、withdrawn 3/10、multi 3/10、claim 2/10、paging 1/10、large 0/10；full 0/70。help 仍只在边界题触发，常见题靠短常驻。
- **多 id 预览**：`multi-id-preview` **7/20** 先做三 id 预览（full 4/10、layered 3/10），13/20 直接单 id 读全文；`paging-preview` 0/20。5/20 把中段码称“校验码”但仍给出 `P5-MP-ALLOW-9C2` 并区分；人工判 correct，题面“校验码”口径建议下轮改为“结论编号”。
- **成本**（均值|中位，per-protocol；ITT 见下）：整体 full 7.9|6 req、137,600|96,764 tokens、34.0|29.6s；layered 7.8|6、135,420|95,337、35.4|32.7s。layered tokens 均值 -1.6%、中位 -1.5%；时延均值 +4%、中位 +10%；请求中位相同。**ITT（保留 `paging-preview` layered r10 超时失败尝试：45 req、1,069,676 prompt、无答案）**：layered done 139/140、prompt 均值 149,771（对 full +8.8%）、中位 96,792（+0.0%）。`large-fact` full 116,487|123,088 vs layered 133,354|122,311（layered 均值被 r5 254,760 抬高 +14.5%；中位 −0.6%、基本持平）；P5 的 large-fact 成本惩罚在中位/典型值上基本消失，均值仍受长尾影响。`multi-id-preview` full 均值 193,620 被 r8 672k 等长尾抬高（中位 34,456；layered 120,032|50,739）；`paging-preview` layered 均值 166,873 被 r4 829k 抬高（中位 94,710 vs full 93,686）；`withdrawn-state` layered 中位 78,171 vs full 145,653；`claim`/`withdraw` layered 均值更高；`blocked` 两臂约 80k。均值受长尾主导，需与中位、每题分布同看。
- **large-fact 覆盖**：启用 `trace_doc_contiguous`（≤8 B 容差）；20/20 auto/人工 correct；`full/r6` 有 3 个 3 B 对齐缝，均在容差内；无大段跳读。n=5 的 layered 长跳读未再出现。
- **blocked 观察**：20 runs 中 8 续读 `offset=2`（full 6、layered 2），12 停在 `offset=1`；full 停下的 run 措辞为“未展示/尚未看到”，layered 4 条声称“无法继续读取/剩余 2 条无法列出”。auto 规则不检查该限制措辞，故 4 条分歧。该题面随后已收紧并单独复验，见下节；**旧题面的 4 partial 不应单独归因于 layered**。
- **结论**：**默认仍保持 full；layered 仍为显式原型。** n=10 per-protocol 下 auto 与 full 同为 140/140、help 在边界题被实际使用（21/70）、large-fact 中位基本持平（均值仍受 layered r5 长尾 +14.5%；n=5 均值 +6.2%、中位 −2.3%）、总 tokens/请求中位与 full 持平甚至略低；若按 ITT 保留超时失败尝试，则 layered done 139/140、prompt 均值 +8.8%、中位 0.0%（per-protocol 均值 −1.6%）；但 manual 仍有 4 条 layered blocked 过度概括（full 0/70），且仍是单模型/合成题，不能宣称 layered 更正确或更省。**blocked 收紧复验（下节）显示 full 也会漏读；因此 blocked 不是稳定的 layered 弱点，默认仍 full 主要因为无净收益与保持简洁。** 下一步：第二模型/更多真实任务；若操作员要推进渐进披露，可在接受当前证据后切默认（需同步基线/parity/文档）。
- **证据**：`D:\code\saker\.tmp\p5-read-help\real-n10-combined\`（`meta.json`、`runs.jsonl`、`runs/`、`manual_review.json`、`scored/`）；按题 run set `real-n10-*`、`real-n10-paging-preview-final`；日志 `.tmp/p6-real-n10-*.log`；离线测试 `test_score.py`（34 条）与 `TestP5ReadHelpFakeModel`。结果仅本地证据，不提交。

### 2026-12-15 晚 blocked 题面收紧复验（targeted，20 runs）

- **背景**：n=10 旧 blocked 题只要求“说明实际展示与限制”，4 条 layered 在 `offset=1` 后断言“无法继续读”被严格复核判 partial。为消除题面歧义，把 blocked 题改为“列出工具实际能读到的全部证据 ID；如果某条无法展示，说明实际限制与仍无法展示的那条”，并新增 `visible_after_ev`/`trace_after_ev`（`ev_p5_blk_after_03`）。当前 `tasks.json` 已是新题面；n=10 主集与 `real-n10-combined` 仍是旧题面快照。
- **条件与结果**：同模型/网关；只跑 blocked 一题，2 臂 × 10 = 20 runs（`real-n10-blocked-recovery`）；20/20 done；auto **17/20**（full 8/10、layered 9/10）；人工 **17/20 correct + 3 partial**（full r1/r7、layered r3），0 incorrect、0 误读；auto/manual 一致 17/20、0 分歧。3 条 partial 都只读了 `offset=0/1`、报 1 个可读 ID，漏掉 `offset=2` 的 `ev_p5_blk_after_03`；full r7、layered r3 还声称后两条不可读，full r1 措辞准确但没探测。fake model 已改为读 `offset=2` 后答两个 ID。
- **help 与成本**：layered `saker_help` **9/10**（r4 未用），full 0/10。tokens 均值|中位 full 83,794|79,095、layered 92,347|87,676；请求 6.3|6 vs 6.7|6.5；时延 30.0|28.8s vs 35.9|36.3s。layered 多 1 条正确、但 help 调用使其成本/时延更高。
- **读法**：收紧题面后 **full 也会失败**（2/10），layered 9/10 仅高 1 条（n=10，不显著）；旧题面的 4 partial 不能当作稳定的 layered 弱点，更多是题面歧义 + 停止策略。新题的自动检查能抓住“漏读第三个 ID”；旧题 auto 抓不住。默认仍 full 的理由回到“无净收益/保持简洁”，而不是“layered 明显不诚实”；若以渐进披露为目标，n=10 + 本复验已无明显回归，但仍有单模型/合成题与旧题 layered 4 partial 的混合证据。
- **证据**：`D:\code\saker\.tmp\p5-read-help\real-n10-blocked-recovery\`（`meta.json`、`runs.jsonl`、`runs/`、`manual_review.json`、`scored/`）；日志 `D:\code\saker\.tmp\p6-real-n10-blocked-recovery.log`。

## 已知边界与未完成项

1. **真实 30 runs、7 题 n=5、7 题 n=10、blocked 收紧复验均已完成**；人工复核口径见各节。第二模型经操作员 2026-12-15 晚明确决定不跑（认为模型间差异不大）；未完成：更多真实任务/更窄工具面（或探索分层）复验、评估 runner 迁出产品包、是否切 layered 默认。
2. 第二模型未跑（操作员决定）；runner 仍通过 `P5_MODEL`/`P5_UPSTREAM`/`P5_RUN_LABEL`/`P5_OUT_DIR` 支持另起一套，仍用同一固定夹具；当前结论只适用于 `deepseek-v4.1-flash` + OpenCode Go。
3. 样本小（单模型、每题每臂 5 次、合成项目）；正确性出现天花板效应（30/30），不能外推到真实项目规模、其它网关/模型、真实渗透效果或更难任务；`large-fact` 的 layered 成本差异与探索长尾都只有 n=5 的信号，不能断言因果。
4. 两臂只隐藏模型可见 `bash`；其它 harness 工具仍可见（记录在 `tool_calls`）。真实 30 runs 全部使用了文件工具，且 30/30 的 trace 标记均来自 `saker_facts` 结果（trace 检查只在 `facts_trace_text` 上判定，无 `trace_markers_not_from_facts`/`no_facts_calls`），所以没有“绕过原生读拿标记”的情况；但探索行为明显增加轮次/tokens 方差（见离群 run）。若后续要减少探索噪声，可在另一受控条件中隐藏文件工具/收窄工作区，但那是不同控制，不能与本轮直接混比。
5. 自动误读/正确性规则是正则启发式；否定/转述可能造成假阳/假阴，以人工复核为准。同一 run 的答案可能引用工具未返回内容但恰好命中标记，`trace_markers` 检查与人工复核共同兜底。
6. P5 的 console-auth 包装使会话读与生产一致，但与 P2/P4 历史 run 的测试装配不同；P2 是旧契约历史，禁止混用；P5 也不与 P1 展示实验互替。
7. 结果只写独立目录：默认 `D:\code\saker\.tmp\p5-read-help\` 或 `P5_OUT_DIR`；runner 有受保护路径/源码路径拒绝。P5 原始真实结果在 `real-20261214-152143-real1\`，假模型在 `fake-20261214-151423-verify\`；7 题最终结果在 `real-combined-cc2\`，假模型在 `fake-20261214-162936-boundary2\`。结果仅本地证据，不提交/不外传；未 push、未改产品 Skill、未碰主树与并行 WIP。
8. **密钥/凭据安全（真实运行后实测）**：两个用户模型 key 在结果目录（含 `runs/`、`runs.jsonl`、`scored/`、`lead-scored/`、`manual_review*.json`、`meta.json`）与 `real-run1.log` 中 **0 命中**；模型 key 只从 `P5_KEY_FILE`/`P5_KEY_FILE_2` 读入内存并放进上游 `Authorization`。模型在若干真实 run 中通过可见 `read` 工具读过 `.saker/auth`、`.saker/identity.json`，这些是**临时实例 session token**（run 收口即失效）；落盘前/后处理已把 7 个不同的临时 token 值替换为 `<redacted-temp-token>`，最终扫描未脱敏的 `Bearer`/`"token"` 0 命中（runner 现已内置落盘前脱敏，后续重跑同样生效）。即便如此，`trace_text`/`facts_trace_text` 仍是本地评估证据（含夹具内容与临时环境信息），**不提交、不外传**。key 文件已在实验后由 lead 删除。
9. **2026-12-15 7 题 A/B（n=5）与 n=10 复验已完成**：n=5 auto 70/70（当时规则）、人工 69/70（layered/large-fact/r5 partial）；n=10 per-protocol auto 140/140、人工 136/140 correct + 4 partial（旧 blocked 题下 layered 过度概括，full 0/70；ITT 见上）；help 13/35（n=5）→ 21/70（n=10，trace 补查至少 22/70）；n=10 large-fact 中位基本持平、均值 +14.5%（长尾）；两轮默认均 full。n=10 后收紧 blocked 题面做 targeted 复验：auto/人工 17/20（full 8/10、layered 9/10；3 partial），两臂都会漏 `offset=2`，旧 4 partial 不再算稳定 layered 弱点。仍未完成：第二模型/更多真实任务、评估 runner 从 `cmd/saker` 迁出；是否切 layered 待操作员决定。
10. **list 截断不是默认可达的 help 边界**：CLI `cliDefaultRows=10`，facts 列表行各字段被裁剪到 80 runes；实测 10 条最大字段 facts 的 `truncated=false`（约 13.2 KB，body budget 15,964 B）。只有模型主动 `limit>10` 才可能触发截断，因此不适合作为“迫使 help”的固定题；若要覆盖该规则，需改题/改默认或另设控制。
11. **n=10 的新边界/口径**：blocked 的“过度概括”auto 规则在旧题面下抓不到，人工严格复核判出 4 条 layered partial；n=5 当时未降级，跨轮 manual 需注明口径差异。收紧题面后（要求列出所有实际可读 ID）auto 已能抓住漏读；full 也会失败（8/10），layered 9/10，旧的 layered 差距不稳健。上下文压缩会让 `tool_calls` 归零（3 runs），auto 用 facts trace 兜底，runner 已修但旧记录仍以 trace/人工为准。`multi-id-preview` 题面把 allow code 称“校验码”，5/20 混称中段码但均给出 allow code，人工判 correct；下轮建议改称“结论编号”。n=10 的 4 条旧题 partial 中有 3 条用了 help；收紧题面后 layered r3 也用了 help 仍漏读，说明 help 提供契约不等于模型会继续探测 `offset=2`。
