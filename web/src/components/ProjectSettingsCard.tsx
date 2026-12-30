import { useEffect, useRef, useState } from 'react'
import { Badge, Button, Callout, Field, Input, Spinner } from '@cyber/ui'
import { Panel } from './Page'
import { api } from '@/lib/api'
import {
  autoEvidenceLimitPreview,
  autoEvidenceLimitProblem,
  autoEvidenceLimitSummary,
  durationLabel,
  mergeProjectSettings,
  projectSettingsDraft,
  projectSettingsPatch,
} from '@/lib/settings'
import type { ProjectInfo } from '@/lib/types'

export function ProjectSettingsCard({ project, defaults, onSaved, onDirty }: {
  project: ProjectInfo
  defaults: { max_runs: number; round_timeout_seconds: number; max_evidence?: number; recommended_min_concurrency?: number; max_workers?: number }
  onSaved: () => void
  onDirty: (id: string, dirty: boolean) => void
}) {
  const baseline = useRef(projectSettingsDraft(project))
  const [draft, setDraft] = useState(baseline.current)
  const [busy, setBusy] = useState(false)
  const lock = useRef(false)
  const [error, setError] = useState('')
  const [note, setNote] = useState('')
  const [fieldError, setFieldError] = useState<'max_runs' | 'auto_evidence_limit' | null>(null)
  const maxRunsRef = useRef<HTMLInputElement>(null)
  const autoEvidenceRef = useRef<HTMLInputElement>(null)
  const dirty = Object.keys(draft).some(key => draft[key as keyof typeof draft] !== baseline.current[key as keyof typeof draft])
  const recommendedMin = defaults.recommended_min_concurrency ?? 3
  const workerCap = defaults.max_workers ?? 0
  const effectiveConcurrency = draft.max_runs.trim() === '' ? defaults.max_runs : Number(draft.max_runs)
  const instanceAutoEvidence = defaults.max_evidence
  const instanceAutoEvidenceText = instanceAutoEvidence == null
    ? '未读取'
    : instanceAutoEvidence <= 0 ? '0（不自动登记）' : `${instanceAutoEvidence} 份/run`
  const autoProblem = autoEvidenceLimitProblem(draft.auto_evidence_limit)
  const autoFieldError = fieldError === 'auto_evidence_limit'
    ? '必须是非负整数；留空表示跟随实例，0 表示不自动登记。'
    : autoProblem
  const inheritedEffective = project.auto_evidence_limit_source === 'instance' ? project.auto_evidence_limit_effective : undefined
  const autoPreview = autoEvidenceLimitPreview(draft.auto_evidence_limit, instanceAutoEvidence, inheritedEffective)

  useEffect(() => {
    const incoming = projectSettingsDraft(project)
    const previous = baseline.current
    baseline.current = incoming
    setDraft(current => mergeProjectSettings(previous, incoming, current))
  }, [project])
  useEffect(() => { onDirty(project.id, dirty) }, [project.id, dirty, onDirty])
  useEffect(() => () => onDirty(project.id, false), [project.id, onDirty])

  async function save() {
    if (lock.current) return
    const maxRuns = draft.max_runs.trim()
    if (maxRuns && !/^\d+$/.test(maxRuns)) {
      setFieldError('max_runs')
      setError('执行者并发必须是非负整数，留空表示跟随实例。')
      setNote('')
      maxRunsRef.current?.focus()
      return
    }
    if (autoProblem) {
      setFieldError('auto_evidence_limit')
      setError(autoProblem)
      setNote('')
      autoEvidenceRef.current?.focus()
      return
    }
    lock.current = true
    setBusy(true); setError(''); setNote(''); setFieldError(null)
    try {
      const patch = projectSettingsPatch(baseline.current, draft)
      if (!Object.keys(patch).length) return
      const saved = await api.updateProject(project.id, patch)
      baseline.current = projectSettingsDraft(saved)
      setDraft(baseline.current)
      setNote('已保存。并发从后续派发生效，单轮时限从下一轮决策生效，自动证据上限从下一次运行结算生效。')
      onSaved()
    } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    finally { lock.current = false; setBusy(false) }
  }

  return <Panel
    title={<span className="break-all">{project.name}</span>}
    extra={
      <div className="flex flex-wrap items-center justify-end gap-1.5">
        <Badge variant="muted" size="sm">执行中 {project.running ?? '—'}</Badge>
        {dirty && <Badge variant="warning" size="sm">未保存</Badge>}
      </div>
    }
    bodyClassName="@container space-y-4"
  >
    <div className="break-all font-mono text-[11px] leading-4 text-ink-3">{project.id}</div>
    <fieldset disabled={busy} className="min-w-0 space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-hairline bg-surface-2/40 px-3 py-2 text-caption text-ink-2">
        <span>在项目文档中编辑任务文档与内置约束。</span>
        <a
          href={`/p/${encodeURIComponent(project.id)}/?view=docs`}
          className="text-info underline decoration-hairline underline-offset-2 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
        >
          打开项目文档
        </a>
      </div>
      <div className="grid min-w-0 gap-4 @md:grid-cols-2">
        <Field
          label="执行者并发"
          hint={`留空跟随实例（${defaults.max_runs === 0 ? '不限' : defaults.max_runs ?? '未读取'}）；0 表示不限。推荐最低 ${recommendedMin} 并发，蜂群式协作不要把独立分支压到单执行者。`}
          error={fieldError === 'max_runs' ? '必须是非负整数；留空表示跟随实例。' : undefined}
        >
          <Input ref={maxRunsRef} aria-label={`${project.name} 的执行者并发`} aria-invalid={fieldError === 'max_runs' ? true : undefined} data-user-invalid={(fieldError === 'max_runs' ? true : undefined) ? 'true' : undefined} type="number" min={0} step={1} inputMode="numeric" enterKeyHint="next" value={draft.max_runs} placeholder="跟随实例"
            onChange={e => { setFieldError(null); setDraft(current => ({ ...current, max_runs: e.target.value })) }} />
        </Field>
        <Field label="指挥官单轮时限" hint={`留空跟随实例（${durationLabel(defaults.round_timeout_seconds)}）；0 表示不限`}>
          <Input aria-label={`${project.name} 的指挥官单轮时限`} spellCheck={false} autoCapitalize="none" enterKeyHint="done" value={draft.round_timeout} placeholder="例如 15m / 90s"
            onChange={e => setDraft(current => ({ ...current, round_timeout: e.target.value }))} />
        </Field>
        <Field
          className="@md:col-span-2"
          label="自动证据上限"
          hint={`留空跟随实例（${instanceAutoEvidenceText}）；0 表示不自动登记；N 表示每个 run 最多额外登记 N 份。显式声明与重复内容不占额度。`}
          error={autoFieldError}
        >
          <Input ref={autoEvidenceRef} aria-label={`${project.name} 的自动证据上限`} aria-invalid={autoFieldError ? true : undefined} data-user-invalid={(autoFieldError ? true : undefined) ? 'true' : undefined} type="number" min={0} step={1} inputMode="numeric" enterKeyHint="done" value={draft.auto_evidence_limit} placeholder="跟随实例"
            onChange={e => { setFieldError(null); setDraft(current => ({ ...current, auto_evidence_limit: e.target.value })) }} />
        </Field>
      </div>
      <p role="status" data-testid="auto-evidence-limit-preview" className={`text-xs leading-4 ${autoProblem ? 'text-warning' : 'text-ink-3'}`}>
        按当前输入：{autoPreview}。{project.auto_evidence_limit_effective != null && `已保存：${autoEvidenceLimitSummary(project.auto_evidence_limit_effective, project.auto_evidence_limit_source)}。`}
      </p>
      {effectiveConcurrency > 0 && effectiveConcurrency < recommendedMin && (
        <p role="status" className="text-xs leading-4 text-warning">
          当前并发 {effectiveConcurrency} 低于推荐的 {recommendedMin}：同一机器上的独立分支会接近串行，多个并行分支很难展开。
        </p>
      )}
      {workerCap > 0 && workerCap < recommendedMin && (
        <p role="status" className="text-xs leading-4 text-warning">
          实例并发上限 {workerCap} 低于推荐最低 {recommendedMin}；所有项目共享这个上限，项目配置再高也会被它限制。
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-4">
        <Button size="sm" variant="soft" onClick={() => void save()} disabled={busy || !dirty} aria-busy={busy}>
          {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
          {busy ? '保存中…' : '保存项目设置'}
        </Button>
        <Button size="sm" variant="ghost" disabled={busy || !dirty} onClick={() => { setDraft(baseline.current); setFieldError(null); setError(''); setNote('') }}>撤销改动</Button>
      </div>
    </fieldset>
    <div aria-live="polite" className="space-y-2">
      {note && <Callout tone="success">{note}</Callout>}
      {error && <Callout tone="destructive">保存失败：{error}</Callout>}
    </div>
  </Panel>
}
