import { useMemo } from 'react'
import {
  Activity,
  ChartNoAxesColumn,
  Clock3,
  Database,
  MessagesSquare,
  RefreshCw,
} from 'lucide-react'
import { Badge, Button, Callout, SkeletonCard, StatTile } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import {
  MESSAGE_OBSERVATION_NOTE,
  PHASE1_SCOPE_NOTE,
  ledgerRows,
  phase1View,
  usageNotes,
  usageRows,
  type DelayView,
  type NamedReading,
  type Reading,
  type UsageFieldView,
} from '@/lib/project-stats'

function ReadingText({ reading }: { reading: Reading }) {
  return (
    <span
      className="saker-nums font-mono"
      title={reading.exact !== reading.text ? `精确值：${reading.exact}` : undefined}
    >
      {reading.text}
    </span>
  )
}

function CountList({ title, items }: { title: string; items: NamedReading[] }) {
  return (
    <div className="min-w-0">
      <h3 className="text-[12px] font-semibold text-ink-2">{title}</h3>
      {items.length === 0 ? (
        <p className="mt-2 text-[12px] text-ink-3">暂无记录；不按 0 补全。</p>
      ) : (
        <dl className="mt-2 grid grid-cols-1 gap-x-4 gap-y-1 text-[12px] sm:grid-cols-2">
          {items.map((item) => (
            <div key={item.key} className="flex min-w-0 items-baseline justify-between gap-3 border-b border-hairline/70 py-1 last:border-b-0">
              <dt className="saker-break min-w-0 font-mono text-ink-3" title={item.key}>{item.key}</dt>
              <dd className="shrink-0 text-ink"><ReadingText reading={item.reading} /></dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  )
}

function DelayCard({ title, view, hint }: { title: string; view: DelayView; hint: string }) {
  const cells = [
    ['P50', view.p50],
    ['P90', view.p90],
    ['P99', view.p99],
    ['Max', view.max],
  ] as const
  return (
    <div className="min-w-0 rounded-lg border border-hairline bg-surface-2/30 px-3 py-2.5">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <h3 className="text-[12px] font-semibold text-ink-2">{title}</h3>
        <span className="text-[11px] text-ink-3">样本 {view.samples} 个</span>
        {!view.known && <Badge size="sm" variant="outline">无样本</Badge>}
      </div>
      <p className="mt-1 text-[11px] leading-relaxed text-ink-3">{hint}</p>
      <dl className="mt-2 grid grid-cols-2 gap-2 min-[420px]:grid-cols-4">
        {cells.map(([label, reading]) => (
          <div key={label} className="min-w-0">
            <dt className="text-[11px] text-ink-3">{label}</dt>
            <dd className="mt-0.5 text-[14px] font-semibold text-ink"><ReadingText reading={reading} /></dd>
          </div>
        ))}
      </dl>
      <p className="mt-2 text-[11px] leading-relaxed text-ink-3">{view.note}</p>
    </div>
  )
}

function ContextMetric({ label, reading, hint }: { label: string; reading: Reading; hint?: string }) {
  return (
    <div className="min-w-0 rounded-lg border border-hairline bg-surface-2/30 px-3 py-2">
      <div className="text-[11px] text-ink-3">{label}</div>
      <div className="mt-0.5 text-[16px] font-semibold text-ink"><ReadingText reading={reading} /></div>
      {hint && <div className="mt-0.5 text-[11px] text-ink-3">{hint}</div>}
    </div>
  )
}

const USAGE_HEADERS: Array<{ key: keyof UsageFieldView; label: string }> = [
  { key: 'runs', label: 'runs' },
  { key: 'calls', label: '调用' },
  { key: 'input', label: '输入 token' },
  { key: 'output', label: '输出 token' },
  { key: 'total', label: '合计 token' },
  { key: 'unknownRuns', label: '用量未知 runs' },
  { key: 'missingUsage', label: '缺用量调用' },
  { key: 'missingTotals', label: '缺 total 调用' },
]

export function ProjectStats() {
  const health = usePoll(api.phase1Summary, 15000)
  const usage = usePoll(api.usageBreakdown, 15000)
  const ledger = useMemo(() => ledgerRows(health.data?.ledger), [health.data?.ledger])
  const view = useMemo(
    () => (health.data?.enabled ? phase1View(health.data.summary) : undefined),
    [health.data],
  )
  const usageTable = useMemo(() => usageRows(usage.data), [usage.data])
  const notes = useMemo(() => usageNotes(usage.data), [usage.data])
  const refreshing = health.refreshing || usage.refreshing
  const refresh = () => {
    health.reload()
    usage.reload()
  }

  return (
    <Page
      title="统计"
      subtitle="项目级账本健康、阶段记录与用量分账；只读汇总，不估算、不补零"
      actions={
        <Button size="sm" variant="outline" disabled={refreshing} aria-label="刷新项目统计" onClick={refresh}>
          <RefreshCw className={refreshing ? 'h-3.5 w-3.5 motion-safe:animate-spin' : 'h-3.5 w-3.5'} />
          {refreshing ? '刷新中…' : '刷新'}
        </Button>
      }
    >
      <div className="space-y-4" data-testid="project-stats">
        <Callout tone="info" icon={<Database className="h-4 w-4" />}>
          {PHASE1_SCOPE_NOTE}
        </Callout>

        {health.error && (
          <Callout tone="destructive">
            读取项目健康统计失败：{health.error}
            <Button size="xs" variant="outline" className="ml-2" onClick={health.reload}>重试</Button>
          </Callout>
        )}

        <Panel
          title="账本健康"
          extra={<Badge size="sm" variant="outline">当前账本</Badge>}
        >
          {health.data ? (
            <>
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
                {ledger.map((row) => (
                  <div key={row.key} className="min-w-0 rounded-lg border border-hairline bg-surface-2/30 px-3 py-2.5" title={row.hint}>
                    <StatTile
                      label={row.label}
                      value={<ReadingText reading={row.reading} />}
                      hint={row.hint}
                    />
                  </div>
                ))}
              </div>
              <p className="mt-2 text-[11px] leading-relaxed text-ink-3">
                计数只用于观察，不裁剪、不改写历史记录；超长标题/摘要的原文仍在账本中。
              </p>
            </>
          ) : health.loading ? (
            <SkeletonCard />
          ) : (
            <p className="text-[12px] text-ink-3">未读取到账本健康计数。</p>
          )}
        </Panel>

        <Panel
          title="阶段指标"
          extra={<Badge size="sm" variant="outline">metrics 文件累计</Badge>}
        >
          {!health.data ? (
            health.loading ? <SkeletonCard /> : <p className="text-[12px] text-ink-3">未读取到阶段指标。</p>
          ) : !health.data.enabled ? (
            <Callout tone="info">
              <strong>阶段指标未启用。</strong>{' '}
              {health.data.reason || 'sidecar 不可用（项目目录为空或 metrics/ 不可写）'}。
              账本健康仍来自当前账本；这里不显示阶段指标的 0 或估算值。
            </Callout>
          ) : !view ? (
            <Callout tone="warning">
              接口报告阶段指标已启用，但没有返回 summary；不显示 0 或估算值。请刷新后重试。
            </Callout>
          ) : (
            <div className="space-y-4">
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                {[
                  { label: '请求数', reading: view.requests, hint: '累计 requests 记录', icon: <Activity className="h-3.5 w-3.5" /> },
                  { label: '消息发送', reading: view.messagesSent, hint: '已记录 sent 阶段的消息数', icon: <MessagesSquare className="h-3.5 w-3.5" /> },
                  { label: '唤醒', reading: view.wakes, hint: '累计 wake 记录', icon: <Clock3 className="h-3.5 w-3.5" /> },
                  { label: '心跳', reading: view.heartbeats, hint: 'wake 中 heartbeat=true 的次数', icon: <Activity className="h-3.5 w-3.5" /> },
                ].map((tile) => (
                  <div key={tile.label} className="min-w-0 rounded-lg border border-hairline bg-surface-2/30 px-3 py-2.5">
                    <StatTile
                      label={tile.label}
                      value={<ReadingText reading={tile.reading} />}
                      hint={tile.hint}
                      icon={tile.icon}
                    />
                  </div>
                ))}
              </div>

              <section aria-label="上下文与缓存">
                <div className="mb-2 flex flex-wrap items-baseline gap-x-2 gap-y-1">
                  <h3 className="text-[12px] font-semibold text-ink-2">上下文与缓存</h3>
                  <span className="text-[11px] text-ink-3">
                    窗口样本 {view.windowSamples} 个（有效上下文观测请求数）
                  </span>
                </div>
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
                  <ContextMetric label="上下文占比 P50" reading={view.contextPercent.p50} hint={view.contextPercent.known ? '按 window_samples 计样' : '无窗口样本'} />
                  <ContextMetric label="上下文占比 P90" reading={view.contextPercent.p90} hint={view.contextPercent.known ? '按 window_samples 计样' : '无窗口样本'} />
                  <ContextMetric label="上下文 token P50" reading={view.contextTokens.p50} hint={view.contextTokens.known ? '所有累计请求' : '无请求样本'} />
                  <ContextMetric label="上下文 token P90" reading={view.contextTokens.p90} hint={view.contextTokens.known ? '所有累计请求' : '无请求样本'} />
                  <ContextMetric label="首轮缓存 P50" reading={view.firstCache.p50} hint={view.firstCache.known ? 'run_first 请求' : '无请求样本'} />
                  <ContextMetric label="首轮缓存 P90" reading={view.firstCache.p90} hint={view.firstCache.known ? 'run_first 请求' : '无请求样本'} />
                </div>
                <div className="mt-2">
                  <ContextMetric label="缓存读取合计" reading={view.cacheReadSum} hint="累计 cache_read_sum" />
                </div>
                <p className="mt-2 text-[11px] leading-relaxed text-ink-3">
                  分位数只在有样本时显示；— 表示无样本或该字段未上报，不按 0 计。上下文占比只使用同时有 context 与 window 的请求。
                </p>
              </section>

              <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                <CountList title="按 class 分组的请求" items={view.byClass} />
                <CountList title="按 purpose 分组的请求" items={view.byPurpose} />
                <CountList title="唤醒原因" items={view.wakeReasons} />
                <CountList title="取消分类" items={view.cancels} />
              </div>

              <section aria-label="消息阶段观测">
                <div className="mb-2 flex flex-wrap items-baseline gap-x-2 gap-y-1">
                  <h3 className="text-[12px] font-semibold text-ink-2">消息阶段观测</h3>
                  <span className="text-[11px] text-ink-3">按消息 ID 独立计样，时间单位为毫秒</span>
                </div>
                <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
                  <DelayCard title="发送 → 拼入提示" view={view.promptBuilt} hint="发送时间到组装出收件箱段落的耗时" />
                  <DelayCard title="发送 → 观察到会话消息事件" view={view.sessionObserved} hint="发送时间到平台从会话事件看到该消息的耗时" />
                </div>
                <Callout tone="info" icon={<MessagesSquare className="h-4 w-4" />} className="mt-2">
                  {MESSAGE_OBSERVATION_NOTE}
                </Callout>
              </section>

              <p className="saker-break text-[11px] text-ink-3">
                指标文件：<span className="font-mono">{view.file || '—'}</span>
              </p>
            </div>
          )}
        </Panel>

        <Panel
          title="用量分账"
          extra={
            <>
              <Badge size="sm" variant="outline">只读 · 模型上报</Badge>
              <span className="text-[11px] text-ink-3">不估算、不补零；未上报显示 —</span>
            </>
          }
        >
          {usage.error && (
            <Callout tone="destructive" className="mb-3">
              读取用量分账失败：{usage.error}
              <Button size="xs" variant="outline" className="ml-2" onClick={usage.reload}>重试</Button>
            </Callout>
          )}
          {!usage.data ? (
            usage.loading ? (
              <SkeletonCard />
            ) : (
              <p className="text-[12px] text-ink-3">{notes.note || '尚未读到用量分账；不估算、不补零。'}</p>
            )
          ) : (
            <div className="space-y-3">
              {notes.note && <p className="text-[12px] leading-relaxed text-ink-3">{notes.note}</p>}
              {notes.unavailable.length > 0 && (
                <Callout tone="warning" icon={<ChartNoAxesColumn className="h-4 w-4" />}>
                  <div className="text-[12px] font-semibold text-ink-2">用量缺失说明（不是 0）</div>
                  <ul className="mt-1 list-disc space-y-0.5 pl-4 text-[12px] leading-relaxed text-ink-2">
                    {notes.unavailable.map((item) => <li key={item}>{item}</li>)}
                  </ul>
                </Callout>
              )}
              <div className="overflow-x-auto">
                <table className="w-full min-w-[64rem] border-collapse text-[12px]" aria-label="用量分账全部字段">
                  <caption className="sr-only">用量分账：每个分组的全部现有字段</caption>
                  <thead>
                    <tr className="border-b border-hairline text-left text-[11px] text-ink-3">
                      <th scope="col" className="whitespace-nowrap px-2 py-1.5 font-medium">分账</th>
                      {USAGE_HEADERS.map((header) => (
                        <th key={header.key} scope="col" className="whitespace-nowrap px-2 py-1.5 text-right font-medium">
                          {header.label}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {usageTable.map((row) => (
                      <tr key={row.key} className="border-b border-hairline/70 last:border-b-0">
                        <th scope="row" className="whitespace-nowrap px-2 py-1.5 text-left font-medium text-ink-2">{row.label}</th>
                        {USAGE_HEADERS.map((header) => (
                          <td key={header.key} className="whitespace-nowrap px-2 py-1.5 text-right text-ink">
                            <ReadingText reading={row.fields[header.key]} />
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <p className="text-[11px] leading-relaxed text-ink-3">{notes.countNote}</p>

              <div className="border-t border-hairline pt-3">
                <h3 className="text-[12px] font-semibold text-ink-2">分账来源</h3>
                {notes.sources.length > 0 ? (
                  <dl className="mt-1.5 grid grid-cols-1 gap-x-4 gap-y-1 text-[12px] sm:grid-cols-2">
                    {notes.sources.map((source) => (
                      <div key={source.key} className="flex min-w-0 items-baseline justify-between gap-3">
                        <dt className="text-ink-3" title={source.key}>{source.label}</dt>
                        <dd className="saker-break min-w-0 text-right font-mono text-ink-2">{source.value}</dd>
                      </div>
                    ))}
                  </dl>
                ) : (
                  <p className="mt-1 text-[12px] text-ink-3">来源字段为空。</p>
                )}
              </div>
            </div>
          )}
        </Panel>
      </div>
    </Page>
  )
}
