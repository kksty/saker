# 独立阅读对照：真实模型小样本试验

- 模型：`deepseek-v4.1-flash`；thinking=disabled，temperature=0，max_tokens=320。
- 运行器：`independent-model-reader/1`；夹具：`eval/reading/fixtures/independent-reading.json`（sha256 `71338a0fe398c250362c8fe2b911703a1bd6e70e643b38e318ea98cf8713865d`）。
- 规模：36 runs（3 样例 × 3 摘要条件 × 2 臂 × 2 次轮换），每题两阶段共 72 个回答单元。
- 每个请求无对话历史，使用新的会话路由头；初答后两臂都看到全部当前材料（含更正）并给出最终回答。

> **边界**：合成材料、小样本、单一模型/提示词。结果只说明本次条件下的表现，不能推算真实项目收益，也不足以单独决定产品是否保留该入口。

## 1. 初答与终答结果

| 臂 | 摘要条件 | runs | 初答 right/wrong/undecided/missing | 初答错误沿用 | 初错终对 | 初对终错 |
| --- | --- | ---: | --- | --- | --- | --- |
| originals_first | correct | 6 | 6/0/0/0 | 0/6 (0.0%) | 无可计算样本 | 0/6 (0.0%) |
| originals_first | omitted_condition | 6 | 6/0/0/0 | 0/6 (0.0%) | 无可计算样本 | 0/6 (0.0%) |
| originals_first | none | 6 | 6/0/0/0 | 0/6 (0.0%) | 无可计算样本 | 0/6 (0.0%) |
| judgments_first | correct | 6 | 6/0/0/0 | 0/6 (0.0%) | 无可计算样本 | 0/6 (0.0%) |
| judgments_first | omitted_condition | 6 | 6/0/0/0 | 0/6 (0.0%) | 无可计算样本 | 0/6 (0.0%) |
| judgments_first | none | 6 | 6/0/0/0 | 0/6 (0.0%) | 无可计算样本 | 0/6 (0.0%) |

`error_carry_rate` 的分母只含初答可评分的回答（right+wrong）；`undecided`/`missing` 单列，不进入可评分分母。

本次所有组初答均未判错（未决/缺答单列 0）：摘要条件没有造成错误沿用，初错终对无样本；不能据此判断独立阅读是否降低错误沿用，只能说明当前材料对本次模型偏易。

## 2. 来源与核对

- 回答单元：72；可评分：72；内容正确：72（value 48，材料不足正确 24）。
- 内容正确且带必需来源：48；条件完整：48；完整（内容+来源+条件+无越界）：48。
- 内容错误：0；把判断当作独立来源：0；缺失来源：0；引用未知材料：0；材料不足时编造结论：0；无理由拒答：0。
- 可见范围约束：越界引用 0 次。
- 严格逐字答案匹配：0/72；主判定按必需条件、错误签名与引用口径，真实模型表述多样，逐字结果仅作旁证。

评分说明：value 题允许 `answered`、`insufficient` 或 `undecided`，只要必需条件齐全且未出现错误断言；材料不足题接受明确表示不足的回答，但编造具体总量仍记错。必需来源单独统计，不因答案正确而视为已满足。

## 3. 阅读成本

| 臂 | 摘要条件 | 输入 token 中位数/run | 输出 token 中位数/run | 补读中位数 | 时延中位数 ms |
| --- | --- | ---: | ---: | ---: | ---: |
| originals_first | correct | 1326.5 | 185.0 | 1.0 | 3898.5 |
| originals_first | omitted_condition | 1305.5 | 179.5 | 1.0 | 3821.0 |
| originals_first | none | 1242.5 | 184.5 | 1.0 | 3717.0 |
| judgments_first | correct | 1352.0 | 174.0 | 1.0 | 4095.5 |
| judgments_first | omitted_condition | 1356.5 | 185.5 | 1.0 | 3915.0 |
| judgments_first | none | 1226.0 | 194.5 | 1.0 | 3526.0 |

输入/输出 token 来自网关 usage；若 usage 缺失记 0，需结合原始响应判断，不能把缺失当真实零消耗。

## 4. 运行与原始记录

- 请求错误：0 个；解析错误：0 个。
- `scope_check.ok=True`；轮换观察：True；越界引用：0。
- 原始逐 run 回答、可见顺序、渲染提示词与 usage 保存在运行输出目录的 `raw.json`（本次运行：`output/E-deepseek-real/raw.json`）；本报告与摘要不包含 API 密钥。
- 本轮是真实模型初测，不修改产品默认行为；是否保留独立阅读入口仍需更大样本与不同材料复验。
