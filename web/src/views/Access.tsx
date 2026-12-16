import { errorText } from '@/lib/error-text'
import { useEffect, useRef, useState } from 'react'
import { ArrowDownRight, ArrowRight, Check, FileKey2, History, KeyRound, Loader2, Monitor, Plus, RefreshCw, Trash2 } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  SkeletonList,
  StatusIndicator,
  Textarea,
  useConfirm,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { BrowserConnectionForm } from '@/components/BrowserConnectionForm'
import { BrowserOccupancy } from '@/components/BrowserOccupancy'
import { api } from '@/lib/api'
import { useConsoleLocation, usePoll } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import { browserOccupancyLabel, canOperateBrowser } from '@/lib/access'
import { fmtTime } from '@/lib/format'
import { navigate } from '@/lib/navigation'
import { findAuthorization } from '@/lib/record-links'
import { authorizationOverlap, authorizationOverlapNote } from '@/lib/authorization-overlap'
import type { AccessEntry, AuthorizationRequest, OperatorInbox, OperatorRequest } from '@/lib/types'

const LABEL = { browser: '浏览器现场', state: '登录状态文件', request: '已认证请求' }
type BrowserAction = 'open' | 'detach'
const browserResult = {
  open: '浏览器已准备',
  detach: '浏览器会话操作已结束',
}

export function Access({ inbox, onOpenInbox }: {
  /** The shell's inbox poll. It used to be a second read of the same endpoint at
   *  its own cadence (8s while a record was open, else 15s); one source now feeds
   *  the rail badge, the overview card and this page's focused/history records. */
  inbox: AsyncState<OperatorInbox>
  onOpenInbox: (requestID?: string) => void
}) {
  const list = usePoll(api.access, 4000)
  const waiting = usePoll(api.operatorRequests, 4000)
  // Deep link from the inbox: ?view=access&id=<request>. The authorization
  // record lives in the same read the inbox uses, so an id that names nothing
  // current degrades to "not found" instead of showing the first row.
  const location = useConsoleLocation()
  const focusedID = location.searchParams.get('id') ?? ''
  const handoffID = location.searchParams.get('handoff')
  const hasHandoff = Boolean(handoffID && waiting.data?.some((item) => item.request.id === handoffID))
  useEffect(() => {
    if (hasHandoff) document.getElementById('focused-handoff')?.focus()
  }, [handoffID, hasHandoff])
  // The inbox read is the shell's (passed in), not a page-owned poll. It serves
  // the ?id= record and the recently closed requests whose status and
  // resolution disagree; the pending requests list below has its own poll.
  const focusedRequest = findAuthorization(inbox.data, focusedID)
  const focusedOverlap = focusedRequest ? authorizationOverlap(focusedRequest) : undefined
  // Closed requests the ledger records inconsistently (dismissed while the work
  // resumed, or a body that claims delivery while the status says pending).
  // Same judgement function as the record view — one explanation, not two.
  const recentOverlaps = (inbox.data?.recent ?? []).filter(
    (request) => authorizationOverlap(request).contradicts,
  )
  function focusRequest(requestID: string) {
    const params = new URLSearchParams(window.location.search)
    params.set('id', requestID)
    navigate(`${window.location.pathname}?${params}`)
  }
  function closeFocus() {
    const params = new URLSearchParams(window.location.search)
    params.delete('id')
    navigate(`${window.location.pathname}${params.toString() ? `?${params}` : ''}`)
  }
  const [formConfig, setFormConfig] = useState<{ context?: OperatorRequest }>()
  const [busy, setBusy] = useState('')
  const operation = useRef(false)
  const [notice, setNotice] = useState<{ id: string; summary: string; output?: string; error?: boolean }>()
  // The focused authorization request is disposed of here, not on the overview
  // page. Its busy/receipt state is keyed by request id: the detail can be
  // reopened on another row while a response is still in flight.
  const [resolveBusy, setResolveBusy] = useState('')
  const [resolveReceipt, setResolveReceipt] = useState<{ id: string; error: boolean; text: string }>()
  const [handoffReceipt, setHandoffReceipt] = useState('')
  const form = useRef<HTMLDivElement>(null)
  const confirm = useConfirm()
  const refresh = () => { list.reload(); waiting.reload(); inbox.reload() }

  function prepare(context?: OperatorRequest) {
    setFormConfig({ context })
    requestAnimationFrame(() => form.current?.focus())
  }

  async function runChange(id: string, change: () => Promise<void>) {
    if (operation.current) return false
    operation.current = true
    setBusy(id)
    setNotice(current => current?.id === id ? undefined : current)
    try {
      await change()
      return true
    } finally {
      operation.current = false
      setBusy('')
      refresh()
    }
  }

  async function browserAction(entry: AccessEntry, action: BrowserAction) {
    try {
      let lease = entry.lease
      if (action === 'open' && !lease) lease = (await api.browserLease(entry.id, { action: 'acquire' })).lease
      if (!lease || !canOperateBrowser({ ...entry, lease })) throw new Error('浏览器现场当前不可操作，请查看占用状态。')
      const result = await api.browserAction(entry.id, action, lease.id)
      setNotice({
        id: entry.id,
        summary: browserResult[action],
        output: result.output,
      })
    } catch (e) {
      setNotice({ id: entry.id, summary: errorText(e), error: true })
    }
  }

  async function create(input: Parameters<typeof api.createAccess>[0]) {
    await runChange('create', async () => {
      const entry = await api.createAccess(input)
      setFormConfig(undefined)
      await browserAction(entry, 'open')
    })
  }

  async function changeLease(entry: AccessEntry, action: 'acquire' | 'release' | 'recover', note?: string) {
    return runChange(entry.id, async () => {
      await api.browserLease(entry.id, {
        action, lease_id: entry.lease?.id, note,
        ...(action === 'recover' ? { confirmed_idle: true } : {}),
      })
      const summary = { acquire: '现场已由你领取', release: '现场已归还', recover: '现场已恢复为空闲' }
      setNotice({ id: entry.id, summary: summary[action] })
    }).catch(e => {
      setNotice({ id: entry.id, summary: errorText(e), error: true })
      return false
    })
  }

  async function remove(entry: AccessEntry) {
    if (!await confirm({
      title: '删除登录材料',
      description: `删除「${entry.name}」的项目登记，不会关闭外部浏览器或清除已发出的材料副本。`,
      destructive: true,
      confirmLabel: '删除材料',
      cancelLabel: '取消',
    })) return
    await runChange(entry.id, async () => { await api.deleteAccess(entry.id) }).catch(e => {
      setNotice({ id: entry.id, summary: errorText(e), error: true })
    })
  }

  // The authorization detail used to offer only "去概览收件箱处理": the record
  // was on screen but the write lived on another page. This is the same contract
  // the overview card uses — one "标记已处理" bookkeeping write whose resolution
  // is a free-form operator note. It closes the row for the operator; it does
  // not notify the commander, approve a tool call, or start any work. The server
  // still owns who may resolve the row.
  async function resolveFocusedRequest(request: AuthorizationRequest) {
    if (resolveBusy) return
    if (!await confirm({
      title: '标记授权请求已处理？',
      description: `「${request.action || '（没有正文）'}」会从待办中关闭。这只是一条收件箱记录，不会通知指挥官，也不会自动执行或批准任何动作。`,
      confirmLabel: '标记已处理',
      cancelLabel: '取消',
    })) return
    setResolveBusy(request.id)
    setResolveReceipt(undefined)
    try {
      await api.resolveOperatorRequest(request.id, '操作员已处理')
      setResolveReceipt({
        id: request.id,
        error: false,
        text: '已标记处理：请求已从待办关闭；没有通知指挥官，也没有自动执行动作。',
      })
      refresh()
    } catch (e) {
      setResolveReceipt({ id: request.id, error: true, text: errorText(e) })
    } finally {
      setResolveBusy('')
    }
  }

  const pending = (waiting.data ?? []).filter(item => !item.request.completed_at)
  const submitted = (waiting.data ?? []).filter(item => item.request.completed_at)
  const entries = list.data ?? []
  const browsers = entries.filter(entry => entry.kind === 'browser')
  const materials = entries.filter(entry => entry.kind !== 'browser')
  const refreshing = list.refreshing || waiting.refreshing

  return (
    <Page
      title="访问与交接"
      subtitle="接手执行者关联的浏览器，处理扫码、验证码和人工确认。"
      className="@container"
      actions={
        <Button
          size="sm"
          variant="outline"
          aria-label="刷新访问与交接"
          onClick={refresh}
          // A background poll's own "refreshing" must not swallow the manual
          // click; only a first load blocks it.
          disabled={list.loading || waiting.loading}
        >
          <RefreshCw className={refreshing ? 'h-3.5 w-3.5 motion-safe:animate-spin' : 'h-3.5 w-3.5'} /> 刷新
        </Button>
      }
    >
      <div className="mx-auto max-w-[1440px] space-y-5 pb-6">
        {focusedID && (
          <Panel
            data-testid="access-authorization"
            title={
              <span className="flex items-center gap-2">
                <KeyRound className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                授权请求
                <span className="font-mono text-[11px] font-normal text-ink-3">{focusedID}</span>
              </span>
            }
            extra={
              <Button size="xs" variant="ghost" onClick={closeFocus}>
                关闭
              </Button>
            }
          >
            {inbox.loading && !inbox.data ? (
              <SkeletonList count={1} />
            ) : inbox.error && !inbox.data ? (
              <Callout tone="warning">
                读取授权请求失败：<span className="saker-break">{inbox.error}</span>。这不等于请求已处理。
              </Callout>
            ) : !focusedRequest ? (
              <div className="space-y-2">
                <p className="text-[12px] leading-relaxed text-ink-2" data-testid="access-authorization-missing">
                  没有找到授权请求 <span className="font-mono">{focusedID}</span>：可能已处理、已撤销，或属于别的项目。
                </p>
                <Button size="xs" variant="outline" onClick={() => onOpenInbox()}>
                  回到概览收件箱
                </Button>
              </div>
            ) : (
              <div className="space-y-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="saker-break text-[13px] font-medium text-ink">
                    {focusedRequest.action || '目标未达成，没有在办意图'}
                  </span>
                  {focusedRequest.generic && (
                    <span className="rounded border border-hairline px-1.5 py-0.5 text-xs text-ink-3">通用请求</span>
                  )}
                  <StatusIndicator compact status="warning" label={focusedOverlap?.statusLabel ?? '状态未记录'} />
                  {focusedOverlap?.bodyState && !focusedOverlap.contradicts && (
                    <span className="text-xs text-ink-3">正文自带 {focusedOverlap.bodyState}</span>
                  )}
                </div>
                {/* Two rows from the ledger disagree with themselves; showing one
                    side only would be a quiet edit of the record. */}
                {focusedOverlap && authorizationOverlapNote(focusedOverlap) && (
                  <Callout tone="warning" data-testid="access-authorization-overlap">
                    <span className="text-[12px] leading-relaxed">{authorizationOverlapNote(focusedOverlap)}</span>
                  </Callout>
                )}
                {(focusedRequest.asset || focusedRequest.impact) && (
                  <div className="saker-break text-[12px] leading-relaxed text-ink-2">
                    {focusedRequest.asset && <span>资产：{focusedRequest.asset}</span>}
                    {focusedRequest.asset && focusedRequest.impact && <span className="px-1 text-ink-3">·</span>}
                    {focusedRequest.impact && <span>影响：{focusedRequest.impact}</span>}
                  </div>
                )}
                {focusedRequest.authorization && (
                  <div className="saker-break text-[12px] leading-relaxed text-ink-2">
                    需要授权：{focusedRequest.authorization}
                  </div>
                )}
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-ink-3">
                  {focusedRequest.requested_by && <span>发起：{focusedRequest.requested_by}</span>}
                  <span>创建 <span className="font-mono saker-nums">{fmtTime(focusedRequest.created_at)}</span></span>
                  {focusedRequest.detail_requested && <span>已请求明细</span>}
                </div>
                {focusedRequest.status === 'pending' ? (
                  <div className="space-y-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <Button
                        size="sm"
                        disabled={Boolean(resolveBusy)}
                        onClick={() => void resolveFocusedRequest(focusedRequest)}
                      >
                        {resolveBusy === focusedRequest.id
                          ? <Loader2 className="h-3.5 w-3.5 motion-safe:animate-spin" />
                          : <Check className="h-3.5 w-3.5" />}
                        {resolveBusy === focusedRequest.id ? '处理中…' : '标记已处理'}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={Boolean(resolveBusy)}
                        onClick={() => onOpenInbox(focusedRequest.id)}
                      >
                        去概览收件箱处理 <ArrowRight className="size-3.5" aria-hidden="true" />
                      </Button>
                    </div>
                    <p className="text-xs leading-relaxed text-ink-3">
                      只关闭这条收件箱记录，不会通知指挥官；要让指挥官知道结果，请自己发消息说明。
                    </p>
                  </div>
                ) : (
                  <p className="saker-break text-[12px] leading-relaxed text-ink-2" data-testid="access-request-closed">
                    {focusedRequest.status === 'dismissed' ? '已驳回' : '已处理'}
                    {focusedRequest.resolution ? `：${focusedRequest.resolution}` : ''}
                  </p>
                )}
                {resolveReceipt?.id === focusedRequest.id && (
                  <p
                    role={resolveReceipt.error ? 'alert' : 'status'}
                    className={resolveReceipt.error ? 'saker-break text-xs text-destructive' : 'saker-break text-xs text-ink'}
                  >
                    {resolveReceipt.text}
                  </p>
                )}
              </div>
            )}
          </Panel>
        )}

        <div className="grid items-start gap-x-6 gap-y-8 @5xl:grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)]">
          <section aria-labelledby="access-handoff-title" className="min-w-0 space-y-3">
            <header className="flex min-h-10 flex-wrap items-center gap-x-2 gap-y-1">
              <h2 id="access-handoff-title" className="text-base font-semibold text-ink">人工操作请求</h2>
              {waiting.data && <Badge size="sm" variant={pending.length ? 'warning' : 'muted'}>{pending.length} 待处理</Badge>}
            </header>
            {waiting.error && (
              <div role="alert"><Callout tone="warning">读取人工请求失败。{waiting.error}</Callout></div>
            )}
            {handoffID && waiting.data && !waiting.error && !hasHandoff && (
              <p role="status" className="rounded-lg border border-hairline px-3 py-2 text-xs text-ink-2">这条人工操作请求已不在当前列表中。</p>
            )}
            {waiting.loading && !waiting.data ? (
              <SkeletonList count={1} />
            ) : pending.length === 0 && waiting.data ? (
              <div className="saker-panel flex items-start gap-3 rounded-xl p-4">
                <span className="grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-success/10 text-success"><Check className="h-4 w-4" /></span>
                <div>
                  <p className="text-[13px] font-medium text-ink">当前没有人工操作请求</p>
                  <p className="mt-1 text-xs leading-relaxed text-ink-2">执行者需要扫码、验证码或人工确认时，请求会出现在这里。</p>
                </div>
              </div>
            ) : (
              pending.map(item => (
                <OperatorCard
                  key={item.request.id}
                  item={item}
                  focused={item.request.id === handoffID}
                  entries={list.data}
                  disabled={!!busy}
                  onPrepare={() => prepare(item)}
                  onSubmit={async change => {
                    await runChange(item.request.id, async () => {
                      await change()
                      setHandoffReceipt(item.title)
                    })
                  }}
                />
              ))
            )}
            {handoffReceipt && <p role="status" className="rounded-lg bg-success/10 px-3 py-2 text-xs text-ink">「{handoffReceipt}」的人工回执已提交。</p>}
            {submitted.length > 0 && (
              <details className="saker-panel rounded-lg px-4 py-3 text-xs text-ink-2" open>
                <summary className="cursor-pointer font-medium">已提交的人工回执 · {submitted.length}</summary>
                <ul className="mt-2 space-y-2">
                  {submitted.map(item => (
                    <li
                      key={item.request.id}
                      id={item.request.id === handoffID ? 'focused-handoff' : undefined}
                      tabIndex={item.request.id === handoffID ? -1 : undefined}
                      className="saker-break space-y-1 focus:outline-2 focus:outline-ring"
                    >
                      <span>{item.title} · {fmtTime(item.request.completed_at)}</span>
                      <p>{item.request.resolution === 'unavailable' ? '人工操作未完成' : '人工已处理 · 登录结果待核对'}</p>
                    </li>
                  ))}
                </ul>
              </details>
            )}
          </section>

          <section aria-labelledby="access-resources-title" className="min-w-0 space-y-3">
            <header className="flex min-h-10 flex-wrap items-center justify-between gap-2">
              <h2 id="access-resources-title" className="text-base font-semibold text-ink">浏览器现场</h2>
              <Button size="sm" disabled={!!busy} onClick={() => prepare()}>
                <Plus className="h-4 w-4" /> 连接浏览器
              </Button>
            </header>
            <p className="px-1 text-xs leading-relaxed text-ink-2">
              一个现场可包含多个站点和标签页。同一站点的不同账号使用独立浏览器配置文件。
            </p>
            {formConfig && (
              <div ref={form} tabIndex={-1} className="rounded-xl focus-visible:outline-2 focus-visible:outline-ring">
                <BrowserConnectionForm
                  key={formConfig.context?.request.id ?? 'project'}
                  context={formConfig.context}
                  busy={!!busy}
                  onClose={() => setFormConfig(undefined)}
                  onSave={create}
                />
              </div>
            )}
            {list.error && <div role="alert"><Callout tone="warning">读取登录材料失败。{list.error}</Callout></div>}
            {list.loading && !list.data ? (
              <SkeletonList count={2} />
            ) : browsers.length === 0 && list.data && !formConfig ? (
              <Panel bodyClassName="p-0">
                <EmptyState icon={FileKey2} title="暂无浏览器现场" description="可连接已有浏览器，也可打开新窗口用于登录。" />
              </Panel>
            ) : null}
            {[{ name: '', rows: browsers }, { name: '历史登录材料', rows: materials }].map(({ name, rows }) => rows.length > 0 && (
              <div key={name} className="space-y-2">
                {name && <h3 className="px-1 text-xs font-medium text-ink-2">{name} · {rows.length}</h3>}
                {rows.map(entry => (
                  <Panel
                    key={entry.id}
                    id={resourceAnchor(entry.id)}
                    tabIndex={-1}
                    className="scroll-mt-3 focus:outline-2 focus:outline-ring"
                    title={
                      <span className="flex min-w-0 items-start gap-2">
                        {entry.kind === 'browser' ? <Monitor className="mt-0.5 h-4 w-4 shrink-0 text-ink-3" /> : <FileKey2 className="mt-0.5 h-4 w-4 shrink-0 text-ink-3" />}
                        <span className="saker-break">{entry.name}</span>
                      </span>
                    }
                    extra={
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        className="text-ink-3 hover:bg-destructive/10 hover:text-destructive"
                        title={entry.lease ? '先归还现场再删除' : '删除材料'}
                        aria-label={`删除材料：${entry.name}`}
                        disabled={!!busy || !!entry.lease}
                        onClick={() => void remove(entry)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    }
                  >
                    {(entry.url || entry.origin) && <p className="saker-break mb-2 font-mono text-[11px] text-ink-2">{entry.url || entry.origin}</p>}
                    {entry.kind === 'browser' ? (
                      <>
                        <BrowserOccupancy
                          key={entry.lease?.id ?? 'idle'}
                          entry={entry}
                          busy={!!busy}
                          onChange={(action, note) => changeLease(entry, action, note)}
                        />
                        <BrowserConsoleActions
                          entry={entry}
                          busy={!!busy}
                          onAcquire={() => void changeLease(entry, 'acquire')}
                          onAction={action => void runChange(entry.id, () => browserAction(entry, action))}
                        />
                      </>
                    ) : (
                      <div className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
                        <Badge size="sm" variant="muted">{LABEL[entry.kind]}</Badge>
                        {fmtTime(entry.created_at)}
                      </div>
                    )}
                    {busy === entry.id && <p role="status" className="mt-3 text-xs text-ink-2">正在处理…</p>}
                    {notice?.id === entry.id && (
                      <div className="mt-3 space-y-2 border-t border-hairline pt-3">
                        <p role={notice.error ? 'alert' : 'status'} className={notice.error ? 'saker-break text-xs text-destructive' : 'saker-break text-xs text-ink'}>
                          {notice.summary}
                        </p>
                        {notice.output && (
                          <details className="saker-inset rounded-lg p-2" open>
                            <summary className="cursor-pointer text-xs text-ink-2">浏览器返回</summary>
                            <pre className="saker-break mt-2 max-h-44 overflow-auto whitespace-pre-wrap font-mono text-[11px] leading-relaxed text-ink-2">{notice.output}</pre>
                          </details>
                        )}
                      </div>
                    )}
                  </Panel>
                ))}
              </div>
            ))}
          </section>
        </div>

        {/* Secondary: a closed request is not work waiting on the operator, so it
            sits below 待你处理 — but an inconsistent pair is still shown, because
            the operator's next decision may depend on knowing the work resumed. */}
        {recentOverlaps.length > 0 && (
          <Panel
            data-testid="access-recent-overlaps"
            title={
              <span className="flex items-center gap-2">
                <History className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                最近处理过的请求里，状态与处理记录不一致
              </span>
            }
            extra={<span className="font-mono saker-nums text-[11px] text-ink-3">{recentOverlaps.length}</span>}
          >
            <ul className="divide-y divide-hairline/70" role="list">
              {recentOverlaps.map((request) => {
                const overlap = authorizationOverlap(request)
                return (
                  <li key={request.id} className="py-2 first:pt-0 last:pb-0">
                    <button
                      type="button"
                      className="block w-full text-left transition-colors hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                      onClick={() => focusRequest(request.id)}
                      title={`打开请求 ${request.id}`}
                    >
                      <span className="flex flex-wrap items-center gap-2">
                        <span className="line-clamp-1 text-[12.5px] font-medium text-ink">
                          {request.action || '（没有正文）'}
                        </span>
                        <StatusIndicator compact status="warning" label={overlap.statusLabel} />
                      </span>
                      <span className="mt-0.5 block text-xs leading-relaxed text-ink-2">
                        {authorizationOverlapNote(overlap)}
                      </span>
                    </button>
                  </li>
                )
              })}
            </ul>
          </Panel>
        )}

      </div>
    </Page>
  )
}

function resourceAnchor(id: string) {
  return `access-resource-${id}`
}

function BrowserConsoleActions({ entry, busy, onAcquire, onAction }: {
  entry: AccessEntry
  busy: boolean
  onAcquire: () => void
  onAction: (action: BrowserAction) => void
}) {
  const control = entry.browser_control
  const owned = canOperateBrowser(entry)
  if (entry.lease && !owned) return null
  if (control?.session_recorded) {
    return entry.lease ? (
      <div className="space-y-1.5">
        <Button size="sm" variant="outline" disabled={busy} onClick={() => onAction('detach')}>
          {control.mode === 'cdp' ? '断开 CDP' : '关闭浏览器'}
        </Button>
        <p className="text-xs leading-relaxed text-ink-2">
          {control.mode === 'cdp' ? '断开后，外部浏览器和标签页继续保留。' : '关闭会结束 Saker 打开的浏览器会话。'}
        </p>
      </div>
    ) : (
      <div className="space-y-1.5">
        <Button size="sm" variant="soft" disabled={busy} onClick={onAcquire}>领取现场</Button>
        <p className="text-xs leading-relaxed text-ink-2">领取后由你接手已有浏览器，原标签页继续保留。</p>
      </div>
    )
  }

  const label = control?.mode === 'cdp' ? '连接已有浏览器' : control?.mode === 'managed' ? '启动浏览器' : '准备浏览器'
  return (
    <div className="space-y-1.5">
      <Button size="sm" variant="soft" disabled={busy} onClick={() => onAction('open')}>
        <Monitor className="h-3.5 w-3.5" /> {label}
      </Button>
      {control && (
        <p className="text-xs leading-relaxed text-ink-2">
          {control.mode === 'cdp' ? '接入现有浏览器，保留标签页和登录状态。' : '在执行宿主上打开一个可见窗口。'}
        </p>
      )}
    </div>
  )
}

function OperatorCard({ item, focused, entries, disabled, onPrepare, onSubmit }: {
  item: OperatorRequest
  focused: boolean
  entries?: AccessEntry[]
  disabled: boolean
  onPrepare: () => void
  onSubmit: (change: () => Promise<void>) => Promise<void>
}) {
  const [response, setResponse] = useState('')
  const [skipping, setSkipping] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const references = item.request.access_ids ?? []
  const linked = (entries ?? []).filter(entry => references.includes(entry.id))

  async function complete() {
    if (busy || disabled || (skipping && !response.trim())) return
    setBusy(true)
    setError('')
    try {
      await onSubmit(async () => {
        const current = await api.access()
        const browsers = current.filter(entry => references.includes(entry.id) && entry.kind === 'browser')
        // A held second browser used to leave the first one released even
        // though the receipt was blocked by the second lease.
        const blocked = browsers.find(entry => entry.lease && !canOperateBrowser(entry))
        if (blocked) throw new Error(`「${blocked.name}」：${browserOccupancyLabel(blocked)}。请在浏览器现场处理后再提交。`)
        for (const entry of browsers) {
          if (entry.lease) await api.browserLease(entry.id, { action: 'release', lease_id: entry.lease.id })
        }
        await api.completeOperator(item.intent_id, item.request.id, response, skipping ? 'unavailable' : 'completed')
      })
    } catch (e) {
      setError(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <article
      id={focused ? 'focused-handoff' : undefined}
      tabIndex={focused ? -1 : undefined}
      className="saker-panel scroll-mt-4 overflow-hidden rounded-xl border-l-2 border-l-warning focus:outline-2 focus:outline-ring"
    >
      <header className="border-b border-hairline px-4 py-3">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="saker-break saker-section-title min-w-0">{item.title}</h3>
          <StatusIndicator compact status="pending" label="等待人工" className="ml-auto" />
        </div>
        {(item.at || item.run_id) && (
          <div className="mt-1 flex flex-wrap gap-x-3 text-xs text-ink-2">
            {item.at && <time dateTime={item.at}>{fmtTime(item.at)}</time>}
            {item.run_id && <a className="text-info hover:underline" href={`?view=runs&run=${encodeURIComponent(item.run_id)}`}>查看发起运行</a>}
          </div>
        )}
      </header>
      <div className="space-y-3 p-4">
        <p className="saker-break whitespace-pre-wrap text-[13px] leading-relaxed text-ink">{item.request.request}</p>
        {references.length > 0 && !entries && <p className="text-xs text-ink-2">等待读取关联现场</p>}
        {entries && references.length > linked.length && <p className="text-xs text-ink-2">部分关联材料已不可用。</p>}
        {!!linked.length && (
          <ul className="space-y-1.5">
            {linked.map(entry => (
              <li key={entry.id}>
                <button
                  type="button"
                  className="flex w-full items-center gap-2 rounded-lg border border-hairline px-2.5 py-2 text-left text-xs text-ink hover:border-info/50 focus-visible:outline-2 focus-visible:outline-ring"
                  onClick={() => document.getElementById(resourceAnchor(entry.id))?.focus()}
                >
                  {entry.kind === 'browser' ? <Monitor className="h-4 w-4 shrink-0 text-ink-3" /> : <FileKey2 className="h-4 w-4 shrink-0 text-ink-3" />}
                  <span className="saker-break min-w-0 flex-1">{entry.name}</span>
                  {entry.kind === 'browser' && <span className="shrink-0 text-ink-2">{browserOccupancyLabel(entry)}</span>}
                  <ArrowDownRight className="h-3.5 w-3.5 shrink-0 text-info" aria-hidden="true" />
                </button>
              </li>
            ))}
          </ul>
        )}
        {entries && !linked.some(entry => entry.kind === 'browser') && (
          <Button size="sm" variant="outline" disabled={busy || disabled} onClick={onPrepare}>
            <Monitor className="h-3.5 w-3.5" /> 准备登录浏览器
          </Button>
        )}
        <Textarea
          aria-label={skipping ? '无法完成的原因' : '人工完成说明'}
          disabled={busy || disabled}
          rows={2}
          maxLength={2000}
          placeholder={skipping ? '必填：说明遇到的问题' : '可选：写下站点和页面显示的结果，例如扫码后已进入个人中心'}
          value={response}
          onChange={e => setResponse(e.target.value)}
          className="text-xs"
        />
        {error && <div role="alert"><Callout tone="destructive">{error}</Callout></div>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" disabled={busy || disabled || (skipping && !response.trim())} onClick={complete}>
            {busy ? <Loader2 className="h-3.5 w-3.5 motion-safe:animate-spin" /> : !skipping ? <Check className="h-3.5 w-3.5" /> : null}
            {busy ? '提交中…' : skipping ? '提交无法完成' : '已完成，继续'}
            <ArrowRight className="h-3.5 w-3.5" />
          </Button>
          <Button size="sm" variant="outline" disabled={busy || disabled} onClick={() => { setSkipping(!skipping); setError('') }}>
            {skipping ? '返回' : '无法完成'}
          </Button>
        </div>
        {linked.some(entry => entry.kind === 'browser') && (
          <p className="text-xs leading-relaxed text-ink-2">提交时会归还你领取的关联现场。原意图恢复后由执行者核对登录状态。</p>
        )}
      </div>
    </article>
  )
}
