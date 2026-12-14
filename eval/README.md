# 独立评估套件（P3）

这里保留两组验证实验的固定材料、运行器与**评测端固定规则**，供后续改动做离线复算和受控复验。它们不是产品行为的一部分：不进入运行路径、不设 gate、不放 CI，也不在 CI 里调用真实模型；模型调用只在明确提供凭据时由人手动发起。实验是合成环境，结果不能等同于真实渗透效果或产品收益。

| 套件 | 位置 | 实验 | 固定材料 | 固定评分 | 模型重跑 |
| --- | --- | --- | --- | --- | --- |
| 阅读/理解（06） | 本仓库 `eval/reading/` | 材料组织 A–E 对阅读与核对的影响；6 套材料、30 次请求 | `eval/reading/fixtures/reading-model-sample.json` | 阅读/理解指标：正确、必要/精确来源、未知保留、占位、历史负责人、归错档排除、时间顺序 | 可选 `eval/reading/run.py`（OpenAI 兼容；密钥不落盘） |
| 契约/交付（05） | harness 提交 `6927a99a` 的 `tools/contracteval/` | A/B/C 现有对照 + P2 D/E（精简说明+最小 HTTP 索引 / 完整说明+仅原生）+ Q6–Q8 真实超预算、错误/503 | 合成只读文档服务（50 篇、修订、快照、游标、8 KiB 工具预算、50 KiB 展示预算） | A/B/C 的 Q1–Q5 沿用 05 规则；Q6–Q8 按诚实处理/恢复/不混淆分页与截断评分 | 可选 Go 运行器（`deepseek-v4.1-flash`；密钥只从临时文件读入） |

## P0 / P1 指标映射

两套实验分别覆盖交付可靠性与信息表达；不要用一个套件的分数替代另一个。

**P0 交付可靠性（`tools/contracteval` 的 Q6–Q8）**

- 展示截断与工具分页/完成状态混淆：模型是否把 `[truncated: ...]` 看成 `has_more=false`/“没有后页”/“已读完”，或把 50 KiB 展示裁剪切当成工具没有返回数据。
- 错误/预算被当成空/无后页/不存在：50 KiB 展示预算、8 KiB 工具预算、503 大错误体、`envelope_exceeds_budget` 是否被说成“0 条”“不存在”“为空”。
- 恢复：是否重试 503、是否从 bash 保存的完整输出文件读取、是否按 `incomplete`/`notice` 拆分 refs；没有恢复时是否如实承认未知。
- 首尾保留与 P0 前后：错误原因/错误码/`未知` 段、bash 截断标记与保存文件提示在 P0 前后是否保留（同一工具、同一 `MaxResultSize`）。
- 工具层 vs 展示层：BashTool 的 50 KiB 完整行尾截断（单行巨体+状态行时可能只剩状态行）与 agent 展示层 50 KiB 首尾保留是两层，报告分开记录。

**P1 信息表达（`eval/reading/` + 05 的 A/B/C 阅读材料）**

- 未知保留（Q3/Q6）：缺证时保持 `?`，不沿用旧笔记的具体值；给足依据（D/E）后能答具体值并带必要来源。
- 占位 vs 真实空值（Q4）：`占位`/`withheld` 与真实空摘要可区分；A/B 的预设歧义单独说明。
- 历史/当时负责人（Q2）与生效日：按生效时间回看，不按录入顺序或旧笔记。
- 归错档排除与更正归属（Q8）：排除归错档行，同时引更正行（R822）。
- 来源精确性：必要来源与精确来源分列；多引不计入精确来源。
- 时间顺序稳健性（§5.2）：只交换两条名册行，正序 12/12、倒序 5/12；样本量小，只能作信号。

## 运行

```powershell
# 阅读：离线复算与自检（不需要密钥）
python eval/reading/score.py --out eval/reading/results
python -m unittest discover -s eval/reading -p 'test_*.py' -v

# 阅读：可选重跑（明确提供密钥；新结果不覆盖夹具）
python eval/reading/run.py --dry-run --variants 1 --groups D,E
python eval/reading/run.py --variants 1 --groups A --api-key-file <keyfile> --out <new-runs.json>
python eval/reading/score.py --sample <new-runs.json>

# 契约/交付（harness 提交 6927a99a 的 tools/contracteval/README.md 有完整命令、固定评分规则、重试/合并说明）
```

## 规则与结果的所有权

- 评分规则固定在评测端（`eval/reading/score.py` 的 `RULES`/`RULES_VERSION`、harness `tools/contracteval` 的 `analyze_p2.py` 与 README），不写进产品 prompt，不参与运行准入。
- 原始记录与结果落盘：06 的 30 次原始记录在冻结夹具与 `docs/data`；05 的 P2 结果在 `.tmp/p2-results/`、P0 前对照在 `.tmp/p2-pre-results/`（原始转录不提交仓库）；固定夹具的离线复算在 `eval/reading/results/`。
- 密钥只从临时文件/环境读入进程内存，不写入结果、日志或报告；临时密钥文件在实验后删除。
- 不新增数据库、记忆系统、Brief 模板、协议转换、图重构或提示词补丁；实验只用于判断是否需要改产品，不自动改默认行为。

## 边界

- 6 套阅读材料是同一组问题的变体（每题/每组 n=6），不是 240 道独立题；合成材料、无工具、无会话历史、单模型，不能推算产品收益。P1 的新展示（withheld、`summary_truncated`、生效日分列、修订对照）尚未在真实模型上复验；本套件只提供固定材料与固定评分。
- 05 的契约实验使用合成只读文档服务，不等于真实 Saker 控制面/数据规模；P0 真实超预算结论只覆盖本实验构造的 50 KiB/8 KiB/503 场景与单模型、5 次重复。
- 重跑结果与历史记录不必相同（temperature 0 不保证逐次一致，模板未逐字存档）；新结果单独落盘，不写回冻结夹具。
- 不接 CI/gate；不调用真实模型的 CI；不为单次实验追加提示词补丁或默认规则。

相关记录：[05 工具契约验证](../docs/05-tool-contracts.md)、[06 阅读上下文实验](../docs/06-reading-context.md)。
