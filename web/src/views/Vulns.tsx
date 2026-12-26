import { Pagination } from '@/components/Pagination'
import { errorText } from '@/lib/error-text'
import { useEffect, useId, useState, type ReactNode } from 'react'
import { Bug, ChevronDown, Download, ExternalLink, Eye, Search, ShieldCheck, Waypoints } from 'lucide-react'
import {
  Badge,
  badgeVariants,
  Button,
  Callout,
  Checkbox,
  Chip,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  EmptyState,
  Input,
  ScrollArea,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SkeletonList,
  StatusIndicator,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { EvidencePreview } from '@/components/EvidencePreview'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { vulnEvidencePreviewFile, type PreviewFile } from '@/lib/evidence-preview'
import {
  fmtTime,
  oneLine,
  severityDot,
  severityLabel,
  severityVariant,
  SEVERITY_TIERS,
  statusKind,
  statusLabel,
  VULN_LABELS,
  vulnLabelHints,
  vulnLabelText,
  vulnLabelVariant,
} from '@/lib/format'
import { useConsoleLocation, useDebounced, useLoad } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import type { ProjectInfo, VulnEntry, VulnExportFormat, VulnLabel, VulnReview } from '@/lib/types'
import { vulnReviewBinding, vulnReviewBindingBadge, vulnReviewBindingNote } from '@/lib/vuln-review'

const ALL_PROJECTS = '__all'
const PAGE_SIZE_OPTIONS = [50, 100, 200, 500] as const
const DEFAULT_PAGE_SIZE = 200

const BATCH_POLL_MS = 20_000
const BATCH_POLL_LIMIT = 30

export function LabelMenu({
  value,
  onPick,
  children,
  disabled,
}: {
  value: string
  onPick: (label: VulnLabel) => void
  children: ReactNode
  disabled?: boolean
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild disabled={disabled}>
        {children}
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="start"
        className="z-[60]"
        onClick={(e) => e.stopPropagation()}
      >
        <DropdownMenuRadioGroup
          aria-label="标签"
          value={value}
          onValueChange={(next) => onPick(next as VulnLabel)}
        >
          {VULN_LABELS.map((lbl) => (
            <DropdownMenuRadioItem key={lbl} value={lbl} title={vulnLabelHints[lbl]}>
              {vulnLabelText(lbl)}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export function Vulns({
  projects = [],
  lockedProject = '',
}: {
  projects?: ProjectInfo[]
  lockedProject?: string
}) {
  const locked = lockedProject !== ''
  const [q, setQ] = useState('')
  const query = useDebounced(q, 250)
  const [pageSize, setPageSize] = useState<number>(DEFAULT_PAGE_SIZE)
  const [moreOpen, setMoreOpen] = useState(false)
  const moreFiltersID = useId()

  const location = useConsoleLocation()
  const params = new URLSearchParams(location.search)
  const project = params.get('project') ?? ''
  const scope = locked ? lockedProject : project
  const label = params.get('label') ?? ''
  const severity = params.get('severity') ?? ''
  const sort = params.get('sort') ?? ''
  const rawPage = Number(params.get('page'))
  const page = Number.isInteger(rawPage) && rawPage >= 1 ? rawPage : 1

  const list = useLoad(
    () =>
      api.vulns({
        q: query || undefined,
        project: scope || undefined,
        label: label || undefined,
        severity: severity || undefined,
        sort: sort || undefined,
        page,
        pageSize,
      }),
    [query, scope, label, severity, sort, page, pageSize],
  )
  const rows = list.data?.vulns ?? []
  const total = list.data?.total ?? 0
  const matched = list.data?.matched ?? rows.length
  const byLabel = list.data?.by_label ?? {}
  const bySeverity = list.data?.by_severity ?? {}
  const pages = Math.max(1, Math.ceil(matched / pageSize))

  const severityScopeTotal = Object.values(bySeverity).reduce((sum, n) => sum + n, 0)
  const hasSeverity = severityScopeTotal > (bySeverity.none ?? 0)
  const labelScopeTotal = Object.values(byLabel).reduce((sum, n) => sum + n, 0)
  const hasActiveFilters = Boolean(q || query || label || severity || sort)
  const searchText = q.trim()
  const severityText = severity === 'none' ? '未标注' : severity ? severityLabel(severity) : ''
  const labelText = label ? vulnLabelText(label) : ''
  const sortText = sort === 'severity' ? '按等级' : sort === 'time' ? '按时间' : sort

  const selectedId = params.get('vuln') ?? ''
  const selected = selectedId ? (rows.find((v) => v.id === selectedId) ?? null) : null

  const [evidencePreview, setEvidencePreview] = useState<PreviewFile | null>(null)

  const [checkedIds, setCheckedIds] = useState<Set<string>>(() => new Set())
  const [labelBusy, setLabelBusy] = useState(false)
  const [labelNote, setLabelNote] = useState('')
  const [labelError, setLabelError] = useState('')

  const [verifyRows, setVerifyRows] = useState<Record<string, 'busy' | 'queued'>>({})
  const [verifyError, setVerifyError] = useState('')
  const [batchNote, setBatchNote] = useState('')
  const [batchBusy, setBatchBusy] = useState(false)
  const [batchActive, setBatchActive] = useState(false)

  function writeParams(patch: Record<string, string>) {
    const next = new URLSearchParams(window.location.search)
    next.set('view', 'vulns')
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v)
      else next.delete(k)
    }
    navigate(`${window.location.pathname}?${next.toString()}`, true)
  }

  useEffect(() => {
    setBatchNote('')
    setBatchActive(false)
    setVerifyRows({})
    setVerifyError('')
    setLabelNote('')
    setLabelError('')
  }, [scope])

  useEffect(() => {
    setCheckedIds(new Set())
  }, [query, scope, label, severity, sort, page, pageSize])

  useEffect(() => {
    if (!list.data || list.data.page !== page || rows.length > 0 || page <= pages) return
    writeParams({ page: '', vuln: '' })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list.data, page, rows.length, pages])

  useEffect(() => {
    if (!batchActive) return
    let polls = 0
    const timer = window.setInterval(() => {
      polls += 1
      if (polls > BATCH_POLL_LIMIT) {
        window.clearInterval(timer)
        setBatchActive(false)
        setBatchNote('已停止自动刷新：复核仍在后台跑，点「刷新」看最新状态')
        return
      }
      list.reload()
    }, BATCH_POLL_MS)
    return () => window.clearInterval(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [batchActive, scope])

  useEffect(() => {
    if (!selectedId || selected || !list.data) return
    writeParams({ vuln: '' })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, selected, list.data])

  async function relabel(ids: string[], nextLabel: VulnLabel) {
    if (labelBusy || ids.length === 0) return
    setLabelBusy(true)
    setLabelError('')
    setLabelNote('')
    try {
      const res = await api.labelVulns(ids, nextLabel)
      setCheckedIds(new Set())
      list.reload()
      const text = vulnLabelText(nextLabel)
      setLabelNote(
        res.changed === 0
          ? `这 ${ids.length} 条本来就是「${text}」`
          : `已将 ${res.changed} 条改为「${text}」`,
      )
    } catch (e) {
      setLabelError(`改标签失败：${errorText(e)}`)
    } finally {
      setLabelBusy(false)
    }
  }

  function toggleChecked(id: string, checked: boolean) {
    setCheckedIds((cur) => {
      const next = new Set(cur)
      if (checked) next.add(id)
      else next.delete(id)
      return next
    })
  }

  async function verifyRow(v: VulnEntry) {
    const id = v.id
    if (verifyRows[id] || !v.project_id) return
    setVerifyError('')
    setVerifyRows((cur) => ({ ...cur, [id]: 'busy' }))
    try {
      await api.verifyFactInProject(v.project_id, v.source_id)
      setVerifyRows((cur) => ({ ...cur, [id]: 'queued' }))
      setBatchActive(true)
      list.reload()
    } catch (e) {
      setVerifyRows((cur) => {
        const next = { ...cur }
        delete next[id]
        return next
      })
      setVerifyError(`复核「${v.title}」失败：${errorText(e)}`)
    }
  }

  async function verifyAll() {
    if (!scope || batchBusy) return
    setBatchBusy(true)
    setVerifyError('')
    setBatchNote('')
    try {
      const r = await api.verifyPendingFacts(scope)
      setBatchNote(
        r.queued > 0
          ? `已排入 ${r.queued} 条复核（${r.skipped} 条已在复核中）：按项目整体排入，不受当前搜索与分页限制`
          : `没有排入新的复核（${r.skipped} 条已在复核中）`,
      )
      setBatchActive(r.queued > 0 || r.skipped > 0)
      list.reload()
    } catch (e) {
      setVerifyError(errorText(e))
    } finally {
      setBatchBusy(false)
    }
  }

  function openVuln(v: VulnEntry) {
    writeParams({ vuln: v.id })
  }

  function closeVuln() {
    writeParams({ vuln: '' })
  }

  function pickProject(next: string) {
    if (locked) return
    writeParams({ project: next, page: '', vuln: '' })
  }

  function pickLabel(next: string) {
    writeParams({ label: next, page: '', vuln: '' })
  }

  function pickSeverity(next: string) {
    writeParams({ severity: next, page: '', vuln: '' })
  }

  function pickSort(next: string) {
    writeParams({ sort: next === 'time' ? '' : next, page: '', vuln: '' })
  }

  function pickPageSize(next: number) {
    setPageSize(next)
    writeParams({ page: '', vuln: '' })
  }

  function goPage(next: number) {
    const clamped = Math.max(1, Math.min(pages, next))
    writeParams({ page: clamped <= 1 ? '' : String(clamped), vuln: '' })
  }

  function clearFilters() {
    setQ('')
    writeParams({ label: '', severity: '', sort: '', page: '', vuln: '' })
  }

  const exportParams = {
    project: scope || undefined,
    q: query || undefined,
    label: label || undefined,
    severity: severity || undefined,
    sort: sort || undefined,
  }

  const subtitle = locked
    ? `本项目已入库 ${matched} 条 · 与全局漏洞库同一份数据，复核只追加记录`
    : matched === total
      ? `实例级：声明即入库，删项目保留条目与证据副本（共 ${total} 条）`
      : `实例级：声明即入库，删项目保留条目与证据副本（全库 ${total} 条，当前筛选 ${matched} 条）`

  const canBatch = scope !== ''
  const hasHeaderActions = locked || canBatch

  return (
    <Page
      title={locked ? '漏洞' : '漏洞库'}
      subtitle={subtitle}
      actions={
        hasHeaderActions ? (
          <div className="flex flex-wrap items-center gap-2">
            {canBatch && (
              <Button
                size="sm"
                variant="default"
                onClick={() => void verifyAll()}
                disabled={batchBusy}
                title="把本项目所有未撤回结论排入核验——按项目整体，不受当前搜索与分页限制；每条是一次真实的复核 run（消耗 token）"
              >
                <ShieldCheck className="h-3.5 w-3.5" />
                {batchBusy ? '排队中…' : '一键核验'}
              </Button>
            )}
            {locked && (
              <Button asChild size="sm" variant="outline">
                <a href={`/g/?view=vulns&project=${encodeURIComponent(lockedProject)}`}>
                  <ExternalLink className="h-3.5 w-3.5" /> 全局漏洞库
                </a>
              </Button>
            )}
          </div>
        ) : undefined
      }
    >
      {list.error && (
        <Callout tone="destructive" className="mb-3">
          {list.error}
          <Button size="xs" variant="outline" className="ml-2" onClick={list.reload}>
            重试
          </Button>
          {hasActiveFilters && (
            <Button size="xs" variant="outline" className="ml-2" onClick={clearFilters}>
              清除筛选
            </Button>
          )}
        </Callout>
      )}
      {batchNote && <Callout tone="info" className="mb-3">{batchNote}</Callout>}
      {verifyError && <Callout tone="destructive" className="mb-3">{verifyError}</Callout>}
      {labelNote && <Callout tone="info" className="mb-3">{labelNote}</Callout>}
      {labelError && <Callout tone="destructive" className="mb-3">{labelError}</Callout>}

      <div className="mb-3 flex flex-wrap items-center gap-2" data-testid="vuln-filters">
        <div className="relative order-1 w-full min-w-[180px] sm:order-none sm:w-[240px]">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="搜索标题 / 摘要"
            aria-label="搜索漏洞"
            className="h-8 w-full pl-7 text-[12px]"
            type="search"
            inputMode="search"
            enterKeyHint="search"
            autoComplete="off"
            spellCheck={false}
          />
        </div>
        {!locked && (
          <Select
            value={project || ALL_PROJECTS}
            onValueChange={(v) => pickProject(v === ALL_PROJECTS ? '' : v)}
          >
            <SelectTrigger
              className="order-2 h-8 w-full text-[12px] sm:order-none sm:w-[170px]"
              aria-label="按项目过滤"
            >
              <SelectValue placeholder="全部项目" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ALL_PROJECTS}>全部项目</SelectItem>
              {projects.map((p) => (
                <SelectItem key={p.id} value={p.id}>
                  {p.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        <div
          id={moreFiltersID}
          data-testid="vuln-more-filters-panel"
          role="group"
          aria-label="标签、排序、每页条数与导出"
          className={cn(
            'order-7 w-full flex-wrap items-center gap-2 sm:contents',
            moreOpen ? 'flex' : 'hidden',
          )}
        >
          <Select value={sort || 'time'} onValueChange={pickSort}>
            <SelectTrigger className="h-8 w-[110px] text-[12px]" aria-label="排序方式">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="time">按时间</SelectItem>
              <SelectItem value="severity">按等级</SelectItem>
            </SelectContent>
          </Select>
          <Select value={String(pageSize)} onValueChange={(v) => pickPageSize(Number(v))}>
            <SelectTrigger className="h-8 w-[108px] text-[12px]" aria-label="每页条数">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {PAGE_SIZE_OPTIONS.map((n) => (
                <SelectItem key={n} value={String(n)}>
                  {n} / 页
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button size="sm" variant="outline" className="h-8 text-[12px]">
                <Download className="h-3.5 w-3.5" />
                导出
                <ChevronDown className="h-3.5 w-3.5 opacity-70" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="z-[60]">
              {(
                [
                  ['md', 'Markdown (.md)'],
                  ['csv', 'CSV (.csv)'],
                  ['json', 'JSON (.json)'],
                ] as [VulnExportFormat, string][]
              ).map(([fmt, text]) => (
                <DropdownMenuItem key={fmt} asChild>
                  <a href={api.vulnExportURL(exportParams, fmt)}>{text}</a>
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
          <div
            className="flex w-full flex-wrap items-center gap-1.5 sm:order-2"
            role="group"
            aria-label="按标签过滤"
            data-testid="vuln-label-filters"
            title="计数为当前项目与搜索范围内的条数，不受标签或等级筛选影响"
          >
            <span className="text-xs text-ink-3">标签</span>
            <Chip active={label === ''} onClick={() => pickLabel('')}>
              全部
              <span className="saker-nums font-mono text-[11px] opacity-70">{labelScopeTotal}</span>
            </Chip>
            {VULN_LABELS.map((lbl) => (
              <Chip
                key={lbl}
                active={label === lbl}
                onClick={() => pickLabel(label === lbl ? '' : lbl)}
                title={`${vulnLabelHints[lbl]}（计数为当前项目与搜索范围内）`}
              >
                {vulnLabelText(lbl)}
                <span className="saker-nums font-mono text-[11px] opacity-70">{byLabel[lbl] ?? 0}</span>
              </Chip>
            ))}
          </div>
        </div>
        <span
          role="status"
          aria-live="polite"
          className="saker-nums order-3 ml-auto font-mono text-[11px] text-ink-3 sm:order-none"
        >
          第 {page} / {pages} 页 · 本页 {rows.length} 条 · 共 {matched} 条
        </span>
        {hasSeverity && (
          <div
            className="order-4 flex w-full flex-wrap items-center gap-1.5 sm:order-1"
            role="group"
            aria-label="按等级过滤"
            title="计数为当前项目与搜索范围内的条数，不受标签或等级筛选影响"
          >
            <span className="text-xs text-ink-3">等级</span>
            <Chip active={severity === ''} onClick={() => pickSeverity('')}>
              全部
              <span className="saker-nums font-mono text-[11px] opacity-70">{severityScopeTotal}</span>
            </Chip>
            {SEVERITY_TIERS.map((tier) => (
              <Chip
                key={tier}
                active={severity === tier}
                onClick={() => pickSeverity(severity === tier ? '' : tier)}
                title="计数为当前项目与搜索范围内的条数"
                className="gap-1.5"
              >
                <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${severityDot(tier)}`} />
                {severityLabel(tier)}
                <span className="saker-nums font-mono text-[11px] opacity-70">{bySeverity[tier] ?? 0}</span>
              </Chip>
            ))}
            <Chip
              active={severity === 'none'}
              onClick={() => pickSeverity(severity === 'none' ? '' : 'none')}
              title="还没有等级的事实：不是低危，只是没被判定过（计数为当前项目与搜索范围内）"
            >
              未标注
              <span className="saker-nums font-mono text-[11px] opacity-70">{bySeverity.none ?? 0}</span>
            </Chip>
          </div>
        )}
        {hasActiveFilters && (
          <div
            data-testid="vulns-filter-summary"
            className="order-5 flex w-full flex-wrap items-center gap-x-2 gap-y-1 text-[11px] leading-4 text-ink-3 sm:order-3"
          >
            <span>当前筛选</span>
            {searchText && <span className="saker-break">搜索「{searchText}」</span>}
            {severityText && <span>等级 {severityText}</span>}
            {labelText && <span>标签 {labelText}</span>}
            {sortText && <span>排序 {sortText}</span>}
            <Button type="button" size="xs" variant="outline" className="ml-auto shrink-0" onClick={clearFilters}>
              清除筛选
            </Button>
          </div>
        )}
        <Button
          type="button"
          size="sm"
          variant="outline"
          data-testid="vulns-more-filters"
          aria-expanded={moreOpen}
          aria-controls={moreFiltersID}
          title="标签、排序、每页条数与导出"
          onClick={() => setMoreOpen((open) => !open)}
          className="order-6 h-9 w-full justify-between gap-2 rounded-lg bg-card text-left sm:hidden"
        >
          <span>{moreOpen ? '收起筛选' : '更多筛选'}</span>
          <ChevronDown
            aria-hidden="true"
            className={cn('size-4 shrink-0 text-ink-3 transition-transform', moreOpen && 'rotate-180')}
          />
        </Button>
      </div>

      {checkedIds.size > 0 && (
        <div
          role="region"
          aria-label="批量操作"
          className="mb-3 flex flex-wrap items-center gap-2 rounded-lg border border-hairline bg-surface-2/60 px-3 py-2 text-[12px]"
        >
          <span className="saker-nums font-medium text-ink">已选 {checkedIds.size} 条</span>
          <LabelMenu
            value=""
            disabled={labelBusy}
            onPick={(next) => void relabel(Array.from(checkedIds), next)}
          >
            <Button size="sm" variant="outline" disabled={labelBusy} className="h-7 text-[12px]">
              改标签
              <ChevronDown className="h-3.5 w-3.5 opacity-70" />
            </Button>
          </LabelMenu>
          <Chip
            active={rows.length > 0 && rows.every((r) => checkedIds.has(r.id))}
            onClick={() => setCheckedIds(new Set(rows.map((r) => r.id)))}
          >
            全选本页
          </Chip>
          <Chip onClick={() => setCheckedIds(new Set())}>清除选择</Chip>
        </div>
      )}

      <Panel
        title="漏洞条目"
        extra={
          <span className="saker-nums font-mono text-[11px] text-ink-3">
            共 {total} 条{matched !== total ? ` · 当前筛选 ${matched}` : ''}
          </span>
        }
        bodyClassName="p-0"
      >
        {list.loading && (
          <div className="p-4">
            <SkeletonList count={6} />
          </div>
        )}

        {!list.loading && rows.length === 0 && !hasActiveFilters && (
          <EmptyState
            icon={Bug}
            title={
              locked ? '本项目还没有入库漏洞' : project ? '这个项目没有入库漏洞' : '库里没有条目'
            }
            description={
              locked
                ? '执行者声明的 vuln 事实会在声明时镜像进全局漏洞库；这里的列表只是它的本项目切片，核验只追加记录。'
                : project
                  ? '换一个项目或清空筛选；删项目的条目仍在库里，只是标成 orphaned。'
                  : '执行者声明的 vuln 事实会镜像到这里；删项目不清空，只标 orphaned。'
            }
          />
        )}

        {!list.loading && rows.length === 0 && hasActiveFilters && (
          <EmptyState
            compact
            icon={Bug}
            title="没有符合筛选的条目"
            description="换一个标签或等级，或清除筛选看全部条目。"
            action={
              <Button size="sm" variant="outline" onClick={clearFilters}>
                清除筛选
              </Button>
            }
          />
        )}

        {rows.length > 0 && (
          <ul role="list" className="divide-y divide-hairline" aria-label="漏洞条目">
            {rows.map((v, index) => {
              const active = v.id === selectedId
              const reviewBinding = vulnReviewBinding(v)
              return (
                <li
                  key={v.id}
                  onClick={() => openVuln(v)}
                  title="点击查看完整详情（摘要、复现、证据、核验记录）"
                  className={cn(
                    'group flex cursor-pointer items-start gap-3 px-2.5 py-2.5 transition-colors',
                    index >= 8 && '[contain-intrinsic-size:auto_5.5rem] [content-visibility:auto]',
                    active
                      ? 'bg-primary/[0.09] shadow-[inset_2px_0_0_var(--primary)]'
                      : 'hover:bg-surface-2',
                  )}
                >
                  <Checkbox
                    checked={checkedIds.has(v.id)}
                    onCheckedChange={(checked) => toggleChecked(v.id, checked)}
                    aria-label={`选择 ${v.title}`}
                    className="mt-0.5"
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <button
                        type="button"
                        aria-expanded={active}
                        onClick={(e) => {
                          e.stopPropagation()
                          openVuln(v)
                        }}
                        className="saker-break max-w-full rounded text-left text-[13px] font-medium leading-5 text-ink hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                      >
                        {v.title}
                      </button>
                      {v.withdrawn && (
                        <Badge size="sm" variant="warning" title="来源事实已被作者或操作员撤回：保留记录与证据，不作为结论">
                          已撤回
                        </Badge>
                      )}
                      {v.severity && (
                        <Badge size="sm" variant={severityVariant(v.severity)}>
                          {severityLabel(v.severity)}
                        </Badge>
                      )}
                      <LabelMenu
                        value={v.label}
                        disabled={labelBusy}
                        onPick={(next) => void relabel([v.id], next)}
                      >
                        <button
                          type="button"
                          title="更改标签"
                          onClick={(e) => e.stopPropagation()}
                          aria-label={`${vulnLabelText(v.label)}，更改标签`}
                          className={cn(
                            badgeVariants({ variant: vulnLabelVariant(v.label), size: 'sm' }),
                            'cursor-pointer gap-0.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
                          )}
                        >
                          {vulnLabelText(v.label)}
                          <ChevronDown className="h-3 w-3 opacity-70" />
                        </button>
                      </LabelMenu>
                      {reviewBinding === 'bound' && v.review?.verdict === 'needs_evidence' && (
                        <ReviewChip review={v.review} />
                      )}
                      {(reviewBinding === 'stale' || reviewBinding === 'unknown') && (
                        <Badge size="sm" variant="warning" title={vulnReviewBindingNote(v)}>
                          {vulnReviewBindingBadge(v)}
                        </Badge>
                      )}
                      {v.orphaned && (
                        <Badge size="sm" variant="warning">
                          orphaned
                        </Badge>
                      )}
                      {!locked && v.project && (
                        <Badge size="sm" variant="muted">
                          {v.project}
                        </Badge>
                      )}
                    </div>

                    {v.summary && (
                      <div className="mt-1 line-clamp-2 break-words text-[12px] leading-relaxed text-ink-2">
                        {v.summary}
                      </div>
                    )}
                    {reviewBinding === 'bound' && v.review && v.review.verdict !== 'pass' && (
                      <div className="saker-break mt-1 text-[12px] leading-relaxed text-warning">
                        复核未通过：{oneLine(v.review.notes, 80) || '记录没有写理由'}
                      </div>
                    )}
                    {(v.evidence ?? []).length > 0 && (
                      <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1">
                        {v.evidence!.slice(0, 3).map((p) => (
                          <button
                            key={p}
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation()
                              setEvidencePreview(vulnEvidencePreviewFile(p))
                            }}
                            title="预览证据（不离开漏洞页，不下载）"
                            className="flex min-w-0 items-center gap-1 rounded font-mono text-[11px] text-info hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          >
                            <Eye className="h-3 w-3 shrink-0" />
                            <span className="truncate">{p.split('/').pop()}</span>
                          </button>
                        ))}
                        {v.evidence!.length > 3 && (
                          <span className="saker-nums text-xs text-ink-3">
                            还有 {v.evidence!.length - 3} 个（详情里看全部）
                          </span>
                        )}
                      </div>
                    )}
                    {(v.evidence_dropped ?? []).length > 0 && (
                      <div className="saker-nums mt-1 text-xs text-warning">
                        缺失证据 {v.evidence_dropped!.length} 个（项目删除时已不存在）
                      </div>
                    )}
                  </div>

                  <div className="flex shrink-0 flex-col items-end gap-1.5">
                    <span className="saker-nums whitespace-nowrap font-mono text-[11px] leading-4 text-ink-3">
                      {fmtTime(v.created_at)}
                    </span>
                    {!v.orphaned && !v.withdrawn && (
                      <Button
                        size="xs"
                        variant="outline"
                        disabled={verifyRows[v.id] !== undefined}
                        onClick={(e) => {
                          e.stopPropagation()
                          void verifyRow(v)
                        }}
                        title="排一次核验 run：真实模型运行，结论作为一条核验记录追加，不改事实"
                      >
                        <ShieldCheck className="h-3 w-3" />
                        {verifyRows[v.id] === 'queued'
                          ? '已排队'
                          : verifyRows[v.id] === 'busy'
                            ? '排队中…'
                            : '核验'}
                      </Button>
                    )}
                  </div>
                </li>
              )
            })}
          </ul>
        )}
      </Panel>

      {matched > 0 && (
        <Pagination
          label="漏洞分页"
          previous={page <= 1 ? undefined : () => goPage(page - 1)}
          next={page >= pages ? undefined : () => goPage(page + 1)}
        >
          第 {page} / {pages} 页
        </Pagination>
      )}

      <VulnSheet
        vuln={selected}
        verifyState={selected ? verifyRows[selected.id] : undefined}
        verifyError={verifyError}
        labelBusy={labelBusy}
        onOpenChange={(open) => {
          if (!open) closeVuln()
        }}
        onVerify={() => {
          if (selected) void verifyRow(selected)
        }}
        onRelabel={(next) => {
          if (selected) void relabel([selected.id], next)
        }}
        onPreviewEvidence={(path) => setEvidencePreview(vulnEvidencePreviewFile(path))}
      />
      <EvidencePreview
        file={evidencePreview}
        onOpenChange={(open) => {
          if (!open) setEvidencePreview(null)
        }}
      />
    </Page>
  )
}

function sourceProvenanceNote(state?: string): string {
  if (state === 'legacy_unrecorded') return '（历史兼容，未确认显式声明）'
  if (!state) return '（来源未记录）'
  return ''
}

function ReviewChip({ review }: { review: VulnReview }) {
  return (
    <Badge
      size="sm"
      variant="warning"
      title={oneLine(review.notes, 160) || statusLabel(review.verdict)}
    >
      复核未通过
    </Badge>
  )
}

function VulnSheet({
  vuln,
  verifyState,
  verifyError,
  labelBusy,
  onOpenChange,
  onVerify,
  onRelabel,
  onPreviewEvidence,
}: {
  vuln: VulnEntry | null
  verifyState?: 'busy' | 'queued'
  verifyError: string
  labelBusy: boolean
  onOpenChange: (open: boolean) => void
  onVerify: () => void
  onRelabel: (label: VulnLabel) => void
  onPreviewEvidence: (path: string) => void
  }) {
  const review = vuln?.review
  const reviewBinding = vuln ? vulnReviewBinding(vuln) : 'none'
  const evidence = vuln?.evidence ?? []
  const dropped = vuln?.evidence_dropped ?? []
  const graphHref =
    vuln && vuln.project_id && !vuln.orphaned
      ? `/p/${encodeURIComponent(vuln.project_id)}/?view=graph#${encodeURIComponent(
          `f:${vuln.source_id}`,
        )}`
      : ''
  const verifyEligible =
    !!vuln && vuln.project_id !== '' && !vuln.orphaned && !vuln.withdrawn
  const showActions = verifyEligible || graphHref !== '' || verifyError !== ''

  return (
    <Sheet open={!!vuln} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 sm:max-w-3xl">
        {vuln && (
          <>
            <SheetHeader className="shrink-0 space-y-2 border-b border-hairline px-5 py-4 pr-12 text-left">
              <div className="saker-eyebrow">漏洞详情</div>
              <SheetTitle className="saker-break text-[17px] leading-6 text-ink">{vuln.title}</SheetTitle>
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                {vuln.withdrawn && (
                  <Badge size="sm" variant="warning" title="来源事实已被作者或操作员撤回：保留记录与证据，不作为结论">
                    已撤回
                  </Badge>
                )}
                {vuln.severity && (
                  <Badge size="sm" variant={severityVariant(vuln.severity)}>
                    {severityLabel(vuln.severity)}
                  </Badge>
                )}
                {vuln.review?.verdict === 'needs_evidence' && <ReviewChip review={vuln.review} />}
                {vuln.orphaned && (
                  <Badge size="sm" variant="warning">
                    orphaned
                  </Badge>
                )}
                {vuln.project && (
                  <Badge size="sm" variant="muted">
                    {vuln.project}
                  </Badge>
                )}
              </div>
              <div className="saker-break flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] leading-4 text-ink-3">
                <span>id {vuln.id}</span>
                <span className="saker-nums">入库 {fmtTime(vuln.created_at)}</span>
                <span className="saker-nums">更新 {fmtTime(vuln.updated_at)}</span>
              </div>
            </SheetHeader>

            <ScrollArea className="min-h-0 flex-1 [&_[data-radix-scroll-area-viewport]>div]:!block">
              <div className="min-w-0 space-y-4 px-5 py-4">
                <section className="space-y-2">
                  <h3 className="saker-section-title">元信息</h3>
                  <dl className="grid grid-cols-1 gap-x-4 gap-y-2.5 rounded-lg border border-hairline bg-surface-2/40 p-3 sm:grid-cols-2">
                    <MetaItem label="来源事实 id" mono>
                      {vuln.source_id || '—'}
                    </MetaItem>
                    <MetaItem label="意图" mono={!vuln.intent} title={vuln.intent_id}>
                      {vuln.intent || vuln.intent_id || '—'}
                    </MetaItem>
                    <MetaItem
                      label="置信度"
                      title="来源事实写入的基础值；标「历史兼容」表示旧规则缺省写入，不能确认作者显式声明。"
                    >
                      {vuln.declared_confidence
                        ? `${vuln.declared_confidence}${sourceProvenanceNote(vuln.confidence_state)}`
                        : '未声明'}
                    </MetaItem>
                    <MetaItem
                      label="等级"
                      title="事实上的展示标签（严重/高/中/低），与模板等级是两套；空表示还没判定过，不是低危。"
                    >
                      {vuln.severity ? severityLabel(vuln.severity) : '未标注'}
                    </MetaItem>
                    {vuln.severity_basis && (
                      <MetaItem
                        label="等级依据"
                        title="来源事实记录的评级依据：说明为何这样定级，或为何暂未定级；空表示未记录。"
                      >
                        <span className="whitespace-pre-wrap break-words">{vuln.severity_basis}</span>
                      </MetaItem>
                    )}
                    <MetaItem
                      label="标签"
                      title="操作员给漏洞库条目的分类，不是事实状态，项目内的 agent 读不到。"
                    >
                      <div className="flex flex-wrap items-center gap-2">
                        <LabelMenu value={vuln.label} disabled={labelBusy} onPick={onRelabel}>
                          <button
                            type="button"
                            aria-label={`${vulnLabelText(vuln.label)}，更改标签`}
                            className={cn(
                              badgeVariants({ variant: vulnLabelVariant(vuln.label), size: 'sm' }),
                              'cursor-pointer gap-0.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
                            )}
                          >
                            {vulnLabelText(vuln.label)}
                            <ChevronDown className="h-3 w-3 opacity-70" />
                          </button>
                        </LabelMenu>
                        {vuln.labeled_at && (
                          <span className="saker-nums font-mono text-[11px] text-ink-3">
                            标注于 {fmtTime(vuln.labeled_at)}
                          </span>
                        )}
                      </div>
                    </MetaItem>
                    <MetaItem
                      label="证明方式"
                      title="dynamic＝有真实运行回显（动态验证）；static＝仅静态推断。缺失即未记录，不默认成 dynamic 或 static；标「历史兼容」表示旧规则缺省写入。"
                    >
                      {vuln.proof
                        ? `proof:${vuln.proof}${sourceProvenanceNote(vuln.proof_state)}`
                        : '未记录（不默认 dynamic/static）'}
                    </MetaItem>
                  </dl>
                </section>

                <section
                  className={cn(
                    'space-y-2 rounded-lg border p-3',
                    reviewBinding === 'bound' && review && review.verdict !== 'pass'
                      ? 'border-warning/35 bg-warning/[0.05]'
                      : 'border-hairline bg-surface-2/40',
                  )}
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="saker-section-title">核验记录</h3>
                    {reviewBinding === 'bound' && review && (
                      <StatusIndicator
                        compact
                        status={statusKind(review.verdict)}
                        label={statusLabel(review.verdict)}
                      />
                    )}
                    {reviewBinding === 'bound' && review && (
                      <Badge size="sm" variant="outline">
                        断言 v{review.claim_version ?? '?'}
                      </Badge>
                    )}
                    {reviewBinding === 'bound' && review && (
                      <span className="saker-nums ml-auto font-mono text-[11px] text-ink-3">
                        {fmtTime(review.created_at)}
                      </span>
                    )}
                  </div>
                  {reviewBinding === 'bound' && review ? (
                    <>
                      {review.verifier_run && (
                        <div className="saker-break font-mono text-[11px] text-ink-3">
                          复核 run {review.verifier_run}
                        </div>
                      )}
                      {review.notes ? (
                        <MiniMarkdown text={review.notes} />
                      ) : review.verdict === 'pass' ? (
                        <p className="text-[12px] leading-relaxed text-warning">
                          这次 pass 没有写理由或证明：判定已经记录，依据缺口未补。
                        </p>
                      ) : (
                        <p className="text-[12px] leading-relaxed text-ink-2">
                          这次复核没有留下文字理由。
                        </p>
                      )}
                    </>
                  ) : reviewBinding === 'stale' || reviewBinding === 'unknown' ? (
                    <p className="saker-break text-[12px] leading-relaxed text-ink-2">
                      {vuln ? vulnReviewBindingNote(vuln) : ''}
                    </p>
                  ) : (
                    <p className="saker-break text-[12px] leading-relaxed text-ink-2">
                      当前断言没有绑定核验记录。核验会排一次真实的 verifier run（消耗 token）：结论作为一条只读记录追加，事实行本身不变；人工按钮不会代替它。
                    </p>
                  )}
                </section>

                <section className="space-y-2 border-t border-hairline pt-4">
                  <h3 className="saker-section-title">摘要</h3>
                  {vuln.summary ? (
                    <p className="whitespace-pre-wrap break-words text-[13px] leading-relaxed text-ink-2">
                      {vuln.summary}
                    </p>
                  ) : (
                    <p className="text-[12px] text-ink-3">这条结论没有摘要。</p>
                  )}
                </section>

                <section className="space-y-2 border-t border-hairline pt-4">
                  <h3 className="saker-section-title">详情 / 复现</h3>
                  {vuln.doc ? (
                    <div className="saker-vuln-doc saker-inset rounded-lg p-3">
                      <MiniMarkdown text={vuln.doc} />
                    </div>
                  ) : (
                    <p className="text-[12px] leading-relaxed text-ink-3">
                      这条结论没有写入详情（doc 为空）——复现命令和请求/响应包都该在这里。
                    </p>
                  )}
                </section>

                <section className="space-y-2 border-t border-hairline pt-4">
                  <div className="flex items-center gap-2">
                    <h3 className="saker-section-title">证据</h3>
                    <span className="saker-nums font-mono text-[11px] text-ink-3">{evidence.length}</span>
                  </div>
                  {evidence.length === 0 && (
                    <p className="text-[12px] leading-relaxed text-ink-3">
                      没有证据副本；结论是否可信以复核结论为准。
                    </p>
                  )}
                  {evidence.length > 0 && (
                    <div className="space-y-1.5">
                      {evidence.map((p) => (
                        <div
                          key={p}
                          className="flex items-center gap-1.5 rounded-lg border border-hairline bg-surface-2/40 p-1 pl-2 transition-colors hover:border-ink-3/30"
                        >
                          <button
                            type="button"
                            onClick={() => onPreviewEvidence(p)}
                            title="预览证据（不离开漏洞页，不下载）"
                            className="saker-break flex min-w-0 flex-1 items-center gap-1.5 rounded py-1 text-left font-mono text-[11px] leading-4 text-info hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          >
                            <Eye className="h-3.5 w-3.5 shrink-0" />
                            <span className="min-w-0 truncate">{p}</span>
                          </button>
                          <a
                            href={api.vulnEvidenceDownloadURL(p)}
                            download={p.split('/').pop() || undefined}
                            title="下载证据原件（显式保存）"
                            aria-label={`下载 ${p}`}
                            className="shrink-0 rounded-md p-1.5 text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          >
                            <Download className="h-3.5 w-3.5" />
                          </a>
                        </div>
                      ))}
                    </div>
                  )}
                  {dropped.length > 0 && (
                    <Callout tone="warning">
                      <span className="saker-break">
                        缺失证据 {dropped.length} 个（项目删除时已不存在）：{dropped.join('、')}
                      </span>
                    </Callout>
                  )}
                </section>
              </div>
            </ScrollArea>

            {showActions && (
              <div className="shrink-0 space-y-2 border-t border-hairline px-5 py-3">
                <div className="flex flex-wrap items-center gap-2">
                  {verifyEligible && (
                    <Button
                      size="sm"
                      variant="soft"
                      disabled={verifyState !== undefined}
                      onClick={onVerify}
                      title="排一次核验 run：真实模型运行，结论作为一条核验记录追加，不改事实"
                    >
                      <ShieldCheck className="h-3.5 w-3.5" />
                      {verifyState === 'queued'
                        ? '已排队'
                        : verifyState === 'busy'
                          ? '排队中…'
                          : '核验'}
                    </Button>
                  )}
                  {graphHref !== '' && (
                    <Button asChild size="sm" variant="outline">
                      <a href={graphHref} title="在项目图谱中定位来源事实">
                        <Waypoints className="h-3.5 w-3.5" /> 在事实图中查看
                      </a>
                    </Button>
                  )}
                </div>
                {verifyEligible && (
                  <p className="text-xs leading-relaxed text-ink-3">
                    核验是真实模型 run（消耗 token）：跑完后判定、理由和复核 run id 会写进上面的核验记录；事实行本身不变。
                  </p>
                )}
                {verifyError && <Callout tone="destructive">{verifyError}</Callout>}
              </div>
            )}
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}

function MetaItem({
  label,
  mono,
  title,
  children,
}: {
  label: string
  mono?: boolean
  title?: string
  children: ReactNode
}) {
  return (
    <div className="min-w-0" title={title}>
      <dt className="text-xs font-medium leading-4 text-ink-3">{label}</dt>
      <dd
        className={cn(
          'saker-break mt-1 text-[12px] leading-5 text-ink-2',
          mono && 'font-mono text-[11px]',
        )}
      >
        {children}
      </dd>
    </div>
  )
}
