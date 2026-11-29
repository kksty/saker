import { useEffect, useState } from 'react'
import { Link2, RefreshCw, ScrollText } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { useLoad } from '@/lib/hooks'
import {
  swarmCountLine,
  swarmEvidenceTone,
  swarmReasonLabel,
  swarmReviewTone,
  swarmRoleLabel,
  swarmSourceKindLabel,
  swarmStatusLabel,
} from '@/lib/swarm'
import type { SwarmDetail, SwarmLedgerEntry } from '@/lib/types'

const EMPTY: SwarmLedgerEntry[] = []

const STATUS_FILTERS = [
  { value: '', label: '全部状态' },
  { value: 'pending', label: '待认领' },
  { value: 'claimed', label: '已认领' },
  { value: 'running', label: '运行中' },
  { value: 'done', label: '已完成' },
  { value: 'failed', label: '失败' },
  { value: 'review_failed', label: '复核未通过' },
] as const

function statusTone(status: string): 'success' | 'warning' | 'caution' | 'muted' {
  switch (status) {
    case 'running':
    case 'claimed':
      return 'warning'
    case 'done':
      return 'success'
    case 'failed':
    case 'review_failed':
      return 'caution'
    default:
      return 'muted'
  }
}

function factLink(id: string): string {
  return `?view=graph&fact=${encodeURIComponent(id)}`
}

function intentLink(id: string): string {
  return `?view=state&intent=${encodeURIComponent(id)}`
}

/** B-mode ledger: one list of directions and one resolved detail. Every status
 *  shown here is the ledger's current state; the page never upgrades a review
 *  label or guesses missing evidence. */
export function SwarmLedger() {
  const [status, setStatus] = useState('')
  const ledger = useLoad(() => api.swarmLedger(status), [status])
  const entries = ledger.data?.intents ?? EMPTY
  const [selected, setSelected] = useState('')
  const detail = useLoad<SwarmDetail | null>(
    async () => (selected ? api.swarmIntent(selected) : null),
    [selected],
  )

  useEffect(() => {
    if (entries.length === 0) {
      if (selected) setSelected('')
      return
    }
    if (!selected || !entries.some((entry) => entry.id === selected)) setSelected(entries[0].id)
  }, [entries, selected])

  const disabled = ledger.error?.includes('未启用') ?? false

  return (
    <Page
      title="蜂群账本"
      subtitle="B 模式：执行者自主登记/认领的意图，按来源、相关意图、认领、产出与证据读取；通知只是 ID 与记录版本，不是正文。"
      actions={
        <Button size="sm" variant="ghost" onClick={() => { ledger.reload(); detail.reload() }} aria-label="刷新蜂群账本">
          <RefreshCw className="h-3.5 w-3.5" /> 刷新
        </Button>
      }
    >
      {disabled ? (
        <Callout tone="warning">
          本项目未开启痕迹协作（B 模式）。到「全局控制台 → 设置 → 项目设置」把「痕迹协作（B，实验）」打开后，这里会显示执行者自主登记与认领的意图。
        </Callout>
      ) : ledger.error ? (
        <Callout tone="destructive">读取蜂群账本失败：{ledger.error}</Callout>
      ) : (
        <div className="grid min-w-0 gap-4 lg:grid-cols-[minmax(18rem,26rem)_minmax(0,1fr)]">
          <Panel
            title="意图"
            extra={
              <Select value={status || 'all'} onValueChange={(value) => setStatus(value === 'all' ? '' : value)}>
                <SelectTrigger className="h-7 w-[9rem] text-[11px]"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {STATUS_FILTERS.map((item) => (
                    <SelectItem key={item.value || 'all'} value={item.value || 'all'} className="text-[12px]">
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            }
            bodyClassName="space-y-1 p-2"
          >
            {ledger.loading && !ledger.data ? (
              <SkeletonList count={6} />
            ) : entries.length === 0 ? (
              <EmptyState title="还没有意图" description="B 模式下，执行者登记或认领的意图会出现在这里。" />
            ) : (
              entries.map((entry) => (
                <button
                  key={entry.id}
                  type="button"
                  onClick={() => setSelected(entry.id)}
                  aria-current={selected === entry.id ? 'true' : undefined}
                  className={`w-full rounded-lg px-3 py-2 text-left transition-colors ${selected === entry.id ? 'bg-surface-2' : 'hover:bg-surface-2/60'}`}
                >
                  <div className="flex items-center gap-2">
                    <span className="min-w-0 flex-1 truncate text-ui font-medium text-ink">{entry.title}</span>
                    <Badge size="sm" variant={statusTone(entry.status)}>{swarmStatusLabel(entry.status)}</Badge>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-ink-3">
                    <span className="font-mono">{entry.id}</span>
                    {entry.claimed_by && <span>认领 {entry.claimed_by}</span>}
                    <span>v{entry.record_version}</span>
                  </div>
                  <div className="mt-0.5 text-[11px] text-ink-3">{swarmCountLine(entry)}</div>
                </button>
              ))
            )}
            {ledger.data && ledger.data.total > entries.length && (
              <div className="px-3 py-1 text-[11px] text-ink-3">共 {ledger.data.total} 条，当前列出 {entries.length} 条。</div>
            )}
          </Panel>

          <Panel title="详情" extra={selected ? <span className="font-mono text-[11px] text-ink-3">{selected}</span> : undefined}
            bodyClassName="space-y-5">
            {!selected ? (
              <EmptyState title="选择一个意图" description="左侧列表只带摘要；来源、相关意图、产出和证据在选中后读取。" />
            ) : detail.loading && !detail.data ? (
              <SkeletonList count={8} />
            ) : detail.error ? (
              <Callout tone="destructive">读取意图详情失败：{detail.error}</Callout>
            ) : detail.data ? (
              <SwarmDetailView detail={detail.data} />
            ) : null}
          </Panel>
        </div>
      )}
      {ledger.data?.note && !disabled && (
        <div className="text-[11px] leading-relaxed text-ink-3">{ledger.data.note}</div>
      )}
    </Page>
  )
}

function SwarmDetailView({ detail }: { detail: SwarmDetail }) {
  return (
    <>
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="min-w-0 break-words text-h3 font-semibold text-ink">{detail.title}</h2>
            <Badge size="sm" variant={statusTone(detail.status)}>{swarmStatusLabel(detail.status)}</Badge>
            <Badge size="sm" variant="muted">记录版本 v{detail.record_version}</Badge>
          </div>
          <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-ink-3">
            {detail.created_by && <span>登记 {detail.created_by}</span>}
            {detail.claimed_by && <span>认领 {detail.claimed_by}</span>}
            {detail.attempts != null && detail.attempts > 0 && <span>代次 {detail.attempts}</span>}
            {detail.updated_at && <span>更新 {fmtTime(detail.updated_at)}</span>}
          </div>
        </div>
      </div>

      <div className="grid gap-3 @md:grid-cols-2">
        <ReadOnlyField label="验收标准" text={detail.acceptance} />
        <ReadOnlyField label="适用约束" text={detail.constraints} />
      </div>

      <section>
        <h3 className="mb-2 text-ui font-medium text-ink">来源</h3>
        {detail.sources.length === 0 ? (
          <div className="text-[12px] text-ink-3">没有登记来源。</div>
        ) : (
          <ul className="space-y-2">
            {detail.sources.map((source) => (
              <li key={`${source.kind}:${source.id ?? source.document}`} className="rounded-lg border border-hairline px-3 py-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge size="sm" variant="muted">{swarmSourceKindLabel(source.kind)}</Badge>
                  {source.roles.map((role) => <Badge key={role} size="sm" variant="muted">{swarmRoleLabel(role)}</Badge>)}
                  <span className="min-w-0 flex-1 truncate text-[12px] text-ink">{source.title || source.id || source.document}</span>
                  <span className="font-mono text-[10px] text-ink-3">{source.id || source.document}</span>
                </div>
                {source.missing ? (
                  <div className="mt-1 text-[11px] text-warning">来源记录已不存在</div>
                ) : (
                  <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-ink-3">
                    {source.review_label && (
                      <Badge size="sm" variant={swarmReviewTone(source.review_label)}>{source.review_label}</Badge>
                    )}
                    {source.kind === 'fact' && source.claim_version != null && <span>断言 v{source.claim_version}</span>}
                    {source.kind === 'fact' && source.record_version != null && <span>记录 v{source.record_version}</span>}
                    {source.kind === 'document' && source.revision != null && <span>修订 r{source.revision}</span>}
                    {source.kind === 'evidence' && source.evidence_status && (
                      <Badge size="sm" variant={swarmEvidenceTone(source.evidence_status)}>
                        {source.evidence_status === 'preserved' ? '已保全（摘要已记录）' : '缺少保全摘要'}
                      </Badge>
                    )}
                    {source.id && source.kind === 'fact' && (
                      <a className="text-info underline decoration-hairline underline-offset-2" href={factLink(source.id)}>打开事实</a>
                    )}
                    {source.id && source.kind === 'evidence' && (
                      <a className="text-info underline decoration-hairline underline-offset-2" href={api.evidenceURL(source.id)}>打开原件</a>
                    )}
                    {source.kind === 'document' && (
                      <a className="text-info underline decoration-hairline underline-offset-2" href="?view=docs">打开项目文档</a>
                    )}
                  </div>
                )}
                {source.excerpt && <div className="mt-1 whitespace-pre-wrap break-words text-[11px] leading-relaxed text-ink-3">{source.excerpt}</div>}
                {source.note && <div className="mt-1 text-[11px] text-ink-2">登记说明：{source.note}</div>}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section>
        <h3 className="mb-2 text-ui font-medium text-ink">产出</h3>
        {detail.outputs.length === 0 ? (
          <div className="text-[12px] text-ink-3">还没有产出事实。</div>
        ) : (
          <ul className="space-y-2">
            {detail.outputs.map((output) => (
              <li key={output.id} className="rounded-lg border border-hairline px-3 py-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge size="sm" variant={swarmReviewTone(output.review_label)}>{output.review_label}</Badge>
                  <span className="min-w-0 flex-1 truncate text-[12px] text-ink">{output.title}</span>
                  <span className="font-mono text-[10px] text-ink-3">{output.id}</span>
                </div>
                <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-ink-3">
                  <span>{output.kind}</span>
                  <span>断言 v{output.claim_version}</span>
                  <span>记录 v{output.record_version}</span>
                  <a className="text-info underline decoration-hairline underline-offset-2" href={factLink(output.id)}>打开事实</a>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section>
        <h3 className="mb-2 text-ui font-medium text-ink">证据</h3>
        {detail.evidence.length === 0 ? (
          <div className="text-[12px] text-ink-3">来源与产出都没有引用证据。</div>
        ) : (
          <ul className="space-y-2">
            {detail.evidence.map((evidence) => (
              <li key={evidence.id} className="flex flex-wrap items-center gap-2 rounded-lg border border-hairline px-3 py-2">
                <Badge size="sm" variant={swarmEvidenceTone(evidence.status)}>{evidence.label}</Badge>
                <span className="min-w-0 flex-1 truncate text-[12px] text-ink">{evidence.name || evidence.id}</span>
                <span className="font-mono text-[10px] text-ink-3">{evidence.id}</span>
                {!evidence.missing && (
                  <a className="text-info underline decoration-hairline underline-offset-2" href={api.evidenceURL(evidence.id)}>打开原件</a>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section>
        <h3 className="mb-2 text-ui font-medium text-ink">相关意图</h3>
        {detail.related_intents.length === 0 ? (
          <div className="text-[12px] text-ink-3">没有按共同前提、实体或显式订阅找到相关意图。</div>
        ) : (
          <ul className="space-y-2">
            {detail.related_intents.map((related) => (
              <li key={related.intent_id} className="rounded-lg border border-hairline px-3 py-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge size="sm" variant={statusTone(related.status)}>{swarmStatusLabel(related.status)}</Badge>
                  <span className="min-w-0 flex-1 truncate text-[12px] text-ink">{related.title}</span>
                  <a className="text-info underline decoration-hairline underline-offset-2" href={intentLink(related.intent_id)}>打开意图</a>
                </div>
                <div className="mt-1 flex flex-wrap gap-1.5">
                  {related.reasons.map((reason) => (
                    <Badge key={`${reason.kind}:${reason.value}`} size="sm" variant="muted">
                      {swarmReasonLabel(reason.kind)} · {reason.value}
                    </Badge>
                  ))}
                </div>
                {related.eval && <div className="mt-1 text-[11px] text-ink-3">验收：{related.eval}</div>}
              </li>
            ))}
          </ul>
        )}
        {detail.related_note && <div className="mt-2 text-[11px] leading-relaxed text-ink-3">{detail.related_note}</div>}
      </section>

      <section>
        <h3 className="mb-2 text-ui font-medium text-ink">订阅</h3>
        {detail.subscriptions.length === 0 ? (
          <div className="text-[12px] text-ink-3">没有显式订阅；事实变化按必要前提、参考与实体关系投递。</div>
        ) : (
          <ul className="space-y-1.5">
            {detail.subscriptions.map((sub) => (
              <li key={`${sub.kind}:${sub.id}`} className="flex flex-wrap items-center gap-2 text-[12px] text-ink-2">
                <Badge size="sm" variant="muted">{sub.kind === 'intent' ? '意图' : '实体'}</Badge>
                {sub.kind === 'intent' ? (
                  <>
                    <span className="min-w-0 flex-1 truncate">{sub.title || sub.id}</span>
                    <span className="font-mono text-[10px] text-ink-3">{sub.id}</span>
                    {sub.missing ? <Badge size="sm" variant="warning">记录缺失</Badge> : <Badge size="sm" variant={statusTone(sub.status ?? '')}>{swarmStatusLabel(sub.status ?? '')}</Badge>}
                  </>
                ) : (
                  <span className="font-mono">{sub.id}</span>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>

      {detail.review_note && (
        <div className="flex items-start gap-1.5 text-[11px] leading-relaxed text-ink-3">
          <ScrollText className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          {detail.review_note}
        </div>
      )}
      <div className="flex items-center gap-1.5 text-[11px] text-ink-3">
        <Link2 className="h-3.5 w-3.5" />
        机械通知只带 ID 与记录版本；详情是读取时的当前状态，不重放旧版本。
      </div>
    </>
  )
}

function ReadOnlyField({ label, text }: { label: string; text?: string }) {
  return (
    <div className="rounded-lg border border-hairline px-3 py-2">
      <div className="saker-eyebrow mb-1 text-ink-3">{label}</div>
      <div className="whitespace-pre-wrap break-words text-[12px] leading-relaxed text-ink-2">{text?.trim() || '未填写'}</div>
    </div>
  )
}
