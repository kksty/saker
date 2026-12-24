export type SessionActivity = 'active' | 'ended' | 'unknown'

export function sessionActivityLabel(value?: string): string {
  switch (value) {
    case 'active':
      return '子会话仍活动'
    case 'ended':
      return '子会话已结束'
    case 'unknown':
      return '子会话观测未知'
    default:
      return ''
  }
}

export function helperActiveCount(run: {
  session_activity?: string
  native_subagent_active?: number
}): number {
  if (run.session_activity) return run.session_activity === 'active' ? 1 : 0
  return run.native_subagent_active ?? 0
}
