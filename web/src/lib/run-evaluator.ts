import type { Event } from './types.ts'

export type EvaluatorVerdict = 'pass' | 'fail' | 'error' | 'start' | 'unknown'

export interface EvaluatorResult {
  state: string
  verdict: EvaluatorVerdict
  round?: number
  maxRounds?: number
  reason: string
  text: string
  at?: string
  eventIndex: number
}

const EVAL_STATES = new Set(['eval_start', 'eval_end', 'eval_error'])

export const evaluatorProvenanceText =
  '评估由 harness 用当前模型连接（与执行者同一模型）独立请求执行，不是 JEV；JEV 只作工具裁判/加速，与此处的通过/未通过判定无关。'

function evaluatorState(event: Event): string {
  if (event.state && EVAL_STATES.has(event.state)) return event.state
  if (event.kind !== 'status') return ''
  const match = /^(eval_start|eval_end|eval_error)\b/.exec((event.text ?? '').trim())
  return match ? match[1] : ''
}

export function parseEvaluatorEvent(event: Event, index = -1): EvaluatorResult | null {
  const state = evaluatorState(event)
  if (!state) return null
  const text = (event.text ?? '').trim()
  const rounds = /第\s*(\d+)\s*\/\s*(\d+)\s*轮/.exec(text)
  let verdict: EvaluatorVerdict
  if (state === 'eval_start') verdict = 'start'
  else if (state === 'eval_error') verdict = 'error'
  else if (text.includes('未通过')) verdict = 'fail'
  else if (text.includes('通过')) verdict = 'pass'
  else verdict = 'unknown'
  const reason = text
    .replace(/^eval_(start|end|error)\s*/, '')
    .replace(/第\s*\d+\s*\/\s*\d+\s*轮\s*/, '')
    .replace(/^[：:]\s*(未通过|通过)\s*/, '')
    .replace(/^(未通过|通过)\s*/, '')
    .trim()
  const result: EvaluatorResult = {
    state,
    verdict,
    reason,
    text,
    eventIndex: index,
  }
  if (rounds) {
    result.round = Number(rounds[1])
    result.maxRounds = Number(rounds[2])
  }
  if (event.at) result.at = event.at
  return result
}

export function parseEvaluatorResults(events: Event[]): EvaluatorResult[] {
  const out: EvaluatorResult[] = []
  events.forEach((event, index) => {
    const parsed = parseEvaluatorEvent(event, index)
    if (parsed) out.push(parsed)
  })
  return out
}

export function latestEvaluatorResult(results: EvaluatorResult[]): EvaluatorResult | null {
  for (let i = results.length - 1; i >= 0; i--) {
    if (results[i].verdict !== 'start') return results[i]
  }
  return results.length > 0 ? results[results.length - 1] : null
}

export function evaluatorVerdictLabel(result: EvaluatorResult): string {
  switch (result.verdict) {
    case 'pass':
      return '评估通过'
    case 'fail':
      return '评估未通过'
    case 'error':
      return '评估错误'
    case 'start':
      return '评估进行中'
    default:
      return '评估无结论'
  }
}

export function evaluatorBadgeVariant(
  result: EvaluatorResult,
): 'success' | 'warning' | 'danger' | 'info' | 'muted' {
  switch (result.verdict) {
    case 'pass':
      return 'success'
    case 'fail':
      return 'warning'
    case 'error':
      return 'danger'
    case 'start':
      return 'info'
    default:
      return 'muted'
  }
}

export function evaluatorRoundText(result: EvaluatorResult): string {
  if (result.round === undefined && result.maxRounds === undefined) return ''
  const round = result.round ?? '?'
  const max = result.maxRounds ?? '?'
  return `第${round}/${max}轮`
}

export function evaluatorSummaryText(result: EvaluatorResult): string {
  if (result.reason) return result.reason
  switch (result.verdict) {
    case 'pass':
      return '宿主判定本轮达到验收条件。'
    case 'fail':
      return '宿主判定本轮未达到验收条件，但没有给出原因。'
    case 'error':
      return '评估器自身失败，本轮没有被判定。'
    case 'start':
      return '评估已开始，等待本轮结论。'
    default:
      return '状态文本里没有可判定的结论。'
  }
}
