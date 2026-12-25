export type GraphEmptyKind = 'project-empty' | 'filtered-empty' | 'no-drawable' | null

export interface GraphEmptyInput {
  hasSnapshot: boolean
  root?: string
  loading: boolean
  error?: string
  facts: number
  intents: number
  goals: readonly { met?: boolean; closed?: boolean }[]
  visible: boolean
}

export function graphEmptyKind(input: GraphEmptyInput): GraphEmptyKind {
  if (!input.hasSnapshot || input.root || input.loading || input.error || input.visible) return null
  if (input.facts === 0 && input.intents === 0 && input.goals.length === 0) return 'project-empty'
  if (input.facts > 0 || input.intents > 0) return 'filtered-empty'
  if (input.goals.some((goal) => goal.met && !goal.closed)) return 'filtered-empty'
  return 'no-drawable'
}
