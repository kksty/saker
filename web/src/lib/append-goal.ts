import { ApiError } from './api.ts'
import type {
  AppendGoalErrorBody,
  AppendGoalRequest,
  AppendGoalResult,
} from './types.ts'

export interface AppendGoalDraft {
  start: string
  statement: string
}

export const PAUSE_KIND_LABEL: Readonly<Record<string, string>> = {
  running: '运行中',
  waiting_human: '等待人工',
  waiting_other: '等待意图',
  waiting_action: '等待外部结果',
  waiting_resume: '等待恢复执行',
  completion_standby: '完成待命',
  manual_pause: '人工暂停',
  commander_standby: '指挥官请求停止',
  restart_pause: '平台重启后自动恢复未完成',
  unrecorded: '暂停原因未记录',
  not_started: '新建后尚未开始',
  provider_fault: '模型/凭据故障暂停',
}

export function pauseKindLabel(kind?: string): string {
  if (!kind) return '未知状态'
  return PAUSE_KIND_LABEL[kind] ?? kind
}

export function appendGoalFingerprint(draft: AppendGoalDraft): string {
  return JSON.stringify([draft.statement.trim(), draft.start.trim()])
}

export interface AppendGoalKey {
  fingerprint: string
  key: string
}

export interface PendingAppendGoal { draft: AppendGoalDraft; key: AppendGoalKey; goalId?: string }
type DraftStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
const pendingName = (project: string) => `saker:pending-goal:${project}`

export function loadPendingAppend(storage: DraftStorage, project: string): PendingAppendGoal | null {
  try {
    const value = JSON.parse(storage.getItem(pendingName(project)) ?? 'null') as PendingAppendGoal | null
    if (!value || typeof value.draft?.statement !== 'string' || typeof value.draft?.start !== 'string' || typeof value.key?.key !== 'string') return null
    return value.key.fingerprint === appendGoalFingerprint(value.draft) ? value : null
  } catch { return null }
}

export function savePendingAppend(storage: DraftStorage, project: string, value: PendingAppendGoal | null): void {
  try {
    if (value) storage.setItem(pendingName(project), JSON.stringify(value))
    else storage.removeItem(pendingName(project))
  } catch {   }
}

export function appendGoalKeyFor(
  prev: AppendGoalKey | null,
  draft: AppendGoalDraft,
  generate: () => string,
): AppendGoalKey {
  const fingerprint = appendGoalFingerprint(draft)
  if (prev && prev.fingerprint === fingerprint) return prev
  return { fingerprint, key: generate() }
}

export function randomAppendGoalKey(): string {
  const words = crypto.getRandomValues(new Uint32Array(4))
  return `ag_${Array.from(words, (n) => n.toString(16).padStart(8, '0')).join('')}`
}

export function appendGoalRequest(draft: AppendGoalDraft, key: string): AppendGoalRequest {
  const body: AppendGoalRequest = {
    statement: draft.statement.trim(),
    idempotency_key: key,
  }
  const start = draft.start.trim()
  if (start) body.start = start
  return body
}

export interface AppendGoalFailure {
  goalId?: string
  code: string
  message: string
  hint?: string
  needsHuman: boolean
  retryable: boolean
  pauseReason?: string
}

export function appendGoalFailure(err: unknown): AppendGoalFailure {
  const apiErr = err instanceof ApiError ? err : null
  const body =
    apiErr?.body && typeof apiErr.body === 'object'
      ? (apiErr.body as AppendGoalErrorBody)
      : undefined
  const code = apiErr?.code ?? body?.code ?? ''
  const message = err instanceof Error ? err.message : String(err)
  switch (code) {
    case 'project_fault_paused':
      return {
        code,
        message: body?.goal ? '目标已创建，但模型故障阻止项目恢复。' : '模型服务故障，项目保持暂停。',
        goalId: body?.goal?.id,
        hint: '先修复模型连接，再安全重试；已创建的目标会保留。',
        needsHuman: body?.needs_human ?? true,
        retryable: Boolean(body?.retryable),
        pauseReason: body?.pause_reason,
      }
    case 'resume_failed':
      return {
        code,
        message: '目标已创建，但项目尚未恢复。',
        goalId: body?.goal?.id,
        hint: '请安全重试继续；系统会恢复同一个目标。',
        needsHuman: false,
        retryable: body?.retryable ?? true,
        pauseReason: body?.pause_reason,
      }
    case 'goal_idempotency_conflict':
      return {
        code,
        message: '本次目标与上次提交不同，请核对后重新提交。',
        hint: '本次提交与之前的目标不一致，本次没有新建目标。请核对内容后重新提交。',
        needsHuman: false,
        retryable: false,
      }
    case 'goal_invalid':
      return { code, message, needsHuman: false, retryable: false }
    case 'goal_append_failed':
      return { code, message, needsHuman: false, retryable: Boolean(body?.retryable) }
    default:
      return {
        code,
        message,
        needsHuman: Boolean(body?.needs_human),
        retryable: Boolean(body?.retryable),
        pauseReason: body?.pause_reason,
      }
  }
}

export interface AppendGoalOutcome {
  title: string
  note: string
  created: boolean
  resumed: boolean
  resumedFrom?: string
  deciderWoken: boolean
  pausedAfter: boolean
  pauseKindAfter?: string
}

export function appendGoalOutcome(result: AppendGoalResult): AppendGoalOutcome {
  return {
    title: result.created ? '目标已追加' : '目标已存在（未重复追加）',
    note: result.note ?? '',
    created: result.created,
    resumed: Boolean(result.resumed),
    resumedFrom: result.resumed_from || undefined,
    deciderWoken: Boolean(result.decider_woken),
    pausedAfter: Boolean(result.paused_after),
    pauseKindAfter: result.pause_kind_after,
  }
}

