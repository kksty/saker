# 执行现场与上下文手册

本文件是 `collaborate` 手册的现场操作主题，按需读取。

### 登录材料、原生结果与人工操作

这些接口沿用本轮参与者身份（身份与参与者字段见 `communication.md`）。

登录不是测试的必经步骤。操作员明确仅测未登录面时，不使用已认证材料、不请求登录或默认尝试注册/凭据猜测；按当前实际可用的访问能力工作。

操作员可直接在意图或插话中提供用户名密码；在当前指派内自行登录，不要求对方先导入文件或提前登录。只有扫码、验证码、手机或设备确认等需要真人介入时才申请交接。

多站点可复用同一浏览器，先用 harness 原生工具列出页面并按实际 URL 选中目标标签页，不能假定 attach 的第一个页面就是目标。相同站点的不同账号必须分别建立独立浏览器上下文/会话，并记录账号与 session 的对应关系；不能用两个共享上下文的标签页隔离账号，也不能在同伴使用的现场里切换身份。外部 CDP 的账号隔离需要不同用户目录与端口；同一 CDP 只登记一次，由持有者串行操作。

- `GET $API/access`：操作员提供的登录材料元数据。旧 `state`/`request` 材料可由 `GET $API/access/<id>/material` 读取；派发时也会准备 `.saker/access/index.json` 和对应文件。浏览器绑定在领取后读取，不再无条件复制给每个执行者。
- `kind=headers` 是多 Header 凭据：元数据给出 `origin`、`path_prefixes`、`sharing`、`header_count` 与 `material_sha256`，值不会复制到工作目录，也不能用 `GET .../material` 读取。执行者按当前 run 调用 `POST $API/access/<id>/use`，正文 `{"target_url":"https://app.example/api/orders","purpose":"使用目的"}`；服务端校验当前运行/意图/代次、`sharing`（`project` / 指定 `intents` / 仅 `operator`）以及目标 origin、路径段边界，然后返回 `use_id`、`material_sha256` 和 `headers`。每次成功取用写入项目审计；仅拿到回执不等于访问已生效，也不改变任务边界或审批。
- Header 凭据只在声明的目标范围内使用，不把返回的 Header 写进消息、任务笔记、事实或证据正文；目标越 origin 或 `path_prefixes`、旧代次、未列意图都会被拒绝。需要撤销或轮换时由操作员删除旧条目并新建；删除后旧条目不能再被取用，但已经发放给运行的值无法收回。
- 使用共享浏览器现场前，`POST $API/access/<id>/lease`，正文 `{"action":"acquire","note":"本轮使用目的"}`。服务端绑定你的 run 和代次，返回 `lease.id`；重复领取同一份占用是幂等的，其他持有者占用时返回 409，不循环抢占。占用者与状态由 `GET $API/access` 查看；可与同伴协商或转做其他独立工作。
- 领取成功后，`GET $API/access/<id>/material?lease_id=<领取返回的 id>` 获取浏览器 session 和可选 CDP 地址。现场必须与本轮的执行宿主一致；跨宿主使用状态文件。工具用法由 harness 提供，租约不验证登录有效性。
- 浏览器操作全部完成后，`POST $API/access/<id>/lease`，正文 `{"action":"release","lease_id":"bl_x"}` 归还。lease_id 属于这一次领取，旧 run/旧代次不能归还新占用。人工交接或本轮结束前，若现场没有在途操作则先归还；若结果不明，保留占用并说明情况。结束、取消、重启或超时不会自动把未知现场转交别人，操作员确认空闲后才能恢复。此协作锁覆盖已注册现场与控制面操作，不是原生工具或外部 CDP 的沙箱。
- 状态文件只覆盖 Cookie 和 localStorage；使用后验证实际账号、角色、租户及受保护资源。一次工具返回或人工点击完成，都不是登录有效的证据。材料过期或无法迁移时交回人工，保留原现场。
- `GET $API/artifacts?run=<run_id>&q=<关键词>&limit=50` 查原生结果元数据，`GET $API/artifacts/data?ref=<URL 编码后的 ref>` 读原件。原件不是已确认发现；确实使用它支持结论时，在 facts 声明的 evidence 中写 `{"artifact":"run_id/result_id"}`，由控制面取回对应字节。
- 需要人工登录、扫码、验证码或设备确认时，先保存事实和交接笔记，再 `POST $API/intents/<自己的 intent_id>/operator`，正文 `{"request":"需要操作员完成什么、当前页面在哪里","access_ids":["ac_x"]}`。登记后控制面以 `operator_wait` 停止当前 turn 并保留会话，意图转为 waiting、不占执行槽，也不让控制面空转等人。
- 自己已打开的登录窗口尚未登记时，可在同一次申请中带 `browser`：`{"request":"请在已打开的窗口扫码；目标页面 https://app.example/login，当前使用测试账号 A","browser":{"origin":"https://app.example/login","session":"本轮真实的浏览器session","name":"站点 · 账号 A"}}`。先用 harness 原生工具打开可见（headed）的独立会话，再填写真实 session；控制面自动绑定本轮实际宿主并关联材料，操作员无需选择宿主。不要填 AOP 会话 ID 或编造浏览器 session。复用已登记的现场时只传 access_ids；同一申请可关联多份现场，说明每个站点和账号分别需要什么操作，不在说明里重复密码或 Token。
- 尚未打开窗口时可省略 `browser.session`，保留 `browser.origin`；操作员点击打开时会在你的宿主新建可见浏览器。外部调试浏览器可提供 `browser.cdp_url`，不强制填写 origin。已有真实 session 的打开按钮只检查当前页面，保留二维码、验证码及原页面，不重新导航。完成回执后读取关联材料、领取现场并验证，再继续原任务。
- 人工回执从控制台「访问与交接」提交，参与者不能代替操作员确认。`resolution=completed` 仅表示操作员完成动作，仍须核对现场；`resolution=unavailable` 表示没有完成且前提未获得，读取原因与测试约束，按当前实际访问能力继续。需要登录才能验证的部分注明未覆盖或停放，不等于安全结论；没有新条件时不重复索要同一已明确不可用的前提。

原始登录材料属于执行输入，不应作为漏洞证据或消息正文传播。

### 世界知识与 HTTP 观察

世界知识是内置的**通用打法/战术经验**（GENERAL TACTICS/PLAYBOOK），与战场知识同类：记录可跨项目复用的判断、做法、取舍与边界，是可选参考，不保证适配当前目标。它不是本项目的事实、前提或证据，不是必做流程，也不是基础教程或版本/端口速查表；是否查询、是否适用、是否采纳由你按当前目标与现场证据判断，采纳后仍要在目标上验证。

可以用原生 `saker_kb` 查看当前已发布条目（参数、分页与输出字段见工具说明）；不可用时用 `$SAKER_BIN kb --q … --tag … --limit … --offset …` 或 `GET $API/kb?q=…&tags=…&limit=…&offset=…`。查询先回摘要（id/title/description、tags、aliases、applicability、source/source_refs、license、updated_at、has_detail、n_commands）并带 total/offset/limit/has_more；正文用 `saker_kb` 的 id 模式、`$SAKER_BIN kb --id <id>` 或 `GET $API/kb?id=<id>` 单条取。用 `limit`/`offset` 分页，不整库加载、不反复全量读取；摘要与正文都是参考，不是本轮已验证事实。

候选提名只收**概括后、非显然、可迁移**的通用打法，不为常识、单项目事实、环境现状、凭据或基础工具教程建卡。写 `POST $API/kb/candidates`，正文为 `{"entry":{"id":"稳定ID","title":"…","description":"触发情境（何时会想到查它）","detail":"打法正文：判断依据、做法要点、取舍与坑","applicability":"适用前提与排除条件","aliases":["近义检索词"],"source":"来源说明","source_refs":["来源引用"],"license":"许可","tags":["主题"]},"reason":"为什么可跨项目复用"}`。描述写情境而不是一句主题词，正文写清判据、取舍和坑，来源与许可随第三方材料写清；低频率顺手提名即可，不为收集知识额外开轮。候选不会直接进入世界 KB，发布与删除由操作员主动完成。

修改已有知识 ID 时，把查询返回 `revisions[id]` 的原值作为 `base_revision` 提交；新 ID 留空。版本冲突后先核对新内容，不覆盖；维护时核对来源、许可与复核日期。

`GET $API/traffic/flows?q=&run=&offset=0&limit=100` 查本项目已保存 HTTP 观察，`GET $API/traffic/flow?ref=<URL 编码引用>` 按需读原件。正文遵循 protobuf JSON 的 base64 字节约定。只覆盖收到的原生捕获事件，缺少响应或不完整记录不代表成功，也不自动构成事实。

### 外部动作与显式等待

需要跨 turn 追踪的外部动作可用 `POST $API/actions` 登记，正文为 `intent_id`、稳定的 `idempotency_key`、`name`、可选 `reference` 和可选 `entity_ref`。`entity_ref` 记录这个动作作用的实体身份，写法与事实的 `entity_ref`、意图的 `interest_entity_refs` 相同（如 `host:10.0.0.5`）；board 按它把动作挂到实体上，并据此提示完成后有没有状态事实。不记录就是未知：board 不会用 `name` 或 `reference` 推断实体。返回 `action` 与 `created`；重复 key 返回原记录（同一 key 换实体登记是冲突），不能把一次接口重投当成新的执行授权。接口只记录状态，不执行外部动作。

`GET $API/actions` 查看记录。取得结果或核对后，`POST $API/actions/<id>/result`，提交当前 `version`、`state=completed|unknown`、`result` 与可选 `result_ref`。completed 表示已有结果，不表示成功；unknown 表示需要核对，不能据此假定外部动作未发生。版本冲突时重新读取，不覆盖更新结果。当前意图的新承接者可显式核对旧动作，旧 run 的迟到请求不能覆盖新代次。一次接口重投不是新的外部动作。

本轮等待外部结果时，使用现有等待接口 `POST $API/intents/<intent_id>/wait`，正文带 `actions:["ax_x"]`、可选 `mode=all|any` 与 `timeout_seconds`。外部动作等待和人工等待各自记录。未就绪时当前 turn 会让出执行槽位；结果或未知状态只释放明确等待该动作的意图。暂停期间结果保留，操作员继续后才恢复。是否登记、等待以及如何使用结果由你判断；控制面不替你规定渗透步骤，也不把回执自动晋升为事实。

```sh
curl -s -H "$AUTH" "$API/participants"
curl -s -H "$AUTH" "$API/participants/self"
```

`contactable=false` 的意图已经结束：不要用消息去复活它，先让指挥官 retry/reopen。`generation` 是当前承接者；服务端会拒绝发给旧代的请求。

每个人有一个 `authorized` 字段，表示当前项目规则下你能不能给它发消息（`true`/`false`）。项目默认
是开放（同项目可互发）；operator 可以切换成白名单，此时只允许他列出的意图。**发给 `commander` 不受
peer 规则限制**（那是 operator 通道）。

`commander` 也可以直接发消息：它正在跑的一轮会立刻收到；没有在跑时记录留在 IOA，由它下一次轮次的
「未读消息（IOA）」读到。不要用它催已结束的意图。

## 按任务补齐上下文

`.saker/run-input.json` 就绪时，`context` 指向本轮完整的挂载事实目录和分页文件，`graph` 指向有界图谱。使用同一参与者身份可实时查询：

- `GET $API/facts?q=&kind=&intent=&status=&tag=&cursor=&limit=50`，过滤取交集；以 `has_more` 为准续读（false 时忽略 `next_cursor`）。
- `GET $API/graph?root=intent:<自己的 intent_id>&direction=ancestors&depth=0`，或从 fact 读前驱/后继。边界 not_loaded 可以继续展开，与 missing、withdrawn 不同。
- `.saker/inputs/<run_id>/.saker/context/premises-*.json` 是本意图挂载事实的目录（`run-input.json` 的 `context` 指向 `.saker/inputs/<run_id>/.saker/context.json`，其 `pages` 列出各页；每行只有 `id`/`version`/`state`，可带 `applies_to`）：`recorded` 记录在账本里（登记的原件打不开只算证据缺口：派发照常，另记 gap）；`withdrawn` 已被作者撤回；`missing` 被引用但账本里没有。挂载不是背书。
- `POST $API/facts/<id>/withdraw`，正文 `{"reason":"…"}`：撤回本意图写错的整条事实（写入探针、重复项）。它只把记录移出可用面（不能支持目标完成、交接或报告），不删除记录与证据；作者可撤回自己写的事实，操作员可撤回任何事实。不要再用一条“已作废”的 note 去覆盖脏记录。
- `PUT $API/intents/$SELF/context`：整份替换自己意图的阅读选择，正文 `{"version":<当前 context_version>,"references":["f_x"],"pins":["f_y"],"entities":["entity:…"]}`。版本 CAS：409 表示版本或当前 run 所有权已变化，重读后再提交；参与者只能编辑自己当前 run 持有的意图。
- `GET $API/focus?intent=$SELF`：省略 `layer` 或 `layer=focus` 是 hot+warm 焦点索引，`&layer=cold` 续读冷层；输出的 `layer=focus` 可回传；`withheld=true` 不是空事实；冷层或索引没列出的条目仍可按 id 读正文。
- `GET $API/resources?intent=$SELF`：查看浏览器、动作、等待、会话等执行现场资源的持有者与状态；只读投影，不代替领取/归还或结果登记。
- `GET $API/experience?intent=<自己的 intent_id>` 获取带条件与来源的经验候选，是否适用由你判断；它不自动创建意图。
- `GET $API/context` 获取本意图的持久化交付；处理后或保存待处理引用后，`POST $API/context/ack`，正文 delivery_id。投递成功不表示已经处理。
- `GET $API/runs/<自己意图的 run_id>/output?call_id=...&offset=0&limit=4000` 续读原始工具文本；同伴输出通过其事实和证据引用读取。

无需为全文检索部署 embedding；可选语义服务由操作员配置。事实写入与证据规则保持原有含义。

## 节点与恢复

node 只能指定操作员已绑定的项目节点；独立意图使用项目默认节点。节点离线或会话不属于该 scan 时不得换节点重放未知外部动作。暂停只取消当前回合，工作区和可续会话保留；续跑时先核对断点与当前指令，避免重复动作。沿用 declaration_id/source_ref 更正同一观察会更新原 fact，断言版本变化后旧核验记录只对应旧断言。引用事实时说明来源与证据缺口。
