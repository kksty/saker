import { useEffect, useRef, useState } from 'react'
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
  Input,
  Spinner,
  Switch,
  Textarea,
} from '@cyber/ui'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import { DEFAULT_PROJECT_CONSTRAINTS, projectDescriptionDraft } from '@/lib/project-defaults'
import {
  DEFAULT_PROJECT_KIND,
  projectKindLabel,
  taskTemplatesFor,
  type TaskTemplate,
} from '@/lib/project-scenarios'
import { durationLabel } from '@/lib/settings'
import type { CreateProjectOptions } from '@/lib/types'

type RequiredField = 'name' | 'task'

const REQUIRED_FIELDS: { field: RequiredField; message: string }[] = [
  { field: 'name', message: '项目名称不能为空：请填写一个显示名（不能用空白）。' },
  { field: 'task', message: '请写任务文档：把授权范围、已知条件、目标与验收写在一起。' },
]

export function NewProjectDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  onCreated?: () => void
}) {
  const [projectName, setProjectName] = useState('')
  const [task, setTask] = useState('')
  const [constraintsOn, setConstraintsOn] = useState(true)
  const [constraints, setConstraints] = useState(DEFAULT_PROJECT_CONSTRAINTS)
  const [templateID, setTemplateID] = useState<string | null>(null)
  const [maxRuns, setMaxRuns] = useState('')
  const [roundTimeout, setRoundTimeout] = useState('')
  const [maxRunsError, setMaxRunsError] = useState('')
  const index = useLoad(api.projectIndex, [])
  const instanceMaxRuns = index.data?.max_runs
  const instanceRoundTimeout = index.data?.round_timeout_seconds
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [fieldErrors, setFieldErrors] = useState<Partial<Record<RequiredField, string>>>({})
  const nameRef = useRef<HTMLInputElement>(null)
  const taskRef = useRef<HTMLTextAreaElement>(null)
  const projectKind = DEFAULT_PROJECT_KIND
  const templates = taskTemplatesFor(projectKind)

  useEffect(() => {
    if (open) {
      setFieldErrors({})
      setMaxRunsError('')
      setError('')
    }
  }, [open])

  const constraintsEdited = constraints !== DEFAULT_PROJECT_CONSTRAINTS
  const recommendedMin = index.data?.recommended_min_concurrency ?? 3
  const workerCap = index.data?.max_workers ?? 0
  const effectiveConcurrency = maxRuns.trim() === '' ? instanceMaxRuns : Number(maxRuns)

  const activeTemplate = templateID ? templates.find((template) => {
    return template.id === templateID && task === template.task
  }) : undefined

  function applyTemplate(template: TaskTemplate) {
    if (activeTemplate?.id === template.id) {
      setTemplateID(null)
      setTask('')
      setFieldErrors((current) => ({ ...current, task: undefined }))
      return
    }
    setTemplateID(template.id)
    setTask(template.task)
    setFieldErrors((current) => ({ ...current, task: undefined }))
  }

  function toggleConstraints(on: boolean) {
    setConstraintsOn(on)
    setConstraints(on ? DEFAULT_PROJECT_CONSTRAINTS : '')
  }

  function firstProblem(): { field: RequiredField; message: string } | null {
    if (!projectName.trim()) return REQUIRED_FIELDS[0]
    if (!task.trim()) return REQUIRED_FIELDS[1]
    return null
  }

  async function submit(run: boolean) {
    if (busy) return
    const problem = firstProblem()
    if (problem) {
      const next: Partial<Record<RequiredField, string>> = {}
      for (const rule of REQUIRED_FIELDS) {
        if (rule.field === 'name' ? !projectName.trim() : !task.trim()) next[rule.field] = rule.message
      }
      setFieldErrors(next)
      setError(problem.message)
      if (problem.field === 'name') nameRef.current?.focus()
      else taskRef.current?.focus()
      return
    }
    setFieldErrors({})
    const runs = maxRuns.trim()
    if (runs && !/^\d+$/.test(runs)) {
      setMaxRunsError('执行者并发必须是非负整数；留空表示跟随实例。')
      setError('执行者并发必须是非负整数；留空表示跟随实例。')
      return
    }
    setMaxRunsError('')
    setBusy(true)
    setError('')
    try {
      const options: CreateProjectOptions = { start: run, kind: projectKind }
      if (runs) options.max_runs = Number(runs)
      if (roundTimeout.trim()) options.round_timeout = roundTimeout.trim()
      const created = await api.createProject(
        projectName.trim(),
        task.trim(),
        projectDescriptionDraft(constraintsOn, constraints),
        options,
      )
      setProjectName('')
      setTask('')
      setTemplateID(null)
      setConstraintsOn(true)
      setConstraints(DEFAULT_PROJECT_CONSTRAINTS)
      setMaxRuns('')
      setRoundTimeout('')
      setMaxRunsError('')
      onOpenChange(false)
      onCreated?.()
      window.location.assign(`/p/${encodeURIComponent(created.id)}/?view=overview`)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent className="saker-project-dialog flex max-h-[90dvh] max-w-[calc(100%-2rem)] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl" aria-busy={busy}>
        <DialogHeader className="saker-project-dialog-header shrink-0 border-b border-hairline px-5 py-4 pr-14 text-left">
          <DialogTitle>新建项目</DialogTitle>
        </DialogHeader>
        <div className="min-h-0 space-y-4 overflow-y-auto overscroll-contain p-4 sm:p-6">
          <DialogDescription>
            项目名称 + 任务文档：一份文档把授权范围、已知条件、目标与验收口径自然写在一起。指挥官与执行者每轮读同一份原文，据此判断目标是否达成。内置约束文档单独随项目附带，可以编辑或取消。
          </DialogDescription>
          <div className="flex flex-wrap items-center gap-2 text-caption">
            <span className="text-ink-2">项目类型</span>
            <span
              className="rounded-md border border-hairline bg-surface-2/60 px-2 py-0.5 font-medium text-ink"
              data-project-kind={projectKind}
            >
              {projectKindLabel(projectKind)}
            </span>
            <span className="text-[11px] leading-4 text-ink-3">当前只支持渗透测试项目类型，创建后只读。</span>
          </div>
          <fieldset className="min-w-0 space-y-1.5">
            <legend className="mb-1.5 text-caption font-medium text-ink-2">任务模板（可选，默认任务描述）</legend>
            <div className="flex flex-wrap items-center gap-1.5">
              {templates.map((template) => (
                <Button
                  key={template.id}
                  type="button"
                  size="sm"
                  variant={activeTemplate?.id === template.id ? 'default' : 'outline'}
                  aria-pressed={activeTemplate?.id === template.id}
                  data-task-template={template.id}
                  title={template.hint}
                  onClick={() => applyTemplate(template)}
                >
                  {template.label}
                </Button>
              ))}
            </div>
            <p className="text-[11px] leading-4 text-ink-3">
              {activeTemplate
                ? activeTemplate.hint
                : '选中一次只改写任务文档的默认任务描述：填入该模板的范围、已知条件、目标与验收提示，不生成或改写内置约束，也不改暂停语义。'}
            </p>
          </fieldset>

          <Field
            label="项目名称（必填）"
            hint="控制台与项目列表里的显示名，必填；目录使用与名称无关的稳定短 ID，改名不会改路径。"
          >
            <Input
              ref={nameRef}
              value={projectName}
              onChange={(e) => setProjectName(e.target.value)}
              required
              autoFocus
              aria-label="项目名称"
              aria-invalid={fieldErrors.name ? true : undefined} data-user-invalid={(fieldErrors.name ? true : undefined) ? 'true' : undefined}
              aria-describedby={fieldErrors.name ? 'new-project-name-error' : undefined}
              placeholder="例如：NX 门户外网评估"
            />
            {fieldErrors.name && <span id="new-project-name-error" className="block text-[11px] leading-4 text-destructive">{fieldErrors.name}</span>}
          </Field>

          <Field
            label="任务文档（必填）"
            hint={fieldErrors.task ? undefined : '把授权范围、目标资产、已知条件、目标与验收口径写在一起。它会原样交给指挥官与执行者。'}
          >
            <Textarea
              ref={taskRef}
              rows={7}
              value={task}
              onChange={(e) => setTask(e.target.value)}
              required
              aria-invalid={fieldErrors.task ? true : undefined} data-user-invalid={(fieldErrors.task ? true : undefined) ? 'true' : undefined}
              aria-describedby={fieldErrors.task ? 'new-project-task-error' : undefined}
              placeholder={
                '例如：对授权范围内的 example.com 外网门户开展渗透测试。已知入口为首页与登录口，有一个测试账号；验证越权访问并留下原始请求/响应证据。只在工作时间测试，不碰与门户无关的资产。'
              }
            />
            {fieldErrors.task && <span id="new-project-task-error" className="block text-[11px] leading-4 text-destructive">{fieldErrors.task}</span>}
          </Field>

          <div className="rounded-lg border border-hairline bg-surface-2/40">
            <div className="flex items-start gap-3 px-3 py-2.5">
              <Switch
                checked={constraintsOn}
                onCheckedChange={toggleConstraints}
                id="builtin-constraints"
              />
              <label
                htmlFor="builtin-constraints"
                className="min-w-0 flex-1 cursor-pointer text-[12px] leading-relaxed text-ink-2"
              >
                <span className="block font-medium text-ink">内置约束文档（可编辑，可取消）</span>
                限定硬约束、清理要求和目标数据保护，随项目进入派发与决策。可编辑或关闭；范围、目标和验收口径写在任务文档里。
              </label>
            </div>
            {constraintsOn ? (
              <div className="border-t border-hairline p-3">
                <Textarea
                  rows={10}
                  aria-label="内置约束文档"
                  className="font-mono text-[12px]"
                  value={constraints}
                  onChange={(e) => setConstraints(e.target.value)}
                />
                <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] text-ink-3">
                  <span className="saker-nums">
                    {constraintsEdited ? '已修改内置默认文本' : '内置默认文本'} · {constraints.trim().length} 字符
                  </span>
                  {constraintsEdited && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => setConstraints(DEFAULT_PROJECT_CONSTRAINTS)}
                    >
                      恢复内置默认
                    </Button>
                  )}
                </div>
              </div>
            ) : (
              <div className="border-t border-hairline px-3 py-2 text-[11px] text-ink-3">
                已取消：本次创建不发送约束文档（项目描述为空）。
              </div>
            )}
          </div>

          { }
          <div className="rounded-lg border border-hairline bg-surface-2/40">
            <div className="px-3 py-2.5">
              <div className="text-[12px] font-medium text-ink">项目选项（创建时生效）</div>
              <p className="mt-0.5 text-[11px] leading-relaxed text-ink-3">
                留空即跟随实例默认；选项在首次派发之前写入这个项目。
              </p>
            </div>
            <div className="space-y-3 border-t border-hairline px-3 py-2.5">
              <div className="grid gap-3 sm:grid-cols-2">
                <Field
                  label="执行者并发"
                  hint={`留空跟随实例（${instanceMaxRuns ?? '…'}）；0 表示不限。推荐最低 ${recommendedMin} 并发，低于它独立分支会接近串行。`}
                  error={maxRunsError || undefined}
                >
                  <Input
                    value={maxRuns}
                    onChange={(e) => { setMaxRunsError(''); setMaxRuns(e.target.value) }}
                    aria-label="新项目的执行者并发"
                    aria-invalid={maxRunsError ? true : undefined}
                    type="number"
                    min={0}
                    step={1}
                    inputMode="numeric"
                    placeholder="跟随实例"
                  />
                </Field>
                <Field label="指挥官单轮时限" hint={`留空跟随实例（${durationLabel(instanceRoundTimeout)}）；0 表示不限`}>
                  <Input
                    value={roundTimeout}
                    onChange={(e) => setRoundTimeout(e.target.value)}
                    aria-label="新项目的指挥官单轮时限"
                    spellCheck={false}
                    autoCapitalize="none"
                    placeholder="例如 15m / 90s"
                  />
                </Field>
              </div>
              {effectiveConcurrency != null && effectiveConcurrency > 0 && effectiveConcurrency < recommendedMin && (
                <p role="status" className="text-xs leading-4 text-warning">
                  当前会以 {effectiveConcurrency} 并发起步，低于推荐的 {recommendedMin}；同机独立分支会接近串行。
                </p>
              )}
              {workerCap > 0 && workerCap < recommendedMin && (
                <p role="status" className="text-xs leading-4 text-warning">
                  实例并发上限 {workerCap} 低于推荐最低 {recommendedMin}；所有项目共享这个上限，实际并行会受它约束。
                </p>
              )}
            </div>
          </div>

          <Callout tone="info">
            「创建并开始」由服务端在创建时直接让指挥官跑第一轮（需要已配置模型）；失败会在概览页提示，不会静默重试。只想先建项目就选「只创建」：项目停在「尚未开始」，进去后点「继续项目」才跑第一轮。
          </Callout>
        </div>
        {error && (
          <div role="alert" className="max-h-[18dvh] shrink-0 overflow-y-auto px-4 py-1.5 sm:px-6">
            <Callout tone="destructive">{error}</Callout>
          </div>
        )}
        <DialogFooter className="saker-project-dialog-footer shrink-0 gap-2 border-t border-hairline px-4 py-3 sm:px-6">
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            取消
          </Button>
          <Button
            variant="outline"
            onClick={() => void submit(false)}
            disabled={busy}
          >
            只创建
          </Button>
          <Button
            onClick={() => void submit(true)}
            disabled={busy}
            aria-busy={busy}
          >
            {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
            {busy ? '创建中…' : '创建并开始'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
