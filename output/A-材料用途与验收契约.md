# A 批：材料用途统一判断与验收版本校验

## 行为

- 登记、目标验收、覆盖说明、独立复核、报告收录五用途统一由 `internal/material` 的 `AssessFact` / `AssessDB` / `AssessLedger` 给出；每条返回 `Registration` / `Acceptance` / `Coverage` / `Review` / `Report` 五个 `Decision`（`allowed`、`state`、`code`、`reason`）以及 `evidence` / `gaps`。
- `source` 与 `artifact`：同一原件可同时支持两类观察的目标验收；`Review` 均为 `allowed=false`、`code=review_not_eligible`。`store.ReviewEligible` 只接收未撤回的 `vuln` / `cred`，两者不会进入独立复核队列；`Report` 为 `scope_material`（不进入发现正文）。`vuln` / `cred` 的 `Review` 为 `review_eligible`、`Report` 为 `finding`。
- 已登记线索带原件：验收 / 覆盖 / 报告为 `clue_only` / `clue_material`；目标完成返回 400，`code=clue_only`，说明含「用途受限（线索）」。原件被更改导致逐字节校验失败：验收 / 覆盖 / 报告为 `evidence_integrity`（`state=evidence_altered`）；目标完成返回 400，`code=evidence_integrity`，说明含「原件校验失败」。已撤回为 `withdrawn`；缺账本行 / 无摘要 / 原件不在 / 声明未确认分别沿用 `evidence_missing` / `evidence_pending`。
- `material.Coverage` 表示「能否作为充分覆盖材料」：有已登记可校验证据但仍带 `refs` 时为 `references_also`（`allowed=false`，原因沿用「另有引用没有可核对的原件（文件缺失、URL 或 artifact，未计入已登记证据）」）；只有引用为 `references_only`。`Report` 决策不变：`evidence+refs` 的 `vuln` / `cred` 仍为 `finding`；`Acceptance` 也不因 `refs` 改变，仅要求必需原件可核对。
- `material.Gaps` 补充无原件 / 只有引用 / 另有引用的缺口；`evidence_integrity` 在 `AssessDB` 下优先于 `clue_only`，避免原件被改仍被显示为普通线索；其余情形保持线索优先。

## API 契约

### `GET /api/goals/{id}/acceptance?from=f1&from=f2`

返回验收草稿（`200`）：

```json
{
  "goal_id": "g_...",
  "goal_revision": 2,
  "document_revision": 3,
  "from": ["f1", "f2"],
  "from_claim_versions": {"f1": 1, "f2": 2},
  "evidence_digests": {"e1": "sha256..."},
  "coverage_receipt": { "...": "model.CoverageReceipt" },
  "materials": [ { "...": "material.Assessment" } ],
  "expected": {
    "goal_id": "g_...",
    "goal_revision": 2,
    "document_revision": 3,
    "from": ["f1", "f2"],
    "from_claim_versions": {"f1": 1, "f2": 2},
    "evidence_digests": {"e1": "sha256..."}
  }
}
```

- `evidence_digests` 是验收读取时对每个被引用原件实际字节计算的 sha256；原件当时不可读则不列出（`materials[].evidence` 给出原因）。
- `from_claim_versions` 对缺失事实记 `0`。
- 目标不存在返回 `404`；目标 id 为空返回 `400 goal_invalid`。
- `coverage_receipt` 使用 `AssessLedger`（不重算字节），`materials` 使用 `AssessDB`（逐字节校验）。因此原件已被改时：回执仍为 `full_evidence` 且 `reason_code=registered`，保留旧文案「原件已登记且带可校验摘要（本次未重算字节）」；`materials[].acceptance` 为 `evidence_integrity`。

### `POST /api/goals/{id}/complete`

请求沿用 `{"from": [...], "note": "..."}`，新增可选 `expected`：

```json
{"from": ["f1"], "note": "...", "expected": { /* 草稿里的 expected 子对象，或 GET 的整份返回值 */ }}
```

- `expected` 原样传回草稿的 `expected` 子对象，或整份 `GET .../acceptance` 响应，均可解码。
- 与读取时对比：目标修订、任务文档修订、`from` 引用列表、各断言版本、各原件摘要。任何变化返回 `409`：

```json
{
  "code": "acceptance_changed",
  "error": "验收依据在读取后发生变化，未盖章；请重新读取验收草稿并按当前材料判断",
  "goal_id": "g_...",
  "changes": [
    {"kind": "claim_version", "id": "f1", "from": "1", "to": "2", "description": "断言版本变化：验收读取时为 v1，当前为 v2"}
  ]
}
```

- `changes[].kind`：`goal_id`、`from`、`goal_revision`、`document_revision`、`claim_version`、`evidence_digest`；`id` 对修订类为空，对其余为事实或证据 id；`from` / `to` 为字符串（修订号为十进制字符串，摘要为 sha256，移除原件时 `to` 为空）；`description` 给出中文说明。原件被改 / 不在时 `evidence_digest` 的说明包含「原件校验失败」或「原件不在」。
- `409` 不盖章、不改历史回执。重新读取草稿后按新 `expected` 再写即可。
- 材料验收失败返回 `400`，JSON 含 `code`、`error`、`fact_id`、`material`、`materials`（`code` 为 material 的 `Acceptance.Code`；`error` 保留旧前缀「目标依据未通过证据校验，请先核验：」）。
- 无 `expected` 的旧客户端完全兼容：仍做材料验收与逐字节校验，只是不做版本对比；旧文案、`/met`、`PinGoalByRun` 回执的 `receipt_stale` / `receipt_changed` 机制不变。

### `GET /api/facts/{id}/uses`

返回该事实的 `material.Assessment`（五用途 `Decision`、`evidence`、`gaps`、`fact_id`、`kind`、`title`、`claim_version`）。`AssessDB` 口径（逐字节校验）。会话范围下的已撤回 / 已改版事实先按既有投影遮蔽，不泄露正文证据。不存在返回 `404`。

### `GET /api/facts/{id}`

响应新增可选 `material` 字段（同上 Assessment）；`withheld` 遮蔽行不带该字段。

## coverage receipt 字段

`model.ReceiptItem` 新增 `reason_code`（`omitempty`），`Full` / `Partial` 项补齐既有 `fact_claim_version`。`Reason` 旧文案保持不变。

| 位置 | reason_code |
| --- | --- |
| `full_evidence` | `registered` |
| `partial_material` | material `Coverage.Code`：`clue_only`、`evidence_pending`、`evidence_missing`、`references_only`、`references_also`、`withdrawn`、`no_evidence`，或缺失事实 `fact_missing` |
| manifest `items`（有结果） | `registered` |
| manifest `items`（缺证据） | `no_evidence` |
| manifest `items`（缺可归属证据） | `evidence_unattributed` |
| manifest `exclusions` | `excluded` |
| `blind_spots` | `untested` |

`Partial` 的纳入与旧行为一致：只列被引用的事实，以及账本里带部分材料（原件 / 待确认 / refs / 线索）的非引用记录；只有引用、无已登记原件、无 refs 的裸记录不会撑满回执。`AssessLedger` 不重算字节；回执中的 `full_evidence` 不表示已逐字节校验，`materials` / `/uses` / 目标完成才做字节校验。

## 测试

- 新增：`internal/material/material_test.go`、`internal/model/material_test.go`、`internal/api/acceptance_test.go`。
- 覆盖 A1（同一原件 source/artifact 验收成功、均不进复核队列、`verify-pending` 排队 0）、A2（线索带原件 vs 原件被改的 code / 文案 / 回执 / Assessment 对照）、A3（先读后写成功、整份返回与 `expected` 子对象两种传法、断言更正 / 目标修订 / 文档修订 / 原件改写与删除冲突、旧回执与修订历史保留、无 `expected` 兼容）、`/uses` 五用途、receipt reason_code 与 manifest / scope 原因码。
