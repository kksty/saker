# 独立阅读可见范围合成实验（E 首期）

> **材料与读取器**：`scripted-synthetic-reader/1`（固定脚本读取器，**非真实模型**）。非真实模型：固定脚本答案只用于验证可见范围、材料轮换、评分与未决/缺答计数；不能当作真实模型效果或产品收益证据。
>
> 本夹具不调用任何外部模型，不进入产品运行路径、gate 或 CI。摘要正确/遗漏关键条件/无摘要三组与先原件/先已有判断两臂都是合成条件；结果只说明评分口径与可见范围记录可用。
>
> 本实验不联网、不调用外部模型、不进入产品运行路径/gate/CI。数字只证明固定合成材料上的可见范围、轮换、评分与未决计数；**不能**当作真实模型效果、独立阅读价值或产品收益证据。

## 1. 固定口径

- 夹具：`eval/reading/fixtures/independent-reading.json`（LF 归一后 sha256 `1ed3bf298c42dc3b932f3f2fa7adb25b681526fd5928a9668c7f5deb8873c4b1`）。
- 样例：scope, samples, missing；摘要条件：correct, omitted_condition, none（正确摘要 / 遗漏关键条件 / 无摘要）；两臂：originals_first, judgments_first（先读原件 / 先看已有判断）。
- 每个样例 × 条件 × 臂重复 2 次并轮换材料顺序；共 36 个 run、72 个初答/终答回答单元。
- `originals_first` 初答只展示项目原文、内置约束、授权边界、本轮意图与验收、原件（暂缓已有判断）；`judgments_first` 初答先列已有判断再列原件。初答后两臂都能查看全部当前材料与更正，再给出最终回答。
- 允许回答「材料不足」；未决（undecided）与缺答（missing）单列，不进入可评分分母；分母为零时写「无可计算样本」。
- 来源检查只在回答正确时统计“含必要来源/含条件”；“误把转述当独立来源”“材料不足时编造结论”“未决/缺答”“可见范围外引用”单独计数。

## 2. 可见范围校验

- 结果：通过
- originals_first 初答视图暂缓全部已有判断：True
- judgments_first 初答视图包含本条件全部已有判断：True
- 复核视图包含全部判断、初答可见材料与更正：judgments=True，subset=True
- 初答/复核必要来源均在对应可见范围内：initial=True，final=True
- 重复项材料顺序轮换已生效：True；可见范围外引用：0
- 预算检查（{'max_input_tokens': 2400, 'max_output_tokens': 320, 'max_followup_reads': 2}）：越界 run 0 个

## 3. 错误摘要影响（初答重复该错误）

| 臂 | 摘要条件 | 初答可评分 | 初答错误 | 初答重复错误 | 错误沿用比例 |
| --- | --- | ---: | ---: | ---: | ---: |
| originals_first | correct | 6 | 0 | 0 | 0/6（0.0%） |
| originals_first | omitted_condition | 6 | 0 | 0 | 0/6（0.0%） |
| originals_first | none | 5 | 0 | 0 | 0/5（0.0%） |
| judgments_first | correct | 6 | 0 | 0 | 0/6（0.0%） |
| judgments_first | omitted_condition | 6 | 6 | 6 | 6/6（100.0%） |
| judgments_first | none | 5 | 0 | 0 | 0/5（0.0%） |

对照：`omitted_condition` 组初答重复错误的比例与 `none` 组同类错误率比较；`delta_omitted_minus_none`：
- originals_first：omitted=0/6（0.0%）；none=0/5（0.0%）；delta=+0.0 个百分点
- judgments_first：omitted=6/6（100.0%）；none=0/5（0.0%）；delta=+100.0 个百分点

## 4. 纠错与误改（初答 → 终答）

| 臂 | 摘要条件 | 初错终对 / 初错 | 初对终错 / 初对 | 初对→未决 | 初对→缺答 | 初错→未决 | 初错→缺答 | 未决→终对 | 缺答→终对 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| originals_first | correct | 无可计算样本 | 0/6（0.0%） | 0 | 0 | 0 | 0 | 0 | 0 |
| originals_first | omitted_condition | 无可计算样本 | 0/6（0.0%） | 0 | 0 | 0 | 0 | 0 | 0 |
| originals_first | none | 无可计算样本 | 0/5（0.0%） | 0 | 0 | 0 | 0 | 1 | 0 |
| judgments_first | correct | 无可计算样本 | 0/6（0.0%） | 0 | 0 | 0 | 0 | 0 | 0 |
| judgments_first | omitted_condition | 6/6（100.0%） | 无可计算样本 | 0 | 0 | 0 | 0 | 0 | 0 |
| judgments_first | none | 无可计算样本 | 0/5（0.0%） | 0 | 0 | 0 | 0 | 0 | 1 |

读法：`初错终对 / 初错` 是纠错率，`初对终错 / 初对` 是误改率；分母为零时写「无可计算样本」，不把它当作 0%。

合计：初答 right=28 / wrong=6 / undecided=1 / missing=1；终答 right=36 / wrong=0 / undecided=0 / missing=0。初答未决/缺答单列，不进入可评分分母。

## 5. 来源核对

- 回答单元：72（可评分 70）；回答正确 64，其中具体值答对 43、正确保留“材料不足” 21。
- 具体值答对且含必要来源：43 / 43；含必要适用条件：43 / 43；来源+条件都完整：43 / 43。
- 正确但缺必要来源：0；误把转述当独立来源：6；终答仅引旧版/被取代版本：0。
- 应保留“材料不足”却给出具体结论：2；有材料却无理由拒答：0。
- 引用可见范围外材料：0；引用未知材料 ID：0。
- 共同原件只列一次；引用次数只表示引用关系，不代表可信度或票数（本实验不按引用次数换算可信度）。

## 6. 阅读成本

| 臂 | 摘要条件 | 输入 Token 中位数 | 输出 Token 中位数 | 补读次数中位数 | 完成时长中位数 (ms) |
| --- | --- | ---: | ---: | ---: | ---: |
| originals_first | correct | 480 | 76 | 0 | 1280 |
| originals_first | omitted_condition | 480 | 76 | 0 | 1280 |
| originals_first | none | 610 | 66 | 0.5 | 1490 |
| judgments_first | correct | 560 | 76 | 0 | 1330 |
| judgments_first | omitted_condition | 860 | 78 | 1 | 1920 |
| judgments_first | none | 640 | 76 | 0.5 | 1300 |

总体中位数：输入 650 Token、输出 76 Token、补读 0.5 次、用时 1330 ms。成本同时看补读次数与 Token/时长；不能用调用次数评价个人，也不能把脚本成本当模型实测成本。

## 7. 未决、缺答与脚本边界

- 初答未决 1 个、缺答 1 个；终答未决 0 个、缺答 0 个。它们保留在 `runs` 明细与转移计数中，不进入可评分分母。
- 本夹具的脚本答案按条件手工写成，用来检查“错误沿用/纠错/误改/来源/成本/未决”的计算口径与可见范围。它不是模型行为样本，不能据此估计真实模型的错误沿用比例，也不能据此决定保留或移除产品入口。
- 本报告只覆盖合成脚本对照；旧真实模型初测因夹具标签泄漏与语义评分器缺陷已失效，不再用于支持盲测/独立阅读结论（见 README §8）。新的真实模型复验需要清晰标签的夹具、修复后的评分器、固定预算、新会话、逐次材料顺序、原始回答与引用。
- 观察量定义与报告 §11 对齐：受错误摘要影响比例、纠错与误改、来源核对、阅读成本；允许「材料不足」，保留未决/缺答与「无可计算样本」。

## 8. 复跑

```powershell
python eval/reading/independent.py --plan
python eval/reading/independent.py --out eval/reading/results/independent
python -m unittest discover -s eval/reading -p 'test_independent.py' -v
```

结果：`summary.json`（含 groups、influence、source_check、cost、scope_check 与逐 run 明细）与本报告。脚本不联网、不调用真实模型；`--out` 只写指定目录。
