import { useRef, useState } from 'react'
import {
  Button,
  Callout,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Field,
  Spinner,
  Textarea,
} from '@cyber/ui'
import { api } from '@/lib/api'
import { GoalPresets } from './GoalPresets'
import { GoalManifestSection } from './GoalManifestSection'
import type { CoverageManifest } from '@/lib/types'

export function CreateGoalDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  onCreated: () => void
}) {
  const [statement, setStatement] = useState('')
  const [start, setStart] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [invalid, setInvalid] = useState(false)
  const statementRef = useRef<HTMLTextAreaElement>(null)
  const manifestPatchRef = useRef<CoverageManifest | null | undefined>(undefined)
  const [manifestEpoch, setManifestEpoch] = useState(0)

  async function submit() {
    if (busy) return
    if (!statement.trim()) {
      setInvalid(true)
      setError('终点不能为空：它要能判断真假')
      statementRef.current?.focus()
      return
    }
    setBusy(true)
    setError('')
    setInvalid(false)
    try {
      await api.createGoal(statement.trim(), start.trim(), manifestPatchRef.current ?? undefined)
      setStatement('')
      setStart('')
      manifestPatchRef.current = undefined
      setManifestEpoch((epoch) => epoch + 1)
      onOpenChange(false)
      onCreated()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent className="max-h-[90dvh] max-w-lg overflow-y-auto overscroll-contain" aria-busy={busy}>
        <DialogHeader>
          <DialogTitle>新建目标</DialogTitle>
          <DialogDescription>
            目标由你定义：起点说明现在从哪里开始，终点写成一句可以判断真假的话。盖章（标记达成）必须挂一条真实证据，否则会被项目图谱拒绝。
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          { }
          <GoalPresets
            disabled={busy}
            onPick={(preset) => {
              setStart(preset.start)
              setStatement(preset.statement)
              setInvalid(false)
            }}
          />
          <Field label="起点" hint="可选：现在的状态、已知资产或已经确认的部分；会交给指挥官作为判断背景">
            <Textarea
              rows={2}
              value={start}
              onChange={(e) => setStart(e.target.value)}
              placeholder="例如：已确认门户首页与登录口，有一个测试账号"
              disabled={busy}
            />
          </Field>
          <Field
            label="终点"
            hint={invalid ? undefined : '必填：要达成的、能判断真假的状态'}
          >
            <Textarea
              ref={statementRef}
              rows={3}
              required
              autoFocus
              aria-invalid={invalid ? true : undefined} data-user-invalid={(invalid ? true : undefined) ? 'true' : undefined}
              aria-describedby={invalid ? 'create-goal-statement-error' : undefined}
              value={statement}
              onChange={(e) => { setStatement(e.target.value); if (invalid) setInvalid(false) }}
              placeholder="证明外网门户的 /admin 存在未授权访问，并留下原始响应"
              disabled={busy}
            />
            {invalid && (
              <span id="create-goal-statement-error" className="block text-[11px] leading-4 text-destructive">
                终点不能为空：它要能判断真假
              </span>
            )}
          </Field>
          {error && <div role="alert"><Callout tone="destructive">{error}</Callout></div>}
          <GoalManifestSection
            key={manifestEpoch}
            goal={{ id: '', coverage_manifest: undefined }}
            busy={busy}
            create
            onPatchChange={(patch) => { manifestPatchRef.current = patch }}
          />
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            取消
          </Button>
          <Button onClick={submit} disabled={busy}>
            {busy ? (
              <>
                <Spinner size="sm" className="mr-1.5" />
                创建中…
              </>
            ) : (
              '创建'
            )}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
