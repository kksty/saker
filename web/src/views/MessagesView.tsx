import type { AsyncState } from '@/lib/hooks'
import type { BoardResponse } from '@/lib/types'
import { Messages } from './Messages'

export function MessagesView({
  boardState,
  ...conversation
}: {
  boardState: AsyncState<BoardResponse>
} & Omit<Parameters<typeof Messages>[0], 'boardState'>) {
  return (
    <div className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background">
      <Messages boardState={boardState} {...conversation} />
    </div>
  )
}
