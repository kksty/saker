import { useEffect, useMemo, useRef, useState } from 'react'
import { ChevronRight, Command, History, RefreshCw, Search } from 'lucide-react'
import { Badge, Button, Callout, Input, Spinner } from '@cyber/ui'
import { api } from '@/lib/api'
import {
  appendRunHistory,
  commandDetailText,
  commandMatches,
  historyEventSummary,
  nativeSessionErrorText,
  nextRunHistoryCursor,
} from '@/lib/run-native'
import type { NativeSessionEvent, RunCommandsResponse, RunHistoryPage } from '@/lib/types'

export function RunCommandsPanel({ runID, sessionID }: { runID: string; sessionID?: string }) {
  const [data, setData] = useState<RunCommandsResponse>()
  const [error, setError] = useState<unknown>()
  const [loading, setLoading] = useState(false)
  const [query, setQuery] = useState('')

  async function load() {
    if (loading) return
    setLoading(true)
    setError(undefined)
    try {
      setData(await api.runCommands(runID))
    } catch (e) {
      setError(e)
    } finally {
      setLoading(false)
    }
  }

  const commands = useMemo(
    () => (data?.commands ?? []).filter((command) => commandMatches(command, query)),
    [data, query],
  )
  const catalog = Array.isArray(data?.commands) ? data!.commands : undefined
  const failure = error ? nativeSessionErrorText(error) : null

  return (
    <section aria-label="原生命令" data-testid="run-native-commands" className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <Command className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
        <span className="text-[12px] font-medium text-ink">原生命令</span>
        {sessionID && <span className="font-mono text-[11px] text-ink-3">会话 {sessionID.slice(0, 12)}…</span>}
        <Button size="xs" variant="outline" className="ml-auto" onClick={() => void load()} disabled={loading} aria-label="加载原生命令">
          {loading ? <Spinner size="sm" className="h-3 w-3" /> : <RefreshCw className={`h-3 w-3 ${loading ? 'motion-safe:animate-spin' : ''}`} />}
          {data ? '重新加载' : '加载命令'}
        </Button>
      </div>
      {!data && !error && !loading && (
        <p className="text-[11px] leading-relaxed text-ink-3">
          按需读取宿主会话的命令目录（ListCommands）。这里只列命令，不执行；执行仍走会话自己的 shell/REPL。
        </p>
      )}
      {failure && (
        <Callout tone={failure.tone}>
          <span className="saker-break">{failure.text}</span>
          <Button size="xs" variant="outline" className="ml-2" onClick={() => void load()}>重试</Button>
        </Callout>
      )}
      {data && (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-0 flex-[1_1_180px]">
              <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" aria-hidden="true" />
              <Input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                aria-label="筛选原生命令"
                placeholder="筛选命令名、别名或说明"
                className="h-8 pl-7 text-[12px]"
                type="search"
                inputMode="search"
                enterKeyHint="search"
                autoComplete="off"
                spellCheck={false}
              />
            </div>
            <span className="saker-nums font-mono text-[11px] text-ink-3">
              {catalog ? `${commands.length}/${catalog.length} 条` : '命令数未读全'} · {data.source}
            </span>
          </div>
          {!catalog ? (
            <p className="text-[11px] leading-relaxed text-ink-3">
              宿主返回的命令目录没读全：缺少清单，不能当成「0 条命令」。
            </p>
          ) : catalog.length === 0 ? (
            <p className="text-[11px] leading-relaxed text-ink-3">
              宿主返回了空命令目录：这个会话没有可枚举的原生命令（或宿主版本不支持 ListCommands）。
            </p>
          ) : commands.length === 0 ? (
            <p className="text-[11px] leading-relaxed text-ink-3">没有匹配「{query.trim()}」的命令。</p>
          ) : (
            <ul role="list" aria-label="原生命令列表" className="space-y-1">
              {commands.map((command) => {
                const detail = commandDetailText(command)
                return (
                  <li key={command.name} className="rounded border border-hairline bg-card/50 px-2.5 py-1.5">
                    <div className="flex flex-wrap items-baseline gap-x-2">
                      <code className="font-mono text-[12px] text-ink">/{command.name}</code>
                      {command.description && <span className="saker-break text-[11px] text-ink-2">{command.description}</span>}
                    </div>
                    {detail && <div className="saker-break font-mono text-[11px] text-ink-3">{detail}</div>}
                  </li>
                )
              })}
            </ul>
          )}
        </>
      )}
    </section>
  )
}

type HistoryProps = { runID: string; sessionID?: string; timeline?: boolean }

export function RunHistoryPanel({ runID, sessionID, timeline }: HistoryProps) {
  return <SessionHistory key={JSON.stringify([runID, sessionID])} runID={runID} sessionID={sessionID} timeline={timeline} />
}

function SessionHistory({ runID, sessionID, timeline }: HistoryProps) {
  const [events, setEvents] = useState<NativeSessionEvent[]>([])
  const [page, setPage] = useState<RunHistoryPage>()
  const [error, setError] = useState<{ cause: unknown; after: string }>()
  const cursors = useRef(new Set<string>())
  const [loading, setLoading] = useState(false)

  const requested = useRef(false)
  useEffect(() => {
    if (!timeline || requested.current) return
    requested.current = true
    void load('')
  }, [timeline])

  const cursor = nextRunHistoryCursor(page)
  const canLoadMore = Boolean(page && cursor)

  async function load(after: string) {
    if (loading) return
    setLoading(true)
    setError(undefined)
    try {
      const expectedSession = after ? page?.session_id ?? sessionID : sessionID
      const next = await api.runHistory(runID, after, undefined, expectedSession)
      if (next.run_id !== runID || (expectedSession && next.session_id !== expectedSession)) {
        throw {
          code: 'native_session_changed',
          message: '宿主历史的会话身份已变更，请刷新运行后从第一页读取历史。',
        }
      }
      const nextCursor = nextRunHistoryCursor(next)
      if ((next.has_more && !nextCursor) || (after && nextCursor && cursors.current.has(nextCursor))) {
        throw new Error('宿主历史分页没有推进，请重新加载。')
      }
      if (!after) cursors.current.clear()
      if (nextCursor) cursors.current.add(nextCursor)
      setEvents((previous) => appendRunHistory(after ? previous : [], next))
      setPage(next)
    } catch (e) {
      setError({ cause: e, after })
    } finally {
      setLoading(false)
    }
  }

  const failure = error ? nativeSessionErrorText(error.cause) : null

  return (
    <section aria-label="宿主历史" data-testid="run-native-history" className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <History className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
        <span className="text-[12px] font-medium text-ink">宿主历史</span>
        {sessionID && <span className="font-mono text-[11px] text-ink-3">会话 {sessionID.slice(0, 12)}…</span>}
        {!timeline && <Badge size="sm" variant="outline">canonical ListEvents</Badge>}
        <Button
          size="xs"
          variant="outline"
          className="ml-auto"
          onClick={() => void load('')}
          disabled={loading}
          aria-label={page ? '从第一页重新加载宿主历史' : '加载宿主历史第一页'}
        >
          {loading && !page ? <Spinner size="sm" className="h-3 w-3" /> : <RefreshCw className={`h-3 w-3 ${loading ? 'motion-safe:animate-spin' : ''}`} />}
          {page ? '从第一页重新加载' : '加载第一页'}
        </Button>
      </div>
      {!page && !error && !loading && (
        <p className="text-[11px] leading-relaxed text-ink-3">
          按需读取宿主侧的 canonical 事件历史（ListEvents）。它与账本事件流是两份记录：账本记录Saker的判断，这里记录会话实际发生的事。
        </p>
      )}
      {failure && error && (
        <Callout tone={failure.tone}>
          <span className="saker-break">{failure.text}</span>
          <Button
            size="xs"
            variant="outline"
            className="ml-2"
            onClick={() => void load(error.after)}
          >
            重试
          </Button>
        </Callout>
      )}
      {page && !canLoadMore && events.length === 0 && !error && (
        <p className="text-[11px] leading-relaxed text-ink-3">
          宿主返回了空页：这个会话在宿主侧没有事件（可能刚建立或已被宿主清理）。
        </p>
      )}
      {(events.length > 0 || canLoadMore) && (
        <>
          <ul role="list" aria-label="宿主历史事件" className="space-y-1">
            {events.map((item) => {
              if (timeline) return <TimelineEvent key={item.cursor} item={item}/>
              const summary = historyEventSummary(item.event)
              return (
                <li key={item.cursor} className="rounded border border-hairline bg-card/50 px-2.5 py-1.5">
                  <div className="flex flex-wrap items-baseline gap-x-2">
                    <Badge size="sm" variant="muted">{summary.kind}</Badge>
                    {summary.state && <span className="font-mono text-[11px] text-info">{summary.state}</span>}
                    <span className="saker-nums ml-auto font-mono text-[10px] text-ink-3" title="宿主游标">{item.cursor}</span>
                  </div>
                  <p className="saker-break mt-0.5 font-mono text-[11px] leading-relaxed text-ink-2">{summary.text}</p>
                  {summary.at && <p className="font-mono text-[10px] text-ink-3">{summary.at}</p>}
                </li>
              )
            })}
          </ul>
          <div className="flex flex-wrap items-center gap-2">
            <span className="saker-nums font-mono text-[11px] text-ink-3" role="status" aria-live="polite">
              已加载 {events.length} 条{canLoadMore ? '，还有更多' : '，已到末尾'}
            </span>
            {canLoadMore ? (
              <Button size="xs" variant="outline" className="ml-auto" onClick={() => void load(cursor)} disabled={loading} aria-label="加载更多宿主历史">
                {loading ? <Spinner size="sm" className="h-3 w-3" /> : null}
                {loading ? '加载中…' : '加载更多'}
              </Button>
            ) : (
              <span className="ml-auto text-[11px] text-ink-3">宿主历史已全部载入。</span>
            )}
          </div>
        </>
      )}
    </section>
  )
}

function TimelineEvent({ item }: { item: NativeSessionEvent }) {
  const [open, setOpen] = useState(false)
  const summary = useMemo(() => historyEventSummary(item.event), [item])
  return (
    <li className="border-b border-hairline/60">
      <button type="button" aria-expanded={open} onClick={() => setOpen(value => !value)}
        className="flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-xs text-ink-2 hover:bg-surface-2">
        <ChevronRight size={13} className={open ? 'shrink-0 rotate-90' : 'shrink-0'}/>
        <span className="max-w-[30%] truncate font-medium text-ink">{summary.kind}</span>
        {summary.state && <span className="max-w-[20%] truncate text-info">{summary.state}</span>}
        <span className="min-w-0 flex-1 truncate">{summary.text}</span>
        {summary.at && <time className="hidden text-[11px] text-ink-3 @3xl:block">{summary.at}</time>}
      </button>
      {open && <div className="px-3 pb-3">
        <div className="saker-break mb-1 font-mono text-[10px] text-ink-3">{item.cursor}　{summary.at}</div>
        <pre className="saker-scroll max-h-96 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-surface-2 p-3 text-xs leading-5">{JSON.stringify(item.event, null, 2)}</pre>
      </div>}
    </li>
  )
}
