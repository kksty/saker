import { Pagination } from '@/components/Pagination'
import { errorText } from '@/lib/error-text'
import { useRef, useState, type FormEvent } from 'react'
import { ArrowUpRight, FileCode2, Search, TriangleAlert, Upload } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Field, Input, SkeletonList, Spinner, ToggleGroup, ToggleGroupItem } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { fmtBytes, severityDot, severityLabel, severityVariant, SEVERITY_TIERS } from '@/lib/format'
import { useDebounced, useLoad } from '@/lib/hooks'
import type { ImportResult } from '@/lib/types'

const PAGE_SIZE = 100
const severityOrder: readonly string[] = [...SEVERITY_TIERS, 'info']

export function POCs() {
  const [q, setQ] = useState('')
  const [severity, setSeverity] = useState('')
  const [offset, setOffset] = useState(0)
  const query = useDebounced(q, 200)
  const list = useLoad(() => api.pocs({ q: query, severity, offset, limit: PAGE_SIZE }), [query, severity, offset])
  const rows = list.data?.pocs ?? []
  const total = list.data?.total ?? 0
  const matched = list.data?.matched ?? 0
  const counts = list.data?.severities ?? {}
  const levels = Object.keys(counts).filter(Boolean)
  if (severity && !levels.includes(severity)) levels.push(severity)
  const severities = [
    ...severityOrder.filter(level => levels.includes(level)),
    ...levels.filter(level => !severityOrder.includes(level)).sort(),
  ]
  const pending = list.loading || list.refreshing || q !== query
  const filtered = query.trim() !== '' || severity !== ''
  const page = Math.floor(offset / PAGE_SIZE) + 1
  const pageCount = Math.max(1, Math.ceil(matched / PAGE_SIZE))

  const importRef = useRef<HTMLInputElement>(null)

  function search(next: string) {
    setQ(next)
    setOffset(0)
  }

  function filter(next: string) {
    setSeverity(next)
    setOffset(0)
  }

  function refreshAfterImport() {
    if (offset === 0) list.reload()
    else setOffset(0)
  }

  return (
    <Page title="PoC 库" subtitle="浏览和检索实例共享的模板记录。">
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_21rem]">
        <Panel
          title="模板目录"
          extra={list.data && <span className="saker-nums text-[12px] text-ink-3">{filtered ? `匹配 ${matched} / ${total}` : `共 ${total} 条`}</span>}
          bodyClassName="p-0"
        >
          <div className="space-y-3 border-b border-hairline px-4 py-3">
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-ink-3" aria-hidden="true" />
              <Input
                type="search"
                inputMode="search"
                enterKeyHint="search"
                autoComplete="off"
                spellCheck={false}
                aria-label="搜索模板"
                placeholder="搜索 ID、名称、标签、作者或文件名"
                className="pl-9"
                value={q}
                onChange={e => search(e.target.value)}
              />
            </div>
            {severities.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="严重级别">
                <Chip active={!severity} onClick={() => filter('')}>全部级别</Chip>
                {severities.map(level => (
                  <Chip key={level} active={severity === level} onClick={() => filter(severity === level ? '' : level)}>
                    <span className={`size-1.5 rounded-full ${severityDot(level)}`} aria-hidden="true" />
                    {severityLabel(level)}
                    <span className="saker-nums text-xs">{counts[level] ?? 0}</span>
                  </Chip>
                ))}
              </div>
            )}
          </div>

          <div aria-busy={pending}>
            {list.error && (
              <div className="p-4" role="alert">
                <Callout tone="destructive" icon={<TriangleAlert className="size-4" />}>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="saker-break">{list.error}</span>
                    <Button size="xs" variant="outline" disabled={pending} onClick={list.reload}>重试</Button>
                  </div>
                </Callout>
              </div>
            )}
            {pending && rows.length === 0 && <div className="p-4"><SkeletonList count={5} /></div>}
            {!pending && !list.error && rows.length === 0 && (
              filtered ? (
                <EmptyState
                  icon={Search}
                  title="没有匹配的模板"
                  action={<Button size="sm" variant="outline" onClick={() => { search(''); filter('') }}>清空筛选</Button>}
                />
              ) : (
                <EmptyState
                  icon={FileCode2}
                  title="模板目录为空"
                  description="选择 YAML 文件，或从服务器目录批量登记模板。"
                  action={<Button size="sm" variant="outline" onClick={() => importRef.current?.focus()}>去导入</Button>}
                />
              )
            )}
            {rows.length > 0 && (
              <ul role="list" className="divide-y divide-hairline" aria-label="模板列表">
                {rows.map(row => (
                  <li
                    key={row.metadata_only ? `metadata:${row.id}` : `file:${row.file}`}
                    data-testid="poc-row"
                    data-poc-id={row.id}
                    className="flex items-start gap-3 px-4 py-3 hover:bg-surface-2/60"
                  >
                    <FileCode2 className="mt-0.5 size-4 shrink-0 text-ink-3" aria-hidden="true" />
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="saker-break text-[13px] font-medium text-ink">{row.name || row.id}</span>
                        {row.severity && <Badge size="sm" variant={severityVariant(row.severity)}>{severityLabel(row.severity)}</Badge>}
                        <span className="text-xs text-ink-3">{row.metadata_only ? '仅元数据' : '已有文件'}</span>
                      </div>
                      <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-ink-3">
                        <span className="saker-break font-mono">{row.id} · {row.file}</span>
                        {row.author && <span className="saker-break">{row.author}</span>}
                        {row.tags && <span className="saker-break">{row.tags}</span>}
                      </div>
                      {row.metadata_error && <p className="saker-break text-xs text-warning">{row.metadata_error}</p>}
                    </div>
                    <span className="saker-nums shrink-0 text-xs text-ink-3">{fmtBytes(row.size)}</span>
                  </li>
                ))}
              </ul>
            )}
          </div>

          {(matched > PAGE_SIZE || offset > 0) && (
            <Pagination
              label="模板分页"
              previous={pending || offset === 0 ? undefined : () => setOffset(offset - PAGE_SIZE)}
              next={pending || offset + PAGE_SIZE >= matched ? undefined : () => setOffset(offset + PAGE_SIZE)}
            >
              第 {page} / {pageCount} 页
            </Pagination>
          )}
          <p role="status" className="sr-only">{!pending && !list.error && list.data ? `匹配 ${matched} 条，第 ${page} 页` : ''}</p>
        </Panel>

        <ImportPanel inputRef={importRef} onImport={refreshAfterImport} />
      </div>
    </Page>
  )
}

function ImportPanel({ inputRef, onImport }: { inputRef: React.RefObject<HTMLInputElement>; onImport: () => void }) {
  const [mode, setMode] = useState<'files' | 'path'>('files')
  const [files, setFiles] = useState<File[]>([])
  const [path, setPath] = useState('')
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<ImportResult>()
  const [error, setError] = useState('')
  const ready = mode === 'files' ? files.length > 0 : path.trim() !== ''

  function switchMode(next: 'files' | 'path') {
    if (next === mode) return
    setFiles([])
    setMode(next)
  }

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (!ready || busy) return
    const form = e.currentTarget
    setBusy(true)
    setError('')
    setResult(undefined)
    try {
      const next = mode === 'files' ? await api.uploadPocs(files) : await api.importPocs(path.trim())
      setResult(next)
      if (next.imported) {
        onImport()
        if (!next.skipped && mode === 'files') {
          form.reset()
          setFiles([])
        }
      }
    } catch (cause) {
      setError(errorText(cause))
    } finally {
      setBusy(false)
    }
  }

  const imported = result?.imported ?? 0
  const updated = result?.updated ?? 0
  const skipped = result?.skipped ?? 0

  return (
    <Panel title="导入 YAML" bodyClassName="space-y-4">
      <form className="space-y-3" onSubmit={submit}>
        <ToggleGroup ariaLabel="导入方式" disabled={busy} value={mode} onValueChange={value => switchMode(value as typeof mode)}>
          <ToggleGroupItem value="files">选择文件</ToggleGroupItem>
          <ToggleGroupItem value="path">服务器路径</ToggleGroupItem>
        </ToggleGroup>
        {mode === 'files' ? (
          <Field label="YAML 文件" hint="支持多选 .yaml / .yml，单个文件最多 2 MiB，单次上传最多 32 MiB。">
            <Input key="files" ref={inputRef} type="file" name="files" accept=".yaml,.yml" multiple disabled={busy}
              className="h-auto py-2 text-[12px] file:mr-2 file:rounded file:border-0 file:bg-primary/12 file:px-2 file:py-0.5 file:text-primary"
              onChange={e => setFiles(Array.from(e.currentTarget.files ?? []))} />
          </Field>
        ) : (
          <Field label="服务器文件或目录" hint="可用绝对路径，也可相对于实例数据目录填写。目录会递归读取。">
            <Input key="path" ref={inputRef} value={path} onChange={e => setPath(e.target.value)} disabled={busy}
              placeholder="templates/neutron" className="font-mono text-[12px]" spellCheck={false} />
          </Field>
        )}
        <Button type="submit" size="sm" disabled={busy || !ready} aria-busy={busy}>
          {busy ? <Spinner size="sm" className="size-3.5" /> : <Upload className="size-3.5" />}
          {busy ? '导入中…' : '导入元数据'}
        </Button>
      </form>

      {error && <div role="alert"><Callout tone="destructive"><span className="saker-break">{error}</span></Callout></div>}
      {result && (
        <Callout tone={skipped ? 'warning' : imported ? 'success' : 'info'}>
          {imported || skipped ? <p>新增 {imported - updated} · 更新 {updated} · 跳过 {skipped}</p> : <p>该目录下没有 YAML 文件。</p>}
          {!!result.errors?.length && (
            <details className="mt-1.5" open={!imported}>
              <summary className="cursor-pointer">查看跳过原因（{skipped}）</summary>
              <ul className="mt-1.5 max-h-48 list-disc space-y-1 overflow-auto pl-4">
                {result.errors.map((reason, index) => <li key={index} className="saker-break">{reason}</li>)}
              </ul>
            </details>
          )}
        </Callout>
      )}

      <div className="space-y-2 border-t border-hairline pt-3 text-[12px] leading-relaxed text-ink-3">
        <h3 className="font-medium text-ink-2">官方模板来源</h3>
        <div>
          <p>优先选择 ChainReactors 官方仓库的 <code>neutron/</code> 子目录。</p>
          <SourceLink href="https://github.com/chainreactors/templates/tree/master/neutron">Neutron 官方模板</SourceLink>
        </div>
        <div>
          <p>需要补充时，可选 ProjectDiscovery 的官方模板。</p>
          <SourceLink href="https://github.com/projectdiscovery/nuclei-templates">Nuclei 官方模板</SourceLink>
        </div>
        <p>导入只登记 YAML 元数据，无需安装扫描器。Neutron 的运行兼容性需按模板另行确认。</p>
      </div>
    </Panel>
  )
}

function SourceLink({ href, children }: { href: string; children: string }) {
  return (
    <a href={href} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 font-medium text-primary hover:underline">
      {children} <ArrowUpRight className="size-3" aria-hidden="true" />
    </a>
  )
}
