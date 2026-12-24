import { useEffect, useRef, useState } from 'react'
import { ChevronDown, Target } from 'lucide-react'
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, Field, Input, Textarea, Callout } from '@cyber/ui'
import { api } from '@/lib/api'
import { documentSaveError } from '@/lib/documents'
import {
  goalCoverageDraft,
  goalCoverageFromDraft,
  goalCoveragePrefixHint,
  goalCoverageSaveError,
  type GoalCoverageDraft,
} from '@/lib/goal-coverage'
import type { CoverageManifest, Goal } from '@/lib/types'
import { GoalPresets } from './GoalPresets'
import { GoalManifestSection } from './GoalManifestSection'

export type EditableGoal = Pick<Goal, 'id' | 'statement'>
  & Partial<Pick<Goal, 'start' | 'closed' | 'closed_reason' | 'instruction_ref' | 'revision' | 'coverage_scope' | 'coverage_manifest'>>

export function GoalEditorDialog({ goal, onClose, onSaved }: {goal: EditableGoal | null; onClose: () => void; onSaved: () => void}) {
  if (!goal) return null
  return <Editor key={goal.id} goal={goal} onClose={onClose} onSaved={onSaved} />
}
function Editor({goal,onClose,onSaved}:{goal:EditableGoal;onClose:()=>void;onSaved:()=>void}) {
  const [statement,setStatement]=useState(goal.statement)
  const [start,setStart]=useState(goal.start ?? '')
  const [reason,setReason]=useState('')
  const [error,setError]=useState('')
  const [busy,setBusy]=useState(false)
  const [revision,setRevision]=useState<number|undefined>(goal.revision)
  const [revisionChecked,setRevisionChecked]=useState(goal.revision!==undefined)
  const [coverageOpen,setCoverageOpen]=useState(false)
  const [coverageDraft,setCoverageDraft]=useState<GoalCoverageDraft>(()=>goalCoverageDraft(goal.coverage_scope))
  const [coverageError,setCoverageError]=useState('')
  const [coverageBusy,setCoverageBusy]=useState(false)
  const manifestPatchRef=useRef<CoverageManifest|null|undefined>(undefined)
  const statementRef=useRef<HTMLTextAreaElement>(null)
  useEffect(()=>{
    if(goal.revision!==undefined) return
    let alive=true
    api.documents().then(response=>{
      if(!alive) return
      const doc=response?.documents?.goal
      if(doc&&(!doc.goal_id||doc.goal_id===goal.id)) setRevision(doc.revision)
    }).catch(()=>{}).finally(()=>{ if(alive) setRevisionChecked(true) })
    return ()=>{ alive=false }
  },[goal.id,goal.revision])
  async function save(close=false) {
    if (busy) return
    if (!close && !statement.trim()) { statementRef.current?.focus(); return }
    if (!close && revision===undefined) {
      setError('读不到这条目标当前的修订号：刷新页面再改，免得覆盖别人的修改。')
      return
    }
    setBusy(true);setError('')
    try {
      if(close) await api.closeGoal(goal.id,reason)
      else await api.updateGoal(goal.id,statement,start,revision as number,...(manifestPatchRef.current!==undefined?[manifestPatchRef.current]:[]))
      onSaved();onClose()
    }
    catch(e){setError(documentSaveError(e))} finally {setBusy(false)}
  }
  const coverageScope=goalCoverageFromDraft(coverageDraft)
  const prefixHint=goalCoveragePrefixHint(coverageScope.path_prefixes)
  async function saveCoverage() {
    if (coverageBusy) return
    setCoverageBusy(true);setCoverageError('')
    try { await api.setGoalCoverage(goal.id,coverageScope);onSaved() }
    catch(e){setCoverageError(goalCoverageSaveError(e))}
    finally {setCoverageBusy(false)}
  }
  const revisionMissing = !goal.closed && revisionChecked && revision===undefined
  return <Dialog open onOpenChange={open=>{if(!open&&!busy)onClose()}}><DialogContent className="max-h-[90dvh] overflow-y-auto overscroll-contain" aria-busy={busy}>
    <DialogHeader><DialogTitle>管理目标</DialogTitle><DialogDescription>修改验收定义会撤回当前达成收据，历史版本保留。关闭表示撤回目标，不代表达成。</DialogDescription></DialogHeader>
    {error&&<div role="alert"><Callout tone="destructive">{error}</Callout></div>}
    {!goal.closed&&<GoalPresets disabled={busy} onPick={preset=>{setStart(preset.start);setStatement(preset.statement)}} />}
    <Field label="起点"><Input disabled={busy||goal.closed} enterKeyHint="next" value={start} onChange={e=>setStart(e.target.value)} /></Field>
    <Field label="终点"><Textarea ref={statementRef} disabled={busy||goal.closed} required autoFocus aria-invalid={!statement.trim() ? true : undefined} data-user-invalid={(!statement.trim() ? true : undefined) ? 'true' : undefined} value={statement} onChange={e=>setStatement(e.target.value)} /></Field>
    {goal.instruction_ref&&<p className="text-xs text-ink-3">指令出处：{goal.instruction_ref}</p>}
    {revisionMissing&&<p role="alert" className="text-[11px] leading-4 text-destructive">读不到这条目标当前的修订号（可能已被改过）：刷新页面再改，免得覆盖别人的修改。</p>}
    {goal.closed?<p className="text-sm text-ink-3">已关闭：{goal.closed_reason}</p>:<>
      <Button disabled={busy||!statement.trim()||revision===undefined} onClick={()=>void save()}>保存修改</Button>
      <Field label="关闭原因"><Input disabled={busy} value={reason} onChange={e=>setReason(e.target.value)} placeholder="说明为什么撤回这个目标" /></Field>
      <Button variant="outline" disabled={busy||!reason.trim()} onClick={()=>void save(true)}>关闭目标</Button>
      <div className="rounded-lg border border-hairline bg-surface-2/40">
        <button
          type="button"
          aria-expanded={coverageOpen}
          onClick={()=>setCoverageOpen(value=>!value)}
          className="flex w-full items-center gap-1.5 px-2.5 py-2 text-left text-[12px] font-medium text-ink-2 transition-colors hover:text-ink"
        >
          <Target className="h-3.5 w-3.5 shrink-0 text-ink-3" aria-hidden="true" />
          覆盖范围（可选）
          <span className="ml-auto flex items-center gap-1 text-[11px] font-normal text-ink-3">
            {coverageOpen ? '收起' : '未声明时不影响目标'}
            <ChevronDown
              className={`h-3.5 w-3.5 shrink-0 transition-transform duration-150 ${coverageOpen ? '' : '-rotate-90'}`}
              aria-hidden="true"
            />
          </span>
        </button>
        {coverageOpen&&<div className="space-y-2 border-t border-hairline p-2.5">
          <p className="text-[11px] leading-4 text-ink-3">
            这是给覆盖回执和 ∀ 停手线用的声明范围；不填=不声明，旧目标行为不变。豁免 Key 从状态页/<code className="font-mono">/api/coverage</code> 的盲区行复制。
          </p>
          <Field label="主机" hint="每行或逗号一个：host:10.0.0.5 或 10.0.0.5">
            <Textarea rows={2} disabled={coverageBusy} value={coverageDraft.hosts} onChange={e=>setCoverageDraft(value=>({...value,hosts:e.target.value}))} />
          </Field>
          <Field label="路径前缀" hint={prefixHint || '必须以 / 开头，例如 /web 或 /api/'}>
            <Textarea rows={2} disabled={coverageBusy} value={coverageDraft.path_prefixes} onChange={e=>setCoverageDraft(value=>({...value,path_prefixes:e.target.value}))} />
          </Field>
          <Field label="条件" hint="例如 anonymous、auth=token">
            <Textarea rows={2} disabled={coverageBusy} value={coverageDraft.conditions} onChange={e=>setCoverageDraft(value=>({...value,conditions:e.target.value}))} />
          </Field>
          <Field label="豁免的盲区 Key" hint="每条一个；从状态页或 /api/coverage 的盲区行复制">
            <Textarea rows={2} disabled={coverageBusy} value={coverageDraft.waivers} onChange={e=>setCoverageDraft(value=>({...value,waivers:e.target.value}))} />
          </Field>
          {coverageError&&<div role="alert"><Callout tone="destructive">{coverageError}</Callout></div>}
          <Button disabled={coverageBusy} onClick={()=>void saveCoverage()}>保存覆盖范围</Button>
          <p className="text-[11px] leading-4 text-ink-3">只记录声明，不判定目标是否达成；保存不会改动目标正文及其修订号。</p>
        </div>}
      </div>
      <GoalManifestSection goal={goal} busy={busy} onPatchChange={patch=>{manifestPatchRef.current=patch}} />
    </>}
  </DialogContent></Dialog>
}
