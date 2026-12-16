import { errorText } from '@/lib/error-text'
import { useEffect, useMemo, useState } from 'react'
import {
  ChevronDown,
  Power,
  RefreshCw,
  RotateCcw,
  Search,
  Trash2,
  Users,
} from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  Field,
  Input,
  ScrollArea,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  Spinner,
  StatusIndicator,
  useConfirm,
  ToggleGroup,
  ToggleGroupItem,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { ApiError, api, formatIntentActionError } from '@/lib/api'
import {
  fmtInt,
  fmtTime,
  intentStopDetail,
  intentStopLabel,
  oneLine,
  statusKind,
  statusLabel,
  stopActorLabel,
} from '@/lib/format'
import { useLoad, usePoll, type AsyncState } from '@/lib/hooks'
import { sortWorkers, workerStopped } from '@/lib/worker-order'
import type {
  IntentStatus,
  PeerRule,
  WorkerView,
  WorkersResponse,
} from '@/lib/types'

/** Structured codes the server may attach; shown as a mono badge next to the prose. */
function ErrorLine({ error }: { error: unknown }) {
  if (!error) return null
  const code = error instanceof ApiError ? error.code : undefined
  return (
    <div role="alert" className="flex flex-wrap items-center gap-2 text-[12px] text-destructive">
      <span>{errorText(error)}</span>
      {code && (
        <Badge size="sm" variant="danger" className="font-mono">
          {code}
        </Badge>
      )}
    </div>
  )
}

/** Roster facet: parked directions stay out of the default working view and are
 *  only listed under the explicit 停放 filter where they can be reopened. */
type WorkerFacet = 'active' | 'running' | 'waiting' | 'stopped' | 'parked' | 'done'

const FACETS: { id: WorkerFacet; label: string }[] = [
  { id: 'active', label: '工作视图' },
  { id: 'running', label: '在跑' },
  { id: 'waiting', label: '待办' },
  { id: 'stopped', label: '已停止' },
  { id: 'done', label: '完成' },
  { id: 'parked', label: '已停放' },
]

function facetOf(w: WorkerView): Exclude<WorkerFacet, 'active'> {
  if (w.status === 'running') return 'running'
  // Parked is its own bucket, excluded from the working view: it is a recorded
  // decision to set work aside and stays inspectable/reopenable under 已停放.
  if (w.status === 'parked') return 'parked'
  if (w.status === 'done') return 'done'
  if (workerStopped(w)) return 'stopped'
  return 'waiting'
}

/**
 * Operator supervision of execution: inspect the roster, stop work and manage
 * model defaults and communication permissions. Workers are projections of
 * intents and their latest runs; they are not a separate staffing model.
 */
interface WorkerLinks {
  workerIntent?: string | null
  onClearWorker?: () => void
  onOpenIntent?: (id: string) => void
}

export function Workers({
  onOpenGraphIntent,
  onOpenRun,
  ...links
}: WorkerLinks & {
  /** Cross-page link (docs/34 §4): a worker's direction on the graph (`s:<id>`).
   *  Optional — without it no 图谱 entry is rendered. */
  onOpenGraphIntent?: (intentID: string) => void
  /** Cross-page link: this worker's latest run on the runs page. Optional. */
  onOpenRun?: (runID: string) => void
}) {
  const workers = usePoll(api.workers, 4000)
  return (
    <Page
      title="执行者"
      subtitle="每个执行者对应一条意图。续话或重试会产生新的运行记录。"
      scroll={false}
    >
      <div className="flex h-full min-h-0 flex-col gap-4 overflow-y-auto p-4 sm:p-5 xl:overflow-hidden xl:p-6">
        <div className="shrink-0 xl:min-h-0 xl:flex-1">
          <WorkerRoster
            key={links.workerIntent ?? 'roster'}
            {...links}
            workers={workers}
            onOpenGraphIntent={onOpenGraphIntent}
            onOpenRun={onOpenRun}
          />
        </div>
        {/* Policy configuration is not the live roster: it stays at the bottom,
            collapsed by default, so the page opens on the workers themselves.
            The panel keeps its own read/save state when expanded. */}
        <details className="saker-panel group max-h-[50dvh] shrink-0 overflow-y-auto rounded-xl">
          <summary className="flex cursor-pointer select-none items-center gap-2 px-4 py-3 text-[12px] text-ink-2 transition-colors hover:bg-surface-2/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
            <ChevronDown aria-hidden="true" className="h-3.5 w-3.5 text-ink-3 transition-transform group-open:rotate-180" />
            <span className="font-medium text-ink">协作策略</span>
            <span className="text-xs text-ink-3">消息授权（peer 策略）</span>
          </summary>
          <div className="border-t border-hairline p-3">
            <PeerPolicyPanel />
          </div>
        </details>
      </div>
    </Page>
  )
}

function WorkerRoster({
  workerIntent,
  onClearWorker,
  onOpenIntent,
  workers,
  onOpenGraphIntent,
  onOpenRun,
}: WorkerLinks & {
  workers: AsyncState<WorkersResponse>
  onOpenGraphIntent?: (intentID: string) => void
  onOpenRun?: (runID: string) => void
}) {
  const confirm = useConfirm()
  const [notice, setNotice] = useState('')
  const [fail, setFail] = useState<unknown>(null)
  const [query, setQuery] = useState('')
  const [facet, setFacet] = useState<WorkerFacet>('active')
  const [selected, setSelected] = useState<string | null>(workerIntent ?? null)
  const rows = sortWorkers(workers.data?.workers ?? [])
  const activeRows = rows.filter((w) => w.status !== 'parked')
  const parkedCount = rows.length - activeRows.length
  const running = rows.filter((w) => w.running).length
  const needle = query.trim().toLowerCase()
  const filtered = rows.filter((w) => {
    if (workerIntent) return w.intent_id === workerIntent
    if (facet === 'active') {
      if (w.status === 'parked') return false
    } else if (facetOf(w) !== facet) {
      return false
    }
    if (!needle) return true
    return [w.title, w.intent_id, w.participant_id, w.profile, w.resolved_profile, w.model, w.run_id, w.node]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
      .includes(needle)
  })

  async function kill(w: WorkerView) {
    const ok = await confirm({
      title: '终止这个执行者？',
      description: `${w.title}\n${w.intent_id}\n\n将取消当前运行，并在结算后停放这条意图。`,
      confirmLabel: '停止执行者',
      destructive: true,
    })
    if (!ok) return
    setFail(null)
    setNotice('')
    try {
      const res = await api.killWorker(w.intent_id)
      setNotice(
        `已停止执行者，意图 ${w.intent_id}${res.canceled ? '（run 已取消，结算后落为停放）' : '（无正在进行的运行，意图已停放）'}`,
      )
      workers.reload()
    } catch (e) {
      setFail(e)
    }
  }

  async function reopen(w: WorkerView) {
    setFail(null)
    setNotice('')
    try {
      await api.reopenIntent(w.intent_id)
      setNotice(`已重开 ${w.intent_id}，回到待办队列`)
      workers.reload()
    } catch (e) {
      setFail(new Error(formatIntentActionError(e)))
    }
  }

  const firstLoad = workers.loading && !workers.data

  return (
    <Panel
      title={workerIntent ? '关联执行者' : `执行者（${fmtInt(activeRows.length)}）`}
      className="flex min-h-0 flex-col xl:max-h-full"
      bodyClassName="flex min-h-0 flex-1 flex-col p-0"
      extra={!workerIntent && (
        <>
          <span className="saker-nums font-mono text-[11px] text-ink-3">在跑 {running}</span>
          {parkedCount > 0 && (
            <span className="saker-nums font-mono text-[11px] text-ink-3">· 已停放 {parkedCount}</span>
          )}
        </>
      )}
    >
      {workerIntent ? (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-hairline px-3 py-2 text-xs">
          <span className="saker-break">关联意图 <code>{workerIntent}</code></span>
          <Button size="xs" variant="outline" onClick={onClearWorker}>查看全部执行者</Button>
        </div>
      ) : (
        <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-hairline px-3 py-2">
          <div className="relative min-w-0 flex-1 basis-[160px]">
            <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索标题 / 意图 / 执行者 / 模型"
              className="h-8 pl-7 text-[12px]"
              aria-label="过滤执行者"
              type="search"
              inputMode="search"
              enterKeyHint="search"
              autoComplete="off"
              spellCheck={false}
            />
          </div>
          <ToggleGroup value={facet} onValueChange={value => setFacet(value as WorkerFacet)} ariaLabel="执行者状态"
            className="order-last grid w-full grid-cols-3 sm:inline-flex sm:w-auto lg:order-none">
            {FACETS.map(f => (
              <ToggleGroupItem key={f.id} value={f.id} className="px-1.5">
                {f.label}
                {f.id === 'parked' && parkedCount > 0 && <span className="saker-nums text-xs">{parkedCount}</span>}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <Button
            size="icon-sm"
            variant="outline"
            className="shrink-0"
            aria-label="刷新执行者名单"
            title="立即刷新（页面每 4 秒也会自动刷新）"
            onClick={() => workers.reload()}
          >
            <RefreshCw className={`h-3.5 w-3.5 ${workers.loading ? 'motion-safe:animate-spin' : ''}`} />
          </Button>
        </div>
      )}

      {(workers.error || fail || notice) && (
        <div className="shrink-0 space-y-2 border-b border-hairline p-3">
          {workers.error && (
            <Callout tone="destructive">
              <div className="flex flex-wrap items-center gap-2">
                <span>读执行者列表失败：{workers.error}</span>
                <Button size="xs" variant="outline" onClick={() => workers.reload()}>重试</Button>
              </div>
            </Callout>
          )}
          {notice && <Callout tone="success">{notice}</Callout>}
          <ErrorLine error={fail} />
        </div>
      )}

      {/* Radix sizes the viewport's content wrapper as a table so wide content
          can scroll sideways. This roster never scrolls sideways, and at 390 the
          table held each row at its 412px min-content inside a 358px card, which
          clipped the 图谱/运行 buttons. Block sizing lets the row shrink to the
          card; the same override is already used by the node panel and vulns. */}
      <ScrollArea className="min-h-0 flex-1 [&_[data-radix-scroll-area-viewport]>div]:!block">
        <div className="p-2" aria-busy={firstLoad}>
          {firstLoad && <SkeletonList count={4} />}
          {!firstLoad && workerIntent && !workers.error && !filtered.length && (
            <EmptyState compact icon={Users} title="没有找到这条意图的执行者" />
          )}
          {!firstLoad && !workerIntent && rows.length === 0 && (
            <EmptyState
              compact
              icon={Users}
              title="还没有执行者"
              description="意图开始执行后会出现在这里。可在图谱查看意图，或通过通信向指挥官补充意图要求。"
            />
          )}
          {!firstLoad && !workerIntent && rows.length > 0 && filtered.length === 0 && (
            <EmptyState
              compact
              icon={Users}
              title={facet === 'active' && !needle && parkedCount > 0 ? '当前工作视图没有执行者' : '没有匹配的执行者'}
              description={
                facet === 'active' && !needle && parkedCount > 0
                  ? `另有 ${parkedCount} 个已停放意图；已停放意图只在「已停放」筛选里查看或重开。`
                  : `当前过滤：${FACETS.find((f) => f.id === facet)?.label ?? '工作视图'}${needle ? ` · ${query.trim()}` : ''}`
              }
              action={
                facet === 'active' && !needle && parkedCount > 0 ? (
                  <Button size="sm" variant="outline" onClick={() => setFacet('parked')}>
                    查看已停放（{parkedCount}）
                  </Button>
                ) : (
                  <Button size="sm" variant="outline" onClick={() => { setQuery(''); setFacet('active') }}>
                    清除筛选
                  </Button>
                )
              }
            />
          )}
          {/* The roster is a real list: `ul/li` gives screen readers a count and
              a "list of N items" boundary, which the old stack of articles did
              not. The live region below announces filter results. */}
          <ul role="list" className="divide-y divide-hairline" aria-label="执行者名单">
            {filtered.map((w, index) => (
              <WorkerRow
                key={w.intent_id}
                w={w}
                defer={index >= 6}
                selected={selected === w.intent_id}
                onSelect={() => setSelected(selected === w.intent_id ? null : w.intent_id)}
                onKill={() => kill(w)}
                onReopen={() => reopen(w)}
                onOpenIntent={onOpenIntent}
                onOpenGraphIntent={onOpenGraphIntent}
                onOpenRun={onOpenRun}
              />
            ))}
          </ul>
          <p role="status" aria-live="polite" className="sr-only">
            显示 {filtered.length} / {rows.length} 名执行者
          </p>
          {rows.length > 0 && (
            <div className="px-1.5 py-2 font-mono text-[11px] text-ink-3">
              排序：在跑 → 已停止 → 待办/等待 → 完成（已停放归「已停放」筛选）；名单每 4 秒刷新
            </div>
          )}
        </div>
      </ScrollArea>
    </Panel>
  )
}

function WorkerRow({
  onOpenIntent,
  w,
  defer,
  selected,
  onSelect,
  onKill,
  onReopen,
  onOpenGraphIntent,
  onOpenRun,
}: {
  onOpenIntent?: (id: string) => void
  w: WorkerView
  /** Guide `defer-rendering-heavy-content`: only rows below the first viewport
   *  get `content-visibility: auto`; the first rows stay uncontained so the
   *  containment engine cannot slow down the initial paint. */
  defer: boolean
  selected: boolean
  onSelect: () => void
  onKill: () => void
  onReopen: () => void
  onOpenGraphIntent?: (intentID: string) => void
  onOpenRun?: (runID: string) => void
}) {
  const terminal = !w.can_kill
  const stopped = workerStopped(w)
  const stopAsIntent = {
    status: w.status as IntentStatus,
    stopped_by: w.stopped_by,
    stopped_reason: w.stopped_reason,
  }
  const stopBadge = stopped ? intentStopLabel(stopAsIntent) : ''
  const stopDetail = stopped ? intentStopDetail(stopAsIntent) : ''
  // A 2px rail carries the semantic colour in a small area; running is live,
  // stopped pending needs attention.
  const rail = w.running
    ? 'border-l-info/60'
    : stopped
      ? 'border-l-warning/60'
      : 'border-l-transparent'
  return (
    // `content-visibility: auto` on a roster row is safe here: nothing in this
    // view measures row geometry (no scroll anchoring / getBoundingClientRect),
    // and the paired intrinsic size is the two-line collapsed row, so the
    // scrollbar does not jump while the list is skipped off-screen.
    <li
      data-worker-id={w.intent_id}
      data-selected={selected ? 'true' : undefined}
      className={`border-l-2 transition-colors ${defer ? '[contain-intrinsic-size:auto_3.5rem] [content-visibility:auto]' : ''} ${rail} ${selected ? 'bg-surface-3/70' : 'hover:bg-surface-2/60'}`}
    >
      <div className="flex items-stretch gap-2 px-2.5 py-2 max-[640px]:flex-wrap max-[640px]:gap-y-1.5">
        <button
          type="button"
          onClick={onSelect}
          aria-expanded={selected}
          className="flex min-w-0 flex-1 flex-col justify-center gap-1 rounded-md px-1 py-0.5 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 max-[640px]:basis-full"
        >
          <span className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="saker-break text-sm font-semibold text-ink">执行者 <code>{w.participant_id || '未记录'}</code></span>
            <StatusIndicator
              compact
              className="shrink-0 whitespace-nowrap"
              status={stopped ? 'warning' : statusKind(w.status)}
              label={stopped ? stopBadge : statusLabel(w.status)}
            />
            {w.running && w.status !== 'running' && (
              <StatusIndicator compact className="shrink-0 whitespace-nowrap" status="running" label="运行中" />
            )}
          </span>
          <span className="saker-break text-[13px] leading-5 text-ink"><span className="mr-2 text-ink-3">意图</span>{w.title}</span>
          {stopped && w.stopped_reason && (
            <span className="flex min-w-0 items-center gap-2 text-xs leading-relaxed text-ink-3">
              <span className="shrink-0">{w.stopped_by ? `${stopActorLabel(w.stopped_by)}停止` : '上一轮运行失败'}</span>
              <span className="min-w-0 truncate" title={w.stopped_reason}>
                {oneLine(w.stopped_reason, 140)}
              </span>
            </span>
          )}
          {w.status === 'parked' && w.park_reason && (
            <span className="flex min-w-0 items-center gap-2 text-xs leading-relaxed text-ink-3">
              <span className="shrink-0">停放理由{w.stopped_by ? `（${stopActorLabel(w.stopped_by)}）` : ''}</span>
              <span className="min-w-0 truncate" title={w.park_reason}>
                {oneLine(w.park_reason, 140)}
              </span>
            </span>
          )}
          <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-3">
            <span className="min-w-0 truncate" title={w.intent_id}>意图 ID {w.intent_id}</span>
            {w.run_id && (
              <>
                <span aria-hidden className="text-ink-3/60">·</span>
                <span className="min-w-0 truncate" title={w.run_id}>最近运行 {w.run_id}</span>
                {w.run_status ? <span className="shrink-0">（{statusLabel(w.run_status)}）</span> : null}
              </>
            )}
            <span className="ml-auto shrink-0">创建 {fmtTime(w.created_at)}</span>
          </span>
        </button>
        <div className="flex shrink-0 flex-wrap items-center gap-1 self-center max-[640px]:w-full max-[640px]:justify-end">
          {onOpenIntent && (
            <Button size="xs" variant="ghost" data-testid="worker-open-intent" onClick={() => onOpenIntent(w.intent_id)}>
              查看意图
            </Button>
          )}
          {onOpenGraphIntent && w.intent_id && (
            <Button
              size="xs"
              variant="ghost"
              data-testid="worker-open-graph"
              title="在图谱中选中这个意图"
              onClick={() => onOpenGraphIntent(w.intent_id)}
            >
              图谱
            </Button>
          )}
          {onOpenRun && w.run_id && (
            <Button
              size="xs"
              variant="ghost"
              data-testid="worker-open-run"
              title="查看最近一次运行记录"
              onClick={() => onOpenRun(w.run_id!)}
            >
              最近运行
            </Button>
          )}
          {w.status === 'parked' ? (
            <Button
              size="xs"
              variant="outline"
              className="shrink-0"
              title="重开：将已停放意图放回待办队列"
              onClick={onReopen}
            >
              <RotateCcw className="h-3 w-3" />
              重开
            </Button>
          ) : (
            <Button
              size="xs"
              variant="outline"
              className={terminal ? 'shrink-0' : 'shrink-0 border-destructive/30 text-destructive hover:border-destructive/50 hover:bg-destructive/10 hover:text-destructive'}
              disabled={terminal}
              title={terminal ? '执行者已结束' : '停止执行者，取消当前运行并停放意图'}
              onClick={onKill}
            >
              <Power className="h-3 w-3" />
              停止
            </Button>
          )}
        </div>
      </div>

      {selected && (
        <div className="space-y-1.5 border-t border-hairline px-3 py-2">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] text-ink-3">
            {w.profile && <span>profile {w.profile}</span>}
            {w.resolved_profile && w.resolved_profile !== w.profile && (
              <span title="run 实际解析到的模型配置">实际 {w.resolved_profile}</span>
            )}
            {w.model && <span>模型 {w.model}</span>}
            {w.node && <span>节点 {w.node}</span>}
          </div>
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] text-ink-3">
            {w.created_by_participant_id && <span>创建者 {w.created_by_participant_id}</span>}
            {w.last_event_kind && <span className="uppercase tracking-wide">{w.last_event_kind}</span>}
            {w.last_event_at && <span className="ml-auto">{fmtTime(w.last_event_at)}</span>}
          </div>
          <div className="flex items-start gap-2 text-xs leading-relaxed text-ink-2">
            <span className="shrink-0 text-ink-3">最近事件</span>
            <span className="saker-break min-w-0 flex-1">{oneLine(w.last_event_text ?? '', 220) || '—'}</span>
          </div>
          {stopped && (
            <div className="flex items-start gap-2 text-xs leading-relaxed text-ink-2">
              <span className="shrink-0 text-ink-3">{w.stopped_by ? '停止原因' : '上轮失败'}</span>
              <span className="saker-break min-w-0 flex-1">{stopDetail}</span>
            </div>
          )}
          {w.status === 'parked' && w.park_reason && (
            <div className="flex items-start gap-2 text-xs leading-relaxed text-ink-2">
              <span className="shrink-0 text-ink-3">停放理由</span>
              <span className="saker-break min-w-0 flex-1">
                {w.stopped_by ? `${stopActorLabel(w.stopped_by)}：` : ''}
                {w.park_reason}
                {w.parked_at ? `（${fmtTime(w.parked_at)}）` : ''}
              </span>
            </div>
          )}
        </div>
      )}
    </li>
  )
}

function PeerPolicyPanel() {
  const peers = useLoad(api.peers, [])
  const people = usePoll(api.participants, 8000)
  const [mode, setMode] = useState<'open' | 'allowlist'>('open')
  const [rows, setRows] = useState<PeerRule[]>([])
  const [busy, setBusy] = useState(false)
  const [fail, setFail] = useState<unknown>(null)
  const [notice, setNotice] = useState('')

  // The server is the source of truth; reset the editor whenever it answers.
  useEffect(() => {
    if (!peers.data) return
    setMode(peers.data.mode === 'allowlist' ? 'allowlist' : 'open')
    setRows(peers.data.peer_policy.allow ?? [])
  }, [peers.data])

  const participantRows = people.data ?? []
  const options = useMemo(() => {
    const seen = new Set(participantRows.map((p) => p.id))
    const extras = rows
      .flatMap((r) => [r.from, r.to])
      .filter((v) => v && !seen.has(v))
      .map((id) => ({ id, title: id }))
    return [...participantRows.map((p) => ({ id: p.id, title: p.title })), ...extras]
  }, [participantRows, rows])

  function addRow() {
    setRows((cur) => [...cur, { from: '', to: '' }])
  }

  function setRow(i: number, patch: Partial<PeerRule>) {
    setRows((cur) => cur.map((r, idx) => (idx === i ? { ...r, ...patch } : r)))
  }

  function removeRow(i: number) {
    setRows((cur) => cur.filter((_, idx) => idx !== i))
  }

  async function save() {
    if (mode === 'allowlist') {
      const incomplete = rows.some((r) => !r.from || !r.to)
      if (incomplete) {
        setFail(new Error('每条规则都要选 from 与 to；不完整的行请删除'))
        return
      }
      const self = rows.find((r) => r.from === r.to)
      if (self) {
        setFail(new Error('from 与 to 不能是同一个人（自己发给自己在服务端也会被拒）'))
        return
      }
    }
    setBusy(true)
    setFail(null)
    setNotice('')
    try {
      const clean = rows.filter((r) => r.from && r.to)
      const res = await api.savePeers({ mode, allow: mode === 'allowlist' ? clean : [] })
      peers.setData(res)
      setNotice(`已保存：mode=${res.mode}${res.mode === 'allowlist' ? `，${clean.length} 条有向规则` : ''}`)
    } catch (e) {
      setFail(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-3">
      <Field
        label="模式"
        hint="open：同项目任意参与者可互发；allowlist：只允许下面列出的有向 from→to（commander 与发给自己除外）"
      >
          <Select value={mode} onValueChange={(v) => setMode(v as typeof mode)}>
            <SelectTrigger className="h-9 text-[12px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="open" className="text-[12px]">
                open（默认，全项目可互发）
              </SelectItem>
              <SelectItem value="allowlist" className="text-[12px]">
                allowlist（只允许显式授权）
              </SelectItem>
            </SelectContent>
          </Select>
        </Field>

        {peers.error && (
          <Callout tone="destructive">
            <div className="flex flex-wrap items-center gap-2">
              <span>读 peer 策略失败：{peers.error}</span>
              <Button size="xs" variant="outline" onClick={() => peers.reload()}>重试</Button>
            </div>
          </Callout>
        )}

        {mode === 'allowlist' && (
          <div className="space-y-1.5">
            {rows.length === 0 && (
              <div className="saker-inset rounded-md px-2.5 py-2 text-[12px] text-ink-2">
                allowlist 为空 = 除 commander 通道外都不能互发。用「加一条」授权意图。
              </div>
            )}
            {rows.map((r, i) => (
              <div key={i} className="flex items-center gap-1.5">
                <Select
                  value={r.from || undefined}
                  onValueChange={(v) => setRow(i, { from: v })}
                >
                  <SelectTrigger className="h-8 min-w-0 flex-1 text-[12px]">
                    <SelectValue placeholder="from" />
                  </SelectTrigger>
                  <SelectContent>
                    {options.map((p) => (
                      <SelectItem key={p.id} value={p.id} className="text-[12px]">
                        <span className="font-mono">{p.id}</span>
                        <span className="ml-2 text-xs text-ink-3">{p.title}</span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <span className="shrink-0 text-xs text-ink-3">→</span>
                <Select value={r.to || undefined} onValueChange={(v) => setRow(i, { to: v })}>
                  <SelectTrigger className="h-8 min-w-0 flex-1 text-[12px]">
                    <SelectValue placeholder="to" />
                  </SelectTrigger>
                  <SelectContent>
                    {options.map((p) => (
                      <SelectItem key={p.id} value={p.id} className="text-[12px]">
                        <span className="font-mono">{p.id}</span>
                        <span className="ml-2 text-xs text-ink-3">{p.title}</span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  className="shrink-0"
                  onClick={() => removeRow(i)}
                  title="删除这条意图"
                  aria-label="删除这条意图"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </Button>
              </div>
            ))}
            <div className="flex flex-wrap items-center gap-2 pt-0.5">
              <Button size="sm" variant="outline" onClick={addRow} disabled={options.length === 0}>
                加一条
              </Button>
              {options.length === 0 && (
                <span className="text-xs text-ink-3">
                  意图开始执行后可在这里选择参与者并设置消息授权。
                </span>
              )}
            </div>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="secondary" onClick={save} disabled={busy || !peers.data}>
            {busy && <Spinner size="sm" className="text-ink-2" />}
            {busy ? '保存中…' : '保存策略'}
          </Button>
          {notice && <span className="text-xs text-success">{notice}</span>}
        </div>
        <ErrorLine error={fail} />
    </div>
  )
}
