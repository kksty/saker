import type { IOAObservations } from '@/lib/types'
import { stepID } from './model.ts'

type Conversation = Pick<IOAObservations, 'messages' | 'participants'>

export interface MessagePair {
  from: string
  to: string
}

export interface MessagePulse extends MessagePair {
  startedAt: number
}

export const MESSAGE_PULSE_MS = 760
const MAX_VISIBLE_PULSES = 6

export function newMessagePairs(previous: Conversation | undefined, current: Conversation, live: boolean): MessagePair[] {
  if (!previous || !live || !current.participants) return []
  const keyOf = (message: NonNullable<Conversation['messages']>[number]) => message.ioa_message_id || message.event_id
  const seen = new Set(previous.messages?.map(keyOf))
  const pairs: MessagePair[] = []
  for (const message of current.messages ?? []) {
    const key = keyOf(message)
    if (!key || seen.has(key)) continue
    seen.add(key)
    const sender = message.from && current.participants[message.from]
    const recipient = message.to && current.participants[message.to]
    if (!sender || !recipient || sender.kind !== 'intent' || recipient.kind !== 'intent') continue
    if (!sender.intent_id || !recipient.intent_id || sender.intent_id === recipient.intent_id) continue
    pairs.push({ from: stepID(sender.intent_id), to: stepID(recipient.intent_id) })
  }
  return pairs
}

export function queueMessagePulses(current: MessagePulse[], pairs: readonly MessagePair[], now: number): MessagePulse[] {
  const next = current.filter(pulse => now - pulse.startedAt < MESSAGE_PULSE_MS)
  for (const pair of pairs) {
    if (next.some(pulse => pulse.from === pair.from && pulse.to === pair.to)) continue
    next.push({ ...pair, startedAt: now })
    if (next.length > MAX_VISIBLE_PULSES) next.shift()
  }
  return next
}
