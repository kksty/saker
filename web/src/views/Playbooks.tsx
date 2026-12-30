import { errorText } from '@/lib/error-text'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Archive, Ban, BookMarked, Check, Copy, RefreshCw, Search, ShieldCheck, Sparkles, Trash2, Globe } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Chip,
  Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter, Textarea,
  EmptyState,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  useConfirm,
  ToggleGroup,
  ToggleGroupItem,
} from '@cyber/ui'
import { Page } from '@/components/Page'
import { api, projectID } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { useDebounced, useLoad } from '@/lib/hooks'
import { useCopyFeedback } from '@/lib/use-copy-feedback'
import type { Playbook, PlaybookStatus } from '@/lib/types'

const STATUS: Record<
  string,
  { label: string; variant: 'success' | 'warning' | 'muted'; hint: string }
> = {
  confirmed: { label: '已确认', variant: 'success', hint: '当前内容与确认回执一致，来源事实带原始证据且断言版本未变；这是确认记录，不等于独立核验或当前仍然适用' },
  candidate: { label: '候选', variant: 'warning', hint: '来源事实缺失、已更新或已撤回，缺少原始证据，正文被实质改写后尚未重新确认，或仅由指挥官提名' },
  retired: { label: '已退役', variant: 'muted', hint: '不再进入意图匹配；文本保留' },
}

const STATUS_ORDER: PlaybookStatus[] = ['confirmed', 'candidate', 'retired']

type SortMode = 'updated' | 'title'

function statusMeta(status: string) {
  return STATUS[status] ?? { label: status || '未知', variant: 'muted' as const, hint: '' }
}

function outcomeMeta(outcome?: string) {
  if (outcome === 'dead_end') return { label: '记录为死路', variant: 'caution' as const, icon: Ban }
  return { label: '记录为成功', variant: 'success' as const, icon: ShieldCheck }
}

function originLabel(origin: string) {
  return origin === 'executor' ? '执行者声明' : '指挥官提名'
}

function isParticipant(by: string) {
  return by.startsWith('pt_')
}

function curationActor(by: string) {
  if (by === 'operator') return '操作员'
  if (by === 'commander') return '指挥官'
  return '执行者'
}

function curationAction(action: string) {
  switch (action) {
    case 'edit':
      return '改了正文'
    case 'archive':
      return '归档'
    case 'restore':
      return '恢复'
    case 'retire':
      return '退役'
    case 'reconcile':
      return '离线校正'
    default:
      return action
  }
}

function needsReconfirmation(p: Pick<Playbook, 'status' | 'confirmations' | 'source_change' | 'content_changed'>): boolean {
  return p.status === 'candidate' && (p.confirmations?.length ?? 0) > 0 &&
    (Boolean(p.source_change) || p.content_changed === true)
}

function lastTextEdit(p: Playbook) {
  const curations = p.curations ?? []
  const last = curations[curations.length - 1]
  return last && last.action === 'edit' ? last : undefined
}

export function Playbooks() {
  const confirm = useConfirm()
  const [retiring, setRetiring] = useState<Playbook>()
  const [reason, setReason] = useState('')
  const [retireError, setRetireError] = useState('')

  const [q, setQ] = useState('')
  const query = useDebounced(q, 150)
  const [status, setStatus] = useState<PlaybookStatus | 'all'>('all')
  const [tag, setTag] = useState<string | null>(null)
  const searchInput = useRef<HTMLInputElement>(null)
  const [sort, setSort] = useState<SortMode>('updated')
  const [selected, setSelected] = useState<string | null>(null)
  const { feedback: copyFeedback, copy } = useCopyFeedback()
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [archived, setArchived] = useState(false)
  const params = { q: query, status: status === 'all' ? '' : status, tag: tag ?? '', archived: archived ? 'only' : 'exclude' }
  const list = useLoad(() => api.playbooksPage(params), [query, status, tag, archived])
  const [extra, setExtra] = useState<Playbook[]>([])
  const [nextCursor, setNextCursor] = useState('')
  const generation = useRef(0)
  useEffect(() => {
    generation.current++
    setBusy('')
    setExtra([])
    setNextCursor(list.data?.next_cursor ?? '')
    return () => { generation.current++ }
  }, [list.data, query, status, tag, archived])
  const entries = useMemo(() => [...(list.data?.playbooks ?? []), ...extra], [list.data, extra])
  const [history, setHistory] = useState<{
    id: string
    rows: { version: number; operation: string; at: string; value?: Playbook }[]
    next?: string
  }>()

  const counts = useMemo(() => {
    if (list.data?.counts) return list.data.counts
    const out: Record<string, number> = {}
    for (const p of entries) out[p.status] = (out[p.status] ?? 0) + 1
    return out
  }, [entries, list.data])

  const tags = useMemo(() => {
    const out = new Map<string, number>()
    for (const p of entries) for (const t of p.tags ?? []) out.set(t, (out.get(t) ?? 0) + 1)
    return [...out.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  }, [entries])

  const filtered = useMemo(() => {
    const rows = [...entries]
    const confirmed = (p: Playbook) => (p.status === 'confirmed' ? 0 : 1)
    if (sort === 'title') rows.sort((a, b) => a.title.localeCompare(b.title, 'zh'))
    else {
      rows.sort((a, b) =>
        confirmed(a) - confirmed(b)
        || (b.updated_at > a.updated_at ? 1 : b.updated_at < a.updated_at ? -1 : 0)
        || a.id.localeCompare(b.id))
    }
    return rows
  }, [entries, sort])

  const current = filtered.find((p) => p.id === selected) ?? filtered[0]
  const hasFilter = Boolean(query || tag || status !== 'all')
  const firstLoad = list.loading && entries.length === 0

  async function more() {
    if (!nextCursor || busy || list.loading || list.refreshing) return
    const request = generation.current
    setBusy('page')
    setError('')
    try {
      const page = await api.playbooksPage({ ...params, cursor: nextCursor })
      if (request !== generation.current) return
      setExtra(old => [...old, ...page.playbooks])
      setNextCursor(page.next_cursor ?? '')
    } catch (e) {
      if (request === generation.current) setError(errorText(e))
    } finally {
      if (request === generation.current) setBusy('')
    }
  }

  async function archive(p: Playbook) {
    const request = generation.current
    setBusy(p.id)
    setError('')
    try {
      await api.archivePlaybook(p, !p.archived)
      if (request === generation.current) list.reload()
    } catch (e) {
      if (request === generation.current) setError(errorText(e))
    } finally {
      if (request === generation.current) setBusy('')
    }
  }

  async function readHistory(p: Playbook, cursor = '') {
    const request = generation.current
    setBusy(p.id)
    setError('')
    try {
      const page = await api.playbookHistory(p.id, cursor)
      if (request !== generation.current) return
      setHistory(old => ({
        id: p.id,
        rows: cursor && old?.id === p.id ? [...old.rows, ...page.history] : page.history,
        next: page.next_cursor,
      }))
    } catch (e) {
      if (request === generation.current) setError(errorText(e))
    } finally {
      if (request === generation.current) setBusy('')
    }
  }

  async function retire(p: Playbook) {
    if (!reason.trim() || busy) return
    setRetireError('')
    setBusy(p.id)
    setError('')
    try {
      await api.retirePlaybook(p, reason)
      setRetiring(undefined)
      list.reload()
    } catch (e) {
      setRetireError(errorText(e))
    } finally {
      setBusy('')
    }
  }

  async function remove(p: Playbook) {
    if (!await confirm({title:'删除这条战场知识？',description:`删除「${p.title}」的记录；来源事实和已发布的世界知识保留。`,confirmLabel:'删除',destructive:true})) return
    setBusy(p.id); setError('')
    try { await api.deletePlaybook(p.id,p.updated_at); list.reload() }
    catch(e) { setError(errorText(e)) }
    finally { setBusy('') }
  }

  return (
    <Page
      title="战场知识"
      subtitle={`${archived ? '归档' : '当前'}知识 · 已载 ${entries.length}/${list.data?.total ?? 0} 条 · 已确认 ${counts.confirmed ?? 0} · 候选 ${counts.candidate ?? 0}`}
      scroll={false}
      className="@container"
    >
      <Dialog open={!!retiring} onOpenChange={open => { if (!open && !busy) setRetiring(undefined) }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>退役这条战场知识？</DialogTitle>
            <DialogDescription>「{retiring?.title}」将退出意图匹配，正文和历史记录会保留。</DialogDescription>
          </DialogHeader>
          <label className="grid gap-2 text-ui">
            退役理由
            <Textarea value={reason} required rows={3} disabled={!!busy} onChange={e => setReason(e.target.value)} placeholder="说明这条记录为什么不再适用" />
          </label>
          {retireError && <Callout tone="warning">{retireError}</Callout>}
          <DialogFooter>
            <Button variant="outline" disabled={!!busy} onClick={() => setRetiring(undefined)}>取消</Button>
            <Button variant="destructive" disabled={!!busy || !reason.trim()} onClick={() => retiring && void retire(retiring)}>
              {busy ? '退役中…' : '确认退役'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <div className="flex h-full min-h-0 flex-col overflow-y-auto overscroll-contain @3xl:flex-row @3xl:overflow-hidden">
        <aside className="flex h-[min(50vh,26rem)] min-h-[360px] w-full shrink-0 flex-col border-b border-hairline @3xl:h-auto @3xl:min-h-0 @3xl:w-[360px] @3xl:border-b-0 @3xl:border-r">
          <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-hairline p-3">
            <div className="relative min-w-0 basis-full">
              <Search className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" />
              <Input
                ref={searchInput}
                value={q}
                onChange={(e) => setQ(e.target.value)}
                placeholder="搜索名称、何时用、命令、标签"
                className="h-8 pl-7 text-[12px]"
                aria-label="搜索战场知识"
              />
            </div>
            <ToggleGroup ariaLabel="知识范围" value={archived ? 'archived' : 'current'}
              onValueChange={value => setArchived(value === 'archived')}>
              <ToggleGroupItem value="current" className="px-2">当前</ToggleGroupItem>
              <ToggleGroupItem value="archived" className="px-2"><Archive className="size-3.5" />归档</ToggleGroupItem>
            </ToggleGroup>
            <Select value={sort} onValueChange={(v) => setSort(v as SortMode)}>
              <SelectTrigger className="ml-auto h-8 w-[104px] shrink-0 border-hairline bg-transparent px-2 text-[12px] text-ink-3" aria-label="排序">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="updated" className="text-[12px]">最近更新</SelectItem>
                <SelectItem value="title" className="text-[12px]">按名称</SelectItem>
              </SelectContent>
            </Select>
            <Button
              size="icon-sm"
              variant="outline"
              className="shrink-0"
              aria-label="刷新战场知识"
              title="刷新列表"
              disabled={list.loading || list.refreshing}
              onClick={list.reload}
            >
              <RefreshCw className={`h-3.5 w-3.5 ${list.loading || list.refreshing ? 'motion-safe:animate-spin' : ''}`} />
            </Button>
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-hairline px-3 py-2">
            <ToggleGroup ariaLabel="战场知识状态" value={status} className="grid w-full grid-cols-4"
              onValueChange={value => setStatus(status === value ? 'all' : value as typeof status)}>
              <ToggleGroupItem value="all" className="gap-1 px-0.5 text-xs">
                全部
                <span className="saker-nums text-ink-2">{Object.values(counts).reduce((sum, count) => sum + count, 0)}</span>
              </ToggleGroupItem>
              {STATUS_ORDER.map(s => (
                <ToggleGroupItem key={s} value={s} title={STATUS[s]?.hint} className="gap-1 px-0.5 text-xs">
                  {STATUS[s]?.label ?? s}
                  <span className="saker-nums text-ink-2">{counts[s] ?? 0}</span>
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </div>

          {(tags.length > 0 || tag !== null) && (
            <div
              role="group"
              aria-label="标签筛选"
              className="flex max-h-16 shrink-0 flex-wrap items-center gap-1.5 overflow-y-auto border-b border-hairline px-3 py-1.5"
            >
              <span
                className="shrink-0 text-xs leading-7 text-ink-3"
                title="标签和后面的数字只统计已经载入到列表里的这些条目，不是全库计数；往下多载入一些会跟着变"
              >
                标签 · 已载入 {entries.length} 条内
              </span>
              {tag !== null && (
                <Button size="sm" variant="ghost" onClick={() => setTag(null)} aria-label="清除标签筛选">清除标签</Button>
              )}
              {tags.map(([name, count]) => (
                <Chip
                  key={name}
                  active={tag === name}
                  onClick={() => setTag(tag === name ? null : name)}
                  title={`已载入的 ${entries.length} 条里有 ${count} 条带这个标签；点一下按它筛选，会重新查服务端`}
                  className="max-w-full px-2 text-xs"
                >
                  <span className="min-w-0 saker-break">{name}</span>
                  <span className="saker-nums shrink-0 rounded bg-muted px-1 font-mono text-ink-3">{count}</span>
                </Chip>
              ))}
            </div>
          )}

          <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
            {firstLoad && <SkeletonList count={6} />}
            {list.error && (
              <div className="p-1">
                <Callout tone="destructive">
                  <div className="flex flex-wrap items-center gap-2">
                    <span>读取战场知识失败：{list.error}</span>
                    <Button size="xs" variant="outline" onClick={list.reload}>重试</Button>
                  </div>
                </Callout>
              </div>
            )}
            {!firstLoad && !list.error && entries.length === 0 && hasFilter && (
              <EmptyState
                compact
                title="没有匹配的战场知识"
                description="换个关键词，或点掉状态 / 标签过滤。"
                action={
                  <Button size="sm" variant="outline" onClick={() => { setQ(''); setTag(null); setStatus('all') }}>
                    清除筛选
                  </Button>
                }
              />
            )}
            {!firstLoad && !list.error && entries.length === 0 && !hasFilter && (
              <EmptyState
                compact
                icon={BookMarked}
                title={archived ? '没有归档的战场知识' : '还没有战场知识'}
                description={
                  archived
                    ? '归档的知识会出现在这里；归档不改文本，仍可恢复。'
                    : '执行者声明或指挥官提名后会先作为候选出现在这里，确认回执与当前来源、内容一致后才显示已确认。'
                }
                action={archived ? <Button size="sm" variant="outline" onClick={() => setArchived(false)}>查看当前</Button> : undefined}
              />
            )}
            <ul role="list" className="divide-y divide-hairline" aria-label="战场知识列表">
              {filtered.map((p, index) => {
                const st = statusMeta(p.status)
                const active = current?.id === p.id
                const rowTags = p.tags ?? []
                const orderedTags = tag && rowTags.includes(tag)
                  ? [tag, ...rowTags.filter((name) => name !== tag)]
                  : rowTags
                const previewTags = orderedTags.slice(0, 2)
                const remainingTags = orderedTags.slice(previewTags.length)
                return (
                  <li
                    key={p.id}
                    className={index >= 8 ? '[contain-intrinsic-size:auto_6.5rem] [content-visibility:auto]' : undefined}
                  >
                  <button
                    type="button"
                    onClick={() => setSelected(p.id)}
                    aria-current={active ? 'true' : undefined}
                    className={`block w-full rounded-lg px-2.5 py-2.5 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 ${
                      active ? 'bg-primary/[0.09] shadow-[inset_2px_0_0_var(--primary)]' : 'hover:bg-surface-2'
                    }`}
                  >
                    <div className="flex items-center gap-2">
                      <span className="min-w-0 truncate text-[13px] font-medium text-ink">{p.title}</span>
                      <Badge size="sm" variant={st.variant} className="ml-auto shrink-0">
                        {needsReconfirmation(p) ? '待重新确认' : st.label}
                      </Badge>
                    </div>
                    <div className="mt-0.5 line-clamp-2 text-[12px] leading-relaxed text-ink-2">
                      {p.when}
                    </div>
                    <div className="mt-1 flex items-center gap-2">
                      <div className="flex min-w-0 flex-1 items-center gap-1">
                        {previewTags.map((t) => (
                          <Badge key={t} size="sm" variant={tag === t ? 'primary' : 'muted'} className="min-w-0" title={t}>
                            <span className="truncate">{t}</span>
                          </Badge>
                        ))}
                        {remainingTags.length > 0 && (
                          <Badge size="sm" variant="muted" className="shrink-0 tabular-nums" title={remainingTags.join('、')}>
                            +{remainingTags.length}
                          </Badge>
                        )}
                      </div>
                      <span className="shrink-0 font-mono text-[11px] text-ink-3">{fmtTime(p.updated_at).slice(5)}</span>
                    </div>
                  </button>
                  </li>
                )
              })}
            </ul>
            <p role="status" aria-live="polite" className="sr-only">
              已载入 {entries.length} 条战场知识
            </p>
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-2 border-t border-hairline px-3 py-2 text-xs text-ink-3">
            <span className="saker-nums font-mono">已载入 {entries.length} / {list.data?.total ?? 0} 条</span>
            {nextCursor && (
              <Button size="xs" variant="ghost" className="ml-auto" disabled={!!busy || list.loading} onClick={() => void more()}>
                {busy === 'page' ? '加载中…' : '加载更多'}
              </Button>
            )}
          </div>
        </aside>

        <section className="min-h-[280px] min-w-0 flex-1 overflow-y-auto overscroll-contain @3xl:min-h-0">
          {!current ? (
            <div className="flex h-full items-center justify-center">
              {list.error && entries.length === 0 ? (
                <EmptyState
                  icon={BookMarked}
                  title="战场知识读取失败"
                  description={list.error}
                  action={<Button size="sm" variant="outline" onClick={list.reload}>重试</Button>}
                />
              ) : entries.length === 0 ? (
                <span className="text-[12px] text-ink-3">选中左侧条目查看详情</span>
              ) : (
                <EmptyState
                  icon={BookMarked}
                  title="没有匹配项"
                  description="换个关键词或状态试试。"
                />
              )}
            </div>
          ) : (
            <article className="mx-auto max-w-3xl px-5 py-5 sm:px-6">
              <header className="flex flex-wrap items-center gap-2">
                <h2 className="text-h4 min-w-0 break-words font-semibold text-ink">{current.title}</h2>
                <Badge variant={statusMeta(current.status).variant}>
                  {needsReconfirmation(current) ? '待重新确认' : statusMeta(current.status).label}
                </Badge>
                {(() => {
                  const o = outcomeMeta(current.outcome)
                  const Icon = o.icon
                  return (
                    <Badge variant={o.variant} className="gap-1">
                      <Icon className="h-3.5 w-3.5" />
                      {o.label}
                    </Badge>
                  )
                })()}
                <span className="ml-auto flex flex-wrap items-center gap-2 text-xs text-ink-3">
                  <span>{originLabel(current.origin)}</span>
                  {current.intent_id && <span className="font-mono">· {current.intent_id}</span>}
                  <span>· 更新于 {fmtTime(current.updated_at)}</span>
                  <span className="font-mono">· {current.id}</span>
                </span>
              </header>

              <p className="mt-1.5 text-[13px] leading-relaxed text-ink-2">{current.when}</p>

              {(current.source_changed || (current.status === 'candidate' && Boolean(current.source_change))) && (
                <Callout tone="warning" className="mt-3" data-testid="playbook-source-changed">
                  <div className="font-medium">{current.confirmations?.length ? '来源已变化，原确认仅留历史' : '来源不满足确认条件'}</div>
                  <p className="mt-1 text-[12px] leading-relaxed">
                    {current.source_change || '确认时引用的事实断言已经更新。'}
                    需按当前断言版本引用符合条件的来源事实，重新确认。
                  </p>
                </Callout>
              )}
              {current.content_changed && (
                <Callout tone="warning" className="mt-3" data-testid="playbook-content-changed">
                  <div className="font-medium">内容已变化，原确认仅留历史</div>
                  <p className="mt-1 text-[12px] leading-relaxed">
                    {current.content_change || '确认回执绑定的是改写前的内容版本。'}
                    旧回执与整理记录不会被改写；按新内容引用已有来源事实重新确认后恢复已确认。
                  </p>
                </Callout>
              )}
              {current.status === 'candidate' && !current.source_change && !current.content_changed && (() => {
                const edited = lastTextEdit(current)
                return (
                  <Callout tone="warning" className="mt-3">
                    {edited
                      ? `${curationActor(edited.by)}改过正文；若这是确认后的实质改写，原确认只覆盖旧内容，需按新内容引用来源事实重新确认。`
                      : current.origin === 'executor'
                        ? '执行者已声明这条知识。来源事实缺失、已更新或撤回、缺少原始证据，或确认回执与当前内容不一致时，条目显示为候选。'
                        : '这条知识由指挥官提名，目前显示为候选。'}
                  </Callout>
                )
              })()}
              {current.outcome === 'dead_end' && (
                <Callout tone="info" className="mt-3">
                  这条经验把当时的结果记录为死路；它只反映当时的条件，不是现在的结论，也不替你决定是否重试。
                </Callout>
              )}

              {current.doc && (
                <div className="mt-5">
                  <div className="saker-eyebrow mb-1.5">命令 / 判据 / 坑</div>
                  <div className="relative">
                    <pre className="saker-inset saker-break overflow-x-auto whitespace-pre-wrap rounded-md px-2.5 py-2 pr-20 font-mono text-[12px] leading-relaxed text-ink-2">
                      {current.doc}
                    </pre>
                    <Button
                      size="xs"
                      variant="ghost"
                      className="absolute right-1 top-1 h-7 gap-1 text-xs"
                      onClick={() => void copy(current.doc ?? '', current.id)}
                      title={copyFeedback?.key === current.id && copyFeedback.status === 'failed' ? '复制失败：请手动选择上面的文本' : '复制战场知识'}
                    >
                      {copyFeedback?.key === current.id && copyFeedback.status === 'ok' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                      {copyFeedback?.key === current.id
                        ? copyFeedback.status === 'ok' ? '已复制' : '复制失败'
                        : '复制'}
                    </Button>
                  </div>
                  {copyFeedback?.key === current.id && copyFeedback.status === 'failed' && (
                    <span role="status" className="mt-1 block text-xs leading-relaxed text-destructive">
                      剪贴板不可用；上面这段文本可以直接选中手工复制。
                    </span>
                  )}
                </div>
              )}

              {(current.tags ?? []).length > 0 && (
                <div role="group" aria-label="条目标签" className="mt-4 flex flex-wrap gap-1.5">
                  {(current.tags ?? []).map((t) => (
                    <Chip
                      key={t}
                      active={tag === t}
                      onClick={() => setTag(tag === t ? null : t)}
                      className="min-h-7 min-w-0 max-w-full rounded-md px-2 text-left text-xs"
                    >
                      <span className="saker-break min-w-0">{t}</span>
                    </Chip>
                  ))}
                </div>
              )}

              {(current.from_fact_ids ?? []).length > 0 && (
                <div className="mt-4">
                  <div className="saker-eyebrow mb-1.5">来源事实</div>
                  <div className="flex flex-wrap gap-1.5">
                    {(current.from_fact_ids ?? []).map((id) => (
                      <Badge key={id} size="sm" variant="muted" className="saker-break font-mono">
                        {id}
                        {current.from_fact_claims?.[id] ? ` · 断言 v${current.from_fact_claims[id]}` : ' · 断言版本未知'}
                      </Badge>
                    ))}
                  </div>
                </div>
              )}

              {(current.confirmations ?? []).length > 0 && (
                <details className="mt-3 rounded-lg border border-hairline" data-testid="playbook-confirmations">
                  <summary className="cursor-pointer list-none px-3 py-2 text-xs text-ink-2 [&::-webkit-details-marker]:hidden">
                    确认历史（{(current.confirmations ?? []).length} 次）：只追加，不改写旧回执；每条绑定当时的内容版本与来源断言版本
                  </summary>
                  <ul className="space-y-1.5 border-t border-hairline px-3 py-2">
                    {(current.confirmations ?? []).map((c, index) => (
                      <li key={`${c.at}:${index}`} className="text-xs leading-5 text-ink-2">
                        <span className="text-ink-3">{fmtTime(c.at)}</span>
                        {typeof c.content_version === 'number' && ` · 内容 v${c.content_version}`}
                        {c.source_run_id && <> · 运行 <span className="font-mono">{c.source_run_id}</span></>}
                        {c.from_fact_ids?.length ? (
                          <span>
                            {' '}· 依据：
                            {c.from_fact_ids.map((id) => (
                              <span key={id} className="font-mono">
                                {id}
                                {c.from_fact_claims?.[id] ? `（断言 v${c.from_fact_claims[id]}）` : '（版本未知）'}
                              </span>
                            ))}
                          </span>
                        ) : null}
                      </li>
                    ))}
                  </ul>
                </details>
              )}

              {(current.curations ?? []).length > 0 && (
                <div className="mt-4" data-testid="playbook-curations">
                  <div className="saker-eyebrow mb-1.5">整理记录</div>
                  <ul className="space-y-1">
                    {(current.curations ?? []).map((c, index) => (
                      <li key={`${c.at}:${index}`} className="text-xs leading-5 text-ink-2">
                        <span className="text-ink-3">{fmtTime(c.at)}</span>
                        {' · '}
                        {curationActor(c.by)}
                        {isParticipant(c.by) && <span className="font-mono"> {c.by}</span>}
                        {' · '}
                        {curationAction(c.action)}
                        {c.reason && <span> · {c.reason}</span>}
                      </li>
                    ))}
                  </ul>
                </div>
              )}

              {current.source_run_id && (
                <div className="mt-3 text-xs text-ink-3">
                  最近声明运行：<a className="font-mono underline decoration-hairline underline-offset-2 hover:text-ink" href={`?view=runs&run=${encodeURIComponent(current.source_run_id)}`}>{current.source_run_id}</a>
                </div>
              )}

              {error && (
                <Callout tone="destructive" className="mt-4">
                  {error}
                </Callout>
              )}

              <footer className="mt-6 flex flex-wrap items-center gap-2 border-t border-hairline pt-3 text-xs text-ink-3">
                <span>项目内共享的经验参考：不是事实、不进报告、不算覆盖，也不是推荐路线或必做下一步。</span>
                <span className="ml-auto flex items-center gap-1.5">
                  {current.status === 'confirmed' && <Sparkles className="h-3.5 w-3.5" />}
                  {current.status === 'retired' && <Archive className="h-3.5 w-3.5" />}
                </span>
                <Button size="sm" variant="outline" disabled={!!busy} onClick={() => window.location.assign(`/g/?view=kb&source_project=${encodeURIComponent(projectID())}&source_playbook=${encodeURIComponent(current.id)}`)}>
                  <Globe className="h-3.5 w-3.5" />提名为世界知识候选
                </Button>
                <Button size="sm" variant="outline" disabled={!!busy} onClick={() => void archive(current)}>
                  {current.archived ? '恢复' : '归档'}
                </Button>
                <Button size="sm" variant="ghost" disabled={!!busy} onClick={() => void readHistory(current)}>修订历史</Button>
                {current.status !== 'retired' && (
                  <Button
                    size="sm"
                    variant="outline"
                    className="border-destructive/35 text-destructive hover:border-destructive/50 hover:bg-destructive/10"
                    disabled={busy === current.id}
                    onClick={() => { setReason(''); setRetireError(''); setRetiring(current) }}
                  >
                    {busy === current.id ? '退役中…' : '退役'}
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="destructive"
                  disabled={!!busy}
                  onClick={() => remove(current)}
                >
                  <Trash2 className="h-3.5 w-3.5" />删除
                </Button>
              </footer>
              {history?.id === current.id && (
                <div className="mt-3 space-y-2 border-t border-hairline pt-2 text-xs">
                  {history.rows.map((h, i) => (
                    <details key={`${h.version}:${i}`} className="rounded-md border border-hairline bg-surface-2/40 px-2.5 py-1.5">
                      <summary className="cursor-pointer select-none text-ink-3 hover:text-ink">
                        <span className="saker-nums font-mono">v{h.version}</span> · {h.operation} · {fmtTime(h.at)}
                      </summary>
                      <pre className="saker-break mt-1 whitespace-pre-wrap font-mono text-[11px] text-ink-2">{JSON.stringify(h.value, null, 2)}</pre>
                    </details>
                  ))}
                  {history.next && <Button size="xs" variant="ghost" disabled={!!busy} onClick={() => void readHistory(current, history.next)}>继续读取历史</Button>}
                </div>
              )}
            </article>
          )}
        </section>
      </div>
    </Page>
  )
}
