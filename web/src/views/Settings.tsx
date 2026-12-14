import { errorText } from '@/lib/error-text'
import { useCallback, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from 'react'
import { Cable, Check, Eye, EyeOff, FolderCog, KeyRound, TriangleAlert } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, Input, Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue, Skeleton, Spinner, Textarea } from '@cyber/ui'
import { Pagination } from '@/components/Pagination'
import { Page, Panel } from '@/components/Page'
import { GuardrailPolicyCard } from '@/components/GuardrailPolicyCard'
import { ProjectSettingsCard } from '@/components/ProjectSettingsCard'
import { ApiError, api } from '@/lib/api'
import { useLoad, usePoll, type AsyncState } from '@/lib/hooks'
import {
  checkProbeSummary,
  concurrencyProblem,
  connectionBadInputProblem,
  connectionNumberHint,
  connectionProblems,
  mcpServersDraftText,
  modelCatalogSummary,
  parseMCPServersDraft,
  retentionBytesFromDraft,
  retentionDraft,
  retentionProblem,
  retentionStatusText,
  searchKeyStatus,
  settingsApplyNotice,
  settingsModelPayload,
  TRAFFIC_RETENTION_MAX_MIB,
  TRAFFIC_RETENTION_MIN_MIB,
  type ConnectionNumberField,
} from '@/lib/settings'
import type { EgressStatus, ModelsCatalog, RuntimeSettings, SettingsCheck, SettingsView } from '@/lib/types'

const SETTINGS_TABS = [
  { id: 'model', label: '模型连接', icon: Cable },
  { id: 'projects', label: '项目设置', icon: FolderCog },
] as const

/**
 * Vendor aliases the harness resolves to the OpenAI wire protocol with their own
 * default endpoint (agent/provider/protocol.go). They are not protocols: the
 * alias only names a default base_url, so the interface address above still
 * wins when it is filled in.
 */
const MODEL_VENDOR_PRESETS = [
  { value: 'deepseek', label: 'DeepSeek' },
  { value: 'moonshot', label: 'Moonshot / Kimi' },
  { value: 'glm', label: '智谱 GLM' },
  { value: 'qwen', label: '通义千问' },
  { value: 'openrouter', label: 'OpenRouter' },
  { value: 'groq', label: 'Groq' },
  { value: 'xai', label: 'xAI Grok' },
  { value: 'mistral', label: 'Mistral' },
  { value: 'together', label: 'Together' },
  { value: 'siliconflow', label: '硅基流动' },
  { value: 'ollama', label: '本地 Ollama' },
] as const

const MODEL_PROTOCOLS = ['openai', 'anthropic']
const MODEL_PROVIDER_VALUES = new Set<string>([...MODEL_PROTOCOLS, ...MODEL_VENDOR_PRESETS.map((preset) => preset.value)])
// A saved empty provider means "let the harness infer the protocol from the
// base URL" (agent/provider: InferFromBaseURL). Radix cannot hold an empty item
// value, so the select carries this sentinel and maps it back to "".
const MODEL_PROVIDER_AUTO = '__auto__'

type SettingsTab = (typeof SETTINGS_TABS)[number]['id']

export function SettingsPage() {
 const settings = useLoad(api.settings, [])
 const index = useLoad(api.projectIndex, [])
 const runtime = useLoad(api.runtimeSettings, [])
 const [tab, setTab] = useState<SettingsTab>('model')
 const [projectQuery, setProjectQuery] = useState('')
 const query = projectQuery.trim().toLowerCase()
 const matches = new Set(index.data?.projects
  .filter(p => !query || [p.name, p.id].some(value => value.toLowerCase().includes(query)))
  .map(p => p.id))
 const [dirtyProjects, setDirtyProjects] = useState<Set<string>>(new Set())
 const onDirty = useCallback((id: string, dirty: boolean) => {
  setDirtyProjects(current => {
   if (current.has(id) === dirty) return current
   const next = new Set(current)
   if (dirty) next.add(id)
   else next.delete(id)
   return next
  })
 }, [])
 const hasProjectDrafts = dirtyProjects.size > 0
 useEffect(() => {
  if (!hasProjectDrafts) return
  const prevent = (event: BeforeUnloadEvent) => {
   event.preventDefault()
   event.returnValue = ''
  }
  window.addEventListener('beforeunload', prevent)
  return () => window.removeEventListener('beforeunload', prevent)
 }, [hasProjectDrafts])
 return <Page title="设置" subtitle="管理模型网关、扩展工具和各项目的运行参数。">
  <div className="saker-settings @container mx-auto w-full max-w-[104rem] space-y-6">
   <div className="saker-settings-bar flex flex-wrap items-center justify-between gap-2">
    <SettingsTabs tab={tab} onTab={setTab} />
    {tab === 'projects' && index.data && index.data.projects.length > 0 && (
     <div className="flex w-full items-center gap-3 sm:w-auto">
      <span role="status" className="saker-nums shrink-0 text-caption text-ink-2">
       {matches.size} / {index.data.projects.length} 项目{dirtyProjects.size > 0 && ` · ${dirtyProjects.size} 个未保存`}
      </span>
      <Input className="min-w-0 flex-1 sm:w-60 sm:flex-none" type="search" aria-label="筛选项目设置"
       placeholder="搜索名称或 ID" value={projectQuery} onChange={event => setProjectQuery(event.target.value)} />
     </div>
    )}
   </div>
   <div role="tabpanel" id="settings-panel-model" aria-labelledby="settings-tab-model" hidden={tab !== 'model'} className="space-y-7">
    <section aria-label="模型与扩展" className="space-y-3">
     <h2 className="text-h4 font-semibold text-ink">模型与扩展</h2>
     {/* Full-width connection card: pairing it beside the taller extension and
         gateway cards left a dead column under the model form. */}
     <ModelConnection settings={settings} />
     <div className={settings.data?.gateway ? 'grid items-start gap-4 @min-[70rem]:grid-cols-2' : 'grid gap-4'}>
      <ExtensionsPanel settings={settings} />
      {settings.data?.gateway && <GatewayPanel settings={settings} />}
     </div>
     <EgressStatusPanel />
    </section>
    <section aria-label="运行默认值" className="space-y-3">
     <h2 className="text-h4 font-semibold text-ink">运行默认值</h2>
     <div className="grid items-start gap-4 @min-[58rem]:grid-cols-2">
      <RuntimeConcurrencyPanel runtime={runtime} />
      <TrafficRetentionPanel settings={settings} />
      {settings.data?.guardrail && <GuardrailPolicyCard
       guardrail={settings.data.guardrail}
       onSaved={settings.data.guardrail_editable ? settings.setData : undefined}
      />}
     </div>
    </section>
   </div>
   <div role="tabpanel" id="settings-panel-projects" aria-labelledby="settings-tab-projects" hidden={tab !== 'projects'} className="space-y-4">
    {index.error && <Callout tone="destructive">{index.error}</Callout>}
    {index.loading && !index.data && <Skeleton className="h-36 w-full rounded-xl" />}
    {index.data && index.data.projects.length === 0 && <EmptyState title="暂无项目" description="创建项目后，可在这里调整它的运行参数。" />}
    {index.data && (
     <div className="grid items-start gap-4 @min-[70rem]:grid-cols-2">
      {query && !matches.size && index.data.projects.length > 0 && <EmptyState title="没有匹配的项目"
       action={<Button variant="outline" size="sm" onClick={() => setProjectQuery('')}>清空筛选</Button>} />}
      {/* Filter by visibility so an unsaved card never loses its local draft. */}
      {index.data.projects.map(project => <div key={project.id} hidden={!matches.has(project.id)} className="min-w-0">
       <ProjectSettingsCard project={project} defaults={index.data!} onSaved={index.reload} onDirty={onDirty} />
      </div>)}
     </div>
    )}
   </div>
  </div>
 </Page>
}

/**
 * 工具 API 网关: the scan node's in-process bindings from its own tools to
 * external APIs (`gateway.<instance>` + `cyberhub.proxy`).
 *
 * It is edited as YAML because the harness owns the service schemas and every
 * instance differs (base_url/key, office url/refresh/strategy, shodan-idb
 * enabled only). A row editor would still serialise back to the same shape.
 * The secret semantics are the server's: key/url/proxy read back as "***" and a
 * save keeps the stored value. The scan reads this section at process start, so
 * a changed save reports the restart instead of claiming it is already live.
 */
function GatewayPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const gateway = settings.data?.gateway
 const editable = !!gateway?.editable
 const baseline = useRef<string>()
 const [draft,setDraft] = useState('')
 const [busy,setBusy] = useState(false)
 const [error,setError] = useState('')
 const [apply,setApply] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
 const lock = useRef(false)
 const uid = useId()
 const docID = `${uid}-gateway`
 const hintID = `${uid}-gateway-hint`
 const errorID = `${uid}-gateway-error`
 useEffect(()=>{
  if(!gateway) return
  const next = gateway.document ?? ''
  const old = baseline.current
  baseline.current = next
  setDraft(current => (old === undefined || current === old) ? next : current)
 },[gateway])
 const dirty = baseline.current !== undefined && draft !== baseline.current
 useEffect(()=>{if(!dirty)return; const prevent=(e:BeforeUnloadEvent)=>{e.preventDefault();e.returnValue=''}; window.addEventListener('beforeunload',prevent); return()=>window.removeEventListener('beforeunload',prevent)},[dirty])
 function acceptSaved(next: SettingsView) {
  settings.setData(next)
  const saved = next.gateway?.document ?? ''
  baseline.current = saved
  setDraft(saved)
 }
 async function save(){
  if(lock.current || !dirty || !editable) return
  lock.current=true;setBusy(true);setError('');setApply(null)
  try{
   const next = await api.saveGateway({ document: draft })
   acceptSaved(next)
   setApply(settingsApplyNotice(next) ?? { tone: 'info', text: '配置与已保存内容一致。' })
  }catch(e){
   const message = errorText(e)
   if (e instanceof ApiError && e.code === 'settings_saved_apply_failed' &&
       e.body && typeof e.body === 'object' && 'settings' in e.body) {
    acceptSaved(e.body.settings as SettingsView)
    setApply({ tone: 'warning', text: message })
   } else {
    setError(message)
   }
  }finally{
   lock.current=false;setBusy(false)
  }
 }
 return <Panel
  title="工具 API 网关"
  extra={<Badge variant="outline" size="sm">{editable ? '已保存配置 · 可编辑' : '已保存配置 · 只读'}</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="gateway-settings"
 >
  <p className="text-body text-ink-2">
   外部 API 的进程内绑定：按实例名配置测绘源、搜索与代理的上游地址、kind 和凭据，<code className="rounded bg-surface-2 px-1 font-mono text-caption">cyberhub.proxy</code> 选择代理实例或填写代理 URL。
  </p>
  {gateway?.reason ? <Callout tone="warning">{gateway.reason}</Callout> : (
   <dl className="grid grid-cols-1 gap-3 text-[12px] sm:grid-cols-2">
    <div>
     <dt className="text-ink-3">网关实例</dt>
     <dd className="text-ink-2">{!gateway || gateway.instances === 0 ? '未配置' : `${gateway.instances} 个实例，${gateway.enabled} 个启用`}</dd>
    </div>
    <div>
     <dt className="text-ink-3">Cyberhub 代理（工具出站）</dt>
     <dd className="text-ink-2">{gateway?.proxy_configured ? '已配置' : '未指定'}</dd>
    </div>
   </dl>
  )}
  {editable ? (
   <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="space-y-3">
    <div className="block space-y-1.5">
     <label htmlFor={docID} className="block text-[12px] font-medium leading-4 text-ink-2">gateway 与 cyberhub.proxy（YAML）</label>
     <Textarea
      id={docID}
      aria-label="工具 API 网关配置"
      aria-describedby={[hintID, error ? errorID : ''].filter(Boolean).join(' ')}
      aria-invalid={error ? true : undefined}
      data-user-invalid={error ? 'true' : undefined}
      rows={10}
      spellCheck={false}
      autoComplete="off"
      className="font-mono text-caption"
      value={draft}
      onChange={(e) => { setDraft(e.target.value); setError('') }}
      placeholder={'gateway:\n  fofa:\n    base_url: https://gateway.example/fofa\n    key: "***"\ncyberhub:\n  proxy: office'}
     />
     {error ? (
      <span id={errorID} className="flex items-start gap-1 text-xs leading-4 text-destructive">
       <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
       <span className="saker-break">{error}</span>
      </span>
     ) : (
      <span id={hintID} className="block text-xs leading-4 text-ink-3">
       只接受 gateway 与 cyberhub.proxy 两段。key、url、proxy 读回为 ***，保存时保留已保存的值；删除整行即清除。保存前由执行节点做离线校验；有变更时会重启本机宿主并结束其当前会话。
      </span>
     )}
    </div>
    <div className="saker-settings-actions flex flex-wrap items-center gap-2">
     <Button type="button" onClick={() => void save()} disabled={busy || !dirty} aria-busy={busy}>
      {busy && <Spinner size="sm" />}
      保存并应用网关配置
     </Button>
     {dirty && <span className="text-caption text-ink-3">有未保存的修改</span>}
    </div>
   </form>
  ) : <p className="text-xs text-ink-3">配置由操作员直接写在 cyber.yaml。</p>}
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {settings.error && <Callout tone="destructive">读取设置失败：{settings.error}</Callout>}
  </div>
 </Panel>
}

/**
 * 出口状态: the saved tool egress plus one probe through a throwaway scan
 * process. It answers the operator's question ("can this machine still get out
 * through this egress?") without touching the running host: a settings read must
 * not depend on run state, and the node has no "test the current egress" command.
 *
 * The probe is a measurement, not a verdict about the target: a red light means
 * this machine cannot reach the probe target through the saved egress. A check
 * that cannot run (`probe_error`) is reported separately, never as red.
 */
function EgressStatusPanel() {
  const status = usePoll(() => api.egress('cached'), 30_000, [])
  const [probing, setProbing] = useState(false)
  const [error, setError] = useState('')
  const probedOnMount = useRef(false)
  const data: EgressStatus | undefined = status.data
  const probe = data?.probe
  const mode = !data ? '读取中…'
    : data.mode === 'direct' ? '直连 · 本机网络'
    : data.mode === 'single' ? `单节点 · ${data.egress || '未指定'}`
    : data.mode === 'subscription' ? `订阅 · ${data.egress || '未指定实例'}`
    : '未知'
  const failed = !!(probe && !probe.ok)
  // A check that could not run is not a verdict about the network: it gets a
  // warning, while a measured failure is the only destructive state. A saved
  // shape the scan refuses has its own warning line below.
  const tone: 'success' | 'destructive' | 'warning' | 'info' =
    data?.probe_error ? 'warning' : failed ? 'destructive' : probe?.ok ? 'success' : 'info'
  const summary = !data ? '正在读取出口配置'
    : data.probe_error ? `检测无法运行：${data.probe_error}`
    : !probe ? '尚未检测'
    : probe.ok ? `通 · HTTP ${probe.http_code} · ${probe.duration_ms}ms`
    : `不通 · ${probe.error || `HTTP ${probe.http_code}`}`
  async function probeNow() {
    if (probing) return
    setProbing(true)
    setError('')
    try {
      status.setData(await api.egress('probe'))
    } catch (e) {
      setError(errorText(e))
    } finally {
      setProbing(false)
    }
  }
  // One measure when the operator opens settings, then cache-only reads: the
  // page must not turn a 30-second poll into continuous outbound traffic.
  useEffect(() => {
    if (probedOnMount.current) return
    probedOnMount.current = true
    void probeNow()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  return <Panel
    title="出口状态"
    extra={<Badge variant="outline" size="sm">操作员视图</Badge>}
    bodyClassName="@container space-y-3"
    data-testid="egress-status"
  >
    <dl className="grid grid-cols-1 gap-2 text-[12px] sm:grid-cols-2">
      <div>
        <dt className="text-ink-3">当前出口</dt>
        <dd className="saker-break text-ink-2">{mode}</dd>
      </div>
      <div>
        <dt className="text-ink-3">流量捕获</dt>
        <dd className="text-ink-2">{data ? (data.capture ? '开启（HTTPS 解密后记录）' : '关闭（纯路由，不解密）') : '—'}</dd>
      </div>
    </dl>
    {data?.invalid && <Callout tone="warning">{data.invalid}</Callout>}
    <Callout tone={tone}>{summary}</Callout>
    {probe && <p className="text-caption text-ink-3">最近检测 {new Date(probe.at).toLocaleString()} · 目标 {probe.target}</p>}
    {error && <Callout tone="destructive">检测请求失败：{error}</Callout>}
    <div className="flex flex-wrap items-center gap-2">
      <Button
        size="sm"
        variant="outline"
        onClick={() => void probeNow()}
        disabled={probing || Boolean(data?.refused)}
        aria-busy={probing}
        title={data?.refused ? '配置会被 scan 拒绝：先修正上方问题再检测' : '按当前配置启动一次临时 scan 并发起真实外连'}
      >
        {probing ? <Spinner /> : null}检测
      </Button>
      <span className="text-caption text-ink-3">
        打开本页时检测一次；之后只取回上次结果，不会自动重探。点「检测」才会再发一次真实外连（默认 {probe?.target ?? 'https://example.com/'}）。
      </span>
    </div>
  </Panel>
}

/**
 * Two tabs, one keyboard stop: the standard tablist roving-tabindex pattern.
 * The panels stay in the DOM (`hidden` removes them from the tab order and the
 * accessibility tree), so switching never refetches and a half-written form is
 * not unmounted. Arrow keys move and activate, Home/End jump to the ends.
 */
function SettingsTabs({ tab, onTab }: { tab: SettingsTab; onTab: (tab: SettingsTab) => void }) {
 const buttons = useRef<(HTMLButtonElement | null)[]>([])
 function select(index: number) {
  const next = ((index % SETTINGS_TABS.length) + SETTINGS_TABS.length) % SETTINGS_TABS.length
  onTab(SETTINGS_TABS[next].id)
  buttons.current[next]?.focus()
 }
 function onKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
  const current = SETTINGS_TABS.findIndex((item) => item.id === tab)
  switch (event.key) {
   case 'ArrowRight': event.preventDefault(); select(current + 1); break
   case 'ArrowLeft': event.preventDefault(); select(current - 1); break
   case 'Home': event.preventDefault(); select(0); break
   case 'End': event.preventDefault(); select(SETTINGS_TABS.length - 1); break
   default: break
  }
 }
 return <div role="tablist" aria-label="设置分栏" onKeyDown={onKeyDown} className="saker-settings-tabs inline-flex max-w-full gap-1 rounded-xl border border-hairline bg-surface-2/60 p-1">
  {SETTINGS_TABS.map(({ icon: Icon, ...item }, index) => (
   <Button
    key={item.id}
    ref={(node) => { buttons.current[index] = node }}
    role="tab"
    id={`settings-tab-${item.id}`}
    aria-selected={tab === item.id}
    aria-controls={`settings-panel-${item.id}`}
    tabIndex={tab === item.id ? 0 : -1}
    variant="ghost"
    className="min-w-0 gap-2 px-3.5"
    onClick={() => onTab(item.id)}
   ><Icon className="size-4 shrink-0" aria-hidden="true" />{item.label}</Button>
  ))}
 </div>
}

/**
 * The <Field> from web/packages/ui is a label wrapper with an implicit association; these
 * settings fields need explicit for/id plus hint and error ids so the control's
 * `aria-describedby` can point at the hint and only at the error while it is
 * shown. Same type ramp and spacing as Field, so the panel keeps its look.
 */
function SettingsField({ id, label, hint, hintID, error, errorID, children }: {
 id: string
 label: ReactNode
 hint?: ReactNode
 hintID?: string
 error?: ReactNode
 errorID?: string
 children: ReactNode
}) {
 return <div className="block space-y-1.5">
  <label htmlFor={id} className="block text-ui font-medium text-ink-2">{label}</label>
  {children}
  {error ? (
   <span id={errorID} className="flex items-start gap-1 text-xs leading-4 text-destructive">
    <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
    <span>{error}</span>
   </span>
  ) : hint ? <span id={hintID} className="block text-xs leading-4 text-ink-3">{hint}</span> : null}
 </div>
}

type ConnectionDraft = {base_url:string; api_key:string; model:string; provider:string; context_window:string; max_tokens:string}
function connectionDraft(value: SettingsView): ConnectionDraft {
 return {base_url:value.base_url||'', api_key:'', model:value.model||'', provider:value.provider ?? '', context_window:value.context_window ? String(value.context_window) : '', max_tokens:value.max_tokens ? String(value.max_tokens) : ''}
}
// A catalogue and an inference may finish in either order. Invalidating a
// request also ignores replies from transports that finished before abort().
function useModelRequest<T>() {
 const pending = useRef<AbortController>()
 const [state, setState] = useState<{loading?: boolean; data?: T; error?: string}>({})
 useEffect(() => () => pending.current?.abort(), [])
 function reset() {
  pending.current?.abort()
  pending.current = undefined
  setState({})
 }
 async function run(load: (signal: AbortSignal) => Promise<T>) {
  if (pending.current) return
  const request = new AbortController()
  pending.current = request
  setState({ loading: true })
  try {
   const data = await load(request.signal)
   if (!request.signal.aborted) setState({ data })
  } catch (e) {
   if (!request.signal.aborted) setState({ error: errorText(e) })
  } finally {
   if (pending.current === request) pending.current = undefined
  }
 }
 return { ...state, reset, run }
}

const MODELS_PER_PAGE = 20

function ModelConnection({settings}:{settings:AsyncState<SettingsView>}) {
 const baseline = useRef<ConnectionDraft>()
 const [draft,setDraft] = useState<ConnectionDraft>({base_url:'',api_key:'',model:'',provider:'openai',context_window:'',max_tokens:''})
 const [saving,setSaving] = useState(false)
 const lock=useRef(false)
 const [error,setError] = useState('')
 const inference = useModelRequest<SettingsCheck>()
 const catalogue = useModelRequest<ModelsCatalog>()
 const [filter, setFilter] = useState('')
 const [offset, setOffset] = useState(0)
 function clearCatalogue() {
  catalogue.reset()
  setFilter('')
  setOffset(0)
 }
 // The save outcome ("online" | "restart" | "saved"), which is not the same as
 // "persisted": MCP/search changes need the scan restart to take effect.
 const [apply,setApply] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
  const [fieldErrors,setFieldErrors] = useState<Partial<Record<ConnectionNumberField,string>>>({})
  // The last change event's validity.badInput per number field. A number input
  // reports text it cannot parse as an empty value, so the draft cannot carry
  // that fact; this flag does (connectionBadInputProblem).
  const badInputFields = useRef<Partial<Record<ConnectionNumberField, boolean>>>({})
  const [revealKey,setRevealKey] = useState(false)
 const uid = useId()
 const id = (name: string) => `${uid}-${name}`
 const contextRef = useRef<HTMLInputElement>(null)
 const maxTokensRef = useRef<HTMLInputElement>(null)
 useEffect(()=>{
  if (!settings.data) return
  const next=connectionDraft(settings.data), old=baseline.current
  if (old && (old.base_url !== next.base_url || old.provider !== next.provider)) {
   clearCatalogue()
   inference.reset()
  } else if (old && old.model !== next.model) {
   inference.reset()
  }
  baseline.current=next
  setDraft(current=>{const merged={...current}; for(const key of Object.keys(next) as (keyof ConnectionDraft)[]) if(!old || current[key]===old[key]) merged[key]=next[key]; return merged})
 },[settings.data])
 const dirty=baseline.current && Object.keys(draft).some(key=>draft[key as keyof ConnectionDraft]!==baseline.current![key as keyof ConnectionDraft])
 useEffect(()=>{if(!dirty)return; const prevent=(e:BeforeUnloadEvent)=>{e.preventDefault();e.returnValue=''}; window.addEventListener('beforeunload',prevent); return()=>window.removeEventListener('beforeunload',prevent)},[dirty])
 const change=(key:keyof ConnectionDraft,value:string,badInput=false)=>{
  setDraft(current=>({...current,[key]:value}))
  // The catalogue belongs to the gateway and the check to one model.
  if (key === 'base_url' || key === 'provider' || key === 'api_key') {
   clearCatalogue()
   inference.reset()
  } else if (key === 'model') {
   inference.reset()
  }
  if(key==='context_window'||key==='max_tokens'){
   badInputFields.current[key]=badInput
   setFieldErrors(current=>{
    // Unparseable text reaches here as an empty value with badInput
    // (connectionBadInputProblem), so the flag says the field is wrong.
    const next={...current}
    if(badInput) next[key]=connectionBadInputProblem(key).message
    else if(key in current) delete next[key]
    return next
   })
  }
 }
 function acceptSaved(next: SettingsView) {
  const saved = connectionDraft(next)
  baseline.current = saved
  badInputFields.current = {}
  setDraft(saved)
  settings.setData(next)
 }
 async function save(){
  if(lock.current || !dirty)return
  // Validate before the request: the API's rule is the same, but the operator
  // needs to be told which field is wrong, and that field takes the focus.
  const problems=connectionProblems(draft)
  // Unparseable text never reaches the draft, so the payload check above would
  // save a cleared field while the box still shows what was typed.
  for(const field of ['context_window','max_tokens'] as const)
   if(badInputFields.current[field]) problems.push(connectionBadInputProblem(field))
  if(problems.length){
   const next: Partial<Record<ConnectionNumberField,string>>={}
   for(const problem of problems) next[problem.field]=problem.message
   setFieldErrors(next); setError('请修正标出的字段后再保存。')
   ;(problems[0].field==='context_window'?contextRef:maxTokensRef).current?.focus()
   return
  }
  inference.reset(); clearCatalogue()
  lock.current=true;setSaving(true);setError('');setApply(null);setFieldErrors({})
  try{
   const body={...draft,context_window:Number(draft.context_window||0),max_tokens:Number(draft.max_tokens||0)}
   if(!Number.isSafeInteger(body.context_window)||!Number.isSafeInteger(body.max_tokens)||body.context_window<0||body.max_tokens<0)throw Error('上下文窗口与输出上限必须是非负整数')
   const next=await api.saveSettings(body)
   acceptSaved(next)
   setApply(settingsApplyNotice(next))
  } catch (e) {
   const message = errorText(e)
   if (e instanceof ApiError && e.code === 'settings_saved_apply_failed' &&
       e.body && typeof e.body === 'object' && 'settings' in e.body) {
    acceptSaved(e.body.settings as SettingsView)
    setApply({ tone: 'warning', text: message })
   } else if (e instanceof ApiError && e.status < 500) {
    setError(message)
   } else {
    // Older servers and interrupted responses may have written to disk before
    // the error reached the browser. Read back the saved value without retrying.
    try {
     settings.setData(await api.settings())
     setError(`应用状态未确认，下方显示服务器当前保存的模型。 ${message}`)
    } catch {
     setError(`未能确认保存结果。 ${message}`)
    }
   }
  } finally {
   lock.current = false
   setSaving(false)
  }
 }
 const {base_url, api_key, model, provider} = draft
 const endpointChanged = base_url.trim() !== settings.data?.base_url
 const canProbe = !saving && !settings.loading && !!base_url.trim() &&
  (!!api_key.trim() || (!endpointChanged && !!settings.data?.api_key_set))
 function listModels() {
  setOffset(0)
  setFilter('')
  void catalogue.run(async signal => {
   const result = await api.models({base_url, api_key, provider, model: ''}, {signal, timeoutMs: 10000})
   return {...result, models: [...new Set(result.models)]}
  })
 }
 function check() {
  if (!canProbe || !model.trim()) return
  if (!catalogue.data && !catalogue.loading) listModels()
  void inference.run(signal => api.checkModel({base_url, api_key, provider, model}, {signal, timeoutMs: 35000}))
 }
 const describedBy = (name: 'base_url'|'model'|'api_key'|'provider') => (name==='api_key' ? id('api-key-hint') : id(`${name}-hint`))
 const numberDescribedBy = (field: ConnectionNumberField) =>
  [id(`${field}-hint`), fieldErrors[field] ? id(`${field}-error`) : ''].filter(Boolean).join(' ')
 const matches = useMemo(() => {
  const query = filter.trim().toLowerCase()
  return catalogue.data?.models.filter(id => id.toLowerCase().includes(query)) ?? []
 }, [filter, catalogue.data])
 const probeSummary = inference.data && checkProbeSummary(inference.data)
 return <Panel title="模型网关" extra={
  settings.data && <Badge variant={settings.data.configured ? 'success' : 'muted'} size="sm">{settings.data.configured ? '已配置' : '未配置'}</Badge>
 } bodyClassName="@container space-y-4">
  <p className="text-body text-ink-2">指挥官、执行者和复核共用此连接。模型路由、回退与密钥轮换由网关管理。</p>
  {settings.error && <Callout tone="destructive">{settings.error}</Callout>}
  {/* The form exists for Enter-to-save and for the field grouping; noValidate
      keeps the custom error text (with field ids and focus routing) in charge. */}
  <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="space-y-4">
   <fieldset disabled={saving || settings.loading} className="grid gap-4 @md:grid-cols-2">
    <SettingsField id={id('base_url')} label="接口地址" hintID={id('base_url-hint')} hint="填写网关 API 的根地址。">
     <Input id={id('base_url')} aria-label="接口地址" aria-describedby={describedBy('base_url')} type="text" inputMode="url" autoComplete="url" spellCheck={false} autoCapitalize="none" enterKeyHint="next" value={draft.base_url} onChange={e=>change('base_url',e.target.value)} placeholder="http://127.0.0.1:4000/v1" />
    </SettingsField>
    <SettingsField id={id('model')} label="模型名称" hintID={id('model-hint')} hint="可先获取模型列表，或手动填写。检测不会保存修改。">
     <Input id={id('model')} aria-label="模型名称" aria-describedby={describedBy('model')} type="text" inputMode="text" autoComplete="off" spellCheck={false} autoCapitalize="none" enterKeyHint="next" value={draft.model} onChange={e=>change('model',e.target.value)} placeholder="网关暴露的模型名称" />
    </SettingsField>
    <SettingsField id={id('api_key')} label="API Key" hintID={id('api-key-hint')} hint={endpointChanged && settings.data?.api_key_set ? '检测新地址需填写密钥。留空直接保存会沿用原密钥。' : settings.data?.api_key_set ? '留空保留已保存的密钥。' : '填写网关提供的 API Key。'}>
     <div className="flex items-center gap-1.5">
      <Input id={id('api_key')} aria-label="API Key" aria-describedby={describedBy('api_key')} type={revealKey?'text':'password'} autoComplete="new-password" spellCheck={false} autoCapitalize="none" enterKeyHint="next" value={draft.api_key} onChange={e=>change('api_key',e.target.value)} />
      <Button type="button" size="icon" variant="outline" className="shrink-0" aria-pressed={revealKey} aria-label={revealKey?'隐藏 API Key':'显示 API Key'} title={revealKey?'隐藏 API Key':'显示 API Key'} onClick={()=>setRevealKey(current=>!current)}>
       {revealKey?<EyeOff className="h-4 w-4" aria-hidden="true" />:<Eye className="h-4 w-4" aria-hidden="true" />}
      </Button>
     </div>
    </SettingsField>
    <SettingsField id={id('provider')} label="模型接口协议" hintID={id('provider-hint')} hint="选「自动」时按接口地址推断（Anthropic 官方或其兼容端点识别为 anthropic，其余按 OpenAI）；厂商预设是 OpenAI 兼容别名，只决定默认地址，实际地址以上面的接口地址为准。">
     <Select value={draft.provider || MODEL_PROVIDER_AUTO} onValueChange={(value) => change('provider', value === MODEL_PROVIDER_AUTO ? '' : value)}>
      <SelectTrigger id={id('provider')} aria-label="模型接口协议" aria-describedby={describedBy('provider')} className="w-full">
       <SelectValue placeholder="选择接口协议" />
      </SelectTrigger>
      <SelectContent>
       <SelectItem value={MODEL_PROVIDER_AUTO}>自动（按接口地址推断）</SelectItem>
       <SelectItem value="openai">openai（Chat Completions）</SelectItem>
       <SelectItem value="anthropic">anthropic（Messages）</SelectItem>
       {/* Radix's SelectLabel throws outside SelectGroup, and a closed
           SelectContent still renders its children into a hidden fragment. */}
       <SelectGroup>
        <SelectLabel>厂商预设（OpenAI 兼容）</SelectLabel>
        {MODEL_VENDOR_PRESETS.map((preset) => (
         <SelectItem key={preset.value} value={preset.value}>{preset.value} · {preset.label}</SelectItem>
        ))}
       </SelectGroup>
       {draft.provider && !MODEL_PROVIDER_VALUES.has(draft.provider) && (
        <SelectItem value={draft.provider}>{draft.provider}（已保存）</SelectItem>
       )}
      </SelectContent>
     </Select>
    </SettingsField>
    <SettingsField id={id('context_window')} label="上下文窗口（可选）" hintID={id('context_window-hint')} hint={connectionNumberHint('context_window')} errorID={id('context_window-error')} error={fieldErrors.context_window}>
     <Input id={id('context_window')} ref={contextRef} aria-label="上下文窗口" aria-describedby={numberDescribedBy('context_window')} aria-invalid={fieldErrors.context_window?true:undefined} data-user-invalid={(fieldErrors.context_window?true:undefined) ? 'true' : undefined} type="number" min={0} step={1} inputMode="numeric" enterKeyHint="next" value={draft.context_window} onChange={e=>change('context_window',e.target.value,e.target.validity.badInput)} />
    </SettingsField>
    <SettingsField id={id('max_tokens')} label="输出上限（可选）" hintID={id('max_tokens-hint')} hint={connectionNumberHint('max_tokens')} errorID={id('max_tokens-error')} error={fieldErrors.max_tokens}>
     <Input id={id('max_tokens')} ref={maxTokensRef} aria-label="输出上限" aria-describedby={numberDescribedBy('max_tokens')} aria-invalid={fieldErrors.max_tokens?true:undefined} data-user-invalid={(fieldErrors.max_tokens?true:undefined) ? 'true' : undefined} type="number" min={0} step={1} inputMode="numeric" enterKeyHint="done" value={draft.max_tokens} onChange={e=>change('max_tokens',e.target.value,e.target.validity.badInput)} />
    </SettingsField>
   </fieldset>
   <button type="submit" tabIndex={-1} aria-hidden="true" className="hidden" />
  </form>
  <div aria-live="polite" className="space-y-2">
   {error && <Callout tone="destructive">{error}</Callout>}
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {inference.error && <Callout tone="destructive">检测连接失败 · {inference.error}</Callout>}
   {catalogue.error && <Callout tone="warning">获取模型列表失败 · {catalogue.error}</Callout>}
   {probeSummary && <Callout tone={probeSummary.tone}><span className="saker-break">{probeSummary.text}</span></Callout>}
  </div>
  {settings.data && (
   <p className="text-caption text-ink-3">已保存的模型 <strong className="saker-break font-mono font-medium text-ink-2">{settings.data.model || '未配置'}</strong></p>
  )}
  <div className="saker-settings-actions flex flex-wrap items-center gap-2">
   <Button onClick={() => void save()} disabled={saving || !dirty} aria-busy={saving}>
    {saving && <Spinner size="sm" />}
    保存并应用
   </Button>
   <Button variant="outline" onClick={listModels} disabled={!canProbe || !!catalogue.loading} aria-busy={!!catalogue.loading}>
    {catalogue.loading && <Spinner size="sm" />}
    {catalogue.loading ? '获取中…' : '获取模型列表'}
   </Button>
   <Button variant="outline" onClick={check} disabled={!canProbe || !!inference.loading || !model.trim()} aria-busy={!!inference.loading}
    title={!model.trim() ? '请先获取列表或填写模型名称' : '使用当前填写的配置检测，不会保存'}>
    {inference.loading && <Spinner size="sm" />}
    {inference.loading ? '检测中…' : '检测连接'}
   </Button>
   {(inference.loading || catalogue.loading) && <Button variant="ghost" onClick={() => {
    if (inference.loading) inference.reset()
    if (catalogue.loading) clearCatalogue()
   }}>取消请求</Button>}
   {dirty && <span className="text-caption text-ink-3">有未保存的修改</span>}
  </div>
  {catalogue.data && catalogue.data.models.length > 0 && (
   <section aria-labelledby={id('catalogue')} className="space-y-2 rounded-lg border border-hairline bg-surface-2/40 p-3">
    <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
     <p id={id('catalogue')} className="text-ui font-medium text-ink">{modelCatalogSummary(catalogue.data)}</p>
     <p className="text-caption text-ink-3">点选填入模型名称，再检测该模型。保存后生效。</p>
    </div>
    {catalogue.data.models.length > MODELS_PER_PAGE && <Input type="search" aria-label="筛选模型" placeholder="按模型名称筛选" value={filter}
     onChange={event => { setFilter(event.target.value); setOffset(0) }} />}
    {matches.length === 0 && <p role="status" className="text-caption text-ink-3">没有匹配的模型</p>}
    <ul key={offset} role="list" className="saker-scroll max-h-48 space-y-1.5 overflow-y-auto p-1">
     {matches.slice(offset, offset + MODELS_PER_PAGE).map(model => (
      <li key={model}>
       <Button
        type="button"
        variant={draft.model === model ? 'soft' : 'outline'}
        aria-pressed={draft.model === model}
        className="h-auto min-h-8 w-full justify-start whitespace-normal px-2.5 py-1.5 text-left font-mono text-caption"
        onClick={() => change('model', model)}
       >
        {draft.model === model && <Check aria-hidden="true" className="size-3.5 shrink-0" />}
        <span className="saker-break">{model}</span>
       </Button>
      </li>
     ))}
    </ul>
    {matches.length > MODELS_PER_PAGE && <Pagination label="模型列表分页"
     previous={offset ? () => setOffset(offset - MODELS_PER_PAGE) : undefined}
     next={offset + MODELS_PER_PAGE < matches.length ? () => setOffset(offset + MODELS_PER_PAGE) : undefined}>
     {offset + 1}–{Math.min(offset + MODELS_PER_PAGE, matches.length)} / {matches.length}
    </Pagination>}
   </section>
  )}
 </Panel>
}

/**
 * 扩展工具: the scan node's product sections (MCP servers, Tavily search keys).
 *
 * They are edited as JSON because the harness shape is nested (command/url,
 * args, env, headers, timeouts) and a row editor would still serialise it. The
 * secret semantics are the server's: env/header values read back as "***" and a
 * save keeps the stored value; a typed Tavily key is write-only (only has_key /
 * count are ever returned). Product sections are read when the scan starts, so
 * a changed save says "needs restart" instead of claiming it is already live.
 */
export function ExtensionsPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const data = settings.data
 const baseline = useRef<string>()
 const [draft,setDraft] = useState('')
 const [touched,setTouched] = useState(false)
 const [searchKey,setSearchKey] = useState('')
 const [revealKey,setRevealKey] = useState(false)
 const [clearKey,setClearKey] = useState(false)
 const [busy,setBusy] = useState(false)
 const [error,setError] = useState('')
 const [warnings,setWarnings] = useState<string[]>([])
 const [apply,setApply] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
 const lock = useRef(false)
 const uid = useId()
 const jsonID = `${uid}-mcp`
 const jsonHintID = `${uid}-mcp-hint`
 const jsonErrorID = `${uid}-mcp-error`
 const keyID = `${uid}-tavily`
 const keyHintID = `${uid}-tavily-hint`
 // Stored (masked) count, not the draft's: it reports what the scan will load.
 const mcpCount = Object.keys(data?.mcp_servers ?? {}).length
 useEffect(()=>{
  if(!data) return
  const next = mcpServersDraftText(data.mcp_servers)
  const old = baseline.current
  baseline.current = next
  setDraft(current => (old === undefined || current === old) ? next : current)
 },[data])
 const dirty = !!data && (touched || (baseline.current !== undefined && draft !== baseline.current) || searchKey.trim() !== '' || clearKey)
 useEffect(()=>{if(!dirty)return; const prevent=(e:BeforeUnloadEvent)=>{e.preventDefault();e.returnValue=''}; window.addEventListener('beforeunload',prevent); return()=>window.removeEventListener('beforeunload',prevent)},[dirty])
 async function save(){
  if(lock.current || !data || !dirty) return
  const parsed = parseMCPServersDraft(draft)
  setWarnings(parsed.warnings)
  if(parsed.error || parsed.value == null){
   setError(parsed.error ?? 'MCP 服务器配置无效')
   setApply(null)
   return
  }
  lock.current=true;setBusy(true);setError('');setApply(null)
  try{
   // A PUT applies the whole request view, so the model half must ride along:
   // sending only the product fields would clear the gateway connection.
   const body: Partial<SettingsView> = { ...settingsModelPayload(data), mcp_servers: parsed.value }
   if(searchKey.trim()) body.search_tavily_key = searchKey.trim()
   if(clearKey) body.clear_search_key = true
   const next = await api.saveSettings(body)
   settings.setData(next)
   baseline.current = mcpServersDraftText(next.mcp_servers)
   setDraft(baseline.current)
   setTouched(false); setSearchKey(''); setClearKey(false)
   setApply(settingsApplyNotice(next))
  }catch(e){setError(errorText(e))}finally{lock.current=false;setBusy(false)}
 }
 return <Panel title="扩展工具" extra={<Badge variant="outline" size="sm">实例级</Badge>} bodyClassName="@container space-y-4">
  <p className="text-body text-ink-2">
   配置 scan 节点上的 MCP 服务器和 Tavily 搜索。节点启动时读取配置，保存后会提示是否需要重启。
  </p>
  {/* Visibility model: MCP is a process-level command registry on the scan
      node. It is not a per-role switch, so the commander and executor sessions
      on the same node see the same servers. */}
  <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-hairline bg-surface-2/30 px-3 py-2 text-caption text-ink-3">
   <Badge size="sm" variant={mcpCount > 0 ? 'success' : 'muted'}>
    {mcpCount > 0 ? `已配置 ${mcpCount} 个 MCP 服务器` : 'MCP 未启用'}
   </Badge>
   <span className="min-w-0 basis-60 grow">
    同一 scan 节点上的指挥官和执行者共享这些服务器。
   </span>
  </div>
  {data?.product_error && <Callout tone="destructive">已保存的产品配置无法解析：<span className="saker-break">{data.product_error}</span></Callout>}
  {settings.error && <Callout tone="destructive">读取设置失败：{settings.error}</Callout>}
  <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="space-y-4">
   <fieldset disabled={busy||settings.loading||!data} className="space-y-4">
    <div className="block space-y-1.5">
     <label htmlFor={jsonID} className="block text-[12px] font-medium leading-4 text-ink-2">MCP 服务器（JSON）</label>
     <Textarea
      id={jsonID}
      aria-label="MCP 服务器 JSON"
      aria-describedby={[jsonHintID, error ? jsonErrorID : ''].filter(Boolean).join(' ')}
      aria-invalid={error ? true : undefined}
      data-user-invalid={error ? 'true' : undefined}
      rows={8}
      spellCheck={false}
      autoComplete="off"
      className="font-mono text-caption"
      value={draft}
      onChange={(e) => { setDraft(e.target.value); setTouched(true); setError('') }}
      placeholder={'{\n  "playwright": {\n    "command": "npx",\n    "args": ["-y", "@playwright/mcp"],\n    "env": { "TOKEN": "***" }\n  }\n}'}
     />
     {error ? (
      <span id={jsonErrorID} className="flex items-start gap-1 text-xs leading-4 text-destructive">
       <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
       <span className="saker-break">{error}</span>
      </span>
     ) : (
      <span id={jsonHintID} className="block text-xs leading-4 text-ink-3">
       别名可用字母、数字、- 和 _。每个服务器填写 command 或 url 中的一项。留空或填写 {'{}'} 会清空配置，保留 *** 会沿用已保存的密钥。
      </span>
     )}
    </div>
    {warnings.length > 0 && (
     <Callout tone="warning">
      <ul role="list" className="space-y-0.5">
       {warnings.map((warning) => <li key={warning} className="saker-break">{warning}</li>)}
      </ul>
     </Callout>
    )}
    <div className="block space-y-1.5">
     <label htmlFor={keyID} className="block text-[12px] font-medium leading-4 text-ink-2">Tavily 搜索 Key</label>
     <div className="flex flex-wrap gap-1.5">
      <div className="flex min-w-0 flex-1 gap-1.5">
       <Input
        id={keyID}
        aria-label="Tavily 搜索 Key"
        aria-describedby={keyHintID}
        type={revealKey ? 'text' : 'password'}
        autoComplete="new-password"
        spellCheck={false}
        autoCapitalize="none"
        enterKeyHint="next"
        value={searchKey}
        onChange={(e) => { setSearchKey(e.target.value); if (e.target.value) setClearKey(false) }}
        placeholder={data?.search_has_key ? '留空保留已保存的 key' : '填写 Tavily key（多个用逗号分隔）'}
        className="min-w-0 flex-1"
       />
       <Button
        type="button"
        size="icon-sm"
        variant="ghost"
        aria-pressed={revealKey}
        aria-label={revealKey ? '隐藏 Tavily Key' : '显示新输入的 Tavily Key'}
        title={revealKey ? '隐藏 Tavily Key' : '显示新输入的 Tavily Key'}
        onClick={() => setRevealKey((current) => !current)}
       >
        {revealKey ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
       </Button>
      </div>
      <Button
       type="button"
       size="sm"
       variant={clearKey ? 'destructive' : 'outline'}
       disabled={!data?.search_has_key}
       aria-pressed={clearKey}
       onClick={() => { setClearKey((current) => !current); setSearchKey('') }}
      >
       <KeyRound className="h-3.5 w-3.5" aria-hidden="true" /> {clearKey ? '取消清除' : '清除已保存 Key'}
      </Button>
     </div>
     <span id={keyHintID} className="block text-xs leading-4 text-ink-3">
      {clearKey ? '保存后会清除 Tavily Key。' : `${searchKeyStatus(data ?? { search_has_key: false })}。留空会保留当前密钥。`}
     </span>
    </div>
   </fieldset>
   <button type="submit" tabIndex={-1} aria-hidden="true" className="hidden" />
  </form>
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {error && <Callout tone="destructive">{error}</Callout>}
  </div>
  <div className="saker-settings-actions flex flex-wrap items-center gap-2">
   <Button onClick={() => void save()} disabled={busy||!data||!dirty}>
    {busy && <Spinner size="sm" />} 保存扩展工具
   </Button>
   <Button type="button" variant="outline" onClick={() => settings.reload()} disabled={busy||settings.refreshing}>
    刷新配置
   </Button>
  </div>
 </Panel>
}

/**
 * 流量捕获：the scan node's capture-directory retention cap.
 *
 * One number for the whole node — the capture directory is shared by every
 * project on that machine, so this is not a per-project body quota and saker
 * keeps no project-level copy of capture bodies. The wire field is bytes
 * (`traffic_body_retention_bytes`); the operator edits MiB. 0/absent means the
 * generated default applies and is shown as "默认 2 GiB（未显式设置）", never 0.
 * The runtime yaml is read when the scan starts, so a changed value needs the
 * scan node restart the save response reports.
 */
export function TrafficRetentionPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const data = settings.data
 const [draft,setDraft] = useState('')
 const [busy,setBusy] = useState(false)
 const [error,setError] = useState('')
 const [fieldError,setFieldError] = useState('')
 const [apply,setApply] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
 const baseline = useRef<string>()
 const lock = useRef(false)
 const uid = useId()
 const inputID = `${uid}-retention`
 const hintID = `${uid}-retention-hint`
 const errorID = `${uid}-retention-error`
 const inputRef = useRef<HTMLInputElement>(null)
 useEffect(()=>{
  if(!data) return
  const next = retentionDraft(data.traffic_body_retention_bytes)
  const old = baseline.current
  baseline.current = next
  setDraft(current => (old === undefined || current === old) ? next : current)
 },[data])
 const dirty = !!data && baseline.current !== undefined && draft !== baseline.current
 async function save(){
  if(lock.current || !data || !dirty) return
  const problem = retentionProblem(draft)
  if(problem){
   setFieldError(problem); setError(''); setApply(null)
   inputRef.current?.focus()
   return
  }
  lock.current=true;setBusy(true);setError('');setFieldError('');setApply(null)
  try{
   // A PUT applies the whole settings view, so the model half rides along; only
   // this one traffic field is added on top of it.
   const next = await api.saveSettings({
    ...settingsModelPayload(data),
    traffic_body_retention_bytes: retentionBytesFromDraft(draft),
   })
   settings.setData(next)
   baseline.current = retentionDraft(next.traffic_body_retention_bytes)
   setDraft(baseline.current)
   setApply(settingsApplyNotice(next))
  }catch(e){setError(errorText(e))}finally{lock.current=false;setBusy(false)}
 }
 const storedBytes = data?.traffic_body_retention_bytes
 return <Panel
  title="流量捕获"
  extra={<Badge variant="outline" size="sm">scan 节点 · 所有项目共享</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="traffic-retention"
 >
  <p className="text-body text-ink-2">
   设置 scan 节点 <code className="rounded bg-surface-2 px-1 font-mono text-caption">.http</code> 捕获目录的总容量。该节点上的项目共享这个上限。
  </p>
  <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="grid min-w-0 gap-3 @md:grid-cols-[minmax(0,280px)_auto] @md:items-start">
   <div className="block space-y-1.5">
    <label htmlFor={inputID} className="block text-ui font-medium text-ink-2">捕获保留上限（MiB）</label>
    <div className="flex items-center gap-1.5">
     <Input
      id={inputID}
      ref={inputRef}
      aria-label="捕获保留上限（MiB）"
      aria-describedby={[hintID, fieldError ? errorID : ''].filter(Boolean).join(' ')}
      aria-invalid={fieldError ? true : undefined}
      data-user-invalid={fieldError ? 'true' : undefined}
      type="number"
      min={TRAFFIC_RETENTION_MIN_MIB}
      max={TRAFFIC_RETENTION_MAX_MIB}
      step={1}
      inputMode="numeric"
      enterKeyHint="done"
      value={draft}
      onChange={(e) => { setDraft(e.target.value); setFieldError('') }}
      placeholder="2048"
      disabled={busy || settings.loading || !data}
      className="min-w-0 flex-1"
     />
     <span className="shrink-0 text-xs text-ink-3">MiB</span>
     <span className="saker-nums shrink-0 font-mono text-[11px] text-ink-3">{retentionStatusText(storedBytes)}</span>
    </div>
    {fieldError ? (
     <span id={errorID} className="flex items-start gap-1 text-xs leading-4 text-destructive">
      <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
      <span>{fieldError}</span>
     </span>
    ) : (
     <span id={hintID} className="block text-xs leading-4 text-ink-3">
      范围为 {TRAFFIC_RETENTION_MIN_MIB}–1,048,576 MiB。留空恢复默认值（2 GiB）。
     </span>
    )}
   </div>
   <div className="flex flex-wrap items-center gap-2 @md:pt-[26px]">
    <Button
     type="button"
     size="sm"
     variant="secondary"
     onClick={() => void save()}
     disabled={busy || !data || !dirty}
     aria-busy={busy}
     aria-label="保存捕获保留上限"
    >
     {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
     {busy ? '保存中…' : '保存保留上限'}
    </Button>
   </div>
  </form>
  <p className="text-xs leading-relaxed text-ink-3">
   保存后需重启 scan 节点生效。单条正文默认上限 8 MiB，可通过 <code className="rounded bg-surface-2 px-1 font-mono text-[11px]">traffic.body_max_bytes</code> 调整。
  </p>
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {error && <Callout tone="destructive">{error}</Callout>}
   {settings.error && <Callout tone="warning">读取设置失败：{settings.error}</Callout>}
  </div>
 </Panel>
}

/**
 * The auxiliary concurrency gate: one instance-level bound shared by verifier
 * and report runs. Saving writes through the runtime-settings endpoint; an
 * omitted field keeps its stored value.
 */
function RuntimeConcurrencyPanel({ runtime }: { runtime: AsyncState<RuntimeSettings> }) {
 const [draft, setDraft] = useState('')
 const baseline = useRef<string>()
 const lock = useRef(false)
 const [busy, setBusy] = useState(false)
 const [error, setError] = useState('')
 const [notice, setNotice] = useState('')
 const uid = useId()
 const inputRef = useRef<HTMLInputElement>(null)
 const inputID = `${uid}-concurrency`
 const hintID = `${uid}-concurrency-hint`
 const errorID = `${uid}-concurrency-error`

 const current = runtime.data?.auxiliary_concurrency
 const max = runtime.data?.max_auxiliary_concurrency ?? 8
 const dirty = runtime.data != null && draft !== String(current)
 useEffect(() => {
  if (current === undefined) return
  const next = String(current)
  const old = baseline.current
  baseline.current = next
  setDraft(value => old === undefined || value === old ? next : value)
 }, [current])

 async function save() {
  if (lock.current || !dirty) return
  const problem = concurrencyProblem(draft, max)
  if (problem) {
   setError(problem); setNotice('')
   inputRef.current?.focus()
   return
  }
  lock.current = true
  setBusy(true); setError(''); setNotice('')
  try {
   const next = await api.saveRuntimeSettings({ auxiliary_concurrency: Number(draft) })
   runtime.setData(next)
   setDraft(String(next.auxiliary_concurrency))
   setNotice('已保存。新提交的复核与报告按此上限调度。')
  } catch (e) {
   setError(errorText(e))
  } finally {
   lock.current = false
   setBusy(false)
  }
 }

 return (
  <Panel
   title="复核与报告并发"
   extra={<Badge variant="outline" size="sm">实例级</Badge>}
   bodyClassName="@container space-y-3"
  >
   <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="grid min-w-0 gap-3 @md:grid-cols-[minmax(0,240px)_auto] @md:items-start">
    <SettingsField
     id={inputID}
     label="同时运行的复核/报告数"
     hintID={hintID}
     hint={runtime.loading ? '加载中…' : `当前 ${current ?? '…'}，必填，可设 1–${max}`}
     errorID={errorID}
     error={error}
    >
     <Input
      id={inputID}
      ref={inputRef}
      type="number"
      min={1}
      max={max}
      step={1}
      required
      inputMode="numeric"
      enterKeyHint="done"
      value={draft}
      onChange={e => { setDraft(e.target.value); setError('') }}
      disabled={busy || !runtime.data}
      aria-label="复核与报告并发"
      aria-invalid={error ? true : undefined} data-user-invalid={(error ? true : undefined) ? 'true' : undefined}
      aria-describedby={[hintID, error ? errorID : ''].filter(Boolean).join(' ')}
     />
    </SettingsField>
    <div className="flex flex-wrap items-center gap-2 @md:pt-[26px]">
     <Button type="button" size="sm" variant="secondary" onClick={() => void save()} disabled={busy || !runtime.data || !dirty} aria-busy={busy}>
      {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
      {busy ? '保存中…' : '保存并发'}
     </Button>
     {runtime.error && <Button type="button" size="xs" variant="outline" onClick={runtime.reload}>重试读取</Button>}
    </div>
   </form>
   <p className="text-caption text-ink-3">
    复核与报告共享此上限。默认一次运行一项，执行者使用各项目自己的并发设置。
   </p>
   <div aria-live="polite" className="space-y-2">
    {notice && <Callout tone="success">{notice}</Callout>}
    {runtime.error && <Callout tone="destructive">读取复核并发失败：{runtime.error}</Callout>}
   </div>
  </Panel>
 )
}
