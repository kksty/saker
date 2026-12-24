import type { BoardResponse, Event, WorkerView } from '../../src/lib/types.ts'
import type { FeedRow } from './adapt.ts'
import type { ContextSample } from '../../src/lib/context-history.ts'

export interface WallData {
  projectID: string
  projectName: string
  board: BoardResponse | undefined
  workers: readonly WorkerView[] | undefined
  runEvents: RunEvents | undefined
  feed: readonly FeedRow[]
  slots: readonly (string | null)[]
  contextHistory: readonly ContextSample[]
}

export interface RunEvents {
  runID: string
  historical?: boolean
  total: number
  events: readonly Event[]
}
