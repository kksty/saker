import { useEffect, useState } from 'react'
import {
  Button,
  Callout,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Textarea,
} from '@cyber/ui'
import { ApiError, api } from '@/lib/api'
import type { Intent } from '@/lib/types'

export interface StopTarget {
  id: string
  title: string
}

export function StopIntentDialog({
  target,
  onOpenChange,
  onStopped,
}: {
  target: StopTarget | null
  onOpenChange: (open: boolean) => void
  onStopped: (result: Intent, target: StopTarget) => void
}) {
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [fieldError, setFieldError] = useState('')

  useEffect(() => {
    setReason('')
    setError('')
    setFieldError('')
    setBusy(false)
  }, [target?.id])

  async function submit() {
    if (!target || busy) return
    const text = reason.trim()
    if (!text) {
      setFieldError('理由必填：没有理由的停放等于丢工作。写清为什么停放，后来的人才知道要不要重开。')
      return
    }
    setBusy(true)
    setError('')
    setFieldError('')
    try {
      const result = await api.parkIntent(target.id, text)
      onOpenChange(false)
      onStopped(result, target)
    } catch (e) {
      const status = e instanceof ApiError ? e.status : 0
      const message = e instanceof Error ? e.message : String(e)
      setError(status ? `停放被拒绝（HTTP ${status}）：${message}` : `停放失败：${message}`)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={!!target} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent className="max-w-lg" aria-busy={busy}>
        <DialogHeader>
          <DialogTitle>停放意图</DialogTitle>
          <DialogDescription>
            「{target?.title ?? ''}」会被停放并移出工作视图（待办与前沿），不会记成运行失败。
          </DialogDescription>
        </DialogHeader>

        <Callout tone="warning">
          <div className="space-y-1 text-[12px] leading-relaxed">
            <p>如果这条意图正在运行，控制面会先取消当前 run，结算后落为已停放。</p>
            <p>停放不会自动恢复。之后需要继续时，在停放列表里点「重开」或「重试」显式恢复。</p>
          </div>
        </Callout>

        <div className="space-y-1.5">
          <label htmlFor="stop-intent-reason" className="block text-[12px] font-medium text-ink-2">
            停放理由（必填）
          </label>
          <Textarea
            id="stop-intent-reason"
            value={reason}
            rows={3}
            disabled={busy}
            aria-invalid={fieldError ? true : undefined}
            aria-describedby={fieldError ? 'stop-intent-reason-error' : undefined}
            placeholder="例如：意图与当前边界不符 / 前提已失效 / 已被其他意图覆盖"
            onChange={(e) => {
              setReason(e.target.value)
              if (fieldError) setFieldError('')
            }}
          />
          {fieldError && (
            <p id="stop-intent-reason-error" className="text-[11px] leading-relaxed text-destructive">
              {fieldError}
            </p>
          )}
          <p className="text-[11px] leading-relaxed text-ink-3">
            理由会写进账本；不预填自动原因，也不接受空理由。
          </p>
        </div>

        {error && <Callout tone="destructive">{error}</Callout>}

        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button variant="destructive" disabled={busy} onClick={() => void submit()}>
            {busy ? '停放中…' : '确认停放'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
