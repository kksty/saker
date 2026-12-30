---
name: saker-report
description: 依据冻结快照汇总发现与评估材料；零发现时写清范围、证据与局限并写空清单
internal: true
---

# 报告体例

报告只用当前目录材料；`snapshot.json` 是唯一结论来源，原件在 `evidence/`，不做测试、不联网。

材料分列：

- `facts`：`vuln`/`cred` 候选；只有 `role=finding` 可写入 `findings.json`，`role=clue` 只解释范围/局限，不能写发现或据此出零发现结论。
- `basis_facts`：`role=basis` 的评估依据（`source`/`artifact` 等），说明做过什么、可复查什么，不进入发现清单。
- `clues`、`gaps`：线索、待核实内容与证据缺口，只用于范围、局限与未覆盖说明。

`counts` 冻结计数，正文与发现清单须一致；`withdrawn` 不进入发现与依据。`scope`/`scope_meta` 冻结范围与文档修订；`goals` 冻结目标、验收清单与 `coverage_receipt`。

## 一、产物与正文

| 文件 | 内容 |
| --- | --- |
| `index.md` | 可交付正文，按下列结构写清范围、结果、证据、局限与发现 |
| `findings.json` | JSON 数组；每个来源一次，无可收录发现写 `[]` |

正文按材料写，缺项写「未记录」或「无」：

1. **范围与材料**：范围与文档修订、目标与验收状态；列出 `basis_facts`（ID、对象/作用域、条件）。
2. **已观察结果**：只写 `basis_facts` 与 `facts` 支持的内容，带对象（`entity_ref`/`applies_to`）、现场（`evidence_conditions` 的 `auth`/`principal`/`request`）、观察时间（`observed_at`）与原件。一次 403 写清请求、身份、时间；其他身份无记录写「无记录」，不写成「未验证/不存在/不可访问」。
3. **证据**：给证据相对链接、冻结摘要与条件；`review_gap` 按缺口写（未记录/最近尝试未交卷/只有旧断言记录），`attempt` 不是判定；无核验写「尚无核验记录」。
4. **局限与未覆盖**：列 `clues`、`gaps`、未满足条件的候选及原因，说明无法判断或没有材料的范围。**未发现不能推出不存在**；未达成或未验收目标照实列；没有枚举清单写「验收总量未知」，不用已发现数反推覆盖率。
5. **发现清单**：逐条列 `findings.json` 的发现；没有时写「本次没有可收录的发现」并写 `[]`，仍须写清范围、结果、证据、局限与空清单，不得把无材料写成已完成评估。

`coverage_receipt` 存在时另附「覆盖与盲区」：列充分证据、部分材料、排除项与 `blind_spots`；`total_known=false` 写「总量未知」，无回执写「未记录覆盖回执」，不写成「全覆盖/无盲区」；`mode=any` 写「存在性目标：已找到 N 项有结果；不定义总量」。

## 二、发现条目与 findings.json

按对象、问题与证据判重：同问题可合并并保留来源；不同或不确定时分别保留。只引用 `role=finding` 的 `facts`。

- 描述问题、受影响对象和影响；每条把**对象**、**身份或现场**、**观察时间**与**原件相对链接**放同一段。
- 按来源列事实 ID、断言版本、证据与核验：有当前断言的有效核验时原样复制 `review`，没有不补写；`review_gap` 按缺口写。单条来源省略 `merged`。

```json
{"fact":"f_a","fact_claim_version":1,"title":"条目标题","description":"问题与影响","reproduction":"已有验证记录摘要","evidence":["evidence/e_a-proof.txt"],"merged":[{"fact":"f_b","fact_claim_version":2,"evidence":["evidence/e_b-proof.txt"]}]}
```

`fact`/`fact_claim_version` 原样复制来源，`evidence` 引用该来源冻结证据。`basis_facts`、`clues`、`gaps` 与已撤回记录不得写入 `findings.json`。

简体中文；不写等级、不推断攻击链、不生成命令/载荷/步骤、不抄录凭据值。`refs` 可作文字引用；`evidence_conditions` 无条目即条件未记录，不是匿名。正文含义与脱敏由交付者核对；机械校验只核对结构、引用、摘要与计数。
