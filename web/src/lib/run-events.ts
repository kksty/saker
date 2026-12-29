import type { Event } from './types.ts'

export interface EventGroup { key: string; turn: number; indices: number[]; call?: Event; result?: Event }

export function groupRunEvents(events: Event[]): EventGroup[] {
  const groups: EventGroup[] = []
  let turn = 0
  const sessions = new Map<string, Map<string, EventGroup>>()
  const keys = new Map<string, number>()
  events.forEach((event, index) => {
    const session = event.session_id ?? ''
    const byCall = sessions.get(session) ?? new Map<string, EventGroup>()
    sessions.set(session, byCall)
    if (event.kind === 'turn_started') {
      turn++
      byCall.clear()
    }
    const raw = event.raw as { tool_call?: { id?: string }; tool_result?: { call_id?: string } } | undefined
    const callID = event.call_id || raw?.tool_call?.id || raw?.tool_result?.call_id
    const callKey = callID && JSON.stringify([event.turn_id ?? '', callID])
    if (event.kind === 'tool_result' && callKey) {
      const group = byCall.get(callKey)
      if (group && !group.result) {
        group.indices.push(index)
        group.result = event
        return
      }
    }
    const base = event.event_id || JSON.stringify([session, event.kind, event.turn_id, callID, event.at || index])
    const occurrence = keys.get(base) ?? 0
    keys.set(base, occurrence + 1)
    const group: EventGroup = { key: occurrence ? `${base}:${occurrence}` : base, turn, indices: [index] }
    if (event.kind === 'tool_call') {
      group.call = event
      if (callKey) byCall.set(callKey, group)
    }
    groups.push(group)
  })
  return groups
}

export function eventArguments(event: Event): unknown {
  const raw=event.raw as {tool_call?:{arguments?:unknown};arguments?:unknown}|undefined
  const argumentsValue=raw?.tool_call?.arguments ?? raw?.arguments
  if(typeof argumentsValue==='string'){
    try {return JSON.parse(argumentsValue)}catch{return argumentsValue}
  }
  return argumentsValue ?? event.raw
}

export type EventOutcome = 'ok' | 'failed' | 'unknown'

export function eventOutcome(event: Event): EventOutcome {
  if(event.kind==='error'||event.kind==='warning')return 'failed'
  if(event.kind==='tool_result'){
    if(event.ok===true)return 'ok'
    if(event.ok===false)return 'failed'
    return 'unknown'
  }
  if (event.kind === 'turn_ended') {
    if (event.ok === false) return 'failed'
    const reason = event.stop_reason
    if (reason && !['completed', 'done', 'end_turn'].includes(reason)) return 'failed'
  }
  return 'ok'
}

export function eventFailed(event: Event): boolean {
  return eventOutcome(event)==='failed'
}

export function runEventMetrics(events: Event[]) {
  const completed=events.filter(e=>e.kind==='tool_result')
  const timestamps=events.map(e=>Date.parse(e.at)).filter(Number.isFinite)
  const seconds=timestamps.length>1?(Math.max(...timestamps)-Math.min(...timestamps))/1000:0
  return {events:events.length,perMinute:seconds>0?Math.round(events.length*60/seconds):undefined,completed:completed.length,failures:completed.filter(eventFailed).length,unknown:completed.filter(e=>eventOutcome(e)==='unknown').length}
}

export function filterEventGroups(
  groups: EventGroup[], events: Event[], filter: string, query: string, focusIndex: number | null,
): EventGroup[] {
  const term = query.trim().toLowerCase()
  return groups.filter(group => {
    if (focusIndex !== null && group.indices.includes(focusIndex)) return true
    const inCategory = filter === 'all' || group.indices.some(index => {
      const event = events[index]
      if (filter === 'errors') return eventFailed(event)
      if (filter === 'input') return ['input', 'prompt', 'injected'].includes(event.kind)
      return event.kind === 'injected' || event.state?.includes('compact') || event.kind === 'state'
    })
    return inCategory && (!term || group.indices.some(index => {
      const event = events[index]
      return [event.text, event.kind, event.tool, event.call_id, event.event_id, event.role]
        .some(value => value?.toLowerCase().includes(term))
    }))
  })
}
