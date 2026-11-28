import { useState } from 'react'
import { Download, Eye, RefreshCw } from 'lucide-react'
import { Button, Callout, EmptyState, Input, SkeletonList } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { EvidencePreview } from '@/components/EvidencePreview'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { evidencePreviewFile, type PreviewFile } from '@/lib/evidence-preview'
import { fmtBytes, fmtTime, shortID } from '@/lib/format'
import { useLoad } from '@/lib/hooks'

/**
 * The evidence list is a reading surface, not a download tray: a click previews
 * the original in the sheet, and the row's download button is the only action
 * that saves a file. See EvidencePreview for why HTML is shown as source.
 *
 * Each request fetches one server-ordered page of metadata. Artifact bytes
 * are fetched on demand by the preview or download action.
 */
const PAGE_ROWS = 200

export function EvidenceView() {
  const [preview, setPreview] = useState<PreviewFile | null>(null)
  const [filters, setFilters] = useState({ intent: '', run: '', referenced: '' })
  const [cursors, setCursors] = useState([''])
  const cursor = cursors.at(-1)
  const { intent, run, referenced } = filters
  const queryKey = JSON.stringify([intent, run, referenced, cursor])
  const list = useLoad(async () => ({
    queryKey,
    page: await api.evidencePage({
      limit: PAGE_ROWS, cursor, intent, run,
      referenced: referenced === '' ? undefined : referenced === 'true',
    }),
  }), [queryKey])
  const page = list.data?.queryKey === queryKey ? list.data.page : undefined
  const busy = list.loading || list.refreshing

  return (
    <Page
      title="证据"
      actions={
        <Button size="sm" variant="outline" disabled={busy} onClick={() => {
          if (cursors.length > 1) setCursors([''])
          else list.reload()
        }}>
          <RefreshCw className={cn('h-3.5 w-3.5', list.refreshing && 'motion-safe:animate-spin')} /> 刷新
        </Button>
      }
    >
      {!busy && list.error && (
        <Callout tone="destructive" className="mb-3">
          {list.error}
          <Button size="xs" variant="outline" className="ml-2" onClick={list.reload}>
            重试
          </Button>
        </Callout>
      )}

      <Panel
        title="证据文件"
        extra={page && (
          <span className="saker-nums font-mono text-[11px] text-ink-3">
            {page.total} 个 · 合计 {fmtBytes(page.total_bytes)}
          </span>
        )}
        bodyClassName="p-0"
      >
        <form className="flex flex-wrap items-end gap-2 border-b border-hairline px-3 py-2.5" onSubmit={(event) => {
          event.preventDefault()
          const data = new FormData(event.currentTarget)
          setFilters({
            intent: String(data.get('intent') ?? '').trim(),
            run: String(data.get('run') ?? '').trim(),
            referenced: String(data.get('referenced') ?? ''),
          })
          setCursors([''])
        }}>
          <label className="text-[11px] text-ink-3">
            来源意图 ID
            <Input name="intent" className="mt-1 h-8" />
          </label>
          <label className="text-[11px] text-ink-3">
            来源运行 ID
            <Input name="run" className="mt-1 h-8" />
          </label>
          <label className="text-[11px] text-ink-3">
            事实引用
            <select name="referenced" className="mt-1 block h-8 rounded-md border border-hairline bg-card px-2 text-ink">
              <option value="">全部</option>
              <option value="true">已引用</option>
              <option value="false">未引用</option>
            </select>
          </label>
          <Button type="submit" size="sm" variant="outline">筛选</Button>
        </form>

        {!page && busy && (
          <div className="p-4">
            <SkeletonList count={6} />
          </div>
        )}

        {page?.evidence.length === 0 && (
          <EmptyState
            icon={Eye}
            title="没有符合条件的证据"
          />
        )}

        {page && page.evidence.length > 0 && (
          <ul role="list" className="divide-y divide-hairline" aria-label="证据文件">
            {page.evidence.map((e, index) => {
              const active = preview?.key === e.id
              return (
                <li
                  key={e.id}
                  className={cn(
                    'group flex items-start gap-2 px-2.5 py-2.5 transition-colors',
                    index >= 8 && '[contain-intrinsic-size:auto_5rem] [content-visibility:auto]',
                    active
                      ? 'bg-primary/[0.09] shadow-[inset_2px_0_0_var(--primary)]'
                      : 'hover:bg-surface-2 focus-within:bg-surface-2',
                  )}
                >
                  <button
                    type="button"
                    onClick={() => setPreview(evidencePreviewFile(e))}
                    title="点击预览"
                    className="flex min-w-0 flex-1 items-start gap-2 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                  >
                    <Eye className="mt-0.5 h-3.5 w-3.5 shrink-0 text-ink-3" />
                    <span className="min-w-0 flex-1">
                      <span className="saker-break block font-mono text-[13px] leading-5 text-ink">
                        {e.name || e.uri.split('/').pop() || e.uri}
                      </span>
                      <span className="saker-break mt-0.5 block font-mono text-[11px] leading-4 text-ink-3">
                        {e.uri}
                      </span>
                      <span className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] leading-4 text-ink-3">
                        <span className="saker-break">{e.mime || '未知类型'}</span>
                        <span className="saker-nums font-mono">{fmtBytes(e.size)}</span>
                        <span className="font-mono">意图 {shortID(e.intent_id)}</span>
                      </span>
                    </span>
                  </button>
                  <div className="flex shrink-0 flex-col items-end gap-1">
                    <span className="saker-nums whitespace-nowrap font-mono text-[11px] leading-4 text-ink-3">
                      {fmtTime(e.created_at)}
                    </span>
                    <Button asChild size="icon-xs" variant="ghost">
                      <a
                        href={api.evidenceDownloadURL(e.id)}
                        download={e.name || e.uri.split('/').pop() || undefined}
                        title="下载原文件"
                        aria-label={`下载 ${e.uri}`}
                      >
                        <Download className="h-3.5 w-3.5" />
                      </a>
                    </Button>
                  </div>
                </li>
              )
            })}
          </ul>
        )}

        {(cursors.length > 1 || page?.next_cursor) && (
          <div className="flex flex-wrap items-center gap-2 border-t border-hairline px-3 py-2.5 text-[11px] text-ink-3">
            <Button size="xs" variant="outline" disabled={busy || cursors.length === 1}
              onClick={() => setCursors(cursors.slice(0, -1))}>
              上一页
            </Button>
            <Button size="xs" variant="outline" disabled={busy || !page?.next_cursor} onClick={() => {
              if (page?.next_cursor) setCursors([...cursors, page.next_cursor])
            }}>
              下一页
            </Button>
            <span role="status" className="saker-nums font-mono">
              第 {cursors.length} 页 · 按时间倒序
            </span>
          </div>
        )}
      </Panel>

      <EvidencePreview file={preview} onOpenChange={(open) => !open && setPreview(null)} />
    </Page>
  )
}
