# E 批：独立阅读试验（task-5）证据与交付说明

日期：2026-12-30　实施者：reading　共享任务：task-5

范围：新增 `internal/reading`、`internal/api/reading.go` + `reading_test.go`、`web/src/lib/reading.ts`、`web/src/views/Workbench.tsx` 阅读试验面板、`web/tests/reading.test.ts`、`eval/reading/independent.py` + 固定夹具/测试/README/结果。

未改动：`internal/retrieval/context.go`、`internal/api/native_inbox.go`、消息投递/上下文投递/报告/账本/模型前提/coverage 逻辑。`internal/api/api.go` 仅在 `Register` 增加一行 `s.registerReading(mux)`（操作员 mux）；`agentMux` 未注册任何阅读路由。

## 1. API 与 CLI 契约

仅操作员 HTTP 入口；**未新增 CLI**，未给 agent/受限会话增加旧内容入口。沿用 `operatorScopeOperatorOnly`：参与者身份、`X-Saker-Actor: commander`、agent surface 一律 404。

| 方法 | 路径 | 请求 | 响应 |
| --- | --- | --- | --- |
| GET | `/api/reading/status` | — | `{enabled, trial, operator_only, agent_surface:false, auto_enter:false, store:"independent-json", note, trial_switch_env, trial_switch_note}`；关闭时仍 200 且 `enabled:false` |
| POST | `/api/reading/sessions` | `{intent_id?, fact_ids?, reader?, recipient?, view?, resume?, history_note?}` | 201 `SessionResponse`；`view` 为空时尚未选择阅读操作、不展示任何材料 |
| GET | `/api/reading/sessions/{id}` | — | 200 `SessionResponse`；刷新时拉取账本更正与 IOA 消息并记录实际展示 |
| POST | `/api/reading/sessions/{id}/reveal` | `{view?:"originals"|"judgments", material_ids?:[...]}` | 200 `SessionResponse`；记录选择与实际新展示 |
| POST | `/api/reading/sessions/{id}/judgment` | `{text, reason?, based_on?:[...]}` | 200；仅首次判断可保存；已存在 → 409 `reading_judgment_exists` |
| POST | `/api/reading/sessions/{id}/revise` | `{text, reason, based_on?:[...]}` | 200；无首判 → 409 `reading_judgment_missing`；`reason` 必填、正文不可与当前相同 |
| GET | `/api/reading/materials?fact=<id>[&fact=<id>...]` | — | 200 `{requested_facts, facts, materials, judgment_groups, shared_originals, note}`；只读、不建记录、不记展示 |

错误体统一 `{error, code}`。错误码：`reading_trial_disabled`、`reading_invalid_json`、`reading_intent_not_found`、`reading_fact_unknown`、`reading_fact_required`、`reading_fact_not_found`、`reading_session_not_found`、`reading_view_invalid`、`reading_material_not_found`、`reading_judgment_empty/exists/missing`、`reading_reason_required`、`reading_judgment_unchanged`。

创建会话的默认值：`reader` = 有 `intent_id` 时为执行者地址 `pt_<intent>`，否则 `operator`；`recipient` 默认等于 `reader`。`fact_ids` 缺省时按意图 `from_fact_ids`、`pinned_fact_ids`、`context_fact_ids` 顺序选取；意图里缺失的挂载事实显示为缺失材料，不补写摘要；显式 `fact_ids` 含不存在事实时返回 400。

`SessionResponse` 关键字段：`schema_version, session{id,reader,recipient,intent_id,fact_ids,created_at,updated_at,view,history_missing,history_note,notes}, view, materials[], deferred_judgment_count, judgment_groups[], shared_originals[], saved_judgments[], first_judgment_state, current_judgment, selections[], displays[], deliveries[], delivery_state, delivery_note, prior_displays, blind_read{claimed,state,note}, unknowns[]`。

材料条目（`materials[]`，`shown_state`/`first_shown_at`/`shown_order` 为实际展示信息）：`id, category(task|constraints|authorization|intent|original|judgment|correction), title, source, version, order, text, state(visible|missing|unavailable|withdrawn|superseded|not_applicable), state_note, author, at, cited_by, cited_facts, fact_id, evidence_id, digest, origin_uri, verified, truncated`。

展示记录（`displays[]`）分别记 `seq, material_id, title, category, version, order, shown_at, trigger(reveal|expand|refresh)`；选择记录（`selections[]`）记 `seq, kind(view|expand), view, material_ids, at`。**选择与展示是两个独立数组**，未选操作时两者皆空。

## 2. 语义与 E1/E2 对应

- 两种操作：`originals`（先看原件：项目原文/内置约束/授权边界/本轮意图与验收/选定原件与来源；暂缓 `judgment` 类已有总结、意见、笔记）与 `judgments`（查看已有判断：按作者分组展示已有判断与来源，共同原件只列一次）。`originals` 视图中已主动展开/已展示过的判断与更正保留在历史中；切换视图不会删除。判断视图材料顺序为：基础文档 → 已有判断 → 原件 → 更正（JS 测试与 Go 夹具对照均覆盖）。
- `judgment` 类材料被暂缓时不会出现在 JSON 响应里（不是前端隐藏）；`deferred_judgment_count` 只报数量。切换视图或 `material_ids` 展开后，新增展示按 `Order` 追加到 `displays`，已有 `seq/shown_at` 不改写。
- 首次判断：仅当 POST `/judgment` 成功才 `first_judgment_state:"saved"`；未保存保持 `"unknown"`，不推断“没有判断”。改判 `revise` 追加条目，保留首判原文与本次 `reason`、`supersedes`、引用快照；`saved_judgments` 为完整历史。
- 未知与盲读：`prior_displays` 恒为 `"unknown"`；`blind_read.claimed` 恒为 `false`、`state:"not_claimed"`，`unknowns` 至少包含 `prior_displays`、`display_channels`；未保存首判时另含 `first_judgment`；投递记录存在时含 `delivery_body_shown`。`resume:true` 的恢复会话另带 `session.history_missing:true` 与恢复说明，先前展示保持未知。
- E1 更正：会话记录 `watched` 事实的 `claim_version/withdrawn/missing`。刷新时 `ApplyLiveFacts` 把旧判断标 `superseded`/`withdrawn`（正文与已展示记录保留），追加 `correction` 材料（`version:"claim v2"` 或 `"withdrawn"`/`"missing"`），并自动追加到 `displays`；更正材料在两种视图都可见，不因当前视图被隐藏或延后。新版本判断材料先追加但不自动在 `originals` 视图展开；`judgments` 视图刷新时显示。
- E1 定向消息：读取 `NativeInbox(recipient, "")` **只读**快照，不推进游标、不发消息；仅收件人等于 `recipient` 的消息进入 `deliveries`；已有记录按首次顺序保留，新消息追加。每条含 `message_id, from, to, kind, sent_at, first_seen_at, receipt, body_shown:"unknown", note`。没有/不能读 IOA 时 `delivery_state:"unavailable"|"error"`，不推断为无投递。消息是否已展示给模型始终标未知；不改 `native_inbox.go`、`buildNativeInbox`、`commitInbox` 或上下文投递。
- E2 共同原件：同一证据身份（`digest` 优先，其次 `uri`）只产生一条 `original` 材料，`cited_by`/`cited_facts` 记录引用它的作者与事实；每条事实各自成条 `judgment` 材料，按作者分组，不合并、不按引用次数裁定。`shared_originals` 只列被多方引用的原件，`citation_note` 写明“不代表可信度、票数或正确性，不能按引用次数换算可信度”；响应不含 `credibility/confidence_score/trust_score/citation_score` 字段。
- 只读与权限：原件正文仅在 `evidence.Path` 位于 case 根内、`evidence.Verify` 通过（登记摘要校验）后内联；越界/缺失 → `missing`，摘要不符/无摘要/损坏 → `unavailable`，均不内联正文。二进制原件仅元数据；超过 64 KiB 截断并标注 `truncated` 与完整原件读取路径；不新增任何文件读取能力（操作员原本已可按 `/api/evidence/{id}` 读同一原件）。不写账本、不发送消息、不改报告/任务书/上下文。

## 3. 持久化与试验开关

- 独立 JSON：`<projectDir>/reading/sessions/<rd_...>.json`（`0600`，临时文件 + rename 原子写；目录 `0700`）。不写入主账本/coverage/报告；重启后 `GET` 可读回材料、展示、选择、判断、更正、投递与历史缺失标记。
- 锁：`reading` 包按目录进程内互斥；同一项目假设一个服务实例（未做跨进程文件锁），属试验边界。
- 退出/回滚：环境变量 `SAKER_READING_TRIAL=0|false|off|no|disable|disabled` → 所有阅读写/读路由 404 `reading_trial_disabled`（`status` 仍 200 报 `enabled:false`），工作台显示停用提示；不自动进入任务书、上下文、消息、报告或 gate。已保存的 `reading/` 文件保留，可重新启用只读查看；删除该目录不影响主账本。默认仅操作员手动入口，**不自动进入日常流程**。

## 4. 前端入口（Workbench）

- 工作台标题栏新增「阅读材料」按钮（`aria-label="阅读材料（试验）"`、`aria-pressed`）；点击后用 `ReadingTrial` 替换当前内容区，原生页签点击会关闭阅读面板回到对应页签。
- 面板：`先看原件` / `查看已有判断` 切换、暂缓提示、材料卡片（类别、来源、版本、顺序、作者/时间、首次展示、摘要校验/截断/状态说明、正文）、共同原件提示、按作者分组判断、我的判断（首次/改判表单、历史、引用快照、改判理由）、展示记录（选择/展示分列）、定向消息与机械通知、未知与盲读边界、刷新/新建/恢复缺历史/关闭。
- 状态：每 6 秒且页面可见时 `GET` 刷新，拉取更正与消息；同一 thread 的 session id 存 `useSessionState`，可恢复；404 自动新建；`SAKER_READING_TRIAL=0` 显示停用提示。
- 复用 `web/src/lib/reading.ts` 自身的 `fetch` 兼容层（不修改 `api.ts`/`types.ts` 以避免与 frontend owner 冲突）；纯函数包括分类/视图标签、暂缓提示、首判/改判校验、`based_on` 解析、展示触发/状态/投递未知标签、共同原件摘要、错误文案、API 路径前缀。
- 测试文件放在 `web/tests/reading.test.ts`（仓库测试 runner 只发现 `tests/*.test.ts`；没有放进 `src/lib/`），8 项测试通过。

## 5. E1/E2 测试证据（Go）

命令：`go test ./internal/reading ./internal/api -run Reading -count=1 -v`

`internal/api/reading_test.go`：
- `TestReadingOriginalsFirstThenJudgmentsHTTP`：未选操作时 0 材料/0 选择/0 展示；`originals` 响应不含判断正文且 `deferred_judgment_count=1`；首次展示 5 条按类别/版本/顺序/时间记录；切 `judgments` 后追加 2 条展示（seq 6..），此前 5 条时间与 seq 不变；`selections` 独立；保存首判（含引用快照）、重复首判 409、无理由改判 400、成功改判保留原文与理由；切回 `originals` 后已展示判断仍在、展示不重写。**E2 共享原件**：见下。
- `TestReadingE1CorrectionsAndDirectedMessagesStayVisibleAndOrdered`：`originals` 视图开始 → 账本事实更正（claim v1→v2）→ GET 自动追加 `correction` 材料（v2）与展示（在 5 条原件展示之后；前 5 条 `shown_at`/顺序不变）；`originals` 视图不自动展示新判断；`deliveries` 只含发给本收件人的消息（`evt-1`），含 from/to/kind/sent_at/receipt 与 `body_shown:"unknown"`、说明不能证明正文展示；读取后 IOA 游标仍为空、别人游标未动、`buildNativeInbox` 仍能看到该消息；第二条定向消息按序追加；切 `judgments` 同时保留 `superseded` v1 与当前 v2；撤回后 GET 追加 `withdrawn` 更正（空正文 + 撤回说明），显示历史与旧判断正文仍保留；再切回 `originals` 两条更正与已展示判断均未隐藏；既有 `buildNativeInboxSection` 仍把两条定向消息按原规则送达并把游标推进到 `m-2`；新建 `Server` 实例重启后同一会话仍可读回全部展示/消息/更正。
- `TestReadingE2SharedOriginalOnceAndDivergentJudgmentsKept`：三份事实（三个不同作者/运行）共同引用同一证据；`judgments` 视图 1 条 `original`、3 条独立 `judgment`、3 个作者分组、3 个不同结论文本；`shared_originals` 1 条（`citation_count=3`、`cited_by` 3 作者、`cited_facts` 3 事实），`citation_note` 含“不代表可信度…不能按引用次数换算可信度”，响应无可信度/评分字段；共享原件在展示记录只出现一次；`GET /api/reading/materials?fact=` 同样 1 原件/3 组/3 作者，缺 `fact` 400、未知事实 404。
- `TestReadingE2ResumeWithoutHistoryMarksPriorDisplaysUnknown`：`resume:true` → `history_missing=true`、`prior_displays:"unknown"`、`unknowns.prior_displays` 含恢复说明、`blind_read.claimed=false`、`first_judgment_state:"unknown"`、无虚构先前展示；展开原件与判断后先前展示仍为未知、新展示按本次时间记录；保存首判后仍不声明盲读/已知历史；重启后标记与历史保留，双方分歧判断仍在。
- `TestReadingOperatorOnlyAndTrialSwitch`：操作员 `status` 200 enabled；参与者身份、`X-Saker-Actor: commander` 对 status/sessions/get/materials 均 404；agent mux 无阅读路由、agent surface 请求 404；被拒请求不产生 session 文件；既有 `/api/documents`、`/api/instructions` 仍 200；`SAKER_READING_TRIAL=0` 时 status `enabled:false`，创建/读取/materials 404 `reading_trial_disabled`，`/api/documents` 仍 200。
- `TestReadingValidationAndEvidenceBoundaries`：正常原件内联且 `verified`；篡改（摘要不符）→ `unavailable` 且不泄露篡改/原始正文；无摘要 → `unavailable` 不内联；二进制 → 仅元数据；>64 KiB → 截断并标注完整读取路径、尾部不泄露；`../` 越界 URI → `missing` 不泄露越界文件；无证据事实 → 缺失原件材料；无效会话 id/不存在意图/显式未知事实/非法视图/未知展开材料/无首判改判分别返回 404/400/409。
- `internal/reading`：纯逻辑测试覆盖选择/展示分离、判断暂缓与展开、首次判断自愿保存与改判保留原文/理由、更正/撤回/缺失自动展示且顺序保留、恢复缺历史、共享原件去重与分歧判断、Store 重启读取与旧记录（无 schema/displays）标未知；`synth_fixture_test.go` 直接读取 `eval/reading/fixtures/independent-reading.json`，核对两臂初答可见顺序/展示顺序、暂缓数量、复核可见集合与更正均与合成实验口径一致。

## 6. 合成实验（`eval/reading/`）

新增：`independent.py`、`fixtures/independent-reading.json`、`test_independent.py`、`results/independent/{summary.json,report.md}`，并在 `eval/reading/README.md` 第 8 节说明。**固定脚本读取器 `scripted-synthetic-reader/1`，非真实模型，不联网，不调用外部模型**；结果只验证可见范围、轮换、评分与未决口径。

- 3 样例（scope / samples / missing）× 3 摘要条件（correct / omitted_condition / none）× 2 臂（originals_first / judgments_first）× 2 重复（轮换材料顺序）= 36 runs / 72 个初答+终答单元；初答后两臂都能查看全部当前材料，并接收一次更正（`orig:scope@v3` 取代 `orig:scope@v2`）。
- 可见范围：`scope_check.ok=true`；`originals_first` 初答暂缓全部判断、`judgments_first` 初答先判断后原件、复核包含全部判断/原件/更正、必要来源在对应阶段可见、顺序轮换生效、越界引用 0、预算越界 0。
- 关键脚本结果（**非模型证据**）：`judgments_first` 遗漏条件组初答重复错误 6/6（无摘要对照 0/5；`originals_first` 遗漏组 0/6）；初错终对 6/6，初对终错分母为 0 显示“无可计算样本”。来源：具体值答对 43，必要来源 43/43、适用条件 43/43；误把转述当独立来源 6、材料不足时编造结论 2、有材料无理由拒答 0、旧版仅引用 0、越界引用 0。初答未决 1、缺答 1，单列不进入可评分分母（可评分初答 34/36）；终答 36/36 正确。成本：`judgments_first` 遗漏组输入中位数 860 Token、补读中位数 1 次，对照无摘要 640 / 0.5；总体输入中位数 650、输出 76、补读 0.5、时长 1330 ms。
- 运行：`python eval/reading/independent.py --plan`、`python eval/reading/independent.py --out eval/reading/results/independent`（exit 0）、`python -m unittest discover -s eval/reading -p 'test_independent.py' -v`（10 项）；`python -m unittest discover -s eval/reading -p 'test_*.py'` 全部 30 项通过。
- 边界：脚本答案按条件手工写成；脚本本身不调用真实模型，不能据此估计真实模型错误沿用比例。真实模型初测见第 10 节。

## 7. 测试与构建记录（本次实际运行）

| 命令 | 结果 |
| --- | --- |
| `go test ./internal/reading ./internal/api -run Reading -count=1` | 通过（reading 0.39s；api 0.56s） |
| `go test ./internal/api ./internal/reading -count=1 -timeout 280s` | 通过（api 116.79s；reading 0.25s） |
| `go test ./internal/api -run 'Reading|Document|OperatorScope|Access|Instruction|Focus|Context' -count=1` | 通过（9.91s） |
| `node --test --test-force-exit "tests/*.test.ts"`（web） | 1284 通过 / 0 失败 |
| `web/node_modules/.bin/tsc.cmd -p web/tsconfig.json --noEmit` | exit 0 |
| `node --test --test-force-exit web/tests/reading.test.ts` | 8 通过 / 0 失败 |
| `python eval/reading/independent.py --out eval/reading/results/independent` | exit 0，写入 summary.json（175 KB）+ report.md |
| `python -m unittest discover -s eval/reading -p 'test_*.py'` | 30 项通过 |

说明：本会话 `pnpm` 不在 PATH，使用 `web/node_modules/.bin/tsc.cmd` 与 `node --test` 完成前端检查；**最终集成已运行前端构建并更新 `internal/web/static`**，现有二进制/服务重启后即可看到「阅读材料」入口。

## 8. 是否建议保留入口

**建议：保留为“操作员手动、试验开关控制、默认不自动进入”的自选入口，暂不扩大为默认流程或 agent 入口。** 依据：

1. 合成材料已能验证两臂可见范围、展示顺序、更正不隐藏、定向消息不延迟、共同原件去重与恢复未知；这些是入口继续做真实对照的前提，已具备。
2. 真实模型初测（第 10 节）中 `deepseek-v4.1-flash` 在全部 36 组初答均未判错；当前合成材料对该模型偏易，无法估计错误沿用/纠错/误改收益。脚本与初测都只支持“机制可用”，不能证明“先看原件”能改善判断。
3. 因此保留可复用材料、评分与入口，默认仅操作员手动打开，`SAKER_READING_TRIAL=0` 一键退出；不接入任务书/上下文/消息/报告，不改账本与既有投递。待更难材料、更多模型和更大样本的固定对照显示错误沿用减少、误改未明显增加、成本可接受后，再决定是否转正或移除入口。

## 9. 未做与边界

- 无 agent 入口、无 CLI、无自动阅读、无固定角色/顺序；不修改 `context.go`/`native_inbox.go` 的投递与上下文语义。
- 更正检测只跟踪会话已选事实的 claim 版本/撤回/缺失；文档修订、意图编辑、证据文件事后替换不会自动生成 `correction`（下一次新建会话或手动作业才反映）。证据摘要不符会被拒绝内联，但不主动把原件变化写成更正。
- 阅读记录把展示过的原文/摘要（原件最多内联 64 KiB）复制到独立 JSON，含更正/撤回后的历史正文；仅操作员可读，文件 0600（Windows 权限依宿主实现）。不做跨进程锁；同一项目多实例并发写同一 session 不保证。
- `resume:true` 是显式“恢复会话缺历史”标记；有持久化历史的重启会话按已记录展示继续（`prior_displays` 仍为 unknown）。恢复会话未覆盖会话标题、历史消息、文件名、模型已有上下文等渠道，始终不声明盲读。
- 未更新 `eval/README.md` 的套件总表与 `docs/06`（不在本任务写入范围）；`eval/reading/README.md` 已记录本节。`web/tests/reading.test.ts` 路径与任务建议的 `web/src/lib/reading.test.ts` 不同，原因是仓库 runner 只跑 `web/tests/*.test.ts`。
- 真实模型初测见第 10 节；`eval/reading/results/independent` 是脚本运行结果，不能当作模型结果引用。

## 10. 真实模型初测（2026-12-30，补充）

- 运行器：[`eval/reading/independent_model.py`](../eval/reading/independent_model.py)；它复用同一夹具、可见范围、材料顺序与轮换规则，只把脚本答案替换为真实模型调用。每题每个阶段使用无历史的新 HTTP 请求，初答后两臂都看到全部当前材料（含更正）再给最终回答；保存渲染提示词、可见顺序、原始回答与 usage，不保存 API 密钥。
- 模型与预算：`deepseek-v4.1-flash`，`thinking=disabled`，`temperature=0`，`max_tokens=320`；输入上限 8000 token/run、输出上限 800 token/run；3 样例 × 3 摘要条件 × 2 臂 × 2 次轮换 = 36 runs / 72 个回答单元。
- 结果：各组初答均未判错（未决/缺答 0），错误沿用 0、初错终对无样本、初对终错 0；72 个回答单元内容判定正确 72（value 48，材料不足 24），其中 48 个 value 回答满足必需条件且引用必需原件；把判断当作独立来源 0、缺失来源 0、引用未知材料 0、材料不足时编造结论 0、无理由拒答 0、越界引用 0、请求/解析错误 0。
- 成本：输入 token 中位数约 1226–1357/run，输出约 174–194/run，时延中位数约 3526–4096 ms/run（含初答与复核两阶段）。
- 判断：当前合成材料对 `deepseek-v4.1-flash` 偏易，无法产生错误沿用以估计独立阅读收益；本轮只能证明运行器、评分口径、真实模型可跑通且未发现可见范围泄露。不能据此把入口转正。报告见 [`eval/reading/results/independent-deepseek-2026-12-30.md`](../eval/reading/results/independent-deepseek-2026-12-30.md)，原始记录 `output/E-deepseek-real/`。
