import { useRef, useState } from 'react'
import { Check, LoaderCircle, Trash2 } from 'lucide-react'
import {
  Button, Callout, Dialog, DialogContent, DialogDescription,
  DialogFooter, DialogHeader, DialogTitle,
} from '@cyber/ui'
import { api } from '@/lib/api'
import type { ProjectInfo } from '@/lib/types'

export function DeleteProjectDialog({ project, onClose, onDeleted }: {
  project: ProjectInfo
  onClose: () => void
  onDeleted: (id: string) => void
}) {
  const [state, setState] = useState<'confirm' | 'pending' | 'success' | 'error'>('confirm')
  const [error, setError] = useState('')
  const [warnings, setWarnings] = useState<string[]>([])
  const inFlight = useRef(false)
  const pending = state === 'pending'
  const success = state === 'success'

  async function remove() {
    if (inFlight.current || success) return
    inFlight.current = true
    setState('pending')
    setError('')
    try {
      const result = await api.deleteProject(project.id)
      setWarnings(result.cleanup_warnings ?? [])
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setState('error')
      inFlight.current = false
      return
    }
    setState('success')
    onDeleted(project.id)
  }

  return (
    <Dialog open onOpenChange={open => { if (!open && !pending) onClose() }}>
      <DialogContent
        className={`max-h-[90dvh] max-w-[calc(100%_-_2rem)] overflow-y-auto overscroll-contain rounded-xl sm:max-w-md ${pending ? '[&>button:last-child]:hidden' : ''}`}
        closeLabel="关闭"
        aria-busy={pending}
        onEscapeKeyDown={event => { if (pending) event.preventDefault() }}
        onPointerDownOutside={event => { if (pending) event.preventDefault() }}
        onOpenAutoFocus={event => {
          event.preventDefault()
          document.getElementById('cancel-project-deletion')?.focus()
        }}
      >
        <DialogHeader>
          <div
            className={`mb-2 flex h-11 w-11 items-center justify-center rounded-full ${
              success ? 'bg-success/10 text-success' : 'bg-destructive/10 text-destructive'
            }`}
            aria-hidden="true"
          >
            {pending ? <LoaderCircle className="h-5 w-5 motion-safe:animate-spin" /> : success ? <Check className="h-5 w-5" /> : <Trash2 className="h-5 w-5" />}
          </div>
          <DialogTitle aria-live="polite">{pending ? '正在删除项目…' : success ? '项目已删除' : `删除项目「${project.name}」`}</DialogTitle>
          <DialogDescription className="break-words leading-relaxed">
            {pending ? `正在停止「${project.name}」的运行并清理项目数据，请稍候。`
              : success ? `「${project.name}」已删除，项目列表已自动更新。`
              : '将永久删除项目的项目图谱、工作区（含流量抓包）、报告、运行日志、漏洞条目与证据副本，无法撤销。'}
          </DialogDescription>
        </DialogHeader>
        {pending ? (
          <div className="space-y-3" role="status">
            <div role="progressbar" aria-label="项目删除进度" aria-valuetext="正在处理，等待服务器确认" className="h-1.5 overflow-hidden rounded-full bg-surface-2">
              <div className="saker-progress-indeterminate h-full w-1/3 rounded-full bg-primary" />
            </div>
            <p className="text-[12px] leading-relaxed text-ink-3">正在取消运行并删除项目，完成后自动更新。请保持此窗口打开。</p>
          </div>
        ) : (
          <p className="text-[12px] leading-relaxed text-ink-3">可以归属到本项目的宿主运行会话与 Saker 保存的 IOA 观察记录也会清理；全局安装的共享工具保留，项目工作区内的工具随项目一起删除。</p>
        )}
        {warnings.length > 0 && (
          <div role="alert">
            <Callout tone="destructive">项目已删除，但部分数据清理未完成：{warnings.join('；')}</Callout>
          </div>
        )}
        {error && (
          <div role="alert">
            <Callout tone="destructive">删除失败：{error}</Callout>
          </div>
        )}
        <DialogFooter className="gap-2">
          {pending ? <Button disabled aria-busy="true" className="w-full">正在删除，请稍候…</Button>
            : success ? <Button onClick={onClose}>完成</Button>
            : <>
              <Button id="cancel-project-deletion" variant="outline" onClick={onClose}>取消</Button>
              <Button variant="destructive" onClick={() => void remove()}>{state === 'error' ? '重试删除' : '确认删除'}</Button>
            </>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
