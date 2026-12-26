import type { BoardResponse, GoalItem } from './types.ts'

export function currentOpenGoal(goals: BoardResponse['goals'] | undefined): GoalItem | undefined {
  if (!goals) return undefined
  const currentID = goals.current_goal_id
  if (currentID) {
    return goals.open?.find((goal) => goal.id === currentID) ?? { id: currentID, statement: '' }
  }
}

export function projectCloseoutGoal(board: BoardResponse | null | undefined): GoalItem | undefined {
  if (!board?.project_actions?.state.paused) return undefined
  return currentOpenGoal(board.goals)
}

export interface ProjectWorkState {
  completed: boolean
  idle: boolean
}

export function projectWorkState(board: BoardResponse | null | undefined): ProjectWorkState {
  const facts = board?.project_actions?.facts
  const completed = facts?.completion_ready === true
  return { completed, idle: completed && facts?.completion_idle === true }
}
