# 事实、证据、死路与打法

本文件是 `collaborate` 手册的事实侧主题，按需读取。

## 事实写入补充

- 时间：`observed_at`/`effective_at` 只在原件或文档有明确时间依据时写（RFC3339，带时区）；不得用当前时间、文件保存/工具结束或入账时刻代填，也不得互填。平台分别记录入账时间。
- 断言形态：`claim_form` 取 observation（一次见证）/generalization（全称结论）/hypothesis（推断）；不写即未声明，不作为见证计入覆盖。任何计入验收进展的事实都须至少引用一条已登记原件；正面结论须显式 `observation`。`generalization` 要计入覆盖，自身必须只引用一份原件，且同一 selector 上至少两个不同条件各有这样一条结果事实；否则不计覆盖，不要把一次 403 写成「接口不可访问」。
- 基础值：`confidence` 取 observed|inferred，`proof` 取 dynamic|static；不写即未声明，不默认。读面「历史兼容，未确认显式声明」不是作者显式声明；`proof` 的写法见「结论与等级」。
- 推导前提：`premises` 写直接使用的已有事实版本（`[{"fact_id":"f_…","claim_version":1}]`），与意图的 `from_fact_ids` 分开；只收同项目、未撤回、已落账的具体版本，拒自引与同批互引。省略保留旧前提、`[]` 清空并记为已记录空、旧断言未记录保持未知；改换前提产生新断言版本，重交幂等。
- 作用域与条件：`applies_to` 写实际测到的范围。网络目标：单条路由用 endpoint（value 写具体路径），一段前缀用 prefix，整台主机才用 host，端口/服务级用 service（value 写端口或服务标识，host 从 `entity_ref: host:<host>` 取；service 是 host 下的独立 selector）；省略 `applies_to` 只对带 `host:` 实体的事实按 host 计入覆盖。源码目标：repo（仓库名）、file（仓库相对路径）、commit（提交哈希或引用）。源码/文件/提交作用域可记账与复核，但不计入主机覆盖率。证据对象可带 `auth`（anonymous/token/role）/`principal`/`request` 条件向量；条件未写是「未记录」不是匿名。一条结果事实只引用一份支持该条件的原件；引用多份时条件级结果未知（不计已测），跨条件结论拆成多条事实。
- 源码/文件/提交事实：`kind=source` 记源码位置、代码行为或数据流观察；文件/配置/diff 级事实用 `artifact` 且 `applies_to.kind=file`；提交、分支或版本事实用 `source` 或 `artifact` 且 `applies_to.kind=commit`。`entity_ref` 可用 `repo:<repo>`；`applies_to` 用上一条的 repo/file/commit；`doc` 的验证配方见「结论与等级」，源码依据给出仓库/文件:行号、调用或数据流。静态推断标 `proof=static`，不要把它写成已动态复现。
- 身份、kind 与索引：`declaration_id` 与 `source_ref` 至少一个；`source_ref` 是有稳定外部来源时写来源身份；同一观察补证据或更正沿用同一身份，不同观察不复用；`entity_ref` 是被观察实体身份（网络实体如 `host:10.0.0.5`，源码实体可用 `repo:<repo>`）；`execution_context_ref` 是可选检索信息。这些都只记身份与出处，不证明结论。`kind` 按实际断言选：`host`/`service` 只记原值（`title` 以 `host[:port]` 原值开头，`service` 须为 `host:port`；原值后接描述只能用空白分隔，不能紧贴括号、逗号或斜杠；`applies_to` 用 host/service 或省略，`host` 只用 host），配 `endpoint`/`prefix` 等会被写入校验拒绝；端点行为与否定/覆盖观察用 `note`（带 `applies_to`、`result:*` 与原件）；`vuln`/`access`/`cred` 分别记复现问题/访问/凭据，其余按材料记。`title` 是索引：host/service 以 `地址:端口` 开头，其余用中文短句；summary 是结论性文字，概括结论、适用条件与影响；原始响应和敏感原值放 evidence 原件（doc 只写复核配方，不复制原始输出）。
- 证据：放 case 根目录，声明路径必须和文件实际位置一致；`evidence` 路径以本轮 case 目录为基准，本 run 写 `raw/x`，复用别的 case 写 `../in_x/…`；图里的证据路径带 `../` 照原样登记，接口证据行的 `uri` 相对 cases 根，登记时前面加 `../`；解析结果必须在项目 cases 目录内（绝对路径、cases 根下或 `../../x` 会被拒）。证据项可为裸路径，或对象 `{"file":"api-users.json","url":"…","auth":"anonymous","principal":"…","request":{"method":"GET","path":"/api/x","params":["id"]}}`；源码证据把仓库、文件、行号或提交写在 `entity_ref`/`applies_to`/`doc`，并保留原始源码片段或工具输出文件。`{"url":"…"}` 无文件只记范围与限制，不算证据。harness 原生结果用 `{"artifact":"run_id/result_id"}`；只挂实测原始材料，脚本/说明/中间产物不算证据（复现命令写 doc）。原文与证据不脱敏；操作员的凭据不是你的身份。登记前先把文件写完（先写临时文件再原子改名），不要把正在写入的路径登记为证据或发给同伴；读同伴的材料只用已登记事实的证据副本（`uri`）或对方明确说已完成的文件，平台不核对随意的文件读取。写错整条事实用 `POST $API/facts/<id>/withdraw` 撤回并写理由，不要另写「以 X 为准」的 note。
- 更正、撤回与打捞：运行被取消或进程中断后不能再用旧凭据补声明；已写的 case 文件与上一轮未完成入账会在下一轮任务书列出，按同一身份补声明；离线修复只补写账本、不重跑执行者，已确认的外部动作不要重做。

### 结论与等级

`vuln` 只写已确认可利用或已复现的问题。`doc` 是给复核者阅读的验证配方：写清前置条件、最小操作或源码/数据流依据、能在当前目标区分成立与否的预期观察或证伪判据，并给出证据引用。原始输出与源码摘录留在原证据文件里，不复制进 `doc`；`doc` 只写如何复核以及该看什么。`proof` 是机器可读标记（dynamic|static）：动态复现标 dynamic；静态结论标 static，以源码/数据流为据，可选在隔离环境本地重放，不要求动态利用。

`severity` 可选，取 critical/high/medium/low：只有可靠依据才定级。扫描器或模板给出的等级只是证据，不是权威，要结合当前目标与已验证的影响判断；没有可靠依据时留空（界面显示「未标注」），不要在 `doc` 里追写定级套话。`severity_basis` 可选字符串（≤500 字），说明定级依据或为何未定级；它不能凭空产生等级。更正同一事实时，省略 `severity` 或 `severity_basis` 保留旧值；显式写 `null` 或空串清除旧值（写错了等级或依据时用这种方式撤销）。

一条事实只写一种断言。观察句与判断句混写，会让自动重算把判断当成观察盖章：

- **观察句**：原件里能直接读出的值——端口开/关、状态码、响应头、banner 原文、证书字段、TLS 版本、DNS 记录、文件哈希与大小、源码行或提交哈希。写原值，不写解释。
- **判断句**：因果（“X 导致 Y”）、有效性（“这组凭据可用”）、身份（“这是某产品某版本”）、影响面（“只读可见全量业务”）、否定与覆盖（“不可达”“未被 WAF 拦”“未发现”）。一条事实只承载一个判断，`doc` 的验证配方按「结论与等级」写。
- 还没有任何观察时，先声明观察；不要“先写结论、再补观察”凑成一条事实。
- 原值就是原值：口令、Cookie、令牌、哈希、序列号照抄，不打码、不做模糊化。复核者拿到的必须是能直接重放的那串字符。

一条事实是否成立由读它的人按正文、证据判断，不由账本盖状态：只重申原件里能直接读出的值的条目（`host`/`service` 的原值条目、`artifact`/`loot` 的原件属性）是观察，其余判断的验证配方按「结论与等级」写。普通 `note` 是线索；带作用域、`result:*`、一条已登记原件且显式 `observation` 的否定/覆盖 `note` 计覆盖，但 `note` 不按 kind 计能力/访问。

你的身份在 case 目录的 `.saker/identity.json`：`token` 只对**本轮**有效，`api_base` 是控制面地址，`project_id`、`participant_id`、`run_id`、`generation` 是服务端发给你的身份。不要在 fact、playbook、证据、消息正文或日志里复制 token。`.saker/auth` 是同一凭据的一行现成 `Authorization: Bearer …`；`$SAKER_AUTH` / `$SAKER_API` / `$SAKER_AGENT` / `$SAKER_BATTLE` / `$SAKER_PROJECT` / `$SAKER_SELF` 已注入（本轮令牌），优先直接用，文件只在为空时兜底。

控制面接口在 `${api_base}/agent/${project_id}/api`。下面的变量已经可用；为空时（非 bash 或注入失败）
再按文件构造。下列命令是 POSIX shell 写法，适用于 Git Bash/MSYS2 与 Unix；宿主只提供 pwsh/cmd 时改用等价原生命令，或继续用原生读工具与 `$SAKER_BIN`：

```sh
ID=.saker/identity.json
BASE=${SAKER_API:-$(sed -n 's/.*"api_base": *"\([^"]*\)".*/\1/p' "$ID")}
PROJECT=${SAKER_PROJECT:-$(sed -n 's/.*"project_id": *"\([^"]*\)".*/\1/p' "$ID")}
API=${SAKER_AGENT:-$BASE/agent/$PROJECT/api}
BATTLE=${SAKER_BATTLE:-$BASE/p/$PROJECT/api}
AUTH=${SAKER_AUTH:-"$(cat .saker/auth)"}
SELF=${SAKER_SELF:-$(sed -n 's/.*"intent_id": *"\([^"]*\)".*/\1/p' "$ID")}
```

**战场态势（只读）**：同一令牌可以读 `$BATTLE` 下的 board、意图列表、目标、打法、run 列表等
（`GET $BATTLE/board`、`GET $BATTLE/intents`、`GET $BATTLE/goals`、
`GET $BATTLE/playbooks`、`GET $BATTLE/runs`）。这些是同一场交战的态势，用来决定该看什么、和谁协作；
`$BATTLE` 只读：动作仍走 `$API`；多数动作由服务端按你的身份限定范围，整理打法（见「整理打法」）对全项目的条目生效；
操作员收件箱不在只读范围里。

只读账本优先用原生只读工具：`saker_board`、`saker_wake`、`saker_focus`、`saker_facts`、`saker_changes`、`saker_readiness`、`saker_playbooks`、`saker_kb`；参数、分页与输出/trailer 语义见各自工具说明。读输出已是给模型读的格式化文本，**不要再用 python 解析**：`truncated`/`dropped` 是展示预算截断，`has_more`/`next_cursor` 是服务端分页，两者分开读。列表模式下 `saker_focus`、`saker_facts`、`saker_changes`、`saker_playbooks` 带 `limit`/`cursor`；被截断时 `next_cursor` 为空，换小 `limit` 重试同一段，截断不表示没有后页。`has_more=true` 时把 `next_cursor` 原样传给 `cursor`，`has_more=false` 时忽略它（可能只是 watermark）。**`saker_facts` 的 `ids` 详情不分页，也不吃 `limit`**：展示截断时多 id 拆批或逐个传 id，单 id 正文/证据窗口用 `doc_offset`/`doc_limit`、`evidence_offset`/`evidence_limit`（或输出里的 `next_offset`）；`blocked=true` 按提示走 HTTP/原件。`saker_playbooks` 的 `id` 与列表参数互斥，不能靠 `limit` 续读。`saker_kb` 用 `limit`/`offset` 分页（无 cursor），按返回的 `total`/`offset`/`limit`/`has_more` 续读；先看摘要，再按 id 读正文。`board`、`wake`、`readiness` 不分页，被截断时按各自工具说明用次级读取或 HTTP/API 读完整内容。

`saker_board` 的列表是服务端有界摘要：`done` 最多 10 行，`open`/`stopped`/`waiting`/`running`/`frontier`/`findings`/`notes` 每类最多 20 行，被裁剪的列表带 `type=limits`（`list`/`shown`/`total`/`cut=true`，非显示截断）；`goals.open`/`goals.needs_review` 也同样最多 20 行。还给出 `capacity`、`coordination`、`run_attention` 与 `progress`。goal 的 `open`/`needs_review` 计数是账本总数，不是列表长度。完整枚举用项目面 HTTP API（`$BATTLE/intents`、`$BATTLE/facts`、`$BATTLE/changes`、`$BATTLE/graph`、`$BATTLE/focus`、`$BATTLE/goals`）。工具不可用时用 `"$SAKER_BIN"` 的 board/wake/focus/facts/changes/readiness/playbooks/kb 或读 `$BATTLE`（`-H "$AUTH"`）兜底；世界知识用 `$API/kb` 或 `$SAKER_BATTLE/kb`（`-H "$AUTH"`）查询；`$API` 即 `$SAKER_AGENT` 或 `$SAKER_BATTLE`，两处基址都支持 `/kb`；变量为空时读 `.saker/auth` 与 `.saker/identity.json`。

跨意图找已有知识：`saker_facts` 列表省略 `intent` 时检索整个项目（不是当前意图）；先用应用名、协议、端点路径等关键词 `q` 查，再按 id 读当前断言与证据。`q` 匹配标题、摘要与正文，不替代对 `applies_to`/tags 的结构判断。要把它用于当前工作，需显式写入意图的 `from_fact_ids`（依据）或 `context_fact_ids`/`pinned_fact_ids`（阅读参考），不要假定候选会自动成为前提；没搜到不等于不存在，要写明搜索范围与关键词。

## 读当前事实

本轮有挂载、参考或固定事实时，`.saker/run-input.json` 的 `graph` 指向本轮的冻结快照；没有时 `run-input.json` 与 context 文件可跳过，优先用原生只读工具按需查看账本。下面的接口读取当前账本：

```sh
curl -s -H "$AUTH" "$API/facts?intent=in_x&limit=20"
curl -s -H "$AUTH" "$API/facts?q=thinkphp&kind=vuln"
curl -s -H "$AUTH" "$API/facts/f_x"      # 正文与证据行（不含复核记录）
```

`saker_facts` 列表首行是 `type=page`，给 `total` 与快照 `epoch`/`seq`；列表只显示标题、摘要与证据引用，正文与证据行在单条里。`evidence` 是已登记证据数；原生读出现 `declared_evidence`、`evidence_incomplete=true` 与 `evidence_note` 时，表示账本保留了可解析文件声明路径集合但尚未确认全部登记。原生读只给计数与说明，不列 `declared_evidence_paths`（仅操作员/HTTP 详细读面可核对）。`evidence_note` 说明具体未登记项账本未记录，不要用数量相减猜。缺失文件、URL、artifact 等无已登记原件的引用另给 `refs_count`/`refs`（`file:`/`url:`/`artifact:`，400 字符截断带 `refs_truncated`；`refs_count` 为全量；不计入 `evidence`，不是「没有证据」）；`withheld` 行不输出 refs，未遮罩的 withdrawn 行（操作员/显式历史读）仍按其 refs 输出。其 `ids` 模式默认给 `fact_meta`、正文与证据 ID（`fact_meta` 含 `severity` 与可选 `severity_basis`；`severity_basis` 最多 500 字符，输出超 400 字符裁剪并带 `severity_basis_truncated=true`，完整值走 HTTP）；显式 evidence 窗口另给 `type=evidence` 行（`uri`/`digest` 等原件信息）；`blocked=true` 的条目走 HTTP/原件，后续用 `evidence_offset=<offset+1>` 续读；多 `ids` 整批原子，任一失败报 id，部分结果逐个读；`withheld=true` 不是空事实。`saker_changes` 的变更行给 `fields`/`tx`/`reason`，不打印值或标题；值/标题按 id 用 `saker_facts` 查。证据行 `uri` 相对 cases 根（保全后如 `.evidence/objects/<摘要>`），按本轮 case 目录解析时前加 `../`；已有原件就引用，不重复采集。
复核记录不在执行者的接口里，原件是否完整看 readiness 的校验结果。别人的结论按账本现状读取，要引用就说明来源与证据。

旧断言或旧记录版本按显式版本读取：优先原生 `saker_facts` 传 `ids` 与 `claim_version` 或 `record_version`（互斥，只允许单 id），或 `GET $API/facts/f_x?claim_version=N` / `?record_version=M`。返回先给 `type=fact_version`（`historical`、`selection`、所选 `claim_version`/`record_version`、`current_claim_version`/`current_record_version`、`claim_hash`），再给所选版本原值 `fact`/`evidence`；当前版本（含当前 claim）仍走当前遮罩，未知版本 404 不回退当前。历史版本只供核对当时依据，不构成本轮当前前提；旧版核验记录仍仅操作员可读。要核对某次运行冻结的前提/上下文版本，读 `GET $API/runs/<run_id>` 的 `premise_claim_versions` / `premise_versions` / `context_fact_versions`（context 只有记录版本）。

## 死路记录（共享记忆）

试过但没走通的路不能只留在 `.saker/worker-note.md`：那份笔记只在当前意图的 case 目录里，别的意图看不到，后来的执行者会重付同一笔成本。把死路按 `note` 记进账本，不新增实体类型；字段如下：

- `entity_ref`：被试的实体身份，如 `host:10.0.0.5`。
- `applies_to`：被试的 endpoint/prefix/host/service 或 repo/file/commit（如 `{"kind":"endpoint","value":"/api/x"}`、`{"kind":"service","value":"22"}`、`{"kind":"file","value":"src/auth.go"}`）；没有作用域的结果不计入验收进展。
- `tags`：至少 `attempt`；结果带 `result:blocked` / `result:denied` / `result:not-found`（可再带自己的标签）。
- `claim_form`：写 `observation`（死路是按原件实测到的结果）；不写或写 `hypothesis` 时平台不把它当作观察，也不计入覆盖或验收进展。
- 至少一个原件：死路也是带原件的否定/覆盖观察；没有原件，或只有尚未确认保全的声明路径（已登记 0 份）的只算线索。
- `doc`：技术/载荷族、实际结果、证据 ID 或原件位置——写清下次为什么可以跳过或该换什么。
- 标题只是索引；后续挂载该实体（或把实体记进 `interest_entity_refs`）的意图，任务书会在「本目标已试」自动列出这些记录，不需要指挥官手动挂 `context_fact_ids`。

死路带作用域、`result:*`、已登记原件且显式 `observation` 时计覆盖与验收进展；其余 `note` 是线索；`note` 永不按 kind 计能力/访问。死路是线索，不是结论：现场、载荷或凭据变了可以重试，是否重试由下一轮按证据判断。

## 整理打法（战场知识）

任务书不预选不列打法；可以用 `saker_playbooks` 看全表、按 `intent` 查看相关参考条目或按 `id` 读正文。是否查询、采用哪条由你判断；`intent` 模式按关键词和条件匹配出的 score/match/missing_tags 只是检索排序信号，不是系统推荐、优先级或必须采用的下一步。`intent` 模式也会召回 `dead_end`；它只表示先前未走通的参考，不是禁用重试，也不表示当前目标不可达。score 含确认状态加权（只有读时仍确认成立的条目计入），不改变 match/missing/unknown 的判定。工具不可用时用 `$BATTLE` 的只读接口。带 `intent` 的 `tactic_reference=true` 表示来源事实属于其他目标的只作打法参考，不当作当前目标的事实前提；全表与详情不按当前意图重算归属，来源事实的 `entity_ref` 用 `saker_facts` 核对。

世界知识是内置的通用打法，和战场知识同属可参考经验，不是项目事实；查询、语义与提名见 `operations.md`「世界知识与 HTTP 观察」。

要记新打法用同一条声明命令，`kind` 填 `playbook`：title=名称，summary=何时用，doc=命令/判据/坑，outcome=`success`（默认）或 `dead_end`（当时未走通；这是参考，不是禁用重试）；`tags` 可选，是检索标签而非前提，匹配只做 trim + 大小写等价，不做同义词或前缀联想；`required_tags` 可选，是全局前提条件，全部由当前上下文事实的 tags 满足才计条件满足，缺失项进 `missing_tags` 但不会被硬过滤，也不受普通 `tags` 的 8 个上限截断；`from_fact_ids` 只引用带证据的结论类事实，不引用 note；是否记录由你判断。

### 经验 pattern

经验声明的 `pattern` 可选，不写即无结构；写了必须合法，否则整条声明被拒。结构：`{"nodes":[{"name":"n1","type":"fact","kind":"…","tags":["…"],"entity_var":"…"},{"name":"n2","type":"intent"}],"edges":[{"source":"n1","target":"n2","kind":"premise"}]}`。`nodes` 的 `name` 非空且唯一，`type` 只能是 `fact` 或 `intent`；`kind`/`tags`/`entity_var` 只能出现在 `fact` 节点；`edges` 的 `kind` 只能是 `premise`（fact→intent）或 `produces`（intent→fact），重复边不合法；至少一个 `fact` 节点，所有节点必须连通。节点的 `kind`/`tags` 与 `entity_var` 按 trim + 小写等价规范化；节点 tags 全部命中（AND），同一 `entity_var` 必须绑定同一 `entity_ref`。匹配只认已记录的 `premise`/`produces` 关系和当前上下文事实；`unknown` 表示证据不足，不等于条件成立。`pattern` 与 `required_tags` 一样属于匹配条件。`from_fact_ids` 只引用带证据的结论事实；来源身份与关系按实际写，未记录的不自动猜补。

打法在意图与项目之间共享：你可以整理任意一条，不限于自己声明的那几条。整理走 `$API/playbooks/<id>…`（`$BATTLE` 只读），先 `saker_playbooks` 按 id 读到条目的 `updated_at`（工具不可用时 `GET $BATTLE/playbooks/<id>`）再动手；条目在那之后变过就回 409，重读后再改。

- 改正文：`PATCH $API/playbooks/<id>`，`{"updated_at":<读到的 updated_at>,"when":"…","doc":"…","tags":["…"],"outcome":"success","from_fact_ids":["f_x"]}`，只写要改的字段（可改 when / doc / tags / outcome；`tags` 出现就是整组替换，空组即清空）。标题是下一次声明时的匹配键，不在这里改。确认绑定内容与依据，与谁改写无关：只改普通 `tags`（大小写/空白/顺序、去重等价）或正文空白时确认不变；改 when / doc / outcome 是实质改写，内容版本 +1、已确认条目回到候选，旧确认回执保留在历史里。`pattern` 与 `required_tags` 也是匹配条件，变化同样按实质改写处理、旧确认失效；当前 PATCH 不改这两项，需重新声明并按 `from_fact_ids` 重新确认。要恢复确认，带上 `from_fact_ids` 引用账本里已有、可复核、有原始证据且未撤回的事实；store 校验并按当前断言版本盖章，内容与依据都成立时追加一条新回执。
- 归档 / 恢复：`POST $API/playbooks/<id>/archive`，`{"archived":true,"updated_at":<读到的 updated_at>}`（恢复传 `false`）。归档的条目不进召回，可以恢复；来源关系与确认历史原样保留。
- 退役：`POST $API/playbooks/<id>/retire`，`{"updated_at":<读到的 updated_at>,"reason":"为什么不再适用"}`，理由必写。文本保留、不再进入召回；没有撤销，你或同伴重新声明同名打法即恢复。

删除条目不在你的范围内，由操作员处理。
