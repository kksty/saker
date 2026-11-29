import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ArrowRight, Network, Play, RefreshCw } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api, type ReadPage } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { usePoll } from '@/lib/hooks'
import { swarmEvidenceTone, swarmReasonLabel, swarmReviewTone, swarmRoleLabel, swarmStatusLabel, swarmStatusTone } from '@/lib/swarm'
import type { SwarmDetail, SwarmEvidenceView, SwarmQueueMode, SwarmSource } from '@/lib/types'

type Stream = 'feed' | SwarmQueueMode

interface GraphProps {
  intentID: string
  paused: boolean
  onSelectIntent: (id: string) => void
  onOpenIntent: (id: string) => void
  onOpenFact: (id: string) => void
  onOpenRun: (id: string) => void
  onOpenFullGraph: () => void
  onChanged: () => void
}

const streams: { id: Stream; label: string }[] = [
  { id: 'feed', label: '共享动态' },
  { id: 'claimable', label: '待认领' },
  { id: 'claimed', label: '待派发' },
]

export function SwarmGraph(props: GraphProps) {
  const [stream, setStream] = useState<Stream>('feed')
  const [relationRefresh, setRelationRefresh] = useState(0)
  const [mailboxRefresh, setMailboxRefresh] = useState(0)
  const graph = { ...props, onChanged: () => {
    setRelationRefresh((n) => n + 1)
    setMailboxRefresh((n) => n + 1)
    props.onChanged()
  } }

  return (
    <Page title="痕迹图谱" actions={
      <>
        <Button size="sm" variant="outline" onClick={props.onOpenFullGraph}>
          <Network className="size-4" /> 全图
        </Button>
        <Button size="sm" variant="outline" disabled={!props.intentID} onClick={() => setRelationRefresh((n) => n + 1)}>
          <RefreshCw className="size-4" /> 刷新关系
        </Button>
      </>
    }>
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(16rem,20rem)_minmax(0,1fr)]">
        <div className="min-w-0 xl:col-start-2 xl:row-start-1">
          {props.intentID ? (
            <IntentNeighborhood key={props.intentID} graph={graph} refresh={relationRefresh} />
          ) : (
            <Panel title="意图关系">
              <EmptyState title="选择一个意图" description="从待认领、待派发列表，或从共享动态中的产出意图打开。" />
            </Panel>
          )}
        </div>
        <Panel title="共享信箱" className="xl:col-start-1 xl:row-start-1" bodyClassName="space-y-3"
          extra={
            <Button size="sm" variant="ghost" aria-label="刷新信箱" title="刷新信箱" onClick={() => setMailboxRefresh((n) => n + 1)}>
              <RefreshCw className="size-3.5" />
            </Button>
          }>
          <div role="group" aria-label="共享信箱视图" className="flex flex-wrap gap-1">
            {streams.map(({ id, label }) => (
              <Button key={id} size="sm" variant={stream === id ? 'soft' : 'ghost'}
                aria-pressed={stream === id} onClick={() => setStream(id)}>
                {label}
              </Button>
            ))}
          </div>
          <StreamBrowser key={stream} stream={stream} graph={props} refresh={mailboxRefresh} />
        </Panel>
      </div>
    </Page>
  )
}

function StreamBrowser({ stream, graph, refresh }: { stream: Stream; graph: GraphProps; refresh: number }) {
  const [history, setHistory] = useState<string[]>([])
  const cursor = history.at(-1)
  const listing = usePoll(
    async () => stream === 'feed'
      ? { cursor, feed: await api.swarmFeed(cursor), queue: undefined }
      : { cursor, queue: await api.swarmQueue(stream, cursor), feed: undefined },
    cursor ? 0 : 8000,
    [stream, cursor, refresh],
  )
  const data = listing.data?.cursor === cursor ? listing.data : undefined
  const page: ReadPage | undefined = data?.feed ?? data?.queue
  const nextCursor = page?.next_cursor

  return (
    <>
      {listing.error && <Callout tone="destructive">读取共享信箱失败：{listing.error}</Callout>}
      {!data && !listing.error && <SkeletonList count={4} />}
      {!listing.error && page && (
        <>
          {page.total === 0 && <EmptyState title={stream === 'feed' ? '还没有共享记录' : '当前没有意图'} />}
          {data?.feed && (
            <ul className="space-y-2">
              {data.feed.records.map(({ intent_id: intentID, ...record }) => (
                <li key={record.id} className="space-y-1.5 rounded-lg border border-hairline p-2.5">
                  <div className="flex flex-wrap items-center justify-between gap-1.5">
                    <ReviewBadge label={record.review_label} />
                    <span className="text-[11px] text-ink-3">{fmtTime(record.created_at)}</span>
                  </div>
                  <div className="break-words text-ui font-medium">{record.title || record.id}</div>
                  {record.summary && <p className="break-words text-caption text-ink-2">{record.summary}</p>}
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption">
                    {record.status !== 'missing' && (
                      <RecordButton onClick={() => graph.onOpenFact(record.id)}>记录详情</RecordButton>
                    )}
                    {intentID && (
                      <RecordButton onClick={() => graph.onSelectIntent(intentID)}>产出意图</RecordButton>
                    )}
                    {record.record_version > 0 && <span className="text-ink-3">记录 v{record.record_version}</span>}
                  </div>
                </li>
              ))}
            </ul>
          )}
          {data?.queue && (
            <ul className="space-y-2">
              {data.queue.intents.map((intent) => (
                <li key={intent.id}>
                  <button type="button" aria-pressed={graph.intentID === intent.id}
                    onClick={() => graph.onSelectIntent(intent.id)}
                    className="w-full space-y-1.5 rounded-lg border border-hairline p-2.5 text-left hover:bg-surface-2 aria-pressed:border-info aria-pressed:bg-surface-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="min-w-0 flex-1 break-words text-ui font-medium">{intent.title}</span>
                      <IntentStatusBadge status={intent.status} />
                    </div>
                    {intent.claimed_by && <div className="break-all text-caption text-ink-3">认领人 {intent.claimed_by}</div>}
                    {intent.acceptance && <p className="line-clamp-2 break-words text-caption text-ink-2">{intent.acceptance}</p>}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {(history.length > 0 || page?.next_cursor) && (
        <div className="flex items-center justify-between gap-2">
          <Button size="sm" variant="outline" disabled={!history.length}
            onClick={() => setHistory((pages) => pages.slice(0, -1))}>上一页</Button>
          <span className="text-caption text-ink-3">第 {history.length + 1} 页</span>
          <Button size="sm" variant="outline" disabled={!nextCursor || !!listing.error}
            onClick={() => { if (nextCursor) setHistory((pages) => [...pages, nextCursor]) }}>下一页</Button>
        </div>
      )}
      {cursor && <RecordButton onClick={() => setHistory([])}>回到第一页</RecordButton>}
    </>
  )
}

function IntentNeighborhood({ graph, refresh }: { graph: GraphProps; refresh: number }) {
  const resource = usePoll(() => api.swarmIntent(graph.intentID), 8000, [graph.intentID, refresh])
  const neighborhood = useRef<HTMLDivElement>(null)
  useEffect(() => {
    neighborhood.current?.scrollIntoView({ block: 'nearest' })
  }, [])
  const detail = resource.data
  return (
    <div ref={neighborhood} className="min-w-0">
      {resource.error ? <Callout tone="destructive">读取意图关系失败：{resource.error}</Callout>
        : detail ? <IntentRelations detail={detail} graph={graph} />
          : <Panel title="意图关系"><SkeletonList count={5} /></Panel>}
    </div>
  )
}

function IntentRelations({ detail, graph }: { detail: SwarmDetail; graph: GraphProps }) {
  const evidenceByID = new Map(detail.evidence.map((evidence) => [evidence.id, evidence]))
  const visibleSources = detail.sources.slice(0, 4)
  const remainingSources = detail.sources.slice(4)
  const sourceCard = (source: SwarmSource) => (
    <li key={`${source.kind}:${source.id ?? source.document}`} className="space-y-1.5 rounded-lg border border-hairline p-2.5">
      <SourceRecord source={source} evidenceByID={evidenceByID} onOpenFact={graph.onOpenFact} />
      <div className="flex flex-wrap gap-1">
        {source.roles.map((role) => <Badge key={role} size="sm" variant="muted">{swarmRoleLabel(role)}</Badge>)}
      </div>
    </li>
  )
  return (
    <Panel title="意图关系">
      <div className="grid min-w-0 items-start gap-2 min-[1500px]:grid-cols-[minmax(0,1fr)_auto_minmax(0,1.25fr)_auto_minmax(0,1fr)]">
        <div className="min-w-0 min-[1500px]:col-start-3 min-[1500px]:row-start-1">
          <IntentCard detail={detail} graph={graph} />
        </div>
        <RelationGroup title="来源" empty={detail.sources.length === 0} className="min-[1500px]:col-start-1 min-[1500px]:row-start-1">
          {visibleSources.map(sourceCard)}
          {remainingSources.length > 0 && (
            <li>
              <details className="space-y-2">
                <summary className="cursor-pointer text-caption text-info">其余 {remainingSources.length} 条来源</summary>
                <ul className="space-y-2">{remainingSources.map(sourceCard)}</ul>
              </details>
            </li>
          )}
        </RelationGroup>
        <RelationArrow className="min-[1500px]:col-start-2 min-[1500px]:row-start-1" />
        <RelationArrow className="min-[1500px]:col-start-4 min-[1500px]:row-start-1" />
        <RelationGroup title="产出" empty={detail.outputs.length === 0} className="min-[1500px]:col-start-5 min-[1500px]:row-start-1">
          {detail.outputs.map((record) => (
            <li key={record.id} className="space-y-1.5 rounded-lg border border-hairline p-2.5">
              <div><RecordButton onClick={() => graph.onOpenFact(record.id)}>{record.title || record.id}</RecordButton></div>
              <ReviewBadge label={record.review_label} />
              <RecordTrace record={record} evidenceByID={evidenceByID} />
            </li>
          ))}
        </RelationGroup>
      </div>
      <div className="mt-4">
        <RelationGroup title="相关意图" empty={detail.related_intents.length === 0} grid>
          {detail.related_intents.map((intent) => (
            <li key={intent.intent_id} className="space-y-1.5 rounded-lg border border-hairline p-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <RecordButton onClick={() => graph.onSelectIntent(intent.intent_id)}>{intent.title}</RecordButton>
                <IntentStatusBadge status={intent.status} />
              </div>
              <ul className="space-y-1 text-caption text-ink-3">
                {intent.reasons.map((reason) => (
                  <li key={`${reason.kind}:${reason.value}`} className="break-words">
                    {swarmReasonLabel(reason.kind)}
                    {reason.kind === 'shared_premise' ? (
                      <> · <RecordButton onClick={() => graph.onOpenFact(reason.value)}>{reason.title || reason.value}</RecordButton></>
                    ) : reason.kind !== 'subscribed_intent' && reason.kind !== 'subscribed_by' && ` · ${reason.value}`}
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </RelationGroup>
      </div>
    </Panel>
  )
}

function IntentCard({ detail, graph }: { detail: SwarmDetail; graph: GraphProps }) {
  const [dispatching, setDispatching] = useState(false)
  const [receipt, setReceipt] = useState<{ runID: string; attempt?: number }>()
  const [dispatchError, setDispatchError] = useState('')
  const dispatchedRun = receipt?.attempt === detail.attempts ? receipt?.runID : undefined
  const runID = detail.awaiting_dispatch ? dispatchedRun ?? detail.run_id : detail.run_id

  async function dispatch() {
    setDispatching(true)
    setDispatchError('')
    try {
      const result = await api.runIntent(detail.id)
      setReceipt({ runID: result.run_id, attempt: detail.attempts })
      graph.onChanged()
    } catch (error) {
      setDispatchError(error instanceof Error ? error.message : String(error))
    } finally {
      setDispatching(false)
    }
  }
  return (
    <section className="min-w-0 space-y-3 self-start rounded-xl border border-info/40 bg-surface-2 p-3.5">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-caption font-medium text-ink-3">意图</span>
        <IntentStatusBadge status={detail.status} label={dispatchedRun && detail.awaiting_dispatch ? '已派发' : undefined} />
        {detail.record_version > 0 && <span className="text-caption text-ink-3">记录 v{detail.record_version}</span>}
      </div>
      <h2 className="break-words text-h3 font-semibold">{detail.title}</h2>
      {detail.status === 'claimed' && detail.claimed_by && (
        <p className="break-all text-caption text-ink-2">认领人 {detail.claimed_by}</p>
      )}
      {detail.acceptance && (
        <div className="space-y-1 border-t border-hairline pt-2.5">
          <h3 className="text-caption font-medium text-ink-3">验收标准</h3>
          <p className="whitespace-pre-wrap break-words text-ui text-ink-2">{detail.acceptance}</p>
        </div>
      )}
      <div className="flex flex-wrap gap-x-3 gap-y-1 text-caption">
        <RecordButton onClick={() => graph.onOpenIntent(detail.id)}>意图详情</RecordButton>
        {runID && <RecordButton onClick={() => graph.onOpenRun(runID)}>打开运行</RecordButton>}
      </div>
      {detail.awaiting_dispatch && !dispatchedRun && (
        <Button size="sm" variant="soft" onClick={dispatch} disabled={dispatching || graph.paused}
          title={graph.paused ? '项目已暂停' : undefined}>
          <Play className="size-3.5" /> {dispatching ? '正在派发' : '派发'}
        </Button>
      )}
      {dispatchError && <Callout tone="destructive">派发未完成：{dispatchError}</Callout>}
    </section>
  )
}

function RelationArrow({ className }: { className: string }) {
  return (
    <div aria-hidden="true" className={`hidden pt-8 text-ink-3 min-[1500px]:block ${className}`}>
      <ArrowRight className="size-4" />
    </div>
  )
}

function RelationGroup({ title, empty, grid, children, className = '' }: { title: string; empty: boolean; grid?: boolean; children: ReactNode; className?: string }) {
  return (
    <section className={`min-w-0 space-y-2 rounded-xl border border-hairline bg-card p-3 ${className}`}>
      <h3 className="text-ui font-medium">{title}</h3>
      {empty ? <p className="text-caption text-ink-3">暂无记录</p> : (
        <ul className={grid ? 'grid gap-2 md:grid-cols-2' : 'space-y-2'}>{children}</ul>
      )}
    </section>
  )
}

function SourceRecord({ source, evidenceByID, onOpenFact }: {
  source: SwarmSource
  evidenceByID: ReadonlyMap<string, SwarmEvidenceView>
  onOpenFact: GraphProps['onOpenFact']
}) {
  if (source.kind === 'evidence' && source.id) {
    return <EvidenceReference id={source.id} evidence={evidenceByID.get(source.id)} />
  }
  if (source.missing) return <p className="break-all text-caption text-ink-3">{source.id || source.document} · 记录缺失</p>
  if (source.kind === 'fact' && source.id) {
    const id = source.id
    return (
      <>
        <div><RecordButton onClick={() => onOpenFact(id)}>{source.title || id}</RecordButton></div>
        {source.review_label && <ReviewBadge label={source.review_label} />}
        <RecordTrace record={source} evidenceByID={evidenceByID} />
      </>
    )
  }
  const documentName = { scope: '起点', goal: '终点', constraints: '内置约束' }
  const title = documentName[source.document as keyof typeof documentName] || source.document
  return (
    <div className="flex flex-wrap items-center gap-2 text-caption">
      <a className="text-info hover:underline" href="?view=docs">{title}</a>
      {source.revision != null && <span className="text-ink-3">修订 r{source.revision}</span>}
    </div>
  )
}

function RecordTrace({ record, evidenceByID }: {
  record: Pick<SwarmSource, 'claim_version' | 'record_version' | 'evidence_ids'>
  evidenceByID: ReadonlyMap<string, SwarmEvidenceView>
}) {
  const claimVersion = record.claim_version ?? 0
  const recordVersion = record.record_version ?? 0
  const evidenceIDs = record.evidence_ids ?? []
  return (
    <>
      {(claimVersion > 0 || recordVersion > 0) && (
        <div className="flex flex-wrap gap-x-2 text-caption text-ink-3">
          {claimVersion > 0 && <span>断言 v{claimVersion}</span>}
          {recordVersion > 0 && <span>记录 v{recordVersion}</span>}
        </div>
      )}
      {evidenceIDs.length > 0 && (
        <details className="border-t border-hairline pt-1.5 text-caption">
          <summary className="cursor-pointer text-info">{evidenceIDs.length} 条证据</summary>
          <ul className="mt-1.5 space-y-1.5">
            {evidenceIDs.map((id) => <li key={id}><EvidenceReference id={id} evidence={evidenceByID.get(id)} /></li>)}
          </ul>
        </details>
      )}
    </>
  )
}

function EvidenceReference({ id, evidence }: { id: string; evidence?: SwarmEvidenceView }) {
  const missing = !evidence || evidence.missing || evidence.status === 'missing_row'
  return (
    <div className="flex flex-wrap items-center gap-1.5 break-all text-caption">
      {missing ? <span className="text-ink-3">{id}</span> : (
        <a className="text-info hover:underline" href={api.evidenceURL(id)}>{evidence.name || id}</a>
      )}
      <Badge size="sm" variant={swarmEvidenceTone(evidence?.status)}>{evidence?.label || '证据记录缺失'}</Badge>
    </div>
  )
}

function IntentStatusBadge({ status, label }: { status: string; label?: string }) {
  return <Badge size="sm" variant={swarmStatusTone(status)}>{label ?? swarmStatusLabel(status)}</Badge>
}

function ReviewBadge({ label }: { label: string }) {
  return <Badge size="sm" variant={swarmReviewTone(label)}>{label}</Badge>
}

function RecordButton({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return <button type="button" className="break-all text-left text-caption text-info hover:underline" onClick={onClick}>{children}</button>
}
