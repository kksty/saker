import type { AuthorizationRequest, Goal, OperatorInbox } from './types.ts'

export function findAuthorization(
  inbox: OperatorInbox | undefined,
  requestID: string | null | undefined,
): AuthorizationRequest | undefined {
  if (!inbox || !requestID) return undefined
  return (
    inbox.authorization.find((request) => request.id === requestID) ??
    inbox.recent?.find((request) => request.id === requestID)
  )
}

export function findGoal(goals: Goal[] | undefined, goalID: string | null | undefined): Goal | undefined {
  if (!goals || !goalID) return undefined
  return goals.find((goal) => goal.id === goalID)
}
