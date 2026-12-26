import type { BoardResponse, GoalItem } from './types.ts'

export function currentOpenGoal(goals: BoardResponse['goals'] | undefined): GoalItem | undefined {
  if (!goals) return undefined
  const currentID = goals.current_goal_id
  if (currentID) {
    return goals.open?.find((goal) => goal.id === currentID) ?? { id: currentID, statement: '' }
  }
  return goals.open?.[0]
}

export function projectCloseoutGoal(board: BoardResponse | null | undefined): GoalItem | undefined {
  if (!board?.project_paused) return undefined
  return currentOpenGoal(board.goals)
}

export interface ProjectWorkState {
  completed: boolean
  idle: boolean
}

export function projectWorkState(board: BoardResponse | null | undefined): ProjectWorkState {
  if (!board) return { completed: false, idle: false }
  const facts = board.project_actions?.facts
  if (facts) {
    return {
      completed: facts.completion_ready === true,
      idle: facts.completion_idle === true,
    }
  }
  const goals = board.goals
  const closed = goals?.closed ?? 0
  const active = (goals?.total ?? 0) - closed
  const completed =
    active > 0 &&
    (goals?.met ?? 0) >= active &&
    (goals?.open?.length ?? 0) === 0 &&
    (goals?.needs_review_total ?? 0) === 0
  if (!completed) return { completed: false, idle: false }

  const intents = board.intents
  const idle =
    intents != null &&
    intents.running === 0 &&
    (intents.waiting ?? 0) === 0 &&
    Math.max(0, intents.pending - (intents.stopped ?? 0)) === 0 &&
    (board.runs?.running ?? 0) === 0
  return { completed: true, idle }
}
