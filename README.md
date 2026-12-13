<div align="center">

# Saker

**围绕证据账本驱动的多 Agent 自主渗透测试平台**

写清起点、终点与授权红线，由指挥官与多路执行者按现场自主推进；<br/>
每条结论沿原始证据可回溯，全程支持会话交接、浏览器接管、工具审批与报告交付。

Go 1.26+ · React · SQLite · AGPL-3.0

[为什么用 Saker](#为什么用-saker) · [工作方式](#工作方式) · [界面一览](#界面一览) · [快速开始](#快速开始) · [架构与能力](#架构与能力) · [深入阅读](#深入阅读)

</div>

> **0.x 阶段说明**：当前仍处于 0.x 活跃演进期，接口与账本格式可能调整。升级前请备份 `data/` 并查阅[兼容与验证边界](docs/01-architecture.md#9-兼容与验证边界)。

---

## 为什么用 Saker

传统自动化扫描依赖预编排流水线，目标架构稍有偏离便难以深入；而单会话对话式 Agent 在长链路对抗中容易上下文漂移、重复试错，甚至产出缺乏实证支撑的结论。

Saker 围绕「可验证的渗透过程」重新设计平台内核：

### 1. 证据驱动的同级决策，不预设固定剧本
操作员只需用纯文本写清三份项目文档：**起点**（已知资产与入口）、**终点**（可判真假的验收标准）与**内置约束**（授权范围与红线）。**指挥官**与**执行者**作为同级决策模型协同作业——指挥官结合文档与账本规划可独立验收的意图，多路执行者在真实目标上并行开展侦察、验证与利用，同伴间直接通信共享发现，并可将新突破口自主登记与派发为下一步意图。未走通的死路同样携带原件落账，避免跨轮次重复试探。

### 2. 账本即真值：版本化事实、原件溯源与覆盖回执
每条结论以版本化**事实**写入项目 SQLite 账本，记录稳定 ID、断言形态（观察 / 泛化 / 推断）、作用域、条件向量与原始证据（请求响应、命令输出、截图等）。缺乏原始证据的判断只作**线索**留存，既不能作为目标验收依据，也不会混入最终报告。目标支持声明**覆盖范围**与**验收清单**，已测项、缺证项与覆盖盲区全程可量化核对；报告生成时逐条校验来源事实版本与证据完整性，每项结论均可沿引用直达原件。

### 3. 面向长时实战的可恢复性与人工协同
渗透测试往往跨越数小时乃至多轮中断。Saker 在控制面层内置看门狗对账与宿主会话接续，进程重启后自动收敛现场；模型上下文逼近上限时，借助版本化项目笔记与意图交接快照完成无损切换。面对 MFA、验证码或复杂鉴权流程，操作员可在「访问与交接」直接将已登录的浏览器会话（CDP）移交执行者并在用后收回；高危工具调用前可挂接 `JEV`、`LLM`、混合裁判或人工审批，在不牺牲自主推进效率的前提下守住操作边界。

---

## 工作方式

项目内只流动三种核心实体：

| 实体 | 含义 |
| --- | --- |
| **意图** | 一项可独立验收的工作；显式派发后才开始运行 |
| **事实** | 带稳定 ID、断言版本与原始证据引用的结论 |
| **线索** | 尚待进一步验证的观察、推断或死路记录 |

```mermaid
flowchart LR
    Doc["起点 · 终点 · 内置约束"] --> Cmd["指挥官"]
    Cmd -->|"登记 / 派发 / 改写 / 停放"| Intent["意图"]
    Intent -->|"并发运行"| Exec["多路执行者 · harness"]
    Exec -->|"自主登记 / 派发下一步"| Intent
    Exec -->|"提交带原件的断言"| Fact["事实 & 证据账本"]
    Fact -->|"成为下一步前提"| Cmd
    Fact -->|"自动镜像"| Vuln["漏洞库"]
    Fact -->|"快照校验"| Report["渗透测试报告"]
    Op["操作员"] -.->|"图谱监督 · 对话 · 浏览器交接 · 工具审批"| Exec
    Op -.->|"持续指令 · 复核 · 验收"| Cmd
```

指挥官每轮读取三份项目文档的原文、账本与未决事项；执行者仅读取内置约束原文与当前意图的验收标准。新落账的事实随即成为后续意图的挂载前提，形成 **意图 → 运行 → 事实 → 新意图** 的演进闭环。

### 一场测试的推进节奏

1. **划定边界**：新建项目，写清起点、终点与内置约束（按需补充目标覆盖范围或验收清单）。
2. **并行推进**：启动项目，指挥官与多路执行者自主开展侦察、验证与利用。
3. **按需介入**：在图谱审视推进链路，在通信页发送定向消息或持续指令，需要登录态时移交浏览器，高危调用按策略审批。
4. **归类与交付**：在漏洞库用处置标签筛选、批量归类并导出清单；按需发起独立核验；生成可溯源至原件的渗透测试报告，整个项目可导出为 `.sakerproj` 归档迁移。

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
| **工具审批** | 支持 `none` / `jev` / `llm` / `hybrid` 策略与 `auto` / `safe` / `shadow` 模式，可在设置页直接配置并热重启本机宿主，详见[架构文档 §10](docs/01-architecture.md#10-工具审批) |
| **可靠性与恢复** | 启动对账、静默超时提醒与取消、评估停手线、依赖级恢复限流；离线异常交接可用 `cmd/saker-repair` 幂等补写 |
| **工具 API 网关** | 设置页统一配置上游地址、代理与凭据，离线校验后生效，凭据脱敏回显 |
| **数据组织** | 默认实例目录 `data/` 集中存放项目账本、证据、`vulns/vulns.json` 与控制台令牌，便于整体备份与权限收紧 |

---

## 开发与检查

修改前端界面需要 **Node.js 24+** 与 **pnpm**，在仓库根目录重建嵌入产物后再构建 Go 控制面。`pnpm build` 产出两个页面——项目控制台（`/p/<id>/`）与只读的作战大屏（`/p/<id>/wall`，源码在 `web/wall/`）——都写入 `internal/web/static`。大屏支持 OPS、SPIDER、NEURAL 和 ION，按 T 切换主题。页面行为与验收方法见[作战大屏](HANDOVER.md)。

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
| `web/` | React + TypeScript 控制台源码、作战大屏（`web/wall/`）及共享 UI / 主题包 |
| `scripts/` | 宿主构建、本地门禁、数据竞争检测、协议同步与离线验收脚本 |
| `docs/` | 架构文档、关键机制详解与合成界面截图 |

</details>

---

## 深入阅读

- [核心架构文档](docs/01-architecture.md) — 系统边界、意图长链路、账本、漏洞库、覆盖与盲区、工具审批
- [关键机制详解](docs/02-key-mechanisms.md) — SQLite 事务、证据归属、IOA 通信投影、会话交接与离线修复
- [设计取向与协作底线](AGENTS.md) — 为什么平台不替模型做准入、不设静态剧本
- [贡献指南](CONTRIBUTING.md) · [安全策略](SECURITY.md)

### harness 调研

- [cyber-harness 上游能力全景与 Saker 接入核对](docs/04-harness-design.md) — 版本差异、全部扩展、子会话、Router、上下文与协议
- [上游逐目录清单（CSV）](docs/data/harness-upstream-9b0d42a6.csv) — 对照本地分叉及安装文件对应的源码

---

## 授权边界与许可

- **仅限授权测试**：Saker 只应用于你拥有或已取得明确书面授权的目标。未授权访问及越权测试不在本项目支持范围内；安全部署基线与威胁模型请务必阅读[安全策略](SECURITY.md)。
- **开源许可**：本项目以 [AGPL-3.0](LICENSE) 发布；第三方组件与来源说明见 [NOTICE](NOTICE)。
