import type { BoardResponse, GoalItem } from './types.ts'

export function projectCloseoutGoal(board: BoardResponse | null | undefined): GoalItem | undefined {
  if (!board?.project_paused) return undefined
  return board.goals.open?.[0]
}

export interface ProjectPauseState {
  paused: boolean
  goalOpen: boolean
  projectClosed: boolean
  commanderStoodBy: boolean
  completionParked: boolean
}

export function projectPauseState(
  board: BoardResponse | null | undefined,
  finished: boolean,
): ProjectPauseState {
  const paused = Boolean(board?.project_paused || board?.decider?.paused)
  const goals = board?.goals
  const goalOpen = (goals?.open?.length ?? 0) > 0
  const total = goals?.total ?? 0
  const closed = goals?.closed ?? 0
  const projectClosed = paused && !goalOpen && total - closed > 0
  const commanderStoodBy = paused && board?.project_pause_kind === 'commander_standby' && goalOpen
  const completionParked =
    paused && (projectClosed || board?.project_pause_kind === 'completion_standby' || finished)
  return { paused, goalOpen, projectClosed, commanderStoodBy, completionParked }
}
