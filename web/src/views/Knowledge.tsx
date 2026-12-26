import { errorText } from '@/lib/error-text'
import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { TabBar } from '@/components/TabBar'
import { cn } from '@cyber/theme'
import { BookOpen, ChevronDown, Files, FilePlus2, RefreshCw, Search, Tag, Trash2, TriangleAlert, Upload } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Chip,
  EmptyState,
  Field,
  Input,
  ListRow,
  SkeletonList,
  Spinner,
  Textarea,
  useConfirm,
  ToggleGroup,
  ToggleGroupItem,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { useDebounced, useLoad } from '@/lib/hooks'
import { fmtTime } from '@/lib/format'
import type { KBCandidate, KBEntry, Playbook } from '@/lib/types'

const blank = (): KBEntry => ({id: '', title: '', description: '', detail: '', source: '', tags: [], aliases: [], source_refs: [], license: ''})
const lines = (s: string) => s.split('\n').map(v => v.trim()).filter(Boolean)
const noEntries: readonly KBEntry[] = []
const noCandidates: readonly KBCandidate[] = []
const tagPanelID = 'knowledge-tag-filters'

function sourceRefHref(ref: string): string | null {
  const value = ref.trim()
  if (!/^https?:\/\//i.test(value)) return null
  try {
    const url = new URL(value)
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null
  } catch {
    return null
  }
}

function layerBadge(entry: KBEntry): { label: string; variant: 'muted' | 'primary' | 'warning' } {
  if (entry.origin === 'builtin') return {label: '内置', variant: 'muted'}
  if (entry.covers_builtin) return {label: '实例覆盖内置', variant: 'warning'}
  return {label: '实例', variant: 'primary'}
}

export interface KBEditBaseline {
  entry: KBEntry
  reason: string
}

type KBEditing = {
  entry: KBEntry
  reason: string
  base_revision: string
  id_locked: boolean
  source?: {id: string; project: string; updated_at: string}
  id?: string
  version?: number
  baseline: KBEditBaseline
}

function kbEntryFingerprint(entry: KBEntry): string {
  const record = {
    ...entry,
    tags: (entry.tags ?? []).map(t => t.trim()).filter(Boolean),
    aliases: (entry.aliases ?? []).map(v => v.trim()).filter(Boolean),
    source_refs: (entry.source_refs ?? []).map(v => v.trim()).filter(Boolean),
  } as Record<string, unknown>
  return JSON.stringify(Object.keys(record).filter(key => record[key] !== undefined).sort().map(key => [key, record[key]]))
}

export function kbEditBaseline(entry: KBEntry, reason: string): KBEditBaseline {
  return {
    entry: {
      ...entry,
      ...(entry.tags ? { tags: [...entry.tags] } : {}),
      ...(entry.aliases ? { aliases: [...entry.aliases] } : {}),
      ...(entry.source_refs ? { source_refs: [...entry.source_refs] } : {}),
      ...(entry.commands ? { commands: [...entry.commands] } : {}),
    },
    reason,
  }
}

export function kbDraftDirty(draft: Pick<KBEditing, 'entry' | 'reason'>, baseline: KBEditBaseline): boolean {
  return draft.reason !== baseline.reason || kbEntryFingerprint(draft.entry) !== kbEntryFingerprint(baseline.entry)
}

export function Knowledge() {
  const confirm = useConfirm()
  const params = new URLSearchParams(window.location.search)
  const sourceProject = params.get('source_project') ?? ''
  const sourceID = params.get('source_playbook') ?? ''
  const source = useLoad(() => sourceProject && sourceID ? api.playbookSource(sourceProject,sourceID) : Promise.resolve<Playbook | null>(null), [sourceProject,sourceID])
  const sourceOpened = useRef(false)
  const list = useLoad(api.kb, [])
  const drafts = useLoad(api.kbCandidates, [])
  const [tab, setTab] = useState<'published' | 'candidates'>('published')
  const [layer, setLayer] = useState<'all' | 'builtin' | 'instance'>('all')
  const [q, setQ] = useState('')
  const query = useDebounced(q, 150)
  const [tag, setTag] = useState<string | null>(null)
  const [tagsOpen, setTagsOpen] = useState(false)
  const [selected, setSelected] = useState('')
  const [editing, setEditing] = useState<KBEditing | null>(null)
  const switching = useRef(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const entries = list.data?.entries ?? noEntries
  const candidates = drafts.data ?? noCandidates
  const builtinCount = entries.filter(entry => entry.origin === 'builtin').length
  const instanceCount = entries.length - builtinCount
  const rows = useMemo(() => {
    const visible = layer === 'all' ? entries : entries.filter(entry => entry.origin === layer)
    const items = tab === 'published'
      ? visible.map(entry => ({ key: entry.id, entry, candidate: undefined as KBCandidate | undefined }))
      : candidates.map(candidate => ({ key: candidate.id, entry: candidate.entry, candidate }))
    return items.map(item => ({ ...item, searchText: JSON.stringify(item.entry).toLowerCase() }))
  }, [tab, layer, entries, candidates])
  const needle = query.trim().toLowerCase()
  const filtered = useMemo(
    () => rows.filter(row => (!tag || row.entry.tags?.includes(tag)) && row.searchText.includes(needle)),
    [rows, tag, needle],
  )
  const current = filtered.find(row => row.key === selected) ?? filtered[0]
  const tags = useMemo(() => [...new Set(rows.flatMap(row => row.entry.tags ?? []))].sort(), [rows])
  useEffect(() => {
    if (tag && !tags.includes(tag)) setTag(null)
  }, [tag, tags])
  const hasFilters = Boolean(q || tag || (tab === 'published' && layer !== 'all'))
  const hasDetail = Boolean(current || editing || source.data || source.error || error || notice)
  function clearFilters() {
    setQ('')
    setTag(null)
    setLayer('all')
  }
  const refresh = () => { list.reload(); drafts.reload() }
  const pendingCandidates = candidates.filter(c => !c.published).length
  async function act(action: () => Promise<unknown>, message: string) {
    setBusy(true); setError(''); setNotice('')
    try { await action(); refresh(); setNotice(message) }
    catch (e) { setError(errorText(e)) }
    finally { setBusy(false) }
  }
  function edit(entry: KBEntry, candidate?: KBCandidate, playbook?: Playbook) {
    sourceOpened.current = true
    const reason = candidate?.reason ?? ''
    setEditing({entry: {...entry}, reason, base_revision: candidate?.base_revision ?? list.data?.revisions?.[entry.id] ?? '', id_locked:!!candidate?.id || !!entry.id, source:playbook ? {id:playbook.id,project:sourceProject,updated_at:playbook.updated_at} : undefined, id: candidate?.id, version: candidate?.version, baseline: kbEditBaseline(entry, reason)}); setError(''); setNotice('')
  }
  useEffect(() => { if (source.data && !sourceOpened.current) edit({...blank(),title:source.data.title},undefined,source.data) }, [source.data])
  async function openRow(key: string) {
    if (busy || switching.current) return
    if (editing && kbDraftDirty(editing, editing.baseline)) {
      switching.current = true
      try {
        const discard = await confirm({
          title: '放弃未保存的修改？',
          description: '当前编辑内容尚未保存，切换条目会丢失这些修改。',
          cancelLabel: '继续编辑',
          confirmLabel: '放弃修改',
          destructive: true,
        })
        if (!discard) return
      } finally {
        switching.current = false
      }
    }
    setSelected(key)
    setEditing(null)
  }
  async function save(event: FormEvent) {
    event.preventDefault()
    if (!editing) return
    const body = {id:editing.id, version:editing.version, base_revision:editing.base_revision, reason:editing.reason, entry: {...editing.entry, tags: (editing.entry.tags ?? []).map(t => t.trim()).filter(Boolean), aliases: (editing.entry.aliases ?? []).map(v => v.trim()).filter(Boolean), source_refs: lines((editing.entry.source_refs ?? []).join('\n'))}}
    await act(async () => { const row = !body.id && editing.source ? await api.nominatePlaybookKB(editing.source.project,editing.source.id,{...body,source_updated_at:editing.source.updated_at}) : await api.saveKBCandidate(body); setSelected(row.id); setTab('candidates'); setEditing(null) }, '候选已保存；由你点击发布后才会进入世界知识。')
  }
  async function remove() {
    if (!current) return
    const c = current.candidate
    const builtin = current.entry.origin === 'builtin'
    if (!await confirm({title:c ? '删除这条候选？' : '删除这条世界知识？',description:c ? '删除候选记录，已发布的世界知识保留。' : builtin ? '内置条目在本实例屏蔽，仓库资产和其他实例不受影响。' : '只从本实例移除；内置条目和仓库资产不受影响。',confirmLabel:'删除',destructive:true})) return
    await act(() => c ? api.deleteKBCandidate(c.id,c.version) : api.deleteKB(current.entry.id,list.data?.revisions?.[current.entry.id] ?? ''),c ? '候选已删除。' : builtin ? '内置条目已在当前实例屏蔽，仓库内容不变。' : '条目已从当前实例移除。')
  }

  const errorCallout = (list.error || drafts.error) && (
    <div role="alert">
      <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <span className="min-w-0 saker-break">{list.error || drafts.error}</span>
          <Button size="xs" variant="outline" disabled={busy} onClick={refresh}>重试</Button>
        </div>
      </Callout>
    </div>
  )

  return (
    <Page
      title="世界知识"
      subtitle={!list.data || !drafts.data ? '内置通用打法库 · 实例共享，模型可自行取用' : `内置通用打法库 · ${entries.length} 条已发布（内置 ${builtinCount} · 实例 ${instanceCount}） · ${pendingCandidates} 条待晋升 · 实例共享，模型可自行取用`}
      className="@container"
      actions={
        <>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => act(api.reloadKB, '已重新加载磁盘条目，查询立即使用新版本。')}>
            <RefreshCw className="h-3.5 w-3.5" />重新加载
          </Button>
          {!editing && (
            <Button size="sm" disabled={busy} onClick={() => edit(blank())}>
              <FilePlus2 className="h-3.5 w-3.5" />新建候选
            </Button>
          )}
        </>
      }
      scroll={false}
    >
      <div className="flex h-full min-h-0 flex-col">
        <div className="shrink-0 border-b border-hairline px-4 sm:px-5">
          <TabBar<typeof tab> local tab={tab} disabled={busy} ariaLabel="世界知识分栏" panelId="knowledge-panel"
            tabs={[
              { id: 'published', label: '已发布打法', icon: BookOpen, count: list.data ? entries.length : '—' },
              { id: 'candidates', label: '晋升候选', icon: Files, count: drafts.data ? candidates.length : '—' },
            ]}
            onTab={value => { setTab(value); setSelected('') }}
          />
        </div>
        <div className="max-h-[45%] shrink-0 overflow-y-auto border-b border-hairline px-4 py-2.5 sm:px-5">
          <div className="flex flex-wrap items-center gap-2">
            {tab === 'published' && (
              <ToggleGroup value={layer} ariaLabel="按来源筛选" className="w-full @lg:w-auto"
                onValueChange={value => { if (value !== layer) { setLayer(value as typeof layer); setSelected('') } }}>
                {([['all', '全部', entries.length], ['builtin', '内置', builtinCount], ['instance', '实例', instanceCount]] as const).map(([value, label, count]) => (
                  <ToggleGroupItem key={value} value={value}>
                    {label} <span className="saker-nums font-mono text-[11px] text-ink-3">{list.data ? count : '—'}</span>
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            )}
            <div className="relative min-w-[180px] flex-1">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" aria-hidden="true" />
              <Input
                aria-label="搜索打法"
                value={q}
                onChange={e => setQ(e.target.value)}
                placeholder="搜索打法、别名、触发情境、来源"
                className="h-8 pl-8 text-[12px]"
              />
            </div>
            {hasFilters && <Button size="sm" variant="ghost" onClick={clearFilters}>清空筛选</Button>}
            <span role="status" aria-live="polite" className="saker-nums shrink-0 font-mono text-xs text-ink-3">
              {(tab === 'published' ? list.data : drafts.data) ? `显示 ${filtered.length} / ${rows.length}` : '—'}
            </span>
            <Button size="sm" variant="ghost" disabled={busy} onClick={refresh}>刷新列表</Button>
          </div>
          {tags.length > 0 && (
            <>
              <Button
                type="button"
                size="sm"
                variant="outline"
                aria-expanded={tagsOpen}
                aria-controls={tagPanelID}
                onClick={() => setTagsOpen(open => !open)}
                className="mt-2 h-8 w-full justify-between gap-2 rounded-lg text-[12px] @lg:hidden"
              >
                <span className="flex min-w-0 items-center gap-1.5">
                  <Tag aria-hidden="true" className="size-3.5 shrink-0 text-ink-3" />
                  <span className="min-w-0 truncate">标签：{tag ?? '全部'}</span>
                </span>
                <ChevronDown aria-hidden="true" className={cn('size-4 shrink-0 text-ink-3 transition-transform', tagsOpen && 'rotate-180')} />
              </Button>
              <div
                id={tagPanelID}
                role="group"
                aria-label="打法标签"
                className={cn('flex-wrap gap-1.5', tagsOpen ? 'mt-2 flex' : 'hidden @lg:mt-2 @lg:flex')}
              >
                {tag && (
                  <Button size="sm" variant="ghost" onClick={() => setTag(null)}>清除标签</Button>
                )}
                {tags.map(t => (
                  <Chip key={t} active={tag === t} onClick={() => setTag(tag === t ? null : t)} className="text-xs">
                    {t}
                  </Chip>
                ))}
              </div>
            </>
          )}
        </div>

        <div role="tabpanel" id="knowledge-panel" aria-labelledby={`knowledge-panel-${tab}`}
          className="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain @3xl:flex-row @3xl:overflow-hidden">
          <aside className={hasDetail ? "flex max-h-[min(32dvh,18rem)] w-full shrink-0 flex-col border-b border-hairline @3xl:max-h-none @3xl:min-h-0 @3xl:w-[320px] @3xl:border-b-0 @3xl:border-r @5xl:w-[360px]" : "mx-auto flex w-full max-w-2xl flex-1 flex-col py-4"}>
            <div className="min-h-0 flex-auto overflow-auto overscroll-contain p-2 [scrollbar-color:var(--ink-3)_transparent] [scrollbar-width:thin]">
              {(list.loading || drafts.loading) && <SkeletonList count={5} />}
              {errorCallout}
              {filtered.map((row, index) => {
                const active = current?.key === row.key
                return (
                  <ListRow
                    key={row.key}
                    active={active}
                    disabled={busy}
                    onClick={() => { void openRow(row.key) }}
                    className={`mb-1 min-h-[56px] gap-2.5 px-2.5 py-2.5 ${index >= 8 ? '[contain-intrinsic-size:auto_4.5rem] [content-visibility:auto]' : ''}`}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      <span className="truncate text-[13px] font-medium text-ink">{row.entry.title}</span>
                      {row.candidate ? (
                        <Badge variant={row.candidate.published ? 'success' : 'warning'} size="sm" className="shrink-0">
                          {row.candidate.published ? '已发布' : '候选'}
                        </Badge>
                      ) : (
                        <Badge variant={layerBadge(row.entry).variant} size="sm" className="shrink-0">{layerBadge(row.entry).label}</Badge>
                      )}
                    </span>
                    <span className="mt-1 line-clamp-2 text-[12px] leading-5 text-ink-2">{row.entry.description}</span>
                    <span className="mt-1 block truncate font-mono text-[11px] text-ink-3">{row.entry.id}</span>
                  </ListRow>
                )
              })}
              {!list.loading && !drafts.loading && !(tab === 'published' ? list.error : drafts.error) && filtered.length === 0 && (
                <EmptyState
                  compact
                  icon={BookOpen}
                  title={rows.length === 0 ? (tab === 'published' ? (layer === 'all' ? '还没有已发布打法' : `没有${layer === 'builtin' ? '内置' : '实例'}打法`) : '还没有晋升候选') : '没有匹配的条目'}
                  description={rows.length === 0
                    ? (tab === 'published'
                      ? (layer === 'all' ? '内置通用打法随 saker 发布；实例补充在本页发布后只属于当前实例。' : '切回「全部」查看其他来源的条目。')
                      : '晋升候选由运行沉淀，也可以在右上角「新建候选」补充通用打法与来源后发布。')
                    : '换个关键词，或清掉标签筛选。'}
                />
              )}
            </div>
          </aside>

          <section hidden={!hasDetail} className="min-w-0 shrink-0 @3xl:min-h-0 @3xl:flex-1 @3xl:overflow-auto @3xl:overscroll-contain">
            <div className="mx-auto max-w-3xl space-y-4 p-4 sm:p-6">
              {error && <div role="alert"><Callout tone="destructive">{error}</Callout></div>}
              {notice && <Callout tone="success">{notice}</Callout>}
              {source.error && (
                <div role="alert">
                  <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                      <span className="min-w-0 saker-break">来源战场知识读取失败：{source.error}</span>
                      <Button size="xs" variant="outline" onClick={source.reload}>重试</Button>
                    </div>
                  </Callout>
                </div>
              )}
              {source.data && (
                <details className="rounded-lg border border-hairline bg-surface-2/40 p-3 text-[12px] leading-6">
                  <summary className="cursor-pointer font-medium text-ink">来源战场知识：{source.data.title}（仅供编辑参考）</summary>
                  <p className="mt-2 text-ink-2">{source.data.when}</p>
                  <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-words text-[12px] text-ink-2">{source.data.doc}</pre>
                  <p className="mt-2 text-ink-3">请人工提炼可复用的通用打法：保留触发情境、判断与做法、适用条件与边界，以及必要的机制知识，不要照抄固定步骤或工具教程；补齐来源。原文不会自动进入世界知识。</p>
                </details>
              )}

              {editing ? (
                <Panel title={editing.id ? '编辑晋升候选' : '提名世界知识'} extra={<Badge variant="outline">保存后仍是候选</Badge>}>
                  <form onSubmit={save}>
                    <fieldset disabled={busy} className="min-w-0 space-y-4">
                      <p className="text-[12px] leading-5 text-ink-3">
                        世界知识是给已具备能力的模型的可选参考，不是入门教程。请把可复用的打法写清：触发情境、判断与做法、适用条件与边界、必要的机制知识；不要压缩成事实清单，也不要照抄固定步骤或工具教程。项目凭据、临时环境状态和一次性操作留在原处。
                      </p>
                      {editing.entry.origin === 'builtin' && (
                        <Callout tone="info">这是内置条目：保存并发布只会生成当前实例的覆盖，内置文本与仓库资产都不变。</Callout>
                      )}
                      <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                        <Field label="稳定 ID" hint="发布后以此 ID 引用；不可与已发布条目重复。">
                          <Input
                            required
                            disabled={editing.id_locked}
                            aria-label="稳定 ID"
                            value={editing.entry.id}
                            onChange={e => setEditing({...editing, base_revision:list.data?.deleted_revisions?.[e.target.value] ?? '', entry: {...editing.entry, id:e.target.value}})}
                            placeholder="例如 protocol-example"
                            className="font-mono text-[12px]"
                          />
                        </Field>
                        <Field label="标题">
                          <Input required aria-label="标题" value={editing.entry.title} onChange={e => setEditing({...editing, entry: {...editing.entry, title:e.target.value}})} />
                        </Field>
                      </div>
                      {!editing.id_locked && editing.base_revision && (
                        <Callout tone="info">此 ID 在当前实例已删除；显式发布后将重新收录。</Callout>
                      )}
                      {([
                        ['description', '何时用 / 触发情境', 2, '在什么情境下、遇到什么信号时这条经验可能相关；是否适用由读者结合现场判断。'],
                        ['detail', '打法正文', 7, '判断思路与做法，保留必要的机制知识；不要写成事实清单，也不要照抄固定步骤或工具教程。'],
                        ['applicability', '适用条件与不适用情形', 3, '写清何时成立、何时不适用，以及容易踩的边界。'],
                        ['source', '来源说明', 2, '这条打法的出处与整理依据；具体引用填在下方。'],
                      ] as const).map(([key, label, height, hint]) => (
                        <Field key={key} label={label} hint={hint}>
                          <Textarea
                            rows={height}
                            required={key === 'description' || key === 'detail'}
                            aria-label={label}
                            value={editing.entry[key] ?? ''}
                            onChange={e => setEditing({...editing, entry:{...editing.entry, [key]:e.target.value}})}
                          />
                        </Field>
                      ))}
                      <Field label="来源引用" hint="每行一条；可写文件路径、URL 或证据 ID。">
                        <Textarea
                          rows={3}
                          aria-label="来源引用"
                          className="font-mono text-[12px]"
                          value={(editing.entry.source_refs ?? []).join('\n')}
                          onChange={e => setEditing({...editing, entry: {...editing.entry, source_refs:e.target.value.split('\n')}})}
                        />
                      </Field>
                      <Field label="许可" hint="可选；第三方打法请注明许可证（如 CC BY 4.0），便于署名与合规复用。">
                        <Input aria-label="许可" value={editing.entry.license ?? ''} onChange={e => setEditing({...editing, entry: {...editing.entry, license:e.target.value}})} />
                      </Field>
                      <Field label="别名" hint="别名、缩写、同义检索词；逗号分隔">
                        <Input aria-label="别名" value={(editing.entry.aliases ?? []).join(',')} onChange={e => setEditing({...editing, entry: {...editing.entry, aliases:e.target.value.split(',')}})} />
                      </Field>
                      <Field label="标签" hint="逗号分隔；会出现在左侧标签筛选里。">
                        <Input aria-label="标签" value={(editing.entry.tags ?? []).join(',')} onChange={e => setEditing({...editing, entry: {...editing.entry, tags:e.target.value.split(',')}})} />
                      </Field>
                      <Field label="为什么可沉淀为通用打法" hint="晋升理由随候选一起保存；写清它为何可迁移，以及适用边界。">
                        <Textarea required rows={3} aria-label="为什么可沉淀为通用打法" value={editing.reason} onChange={e => setEditing({...editing, reason:e.target.value})} />
                      </Field>
                      {editing.entry.commands?.length ? (
                        <Callout tone="info">原条目包含验证命令，保存时会一并保留。发布前请核对其适用条件。</Callout>
                      ) : null}
                      <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-4">
                        <Button disabled={busy} type="submit" size="sm" aria-busy={busy}>
                          {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
                          {busy ? '保存中…' : '保存候选'}
                        </Button>
                        <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => setEditing(null)}>取消</Button>
                      </div>
                    </fieldset>
                  </form>
                </Panel>
              ) : current ? (
                <Panel
                  title={<span className="truncate" title={current.entry.title}>{current.entry.title}</span>}
                  extra={
                    <div className="flex flex-wrap items-center justify-end gap-1.5">
                      <Badge variant="muted" className="hidden font-mono sm:inline-flex">{current.entry.id}</Badge>
                      {!current.candidate && (
                        <Badge variant={layerBadge(current.entry).variant} size="sm" className="shrink-0">{layerBadge(current.entry).label}</Badge>
                      )}
                      <Button size="xs" variant="outline" disabled={busy} onClick={() => edit(current.entry, current.candidate)}>编辑候选</Button>
                      <Button size="xs" variant="ghost" disabled={busy} className="text-ink-2 hover:text-destructive" onClick={remove}>
                        <Trash2 className="h-3.5 w-3.5" />{current.candidate ? '删除候选' : '删除条目'}
                      </Button>
                      {current.candidate && !current.candidate.published && (
                        <Button size="xs" variant="soft" disabled={busy} aria-busy={busy} onClick={() => act(() => api.publishKB(current.candidate!.id, current.candidate!.version), '已发布到本实例，所有项目的世界知识查询立即生效。')}>
                          <Upload className="h-3.5 w-3.5" />发布到本实例
                        </Button>
                      )}
                    </div>
                  }
                  bodyClassName="space-y-4"
                >
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <Badge variant="muted" className="font-mono sm:hidden">{current.entry.id}</Badge>
                    {current.entry.tags?.map(t => (
                      <Chip key={t} active={tag === t} onClick={() => setTag(tag === t ? null : t)} className="px-2 text-xs">{t}</Chip>
                    ))}
                  </div>
                  {current.entry.aliases?.length ? (
                    <p className="flex flex-wrap items-center gap-1.5 text-[11px] leading-5 text-ink-3">
                      <span className="shrink-0">别名</span>
                      {current.entry.aliases.map((alias, i) => (
                        <span key={`${alias}:${i}`} className="rounded bg-surface-2 px-1.5 font-mono text-[11px] text-ink-2">{alias}</span>
                      ))}
                    </p>
                  ) : null}
                  {!current.candidate && (
                    <p className="flex flex-wrap items-center gap-2 text-[12px] leading-6 text-ink-3">
                      <Badge variant={layerBadge(current.entry).variant} size="sm">{layerBadge(current.entry).label}</Badge>
                      {current.entry.origin === 'builtin'
                        ? '随 saker 二进制发布，由仓库作者维护；本页的编辑与删除只作用于当前实例。'
                        : current.entry.covers_builtin
                          ? '当前实例对内置条目的覆盖，只在本实例生效；内置文本与仓库资产不变。'
                          : '只属于当前实例，不会进入仓库内置打法。'}
                    </p>
                  )}
                  <div>
                    <h3 className="saker-eyebrow mb-1 normal-case tracking-normal">何时用 / 触发情境</h3>
                    <p className="text-[13px] leading-6 text-ink-2">{current.entry.description}</p>
                  </div>
                  {current.entry.applicability && (
                    <div className="rounded-lg border border-primary/20 bg-primary/[0.05] p-4">
                      <h3 className="saker-eyebrow mb-2 normal-case tracking-normal">适用条件与不适用情形</h3>
                      <p className="whitespace-pre-wrap break-words text-[13px] leading-6 text-ink-2">{current.entry.applicability}</p>
                    </div>
                  )}
                  <div>
                    <h3 className="saker-eyebrow mb-1 normal-case tracking-normal">打法正文</h3>
                    <p className="whitespace-pre-wrap break-words text-[13px] leading-7 text-ink-2">{current.entry.detail}</p>
                  </div>
                  {current.entry.commands?.map((cmd, i) => (
                    <pre key={i} className="saker-break overflow-auto rounded-lg border border-hairline bg-surface-2/50 p-3 font-mono text-[12px] text-ink-2">{cmd}</pre>
                  ))}
                  {current.candidate && (
                    <div className="rounded-lg border border-hairline bg-surface-2/40 p-4 text-[12px] leading-6">
                      <p className="font-medium text-ink">为什么可沉淀为通用打法</p>
                      <p className="mt-1 whitespace-pre-wrap break-words text-ink-2">{current.candidate.reason}</p>
                      <p className="mt-2 break-all font-mono text-[11px] text-ink-3">
                        {current.candidate.origin} · 候选 v{current.candidate.version}
                      </p>
                    </div>
                  )}
                  <footer className="space-y-2 border-t border-hairline pt-4 text-[12px] leading-6 text-ink-3">
                    {current.entry.source && (
                      <div>
                        <h3 className="saker-eyebrow mb-1 normal-case tracking-normal">来源说明</h3>
                        <p className="whitespace-pre-wrap break-words">{current.entry.source}</p>
                      </div>
                    )}
                    {current.entry.source_refs?.length ? (
                      <div>
                        <h3 className="saker-eyebrow mb-1 normal-case tracking-normal">来源引用</h3>
                        {current.entry.source_refs.map((ref, i) => {
                          const href = sourceRefHref(ref)
                          return (
                            <p key={i} className="break-all font-mono">
                              {href ? (
                                <a
                                  href={href}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  className="text-info underline-offset-2 hover:underline"
                                >
                                  {ref}
                                </a>
                              ) : ref}
                            </p>
                          )
                        })}
                      </div>
                    ) : null}
                    {!current.entry.source && !current.entry.source_refs?.length && <p>来源说明未填写。</p>}
                    {(current.entry.license || current.entry.updated_at) && (
                      <p className="flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-ink-3">
                        {current.entry.license && <span>许可：{current.entry.license}</span>}
                        {current.entry.updated_at && <span>更新：{fmtTime(current.entry.updated_at)}</span>}
                      </p>
                    )}
                  </footer>
                </Panel>
              ) : null}

              <p className="rounded-lg border border-hairline bg-surface-2/40 p-3 text-[12px] leading-6 text-ink-3">
                内置通用打法随 Saker 发布。在这里发布或删除条目只影响当前实例。
              </p>
            </div>
          </section>
        </div>
      </div>
    </Page>
  )
}
