# 项目保存与恢复

项目设置、意图结算、项目包分别有自己的回执。遇到页面中断，先确认操作对应的项目 ID、运行 ID 或包名，再判断可否重试。[状态图与验证模型](09-state-models.md)列出了中断位置。

## 1. 项目设置

项目并发上限、轮次超时和自动证据上限在同一次保存中共同校验、一次写入。只提交一项会保留其它项。

| 返回结果 | 已知结果与处理 |
| --- | --- |
| 成功 | 重新打开项目，核对保存值及继承后的有效值 |
| 400 | 参数校验失败，改正后再提交 |
| 404 | 找不到项目，返回列表确认 ID |
| 409 `project_busy` | 项目正忙，确认其他操作结束后再保存 |
| 500 `project_settings_write_failed` | 本次字段都未写入，页面保留草稿。检查数据目录后再试 |
| 请求超时或页面断开 | 结果未知。先重新读取，避免覆盖另一标签页的修改 |

`max_runs` 为 `null`、`round_timeout` 为空字符串、`auto_evidence_limit` 为 `null` 时继承实例默认（分别为 `-max-runs`、`-round-timeout`、`-max-evidence`）。`max_runs` 为数字 `0`、`round_timeout` 为字符串 `"0"` 时不限；`auto_evidence_limit` 为数字 `0` 时不自动登记，正整数 `N` 表示每 run 最多额外登记 `N` 份，负数或非整数会被拒绝。`GET /api/projects` 顶层的 `max_evidence` 是实例默认；各项目的 `auto_evidence_limit` 是覆盖值（继承时为 `null`），`auto_evidence_limit_effective` 与 `auto_evidence_limit_source` 给出有效值及来源（`project` 或 `instance`）。关闭页面前自行保存草稿，不能依赖跨标签页冲突检测或自动恢复。

## 2. 重启与迟到的回执

- 项目仍暂停时先看原因。手动暂停会保留。仅因重启暂停且对账成功的项目可自动继续。对账失败时，记录页面给出的环节与 ID，排除原因后用「继续」重新对账。
- 运行结果和意图结算分开保存。若前者已写入、后者失败，可按已保存的结果补齐结算。同一运行的重复完成回执不能改写首次终态。已停放的意图要显式重开。
- 等待条件可在运行结束前或结束后满足。外部结果未知时先查原件与回执，不能从断线推出操作已失败或可以安全重复。
- 看到缺失原件、断言版本不同或结果相互矛盾时，保留原项目与包，记下对应 ID 和版本，暂停依赖这条记录的判断。

## 3. 项目包

1. 从项目列表导出，记录包名、时间、格式版本和计数。展开「查看缺失原件清单」。清单按包内实际收录的文件核对，源目录中存在但未打包的原件也可能列入。
2. 在浏览器下载记录中确认文件实际保存。服务端生成包、浏览器请求下载、本地保存成功与恢复可用是四件事。项目包用于迁移单个项目，升级前仍需另行备份数据目录。
3. 在隔离的数据目录试导入，保留原项目。导入端检查格式、文件摘要、重复条目、账本计数和缺失清单。清单与实际内容不符的旧包也可能被拒绝。保留原包，从可核对的源项目重新导出，避免手改清单。
4. 成功导入的项目保持暂停。通常会跳转至项目页，回执由当前标签页按项目 ID 保存。浏览器禁止会话存储或额度不足时，回执只留在列表页。先记下缺失清单，再点「打开导入的项目」。
5. 对照原项目核对关键事实的断言版本、证据引用和原件内容，再决定是否继续。已声明的缺失可随包迁移。空清单仅覆盖账本可检查的原件，无法证明所有外部依赖都能恢复。

导入被拒时核对报错和项目列表。若响应丢失，先查列表是否已有新项目，避免重复提交。摘要核对能发现内容与清单的差异，无法证明包的来源可信。

## 4. 自动证据清单与补写

有效自动证据上限大于 0 的运行在结算时写 `runs/<runID>.auto-evidence.jsonl`；`run.ingest.auto_evidence` 保存摘要（`effective_limit`、`limit_source`、`manifest`、`manifest_error`、`counts`），`GET /api/runs/{id}/auto-evidence` 只读列出头行和逐文件处置。清单不含文件正文；声明与自动登记的 `evidence_id`、摘要与失败原因都在行内可核对。

- 没有清单文件时先看运行摘要与告警：`effective_limit` 为 0（未启用或项目设为 0）、升级前的运行，或 `manifest_error` 记录了写入失败。写入清单失败不会回滚已入账的证据，但会进入运行告警并在摘要中留下错误；修复 runs 目录权限或磁盘问题后，未完成的入账可用 `saker-repair --project <项目目录> --intent <意图 ID> --ingest --commit` 补写。
- 补写优先沿用该 run 已记录的有效上限与来源，不因之后修改项目设置而改变本 run 的额度；升级前没有有效值记录的 run 回退到项目 `auto_evidence_limit`，项目未覆盖时按 `0`（只登记显式声明）。补写不重复登记已有证据，同一 run 重试仍只额外登记到原上限，清单按最终 disposition 重写。
- 清单的 `counts` 与行处置一一对应：`declared`（显式声明，不占额度）、`auto_registered`、`duplicate_digest`、`omitted_limit`、`not_new`、`empty`、`non_regular`、`excluded_dir`、`excluded_file`、`error`。`excluded_dir` 不进入目录内部；显式声明若跨到兄弟目录，仍以 `declared` 行列出却不必在递归范围内。核对摘要、头行 `effective_limit`/`limit_source` 与 `counts` 是否和 `GET /api/runs/{id}` 的 `ingest.auto_evidence` 一致。

## 复核入口

[设置失败与重开](../cmd/saker/hub_settings_test.go) · [自动证据清单](../internal/ledger/auto_evidence_test.go) · [补写有效上限](../cmd/saker-repair/auto_evidence_test.go) · [导出与导入校验](../internal/bundle/project_receipt_test.go) · [浏览器隔离验收](../scripts/acceptance/projects-ui.cjs) · [运行与恢复](01-architecture.md#4-运行与恢复)
