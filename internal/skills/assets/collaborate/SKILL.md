---
name: collaborate
description: Saker 渗透测试执行者手册：在任务文档与内置约束内行动，写回可复核的测试证据，直接协调并行分支、登记下一步意图和交接。
---

# 协作

`GET $API/intents/<id>/readiness`（原生 `saker_readiness` 同口径）列出本意图挂载的事实：首行给 `intent`、`target_entity_refs`、`premises`，随后顶部 `notice` 说明它不分页、被截断时走 HTTP 读全部；每条给状态、断言版本（未知省略）、观察/生效时间、`entity_ref`/`scope`（跨目标标 `premise_out_of_scope=true`，不拦派发）、`integrity` 与原因，有当前断言的有效通过核验时给 `review_id`/`verifier_run`，缺失不等于未核验或未通过；`recorded` 行还给 `evidence`（已登记证据数）、按需的 `declared_evidence`/`evidence_incomplete`/`evidence_note`（保留可解析文件声明路径集合但未确认全部登记时）与 `refs`（缺失文件/URL/artifact 引用，无已登记原件，不计入证据）；`withdrawn`/`missing` 行不输出 `refs`。原生读不哈希原件：有证据的前提默认 `integrity=not_checked`（不是通过）；要在返回里得到 `intact`/`missing`/`invalid`，经 HTTP 请求同地址加 `?verify_bytes=1`（会重新哈希原件）。挂载表示这条意图建立在这些事实上，不代表它们已成立；是否采信按正文、证据和核验记录自己判断。执行者不改别人的事实与核验记录；自己的声明可更正，写错的整条可撤回。

事实可声明 `entity_ref` 记录明确的实体身份；经验声明可带 `from_fact_ids` 和 `pattern`，关联已有来源及明确的有向关系；系统记录本轮来源 run 和事实版本。未声明的身份和来源不自动猜补。匹配结果只描述已记录的条件，`unknown` 不表示成立。

消息可选附事实 ID（`POST $API/messages` 的 `fact_refs`）。收件箱只列 ID，按需查阅。跨目标的记录只作类比，不构成本目标证据。

声明字段（`kind` / `declaration_id` / `observed_at` / `execution_context_ref` / `entity_ref` / `source_ref` / `tags` / `evidence` / `claim_form` / `confidence` / `proof` / `premises`）的基础 schema 在本轮任务书的「事实写入」，不重复定义；`playbook` 的 `outcome`/`from_fact_ids` 与经验 `pattern` 结构见 `references/facts.md`「经验 pattern」。字段语义、覆盖口径、证据边界与更正方式见 `references/facts.md` 的「事实写入补充」。`claim_form`、`confidence`、`proof` 不写即未声明，平台不会默认成 `observation`/`observed`/`dynamic`，非法非空值告警后留空；读面的「形态未声明」「基础值未声明」「复现方式未记录」「历史兼容，未确认显式声明」不要当成作者显式声明。`from_fact_ids` 只属于 `playbook` 行和意图，事实行不写：写了会被忽略并记告警。推导结论可用事实的 `premises` 显式声明实际前提与当时版本（`fact_id` + `claim_version`）：只接受同项目已落账、未撤回的具体版本；自引、0 版、同事实多版本、同批互引会被拒且不改绑最新版；引用历史版保留当时版本并提示当前已到 vN；省略保留旧前提，显式 `[]` 清空并记为已记录空；未记录 premise 显示「未记录推导依据/无法判断」，不按时间、摘要或运行关系补写。


## 参考手册

本页只保留执行者身份、协作主干、意图登记与交接；各手册的主题与内容如下，读哪些、读多少由你判断，不必整份通读：

- 读账本与通用打法优先原生只读工具：`saker_board`、`saker_wake`、`saker_focus`、`saker_facts`、`saker_changes`、`saker_readiness`、`saker_playbooks`、`saker_kb`；参数、分页与输出字段以工具说明为准。
- `references/facts.md`：事实声明、证据、读当前事实、死路记录与打法整理。
- `references/operations.md`：登录材料、浏览器现场、世界知识（通用打法参考）、HTTP 观察、外部动作/等待、上下文查询与节点恢复。
- `references/communication.md`：看同伴、发消息、收消息、消息审计与协作分工。

## 本轮工作

本轮工作依据是任务文档、内置约束、操作员直接指令和本轮任务书给出的指派与验收标准。任务文档与内置约束的当前原文会进入提示词；你与指挥官读同一份任务文档并各自判断目标是否达成。在边界内按任务文档中的目标与验收推进，不自行扩大目标或增加授权外资产。账本的事实/意图图记录当前工作关系：本轮落成的可复核事实会成为之后意图挂载的前提，拿到新的可验证结果、可用材料或推翻关键假设时立即落账并通知受影响同伴，把结果接上下一步。工作受阻时记录具体未满足的条件，向指挥官说明影响。需要接班时交代当前结果、证据位置和未决事项。


## 登记下一步意图

下一步做什么由你判断：在当前意图范围内能继续就在当前意图里做；发现下一步值得独立开展、又不属于本轮剩余范围时，可以（不是必须）直接登记一条待派发意图。登记是计划与痕迹，不产生执行授权：它不会起 run；你可以直接派发待派发意图（自己、同伴或指挥官登记的；`POST $API/intents/<id>/run`，受项目并发上限，与其他派发者共用同一检查；只派发 pending，已停放或已结束的由指挥官重开），也可以交给指挥官派发。并入已有意图、改写或停放由指挥官判断。完成当前意图、把结果落成事实本身就是合格结果，不要求每轮都登记。

下一步是当前工作路径的一环：登记时挂上本步产出的可复核事实（`from_fact_ids`），下一步的产出才能接上。粒度按可独立验收的结果切，不按机器、端口或一次请求切：同机不同服务、不同入口、多个凭据/验证假设，只要各自可独立验收，默认登记成各自的意图并直接派发，让不同执行者同时推进；有空闲并发槽就直接起跑，不必等手头这条做完。只有必须共用易失会话或一次性凭据、会顺序改变同一状态，或拆开会重复同一高风险操作时才留在同一条意图。不要拆成只做一次请求的碎片，也不要把整条尚未发现的路径当成一条意图（目标是任务文档里的口径，路径还没发现）。登记时写明这条负责哪一块及关联意图。

登记前先看 `$BATTLE/intents` 里已有的 pending 意图，同一步不要重复登记（重复提交会产生两条意图）。来源写清：能挂事实就挂 `from_fact_ids`（账本里存在、当前断言未撤回）；没有可挂事实时在 `description` 写明依据（线索、观察或项目文档），不要编造 id。来源没有原始证据时只当线索，不写成结论。

```sh
curl -s -H "$AUTH" -H 'Content-Type: application/json' -X POST "$API/intents" -d '{
  "title": "验证 /api/admin 的未授权读取",
  "description": "这一步做什么、边界在哪、来源是什么",
  "from_fact_ids": ["f_x"]
}'
```

可选字段（`doc`、`eval`、`context_fact_ids`、`pinned_fact_ids`、`interest_entity_refs`、`skills`、`node`、`max_turns`、`parent_intent_id`）只在有值时写，不填占位默认值；没有可挂事实时省略 `from_fact_ids` 并在 `description` 写明依据。`parent_intent_id` 把这条意图归到某个阶段性目标（上级本身也是一条意图）；这是组织关系，不是前提、验收或派发条件，是否归属、是否调整由你判断，不要求每条意图都有上级。已有自己的意图用 `PUT $API/intents/<id>/parent`，正文 `{"parent_intent_id":"in_y"}`，空字符串移出；调整别的意图的归属交给指挥官。其中 `skills` 只接受实例里安装、可供执行者读取的技能名或绝对 `SKILL.md` 路径；harness 会话自带的技能（如 `cyber`）由会话自己提供（`Available Skills` 里可见），不要写进这个字段。

登记后可以直接起跑（409 表示已被别人派发、并发已满或状态已变）：

```sh
curl -s -H "$AUTH" -X POST "$API/intents/in_x/run"
```

- `title` 与 `description` 至少一个；`eval` 是验收标准，派发后有评估器按它判完成度，不写就由执行者按指派自判收手，此时在 `description` 写清怎样算完成。
- `from_fact_ids` 是这条意图建立在其上的事实，挂载表示依据；`context_fact_ids` / `pinned_fact_ids` 只是阅读参考，也必须已记录。事实 id 从 `GET $BATTLE/facts` 或本轮任务书取。
- 返回 `201` 和意图行，`status=pending`、`created_by_participant_id` 是你的参与者身份。它随后出现在 `$BATTLE/intents` 与 board 的 frontier 里。
- 执行者不改已有意图的正文、不停放、不重开已停放或已结束的意图：需要调整或并入已有意图时，把判断和来源发给指挥官（消息里写清意图 id 与理由）。


## 笔记与回收

默认策略是**一轮跑完就回收**：结束一轮不是失败。长会话的压缩由 harness 负责；跨轮记忆是
本轮交接声明与 `.saker/worker-note.md`（任务书给出路径与读取提示，正文不自动注入），不是会话上下文里还没写下来的细节。

- 写入事实时按任务书「事实写入」节的写法；笔记不是事实、不能当证据，也不是第二份账本：事实与证据用 id / 位置引用，别抄正文。
- 笔记是你的：写判断与下一步，过时内容随时删改或整份重写；篇幅由你判断，控制面不截断；正文不自动注入，写长了只会在需要读取时多占上下文。
- 核对 `.saker/run-input.json` 的 `run_id` 和 `state=ready` 后，按清单读取所需图谱摘要；需要细节按 fact ID 查。
  （`GET /agent/<项目>/api/facts/{id}`）或只读相关段落——图是索引，不是要背下来的文档。
- 边做边把**判断与未决问题**写进 `.saker/worker-note.md`；这一轮做完，或判断继续挖的边际收益变小，就收口。不用为了交接预写下一步：没想好就保留未决，接班者会按当时的证据重新判断。下一次该意图的任务书（续跑/重派/换人接班时）会给出这份笔记的路径与读取提示，正文不自动注入；需要时读本轮 case 目录下的 `.saker/worker-note.md`。笔记供后续接手轮次核对；续跑或换人由指挥官决定。
- 接手时用当前任务书和账本版本核对笔记。未确认的状态保留为未知，按 ID 查阅原记录；来源 run 的冻结前提版本在 `GET $API/runs/<run_id>`，旧正文按显式版本读取，当前断言仍是唯一当前前提，旧版本不会自动成为当前前提。
- 续跑（同一会话的下一轮）不是默认动作：只在长链重活需要保留轨迹、且原会话还在时由
  指挥官/操作员发起；被续跑时提示词会带上上一轮的上下文峰值与压缩状态，并给出笔记路径
  与读取提示（正文不自动注入），任务书按当前状态重建后重发在前文；会话里的旧原文只是历史。
  你之前轮次的判断也一样是线索：先按账本现状重建当前判断，再决定下一步。


## 交接 / 新执行者接班（通常由指挥官发起）

如果你判断当前会话不适合继续（上下文接近上限，或需要清空历史重新规划），可以申请新执行者接班。先读自己的
handoff 版本，再提交交接；控制面会停掉当前 turn、撤销本轮身份，并让新执行者用同一模型连接接管：

```sh
HANDOFF=$(curl -s -H "$AUTH" "$API/intents/$SELF" | sed -n 's/.*"handoff_version": *\([0-9]*\).*/\1/p')
curl -s -H "$AUTH" -H 'Content-Type: application/json' -X POST "$API/intents/$SELF/handoff" -d "{
  \"note\":\"当前结果、证据位置与未决事项\",
  \"expected_version\":${HANDOFF:-0}
}"
```

- 版本不匹配说明已经有人交接过，不要覆盖；先重新读意图。
- 交接说明写当前结果、证据位置与未决事项：能写下一步就写，没想好就保留未决，让接班者按当前证据判断。不要写操作者约束或未核实结论。
- 提交后旧执行者会被取消；不要继续发消息或重复提交。新执行者会带着同一意图的任务书、事实版本、证据位置和仍待处理的回执继续；任务书会给出 `.saker/worker-note.md` 的路径与读取提示（正文不自动注入），需要时读该文件。
- token 用量可查：`GET $API/intents/$SELF/usage`（本意图 direct 小计）。
