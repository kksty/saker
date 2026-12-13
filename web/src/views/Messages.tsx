import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ArrowDown, ChevronRight, MessageSquare, RefreshCw, Send, Server, Terminal, Users } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Popover,
  PopoverContent,
  PopoverTrigger,
  ScrollArea,
  SkeletonList,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page, Panel, pageGutter } from '@/components/Page'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { ChatComposer } from '@/components/ChatComposer'
import { OperatorInstructionsCard } from '@/components/OperatorInstructions'
import { ProjectedMessage } from '@/components/ProjectedMessage'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { usePoll } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import { useLatestScroll } from '@/lib/latest-scroll'
import { useIOAStream, type IOAStreamStatus } from '@/lib/ioa-stream'
import { conversationEntries } from '@/lib/conversation-layout'
import { newestIncoming, type ConversationReveal } from '@/lib/conversation-reveal'
import { freshKeysSince, keySnapshot } from '@/lib/message-fresh'
import {
  buildRecordMaps,
  describeRecord,
  eventLabel,
  messageKindLabel,
  participantName,
  rawRecordKey,
  type RecordMaps,
} from '@/lib/ioa'
import { projectedMessageViews, type ProjectedMessageView } from '@/lib/ioa-projection'
import type { BoardResponse, IOARecord, Participant } from '@/lib/types'

const STREAM_LABEL: Record<IOAStreamStatus, string> = {
  connecting: '连接中',
  live: '实时接收',
  reconnecting: '重新连接中',
  unavailable: '通信流不可用',
}

/** The React key of a raw IOA record; the fallback is the monotonic seq. */
const nativeRecordKey = rawRecordKey

/**
 * Keys that appeared since the previous snapshot of this list.
 *
 * The first snapshot only seeds the baseline: a page load, a filter
 * change or an instance/project toggle must not mark old history as "just
 * delivered". `seen` is then replaced by the current key set, so a refresh that
 * returns the same message ids is not counted as a new message, old rows
 * dropping out of the 200/500 window leave nothing behind, and a row hidden by
 * the sender/recipient filter and shown again later is still old — callers pass
 * the *unfiltered* list for that reason. The pure rule lives in
 * `lib/message-fresh.ts` so it can be tested without React.
 */
function useFreshKeys<T>(items: readonly T[] | undefined, keyOf: (item: T) => string): ReadonlySet<string> {
  const keyRef = useRef(keyOf)
  keyRef.current = keyOf
  const seen = useRef<ReadonlySet<string> | null>(null)
  const fresh = useMemo(() => freshKeysSince(seen.current, items, keyRef.current), [items])
  useEffect(() => {
    // A still-loading poll keeps the previous baseline instead of clearing it:
    // the next real snapshot must not look like the first one.
    const next = keySnapshot(items, keyRef.current)
    if (next) seen.current = next
  }, [items])
  return fresh
}

/** Project conversation. IOA is the message store: the projection is the whole
 *  conversation, including its delivery position and reply edges. There is no
 *  ledger message chain to merge or reconcile. */
export function Messages({ boardState, participantID, onClearParticipant, onOpenIntent }: {
  /** The shell's board poll: the composer's paused/running hints and the refresh
   *  after a send use it. The page used to poll the same endpoint itself. */
  boardState: AsyncState<BoardResponse>
  participantID?: string | null
  onClearParticipant?: () => void
  onOpenIntent?: (intentID: string) => void
}) {
  const board = boardState
  const [sidebarOpen, setSidebarOpen] = useState(false)
  const [sender, setSender] = useState('all')
  const [recipient, setRecipient] = useState('all')
  const participants = usePoll(api.participants, 8000)
  const people = participants.data ?? []
  // The project IOA projection is the conversation. Raw observations are the
  // audit dialog only.
  const observed = useIOAStream()

  const [nativeOpen, setNativeOpen] = useState(false)
  const composerRef = useRef<HTMLDivElement | null>(null)
  const views = useMemo(
    () => projectedMessageViews(observed.data?.messages ?? [], observed.data?.participants ?? {}),
    [observed.data?.messages, observed.data?.participants],
  )
  const freshKeys = useFreshKeys(observed.data ? views : undefined, (view) => view.key)
  const visible = useMemo(() => filterViews(views, sender, recipient, participantID), [views, sender, recipient, participantID])
  const entries = useMemo(() => conversationEntries(visible), [visible])
  const [reveal, setReveal] = useState<ConversationReveal>()
  const presented = useRef<typeof views>()
  useLayoutEffect(() => {
    // A filter change reveals existing history in full. Only a new live snapshot
    // can start a reveal, and delivery-only updates leave a running reveal alone.
    if (presented.current === views) return
    presented.current = views
    const incoming = observed.liveUpdate && newestIncoming(visible, freshKeys)
    if (incoming) setReveal({ key: incoming.key, body: incoming.body, startedAt: performance.now() })
  }, [views, visible, freshKeys, observed.liveUpdate])

  const conversationRef = useRef<HTMLDivElement>(null)
  const visibleKeys = useMemo(() => visible.map(view => view.key), [visible])
  const latest = useLatestScroll<HTMLDivElement>(visible.length, `${sender}:${recipient}:${participantID ?? ''}`, undefined, undefined, visibleKeys, conversationRef)
  const focusedParticipant = participantID && people.find(person => person.id === participantID)
  const paused = Boolean(board.data?.project_paused || board.data?.decider.paused)
  const runningExecutors = board.data?.intents.running ?? 0

  function focusComposer() {
    composerRef.current?.querySelector<HTMLTextAreaElement>('textarea')?.focus()
  }

  return (
    <Page
      title="通信"
      actions={
        <Button size="sm" variant="outline" className="gap-1.5" onClick={focusComposer}>
          <Send className="h-3.5 w-3.5" />
          下发
        </Button>
      }
      scroll={false}
      className="@container"
    >
      <div className={cn('flex h-full min-h-0 w-full flex-col gap-3 overflow-y-auto overscroll-contain pt-4 pb-[max(1rem,env(safe-area-inset-bottom))] sm:pt-5 sm:pb-[max(1.25rem,env(safe-area-inset-bottom))] @3xl:grid @3xl:grid-cols-[248px_minmax(0,1fr)] @3xl:gap-4 @3xl:overflow-hidden', pageGutter)}>
        <WorkspaceSidebar
          label="参与者"
          summary={participants.error ? '读取失败' : `${people.length} 位参与者`}
          expanded={sidebarOpen}
          onToggle={() => setSidebarOpen(open => !open)}
        >
          <div className="flex max-h-[min(55dvh,24rem)] min-h-0 flex-col gap-3 overflow-y-auto overscroll-contain @3xl:max-h-none @3xl:overflow-hidden">
            <Panel
              title={`参与者（${people.length}）`}
              className="@3xl:flex @3xl:min-h-0 @3xl:flex-col"
              bodyClassName="p-1.5 @3xl:min-h-0 @3xl:flex-1 @3xl:overflow-y-auto"
              extra={
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label="刷新参与者"
                  title="刷新参与者"
                  onClick={() => participants.reload()}
                >
                  <RefreshCw className={`h-3.5 w-3.5 ${participants.loading ? 'motion-safe:animate-spin' : ''}`} />
                </Button>
              }
            >
              {participants.loading && !participants.data && <SkeletonList count={4} />}
              {participants.error && (
                <div className="p-1">
                  <Callout tone="destructive">
                    <div className="flex flex-wrap items-center gap-2">
                      <span>读参与者失败：{participants.error}</span>
                      <Button size="xs" variant="outline" onClick={() => participants.reload()}>重试</Button>
                    </div>
                  </Callout>
                </div>
              )}
              {!participants.loading && !participants.error && people.length === 0 && (
                <EmptyState
                  compact
                  icon={Users}
                  title="还没有参与者"
                  description="意图开始执行后，参与者会出现在这里。"
                />
              )}
              <ul role="list" aria-label="参与者名单">
                {people.map((p) => (
                  <ParticipantRow key={p.id} p={p} onOpenIntent={onOpenIntent} />
                ))}
              </ul>
            </Panel>
            <div className="flex shrink-0 flex-col gap-3">
              <OperatorInstructionsCard />
            </div>
          </div>
        </WorkspaceSidebar>

        <section className="saker-panel saker-conversation flex min-h-min min-w-0 flex-1 flex-col overflow-hidden rounded-xl @3xl:min-h-0" aria-label="项目对话">
          <header className="saker-panel-header flex shrink-0 flex-wrap items-center gap-2.5 border-b border-hairline px-4 py-2.5">
            <MessageSquare className="size-4 text-primary" aria-hidden="true" />
            <h2 className="saker-section-title">对话</h2>
            <span role="status" className={cn('inline-flex items-center gap-1.5 text-xs', observed.status === 'live' ? 'text-success' : 'text-ink-3')}>
              <span className="size-1.5 rounded-full bg-current" aria-hidden="true" />
              {STREAM_LABEL[observed.status]}
            </span>
            <Button
              size="icon-xs"
              variant="ghost"
              className="ml-auto"
              aria-label="重新连接通信流"
              title="重新连接通信流"
              onClick={() => observed.reload()}
            >
              <RefreshCw className={`h-3.5 w-3.5 ${observed.loading ? 'motion-safe:animate-spin' : ''}`} />
            </Button>
            <Popover>
              <PopoverTrigger asChild>
                <Button size="xs" variant="ghost" aria-label="更多通信工具" title="更多通信工具">
                  更多
                </Button>
              </PopoverTrigger>
              <PopoverContent align="end" className="w-60 p-1.5">
                <Button
                  size="xs"
                  variant="ghost"
                  className="w-full justify-start"
                  title="整个实例的 IOA 原始观察（含其他项目与未关联会话）"
                  onClick={() => setNativeOpen(true)}
                >
                  <Terminal className="h-3.5 w-3.5" />
                  实例原始观察
                </Button>
                <p className="px-2 pt-1 text-xs leading-4 text-ink-3">
                  查看 IOA 记录的原始投递与寻址。
                </p>
              </PopoverContent>
            </Popover>
          </header>

          <div className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-hairline px-3 py-1.5">
            <div className="flex min-w-0 flex-1 basis-full gap-2 @sm:basis-auto @3xl:flex-none">
              <FilterSelect label="发送者" value={sender} onChange={setSender} people={people} />
              <FilterSelect label="收件人" value={recipient} onChange={setRecipient} people={people} />
            </div>
            <DeliveryHelp />
            {participantID && (
              <div className="flex min-w-0 items-center gap-1.5 rounded-md bg-primary/10 px-2 py-0.5 text-xs">
                <span className="truncate" title={participantID}>执行者 · {focusedParticipant ? focusedParticipant.title : participantID}</span>
                <Button size="xs" variant="ghost" className="shrink-0" onClick={onClearParticipant}>显示全部参与者</Button>
              </div>
            )}
            {(sender !== 'all' || recipient !== 'all') && (
              <Button size="xs" variant="ghost" onClick={() => {
                setSender('all')
                setRecipient('all')
              }}>
                清除筛选
              </Button>
            )}
            <span className="saker-nums ml-auto whitespace-nowrap text-xs text-ink-3">{visible.length} 条</span>
          </div>

          {observed.error && (
            <div className="shrink-0 border-b border-hairline p-2">
              <Callout tone="destructive">
                <div className="flex flex-wrap items-center gap-2">
                  <span>{observed.error}</span>
                  <Button size="xs" variant="outline" onClick={() => observed.reload()}>重试</Button>
                </div>
              </Callout>
            </div>
          )}

          <div className="relative min-h-24 flex-1 basis-0 @3xl:min-h-0">
            <div
              ref={latest.ref}
              role="region"
              aria-label="对话记录"
              tabIndex={0}
              className="saker-scroll h-full overflow-y-auto overscroll-contain focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/40"
            >
              <div ref={conversationRef} className="px-3 py-3 sm:px-6">
                {observed.loading && views.length === 0 && <SkeletonList count={5} />}
                {!observed.loading && !observed.error && visible.length === 0 && (
                  <EmptyState
                    compact
                    icon={MessageSquare}
                    title={views.length === 0 ? '还没有消息' : '这个筛选下没有记录'}
                    description={
                      views.length === 0
                        ? '在下方发消息给指挥官或某个意图。'
                        : '换一个发送者或收件人，或在下方下发一条消息。'
                    }
                  />
                )}
                {entries.length > 0 && (
                  <div role="list" aria-label="项目消息">
                    {entries.map((entry, index) => (
                      <div key={entry.key} role="listitem">
                        {entry.day && entry.day !== entries[index - 1]?.day && <DayDivider day={entry.day} />}
                          {entry.kind === 'notices'
                            ? <MechanicalNotices views={entry.views} />
                            : <ProjectedMessage
                                view={entry.view}
                                revealAt={reveal?.key === entry.key && reveal.body === entry.view.body ? reveal.startedAt : undefined}
                              />}
                      </div>
                    ))}
                  </div>
                )}
              </div>
              <p role="status" aria-live="polite" className="sr-only">
                对话共 {visible.length} 条，最新消息在底部
              </p>
            </div>
            {!latest.pinned && (
              <button
                type="button"
                onClick={latest.jump}
                className="absolute bottom-3 left-1/2 z-10 flex -translate-x-1/2 items-center gap-1.5 rounded-full border border-primary/30 bg-popover px-3 py-1.5 text-xs font-medium text-ink shadow-elevated transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              >
                <ArrowDown className="h-3.5 w-3.5" />
                {latest.unread > 0 ? `${latest.unread} 条新消息` : '回到最新'}
              </button>
            )}
          </div>

          {/* The single 下发 entry: the same component as the graph's right dock,
              condensed to a chat bar so it does not cover the conversation. */}
          <div
            ref={composerRef}
            className="saker-conversation-composer max-h-[min(46dvh,16rem)] shrink-0 overflow-y-auto overscroll-contain border-t border-hairline @3xl:max-h-[46dvh]"
          >
            <ChatComposer
              compact
              paused={paused}
              runningExecutors={runningExecutors}
              onSent={board.reload}
            />
          </div>
        </section>
      </div>


      <Dialog open={nativeOpen} onOpenChange={setNativeOpen}>
        <DialogContent className="flex h-[min(88vh,860px)] w-[min(96vw,1180px)] max-w-none flex-col gap-0 overflow-hidden p-0">
          <DialogHeader className="shrink-0 border-b border-hairline px-5 py-4 pr-12 text-left">
            <DialogTitle>实例原始观察</DialogTitle>
            <DialogDescription className="text-[12px]">
              整个实例（含其他项目与未关联会话）的 IOA 原始观察，用于和「运行」页核对。观察到消息不代表对方已读。
            </DialogDescription>
          </DialogHeader>
          <div className="min-h-0 flex-1">
            <NativeRecords people={people} />
          </div>
        </DialogContent>
      </Dialog>
    </Page>
  )
}

/** Keep the rows where both ends pass the page's sender/recipient filter. */
function filterViews(
  views: readonly ProjectedMessageView[],
  sender: string,
  recipient: string,
  participantID?: string | null,
): ProjectedMessageView[] {
  return views.filter(view =>
    (!participantID || view.from.id === participantID || view.to.id === participantID) &&
    participantMatches(view.from.id, sender) && participantMatches(view.to.id, recipient),
  )
}

function participantMatches(id: string, filter: string): boolean {
  if (!filter || filter === 'all') return true
  if (filter === 'executors') return id.startsWith('pt_')
  return id === filter
}

function FilterSelect({
  label,
  value,
  onChange,
  people,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  people: Participant[]
}) {
  return (
    <label className="flex min-w-0 flex-1 items-center gap-1 text-xs text-ink-3">
      <span className="shrink-0">{label}</span>
      <select
        className="h-7 min-w-0 flex-1 rounded-md border border-hairline bg-card px-1.5 text-xs text-ink-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 @3xl:w-[156px]"
        value={value}
        onChange={(event) => onChange(event.target.value)}
        aria-label={`按${label}筛选`}
      >
        <option value="all">全部</option>
        <option value="commander">指挥官</option>
        <option value="operator">操作员</option>
        <option value="executors">全部执行者</option>
        {people.filter((p) => p.id.startsWith('pt_')).map((p) => (
          <option key={p.id} value={p.id}>{p.title}</option>
        ))}
      </select>
    </label>
  )
}

function DeliveryHelp() {
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button size="xs" variant="ghost" aria-label="投递状态怎么读">状态说明</Button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80 text-xs leading-relaxed">
        <p className="text-[12px] font-medium text-ink">投递位置</p>
        <p className="mt-1 text-ink-2">这些是 IOA 记录在传输侧的位置，不是已读回执。</p>
        <ul className="mt-1 space-y-0.5 text-ink-2">
          <li><span className="text-ink">IOA 已保存</span>：记录已写入 IOA；创建时目标会话不在运行，下一次运行才开始读</li>
          <li><span className="text-ink">收件箱已接收</span>：创建时目标会话在活跃运行中，harness 已把它交给该会话的收件箱</li>
          <li><span className="text-ink">未送达</span>：收件地址在哪个项目都解析不出参与者，没有进入任何收件箱；新出现的这类记录会给发件人退回一条机械通知，请按提示的地址重发</li>
          <li><span className="text-ink">已回复</span>：后来有消息通过 <code>refs.messages</code> 指向这条</li>
          <li><span className="text-ink">投递核对</span>：展开某条消息的「投递核对」，并列原始地址、实际收件人、发送时的运行、下一次运行与输入记录状态；只读运行日志，已进入运行输入不等于模型已读</li>
        </ul>
        <p className="mt-2 text-ink-3">一条消息 = 一条 IOA 记录，不代表对方已读，也不代表结论；事实与证据在「图谱」里。</p>
      </PopoverContent>
    </Popover>
  )
}

function DayDivider({ day }: { day: string }) {
  return (
    <div className="my-3 flex items-center gap-2 text-xs text-ink-3">
      <span className="h-px flex-1 bg-hairline" />
      <span className="rounded-full bg-surface-2/60 px-2 py-0.5 font-mono saker-nums">{day}</span>
      <span className="h-px flex-1 bg-hairline" />
    </div>
  )
}

function MechanicalNotices({ views }: { views: ProjectedMessageView[] }) {
  const latest = views.at(-1)!
  return (
    <details className="group/notices mx-auto my-2 w-fit max-w-full rounded-xl border border-hairline bg-surface-2/45 open:w-full">
      <summary className="flex cursor-pointer list-none flex-wrap items-center justify-center gap-x-2 gap-y-1 rounded-xl px-3 py-1.5 text-xs text-ink-2 hover:bg-surface-2 focus-visible:outline-2 focus-visible:outline-ring [&::-webkit-details-marker]:hidden">
        <Server aria-hidden="true" className="size-3.5 text-ink-3" />
        机械通知 {views.length} 条
        <span className="saker-nums text-ink-3">{fmtTime(latest.message.created_at).slice(6)}</span>
        <ChevronRight aria-hidden="true" className="size-3.5 text-ink-3 group-open/notices:rotate-90" />
      </summary>
      <div className="border-t border-hairline px-2 sm:px-3">
        {views.map(view => <ProjectedMessage key={view.key} view={view} />)}
      </div>
    </details>
  )
}

function NativeRecords({ people }: { people: Participant[] }) {
  // This dialog is the whole-instance audit; the project-scoped projection of
  // the same records lives in the conversation timeline above.
  const observed = usePoll(api.instanceIOAObservations, 4000)
  const records = observed.data?.records ?? []
  const sessions = observed.data?.sessions ?? {}
  const maps = useMemo(() => buildRecordMaps(sessions, people, records), [sessions, people, records])
  const freshRecordKeys = useFreshKeys(observed.data?.records, nativeRecordKey)
  return <div className="flex min-h-0 flex-1 flex-col">
    <div className="shrink-0 space-y-1.5 border-b border-hairline px-3 py-2 text-xs leading-5 text-ink-3">
      <p>
        实例最近 500 条观察，包含其他项目和未关联会话 · {records.length} 条 · 观察到消息不代表对方已读。
        本项目的消息已在对话页按投影显示；这里是跨项目的原始审计。
      </p>
      <details className="rounded-md border border-hairline bg-surface-2/40 px-2.5 py-1.5">
        <summary className="cursor-pointer select-none text-ink-2 hover:text-ink">这些记录怎么读？</summary>
        <ul className="mt-1 space-y-0.5 pl-0.5">
          <li><span className="text-ink-2">一条卡片 = IOA 里的一次投递原始记录</span>；「记录详情」里是 IOA 消息 id、发送节点和原始会话 id。</li>
          <li><span className="text-ink-2">意图</span>：左边是来源、右边是接收方，标题已还原成会话/参与者名称。显示「控制台直投」表示控制台经 IOA 直接送进对方会话，IOA 记录里没有来源会话，发送方以内容里的 <code>saker_from</code> 为准。</li>
          <li><span className="text-ink-2">寻址头</span>：Saker 注入的 <code>[collab]</code>、<code>[消息]</code>、<code>[机械通知]</code> 都已拆成字段，正文从换行之后开始。</li>
          <li><span className="text-ink-2">会话短串</span>（如 <code>9da4e9bb76…</code>）：接收方 harness 会话 id 前 10 位，只用于和「运行」页核对。</li>
        </ul>
      </details>
    </div>
    {observed.error && <div className="px-3 pt-2"><Callout tone="destructive">{observed.error}</Callout></div>}
    {observed.loading && records.length === 0 && <div className="p-2"><SkeletonList count={4} /></div>}
    {records.length === 0 && !observed.loading && !observed.error && (
      <EmptyState
        compact
        title="暂无 IOA 观察"
        description="运行中的原生会话消息会出现在这里；观察到消息不代表对方已读。"
      />
    )}
    <ScrollArea className="min-h-0 flex-1">
      <div role="list" aria-label="IOA 原生记录" className="space-y-2 p-3">
        {records.map((rec, index) => (
          <NativeMessage key={nativeRecordKey(rec)} rec={rec} maps={maps} defer={index >= 8} fresh={freshRecordKeys.has(nativeRecordKey(rec))} />
        ))}
      </div>
    </ScrollArea>
  </div>
}

/** One raw IOA observation, rendered as direction + addressing facts + body. */
function NativeMessage({ rec, maps, defer, fresh }: { rec: IOARecord; maps: RecordMaps; defer: boolean; fresh: boolean }) {
  const env = rec.envelope
  const view = describeRecord(rec, maps)
  const event = env?.event ?? ''
  // "sending" is IOA's in-flight transport state. 中断式投递 was aimed at a turn
  // that was running *at the moment the record was observed*; it is an event,
  // not a state, so the dot marks it only while it is the fresh row instead of
  // turning old history into a permanent marker.
  const live = env?.status === 'sending' || (fresh && Boolean(env?.interrupt))
  const chips: { key: string; node: ReactNode }[] = [
    { key: 'source', node: <span data-ioa-source-note>来源地址解析：{view.fromDetail}</span> },
    { key: 'target', node: <span data-ioa-target-note>目标：{view.toDetail}</span> },
  ]
  if (view.header?.noticeFactId) {
    const version = view.header.noticeVersion > 0 ? ` v${view.header.noticeVersion}` : ''
    chips.push({
      key: 'notice',
      node: <span title="机械通知：只携带事实指针，不是对话，也不授权执行">事实 <span className="font-mono">{view.header.noticeFactId}</span>{version}（机械通知）</span>,
    })
  }
  if (view.header?.kind) {
    chips.push({
      key: 'kind',
      node: <span title={`消息语义由发送方声明：kind=${view.header.kind}`}>类型 {messageKindLabel(view.header.kind)}</span>,
    })
  }
  if (view.header?.messageId) {
    chips.push({
      key: 'message',
      node: <span className="font-mono" title="项目消息编号">{view.header.messageId}</span>,
    })
  }
  if (view.header?.inReplyTo) {
    chips.push({
      key: 'reply',
      node: <span>回复 <span className="font-mono">{view.header.inReplyTo}</span></span>,
    })
  }
  if ((view.header?.facts.length ?? 0) > 0) {
    chips.push({
      key: 'facts',
      node: <span title={(view.header?.facts ?? []).join('\n')}>引用事实 {view.header?.facts.length} 条</span>,
    })
  }
  if (env?.agent?.name) {
    chips.push({ key: 'agent', node: <span title={`子代理 ${env.agent.name}${env.agent.type ? ` · ${env.agent.type}` : ''}`}>子代理 {env.agent.name}</span> })
  }
  if (env?.call_id) {
    chips.push({ key: 'call', node: <span className="font-mono" title="派发调用 id">调用 {env.call_id}</span> })
  }
  return <article role="listitem" data-ioa-seq={rec.seq} data-ioa-event={event} className={`overflow-hidden rounded-lg border border-hairline bg-card/40 ${defer ? '[contain-intrinsic-size:auto_8rem] [content-visibility:auto]' : ''}`}>
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 px-3 pt-2.5">
      {live && (
        <span
          aria-hidden="true"
          title={env?.interrupt ? '中断式投递：刚刚打断对方的运行' : '投递中'}
          className="inline-block h-1.5 w-1.5 shrink-0 rounded-full bg-success"
        />
      )}
      <Badge size="sm" variant={event === 'message' ? 'info' : 'muted'} title="IOA 协议事件类型">{eventLabel(event)}</Badge>
      <span
        data-ioa-endpoint="source"
        title={view.sender.node || undefined}
        className="min-w-0 text-[12px] font-medium text-ink-2"
      >{view.sender.label}</span>
      {view.sender.claim && <span className="text-xs text-ink-3">{view.sender.claim}</span>}
      <span className="text-ink-3" aria-hidden>→</span>
      <span
        data-ioa-endpoint="target"
        title={view.to?.hint}
        className={`min-w-0 text-[12px] font-medium ${view.to ? 'text-info' : 'italic text-ink-3'}`}
      >{view.to?.label ?? '目标未标注'}</span>
      {view.sameSession && <Badge size="sm" variant="warning">来源与目标为同一会话</Badge>}
      {env?.interrupt && <Badge size="sm" variant="warning" title="要求中断对方当前模型请求后立即投递">中断式投递</Badge>}
      {env?.status && <Badge size="sm" variant="muted" title="harness 报告的投递状态">{env.status}</Badge>}
      <time className="saker-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3" title={rec.created_at || rec.observed_at}>{fmtTime(rec.created_at || rec.observed_at)}</time>
    </div>
    <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 px-3 pt-1 text-xs text-ink-3">
      {chips.map((chip, i) => (
        <span key={chip.key} className="flex items-center gap-1.5">{i > 0 && <span aria-hidden className="text-ink-3/50">·</span>}{chip.node}</span>
      ))}
    </div>
    <div data-ioa-body className="saker-break mx-3 my-2 whitespace-pre-wrap rounded-r-md border-l-2 border-info/50 bg-surface-2/40 px-3 py-2 text-[12.5px] leading-relaxed text-ink-2">{view.body || '（无正文）'}</div>
    <details data-ioa-details className="border-t border-hairline px-3 py-1.5 text-xs text-ink-3">
      <summary className="cursor-pointer select-none hover:text-ink">记录详情（原始 id 与时间）</summary>
      <div className="mt-1 space-y-0.5">
        <DetailLine label="IOA 消息" value={rec.ioa_message_id || '—'} hint="IOA 传输层的消息 id，与项目消息编号不同" />
        {env?.id && <DetailLine label="事件 id" value={env.id} hint="应用层事件 id；同一消息的重试复用它，便于去重" />}
        {rec.sender && <DetailLine label="发送节点" value={rec.sender} hint="IOA 节点指纹（控制台/宿主各有一个），不是参与者 id" />}
        {env?.source?.session_id && <DetailLine label="来源地址" value={env.source.session_id} />}
        {env?.target?.session_id && <DetailLine label="目标地址" value={env.target.session_id} />}
        {env?.call_id && <DetailLine label="调用" value={env.call_id} />}
        {rec.created_at && <DetailLine label="创建时间" value={fmtTime(rec.created_at)} />}
        <DetailLine label="观察时间" value={fmtTime(rec.observed_at)} />
      </div>
    </details>
    {rec.error && <div className="px-3 pb-2"><Callout tone="destructive">{rec.error}</Callout></div>}
  </article>
}

function DetailLine({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="flex gap-2">
      <span className="w-16 shrink-0 text-ink-3/80">{label}</span>
      <span className="saker-break min-w-0 flex-1 font-mono" title={hint ?? value}>{value}</span>
    </div>
  )
}

function ParticipantRow({ p, onOpenIntent }: { p: Participant; onOpenIntent?: (intentID: string) => void }) {
  const intentID = p.intent_id
  return (
    <li
      className="mb-0.5 rounded-lg px-2.5 py-2 transition-colors hover:bg-surface-2 focus-within:bg-surface-2/60"
      data-participant-id={p.id}
    >
      <div className="flex items-center gap-2">
        <span
          className={`inline-block h-1.5 w-1.5 shrink-0 rounded-full ${p.contactable ? 'bg-success' : 'bg-ink-3/50'}`}
          title={p.contactable ? '可联系' : '已结束，需显式重开'}
        />
        <span className="min-w-0 truncate text-[12px] font-medium text-ink">{p.title}</span>
        {p.kind === 'commander' && <Badge size="sm" variant="secondary">指挥官</Badge>}
        <span className="saker-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3">#{p.generation ?? 0}</span>
      </div>
      <div className="mt-0.5 truncate font-mono text-[11px] text-ink-3">{p.id}</div>
      {intentID && onOpenIntent && (
        <Button size="xs" variant="ghost" onClick={() => onOpenIntent(intentID)}>查看图谱意图 →</Button>
      )}
      <div className="flex flex-wrap gap-1.5 font-mono text-[11px] text-ink-3">
        {p.status ? <span>{p.status}</span> : null}
        {p.profile ? <span className="truncate">· {p.profile}</span> : null}
        {p.model ? <span className="truncate">· {p.model}</span> : null}
      </div>
      {p.note && <div className="mt-0.5 text-xs leading-4 text-ink-3">{p.note}</div>}
    </li>
  )
}
