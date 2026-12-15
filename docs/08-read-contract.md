# 读契约来源清单与 parity 守卫（P5，2026-12-14）

读契约是模型和操作员看到的“读账本”那一面，分布在两个仓库：

- **harness（`D:\code\cyber-harness`，`exts/sakerread`）** 拥有模型可见的 6 个原生只读工具：工具名、JSON schema、参数到 CLI flag 的映射、工具描述（含 `saker_facts` 长描述）、执行与错误文本边界。
- **Saker（本仓库）** 拥有只读 CLI（`saker board|wake|focus|facts|changes|readiness` 的 flag、输出记录、trailer）、`SAKER_BIN` 等会话环境、把模型引到这些工具的 Skill / 任务书 / prompt、以及评估代码。

本文件记录的 parity 任务不改变产品行为、Skill 文案、评估结果或既有 P2/P4 历史，只做两件事：把来源盘清写在这里，并加一组可离线运行的 parity 测试，先让“两侧说法不一致”变成测试失败。默认基线是 **full 模式**（`SAKER_READ_HELP` 未设置）：6 个读工具，`saker_facts` 长描述逐字节不变；并行 help 任务新增的 layered 模式（短常驻 + `saker_help`）是 A/B 变体，不改变本基线；A/B 与整合结果见 [05 §6.12](05-tool-contracts.md#612-p5-读契约单一事实来源与-saker_facts-分层-help-ab2026-12-14)。

结论：**本轮检查到的维度没有发现真实漂移**。6 个工具描述合计 **7,699 B**（与 [05 §6.10](05-tool-contracts.md) 记录一致），6 个 verb 的 CLI flag 集合、schema 属性、harness 实际发出的 flag 集合三者一致；CLI trailer 字段/顺序/截断语义与快照一致；Skill/prompt 的六个工具名、`board/wake/readiness 不分页` 声明、trailer 规则与 CLI 兜底 verb 列表均与真实 schema/CLI 一致。发现的语义细节、限制和未决项见第 6 节。

## 1. 本轮改动

| 仓库 | 文件 | 作用 |
| --- | --- | --- |
| harness | `exts/sakerread/contract_parity_test.go` | full 模式快照校验；schema↔args↔flags 的 within-harness parity；facts doc/evidence 四参数；分页能力表；描述 trailer 字段 |
| harness | `exts/sakerread/testdata/read-contract.json` | 默认 full 模式读契约快照（15,470 B，`saker-read-contract/1`） |
| Saker | `cmd/saker/read_contract_parity_test.go` | 跨仓 parity：AST 取 CLI flags、真实 `cliWriter.finish` trailer、Skill/prompt/eval 名称、分页声明、fallback verb、参数值形状、facts 详情协议 token |
| Saker | `docs/08-read-contract.md` | 本文件：来源清单、生成/手写边界、实际运行记录、已知缺口 |

该任务未改：`exts/sakerread/tools.go`、`tools_test.go`、help 实现文件（由并行 help 任务负责）；`cmd/saker/cli.go`、Skill、prompt、评估文件与历史结果；`docs/01/04/05`。

## 2. 来源清单

| # | 来源 | 拥有什么事实 | 如何派生 / 校验 | 当前缺口 |
| --- | --- | --- | --- | --- |
| 1 | harness `exts/sakerread/tools.go` 的 `*Args` 结构体 + `coretool.Def`/`SchemaOf` | 参数名、JSON 类型、可选性、`focus.layer` enum、`ids` 为 string 数组、`doc_*`/`evidence_*` 为 integer、`additionalProperties=false` | **生成**：由 Go 结构体经 `coretool.Def`/`SchemaOf`（jsonschema Reflector）生成，enum 来自 `jsonschema` tag。harness `TestReadContractSchemaPropertiesMatchFlags` 校验 schema 属性集 == args 字段集、`required` 为空；快照保存完整 schema | 条件约束无法表达（`doc_offset/doc_limit/evidence_offset/evidence_limit` 只能与恰好一个 `ids` 一起用）；跨仓不生成 Saker flag |
| 2 | harness `tools.go` 的 `*Flags` + `decodeArgs` | 每个参数发出的 `--flag`；未知参数被拒绝；`limit`/`--since` 的 0 与负值语义 | **手写**：`wakeFlags`/`focusFlags`/`factsFlags`/`changesFlags`/`readinessFlags`/`appendFactDetailFlags`/`appendLimit`。`TestReadContractSchemaPropertiesMatchFlags` 逐属性发单参数检查、全参数样本检查不发出 schema 外 flag、重复 flag 检查；快照记录 `flags` | flag 值编码跨仓各写一份（`ids` 逗号串、`since` 十进制 uint64、字符串 trim）；没有共享 codec |
| 3 | harness `tools.go` 工具名/verb/注册顺序 | 6 个 `saker_*` 名、对应 CLI verb、顺序 board,wake,focus,facts,changes,readiness | **手写**常量 + `newTools`。harness 快照测试锁顺序与 verb 映射；Saker `TestReadContractToolNamesInSkillsPromptsAndEval` 扫 Skill/prompt/golden/eval | 没有生成式名称 enum；靠快照 + 两侧测试约束 |
| 4 | harness `tools.go` 描述常量（含 `factsToolDescription` 长描述与 layered 的 `factsLayeredDescription`） | 参数说明、分页/截断/错误语义、四行 trailer、facts 详情续读、withheld、多 id 预览、错误文本 | **手写**。快照记录 full 完整文本 + `description_bytes` + `description_sha256`；harness 快照测试逐字节校验；`TestReadContractDescriptionsCarryTrailerFields` 检查四个 trailer 字段；`TestReadContractHelpMirrorsFullDescriptions` 校验 layered 下 `saker_help(topic)` 返回同一份 full 描述、facts 常驻变短且六个 schema 不变；Saker 侧校验描述中的记录/trailer/详情协议 token | 散文只能做 token 级校验；默认页大小、16/32 KiB 预算等数字不在描述里，语义细微漂移无法机器判断 |
| 5 | Saker `cmd/saker/cli.go` 的 6 个读 verb handler 与 `newCLIFlags` | 每个 verb 的 `flag.FlagSet` 定义；公共连接 flag `--base/--token/--project` | **手写**。Saker `TestReadContractCLIFlagsMatchSnapshotSchema` 解析 `cli.go` AST：从 `runCLIWithIO` 的 switch 取 verb→handler，从 handler 内 `fs.String/Int/...Var` 取 flag 名；与快照 `flags`、schema 属性（snake_case→kebab-case）比对；只忽略公共三 flag，且公共集合被锁定为 `{base,token,project}` | AST 只跟 handler 内 `fs.*` 字面量注册，helper 里注册 flag 需扩展解析器；`reviews`/`declare` 有意不在原生集合（见 §6） |
| 6 | Saker `cli.go` 的参数值形状（layer switch、ids split、since 解析） | `focus.layer` 只接受 `hot/warm/cold`；`--ids` 逗号分隔；`--since` 解析为 uint64 | **手写**。`TestReadContractCLIArgumentShapes`：用 AST 取 `cliFocus` 的 `switch layerName` case 集合，与快照 enum 比对；断言 `ids` schema 为 string 数组且 CLI 用 `strings.Split(*ids, ",")`；断言 `since` 为 integer 且 CLI 用 `strconv.ParseUint(s, 10, 64)` | 其余标量只由各自单测覆盖，没有完整的 schema type ↔ flag kind 表 |
| 7 | Saker `cli.go` 与 `cli_facts_detail.go` 的输出记录 | 每行 `type=…` + 固定顺序 `key=value`；各 verb 的记录字段；facts 详情 `fact_doc`/`fact_evidence`/`next_offset`/`blocked`/`withheld`/`claim_version`/续读 notice | **手写**：`cliRecord`/`cliRecordText`/`cliField`/`cliLongField` 与 `renderBoard`/`renderFocus`/`renderFacts`/`renderChanges`/`renderReadiness`/`renderFactDetails` 等。Saker `TestReadContractFactsDetailProtocol` 做 token 级交叉检查；其余由 `cli_test.go`、`cli_facts_detail_test.go` 锁定 | 各 verb 的记录字段集合不在快照里，除 facts 详情外没有跨仓 token 校验；`type=…` 格式承诺只在描述与 trailer 测试里间接检查 |
| 8 | Saker `cli.go` 的 `cliWriter.finish` 与输出预算常量 | 末尾固定四行：`truncated`、`dropped`、`has_more`、`next_cursor`（按此顺序）；截断时 `next_cursor` 清空而 `has_more` 保留；完整页原样透传游标；默认页 10 行、单页 16 KiB、wake 32 KiB | **手写**。Saker `TestReadContractCLITrailerMatchesSnapshot` 直接用真实 `newCLIWriter`/`finish` 生成三种情形（完整非分页、完整分页、显示截断），解析真实输出 key/顺序/值与快照 `trailer.fields`、描述里的四个字段比对；harness 快照锁 `trailer.fields`；描述必须写出四个字段 | 预算常量与默认页大小不在快照/描述中；`wake` 的 trailer 游标来自 focus 段服务端分页（wake 自身无 limit/cursor），见 §6 |
| 9 | Saker `internal/aopexec/sessionenv.go` + harness `exec.go` | `SAKER_BIN`/`SAKER_AUTH`/`SAKER_BATTLE`/`SAKER_SELF` 等 per-turn 环境；非 0 退出保留 exit code/stderr；缺环境、超时、取消的明确错误 | **手写**两侧。harness `exec_test.go` 覆盖 argv/env/cwd/exit/超时；`p4_readtools_e2e_test.go` 真实会话冒烟；描述 `errorGuide` 说明错误不入空结果 | 环境变量名与错误文案跨仓手写，无结构性 parity；`SAKER_SELF` 的默认 intent 语义见 §6 |
| 10 | Skill：`internal/skills/assets/commander/SKILL.md`、`collaborate/SKILL.md` | 读工具入口/发现、名称、`board/wake/readiness 不分页`、trailer 读法、`$SAKER_BIN`/`$SAKER_BATTLE` 兜底、判断与协作规则 | **手写**。既有 `internal/skills/skills_test.go` 大量逐句 pin；本轮新增 `TestReadContractToolNamesInSkillsPromptsAndEval`（六个名称全覆盖、不得出现未注册工具）、`TestReadContractSkillPaginationAndFallback`（不分页声明↔schema 的 limit/cursor；trailer 规则；fallback verb 列表 ⊆ CLI 读 verb 且覆盖六个） | trailer/API 兜底协议仍与工具描述重复保留（无 native 工具时必需），本轮只做来源校验不删除；API 路由清单未逐条校验；默认 Skill 不宣传 layered `saker_help`（A/B 控制变量） |
| 11 | Saker 控制面读 API 与 API 兜底协议：`internal/api` 读 handler + Skill/prompt 中的 `$SAKER_BATTLE`/curl 路由 | `/board`、`/focus`、`/facts`、`/facts/{id}`、`/changes`、`/intents/{id}/readiness`、`/state` 等读路由、字段、权限与 404 面；无 native 工具会话的 URL 兜底入口 | **手写**两侧（Saker handler + Skill/prompt 文案）。handler 由 `internal/api` 单测与 `cli_test.go`/`cli_facts_detail_test.go`（httptest 路由 fixture）间接覆盖；本轮 parity 只校验 CLI 兜底 verb 与工具名，不逐条校验 Skill 里的 API 路由/字段 | API 路由与字段清单未进快照/守卫；Skill 的路由句与 handler 漂移只能靠 `skills_test.go` 的少量 pin 与 `internal/api` 测试发现；未纳入本轮 parity |
| 12 | 任务书 / prompt：`internal/api/prompt.go`、`commander.go`、`internal/api/testdata/prompt-golden/dispatch-and-commander.json` | 执行者/指挥官 prompt 中的战场只读入口、工具名与 CLI/API 兜底句；golden 是生成后的完整 prompt 契约 | **手写句 + 生成 golden**：prompt 由代码拼装；golden 由 `go test ./internal/api -run TestPromptGoldenContract -update-prompt-golden` 生成并由 `prompt_golden_test.go` 锁定；`prompt_contract_test.go` 固定入口句。本轮 parity 扫描 prompt.go、commander.go（子集）与 golden，校验名称集合 | golden 需在 prompt 改动后显式再生成；parity 只查名称，句子语义由 prompt 测试负责 |
| 13 | 评估：`cmd/saker/p4_*`/`p5_*`、`eval/`（含 `eval/read-help` 的固定任务、冻结 Skill） | 评估中伪造/期望的原生工具调用名、A/B 任务与夹具、冻结 Skill 副本 | **手写**。本轮 parity 扫描 `cmd/saker` 下 `p4_*`/`p5_*.go` 与 `eval/` 文本文件（Go 文件走 AST 只取字符串字面量，跳过 struct tag 与注释；`eval/**/results/` 是产物不扫描）；允许快照六工具、`saker_help`（layered A/B）、`saker_bin`（P4 的 bash 启发式）与 `saker_tools`（P5 工具清单字段），以及以 `<已注册工具>_`、`saker_help_`、`saker_tools_` 开头的指标字段（如 `saker_facts_paged`、`saker_help_topics`）；其它 `saker_*` 名称即失败 | eval 只查工具名称，不校验冻结 Skill 与当前 Skill 字节（由 `eval/read-help/fixtures/skills.json` 的 SHA 自校验）；`eval/read-help` 定稿后扫描源为 27 个，以后新增评估文件时以测试日志为准 |
| 14 | 文档：`docs/01-architecture.md` §7、`docs/04-harness-design.md` §exts 表、`docs/05-tool-contracts.md` §6.10/6.11、本文件 | 读工具架构、扩展归属、验证历史与描述字节数、来源清单 | **手写** | 不被机器校验；`docs/05` 含历史数字与未建候选 `saker_intents`；快照更新时需同步更新本文件第 7 节基线 |

### 2.1 哪些是 Go 类型/schema 生成，哪些是手写靠测试校验

- **由 Go 类型或生成步骤派生**：harness 的工具 JSON schema（`*Args` 结构体 → `coretool.Def`/`SchemaOf`）；`read-contract.json` 快照（从真实工具定义、schema、实际发出的 flags 生成）；prompt golden（从 `BuildPrompt` 生成）；CLI 输出行（JSON 解码到 `model`/`retrieval` 类型后由 render 函数格式化）。
- **手写、由测试校验**：6 个工具描述与共享 guide；工具名/verb/顺序；参数→flag 映射；CLI 的 flag 注册、值校验、渲染、trailer；`SAKER_BIN` 环境构造与错误文本；commander/collaborate Skill；prompt 中的工具入口句；评估中的工具调用与断言；文档。
- **跨仓没有代码生成**：两侧靠 `read-contract.json` 快照 + 各自测试对接。快照是唯一被两侧共同读取的契约产物；harness 测试保证它等于真实工具，Saker 测试保证 CLI/Skill/prompt/eval 与它一致。

## 3. parity 守卫做了什么

### 3.1 harness 侧（`exts/sakerread/contract_parity_test.go`）

1. `TestReadContractSnapshotMatchesFullModeTools`：默认 full 模式 6 工具；按固定顺序与 verb 映射；从真实 `Description()`/`Definition()`/`flags` 重建快照并与 `testdata/read-contract.json` 逐字节比较，失败时按工具列出描述字节/SHA、属性、flags、分页差异。`UPDATE_READ_CONTRACT=1` 时更新快照。
2. `TestReadContractSnapshotIsSelfConsistent`：不依赖实时工具，校验快照里的描述 SHA/bytes、schema 类型、属性集、flags 集合（snake→kebab）、分页表、trailer 字段。
3. `TestReadContractSchemaPropertiesMatchFlags`：每个 schema 属性单独发参数（facts 的 `doc_*`/`evidence_*` 自动带上一个 `ids`），必须只发出对应 `--flag`；全参数样本发出的 flag 必须恰等于 schema 属性集（不重不漏）；schema 属性集必须等于 Go args 字段集；`required` 为空；无重复映射。
4. `TestReadContractFactsDetailWindows`：`doc_offset`/`doc_limit`/`evidence_offset`/`evidence_limit` 四个属性为 integer、各自映射到 `--doc-offset` 等 flag；多 id 或缺 id 时 mapper 必须拒绝。
5. `TestReadContractPaginationCapabilities`：分页能力表与 schema 一致——board/wake/readiness 无 `limit`/`cursor`，focus/facts/changes 都有；facts 额外有四个详情窗口。
6. `TestReadContractDescriptionsCarryTrailerFields`：每个工具描述都写出四个 trailer 字段；快照测试还要求 `type=…` 与 `末尾固定四行 trailer` 的表述。
7. `TestReadContractHelpMirrorsFullDescriptions`：full 模式不暴露 `saker_help`；layered 模式只多这一个工具，topic 必填且 enum 为六个读 verb；每个 topic 返回 full 模式对应工具的完整描述（facts 逐字节相同）；layered 只把常驻 facts 描述改短，其余五个描述与六个 schema 均与 full 相同。这把 A/B 的按需 help 文本与跨仓快照绑在同一份来源上。

### 3.2 Saker 侧（`cmd/saker/read_contract_parity_test.go`）

1. `TestReadContractCLIFlagsMatchSnapshotSchema`：AST 解析 `cli.go`（`runCLIWithIO` switch → handler；`fs.*` 注册 flag）；公共 `newCLIFlags` 必须恰为 `base/token/project` 并被忽略；快照 verb ∈ `cliVerbNames`，`cliVerbNames` 只允许多出 `reviews`/`declare`；每个工具的三方集合一致：CLI 声明 flags == 快照 `flags` == schema 属性 snake→kebab；handler 不得重复注册 flag。
2. `TestReadContractCLITrailerMatchesSnapshot`：真实 `newCLIWriter`/`finish` 三种情形；四行 key 顺序必须等于快照 `trailer.fields`；截断时 `next_cursor` 为空、`has_more` 保留；每个工具描述含四个字段与 `type=…`/`末尾固定四行 trailer`。
3. `TestReadContractToolNamesInSkillsPromptsAndEval`：两个 Skill、`prompt.go`、golden 必须覆盖全部六个已注册工具且不得出现未注册名；`commander.go` 允许只出现子集；`p4_*`/`p5_*.go` 与 `eval/` 文本允许六工具 + `saker_help`（layered A/B）+ `saker_bin`（P4 bash 启发式）+ `saker_tools`（P5 工具清单字段）+ `<工具>_*`/`saker_help_*`/`saker_tools_*` 指标字段名（`saker_facts_paged`、`saker_help_topics` 等），其它未注册名报错。Go 评估文件按 AST 只扫描字符串字面量并跳过 struct tag/注释，`eval/**/results/` 不扫描。
4. `TestReadContractSkillPaginationAndFallback`：两个 Skill 中的 `board/wake/readiness 不分页` 原句必须存在且与 schema 无 `limit`/`cursor` 一致，focus/facts/changes 必须有 `limit`/`cursor`；Skill 不得声称这三个分页 verb 不分页；Skill 必须写出四个 trailer 字段与“截断→`next_cursor` 为空 / 完整页原样传给 `cursor` / 换小 `limit` 重试”规则；commander Skill 与 `prompt.go` 的 CLI 兜底 verb 列表必须是真实 CLI 读 verb 且覆盖六工具，`commander.go` 的子集也不得含未注册 verb。
5. `TestReadContractCLIArgumentShapes`：`focus.layer` 的 schema enum 与 CLI `switch layerName` 的取值集合一致；`facts.ids` 为 string 数组且 CLI 按逗号 split；`changes.since` 为 integer 且 CLI 以 uint64 解析。
6. `TestReadContractFactsDetailProtocol`：facts 长描述承诺的详情协议名（`fact_doc`、`fact_evidence`、`next_offset`、`blocked=true`、`withheld=true`、`claim_version`、`doc_offset`、`doc_limit`、`evidence_offset`、`evidence_limit`、`has_more`、`next_cursor`）必须仍在 CLI 渲染器与续读提示里出现。

定位 harness：优先 `SAKER_HARNESS_DIR`；未设置时从测试工作目录向上逐级找 `cyber-harness`（普通 sibling 布局或 `.tmp/wt-*` 隔离工作树都能找到）。找不到时 `t.Skip` 并写明原因；显式 `SAKER_HARNESS_DIR` 指向的目录缺快照则直接失败（配置错误不静默跳过）。

### 3.3 快照格式（`testdata/read-contract.json`）

- 顶层：`schema`（`saker-read-contract/1`）、`mode`（`full`）、`source`、`trailer.fields`、`tools[]`。
- 每个工具：`name`、`verb`、`description`（完整原文）、`description_bytes`、`description_sha256`、`pagination`（`server_paged`/`limit_arg`/`cursor_arg`，facts 另有 `detail_windows`）、`required`、`properties`（args 结构体顺序）、`flags`（全参数样本实际发出的 flag，排序后记录）、`schema`（生成的完整 JSON schema）。
- 分页能力由 schema 派生（`limit`+`cursor` 同时存在即 `server_paged`），并由测试锁定基线表；描述变更、schema 变更、flag 变更都会使快照失配。

#### 更新流程

1. 在 harness 有意改 full 模式契约（描述/schema/flag/分页）后，运行
   `UPDATE_READ_CONTRACT=1 go test ./exts/sakerread -run TestReadContractSnapshotMatchesFullModeTools -count=1`；
2. 审阅快照差异（描述字节/SHA、属性、flags、分页）与本文件第 7 节基线；
3. 同步 Saker：CLI flag/值形状/渲染/trailer、Skill/prompt/eval、必要时 `docs/05` 与本节；
4. 跑 `go test ./exts/sakerread -count=1` 与 `SAKER_HARNESS_DIR=<harness> go test ./cmd/saker -run 'TestReadContract|TestCLI' -count=1 -timeout 240s`；
5. 不要为了消除 Saker 侧失败而单方面刷新快照；两侧一起改才刷新。

## 4. 实际运行命令与结果（2026-12-14）

环境：Windows + PowerShell，Go 1.27.3；Saker 隔离 worktree `D:\code\saker\.tmp\wt-p5`（分支 `p5/read-contract`，基于 `fcf332f7`），harness 主树 `D:\code\cyber-harness`（`saker/fixes`）。未修改两仓主工作树，未提交/推送。并行 help 任务已改 `exts/sakerread/tools.go`/`help.go` 等，下列 harness 测试在其改动后的工作树上运行；full 六个描述保持逐字节不变，快照未变。

### 4.1 生成快照

```powershell
cd D:\code\cyber-harness
$env:UPDATE_READ_CONTRACT='1'
go test ./exts/sakerread -run 'TestReadContract' -count=1 -v
Remove-Item Env:\UPDATE_READ_CONTRACT
```

结果：`updated testdata/read-contract.json (15470 bytes)`；`TestReadContract` 全组 PASS。快照文件 15,470 B，SHA-256 `16b0d33f856fb1145b38aebb0dc33123d9450a03fe16fddf6135598e9eb46353`。

### 4.2 harness 包测试（要求命令）

```powershell
cd D:\code\cyber-harness
go test ./exts/sakerread -count=1
```

结果：`ok github.com/chainreactors/cyber/exts/sakerread 0.762s`（多次运行在 0.76–0.77s）。

### 4.3 Saker 侧 parity + CLI 测试（要求命令）

```powershell
cd D:\code\saker\.tmp\wt-p5
$env:SAKER_HARNESS_DIR='D:\code\cyber-harness'
go test ./cmd/saker -run 'TestReadContract|TestCLI' -count=1 -timeout 240s
Remove-Item Env:\SAKER_HARNESS_DIR
```

结果：`ok github.com/kksty/saker/cmd/saker 0.140s`（多次运行 0.13–0.14s，命令墙钟约 0.9s）。`-run TestReadContract` 的 6 个测试与既有 `TestCLI*` 全部通过；名称扫描当时覆盖 24 个 eval 源；`eval/read-help` 定稿后为 27 个（4 个 `p4_*`/`p5_*` Go 文件 + `eval/read-help` 7 个夹具/冻结 Skill/评分源 + `eval/` 其余 16 个文本文件），以测试日志 `scanned N eval sources` 为准。

另验证了自动定位（不设 `SAKER_HARNESS_DIR`，从 worktree 向上找到 `D:\code\cyber-harness`）：`TestReadContractCLIFlagsMatchSnapshotSchema` 通过。

补充校验（确认被扫描的来源本身仍通过既有契约测试）：`go test ./internal/skills -count=1` → `ok 0.370s`；`go test ./internal/api -run 'TestPromptGoldenContract|TestBattlefieldReadDetailsLiveInTheSkill' -count=1 -timeout 180s` → `ok 0.110s`。

### 4.4 守卫有效性（反例）

- 把快照中 `saker_board` 的 `description_bytes` 从 831 改为 830：harness 快照测试失败并打印 `tool saker_board: description 830 B (...) -> 831 B (...)`；恢复后通过。
- 把快照 `saker_facts` 的 `flags` 去掉 `--doc-offset`：Saker flags 测试失败，报 `cli.go handler cliFacts declares flags [... doc-offset ...], harness snapshot emits [...]`；恢复后通过。
- 给快照 `trailer.fields` 增补 `extra_field`：Saker trailer 测试失败（描述未写字段 + 真实 `finish` 只有四行）；恢复后通过。
- 把测试二进制放到没有 `cyber-harness` 祖先的临时目录运行：Saker parity 测试 `SKIP`，原因为 `harness checkout not found: ... set SAKER_HARNESS_DIR=<harness repo root>`；显式把 `SAKER_HARNESS_DIR` 指向缺快照的目录时直接 `FAIL` 并说明缺文件。

反例均在临时目录/临时备份上完成，未留在仓库中。

## 5. 复核清单（给后续改契约的人）

- 改 harness `*Args`/`*Flags`/描述：先跑 harness 包；快照失败时判断是有意变更还是漂移。
- 改 Saker `cli.go` 的读 verb flag：跑 Saker parity；若新增/删除 flag，必须同步快照与 Skill/prompt 的 fallback 列表。
- 改 Skill 工具名、分页声明、trailer 规则、fallback 列表：跑 `internal/skills`、`internal/api` 与 Saker parity；注意 `skills_test.go` 已有大量逐句 pin，新增改动按同风格补。
- 改 prompt：重新生成 golden 并跑 `internal/api`；parity 会检查 golden 中的六工具名称。
- 改 eval/read-help 或新增 `p5_*` 文件：确保只引用六工具、`saker_help` 或既有 `saker_bin` 例外；冻结 Skill 的 SHA 由 `eval/read-help/fixtures/skills.json` 自校验。
- 新增读 verb 或把 `reviews`/`declare` 纳入原生工具：需要同时更新快照、`readContractNonNativeCLIVerbs`、Skill/prompt、`docs/05`/本文件。

## 6. 已知缺口与未决项

1. **CLI verb 集合与原生工具集合有意不同**：CLI 有 8 个 verb（`board/focus/facts/changes/readiness/reviews/wake/declare`），原生工具是 6 个。`reviews` 是操作员复核面（会话凭据访问 `/api/reviews` 按设计 404，CLI 有 `--fact` 回退读事实详情），`declare` 是写 verb。守卫锁定“六个原生 + reviews + declare”的集合；新增读 verb 会失败，需显式决定是否扩工具（[05 §6.11 U5](05-tool-contracts.md) 建议若扩优先 `saker_intents`，本轮未做）。
2. **`wake` 的“不分页”是“无分页参数”**：`saker_wake` 没有 `limit`/`cursor`，Skill 写 `wake 不分页` 与 schema 一致；但它的 trailer `has_more`/`next_cursor` 来自 focus 段的服务端分页（描述已写明，focus 被截断时 cursor 清空）。如果将来让 wake 自己分页，需要同时改 schema、描述、Skill 与快照。
3. **`focus`/`readiness` 的 `intent` 在 schema 里可选，但 CLI 需要 `--intent` 或 `SAKER_SELF`**：执行者会话的 per-turn 环境带 `SAKER_SELF`（`internal/aopexec/sessionenv.go`）；指挥官会话没有意图，`SAKER_SELF` 为空，省略 intent 调用会得到 CLI 的明确用法错误（`--intent 必填（或设置 SAKER_SELF）`），不会被当成空结果。`wake` 的描述写了“无 SAKER_SELF 时给跳过提示”，`focus`/`readiness` 的描述只说“省略时用当前会话意图（SAKER_SELF）”，没有写明缺省会报错。这是文案精确度问题，不是 schema/flag 漂移；是否要求 `focus`/`readiness` 显式传 intent 或补充错误说明，留给 lead 决定。
4. **facts 详情窗口的条件约束**：`doc_offset/doc_limit/evidence_offset/evidence_limit` 只在恰好一个 `ids` 时有效，JSON schema 无法表达；harness 在调用 CLI 前拒绝，CLI 也拒绝（`TestCLIFactsDetailPagingFlagsNeedOneID`）。两侧行为一致，但契约一部分靠文字与运行时校验，不靠 schema。
5. **参数值形状只部分交叉校验**：已校验 `focus.layer` 枚举、`ids` 逗号串、`since` uint64；其余标量只是各自测试。没有共享的 codec/类型生成。
6. **记录字段未整体进快照**：快照含 trailer 与 facts 详情协议名，但不含 board/focus/changes/readiness/wake 的逐字段记录布局；这些由 Saker CLI 测试（`cli_test.go` 等）与描述中的通用格式承诺约束。若要让“每行记录字段”也成为跨仓契约，需要把各 verb 的记录字段表也纳入快照。
7. **错误文本与环境约定**：`SAKER_BIN` 等变量名、错误文案（“没有 Saker 只读环境”“参数无效”“仅 Saker 会话可用”）是两侧手写；`exec_test.go` 与 `p4_readtools_e2e_test.go` 覆盖行为，但没有结构化 parity。`SAKER_BIN` 显式覆盖时 native 与 shell 可能指向不同 CLI 的历史注意项见 [05 §6.11 U5](05-tool-contracts.md#611-p4-后续闭环验收状态审计发现与决策2026-12-14)。
8. **Skill 文案重复是有意保留**：trailer 规则与 `$SAKER_BIN`/`$SAKER_BATTLE` 兜底在 Skill 与工具描述/API 之间重复；没有原生工具的会话仍需要，本轮不删除，只用 parity 做来源校验（字段、规则句、fallback verb 列表）。Skill 中的 API 路由清单未逐条纳入校验。
9. **layered `saker_help` 不在 full 快照内**：`SAKER_READ_HELP=layered` 下 `saker_facts` 用短常驻描述并追加 `saker_help`（topic enum 六 verb，返回 full 描述同源文本）；`TestReadContractHelpMirrorsFullDescriptions` 校验 help 返回文本 == full 描述、只有 facts 常驻描述变短、schema 不变；help 任务自己的测试另覆盖短描述诚实语义、非法 topic 与本地不调 CLI。本 parity 只保证 full 快照不被其改变、默认 Skill/prompt 不宣传 `saker_help`、eval 可以引用它。若 layered 将来成为默认，需要新增 layered 基线快照与跨仓检查。2026-12-15 的短常驻修订（自动装页 + help 边界入口，1,272 B）只改 layered 的短描述与 help 描述，full 快照与上述 parity 基线未变；7 题边界 A/B 结果见 [05 §6.13](05-tool-contracts.md#613-p5-后续短常驻修订与-7-题边界-ab2026-12-15)，n=10 复验见 [05 §6.14](05-tool-contracts.md#614-p5-后续-n10-复验2026-12-15-晚)，blocked 题面收紧复验见 [05 §6.15](05-tool-contracts.md#615-blocked-题面收紧复验2026-12-15-晚)。
10. **评估扫描的例外与规则**：`saker_bin` 是 `p4_real_eval_test.go` 中识别 `$SAKER_BIN` bash 兜底的字符串启发式，`saker_tools` 是 P5 评估记录工具清单的字段名，二者都不是工具名，明确允许；以已注册工具名、`saker_help` 或 `saker_tools` 加 `_` 开头的指标字段（`saker_facts_paged`、`saker_help_topics` 等）也允许。Go 评估文件按 AST 只扫描字符串字面量并跳过 struct tag（`json:"saker_facts_paged"`）与注释；`eval/**/results/` 视为评估产物不扫描。其它小写 `saker_*` 标识符会被当作工具名引用报错，需要改名或扩展有注释的例外清单。`eval/read-help` 定稿后扫描源为 27 个；以后新增评估文件时数量会变，以测试日志为准。
11. **文档不机器校验**：`docs/01/04/05` 描述当前行为/历史验证；`docs/05` 提到未建候选 `saker_intents` 与旧数字。描述字节/SHA 的当前基线以本文件第 7 节与快照为准；`docs/05` 的 7,699 B 与当前实测一致。
12. **既有产品读契约缺口未在本轮修复**：`readiness` 无分页/游标、`board` 只有 top-20/计数、`wake` 任一段截断会清空 focus 的 `next_cursor`、`facts` 列表 summary 裁剪无独立信号等（[05 §6.11 审计发现](05-tool-contracts.md)）；本任务只做来源盘点与 parity 守卫，不改变这些行为。

## 7. 基线（full 模式，2026-12-14）

快照：`cyber-harness/exts/sakerread/testdata/read-contract.json`，15,470 B，SHA-256 `16b0d33f856fb1145b38aebb0dc33123d9450a03fe16fddf6135598e9eb46353`，`schema=saker-read-contract/1`，`mode=full`。

| 工具 | verb | 描述字节 | 描述 SHA-256 | CLI flags（快照/CLI 一致） | 分页能力 |
| --- | --- | ---: | --- | --- | --- |
| `saker_board` | board | 831 | `eac922b5f1be5b24445efce55331bd08cfced3684351a89df4e45789aabb51a1` | （无） | 无 limit/cursor，不分页 |
| `saker_wake` | wake | 1258 | `7d30a77207b04fd322cbf734e6d94710bcf94012d9e1d6e0fc84f20f8a1d3deb` | `--intent` | 无 limit/cursor；trailer 游标来自 focus 段 |
| `saker_focus` | focus | 1127 | `9e00c68458981b2468ed9bb067891431d1b37c6d58ea2ac6daa2cf72509a0bd5` | `--intent --layer --limit --cursor` | 分页 |
| `saker_facts` | facts | 2556 | `597024f15e70cbe60ffb2ffec1ba09a00200f861c96f2038747e164e15665bb7` | `--ids --q --kind --intent --limit --cursor --doc-offset --doc-limit --evidence-offset --evidence-limit` | 列表分页；单 id 详情窗口四个 |
| `saker_changes` | changes | 1080 | `c00b8acec505042ff74db583a082c29d2ccafd8e202e914cd376a6e60a24bf98` | `--since --limit --cursor` | 分页 |
| `saker_readiness` | readiness | 847 | `c40d5ca2ab0917b299727a8d14df3a21e9b28865b9b13e6eb0e2ca9e5530f067` | `--intent` | 无 limit/cursor，不分页 |

合计描述 7,699 B。公共连接 flag：`--base`、`--token`、`--project`（`newCLIFlags`，不进入模型 schema）。trailer 字段顺序：`truncated`、`dropped`、`has_more`、`next_cursor`。
