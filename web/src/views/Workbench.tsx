import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Activity, Brain, CircleCheck, CircleDashed, CircleMinus, CircleX, ArrowDown, ArrowUpRight, ChevronDown, ChevronRight, History, List, MessagesSquare, Network, RefreshCw, Search, Star, X } from 'lucide-react'
import { Button, SkeletonList } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page } from '@/components/Page'
import { ChatComposer } from '@/components/ChatComposer'
import { ProjectedMessage } from '@/components/ProjectedMessage'
import { RunHistoryPanel } from '@/components/RunNativeSession'
import { api } from '@/lib/api'
import { useLoad, usePoll } from '@/lib/hooks'
import { useSessionState } from '@/lib/session-state'
import { useScrollMemoryOn } from '@/lib/view-memory'
import { useIOAStream } from '@/lib/ioa-stream'
import { projectedMessageViews } from '@/lib/ioa-projection'
import { executorAddress } from '@/lib/run-history'
import { isDirectionFinished } from '@/lib/directive'
import { useLatestScroll } from '@/lib/latest-scroll'
import { fmtAgo, fmtTime, fmtDuration, statusLabel } from '@/lib/format'
import { eventArguments, eventFailed } from '@/lib/run-events'
import { discussionFeed, discussionRun, groupThreads, sectionFor, sections, threadRuns, type Section } from '@/lib/workbench'
import type { Event, Fact, Intent } from '@/lib/types'

interface Props {
  thread: string
  section: string | null
  onChange: (thread: string, section: Section) => void
  onGraph: (id: string) => void
  onFact: (id: string) => void
  onRun: (id: string) => void
  onConversation: (id: string) => void
  paused: boolean
  running: number
  onRefresh: () => void
}

const dots = { running: 'bg-success', waiting: 'bg-warning', pending: 'bg-info', parked: 'bg-ink-3', done: 'bg-ink-3/50' }
const toggle = (list: string[], id: string) => list.includes(id) ? list.filter(item => item !== id) : [...list, id]
const reading = 'mx-auto w-full max-w-[880px] px-4 @3xl:px-8'
const tool = 'rounded-md p-1.5 text-ink-3 hover:bg-surface-2 hover:text-ink focus-visible:ring-2 focus-visible:ring-primary'

function Notice({ children, retry }: { children: ReactNode; retry?: () => void }) {
  return <div className="saker-break flex flex-wrap items-center justify-center gap-2 p-5 text-center text-xs leading-6 text-ink-3" role={retry ? 'alert' : 'status'}>
    {children}{retry && <Button size="xs" variant="outline" onClick={retry}>重试</Button>}
  </div>
}

export function Workbench(props: Props) {
  const { thread, onChange } = props
  const intents = usePoll(api.intents, 12000)
  const [search, setSearch] = useSessionState('workbench.search', '')
  const [favorites, setFavorites] = useSessionState<string[]>('workbench.favorites', [])
  const [folded, setFolded] = useSessionState<string[]>('workbench.folded', ['done', 'parked'])
  const [listOpen, setListOpen] = useState(false)
  const groups = useMemo(() => groupThreads(intents.data ?? [], favorites, search), [intents.data, favorites, search])
  const commander = thread === 'commander'
  const intent = intents.data?.find(row => row.id === thread)
  const section = sectionFor(props.section, commander)
  const listRef = useScrollMemoryOn<HTMLDivElement>(window.location.pathname + ':workbench-list')
  const select = (id: string) => {
    if (id !== thread) onChange(id, 'chat')
    setListOpen(false)
  }
  const title = commander ? '指挥官' : intent?.title || thread
  const participant = commander ? 'commander' : executorAddress(thread)
  const memory = [window.location.pathname, 'workbench', thread, section].join(':')
  return (
    <Page title="工作台" scroll={false} className="@container flex saker-workbench" headerClassName="py-2">
      <aside aria-label="意图列表" className={cn('min-h-0 w-full shrink-0 flex-col border-r border-hairline bg-surface-1 @3xl:flex @3xl:w-[254px] @5xl:w-[286px]', listOpen ? 'flex' : 'hidden')}>
        <div className="space-y-3 p-3">
          <div className="flex items-center gap-2 rounded-lg border border-hairline bg-card px-2.5 focus-within:border-primary">
            <Search size={15} className="shrink-0 text-ink-3" />
            <input type="search" className="min-w-0 flex-1 bg-transparent py-2 text-[13px] outline-none" aria-label="搜索意图" placeholder="搜索意图标题或 ID" value={search} onChange={e => setSearch(e.target.value)} />
            <button className={cn(tool, '@3xl:hidden')} aria-label="关闭列表" onClick={() => setListOpen(false)}><X size={14}/></button>
          </div>
          <button aria-current={commander || undefined} onClick={() => select('commander')} className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-sm font-medium hover:bg-surface-2 aria-[current=true]:bg-info/10 aria-[current=true]:text-info">
            <MessagesSquare size={16}/> 指挥官
          </button>
        </div>
        <div className="flex items-center justify-between border-t border-hairline px-4 py-1.5 text-xs text-ink-3">
          <span>意图 · {groups.reduce((n, group) => n + group.rows.length, 0)}</span>
          <button title="刷新意图" aria-label="刷新意图" className={tool} onClick={intents.reload}><RefreshCw size={13} className={intents.refreshing ? 'motion-safe:animate-spin' : ''}/></button>
        </div>
        <div ref={listRef} className="saker-scroll min-h-0 flex-1 overflow-auto px-2 pb-5">
          {intents.loading && !intents.data && <SkeletonList count={6}/>}
          {intents.error && <Notice retry={intents.reload}>{intents.error}</Notice>}
          {!groups.length && intents.data && <Notice>{search.trim() ? '没有匹配的意图' : '项目暂无意图'}</Notice>}
          {groups.map(({ key, rows }) => {
            const closed = !search.trim() && folded.includes(key)
            return <div key={key} className="mb-2">
              <button className="flex w-full items-center gap-1.5 px-2 py-2 text-xs text-ink-3 hover:text-ink" aria-expanded={!closed} disabled={!!search.trim()} onClick={() => setFolded(current => toggle(current, key))}>
                {closed ? <ChevronRight size={13}/> : <ChevronDown size={13}/>}
                {key === 'favorites' ? '收藏' : statusLabel(key)} <span className="saker-nums">{rows.length}</span>
              </button>
              {!closed && rows.map(row => (
                <div key={row.id} className={cn('group flex items-center rounded-lg pr-1', thread === row.id ? 'bg-info/10 text-info' : 'hover:bg-surface-2')}>
                  <button aria-current={row.id === thread || undefined} className="flex min-w-0 flex-1 items-center gap-2 py-2 pl-3 text-left" title={row.title + ' · ' + row.id} onClick={() => select(row.id)}>
                    <span className={cn('size-1.5 shrink-0 rounded-full', dots[row.status])} />
                    <span className="min-w-0 flex-1 truncate text-[13px]">{row.title}</span>
                    <span className="shrink-0 text-[10px] text-ink-3">{fmtAgo(row.updated_at)}</span>
                  </button>
                  <button className={cn(tool, key === 'favorites' ? 'text-warning' : 'text-ink-3 hover:text-warning')} aria-label={'收藏 ' + row.title} aria-pressed={key === 'favorites'} onClick={() => setFavorites(items => toggle(items, row.id))}>
                    <Star size={13} fill={key === 'favorites' ? 'currentColor' : 'none'}/>
                  </button>
                </div>
              ))}
            </div>
          })}
        </div>
      </aside>
      <section className={cn('min-h-0 min-w-0 flex-1 flex-col bg-card @3xl:flex', listOpen ? 'hidden' : 'flex')}>
        <div className="flex items-center gap-2 px-4 pt-3 @3xl:px-6">
          <button className={cn(tool, '@3xl:hidden')} onClick={() => setListOpen(true)} aria-label="打开意图列表"><List size={18}/></button>
          <h2 className="min-w-0 flex-1 truncate text-sm font-semibold" title={title}>{title}</h2>
          {intent && <>
            <span className="flex shrink-0 items-center gap-1.5 text-xs text-ink-2"><span className={cn('size-2 rounded-full', dots[intent.status])}/>{statusLabel(intent.status)}</span>
            <button className={tool} title="在图谱中定位" aria-label="在图谱中定位" onClick={() => props.onGraph(thread)}><Network size={16}/></button>
          </>}
          <button className={tool} title="在通信页打开" aria-label="在通信页打开" onClick={() => props.onConversation(participant)}><ArrowUpRight size={17}/></button>
        </div>
        <nav aria-label="工作台内容" className="flex shrink-0 gap-5 overflow-x-auto border-b border-hairline px-4 @3xl:px-6">
          {(Object.keys(sections) as Section[]).filter(id => !commander || id === 'chat' || id === 'history').map(id => (
            <button key={id} aria-current={section === id ? 'page' : undefined} onClick={() => { if (id !== section) onChange(thread, id) }} className="shrink-0 border-b-2 border-transparent py-2.5 text-[13px] text-ink-2 hover:text-ink aria-[current=page]:border-info aria-[current=page]:font-medium aria-[current=page]:text-info">{sections[id]}</button>
          ))}
        </nav>
        {!commander && !intent ? intents.loading ? <SkeletonList count={4}/> : <Notice retry={intents.reload}>{intents.error || '未找到这个意图，请从列表重新选择。'}</Notice> :
          section === 'chat' ? <Discussion key={memory} {...props} intent={intent} participant={participant} memory={memory}/> :
          <Reader key={memory} memory={memory}>
            {section === 'history' ? <Trajectory thread={thread} onRun={props.onRun}/> :
              section === 'overview' && intent ? <Overview intent={intent} onFact={props.onFact}/> :
              <Records thread={thread} notes={section === 'notes'} onFact={props.onFact}/>}
          </Reader>}
      </section>
    </Page>
  )
}

function Reader({ memory, children }: { memory: string; children: ReactNode }) {
  const ref = useScrollMemoryOn<HTMLDivElement>(memory)
  return <div ref={ref} className="saker-scroll min-h-0 flex-1 overflow-auto"><div className={cn(reading, 'py-5')}>{children}</div></div>
}


function Discussion({ participant, intent, memory, ...props }: Props & { participant: string; intent?: Intent; memory: string }) {
  const stream = useIOAStream()
  const messages = useMemo(() => projectedMessageViews(stream.data?.messages ?? [], stream.data?.participants ?? {})
    .filter(row => row.from.id === participant || row.to.id === participant), [stream.data, participant])
  const [showWork, setShowWork] = useSessionState('workbench.showWork', true)
  const [showThinking, setShowThinking] = useSessionState('workbench.showThinking', true)
  const runs = usePoll(() => showWork ? api.graphRuns() : Promise.resolve([]), showWork ? 4000 : 0, [showWork])
  const run = useMemo(() => showWork ? discussionRun(runs.data ?? [], props.thread) : undefined, [showWork, runs.data, props.thread])
  const runID = run?.id
  const activity = usePoll(async () => ({
    runID, events: runID ? await api.events(runID, 100, false) : [],
  }), run?.status === 'running' ? 3000 : 0, [runID, run?.status])
  const waitingForEvents = runID && activity.data?.runID !== runID && !activity.error
  const rows = useMemo(() => {
    const feed = discussionFeed(messages, runID ?? '',
      runID && activity.data?.runID === runID ? activity.data.events : [])
    return showThinking ? feed : feed.filter(row => !('event' in row && row.event.kind === 'reasoning'))
  }, [messages, runID, activity.data, showThinking])
  const labels = { live: '实时接收', connecting: '连接中', reconnecting: '正在重连', unavailable: '连接中断' }
  const readOnly = intent && isDirectionFinished(intent.status)
  return <>
    <div className="flex shrink-0 flex-wrap items-center justify-center gap-x-2 gap-y-0.5 px-3 py-1.5 text-xs text-ink-3">
      <span className={cn('size-1.5 rounded-full', stream.status === 'live' ? 'bg-success' : 'bg-warning')}/>
      <span title="从项目最近 500 条消息中筛选">{labels[stream.status]}{stream.data && ` · ${messages.length} 条消息`}</span>
      <button className="inline-flex items-center gap-1 rounded-md px-2 py-1 hover:bg-surface-2 aria-pressed:text-info" aria-label="显示工作动态" aria-pressed={showWork} onClick={() => setShowWork(value => !value)}>
        <Activity size={13}/>{showWork ? '仅看消息' : '显示工作动态'}
      </button>
      {showWork && <button className="inline-flex items-center gap-1 rounded-md px-2 py-1 hover:bg-surface-2 aria-pressed:text-info" aria-label="显示思考链" aria-pressed={showThinking} title="在对话流里显示或隐藏模型的思考" onClick={() => setShowThinking(value => !value)}>
        <Brain size={13}/>{showThinking ? '隐藏思考' : '显示思考'}
      </button>}
      {run && <button onClick={() => props.onRun(run.id)} title={run.id + ' · 展示最近 100 条事件中的摘要'} className="inline-flex items-center gap-1 hover:text-primary">
        <span className={cn('size-1.5 rounded-full', run.status === 'running' ? 'bg-success motion-safe:animate-pulse' : 'bg-ink-3')}/>
        {run.status === 'running' ? '运行中' : '最近运行 · ' + statusLabel(run.status)} · 运行详情 <ArrowUpRight size={12}/>
      </button>}
      {stream.status === 'unavailable' && !stream.error && <button onClick={stream.reload} className="text-primary">重新连接</button>}
    </div>
    {(stream.error || (showWork && runs.error) || (run && activity.error)) && <div className="saker-scroll max-h-[25%] shrink-0 overflow-auto">
      {stream.error && <Notice retry={stream.reload}>{stream.error}</Notice>}
      {showWork && runs.error && <Notice retry={runs.reload}>读取运行失败 · {runs.error}</Notice>}
      {run && activity.error && <Notice retry={activity.reload}>读取工作动态失败 · {activity.error}</Notice>}
    </div>}
    {!rows.length && (stream.loading || (showWork && runs.loading) || waitingForEvents) ? <div className="min-h-0 flex-1 overflow-hidden"><SkeletonList count={4}/></div> :
      rows.length ? <MessageList key={String(showWork)} rows={rows} memory={memory + (showWork ? ':work' : ':messages')} speaker={intent ? '执行者' : '指挥官'}/> :
      <div className={cn(reading, 'saker-scroll flex min-h-0 flex-1 flex-col overflow-y-auto py-4')}>
        <div className="my-auto space-y-3 py-5 text-center">
          <MessagesSquare size={26} className="mx-auto text-ink-3" />
          <h3 className="text-sm font-medium">{run && !activity.error ? '近期暂无可展示的工作动态或消息' : stream.data ? '最近的消息中没有这段对话' : '暂时无法读取对话'}</h3>
          {intent && <button className="text-xs text-primary" onClick={() => props.onChange(intent.id, 'overview')}>查看意图与验收标准 →</button>}
        </div>
      </div>}
    <footer className={cn(reading, 'shrink-0 pb-4 pt-2')}>
      {readOnly ? <Notice>意图已{statusLabel(intent.status)}，对话仅供查阅。</Notice> :
        <ChatComposer recipient={intent ?? 'commander'} paused={props.paused} runningExecutors={props.running} onSent={props.onRefresh}/>}
    </footer>
  </>
}

type Speaker = '指挥官' | '执行者'

function MessageList({ rows, memory, speaker }: { speaker: Speaker; rows: ReturnType<typeof discussionFeed>; memory: string }) {
  const keys = useMemo(() => rows.map(row => 'result' in row && row.result ? row.key + ':result' : row.key), [rows])
  const content = useRef<HTMLDivElement>(null)
  const { ref, pinned, jump, unread, measure } = useLatestScroll<HTMLDivElement>(rows.length, memory, undefined, undefined, keys, content, true)
  return <div className="relative min-h-0 flex-1">
    <div className="saker-scroll h-full overflow-y-auto" ref={ref}>
      <div ref={content} className={cn(reading, 'space-y-3 py-3')}>
        {rows.map(row => 'view' in row
          ? <ProjectedMessage key={row.key} view={row.view}/>
          : row.event.kind === 'reasoning'
            ? <ReasoningRow key={row.key} event={row.event}/>
            : <ActivityRow measure={measure} speaker={speaker} key={row.key} event={row.event} result={row.result}/>)}
      </div>
    </div>
    {!pinned && <Button variant="outline" size="sm" className="absolute bottom-2 right-4 gap-1 rounded-full bg-card shadow-sm" onClick={jump}>
      <ArrowDown size={14}/>{unread ? unread + ' 条更新' : '回到最新'}
    </Button>}
  </div>
}

function ReasoningRow({ event }: { event: Event }) {
  const [open, setOpen] = useState(true)
  const text = event.text ?? ''
  return <section aria-label="模型思考" className="saker-workbench-thinking saker-break rounded-xl border border-hairline bg-surface-2/35">
    <button
      type="button"
      aria-expanded={open}
      onClick={() => setOpen(value => !value)}
      className="flex w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-xs text-ink-3 hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-info"
    >
      <Brain aria-hidden size={14} className="shrink-0"/>
      <span className="shrink-0 font-medium text-ink-2">思考</span>
      <span className="saker-nums shrink-0 text-[11px]">{text.length} 字</span>
      {open
        ? <span aria-hidden className="flex-1"/>
        : <span className="min-w-0 flex-1 truncate text-[11px]">{text.replace(/\s+/g, ' ')}</span>}
      <ChevronRight aria-hidden size={14} className={cn('shrink-0', open && 'rotate-90')}/>
      <time title={fmtTime(event.at)} className="saker-nums hidden shrink-0 text-[11px] @3xl:block">{fmtTime(event.at).split(' ').at(-1)}</time>
    </button>
    {open && <div className="saker-scroll max-h-[60dvh] overflow-auto whitespace-pre-wrap border-t border-hairline/70 px-3.5 py-3 text-[13px] leading-6 text-ink-2">{text || '（这一条思考没有文本）'}</div>}
  </section>
}

function ActivityRow({ event, result, speaker, measure }: { measure: () => void; speaker: Speaker; event: Event; result?: Event }) {
  const [expanded, setExpanded] = useState(false)
  const details = useRef<HTMLDetailsElement>(null)
  const previous = useRef(expanded)
  useLayoutEffect(() => {
    if (expanded && !previous.current) details.current?.scrollIntoView({ block: 'nearest' })
    if (expanded !== previous.current) measure()
    previous.current = expanded
  }, [expanded, measure])
  const output = result ?? (event.kind === 'tool_result' ? event : undefined)
  const failed = eventFailed(output ?? event)
  if (event.kind === 'tool_call' || output) {
    const args = expanded && event.kind === 'tool_call' ? eventArguments(event) : undefined
    const state = !output ? '尚未看到返回' : output.ok === undefined ? '已返回' : failed ? '失败' : '成功'
    const Icon = !output ? CircleDashed : output.ok === undefined ? CircleMinus : failed ? CircleX : CircleCheck
    const time = output?.at || event.at
    return <details ref={details} onToggle={e => setExpanded(e.currentTarget.open)} className="saker-workbench-tool group text-xs">
      <summary className="flex min-h-9 cursor-pointer list-none items-center gap-2 rounded-md px-2 hover:bg-surface-2 focus-visible:ring-2 focus-visible:ring-info">
        <Icon aria-hidden size={15} className={cn('relative shrink-0 bg-card', failed ? 'text-destructive' : output?.ok ? 'text-success' : 'text-ink-3')}/>
        <span className="min-w-0 truncate font-mono text-[13px] font-medium text-ink-2" title={event.tool || output?.tool}>{event.tool || output?.tool || '工具调用'}</span>
        <span className={cn('shrink-0', failed ? 'text-destructive' : 'text-ink-3', output?.ok && 'sr-only')}>{state}</span>
        {output?.duration_ms != null && <span className="saker-nums shrink-0 text-ink-3">{output.duration_ms} ms</span>}
        <ChevronRight aria-hidden size={14} className="shrink-0 text-ink-3 group-open:rotate-90"/>
        <time title={fmtTime(time)} className="saker-nums ml-auto hidden shrink-0 text-ink-3 @3xl:block">{fmtTime(time).split(' ').at(-1)}</time>
      </summary>
      {expanded && <div className="saker-break mb-2 ml-[15px] space-y-2 border-l border-border py-1 pl-4 text-ink-2">
        <p className="text-ink-3">{state} · {fmtTime(event.at)}　{event.call_id}</p>
        {args !== undefined && <><p>调用参数</p><pre className="saker-scroll max-h-48 overflow-auto whitespace-pre-wrap rounded-lg bg-surface-2 p-3">{typeof args === 'string' ? args : JSON.stringify(args, null, 2)}</pre></>}
        {output && <><p>返回摘要</p><pre className="saker-scroll max-h-56 overflow-auto whitespace-pre-wrap rounded-lg bg-surface-2 p-3">{output.text || '未记录返回文本'}</pre></>}
      </div>}
    </details>
  }
  const labels: Record<string, string> = { message: speaker + '发言', turn_started: '回合开始', turn_ended: '回合结束', error: '错误', warning: '警告', status: '进度' }
  if (event.kind === 'message') return <div className="saker-break px-2 py-1">
    <div className="mb-1 flex items-center gap-2 text-xs text-ink-3">
      <span className="font-medium text-info">{labels.message}</span><time>{fmtTime(event.at)}</time>
    </div>
    <p className="whitespace-pre-wrap text-sm leading-6 text-ink">{event.text}</p>
  </div>
  return <div className={cn('saker-break border-l-2 pl-3 text-xs leading-5', failed ? 'border-warning text-warning' : 'border-hairline text-ink-3')}>
    <span>{labels[event.kind]} · {fmtTime(event.at)}</span>
    <p className="whitespace-pre-wrap">{event.text || event.state || event.stop_reason}</p>
  </div>
}

function Trajectory({ thread, onRun }: Pick<Props, 'thread' | 'onRun'>) {
  const runs = usePoll(api.runs, 15000)
  const rows = useMemo(() => threadRuns(runs.data ?? [], thread), [runs.data, thread])
  const [choice, setChoice] = useSessionState('workbench.run.' + thread, '')
  const chosen = rows.find(row => row.id === choice)
  const current = chosen ?? discussionRun(rows, thread) ?? rows[0]
  if (!runs.data && runs.loading) return <SkeletonList count={4}/>
  return <div className="space-y-4">
    {runs.error && <Notice retry={runs.reload}>{runs.error}</Notice>}
    {current ? <>
      <div className="flex flex-wrap items-center gap-2">
        <History size={16} className="text-ink-3"/>
        <select aria-label="选择运行" className="min-w-0 max-w-full flex-1 rounded-lg border border-hairline bg-card px-2 py-1.5 text-xs" value={chosen?.id ?? ''} onChange={e => setChoice(e.target.value)}>
          <option value="">自动跟随{!chosen && ` · ${current.purpose === 'verifier' ? '复核 · ' : ''}${statusLabel(current.status)} · ${current.id}`}</option>
          {rows.map(row => <option key={row.id} value={row.id}>{row.purpose === 'verifier' && '复核 · '}{fmtTime(row.started_at)} · {statusLabel(row.status)} · {row.id}</option>)}
        </select>
        <Button variant="outline" size="sm" onClick={() => onRun(current.id)}>运行详情 <ArrowUpRight size={14}/></Button>
      </div>
      <p className="saker-break text-xs text-ink-3">{rows.length} 次运行　{current.session_model || current.model}　{fmtDuration(current.started_at, current.ended_at)}</p>
      <RunHistoryPanel timeline runID={current.id} sessionID={current.session_id}/>
    </> : !runs.error && <Notice>尚无运行记录</Notice>}
  </div>
}

function Records({ thread, notes, onFact }: Pick<Props, 'thread' | 'onFact'> & { notes: boolean }) {
  const [query, setQuery] = useSessionState(`workbench.${notes ? 'notes' : 'facts'}.${thread}.search`, '')
  const needle = query.trim().toLowerCase()
  const request = useRef<AbortController>()
  useEffect(() => () => request.current?.abort(), [])
  const records = useLoad(async () => {
    request.current?.abort()
    const controller = new AbortController()
    request.current = controller
    const result = new Map<string, Fact>()
    const seen = new Set<string>()
    let cursor = ''
    do {
      const page = await api.factsPage({ intent: thread, kind: notes ? 'note' : undefined, cursor, limit: 200 }, { signal: controller.signal })
      for (const item of page.facts ?? []) {
        if (item.intent_id === thread && (item.kind === 'note') === notes) result.set(item.id, item)
      }
      if (!page.has_more) break
      if (!page.next_cursor || seen.has(page.next_cursor)) throw new Error('记录分页没有推进，请刷新后重试')
      cursor = page.next_cursor
      seen.add(cursor)
    } while (cursor)
    return [...result.values()]
  }, [thread, notes])
  const title = notes ? '已登记线索' : '事实'
  const rows = (records.data ?? []).filter(row => [row.title, row.id, row.summary].some(value => value?.toLowerCase().includes(needle)))
  return <div className="space-y-3">
    <div className="flex items-center gap-3 text-xs">
      <span className="shrink-0">{title} · {records.loading ? '…' : rows.length}</span>
      <input type="search" className="min-w-0 flex-1 rounded-lg border border-hairline bg-transparent px-3 py-2" aria-label={'搜索' + title} placeholder="搜索标题、摘要或 ID" value={query} onChange={e => setQuery(e.target.value)}/>
      <button className={tool} disabled={records.refreshing || records.loading} onClick={records.reload} aria-label="刷新记录"><RefreshCw size={14}/></button>
    </div>
    {records.error && <Notice retry={records.reload}>{records.error}</Notice>}
    {records.loading ? <SkeletonList count={4}/> :
      !rows.length ? !records.error && <Notice>{needle ? '没有匹配的记录' : '暂无' + title}</Notice> :
      rows.map(row => <details key={row.id} className="group rounded-xl border border-hairline">
        <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-3 text-[13px] hover:bg-surface-2">
          <ChevronRight size={14} className="shrink-0 text-ink-3 group-open:rotate-90"/>
          <span className="saker-break min-w-0 flex-1">{row.withdrawn && '已撤回 · '}{row.title || row.id}</span>
          <span className="text-[11px] text-ink-3">{row.kind}</span>
        </summary>
        <div className="saker-break space-y-2 px-5 pb-4 text-xs leading-6 text-ink-2">
          <p className="text-ink-3">{row.id} · 入账于 {fmtTime(row.created_at)}</p>
          <p className="whitespace-pre-wrap">{row.withheld?.reason || row.summary}{row.summary_truncated && '（部分摘要）'}</p>
          <button className="text-primary" onClick={() => onFact(row.id)}>在图谱查看详情 →</button>
        </div>
      </details>)}
  </div>
}

function Overview({ intent, onFact }: { intent: Intent; onFact: Props['onFact'] }) {
  const detail = useLoad(() => api.intent(intent.id), [intent.id, intent.updated_at])
  const row = detail.data?.intent ?? intent
  return <div className="saker-break space-y-5 text-[13px] leading-6">
    <div className="text-xs text-ink-3">{row.id} · 更新于 {fmtTime(row.updated_at)}</div>
    <h3 className="text-base font-semibold">{row.title}</h3>
    {detail.error && <Notice retry={detail.reload}>{detail.error}</Notice>}
    {([['意图说明', row.description], ['正文', row.doc !== row.description ? row.doc : undefined], ['验收标准', row.eval], ['完成说明', row.done_note], ['停放原因', row.park_reason]] as const).map(([heading, value]) =>
      value && <section key={heading}><h3 className="mb-1 font-semibold">{heading}</h3><p className="whitespace-pre-wrap text-ink-2">{value}</p></section>)}
    {([['依据', row.from_fact_ids], ['参考', row.context_fact_ids], ['固定', row.pinned_fact_ids], ['完成引用', row.done_fact_ids]] as const).map(([heading, ids]) =>
      ids?.length ? <div key={heading} className="flex flex-wrap items-center gap-2">
        <h3 className="font-semibold">{heading}</h3>
        {ids.map(id => <button className="rounded-md bg-surface-2 px-2 font-mono text-xs text-primary" key={id} onClick={() => onFact(id)}>{id}</button>)}
      </div> : null)}
    {!!row.notes?.length && <section><h3 className="font-semibold">意图笔记</h3>
      {row.notes.map((note, index) => <div key={index} className="border-b border-hairline py-3">
        <time className="text-xs text-ink-3">{fmtTime(note.at)}</time><p className="whitespace-pre-wrap">{note.text}</p>
      </div>)}
    </section>}
  </div>
}
