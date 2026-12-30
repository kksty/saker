import { summaryParagraphs } from '@/lib/graph-summary'

import { useCallback, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from 'react'
import {
  Crosshair,
  Download,
  ChevronRight,
  ArrowUpRight,
  Eye,
  GitBranch,
  Maximize2,
  Play,
  RefreshCw,
  RotateCcw,
  Send,
  ShieldCheck,
  ShieldX,
  X,
} from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Input,
  ScrollArea,
  StatusIndicator,
  ToggleGroup,
  ToggleGroupItem,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { EvidencePreview } from '@/components/EvidencePreview'
import { DoneDeclaredBadge } from '@/components/DoneDeclaredBadge'
import { FactClaimDetail, FactClaimProvenance } from '@/components/FactClaimDetail'
import { FactCompare } from '@/components/FactCompare'
import { FactRevisions } from '@/components/FactRevisions'
import { IntentContextEditor } from '@/components/IntentContextEditor'
import { IntentPlanEditor } from '@/components/IntentPlanEditor'
import { RetryIntentDialog } from '@/components/RetryIntentDialog'
import { RunEvidenceView } from '@/components/RunEvidenceView'
import { CancelReasonCallout } from './CancelReasonCallout'
import { RunSummaryLine } from './RunSummaryLine'
import { api, ApiError, formatIntentActionError } from '@/lib/api'
import { evidencePreviewFile, type PreviewFile } from '@/lib/evidence-preview'
import { factDocLong, factDocText } from '@/lib/fact-doc'
import {
  fmtBytes,
  fmtInt,
  fmtTime,
  integrityLabel,
  intentStopDetail,
  intentStopLabel,
  isIntentStopped,
  kindVariant,
  runStatusLabel,
  severityLabel,
  severityVariant,
  shortID,
  statusKind,
  statusLabel,
} from '@/lib/format'
import { focusStatusLabel } from '@/lib/focus'
import { parkedPremisesReady } from '@/lib/intent-detail'
import { FINDING_FACT_KINDS } from '@/graph/aggregate'
import { closeAndFocusCanvas, isEscapeToClose } from './focus'
import { useLoad, usePoll } from '@/lib/hooks'
import { latestExecutorRun } from '@/lib/run-evidence'
import { intentStatusDot, intentStatusTint, intentStopped, INTENT_STOPPED_LABEL } from '@/graph/status'
import type { GraphRelationGroup } from '@/graph/relations'
import {
  intentOrigin,
  nodeTypeLabel,
  originLabel,
  REVIEWABLE_FACT_KINDS,
  type GraphNode,
} from '@/graph/model'
import type { Fact, Intent, Run } from '@/lib/types'
import { DockResizeHandle, type DockSize } from './DockResize'

function Section({ title, extra, children, id }: { title: ReactNode; extra?: ReactNode; children: ReactNode; id?: string }) {
  return (
    <section id={id} tabIndex={id ? -1 : undefined} className="scroll-m-3 border-t border-hairline pt-3 focus-visible:outline-2 focus-visible:outline-ring">
      <div className="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1">
        <h3 className="saker-node-heading min-w-0 text-ui font-semibold text-ink">{title}</h3>
        {extra && <div className="ml-auto flex flex-wrap items-center gap-1.5">{extra}</div>}
      </div>
      <div className="min-w-0 space-y-1.5">{children}</div>
    </section>
  )
}

function IntentStatusChip({ status, intent }: { status?: string; intent?: Intent }) {
  if (!status) return null
  const stopped = intentStopped(intent)
  const tint = intentStatusTint(status, stopped)
  if (!tint) {
    return <StatusIndicator compact status={statusKind(status)} label={statusLabel(status)} className="shrink-0" />
  }
  const pulsing = !stopped && status === 'running'
  const label = stopped ? intentStopLabel(intent) || INTENT_STOPPED_LABEL : statusLabel(status)
  return (
    <span
      className={`inline-flex shrink-0 items-center gap-1.5 rounded border px-2 py-0 text-[11px] font-medium leading-4 ${tint}`}
      title={stopped ? intentStopDetail(intent) || '不会自动派发，需显式派发、重试或续跑' : undefined}
    >
      <span
        className={`h-1.5 w-1.5 shrink-0 rounded-full ${intentStatusDot(status, stopped) ?? ''} ${pulsing ? 'motion-safe:animate-pulse' : ''}`}
        aria-hidden="true"
      />
      {label}
    </span>
  )
}

function Prop({
  label,
  value,
  mono = true,
  title,
}: {
  label: string
  value: ReactNode
  mono?: boolean
  title?: string
}) {
  return (
    <div className="grid grid-cols-[4rem_minmax(0,1fr)] items-baseline gap-2 py-0.5" title={title}>
      <span className="text-[12px] leading-5 text-ink-3">{label}</span>
      <span
        className={cn(
          'saker-break min-w-0 text-caption leading-5 text-ink-2',
          mono ? 'saker-nums font-mono' : '',
        )}
      >
        {value}
      </span>
    </div>
  )
}

function EmptyLine({ children }: { children: ReactNode }) {
  return (
    <div className="rounded-lg border border-dashed border-hairline px-2.5 py-2 text-[12px] leading-relaxed text-ink-3">
      {children}
    </div>
  )
}

function IntentExecutor({ intentID, run, onOpenRun, onOpenConversation }: {
  intentID: string
  run?: Run
  onOpenRun?: (runID: string) => void
  onOpenConversation?: (participantID: string) => void
}) {
  const roster = usePoll(api.participants, 8000)
  const executor = roster.data?.find(person => person.kind === 'intent' && person.intent_id === intentID)
  const rosterRunID = executor?.run_id

  return (
    <section aria-label="执行者" className="space-y-2 rounded-lg border border-hairline bg-surface-1/60 p-3">
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-[12px] font-semibold text-ink">执行者</h3>
        {executor && onOpenConversation && (
          <Button size="xs" variant="ghost" onClick={() => onOpenConversation(executor.id)}>查看通信 →</Button>
        )}
      </div>
      <div className="saker-break">
        <Prop label="意图 ID" value={intentID} />
        {executor && (
          <>
            <Prop label="参与者 ID" value={executor.id} />
            <Prop label="联系状态" mono={false} value={executor.contactable ? '可联系' : '当前不可联系'} />
          </>
        )}
        {roster.error ? (
          <div role="status" className="text-[11px] text-warning">参与者名单读取失败 <Button size="xs" variant="ghost" onClick={roster.reload}>重试</Button></div>
        ) : !executor && (
          <p className="text-[11px] text-ink-3">{roster.loading ? '正在读取参与者名单…' : '参与者名单中暂无此意图'}</p>
        )}
      </div>
      {(run || rosterRunID) && <div className="saker-break border-t border-hairline pt-2">
        {run ? (
          <>
            <RunSummaryLine run={run} onOpenRun={onOpenRun} />
            {run.session_id && <Prop label="会话 ID" value={run.session_id} />}
          </>
        ) : rosterRunID && (
          <Prop label="最近运行" value={onOpenRun
            ? <Button size="xs" variant="ghost" onClick={() => onOpenRun(rosterRunID)}>{rosterRunID} →</Button>
            : rosterRunID
          } />
        )}
      </div>}
    </section>
  )
}

function helperDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '未记录'
  return ms < 1000 ? `${Math.round(ms)}ms` : `${(ms / 1000).toFixed(1)}s`
}

const FACT_KIND_ORDER = ['vuln', 'cred', 'access', 'loot', 'artifact', 'source', 'service', 'host']

function ProducedFacts({
  intentID,
  counts,
  facts,
  onSelectFact,
}: {
  intentID: string
  counts: NonNullable<GraphNode['aggregate']>
  facts: Fact[]
  onSelectFact: (factId: string) => void
}) {
  const [query, setQuery] = useState('')
  const [notesOpen, setNotesOpen] = useState(false)
  const produced = useMemo(() => facts.filter((fact) => fact.intent_id === intentID), [facts, intentID])
  const term = query.trim().toLocaleLowerCase()
  const matches = (fact: Fact) =>
    !term || `${fact.title ?? ''} ${fact.summary ?? ''}`.toLocaleLowerCase().includes(term)
  const findings = produced.filter((fact) => fact.kind !== 'note' && FINDING_FACT_KINDS.has(fact.kind ?? '') && matches(fact))
  const others = produced.filter(
    (fact) => fact.kind !== 'note' && !FINDING_FACT_KINDS.has(fact.kind ?? '') && matches(fact),
  )
  const notes = produced.filter((fact) => fact.kind === 'note' && matches(fact))
  const groups = new Map<string, Fact[]>()
  for (const kind of FACT_KIND_ORDER) {
    const rows = findings.filter((fact) => (fact.kind ?? '') === kind)
    if (rows.length > 0) groups.set(kind, rows)
  }
  for (const fact of findings) {
    const kind = fact.kind ?? ''
    if (FACT_KIND_ORDER.includes(kind)) continue
    const rows = groups.get(kind) ?? []
    rows.push(fact)
    groups.set(kind, rows)
  }
  const row = (fact: Fact) => (
    <button
      key={fact.id}
      type="button"
      className="flex w-full items-center gap-2 rounded-md px-1.5 py-0.5 text-left text-caption text-ink hover:bg-surface-2 hover:text-primary focus-visible:outline-2 focus-visible:outline-ring"
      title={`${fact.title}（在事实图中打开）`}
      onClick={() => onSelectFact(fact.id)}
    >
      <span className="shrink-0 rounded bg-surface-2 px-1 font-mono text-[10px] text-ink-3">{fact.kind ?? 'fact'}</span>
      <span className="saker-break min-w-0 flex-1">{fact.title}</span>
      <ArrowUpRight aria-hidden="true" className="size-3 shrink-0 text-ink-3" />
    </button>
  )
  const empty = produced.length === 0
  return (
    <Section title={`产出事实（${counts.facts}）`}>
      <div className="flex items-center gap-2 pb-1.5">
        <input
          type="search"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          aria-label="在产出事实中筛选"
          placeholder="筛选这条意图产出的事实"
          className="h-7 min-w-0 flex-1 rounded-md border border-hairline bg-surface-2/50 px-1.5 text-[11px] text-ink outline-none transition-colors placeholder:text-ink-3 hover:border-ink-3/40 focus-visible:border-ring/60 focus-visible:ring-2 focus-visible:ring-ring/35"
        />
        <span className="saker-nums shrink-0 font-mono text-[10px] text-ink-3">
          发现 {counts.findings} · note {counts.notes}
        </span>
      </div>
      {empty && <EmptyLine>这条意图还没有产出事实；运行结束后事实会出现在这里。</EmptyLine>}
      {!empty && groups.size === 0 && others.length === 0 && notes.length === 0 && (
        <EmptyLine>没有匹配「{query.trim()}」的产出事实。</EmptyLine>
      )}
      {[...groups].map(([kind, rows]) => (
        <div key={kind} className="mb-1.5">
          <div className="flex items-center gap-1.5 px-1 pb-0.5 text-[10.5px] text-ink-3">
            <span className="font-mono">{kind}</span>
            <span className="saker-nums">{rows.length}</span>
          </div>
          {rows.map(row)}
        </div>
      ))}
      {others.length > 0 && (
        <div className="mb-1.5">
          <div className="flex items-center gap-1.5 px-1 pb-0.5 text-[10.5px] text-ink-3">
            <span>其他</span>
            <span className="saker-nums">{others.length}</span>
          </div>
          {others.map(row)}
        </div>
      )}
      {counts.notes > 0 && (
        <details
          className="rounded-md border border-hairline/70 px-1.5 py-1"
          open={notesOpen}
          onToggle={(event) => setNotesOpen(event.currentTarget.open)}
        >
          <summary className="cursor-pointer select-none text-[11px] text-ink-3 transition-colors hover:text-ink">
            参考 note（{counts.notes}）· 默认折叠，展开可读
          </summary>
          <div className="pt-1">{notes.map(row)}</div>
        </details>
      )}
    </Section>
  )
}

export function GraphNodePanel(props: Parameters<typeof NodeWorkspace>[0]) {
  return <NodeWorkspace key={props.node.id} {...props} />
}

function NodeWorkspace({
  node,
  intentTextOmitted,
  relations,
  onSelectRelation,
  facts,
  runs,
  dock,
  onSelectFact,
  onClose,
  onChanged,
  onOpenRun,
  onOpenParticipantConversation,
  chainCount,
  onOnlyPath,
  onViewPath,
  onShowAll,
  claimVersion,
  compareWith,
  compareWithClaim,
}: {
  node: GraphNode
  intentTextOmitted?: boolean
  relations?: GraphRelationGroup[]
  onSelectRelation?: (id: string) => void
  facts: Fact[]
  runs: Run[]
  dock: DockSize
  onSelectFact: (factId: string) => void
  onClose: () => void
  onChanged: () => void
  onOpenRun?: (runID: string) => void
  onOpenParticipantConversation?: (participantID: string) => void
  chainCount?: number
  onOnlyPath?: () => void
  onViewPath?: () => void
  onShowAll?: () => void
  claimVersion?: number
  compareWith?: string
  compareWithClaim?: number
}) {
  const isFact = node.type === 'fact'
  const intent = node.meta?.intent
  const factID = node.meta?.fact?.id ?? ''
  const detailKey = isFact
    ? [
        factID,
        node.meta?.fact?.claim_version ?? 0,
        node.meta?.fact?.severity ?? '',
        node.meta?.fact?.severity_basis ?? '',
        node.needsReview ? 1 : 0,
        node.reviewedClaimVersion ?? 0,
        node.evidenceCount ?? -1,
        node.refCount ?? -1,
        node.meta?.fact?.withdrawn ? 1 : 0,
        node.meta?.fact?.premises_recorded === true ? 1 : 0,
        (node.meta?.fact?.premises ?? []).map((p) => `${p.fact_id}@${p.claim_version}`).join(','),
      ].join('|')
    : ''
  const detail = useLoad(
    () => (isFact && factID ? api.fact(factID).then((result) => ({ key: detailKey, result })) : Promise.resolve(null)),
    [detailKey, factID],
  )
  const detailView = isFact && detail.data?.key === detailKey ? detail.data.result : undefined
  const detailBusy = detail.loading || detail.refreshing
  const intentVersion = intent?.edit_version
  const intentText = useLoad(
    () => intentTextOmitted && intent ? api.intent(intent.id).then(({ intent }) => ({ intent, version: intentVersion })) : Promise.resolve(null),
    [intentTextOmitted, intent?.id, intentVersion],
  )
  const usage = useLoad(
    () => (intent ? api.intentUsage(intent.id) : Promise.resolve(null)),
    [intent?.id],
  )
  const showReadiness = (intent?.from_fact_ids?.length ?? 0) > 0
  const readiness = usePoll(
    () => (showReadiness && intent ? api.intentReadiness(intent.id, { verifyBytes: true }) : Promise.resolve(null)),
    showReadiness ? 10000 : 0,
    [intent?.id, showReadiness],
  )
  const [handoffOpen, setHandoffOpen] = useState(false)
  const [handoffNote, setHandoffNote] = useState('')
  const [handoffVersion, setHandoffVersion] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const [parking, setParking] = useState(false)
  const [retrying, setRetrying] = useState(false)
  const [rejecting, setRejecting] = useState(false)
  const [withdrawing, setWithdrawing] = useState(false)
  const [reason, setReason] = useState('')
  const [intervening, setIntervening] = useState(false)
  const [interveneMode, setInterveneMode] = useState<'say' | 'steer'>('say')
  const [interveneText, setInterveneText] = useState('')
  const [refFact, setRefFact] = useState('')
  const [interrupt, setInterrupt] = useState(false)
  const [preview, setPreview] = useState<PreviewFile | null>(null)
  const [docCollapsed, setDocCollapsed] = useState(false)

  const goal = node.meta?.goal
  const fact = detailView?.fact ?? node.meta?.fact
  const latestRun = intent ? latestExecutorRun(runs, intent.id) : undefined
  const origin = node.origin ?? (intent ? intentOrigin(intent) : 'unknown')
  const originWho = originLabel(origin)
  const helpers = node.helpers

  const goalRefs = useMemo(() => {
    if (!goal?.from?.length) return []
    const byId = new Map(facts.map((f) => [f.id, f]))
    return goal.from.map((id) => ({ id, fact: byId.get(id) }))
  }, [goal, facts])

  const readinessPremises = Array.isArray(readiness.data?.premises) ? readiness.data!.premises : undefined
  const usageDirect = usage.data?.direct
  const detailFact = detailView?.fact
  const fullIntent = intentTextOmitted && intentText.data?.version === intentVersion
    ? intentText.data?.intent : undefined
  const heading = detailFact?.title || fullIntent?.title || node.label
  const summary = summaryParagraphs(detailFact?.summary ?? fullIntent?.description ?? node.sub)
  const docText = factDocText(detailFact?.doc, node.meta?.fact?.doc)
  const docLong = factDocLong(docText)
  const detailEvidence = Array.isArray(detailView?.evidence) ? detailView.evidence : undefined
  const detailReviews = Array.isArray(detailView?.reviews) ? detailView.reviews : undefined
  const detailRefs = Array.isArray(detailFact?.refs) ? detailFact.refs : []
  const detailMissing: string[] = []
  if (detailView) {
    if (!detailFact) detailMissing.push('断言本体')
    if (!detailReviews) detailMissing.push('复核记录')
    if (!detailEvidence) detailMissing.push('原件清单')
  }
  const detailShort = detailMissing.length > 0
  const identifier = fact?.id ?? intent?.id ?? goal?.id ?? node.id
  const relationCount = onSelectRelation ? relations?.reduce((sum, group) => sum + group.nodes.length, 0) ?? 0 : 0
  const [activeSection, setActiveSection] = useState('overview')
  const sections = [
    { id: 'overview', label: '概览' },
    ...(relationCount ? [{ id: 'relations', label: '关系', count: relationCount }] : []),
    ...(isFact && detailFact && detailReviews ? [{ id: 'reviews', label: '核验记录' }] : []),
    ...(isFact && detailEvidence?.length ? [{ id: 'evidence', label: '查看原件', count: detailEvidence.length }] : []),
    ...(intent ? [{ id: 'intent', label: '运行信息' }] : []),
  ]

  const jumpOffset = useRef<number | null>(null)

  function jumpTo(id: string) {
    const section = document.getElementById('graph-node-' + id)
    if (!section) return
    section.focus({ preventScroll: true })
    section.scrollIntoView({ block: 'start', inline: 'nearest' })
    jumpOffset.current = section.closest('[data-radix-scroll-area-viewport]')?.scrollTop ?? null
    setActiveSection(id)
  }

  function trackSection(viewport: HTMLElement) {
    if (!viewport.hasAttribute('data-radix-scroll-area-viewport')) return
    if (viewport.scrollTop === jumpOffset.current) return
    jumpOffset.current = null
    const top = viewport.getBoundingClientRect().top + 24
    let active = 'overview'
    for (const { id } of sections.slice(1)) {
      const section = viewport.querySelector('#graph-node-' + id)
      if (section && section.getBoundingClientRect().top <= top) active = id
    }
    setActiveSection(active)
  }

  async function run(fn: () => Promise<unknown>, done: string) {
    setBusy(true)
    setNote('')
    try {
      await fn()
      setNote(done)
      onChanged()
      if (isFact) detail.reload()
    } catch (e) {
      setNote(formatIntentActionError(e))
    } finally {
      setBusy(false)
    }
  }

  async function submitReview(
    verdict: 'reject' | 'needs_evidence',
    notes: string,
    done: string,
  ): Promise<boolean> {
    if (!fact) return false
    const seen = detailView?.version ?? fact.claim_version
    setBusy(true)
    setNote('')
    try {
      await api.reviewFact(fact.id, verdict, notes, seen)
      setNote(done)
      onChanged()
      detail.reload()
      return true
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        detail.reload()
        setNote('这条事实的断言在你判定期间改过，已刷新到最新版本；请核对后重新判定。')
      } else {
        setNote(e instanceof Error ? e.message : String(e))
      }
      return false
    } finally {
      setBusy(false)
    }
  }

  async function sendIntervene() {
    if (!intent || !interveneText.trim()) return
    setBusy(true)
    setNote('')
    try {
      if (interveneMode === 'say') {
        const r = await api.sayIntent(intent.id, interveneText.trim(), interrupt, refFact.trim())
        setNote(`已投递（IOA 接受，${r.message_id}）`)
      } else {
        const r = await api.steerIntent(intent.id, interveneText.trim(), refFact.trim())
        setNote(`已中断并续话（新 run ${r.run_id}）`)
      }
      setInterveneText('')
      setRefFact('')
      setIntervening(false)
      onChanged()
    } catch (e) {
      setNote(formatIntentActionError(e))
    } finally {
      setBusy(false)
    }
  }

  function openIntervene() {
    setIntervening((v) => !v)
  }

  async function doHandoff() {
    if (!intent) return
    setBusy(true)
    setNote('')
    const expected = handoffVersion ?? intent.handoff_version ?? 0
    try {
      const r = await api.handoffIntent(
        intent.id,
        handoffNote.trim(),
        expected,
      )
      setNote(`已交给新执行者（新 run ${r.run_id}）。旧执行者的日志保留。`)
      setHandoffOpen(false)
      setHandoffNote('')
      setHandoffVersion(null)
      onChanged()
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && (e.code === 'handoff_conflict' || !e.code)) {
        setNote('交接版本已变化：正在读取最新的意图与交接记录…')
        try {
          const fresh = await api.intent(intent.id)
          const latest = fresh.intent.handoff_version ?? 0
          setHandoffVersion(latest)
          setHandoffOpen(true)
          onChanged()
          setNote(`交接版本已变化（当前 v${latest}）：说明已保留，请核对最新交接记录后再次提交。`)
        } catch (refreshError) {
          setNote(`交接未成功（${e.message}）；读取最新记录也失败：${refreshError instanceof Error ? refreshError.message : String(refreshError)}。说明已保留，请稍后重试。`)
        }
        return
      }
      setNote(formatIntentActionError(e))
    } finally {
      setBusy(false)
    }
  }

  const closePanel = useCallback(() => {
    closeAndFocusCanvas(onClose)
  }, [onClose])

  function onPanelKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
    if (!isEscapeToClose(event)) return
    event.preventDefault()
    closePanel()
  }

  const compareKey = `${detailFact?.id ?? fact?.id ?? ''}:${claimVersion ?? ''}:${compareWith ?? ''}:${compareWithClaim ?? ''}`

  return (
    <div
      className="saker-graph-dock saker-graph-dock-right saker-graph-panel saker-node-sheet saker-graph-under-toolbar absolute flex flex-col overflow-hidden rounded-xl border border-hairline bg-card/95 shadow-elevated backdrop-blur"
      role="region"
      aria-label="节点详情"
      style={{ width: dock.width }}
      onKeyDown={onPanelKeyDown}
      onScrollCapture={event => trackSection(event.target as HTMLElement)}
    >
      <DockResizeHandle dock={dock} />
      <div className="saker-detail-header flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-hairline bg-surface-1/60 py-2 pl-4 pr-2">
        <Crosshair aria-hidden="true" className="size-4 shrink-0 text-primary" />
        <Badge size="sm" variant={isFact ? kindVariant(fact?.kind) : 'primary'}>
          {isFact && fact?.kind && <span>事实 · </span>}{nodeTypeLabel(node.type, fact?.kind)}
        </Badge>
        {node.attempts && node.attempts > 1 && (
          <Badge size="sm" variant="muted" title="这条意图的尝试次数（重试/续跑会累加）">
            ×{node.attempts}
          </Badge>
        )}
        {node.status && isnStatus(node.status) && (
          <IntentStatusChip status={node.status} intent={intent} />
        )}
        {isFact && fact?.withdrawn && (
          <Badge size="sm" variant="warning">已撤回</Badge>
        )}
        <DoneDeclaredBadge intent={intent} />
        <span title={identifier} className="min-w-8 flex-1 select-all truncate font-mono text-[12px] text-ink-2">{identifier}</span>
        <div className="ml-auto flex items-center gap-1">
          {!chainCount && onOnlyPath && (
            <Button
              size="xs"
              variant="ghost"
              title="沿前提与产出，只显示经过此节点的一条主路径"
              onClick={onOnlyPath}
            >
              <GitBranch className="size-3.5" aria-hidden="true" /> 只看主路径
            </Button>
          )}
          <Button size="icon-sm" variant="ghost" onClick={closePanel} aria-label="关闭" title="关闭（Esc）">
            <X className="size-4" />
          </Button>
        </div>
      </div>
      {chainCount && (
        <div className="flex shrink-0 flex-wrap items-center gap-2 px-4 pt-2">
          <GitBranch className="size-3.5 shrink-0 text-primary" aria-hidden="true" />
          <span className="text-[12px] font-medium text-ink">主路径</span>
          <span className="saker-nums text-[11px] text-ink-3">{chainCount} 个节点</span>
          {onViewPath && <Button size="xs" variant="soft" onClick={onViewPath}>查看路径</Button>}
          {onShowAll && (
            <Button size="xs" variant="ghost" className="ml-auto" onClick={onShowAll}>
              <Maximize2 className="size-3.5" aria-hidden="true" /> 看全图
            </Button>
          )}
        </div>
      )}

      {sections.length > 1 && (
        <nav aria-label="节点详情导航" className="saker-node-index">
          {sections.map(({ id, label, count }) => (
            <button
              key={id}
              type="button"
              aria-controls={'graph-node-' + id}
              aria-current={id === activeSection ? 'location' : undefined}
              onClick={() => jumpTo(id)}
            >
              {label}
              {count !== undefined && <span className="saker-nums">{count}</span>}
            </button>
          ))}
        </nav>
      )}
      <ScrollArea className="min-h-0 flex-1 [&_[data-radix-scroll-area-viewport]]:overscroll-contain [&_[data-radix-scroll-area-viewport]>div]:!block">
        <div className="min-w-0 space-y-3 p-3 text-caption leading-[1.55]">
          <div id="graph-node-overview" tabIndex={-1} className="min-w-0 scroll-m-4 space-y-2 outline-none">
            <h2 className="saker-break text-[16px] font-semibold leading-[1.4] text-ink">{heading}</h2>
            {summary.length > 0 && (
              <section aria-label="摘要" className="min-w-0 space-y-1.5 text-body leading-[1.6] text-ink-2">
                {summary.map((paragraph, index) => (
                  <p key={index} className={cn('break-words', paragraph.structured ? 'whitespace-pre-line' : 'whitespace-normal')}>
                    {paragraph.text}
                  </p>
                ))}
              </section>
            )}
            {intentTextOmitted && !fullIntent && (intentText.loading || intentText.refreshing) && (
              <div role="status" className="text-caption text-ink-3">正在读取完整说明…</div>
            )}
            {intentTextOmitted && intentText.error && (
              <Callout tone="warning">
                完整说明读取失败，当前显示图谱快照。{intentText.error}
                <Button size="xs" variant="outline" className="ml-2" onClick={intentText.reload}>重试</Button>
              </Callout>
            )}
          </div>

          {docText && !detail.loading && (
            <Section
              title="详情 / 复现"
              extra={
                docLong ? (
                  <Button
                    size="xs"
                    variant="ghost"
                    aria-expanded={!docCollapsed}
                    onClick={() => setDocCollapsed((v) => !v)}
                  >
                    {docCollapsed ? '展开全文' : '收起'}
                  </Button>
                ) : undefined
              }
            >
              <pre
                className={cn(
                  'saker-mono saker-break overflow-auto whitespace-pre-wrap rounded-lg border border-hairline bg-surface-2 p-3 text-[13px] leading-[1.7]',
                  docCollapsed ? 'max-h-40' : 'max-h-[70vh]',
                )}
              >
                {docText}
              </pre>
            </Section>
          )}

          {relations && relationCount > 0 && onSelectRelation && (
            <Section id="graph-node-relations" title="当前图谱关系">
              <dl className="saker-node-relations" data-testid="graph-node-relations">
                {relations.map(group => (
                  <div key={group.label}>
                    <dt>{group.label}</dt>
                    <dd>
                      {group.nodes.map(related => (
                        <button
                          key={related.id}
                          type="button"
                          onClick={() => onSelectRelation(related.id)}
                        >
                          <span className="saker-break min-w-0 flex-1">{related.label}</span>
                          <ArrowUpRight aria-hidden="true" className="size-3.5 shrink-0" />
                        </button>
                      ))}
                    </dd>
                  </div>
                ))}
              </dl>
            </Section>
          )}
          {intent && node.aggregate && (
            <ProducedFacts intentID={intent.id} counts={node.aggregate} facts={facts} onSelectFact={onSelectFact} />
          )}

          {node.subagent && (
            <div className="space-y-3">
              <div className="space-y-1 rounded-lg border border-hairline bg-surface-1/60 p-3">
                <Prop label="状态" value={node.subagent.statusLabel} />
                <Prop label="模式" value={node.subagent.mode ?? '未记录'} />
                <Prop label="Tokens" value={node.subagent.usage.usage_known ? fmtInt(node.subagent.usage.tokens ?? 0) : '未上报'} />
                {(node.subagent.usage.usage_missing ?? 0) > 0 && (
                  <Prop label="未上报用量的请求" value={fmtInt(node.subagent.usage.usage_missing!)} />
                )}
              </div>
              {node.subagent.gap && <Callout tone="info">{node.subagent.gap}</Callout>}
              <Prop label="会话 ID" value={node.subagent.session_id} />
              {onOpenRun && (
                <Button size="xs" variant="outline" onClick={() => onOpenRun(node.subagent!.runID)}>
                  查看父运行
                </Button>
              )}
            </div>
          )}
          {intent && (
            <IntentExecutor
              intentID={intent.id}
              run={latestRun}
              onOpenRun={onOpenRun}
              onOpenConversation={onOpenParticipantConversation}
            />
          )}
          {intent && <IntentPlanEditor intent={intent} onSaved={onChanged} />}

          {intent && node.stopped && (
            <CancelReasonCallout
              run={latestRun?.status === 'canceled' ? latestRun : undefined}
              stoppedBy={intent.stopped_by}
              stoppedReason={intent.stopped_reason}
            />
          )}
          {showReadiness && (readiness.data || readiness.error) && (
            <Callout tone="info" className="leading-relaxed">
              <div className="text-[12px] font-semibold">{readiness.error ? '暂时无法读取挂载事实的现状' : '挂载的事实'}</div>
              <div className="mt-1 text-[11px] text-ink-3">按当前账本显示每条事实的现状。</div>
              <div className="mt-1 space-y-1">
                {readinessPremises ? (
                  <>
                    {readinessPremises.length === 0 && <div className="text-[12px]">授权首轮探测，没有挂载事实。</div>}
                    {readinessPremises.map((p) => (
                      <div key={p.id} className="text-[12px]">
                        <button className="text-left underline underline-offset-2" onClick={() => onSelectFact(p.id)}>{p.title || p.id}</button>
                        <span> · {focusStatusLabel(p.status)} · 断言 v{p.claim_version ?? '?'} · 原件{integrityLabel(p.integrity)}</span>
                        {p.reason && <div className="text-warning">{p.reason}</div>}
                        {p.notice && <div className="text-ink-3">{p.notice}</div>}
                        {p.review_id && <div className="text-ink-3">独立核验收据已绑定本版断言；原件完整性另行检查。</div>}
                      </div>
                    ))}
                  </>
                ) : (
                  <div className="text-[12px] text-warning">挂载事实清单没读全：服务端没有返回条目，这里不能说「没有挂载事实」。</div>
                )}
              </div>
            </Callout>
          )}

          {isFact && detailBusy && !detailView && (
            <Section title="事实详情">
              <EmptyLine>正在读取这条事实的详情…</EmptyLine>
            </Section>
          )}
          {isFact && !detailBusy && detail.error && (
            <Section title="事实详情">
              <EmptyLine>
                这条事实的详情没读全：{detail.error}
                {detailView ? '。下面保留上次读到的内容。' : ''}
              </EmptyLine>
              <Button size="xs" variant="outline" className="mt-1" onClick={detail.reload}>
                重试读取
              </Button>
            </Section>
          )}
          {isFact && detailShort && (
            <Section title="事实详情">
              <EmptyLine>
                这条事实的详情没读全：缺少{detailMissing.join('、')}。上面显示的是图谱里的记录，
                不能据此判断复核与证据。
              </EmptyLine>
              <Button size="xs" variant="outline" className="mt-1" onClick={detail.reload}>
                重试读取
              </Button>
            </Section>
          )}

          {isFact && detailFact && detailReviews && (
            <div tabIndex={-1} id="graph-node-reviews" className="scroll-m-4 border-t border-hairline pt-3 focus-visible:outline-ring">
              <FactClaimDetail fact={detailFact} reviews={detailReviews} currentFacts={facts} />
            </div>
          )}

          {isFact && detailFact && claimVersion && claimVersion !== (detailFact.claim_version ?? 0) && (
            <Callout tone="warning">
              深链指定断言 v{claimVersion}，当前断言是 v{detailFact.claim_version ?? 0}。
              这里显示的是当前记录；旧版本正文在下方对照区选择该版本后读取。
            </Callout>
          )}

          {isFact && detailEvidence && (
            <Section id="graph-node-evidence" title={`证据（${detailEvidence.length}）`}>
              {detailEvidence.length === 0 && (
                <EmptyLine>没有证据引用：需要证明这条断言时，证据会以文件/请求记录出现在这里。</EmptyLine>
              )}
              {detailEvidence.map((ev) => (
                <div
                  key={ev.id}
                  className="flex items-center gap-1.5 rounded-lg border border-hairline px-1.5 transition-colors hover:border-ink-3/40 hover:bg-surface-2/60"
                >
                  <button
                    type="button"
                    onClick={() => setPreview(evidencePreviewFile(ev))}
                    title="点击预览"
                    className="flex min-w-0 flex-1 items-center gap-1.5 py-1.5 text-left"
                  >
                    <Eye className="h-3.5 w-3.5 shrink-0 text-ink-3" />
                    <span className="saker-break min-w-0 flex-1 text-caption font-medium text-ink" title={ev.uri}>
                      {evidencePreviewFile(ev).name}
                    </span>
                  </button>
                  <span className="saker-nums shrink-0 font-mono text-[11px] text-ink-3">
                    {fmtBytes(ev.size)}
                  </span>
                  <a
                    href={api.evidenceDownloadURL(ev.id)}
                    download={ev.name || ev.uri.split('/').pop() || undefined}
                    title="下载原文件"
                    aria-label={`下载 ${ev.uri}`}
                    className="shrink-0 rounded px-1.5 py-1 text-ink-3 transition-colors hover:bg-surface-2 hover:text-primary"
                  >
                    <Download className="h-3.5 w-3.5" />
                  </a>
                </div>
              ))}
            </Section>
          )}

          {isFact && detailFact && (
            <details className="saker-node-compare group" open={!!compareWith || !!claimVersion}>
              <summary>
                <ChevronRight aria-hidden="true" className="size-4 transition-transform group-open:rotate-90" />
                对照与断言历史
              </summary>
              <FactCompare key={compareKey} claimVersion={claimVersion} fact={detailFact}
                initialWith={compareWith} initialWithClaim={compareWithClaim} />
              <FactRevisions key={detailFact.id} fact={detailFact} />
            </details>
          )}

          {fact && (
            <Section title="事实元数据">
              <Prop
                label="置信"
                value={
                  fact.declared_confidence
                    ? `${fact.declared_confidence}${fact.confidence_state === 'legacy_unrecorded' ? '（历史兼容，未确认显式声明）' : ''}`
                    : '未声明'
                }
              />

              <Prop
                label="等级"
                mono={false}
                value={
                  fact.severity ? (
                    <Badge size="sm" variant={severityVariant(fact.severity)}>{severityLabel(fact.severity)}</Badge>
                  ) : (
                    <span className="text-ink-3">未标注</span>
                  )
                }
              />
              {fact.severity_basis && (
                <Prop
                  label="等级依据"
                  mono={false}
                  value={<span className="whitespace-pre-wrap break-words">{fact.severity_basis}</span>}
                />
              )}
              <Prop
                label="证明"
                value={
                  fact.proof
                    ? `${fact.proof}${fact.proof_state === 'legacy_unrecorded' ? '（历史兼容，未确认显式声明）' : ''}`
                    : '未记录'
                }
              />
              <Prop label="创建" value={fmtTime(fact.created_at)} />
              {detailFact && <FactClaimProvenance fact={detailFact} />}
            </Section>
          )}

          {isFact && detailRefs.length > 0 && (
            <Section title={`出处（打不开，${detailRefs.length}）`}>
              {detailRefs.map((ref, i) => (
                <div
                  key={`${ref.scheme}:${ref.locator}:${i}`}
                  className="flex items-center gap-1.5 rounded-lg border border-dashed border-hairline px-2 py-1.5"
                >
                  <span className="shrink-0 rounded bg-surface-2 px-1.5 font-mono text-[11px] text-ink-3">
                    {ref.scheme}
                  </span>
                  <span className="saker-break min-w-0 flex-1 font-mono text-[11px] text-ink-2">{ref.locator}</span>
                </div>
              ))}
              <div className="text-[11px] leading-relaxed text-ink-3">
                出处只说明"从哪来"，不能当已证实——报告里它只会出现在范围与限制。
              </div>
            </Section>
          )}

          {intent && (
            <Section id="graph-node-intent" title="运行信息">
              <Prop label="尝试" value={fmtInt(intent.attempts)} />
              {intent.node && <Prop label="节点" value={intent.node} title="执行节点" />}
              {node.model && (
                <Prop
                  label="模型"
                  value={node.model}
                  title="实际使用的模型"
                />
              )}
              <Prop
                label="发起"
                value={originWho}
                mono={false}
                title={intent.created_by_participant_id ? `created_by_participant_id = ${intent.created_by_participant_id}` : '旧数据没有记录发起者'}
              />
              {intent.updated_at && <Prop label="更新" value={fmtTime(intent.updated_at)} />}
              <Prop
                label="计划正文"
                value={`v${intent.edit_version ?? 0}${intent.edited_by ? ` · ${intent.edited_by}` : ''}`}
                title="标题/说明/验收标准的版本；派发前可编辑，派发后正文随任务书归档"
              />
            </Section>
          )}
          {helpers && helpers.calls > 0 && (
            <Section title="本轮助手">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[12px] text-ink-2">
                <span className="saker-nums">{`调用 ${fmtInt(helpers.calls)} 次`}</span>
                <span className="saker-nums">{`活跃 ${fmtInt(helpers.active)}`}</span>
                <span className="saker-nums">{`累计 ${helperDuration(helpers.durationMs)}`}</span>
              </div>
              <div className="text-[11px] leading-relaxed text-ink-3">
                助手归父回合管理，不登记 run/usage、不产生事实；结论仍由本意图声明。
              </div>
            </Section>
          )}
          {(node.warnings?.length ?? 0) > 0 && (
            <details className="group rounded-lg border border-warning/25 bg-warning/[0.07] px-2.5 py-2">
              <summary className="flex cursor-pointer select-none items-center gap-1.5 text-[12px] font-medium text-warning">
                ⚠ 告警（{node.warnings!.length}）
                <span className="ml-auto text-[11px] font-normal text-ink-3 group-open:hidden">展开</span>
                <span className="ml-auto hidden text-[11px] font-normal text-ink-3 group-open:inline">收起</span>
              </summary>
              <div className="mt-1.5 space-y-1">
                {node.warnings!.map((w, i) => (
                  <div key={i} className="saker-break text-[12px] leading-relaxed text-ink-2">
                    {/subagent/i.test(w) && (
                      <Badge size="sm" variant="warning" className="mr-1">
                        原生 subagent
                      </Badge>
                    )}
                    {w}
                  </div>
                ))}
              </div>
            </details>
          )}
          {intent?.park_reason && (
            <Callout tone="warning" className="leading-relaxed">
              停放理由：{intent.park_reason}
            </Callout>
          )}
          {intent?.status === 'parked' &&
            (intent.parked_premise_fact_ids?.length ?? 0) > 0 &&
            parkedPremisesReady(intent.parked_premise_fact_ids, readinessPremises) && (
              <Callout tone="info" className="leading-relaxed">
                <div className="flex flex-wrap items-center gap-2">
                  <span>停放时失效的挂载事实已被更正；可重开继续，或确认已并入其他意图。</span>
                  <Button
                    size="xs"
                    variant="soft"
                    disabled={busy}
                    onClick={() => run(() => api.reopenIntent(intent.id), '已重开')}
                  >
                    重开
                  </Button>
                </div>
              </Callout>
            )}
          {intent?.doc && (
            <pre className="saker-mono saker-break max-h-32 overflow-auto whitespace-pre-wrap rounded-lg border border-hairline bg-surface-2 p-2.5 text-[11px] leading-relaxed text-ink-2">
              {intent.doc}
            </pre>
          )}

          {intent && (
            <IntentContextEditor intent={intent} onSaved={onChanged} onSelectFact={onSelectFact} />
          )}

          {intent && latestRun && (
            <details className="group rounded-lg border border-hairline bg-surface-2/40 px-2.5 py-2">
              <summary className="cursor-pointer text-[12px] font-medium text-ink-2 transition-colors hover:text-ink">
                本次运行读到的版本（{latestRun.id}）
              </summary>
              <div className="mt-1.5">
                <RunEvidenceView run={latestRun} facts={facts} onSelectFact={onSelectFact} />
              </div>
            </details>
          )}

          {usage.data && (
            <Section title="token 用量">
              {usageDirect ? (
                <div className="flex flex-wrap gap-x-3 gap-y-1 font-mono text-[12px] text-ink-2">
                  <span className="saker-nums">直接 {fmtInt(usageDirect.total_tokens)} tok</span>
                  <span className="saker-nums">{usageDirect.runs} run</span>
                  {usageDirect.unknown_usage_runs > 0 && (
                    <span className="text-ink-3">{usageDirect.unknown_usage_runs} 个用量未知</span>
                  )}
                </div>
              ) : (
                <EmptyLine>用量没读全：服务端没有返回意图用量，这里不显示 0。</EmptyLine>
              )}
            </Section>
          )}

          {intent && (
            <div className="rounded-lg border border-hairline bg-surface-2/40 px-2.5 py-2">
              <div className="flex items-center gap-1.5">
                <span className="saker-eyebrow normal-case tracking-normal text-ink-2">新执行者接班</span>
                <Badge size="sm" variant="muted">交接 v{handoffVersion ?? intent.handoff_version ?? 0}</Badge>
                {<Button
                  size="xs"
                  variant="outline"
                  className="ml-auto"
                  onClick={() => setHandoffOpen((v) => !v)}
                >
                  换新执行者
                </Button>}
              </div>
              {handoffOpen && (
                <div className="mt-1.5 space-y-1.5">
                  <Input
                    value={handoffNote}
                    onChange={(e) => setHandoffNote(e.target.value)}
                    placeholder="交接说明（已确认事实、做过但无效的尝试、下一步）"
                    className="h-8 text-[12px]"
                  />
                  <div className="flex gap-1.5">
                    <Button size="xs" onClick={() => void doHandoff()} disabled={busy}>
                      交接并接班
                    </Button>
                    <Button size="xs" variant="ghost" onClick={() => setHandoffOpen(false)}>
                      取消
                    </Button>
                  </div>
                  <div className="text-ink-3">
                    会停掉当前 run、撤销旧身份，由新执行者用同一统一模型连接继续，并携带事实/证据与等待项快照；旧对话不会复制过去。
                  </div>
                </div>
              )}
            </div>
          )}

          {intent?.notes && intent.notes.length > 0 && (
            <Section title={`备注（决策记录，${intent.notes.length}）`}>
              {intent.notes.map((n, i) => (
                <div key={`${n.at}:${i}`} className="rounded-lg border border-hairline px-2.5 py-2">
                  <div className="flex items-center gap-1.5 text-[11px] text-ink-3">
                    <Badge size="sm" variant={n.kind === 'retry' || n.kind === 'restart' || n.kind === 'review' ? 'warning' : 'info'}>
                      {n.kind === 'retry' ? '重派' : n.kind === 'restart' ? '重启' : n.kind === 'steer' ? '续话' : n.kind === 'review' ? '复核' : n.kind}
                    </Badge>
                    <span className="saker-nums font-mono">{fmtTime(n.at)}</span>
                    {n.ref_fact && <span className="ml-auto truncate font-mono">依据 {n.ref_fact}</span>}
                  </div>
                  <div className="saker-break mt-1 line-clamp-3 text-[12px] leading-relaxed text-ink-2" title={n.text}>
                    {n.text}
                  </div>
                </div>
              ))}
              <div className="text-[11px] leading-relaxed text-ink-3">
                这是操作员/指挥官给本轮的解释，不会进入执行者的约束段。
              </div>
            </Section>
          )}

          {intent?.interjections && intent.interjections.length > 0 && (
            <Section title={`插话记录（${intent.interjections.length}）`}>
              {intent.interjections.map((it, i) => (
                <div key={`${it.at}:${i}`} className="rounded-lg border border-hairline px-2.5 py-2">
                  <div className="flex items-center gap-1.5 text-[11px] text-ink-3">
                    <span className="saker-nums font-mono">{fmtTime(it.at)}</span>
                    {it.interrupt && (
                      <Badge size="sm" variant="warning">
                        打断
                      </Badge>
                    )}
                    {it.message_id && <span className="ml-auto truncate font-mono">{it.message_id}</span>}
                  </div>
                  <div className="saker-break mt-1 line-clamp-3 text-[12px] leading-relaxed text-ink-2" title={it.text}>
                    {it.text}
                  </div>
                </div>
              ))}
            </Section>
          )}

          {goal && (
            <Section
              title="目标"
              extra={
                <Badge size="sm" variant={goal.met ? 'success' : 'warning'}>
                  {goal.closed ? '已关闭' : goal.met ? '已达成' : '未达成'}
                </Badge>
              }
            >
              <div className="saker-break text-[12.5px] font-medium leading-relaxed text-ink">{goal.statement}</div>
              {goal.start ? (
                <div className="saker-break mt-1 whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2">
                  起点：{goal.start}
                </div>
              ) : goal.quantified_target ? (
                <div className="saker-break mt-1 whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2">
                  口径：{goal.quantified_target}
                </div>
              ) : null}
              <Prop
                label="时间"
                value={goal.completed_at ? `达成于 ${fmtTime(goal.completed_at)}` : `创建于 ${fmtTime(goal.created_at)}`}
                mono={false}
              />
              {goal.met && (
                <div className="mt-1.5 space-y-1.5 border-t border-hairline pt-2">
                  <div className="saker-eyebrow normal-case tracking-normal text-ink-2">为什么达成</div>
                  {goal.note ? (
                    <div className="saker-break whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2">
                      {goal.note}
                    </div>
                  ) : (
                    <div className="text-[12px] italic text-ink-3">达成理由未记录</div>
                  )}
                  <div className="saker-eyebrow normal-case tracking-normal text-ink-2">
                    依据
                  </div>
                  {goalRefs.length > 0 ? (
                    <div className="space-y-0.5">
                      {goalRefs.map(({ id, fact: refFact }) => (
                        <button
                          key={id}
                          type="button"
                          onClick={() => onSelectFact(refFact?.id ?? id)}
                          className="flex w-full items-start gap-1.5 rounded px-1.5 py-1 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          title={refFact ? `${id} · ${refFact.title}` : `${id}（事实不在当前列表）`}
                        >
                          <span className="shrink-0 pt-px font-mono text-[11px] leading-relaxed text-info">{id}</span>
                          <span className="saker-break min-w-0 flex-1 text-[12px] text-ink-2">
                            {refFact?.title ?? '事实不在当前列表'}
                          </span>
                        </button>
                      ))}
                    </div>
                  ) : (
                    <div className="font-mono text-[11px] text-ink-3">
                      {goal.evidence_id ? `证据 ${goal.evidence_id}` : '未记录依据'}
                    </div>
                  )}

                  {goal.receipt_stale && (
                    <Callout tone="warning" className="mt-1.5 leading-relaxed">
                      <div className="text-[12px] font-semibold">
                        收据过时：所依据事实已更新，需重新判断（历史完成证明保留）
                      </div>
                      {(goal.receipt_changed ?? []).length > 0 && (
                        <div className="mt-1 flex flex-wrap items-center gap-1 text-[11px]">
                          <span className="text-ink-3">变更事实</span>
                          {goal.receipt_changed!.map((fid) => (
                            <button
                              key={fid}
                              type="button"
                              onClick={() => onSelectFact(fid)}
                              className="rounded border border-warning/40 bg-warning/10 px-1.5 font-mono text-[11px] leading-4 text-warning transition-colors hover:border-warning/70 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                              title={`在图谱中打开事实 ${fid}`}
                            >
                              {fid}
                            </button>
                          ))}
                        </div>
                      )}
                      <div className="mt-1 text-[11px] text-ink-3">
                        目标仍记为已达成；历史盖章不会被自动撤销。
                      </div>
                    </Callout>
                  )}
                </div>
              )}
            </Section>
          )}

          {!node.subagent && <div className="space-y-2 border-t border-hairline pt-3">
            <div className="text-[12px] font-semibold text-ink">操作</div>
            <div className="flex flex-wrap gap-2">

            {intent && intent.status === 'pending' && (
              <Button size="xs" variant="soft" disabled={busy} onClick={() => run(() => api.runIntent(intent.id), '已派发')}>
                <Play className="h-3.5 w-3.5" /> 派发
              </Button>
            )}
            {intent && intent.status === 'running' && (
              <Button size="xs" variant="soft" disabled={busy} onClick={openIntervene}>
                <Send className="h-3.5 w-3.5" /> 干预
              </Button>
            )}
            {intent && intent.status === 'parked' && (
              <Button size="xs" variant="ghost" disabled={busy} onClick={() => run(() => api.reopenIntent(intent.id), '已重开')}>
                <RotateCcw className="h-3.5 w-3.5" /> 重开
              </Button>
            )}
            {intent && (intent.status === 'pending' || intent.status === 'parked') && (
              <Button
                size="xs"
                variant="outline"
                disabled={busy}
                onClick={() => setRetrying(true)}
                title="重试：可续跑原会话（保留记忆）或重派新会话（丢弃记忆），都会重投未确认消息"
              >
                <RefreshCw className="h-3.5 w-3.5" /> 重试
              </Button>
            )}
            {intent && (intent.status === 'done' || intent.status === 'parked' || isIntentStopped(intent)) && (
              <Button
                size="xs"
                variant="outline"
                disabled={busy}
                onClick={() =>
                  run(
                    () => api.continueIntent(intent.id),
                    '已续跑：同一会话继续（未重发任务书）',
                  )
                }
                title="同一会话继续，不重发任务书；没有原会话会报 continue_unavailable，用重试新会话"
              >
                <RefreshCw className="h-3.5 w-3.5" /> 续跑
              </Button>
            )}
            {intent && intent.status !== 'parked' && intent.status !== 'done' && (
              <Button
                size="xs"
                variant="ghost"
                disabled={busy}
                title={
                  intent.status === 'running'
                    ? '停放：先取消当前运行，结算后落为停放（理由必填）'
                    : '停放：写清理由，搁置并移出工作视图'
                }
                onClick={() => setParking((v) => !v)}
              >
                停放
              </Button>
            )}

            {fact && REVIEWABLE_FACT_KINDS.has(fact.kind) && !fact.withdrawn && (
              <Button size="xs" variant="soft" disabled={busy} onClick={() => run(() => api.verifyFact(fact.id), '已排入核验')}>
                <ShieldCheck className="h-3.5 w-3.5" /> 核验
              </Button>
            )}
            {fact && REVIEWABLE_FACT_KINDS.has(fact.kind) && !fact.withdrawn && (
              <Button size="xs" variant="ghost" disabled={busy} onClick={() => setRejecting((v) => !v)}>
                <ShieldX className="h-3.5 w-3.5" /> 判定不成立
              </Button>
            )}

            {fact && !fact.withdrawn && (
              <Button size="xs" variant="ghost" disabled={busy} onClick={() => setWithdrawing((v) => !v)}>
                <ShieldX className="h-3.5 w-3.5" /> 撤回记录
              </Button>
            )}
            </div>
          </div>}

          {intervening && intent && intent.status === 'running' && (
            <div className="space-y-2 rounded-lg border border-primary/25 bg-primary/[0.05] p-2.5">
              <ToggleGroup ariaLabel="沟通方式" value={interveneMode} onValueChange={value => setInterveneMode(value as typeof interveneMode)}>
                <ToggleGroupItem value="say">插话</ToggleGroupItem>
                <ToggleGroupItem value="steer">中断续话</ToggleGroupItem>
              </ToggleGroup>
              <div className="text-ink-3">
                {interveneMode === 'say'
                  ? '进入当前 run，不取消、不重开；默认在下一轮模型调用前生效。不设硬上限，但每条会多一轮模型步。'
                  : '取消当前 run，用同一轨迹开一个新 turn；已写出的证据保留。steer 每意图最多 3 次。'}
              </div>
              <Input
                value={interveneText}
                onChange={(e) => setInterveneText(e.target.value)}
                placeholder={
                  interveneMode === 'say'
                    ? '例如：停止铺路径字典，收窄到登录口'
                    : '例如：先停，换到 /portal/login 登录口做单变量差分'
                }
                className="h-8 text-[12px]"
                maxLength={500}
              />
              <Input
                value={refFact}
                onChange={(e) => setRefFact(e.target.value)}
                placeholder="依据事实 id（可选，如 f_xxx）"
                className="h-8 font-mono text-[11px]"
              />
              {interveneMode === 'say' && (
                <label className="flex items-center gap-2 text-[12px] text-ink-2">
                  <input
                    type="checkbox"
                    className="h-3.5 w-3.5 accent-primary"
                    checked={interrupt}
                    onChange={(e) => setInterrupt(e.target.checked)}
                  />
                  打断当前模型请求（只跳过尚未开始的工具）
                </label>
              )}
              <div className="flex items-center gap-1.5">
                <Button size="xs" disabled={busy || !interveneText.trim()} onClick={sendIntervene}>
                  {interveneMode === 'say' ? '发送到当前 run' : '中断并续话'}
                </Button>
                <span className="text-[11px] text-ink-3">
                  {interveneMode === 'say'
                    ? `${intent.say_count ?? 0} 次（不限）`
                    : `${intent.steer_count ?? 0}/3`}
                </span>
              </div>
            </div>
          )}

          {rejecting && fact && (
            <div className="space-y-1">
              <Input
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder="为什么这条不成立（必填）"
                className="h-8 text-[12px]"
              />
              <Button
                size="xs"
                disabled={busy || !reason.trim()}
                onClick={async () => {
                  if (await submitReview('reject', reason.trim(), '已判定不成立')) {
                    setRejecting(false)
                    setReason('')
                  }
                }}
              >
                确认判定
              </Button>
            </div>
          )}

          {withdrawing && fact && (
            <div className="space-y-1">
              <Input
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder="为什么这条记录不应保留（必填）"
                className="h-8 text-[12px]"
              />
              <Button
                size="xs"
                disabled={busy || !reason.trim()}
                onClick={() =>
                  run(async () => {
                    await api.withdrawFact(fact.id, reason.trim())
                    setWithdrawing(false)
                    setReason('')
                  }, '已撤回')
                }
              >
                确认撤回
              </Button>
            </div>
          )}

          {parking && intent && intent.status !== 'parked' && intent.status !== 'done' && (
            <div className="space-y-1">
              <Input
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder="停放理由（必填）"
                className="h-8 text-[12px]"
              />
              <Button
                size="xs"
                disabled={busy || !reason.trim()}
                onClick={() =>
                  run(
                    async () => {
                      await api.parkIntent(intent.id, reason.trim())
                      setParking(false)
                      setReason('')
                    },
                    intent.status === 'running'
                      ? '已提交停放：正在取消当前运行，结算后落为停放'
                      : '已停放',
                  )
                }
              >
                确认停放
              </Button>
            </div>
          )}

          {note && <div className="rounded-lg border border-hairline bg-surface-2/50 px-2.5 py-2 text-[12px] leading-relaxed text-ink-2">{note}</div>}
        </div>
      </ScrollArea>

      {intent && (
        <RetryIntentDialog
          open={retrying}
          onOpenChange={setRetrying}
          intentId={intent.id}
          title={intent.title}
          onRetried={(r) => {
            setNote(
              `已重试（${r.resume ? '续跑原会话' : '重派新会话'}）：新 run ${r.run_id}，重投 ${r.redelivered} 条未确认消息。`,
            )
            onChanged()
          }}
        />
      )}

      <EvidencePreview file={preview} onOpenChange={(open) => !open && setPreview(null)} />
    </div>
  )
}

function isnStatus(s: string): boolean {
  return ['pending', 'running', 'waiting', 'done', 'parked'].includes(s)
}

export default GraphNodePanel
