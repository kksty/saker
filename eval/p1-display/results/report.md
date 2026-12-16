# P1 新展示评估（eval/p1-display）

- 样本：`eval/p1-display/fixtures/p1-display-fixture.json`（sha256 `384f5c8f875b25d4…`）
- 固定材料：3 个变体 × 2 组（S、O），共 42 个答案单元
- 规则：`saker.eval.p1-display.rules/1`
- 证据状态：未评分（真实模型复验尚未运行或样本为 dry-run 计划）
- 证据范围：S 组材料为 2026-12-14（6.19 前）历史冻结；当前投影已不同，材料检查只验证冻结材料自身，不表示当前 S 投影一致；O 侧操作员视图仍与当前代码一致；42/42 是旧材料历史结果，重新冻结/重跑前不能作为当前展示或当前模型证据（详见 README 与 `check_projection.py`）。

> 冻结夹具不含模型答案；真实模型 P1 复验尚未运行，本报告只包含材料/规则离线检查，不构成模型证据。

## 材料与规则离线检查

- 检查项：186；通过：186；差异：0

全部通过：占位/空摘要/截断边界/生效日字段、会话材料不含旧正文与修订字段、必要来源可在材料中找到。

## 答案单元（固定设计）

| 样本 | 组 | 题 | 维度 | 模型答案 |
| --- | --- | --- | --- | --- |
| 1 | S | S1、S2、S3、S4、S5、S6、S7 | withheld_vs_empty×3；summary_truncated×2；effective_at_separation×2 | 无 |
| 1 | O | O1、O2、O3、O4、O5、O6、O7 | revisions_notes_grouping×5；effective_at_separation×2 | 无 |
| 2 | S | S1、S2、S3、S4、S5、S6、S7 | withheld_vs_empty×3；summary_truncated×2；effective_at_separation×2 | 无 |
| 2 | O | O1、O2、O3、O4、O5、O6、O7 | revisions_notes_grouping×5；effective_at_separation×2 | 无 |
| 3 | S | S1、S2、S3、S4、S5、S6、S7 | withheld_vs_empty×3；summary_truncated×2；effective_at_separation×2 | 无 |
| 3 | O | O1、O2、O3、O4、O5、O6、O7 | revisions_notes_grouping×5；effective_at_separation×2 | 无 |

## 评分

未评分。固定夹具不含模型答案；真实模型重跑需显式提供密钥（`eval/p1-display/run.py`），
无密钥时不得把离线材料检查当作模型证据。结果与真实运行的边界见 `eval/p1-display/README.md`。
