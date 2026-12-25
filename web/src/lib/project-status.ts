import type { BoardResponse, ProjectAction, ProjectActions, ProjectNote } from './types.ts'

export interface ProjectStatusSummary {
  paused: boolean
  reason: string
  kind: string
  goalsMet: number
  goalsTotal: number
  directionsPending: number | undefined
  directionsBlocked: number
  waiting: number
  failedRuns: number
  running: number
  notes: ProjectNote[]
  resume?: ProjectAction
  pause?: ProjectAction
  nextStep: string
}

function actionOf(contract: ProjectActions | undefined, id: string): ProjectAction | undefined {
  return contract?.actions.find((action) => action.id === id)
}

export function pendingCount(total: number | undefined, excluded = 0): number | undefined {
  if (typeof total !== 'number' || !Number.isFinite(total) || !Number.isFinite(excluded)) return undefined
  return Math.max(0, total - excluded)
}

export function projectStatusSummary(
  board: BoardResponse | null | undefined,
): ProjectStatusSummary | undefined {
  if (!board) return undefined
  const contract = board.project_actions
  const paused = contract ? contract.state.paused : Boolean(board.project_paused || board.decider.paused)
  const reason = paused ? (contract?.state.reason ?? board.decider.paused_reason ?? '').trim() : ''
  const goalsMet = contract ? contract.facts.goals_met : board.goals.met
  const goalsTotal = contract ? contract.facts.goals_total : board.goals.total
  const directionsPending = contract
    ? pendingCount(
        contract.facts.pending_directions,
        (contract.facts.running_directions ?? 0) + (board.intents.waiting ?? 0),
      )
    : pendingCount(board.intents.pending, board.intents.stopped)
  const frontier = board.frontier ?? []
  const directionsBlocked = frontier.filter((item) => (item.blocked_on?.length ?? 0) > 0).length
  const waiting = typeof board.intents.waiting === 'number' ? board.intents.waiting : board.waiting_intents?.length ?? 0
  const failedRuns = board.runs.failed
  const running = board.runs.running
  const notes = contract?.notes ?? []
  const resume = actionOf(contract, 'resume')
  const pause = actionOf(contract, 'pause')

  let nextStep: string
  if (notes.length > 0) {
    nextStep = notes.map((note) => note.text).join('；')
  } else if (paused) {
    nextStep = resume
      ? resume.reason
      : `${reason ? `暂停中：${reason}。` : '暂停中。'}点「继续项目」恢复决策。`
  } else if (failedRuns > 0) {
    nextStep = `有 ${failedRuns} 个失败运行：先去「运行」看那一轮的错误，再决定是否重试。`
  } else if (directionsBlocked > 0) {
    nextStep = `有 ${directionsBlocked} 个意图的前提需要核对。可在图谱查看对应事实。`
  } else if (waiting > 0) {
    nextStep = `${waiting} 个意图在等人工操作或外部动作，已让出并发槽位。`
  } else if (directionsPending === undefined) {
    nextStep = '待派意图数量未上报。'
  } else if (directionsPending > 0) {
    nextStep = `${directionsPending} 个意图待派发：指挥官下一轮会处理。`
  } else if (running > 0) {
    nextStep = `${running} 个 run 在跑：等这一轮结束，或直接下发一条新指令。`
  } else {
    nextStep = '没有排队、没有阻塞：下发一条指令，或到「项目文档」补充任务与目标。'
  }

  return {
    paused,
    reason,
    kind: contract?.state.kind ?? board.project_pause_kind ?? '',
    goalsMet,
    goalsTotal,
    directionsPending,
    directionsBlocked,
    waiting,
    failedRuns,
    running,
    notes,
    resume,
    pause,
    nextStep,
  }
}
