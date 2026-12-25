<div align="center">

# Saker

**面向授权渗透测试与安全评估的通用多 Agent 平台**

指挥官与执行者围绕同一份任务文档并行工作。账本保留测试证据、版本与决策依据，让测试结果可复核，也能从结论回查原件。

[快速开始](#快速开始) · [设计理念](#设计理念) · [工作方式](#工作方式) · [核心流程](#核心流程) · [如何核对判断](#如何核对判断) · [界面一览](#界面一览) · [深入阅读](#深入阅读)

Go 1.26+ · React · SQLite · AGPL-3.0

[![TSecBench 智能体评测结果](https://tsecbench.zc.tencent.com/api/v1/public-results/agent/76857/51337acc2da69723484df50e/plate.svg)](https://tsecbench.zc.tencent.com/verify/agent/76857/51337acc2da69723484df50e)

</div>

> **0.x 活跃开发中。** 接口和账本格式可能调整。升级前请备份 `data/` 并查阅[兼容与验证边界](docs/01-architecture.md#9-兼容与验证边界)。
>
> 目前独立开发，架构仍在探索和重构中。欢迎提交 PR，也希望找到志同道合的伙伴，一起探索、共同完善 Saker。

## 设计理念

Saker 采用**模型无关架构**（Model-Agnostic Architecture），为不同模型提供稳定的工作与协作环境。意图、事实和线索构成共同语言，项目账本保存证据与版本。模型可以在这个环境中独立判断、自主分工、相互核对。

**让系统能力随模型演进而提升**，是 Saker 的长期目标。我们将模型接入与核心协作机制分开，让用户能够平滑地切换到新模型。平台避免把某一代模型的局限写进协作流程，这样，无论是接入新模型还是升级现有模型，都能在原有框架下充分发挥模型的新能力。

- **平台降低理解现场的成本。** 提供来源、时间、版本、原件和运行结果，标明材料缺失与展示范围，让人和模型能核对变化，在中断后继续工作。
- **人和模型保留独立判断。** 读者可以质疑已有解释，比较不同来源，结合适用条件决定是否采信。参考路线和既往经验为判断提供依据，具体选择留给当前参与者。

一个执行者记录现象，同伴发现遗漏的条件，指挥官据此修正全局判断。这样的协作让团队有机会发现单个会话忽略的问题，也是 Saker 希望从分工与纠错中涌现的**集体智能**。

## 工作方式

操作员写一份**任务文档**（范围、已知条件、目标与验收口径自然写在一起）和一份**内置约束**。指挥官与执行者每轮读取同一份原文，各自判断目标是否达成；执行者另收到本轮意图及其验收标准。默认并发为 3，设置页标出推荐最低并发，避免独立测试分支被压成串行。

### 一块共享黑板，三种核心实体

项目账本是协作的共享黑板。打开一个进行中的项目，可以从三个问题读起。

| 想知道什么 | 看什么 | 记录了什么 |
| --- | --- | --- |
| 准备做什么，为什么值得做？ | **意图** | 目标、来由、验收标准与适用约束。登记后经显式派发才开始运行；意图可以归属到上级意图，表达阶段性目标，父子只是组织关系，不改变验收标准或事实依赖。 |
| 现有材料支持什么？ | **事实** | 有依据的观察或断言，可按稳定 ID、断言版本和证据引用追溯。 |
| 还有什么需要核实？ | **线索** | 待核实的观察、推断或疑问。没有原始证据的观察只作线索。 |

三者没有固定的转化顺序。一条线索可以长期保留，已有事实可以支持多个意图。是否另立意图，由模型结合现场判断。

### 两种判断职责，同级决策

```mermaid
flowchart TB
    O["操作员 · 项目文档与验收标准"] --> C["指挥官 · 全局判断"]
    C <-->|"全局判断与计划调整"| L[("项目账本 · 意图、事实、线索")]
    subgraph F["执行者 · 现场判断"]
        A["执行者甲"] <-->|"直接协调"| B["执行者乙"]
    end
    L <-->|"查阅依据、提交观察"| A
    L <-->|"查阅依据、提交观察"| B
```

**指挥官承担全局判断。** 对照项目目标、账本和未决问题，判断验收依据是否充分、不同意图之间是否存在分歧，以及哪些计划值得调整。

**执行者承担现场判断。** 可以沿用参考路线、做出调整、换路或上报，也可以登记待派发意图，并直接派发自己或同伴看到的下一步。执行者按现场需要分工。共用账号、会话或彼此依赖时，相关执行者直接协调、共享证据。独立意图可以由一人完成，并发上限只表示容量。

这不是两套常驻运行循环：只有指挥官有常驻调度循环，执行者是按次启动、结束即结算的 run；派发权由指挥官、操作员和执行者共享，并发槽先到先得。两边没有固定的轮次比例。我们希望同一套分工也适用于不同模型的组合。当前指挥官、执行者和复核共用模型连接，模型路由与回退由网关管理。

## 核心流程

![项目从创建、运行到导入恢复的三条状态链](docs/images/project-states.svg)

- **项目暂停后**，先核对暂停原因。操作员的暂停决定在重启后保留。
- **运行结束后**，查看对应意图的结算结果。等待回执、停放和完成各有含义，意图完成也不直接代表项目目标达成。
- **导入项目后**，先核对缺失清单、关键版本和原件。服务端生成包、浏览器保存文件、项目可恢复需要分别确认。

[查看完整状态图与验证范围](docs/09-state-models.md) · [处理保存中断、重启和项目迁移](docs/07-project-recovery.md)

## 如何核对判断

> 平台可以减少信息的表达成本，但不能增加信息原本不具备的确定性。

**账本能回答谁在何时依据什么作出了声明。声明本身是否成立，仍要看证据。**

假设执行者记录了「同一份文档连续两次导入失败」，并保留了两次操作的原始输出。「可能是文件格式不兼容」是一条线索。即使三位接班者都在笔记里认可这个解释，支持它的材料仍然只有最初那两次观察。

后来，同伴在新版软件里成功导入了同一份文档。这条新观察让人有理由重新审视「格式不兼容」的解释。旧版里的两次失败仍然是事实，失败的原因仍然待查。

| 核对的问题 | 在 Saker 里可以查什么 |
| --- | --- |
| 原件到底证明了什么？ | 对照断言、适用范围、观察条件和原件，区分直接观察、泛化和推断。 |
| 多份记录是否来自同一份材料？ | 沿图谱回查来源，比较事实的共同引用。多次转述不会增加独立证据。 |
| 当时和现在的依据有何不同？ | 分别核对意图登记时引用的版本、某次运行采用的版本和当前版本。观察时间、生效时间和入账时间各有含义。 |
| 分歧出在哪里？ | 并排查看不同观察的条件、原件和核验记录。新材料可能反驳结论，也可能只削弱原来的解释。 |

图谱展示已记录的引用、依赖和产出关系。知道某次运行读过一条记录，还不足以断定它产出的每条事实都依赖这条记录。详见[一份账本，三种读法](docs/01-architecture.md#31-一份账本三种读法)。

### 会话结束以后

- **交接保留当时的依据。** 接班者沿用原意图和已保存的进展，按需回查原件与版本。笔记可以保留作者的判断和未决问题，关键结果回到账本。
- **经验保留适用条件。** 执行者可以把值得复用的经验整理为打法。战场知识保留内容版本、来源和确认回执。读者可以检查来源后来是否更正或撤回，再判断这次是否适用。
- **交付保留可核对的记录。** 操作员可以查看覆盖盲区，按需发起独立核验，沿报告引用回查来源事实与证据。线索不能充当目标达成的证据。

### 怎样判断平台有没有进步

面对同一份项目记录，不同模型能否分清旧版和当前版、未展示和不存在、观察结果和原因推断？换过会话以后，接班者能否发现前提已经变化，又能保留仍有依据的结论？

这些问题可以拿相同材料反复验证。[工具契约实验](docs/05-tool-contracts.md)关注模型能否取得所需内容，[阅读实验](docs/06-reading-context.md)关注模型如何理解收到的材料。合成材料上的结果只说明相应场景的表现。换用更强的模型能带来多大收益，仍要通过实际对照来判断。

---

## 界面一览

> 以下截图均由[离线验收脚本](scripts/acceptance/console-gallery.cjs)基于合成数据按统一尺寸（1440×900）生成，不含真实目标信息。

<table>
  <tr>
    <td width="50%" align="center">
      <img src="docs/images/console-graph.png" alt="事实意图图谱" width="100%" /><br/>
      <sub><b>事实意图图谱</b> · 按跳展开多路意图、事实、漏洞与目标链路</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/images/console-overview.png" alt="项目概览" width="100%" /><br/>
      <sub><b>项目概览</b> · 目标验收进度、阻塞原因与指挥官下发入口</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="docs/images/console-runs.png" alt="运行记录与事件流" width="100%" /><br/>
      <sub><b>运行监督</b> · 并发运行分组、事件流、用量与异常诊断</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/images/console-vulns.png" alt="漏洞库" width="100%" /><br/>
      <sub><b>漏洞库</b> · 声明即入库、9 种处置标签筛选、批量改标与导出</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="docs/images/console-reports.png" alt="渗透测试报告" width="100%" /><br/>
      <sub><b>渗透测试报告</b> · 生成前预检、版本与原件校验及变更过期提示</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/images/console-fleet.png" alt="全局态势" width="100%" /><br/>
      <sub><b>全局态势</b> · 跨项目运行时间线、节点健康与失败定位</sub>
    </td>
  </tr>
</table>

### 控制台入口速览

| 需要查看 / 操作的内容 | 控制台入口 |
| --- | --- |
| 全局态势、多项目管理、世界知识、POC 库与全局设置 | 左侧全局控制台（态势 / 项目 / 世界知识 / POC 库 / 设置） |
| 意图与事实的演进图谱、前提与产出关系 | 项目页 → **图谱** |
| 目标验收进度、覆盖盲区与待派发意图 | 项目页 → **状态** |
| 单次运行事件流、并发执行者与外部动作 | 项目页 → **运行** |
| 定向消息、人工操作请求与持续指令 | 项目页 → **通信** |
| 托管 / 外部 CDP 浏览器登录态移交 | 项目页 → **访问与交接** |
| 漏洞分类标签与导出、原始证据、HTTP 流量与资产 | 项目页 → **证据**（页内「全局漏洞库」打开跨项目视图） |
| 独立核验、报告生成、快照预览与下载 | 项目页 → **报告** |

---

## 快速开始

### 环境要求

- **Go 1.26+** 与 **Git**（仓库已内嵌编译好的前端产物，构建控制面不需要 Node.js）
- 执行宿主（`cyber-harness` 与 `cyber-scan`）维护在独立的 `saker/fixes` fork，按下方步骤拉取并构建即可

### Linux / WSL

```bash
# 1. 构建控制面
go build -o bin/saker ./cmd/saker

# 2. 获取并构建执行宿主（已有 .build/harness-src 时可跳过 clone）
git clone --branch saker/fixes https://github.com/kksty/cyber-harness.git .build/harness-src
HARNESS_DIR=.build/harness-src ./scripts/build-harness.sh

# 3. 启动（默认监听 127.0.0.1:8080，数据保存在 ./data）
./bin/saker --harness ./bin/cyber-harness --scan ./bin/cyber-scan --data ./data
```

### Windows PowerShell

```powershell
# 1. 构建控制面
go build -o .\bin\saker.exe .\cmd\saker

# 2. 获取并构建执行宿主（已有 .build\harness-src 时可跳过 clone）
git clone --branch saker/fixes https://github.com/kksty/cyber-harness.git .build\harness-src
.\scripts\build-harness.ps1 -HarnessDir .build\harness-src

# 3. 启动
.\bin\saker.exe --harness .\bin\cyber-harness.exe --scan .\bin\cyber-scan.exe --data .\data
```

> Linux 下也可用 `make harness` / `make run`。启动后访问 `http://127.0.0.1:8080`，使用 `<data>/console.token` 登录控制台。

<details>
<summary>常用启动参数与健康检查</summary>

| 参数 | 说明 |
| --- | --- |
| `--addr` | 控制面监听地址，默认 `127.0.0.1:8080` |
| `--data` | 实例数据目录，默认 `./data`（含账本、证据、漏洞库与 `console.token`） |
| `--harness` / `--scan` | `cyber-harness` Hub 与 `cyber-scan` 节点路径；省略时自动在同目录与 `PATH` 查找 |
| `--host-addr` | 本机 Hub 监听地址，默认 `127.0.0.1:18766` |
| `--console-token-file` | 从数据目录外的文件读取令牌，便于对执行者隔离令牌文件 |
| `--max-runs` / `--max-workers` | 单项目 / 实例级并发运行上限 |
| `--require-host-ready` | 本机宿主未就绪时直接退出（默认降级启动：控制台与 API 可用，不派发） |

健康检查：

```bash
./bin/saker --version
curl --fail --silent --show-error http://127.0.0.1:8080/healthz
```

</details>

---

## 架构与能力

```mermaid
flowchart LR
    Operator["操作员"] --> Console["Web 控制台 · React"]
    Console -->|"HTTP API · SSE"| Server["Go 控制面 · cmd/saker"]
    Server <-->|"状态与事实版本"| Ledger[("项目账本 · SQLite")]
    Server <-->|"原件与会话材料"| Workspace[("项目工作区")]
    Server <-->|"跨项目漏洞镜像"| VulnLib[("实例漏洞库 · JSON")]
    Server <-->|"会话与运行事件"| Host["harness 宿主 · Hub / scan"]
```

| 能力模块 | 实现要点 |
| --- | --- |
| **执行工具链** | 资产侦察、指纹与目录发现、漏洞与 PoC 验证、浏览器交互、终端命令、HTTP 流量捕获，由 harness Hub / scan 节点提供 |
| **代码审计** | 与渗透测试共用 AOP 会话：用内置「代码审计」场景写任务文档，执行者通过宿主 `bash` 使用宿主机 PATH 中准备好的 `rg`、`ast-grep`、`osv-scanner` 等工具。工具由操作员在运行节点宿主机安装；Saker 不附带 `cyber-audit`，也没有独立 audit 节点。事实契约支持 `source/file/commit` 断言与 `repo/file/commit` 作用域，差异见[架构文档 §7](docs/01-architecture.md#7-宿主与模型) |
| **工具审批** | 支持 `none` / `jev` / `llm` / `hybrid` 策略与 `auto` / `safe` / `shadow` 模式，可在设置页直接配置并热重启本机宿主，详见[架构文档 §10](docs/01-architecture.md#10-工具审批) |
| **可靠性与恢复** | 启动对账、静默超时提醒与取消、评估停手线、依赖级恢复限流；离线异常交接可用 `cmd/saker-repair` 幂等补写 |
| **工具 API 网关** | 设置页统一配置上游地址、代理与凭据，离线校验后生效，凭据脱敏回显 |
| **数据组织** | 默认实例目录 `data/` 集中存放项目账本、证据、`vulns/vulns.json` 与控制台令牌，便于整体备份与权限收紧 |

**代码审计工具准备（宿主机）**：工具需安装在执行节点所在宿主机，并位于 harness 进程的 PATH。Kali 上 `sudo apt install ripgrep` 即提供 `rg`；`ast-grep`、`osv-scanner` 若发行版没有对应包，按其官方方式安装到 `/usr/local/bin` 或 `~/.local/bin` 等 PATH 目录。由 systemd 启动时要确认服务 PATH 包含安装目录；执行者先用 `command -v rg ast-grep osv-scanner` 验证。Saker 不会自动安装工具，也不要求把它们加入 scan 的 native tool 面。

---

## 开发与检查

修改前端界面需要 **Node.js 24+** 与 **pnpm**，在仓库根目录重建嵌入产物后再构建 Go 控制面。`pnpm build` 产出两个页面——项目控制台（`/p/<id>/`）与只读的态势大屏（`/p/<id>/wall`，源码在 `web/wall/`）——都写入 `internal/web/static`。大屏支持 OPS、SPIDER、NEURAL 和 ION，按 T 切换主题。页面行为与验收方法见[态势大屏](web/wall/README.md)。

```bash
pnpm install --frozen-lockfile
pnpm typecheck
pnpm test
pnpm build
```

本地全量门禁（Go 构建 / vet / 测试、前端检查与嵌入产物新鲜度、文档链接校验、vendored 协议漂移检查与构建清单）：

```bash
./scripts/gate.sh          # Linux / WSL / macOS（等价 make gate）
pwsh -File scripts/gate.ps1 # Windows PowerShell
```

仅修改 Markdown 时，运行 `node scripts/check-docs.mjs` 检查本地链接与标题锚点。完整流程见[贡献指南](CONTRIBUTING.md#开发环境与检查)。

### 构建清单

本地门禁生成 `.build/build-manifest.json`，记录源码及依赖版本、AOP/IOA 协议指纹、工具链与二进制摘要，用于核对构建产物来源，且不会写入任何 API key。也可通过 `make manifest` 单独生成。

<details>
<summary>仓库目录一览</summary>

| 路径 | 说明 |
| --- | --- |
| `cmd/` | 控制面（`saker`）、离线修复（`saker-repair`）、门禁（`saker-gate`）与辅助工具入口 |
| `internal/` | 服务端核心实现：API、账本、覆盖投影、漏洞库、宿主桥接、独立核验与报告 |
| `web/` | React + TypeScript 控制台源码、态势大屏（`web/wall/`）及共享 UI / 主题包 |
| `scripts/` | 宿主构建、本地门禁、数据竞争检测、协议同步与离线验收脚本 |
| `docs/` | 架构文档、关键机制详解与合成界面截图 |

</details>

---

## 深入阅读

- [系统模块图与按模块排错指南](docs/10-module-map.md) — 全部模块、已知边界、按模块排查路线与防复发规则
- [核心架构文档](docs/01-architecture.md) — 系统边界、意图长链路、账本、漏洞库、覆盖与盲区、工具审批
- [关键机制详解](docs/02-key-mechanisms.md) — SQLite 事务、证据归属、IOA 通信投影、会话交接与离线修复
- [设计取向与协作底线](AGENTS.md) — 为什么平台不替模型做准入、不设静态剧本
- [贡献指南](CONTRIBUTING.md) · [安全策略](SECURITY.md)

### 实验与验证

- [有限状态验证](docs/09-state-models.md#5-如何复验) — 检查中断、重放、版本漂移和回执丢失，复验可达状态与反例
- [05 · 工具契约](docs/05-tool-contracts.md) — 记录模型实际收到的工具结果，比较读取成本和正确性
- [06 · 信息组织与理解成本](docs/06-reading-context.md) — 用文档更正、材料缺失和时间顺序检验理解偏差
- [独立评估套件](eval/README.md) — 合成材料、评分规则与复现方法
- [08 · 读取契约](docs/08-read-contract.md) — 对照字段来源、版本和显示范围
- [受监督试用的观察项与停止线](docs/05-tool-contracts.md#6247-试用门槛观察与停止线09-决策的详细依据) — 旧实验结果的适用范围及仍未验证的能力

### harness 调研

- [cyber-harness 上游能力全景与 Saker 接入核对](docs/04-harness-design.md) — 版本差异、全部扩展、子会话、Router、上下文与协议
- [上游逐目录清单（CSV）](docs/data/harness-upstream-9b0d42a6.csv) — 对照本地分叉及安装文件对应的源码

---

## 致谢

感谢[链式反应（ChainReactors）](https://github.com/chainreactors/)团队持续开源执行宿主与安全研究基础设施。Saker 的宿主接入、会话与工具协作能力建立在 [cyber-harness](https://github.com/chainreactors/cyber-harness) 及其生态项目之上。

---

## 授权边界与许可

- **仅限授权测试**：Saker 只应用于你拥有或已取得明确书面授权的目标。未授权访问及越权测试不在本项目支持范围内；安全部署基线与威胁模型请务必阅读[安全策略](SECURITY.md)。
- **开源许可**：本项目以 [AGPL-3.0](LICENSE) 发布；第三方组件与来源说明见 [NOTICE](NOTICE)。
