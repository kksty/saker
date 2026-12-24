import type { DeciderStatus } from './types'
import { fmtTime } from './format.ts'

export const PHASE_LABEL: Record<string, string> = {
  loading: '连线中',
  idle: '空闲',
  debounce: '去抖',
  board: '读项目图谱',
  model: '思考中',
  tool: '调用工具',
  apply: '执行动作',
  paused: '已暂停',
  blocked: '未就绪',
}

const ACTIVE_PHASES = new Set(['debounce', 'board', 'model', 'tool', 'apply'])

export function phaseOf(dec?: DeciderStatus): string {
  if (!dec) return 'loading'
  if (dec.paused) return 'paused'
  if (!dec.enabled) return 'blocked'
  return dec.activity?.phase || 'idle'
}

export function isPhaseActive(phase: string): boolean {
  return ACTIVE_PHASES.has(phase)
}

export function phaseProgress(seconds: number): number {
  if (seconds <= 0) return 0
  return Math.min(90, 100 * (1 - Math.exp(-seconds / 15)))
}

export function phaseDetail(dec?: DeciderStatus): string {
  if (!dec) return '等待平台返回 board'
  const activity = dec.activity
  return (
    activity?.detail ||
    (dec.last_error ? `上一轮出错：${dec.last_error}` : '') ||
    (dec.enabled ? '等待下一次唤醒' : '指挥官未启用（检查模型配置或 --no-decider）')
  )
}

export function deadlineLabel(
  deadline: DeciderStatus['deadline'] | undefined,
  now: number = Date.now(),
): { text: string; overdue: boolean } | undefined {
  if (!deadline?.due_at) return undefined
  const due = Date.parse(deadline.due_at)
  if (!Number.isFinite(due)) return undefined
  const overdue = due <= now
  const minutes = Math.round(Math.abs(due - now) / 60_000)
  const distance =
    minutes < 1 ? '不到 1 分钟' : minutes < 60 ? `${minutes} 分钟` : `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分`
  return { text: `自设截止 ${fmtTime(deadline.due_at)}（${overdue ? '已到' : '剩余'} ${distance}）`, overdue }
}
