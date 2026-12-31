import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { Crosshair, RefreshCw } from 'lucide-react'
import { cn } from '@cyber/theme'
import { Button, Callout, EmptyState, SkeletonList, ToggleGroup, ToggleGroupItem } from '@cyber/ui'
import { api, projectID } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import {
  FOCUS_LAYERS,
  focusCounts,
  focusFactQueryHref,
  focusFactState,
  focusLayerHint,
  focusLayerLabel,
  focusReasonLabel,
  focusScopeLabel,
  focusSnapshotLabel,
  focusStatusLabel,
  mergeFocusPages,
} from '@/lib/focus'
import type { FocusFact, FocusLayer, FocusPage } from '@/lib/focus'

const PAGE_LIMIT = 50

export const focusPanel = { id: 'focus', label: '焦点' } as const

export function FocusPanel({
  intent,
  onOpenFact,
}: {
  intent?: string
  onOpenFact?: (id: string) => void
}) {
  const intents = usePoll(api.intents, 0)
  const [picked, setPicked] = useState('')
  const [layer, setLayer] = useState<FocusLayer>('focus')
  const [page, setPage] = useState<FocusPage>()
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [introOpen, setIntroOpen] = useState(false)
  const introID = useId()
  const generation = useRef(0)
  const target = intent ?? picked
  const project = projectID()

  const load = useCallback(
    async (cursor: string) => {
      if (!target) return
      const request = ++generation.current
      setLoading(true)
      setError('')
      try {
        const next = await api.focus({
          intent: target,
          layer,
          cursor: cursor || undefined,
          limit: PAGE_LIMIT,
        })
        if (request !== generation.current) return
        setPage((previous) => (cursor ? mergeFocusPages(previous, next) : next))
      } catch (caught) {
        if (request === generation.current) setError(caught instanceof Error ? caught.message : String(caught))
      } finally {
        if (request === generation.current) setLoading(false)
      }
    },
    [target, layer],
  )

  useEffect(() => {
    setPage(undefined)
    if (target) void load('')
  }, [target, layer, load])

  useEffect(
    () => () => {
      generation.current++
    },
    [],
  )

  const counts = focusCounts(page)

  return (
    <div className="flex h-full min-h-0 flex-col overflow-y-auto overscroll-contain" data-testid="focus-panel">
      <section
        data-testid="focus-intro"
        className="shrink-0 border-b border-hairline px-5 py-2 text-[12px] leading-5 text-ink-2 sm:px-6 sm:py-3 lg:px-8"
      >
        <div data-testid="focus-intro-summary-row" className="flex items-start gap-2 sm:hidden">
          <p data-testid="focus-intro-summary" className="saker-break min-w-0 flex-1">
            有界索引；只读、不是新结论
          </p>
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="focus-intro-toggle"
            aria-expanded={introOpen}
            aria-controls={introID}
            onClick={() => setIntroOpen((open) => !open)}
            className="shrink-0"
          >
            {introOpen ? '收起说明' : '查看说明'}
          </Button>
        </div>
        <div
          id={introID}
          data-testid="focus-intro-body"
          className={cn('saker-break', introOpen ? 'block' : 'hidden', 'sm:block')}
        >
          焦点是本次派发的有界索引：热层是必要前提、固定与参考事实，温层是来源链与同一记录实体的跨分支观察，冷层是其余事实。索引截断或未列出不等于事实不存在；冷层、完整前提目录（
          <code className="font-mono text-[11px] text-ink-3">.saker/context.json</code>）与按 id 读取始终可用。只读，不是新结论。
        </div>
      </section>

      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-hairline px-5 py-2 sm:px-6 lg:px-8">
        <div className="flex w-full min-w-0 items-center gap-2 sm:contents">
          {intent ? null : (
            <select
              aria-label="焦点意图"
              className="h-8 min-w-0 max-w-[320px] flex-1 rounded-md border border-hairline bg-surface-2/60 px-2 text-[12px] text-ink transition-colors hover:border-ink-3/40 focus-visible:border-ring/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/35 sm:flex-initial"
              value={picked}
              onChange={(event) => setPicked(event.target.value)}
            >
              <option value="">选择一个意图…</option>
              {intents.data?.map((row) => (
                <option key={row.id} value={row.id}>
                  {row.title}（{row.id}）
                </option>
              ))}
            </select>
          )}
          <Button
            size="sm"
            variant="outline"
            className="ml-auto shrink-0 sm:order-1"
            disabled={loading || !target}
            onClick={() => void load('')}
          >
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'motion-safe:animate-spin' : ''}`} />
            刷新
          </Button>
        </div>
        <ToggleGroup data-testid="focus-layer-switch" value={layer} disabled={loading} ariaLabel="焦点分层"
          onValueChange={value => setLayer(value as FocusLayer)}>
          {FOCUS_LAYERS.map(option => (
            <ToggleGroupItem key={option.id} value={option.id} title={option.hint} className="min-w-10">
              {option.label}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <span className="min-w-0 text-xs text-ink-2">{focusLayerHint(layer)}</span>
      </div>

      <div className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-b border-hairline px-5 py-2 text-[11px] text-ink-3 sm:px-6 lg:px-8" data-testid="focus-counts">
        <span className="saker-nums font-mono">热 {counts.hot}</span>
        <span className="saker-nums font-mono">温 {counts.warm}</span>
        <span className="saker-nums font-mono">冷 {counts.cold}</span>
        <span>{focusSnapshotLabel(page)}</span>
        <span>本页 {focusLayerLabel(layer)}</span>
      </div>

      {intents.error && (
        <div role="alert" className="shrink-0 px-5 pt-3 sm:px-6 lg:px-8">
          <Callout tone="destructive">意图列表读取失败：{intents.error}</Callout>
        </div>
      )}
      {error && (
        <div role="alert" className="shrink-0 px-5 pt-3 sm:px-6 lg:px-8">
          <Callout tone="destructive">
            <div className="flex flex-wrap items-center gap-2">
              <span>焦点读取失败：{error}</span>
              <Button size="xs" variant="outline" disabled={loading} onClick={() => void load('')}>重试</Button>
            </div>
          </Callout>
        </div>
      )}

      <div
        className="min-h-40 flex-1 overflow-y-auto px-5 py-3 [scrollbar-color:var(--ink-3)_transparent] [scrollbar-width:thin] sm:px-6 lg:px-8"
        aria-busy={loading}
      >
        {loading && !page && <SkeletonList count={5} />}
        {!target && (
          <EmptyState
            compact
            icon={Crosshair}
            title="选择一个意图"
            description="选定意图后，这里显示它的热/温/冷焦点投影与截取依据。"
          />
        )}
        {target && !loading && page && page.facts.length === 0 && (
          <EmptyState
            compact
            icon={Crosshair}
            title={layer === 'cold' ? '冷层没有更多事实' : '该意图没有热/温事实'}
            description={layer === 'cold' ? '这一意图的事实已经全部列完。' : '切到冷层可读其余事实；索引截断不代表事实不存在。'}
            action={layer === 'cold' ? undefined : (
              <Button size="sm" variant="outline" onClick={() => setLayer('cold')}>查看冷层</Button>
            )}
          />
        )}
        <ul role="list" className="divide-y divide-hairline" aria-label="焦点事实">
          {page?.facts.map((fact, index) => (
            <FocusRow key={fact.id} fact={fact} project={project} onOpenFact={onOpenFact} defer={index >= 8} />
          ))}
        </ul>
        {loading && page && (
          <div className="pt-2"><SkeletonList count={2} /></div>
        )}
      </div>

      <div className="flex shrink-0 flex-wrap items-center gap-2 border-t border-hairline px-5 py-2 sm:px-6 lg:px-8">
        <span role="status" aria-live="polite" className="saker-nums font-mono text-[11px] text-ink-3">
          已载入 {page?.facts.length ?? 0} / {page?.total ?? 0}
        </span>
        {page?.has_more && page.next_cursor ? (
          <Button size="xs" variant="outline" disabled={loading} onClick={() => void load(page.next_cursor ?? '')}>
            继续加载
          </Button>
        ) : null}
        {layer === 'cold' ? null : (
          <Button size="xs" variant="ghost" disabled={loading} onClick={() => setLayer('cold')}>
            查看冷层
          </Button>
        )}
      </div>
    </div>
  )
}

function FocusRow({
  fact,
  project,
  onOpenFact,
  defer,
}: {
  fact: FocusFact
  project: string
  onOpenFact?: (id: string) => void
  defer: boolean
}) {
  const state = focusFactState(fact)
  const flagged = state !== 'recorded'
  return (
    <li
      className={`py-2.5 transition-colors hover:bg-surface-2/60 ${defer ? '[contain-intrinsic-size:auto_7rem] [content-visibility:auto]' : ''}`}
      data-testid="focus-fact"
      data-temperature={fact.temperature}
      data-status={state}
    >
      <div className="flex flex-wrap items-center gap-2 text-[11px]">
        <span className={badgeClass(fact.temperature)}>{temperatureLabel(fact.temperature)}</span>
        {flagged && (
          <span className={state === 'missing' ? 'font-medium text-destructive' : 'text-warning'}>
            {focusStatusLabel(state)}
          </span>
        )}
        <span className="font-mono text-ink-3">{fact.id}</span>
        {fact.kind ? <span className="text-ink-3">{fact.kind}</span> : null}
        {focusScopeLabel(fact.applies_to) ? (
          <span className="font-mono text-ink-3" title="这条断言实际测到的作用域">
            {focusScopeLabel(fact.applies_to)}
          </span>
        ) : null}
        {fact.entity_ref ? (
          <span className="font-mono text-ink-3" title="这条事实观察的实体">
            {fact.entity_ref}
          </span>
        ) : null}
      </div>
      {fact.title ? <p className="saker-break mt-1 line-clamp-2 text-[12px] font-medium leading-relaxed text-ink">{fact.title}</p> : null}
      {fact.summary ? <p className="saker-break mt-0.5 line-clamp-3 text-[12px] leading-relaxed text-ink-2">{fact.summary}</p> : null}
      {fact.severity || fact.claim_form || fact.declared_confidence || (fact.tags?.length ?? 0) > 0 ? (
        <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-ink-3">
          {fact.severity ? <span>等级 {fact.severity}</span> : null}
          {fact.claim_form ? <span>形态 {fact.claim_form}</span> : null}
          {fact.declared_confidence ? <span>基础值 {fact.declared_confidence}</span> : null}
          {fact.tags?.map((tag) => (
            <span key={tag} className="rounded border border-hairline bg-surface-2 px-1.5 py-0.5 font-mono">
              {tag}
            </span>
          ))}
        </div>
      ) : null}
      <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-ink-3">
        {fact.reasons.map((reason) => (
          <span key={reason} className="rounded border border-hairline bg-surface-2 px-1.5 py-0.5">
            {focusReasonLabel(reason)}
          </span>
        ))}
        {fact.source_run_id ? <span className="font-mono">来源 run {fact.source_run_id}</span> : null}
        {fact.observed_at ? <span className="font-mono">观察于 {fact.observed_at}</span> : null}
        <span className="saker-nums font-mono">断言版本 v{fact.claim_version ?? '—'}</span>
        <span className="saker-nums font-mono">{fact.record_version === undefined ? '记录版本未知' : `记录版本 v${fact.record_version}`}</span>
        <a className="underline decoration-hairline underline-offset-2 hover:text-ink" href={focusFactQueryHref(fact.query, project)} target="_blank" rel="noreferrer">
          按 id 查询
        </a>
        {onOpenFact && state !== 'missing' ? (
          <Button size="xs" variant="ghost" onClick={() => onOpenFact(fact.id)}>
            在图谱中打开
          </Button>
        ) : null}
      </div>
    </li>
  )
}

function temperatureLabel(temperature: FocusFact['temperature']): string {
  if (temperature === 'hot') return '热'
  if (temperature === 'warm') return '温'
  return '冷'
}

function badgeClass(temperature: FocusFact['temperature']): string {
  if (temperature === 'hot') {
    return 'rounded border border-destructive/25 bg-destructive/12 px-1.5 py-0.5 font-medium text-destructive'
  }
  if (temperature === 'warm') {
    return 'rounded border border-warning/25 bg-warning/12 px-1.5 py-0.5 font-medium text-warning'
  }
  return 'rounded border border-hairline bg-surface-2 px-1.5 py-0.5 text-ink-3'
}
