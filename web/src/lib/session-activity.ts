// The observed state of a run's subagent sessions, as reported by the backend.
//
// "active" comes from a child turn still being open, "ended" from every observed
// child finishing, and "unknown" from a delegation call whose child session has
// not been observed. It is not a tool-call count: the legacy
// native_subagent_active field is only a fallback for rows written before the
// backend observed real session state.

export type SessionActivity = 'active' | 'ended' | 'unknown'

/** The console sentence for a recorded state; '' when the run never delegated. */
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

/**
 * Whether the helper pulse should run. A recorded session state wins over the
 * legacy counter (which is 0 on new rows and can be stale on old ones); without
 * one, the counter keeps historical rows meaningful.
 */
export function helperActiveCount(run: {
  session_activity?: string
  native_subagent_active?: number
}): number {
  if (run.session_activity) return run.session_activity === 'active' ? 1 : 0
  return run.native_subagent_active ?? 0
}
