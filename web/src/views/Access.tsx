import { errorText } from '@/lib/error-text'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowDownRight, ArrowRight, Check, Eye, EyeOff, FileKey2, History, KeyRound, Loader2, Monitor, Plus, RefreshCw, ScrollText, ShieldCheck, Trash2 } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  Field,
  Input,
  SkeletonList,
  StatusIndicator,
  Textarea,
  ToggleGroup,
  ToggleGroupItem,
  useConfirm,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { BrowserConnectionForm } from '@/components/BrowserConnectionForm'
import { BrowserOccupancy } from '@/components/BrowserOccupancy'
import { api } from '@/lib/api'
import { useConsoleLocation, useLoad, usePoll } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import {
  MAX_HEADER_COUNT,
  accessAuditEventLabel,
  accessAuditTarget,
  accessHeaderSummary,
  accessKindLabel,
  accessMaterialVersionLabel,
  accessSharingModeLabel,
  addHeaderRow,
  browserOccupancyLabel,
  buildHeadersCredential,
  canOperateBrowser,
  emptyHeadersCredentialDraft,
  removeHeaderRow,
  type AccessHeaderRow,
  type HeaderCredentialProblem,
  type HeaderSharingMode,
  type HeadersCredentialDraft,
  type HeadersCredentialPayload,
} from '@/lib/access'
import { fmtTime } from '@/lib/format'
import { navigate } from '@/lib/navigation'
import { findAuthorization } from '@/lib/record-links'
import { authorizationOverlap, authorizationOverlapNote } from '@/lib/authorization-overlap'
import type { AccessAuditRecord, AccessEntry, AuthorizationRequest, OperatorInbox, OperatorRequest } from '@/lib/types'

type BrowserAction = 'open' | 'detach'
const browserResult = {
  open: '浏览器已准备',
  detach: '浏览器会话操作已结束',
}

export function Access({ inbox, onOpenInbox }: {
  inbox: AsyncState<OperatorInbox>
  onOpenInbox: (requestID?: string) => void
}) {
  const list = usePoll(api.access, 4000)
  const waiting = usePoll(api.operatorRequests, 4000)
  const [auditOpen, setAuditOpen] = useState(false)
  const audit = useLoad(() => auditOpen ? api.accessAudit() : Promise.resolve(undefined), [auditOpen])
  const location = useConsoleLocation()
  const focusedID = location.searchParams.get('id') ?? ''
  const handoffID = location.searchParams.get('handoff')
  const hasHandoff = Boolean(handoffID && waiting.data?.some((item) => item.request.id === handoffID))
  useEffect(() => {
    if (hasHandoff) document.getElementById('focused-handoff')?.focus()
  }, [handoffID, hasHandoff])
  const focusedRequest = findAuthorization(inbox.data, focusedID)
  const focusedOverlap = focusedRequest ? authorizationOverlap(focusedRequest) : undefined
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
  const [headersOpen, setHeadersOpen] = useState(false)
  const [busy, setBusy] = useState('')
  const operation = useRef(false)
  const [notice, setNotice] = useState<{ id: string; summary: string; output?: string; error?: boolean }>()
  const [credentialNotice, setCredentialNotice] = useState<{ id: string; summary: string; error?: boolean }>()
  const [resolveBusy, setResolveBusy] = useState('')
  const [resolveReceipt, setResolveReceipt] = useState<{ id: string; error: boolean; text: string }>()
  const [handoffReceipt, setHandoffReceipt] = useState('')
  const form = useRef<HTMLDivElement>(null)
  const headersForm = useRef<HTMLDivElement>(null)
  const confirm = useConfirm()
  const refresh = () => { list.reload(); waiting.reload(); inbox.reload(); if (auditOpen) audit.reload() }

  function prepare(context?: OperatorRequest) {
    setHeadersOpen(false)
    setCredentialNotice(undefined)
    setFormConfig({ context })
    requestAnimationFrame(() => form.current?.focus())
  }

  function prepareHeaders() {
    setFormConfig(undefined)
    setCredentialNotice(undefined)
    setHeadersOpen(true)
    requestAnimationFrame(() => headersForm.current?.focus())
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

  async function createHeaders(payload: HeadersCredentialPayload) {
    await runChange('create-headers', async () => {
      const entry = await api.createAccess(payload)
      setHeadersOpen(false)
      setCredentialNotice({
        id: entry.id,
        summary: `已登记「${entry.name}」（${entry.header_count ?? payload.material.headers.length} 个 Header）。值只保存在凭据材料里，列表与审计不会回显。`,
      })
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
      subtitle="接手执行者关联的浏览器，处理扫码、验证码和人工确认；登记多 Header 凭据并查看取用审计。"
      className="@container"
      actions={
        <>
          <Button
            size="sm"
            variant="outline"
            aria-pressed={auditOpen}
            aria-controls="access-audit"
            onClick={() => setAuditOpen(open => !open)}
          >
            <ScrollText className="h-3.5 w-3.5" /> {auditOpen ? '收起取用审计' : '取用审计'}
          </Button>
          <Button
            size="sm"
            variant="outline"
            aria-label="刷新访问与交接"
            onClick={refresh}
            disabled={list.loading || waiting.loading}
          >
            <RefreshCw className={refreshing ? 'h-3.5 w-3.5 motion-safe:animate-spin' : 'h-3.5 w-3.5'} /> 刷新
          </Button>
        </>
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
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" variant="outline" disabled={!!busy} aria-expanded={headersOpen} onClick={prepareHeaders}>
                  <KeyRound className="h-4 w-4" /> 多 Header 凭据
                </Button>
                <Button size="sm" disabled={!!busy} onClick={() => prepare()}>
                  <Plus className="h-4 w-4" /> 连接浏览器
                </Button>
              </div>
            </header>
            <p className="px-1 text-xs leading-relaxed text-ink-2">
              一个现场可包含多个站点和标签页。同一站点的不同账号使用独立浏览器配置文件。多 Header 凭据按 origin 与路径范围发放给执行者，值不回显。
            </p>
            {headersOpen && (
              <div ref={headersForm} tabIndex={-1} className="rounded-xl focus-visible:outline-2 focus-visible:outline-ring">
                <HeadersCredentialForm
                  busy={!!busy}
                  onClose={() => setHeadersOpen(false)}
                  onSave={createHeaders}
                />
              </div>
            )}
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
            {credentialNotice && (
              <p
                role={credentialNotice.error ? 'alert' : 'status'}
                data-testid="access-headers-notice"
                className={credentialNotice.error ? 'saker-break rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive' : 'saker-break rounded-lg bg-success/10 px-3 py-2 text-xs text-ink'}
              >
                {credentialNotice.summary}
              </p>
            )}
            {list.error && <div role="alert"><Callout tone="warning">读取登录材料失败。{list.error}</Callout></div>}
            {list.loading && !list.data ? (
              <SkeletonList count={2} />
            ) : browsers.length === 0 && list.data && !formConfig ? (
              <Panel bodyClassName="p-0">
                <EmptyState icon={FileKey2} title="暂无浏览器现场" description="可连接已有浏览器，也可打开新窗口用于登录。" />
              </Panel>
            ) : null}
            {[{ name: '', rows: browsers }, { name: '登录材料', rows: materials }].map(({ name, rows }) => rows.length > 0 && (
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
                        {entry.kind === 'browser'
                          ? <Monitor className="mt-0.5 h-4 w-4 shrink-0 text-ink-3" />
                          : entry.kind === 'headers'
                            ? <KeyRound className="mt-0.5 h-4 w-4 shrink-0 text-ink-3" />
                            : <FileKey2 className="mt-0.5 h-4 w-4 shrink-0 text-ink-3" />}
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
                    {(entry.url || entry.origin) && (
                      <p className="saker-break mb-2 font-mono text-[11px] text-ink-2">
                        {entry.kind === 'headers' ? '来源 ' : ''}{entry.url || entry.origin}
                      </p>
                    )}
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
                    ) : entry.kind === 'headers' ? (
                      <HeadersEntryMeta entry={entry} />
                    ) : (
                      <div className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
                        <Badge size="sm" variant="muted">{accessKindLabel(entry.kind)}</Badge>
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

        {auditOpen && <AccessAuditPanel entries={entries} audit={audit} />}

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

function HeadersEntryMeta({ entry }: { entry: AccessEntry }) {
  return (
    <div className="space-y-1.5" data-testid={`access-headers-${entry.id}`}>
      <div className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
        <Badge size="sm" variant="info">{accessKindLabel(entry.kind)}</Badge>
        <span className="saker-break">{accessHeaderSummary(entry)}</span>
        <span className="font-mono text-[11px] text-ink-3" title={entry.material_sha256}>{accessMaterialVersionLabel(entry.material_sha256)}</span>
        <span className="saker-nums text-ink-3">{fmtTime(entry.created_at)}</span>
      </div>
      <p className="saker-break text-xs leading-relaxed text-ink-3">
        值不回显。执行者需按允许的 origin 与路径，通过 <code className="font-mono">POST /api/access/{entry.id}/use</code> 声明 <code className="font-mono">target_url</code> 取用；每次发放与拒绝都会写入取用审计，审计不含 Header 值。
      </p>
    </div>
  )
}

function AccessAuditPanel({ entries, audit }: {
  entries: AccessEntry[]
  audit: AsyncState<AccessAuditRecord[] | undefined>
}) {
  const nameByID = new Map(entries.map(entry => [entry.id, entry.name]))
  const rows = (audit.data ?? []).slice().reverse()
  const eventTone = (event: string) => event === 'use_denied' ? 'warning' : event === 'access_deleted' ? 'muted' : 'success'
  return (
    <Panel
      id="access-audit"
      data-testid="access-audit"
      title={
        <span className="flex items-center gap-2">
          <ScrollText className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
          凭据取用审计
        </span>
      }
      extra={
        <>
          <span className="font-mono saker-nums text-[11px] text-ink-3">{rows.length} 条</span>
          <Button size="xs" variant="ghost" onClick={() => audit.reload()} disabled={audit.loading || audit.refreshing}>
            <RefreshCw className={`h-3.5 w-3.5 ${audit.loading || audit.refreshing ? 'motion-safe:animate-spin' : ''}`} /> 刷新审计
          </Button>
        </>
      }
    >
      <div className="space-y-2">
        <p className="text-xs leading-relaxed text-ink-2">
          记录本项目的多 Header 凭据取用、拒绝与删除：含执行者、运行/意图/代次、目标 origin 与路径、共享策略和拒绝原因；不含 Header 值或查询参数。按时间倒序显示。
        </p>
        {audit.loading && !audit.data ? (
          <SkeletonList count={2} />
        ) : audit.error && !audit.data ? (
          <div role="alert"><Callout tone="warning">读取取用审计失败：<span className="saker-break">{audit.error}</span>。这不等于没有取用记录。</Callout></div>
        ) : rows.length === 0 ? (
          <EmptyState compact icon={ShieldCheck} title="还没有取用审计" description="多 Header 凭据被发放、拒绝或删除后，记录会出现在这里。" />
        ) : (
          <>
            {audit.error && (
              <div role="alert"><Callout tone="warning">刷新取用审计失败，显示上次读到的记录：{audit.error}</Callout></div>
            )}
            <ul role="list" aria-label="凭据取用审计记录" className="divide-y divide-hairline/70">
              {rows.map((record, index) => {
                const name = nameByID.get(record.access_id)
                return (
                  <li key={`${record.use_id ?? record.event}-${record.at}-${index}`} className="space-y-1 py-2 first:pt-0 last:pb-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge size="sm" variant={eventTone(record.event)}>{accessAuditEventLabel(record.event)}</Badge>
                      <span className="saker-break text-[12.5px] font-medium text-ink">{name || '已删除或不可见的凭据'}</span>
                      <span className="saker-break font-mono text-[11px] text-ink-3">{record.access_id}</span>
                      <span className="saker-nums ml-auto text-xs text-ink-3">{fmtTime(record.at)}</span>
                    </div>
                    {(record.participant_id || record.intent_id || record.run_id || record.generation) && (
                      <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-ink-2">
                        {record.participant_id && <span className="saker-break">执行者 <code className="font-mono">{record.participant_id}</code></span>}
                        {record.intent_id && <span className="saker-break">意图 <code className="font-mono">{record.intent_id}</code></span>}
                        {record.run_id && (
                          <span className="saker-break">
                            运行 <code className="font-mono">{record.run_id}</code>
                            {record.generation ? ` · 第 ${record.generation} 代` : ''}
                          </span>
                        )}
                      </div>
                    )}
                    <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-ink-2">
                      {(record.target_origin || record.target_path) && (
                        <span className="saker-break">目标 <span className="font-mono">{accessAuditTarget(record)}</span></span>
                      )}
                      {record.purpose && <span className="saker-break">目的 {record.purpose}</span>}
                      {record.sharing && <span>共享 {accessSharingModeLabel(record.sharing)}</span>}
                      {record.material_sha256 && (
                        <span className="font-mono text-[11px] text-ink-3" title={record.material_sha256}>
                          版本 {accessMaterialVersionLabel(record.material_sha256)}
                        </span>
                      )}
                      {record.deleted_by && <span>删除者 {record.deleted_by}</span>}
                      {record.reason && <span className="saker-break font-medium text-warning">拒绝原因 {record.reason}</span>}
                    </div>
                  </li>
                )
              })}
            </ul>
          </>
        )}
      </div>
    </Panel>
  )
}

const SHARING_MODE_HINT: Record<HeaderSharingMode, string> = {
  project: '本项目当前运行的执行者都可以按 origin 与路径范围取用。',
  intents: '只有列出的意图执行者可以取用；其它意图的取用会被拒绝并记入审计。',
  operator: '仅操作员持有，执行者无法取用；执行者的取用会被拒绝并记入审计。',
}

function HeadersCredentialForm({ busy, onClose, onSave }: {
  busy: boolean
  onClose: () => void
  onSave: (payload: HeadersCredentialPayload) => Promise<void>
}) {
  const [draft, setDraft] = useState<HeadersCredentialDraft>(() => emptyHeadersCredentialDraft())
  const [problems, setProblems] = useState<HeaderCredentialProblem[]>([])
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [revealValues, setRevealValues] = useState(false)
  const disabled = busy || submitting
  const filledHeaders = draft.headers.filter(row => row.name.trim() !== '' || row.value !== '').length

  function patchDraft(change: Partial<HeadersCredentialDraft>) {
    setProblems([])
    setError('')
    setDraft(current => ({ ...current, ...change }))
  }

  function updateHeader(index: number, change: Partial<AccessHeaderRow>) {
    setProblems([])
    setError('')
    setDraft(current => ({
      ...current,
      headers: current.headers.map((row, currentIndex) => currentIndex === index ? { ...row, ...change } : row),
    }))
  }

  function appendHeader() {
    setProblems([])
    setError('')
    setDraft(current => ({ ...current, headers: addHeaderRow(current.headers) }))
  }

  function deleteHeader(index: number) {
    setProblems([])
    setError('')
    setDraft(current => ({ ...current, headers: removeHeaderRow(current.headers, index) }))
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (disabled) return
    setError('')
    const built = buildHeadersCredential(draft)
    if (!built.ok) {
      setProblems(built.problems)
      return
    }
    setProblems([])
    setSubmitting(true)
    try {
      await onSave(built.payload)
    } catch (e) {
      setError(errorText(e))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Panel
      title={
        <span className="flex items-center gap-2">
          <KeyRound className="h-4 w-4 text-ink-3" aria-hidden="true" />
          登记多 Header 凭据
        </span>
      }
      bodyClassName="space-y-3"
      data-testid="access-headers-form"
    >
      <p className="text-xs leading-relaxed text-ink-2">
        材料按 <code className="font-mono">schema_version: 1</code> 保存有序的 Header 列表。值只保存在凭据材料里，创建后列表、审计和日志只显示 Header 数量与材料摘要，不回显值。
      </p>
      <form onSubmit={submit} noValidate aria-label="登记多 Header 凭据" className="space-y-4">
        <fieldset disabled={disabled} className="min-w-0 space-y-4">
          <div className="grid min-w-0 gap-3 @md:grid-cols-2">
            <Field label="条目名称（可选）" hint="留空时使用 origin 主机名；最多 100 字。">
              <Input
                aria-label="多 Header 凭据名称"
                maxLength={100}
                value={draft.name}
                onChange={e => patchDraft({ name: e.target.value })}
                placeholder="例如 订单后台 API"
                autoComplete="off"
              />
            </Field>
            <Field label="Origin" hint="只填 scheme://host[:port]；路径范围在下方填写，不能带查询、片段或内嵌凭据。">
              <Input
                aria-label="多 Header 凭据 origin"
                type="url"
                value={draft.origin}
                onChange={e => patchDraft({ origin: e.target.value })}
                placeholder="https://app.example"
                className="font-mono text-[12px]"
                inputMode="url"
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
              />
            </Field>
          </div>
          <Field label="路径范围 path_prefixes" hint="每行一个或用逗号分隔；留空表示该 origin 下全部路径。必须以 / 开头，不能带查询、片段或反斜杠。">
            <Textarea
              aria-label="多 Header 凭据路径范围"
              rows={2}
              value={draft.pathPrefixes}
              onChange={e => patchDraft({ pathPrefixes: e.target.value })}
              placeholder={"/api/\n/admin/"}
              className="font-mono text-[12px]"
              spellCheck={false}
            />
          </Field>
          <div className="space-y-1.5">
            <span className="block text-[12px] font-medium leading-4 text-ink-2">共享模式 sharing</span>
            <ToggleGroup
              ariaLabel="多 Header 凭据共享模式"
              className="grid grid-cols-3"
              disabled={disabled}
              value={draft.sharing}
              onValueChange={value => patchDraft({ sharing: value as HeaderSharingMode })}
            >
              <ToggleGroupItem value="project" className="px-1.5">本项目执行者</ToggleGroupItem>
              <ToggleGroupItem value="intents" className="px-1.5">指定意图</ToggleGroupItem>
              <ToggleGroupItem value="operator" className="px-1.5">仅操作员</ToggleGroupItem>
            </ToggleGroup>
            <span className="block text-[11px] leading-4 text-ink-3">{SHARING_MODE_HINT[draft.sharing]}</span>
          </div>
          {draft.sharing === 'intents' && (
            <Field label="共享意图 ID" hint="每行一个或用逗号分隔；必须是本项目已有意图，服务端会校验意图是否存在。">
              <Textarea
                aria-label="多 Header 凭据共享意图"
                rows={2}
                value={draft.intents}
                onChange={e => patchDraft({ intents: e.target.value })}
                placeholder="in_xxxxxxxx"
                className="font-mono text-[12px]"
                spellCheck={false}
              />
            </Field>
          )}
          <fieldset className="min-w-0 space-y-2">
            <legend className="text-[12px] font-medium leading-4 text-ink-2">Header 列表</legend>
            <p className="text-[11px] leading-4 text-ink-3">
              按从上到下的顺序发送；同名 Header 保留多值，不合并。名称必填、值可以为空；传输层受控字段（Host、Content-Length、Connection 等）不能存入。
            </p>
            <div className="space-y-2">
              {draft.headers.map((row, index) => (
                <div
                  key={index}
                  role="group"
                  aria-label={`第 ${index + 1} 个 Header`}
                  className="grid grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)_auto] items-center gap-2"
                >
                  <Input
                    aria-label={`第 ${index + 1} 个 Header 名称`}
                    value={row.name}
                    onChange={e => updateHeader(index, { name: e.target.value })}
                    placeholder="Authorization"
                    className="font-mono text-[12px]"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                  />
                  <Input
                    aria-label={`第 ${index + 1} 个 Header 值`}
                    type={revealValues ? 'text' : 'password'}
                    value={row.value}
                    onChange={e => updateHeader(index, { value: e.target.value })}
                    placeholder="值（不回显）"
                    className="font-mono text-[12px]"
                    autoComplete="new-password"
                    autoCapitalize="none"
                    spellCheck={false}
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    className="text-ink-3 hover:bg-destructive/10 hover:text-destructive"
                    aria-label={`删除第 ${index + 1} 个 Header`}
                    title={draft.headers.length <= 1 ? '至少保留一行；可以清空内容' : '删除这行 Header'}
                    disabled={disabled || draft.headers.length <= 1}
                    onClick={() => deleteHeader(index)}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button type="button" size="sm" variant="outline" disabled={disabled || draft.headers.length >= MAX_HEADER_COUNT} onClick={appendHeader}>
                <Plus className="h-3.5 w-3.5" /> 添加 Header
              </Button>
              <Button type="button" size="xs" variant="ghost" aria-pressed={revealValues} disabled={disabled} onClick={() => setRevealValues(value => !value)}>
                {revealValues ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                {revealValues ? '隐藏 Header 值' : '显示 Header 值'}
              </Button>
              <span className="saker-nums text-[11px] text-ink-3">已填写 {filledHeaders} / {MAX_HEADER_COUNT} 个 Header</span>
            </div>
          </fieldset>
        </fieldset>
        {problems.length > 0 && (
          <div role="alert">
            <Callout tone="destructive">
              <div className="space-y-1">
                <p className="text-xs font-medium">还不能登记：</p>
                <ul className="list-disc space-y-0.5 pl-4 text-xs leading-relaxed">
                  {problems.map((problem, index) => <li key={`${problem.field}-${index}`}>{problem.message}</li>)}
                </ul>
              </div>
            </Callout>
          </div>
        )}
        {error && <div role="alert"><Callout tone="destructive">{error}</Callout></div>}
        <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-3">
          <Button type="submit" size="sm" disabled={disabled}>
            {submitting && <Loader2 className="h-4 w-4 motion-safe:animate-spin" />}
            {submitting ? '正在登记…' : '登记多 Header 凭据'}
          </Button>
          <Button type="button" size="sm" variant="ghost" disabled={disabled} onClick={onClose}>取消</Button>
        </div>
      </form>
    </Panel>
  )
}
