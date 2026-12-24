import type {
  Event,
  GuardrailPendingItem,
  GuardrailResolveResult,
  OperatorInboxGuardrail,
} from './types.ts'

export type GuardrailStateTone = 'success' | 'warning' | 'muted' | 'info' | 'outline'

export function guardrailStateLabel(state: string | undefined, count = 0): string {
  switch (state) {
    case 'available':
      return count > 0 ? `${count} 项待审批` : '已查询，暂无待审批'
    case 'unavailable':
      return '不可用'
    case 'never_checked':
    case '':
    case undefined:
      return '未查询'
    default:
      return state
  }
}

export function guardrailStateReason(
  summary: { state?: string; reason?: string } | undefined,
): string {
  if (summary?.reason?.trim()) return summary.reason.trim()
  switch (summary?.state) {
    case 'available':
      return '已读取宿主的待审批清单。'
    case 'unavailable':
      return '宿主没有启用工具审批（guardrail/JEV），或当前没有可读取的会话。'
    case 'never_checked':
    case undefined:
      return '还没有读取过工具审批；展开或刷新后会向宿主查询一次。'
    default:
      return ''
  }
}

export function guardrailStateVariant(
  state: string | undefined,
  count = 0,
): 'success' | 'warning' | 'muted' | 'info' | 'outline' {
  switch (state) {
    case 'available':
      return count > 0 ? 'warning' : 'success'
    case 'unavailable':
      return 'muted'
    case 'never_checked':
    case '':
    case undefined:
      return 'outline'
    default:
      return 'info'
  }
}

export function guardrailItemTitle(item: GuardrailPendingItem): string {
  return item.tool?.trim() || item.kind?.trim() || '未命名工具调用'
}

export function guardrailArgumentsText(item: GuardrailPendingItem, limit = 1200): string {
  let text = ''
  if (item.arguments !== undefined && item.arguments !== null) {
    try {
      text = JSON.stringify(item.arguments, null, 2)
    } catch {
      text = String(item.arguments)
    }
  } else if (item.arguments_text?.trim()) {
    text = item.arguments_text.trim()
  }
  if (!text.trim()) return '（无参数）'
  return text.length > limit ? `${text.slice(0, limit)}…` : text
}

export function guardrailExpiry(
  expiresAt: string | undefined,
  now = Date.now(),
): { label: string; expired: boolean; known: boolean } {
  if (!expiresAt) return { label: '无到期时间', expired: false, known: false }
  const at = Date.parse(expiresAt)
  if (!Number.isFinite(at)) return { label: '到期时间无效', expired: false, known: false }
  const remaining = at - now
  if (remaining <= 0) return { label: '已过期', expired: true, known: true }
  const seconds = Math.ceil(remaining / 1000)
  if (seconds < 60) return { label: `剩余 ${seconds}s`, expired: false, known: true }
  const minutes = Math.ceil(remaining / 60_000)
  if (minutes < 60) return { label: `剩余 ${minutes} 分钟`, expired: false, known: true }
  return { label: `剩余 ${Math.ceil(remaining / 3_600_000)} 小时`, expired: false, known: true }
}

export function guardrailItemKey(item: GuardrailPendingItem): string {
  return `${item.session_id}/${item.operation_id}`
}

export function guardrailResolveNotice(result: GuardrailResolveResult): {
  tone: 'success' | 'warning' | 'destructive'
  text: string
} {
  const action = result.approve ? '批准' : '拒绝'
  switch (result.state) {
    case 'resolved':
      return { tone: 'success', text: `已${action}该工具调用。宿主已解除拦截，会话会继续本轮。` }
    case 'failed':
      return {
        tone: 'warning',
        text: `宿主没有接受这次${action}：${result.reason?.trim() || '可能已过期或已由别处处理'}`,
      }
    case 'unavailable':
      return { tone: 'warning', text: `工具审批暂不可用：${result.reason?.trim() || '宿主或 guardrail 命名空间不可达'}` }
    default:
      return { tone: 'warning', text: `审批结果未确认（state=${result.state}）${result.reason ? `：${result.reason}` : ''}` }
  }
}

export function guardrailSessionShort(sessionID: string): string {
  return sessionID.length > 12 ? `${sessionID.slice(0, 12)}…` : sessionID
}

export type GuardrailAction = 'record' | 'review' | 'block' | 'unknown'

export interface GuardrailEventView {
  action: GuardrailAction
  tool: string
  reason: string
  state?: string
  operationID?: string
  callID?: string
}

const GUARDRAIL_EVENT_KINDS = new Set(['guardrail_decision', 'guardrail_review'])
const guardrailTextPattern = /^guardrail\s+(record|review|block)\b\s*(.*)$/i

export function parseGuardrailEvent(event: Event): GuardrailEventView | null {
  if (!GUARDRAIL_EVENT_KINDS.has(event.kind)) return null
  const text = (event.text ?? '').trim()
  const textMatch = guardrailTextPattern.exec(text)
  const rawAction = (event.guardrail_action ?? textMatch?.[1] ?? '').toLowerCase()
  const action: GuardrailAction =
    rawAction === 'record' || rawAction === 'review' || rawAction === 'block' ? rawAction : 'unknown'
  let tool = event.guardrail_tool?.trim() ?? ''
  let reason = event.guardrail_reason?.trim() ?? ''
  if (textMatch) {
    const body = textMatch[2].trim()
    if (!tool || !reason) {
      const split = /^([^\s：:]+)\s*(?:[：:]\s*(.*))?$/.exec(body)
      if (split) {
        if (!tool) tool = split[1]
        if (!reason) reason = split[2]?.trim() ?? ''
      } else if (!reason) {
        reason = body
      }
    }
  }
  if (!reason && !tool && !textMatch) reason = text
  const view: GuardrailEventView = { action, tool, reason }
  if (event.guardrail_state?.trim()) view.state = event.guardrail_state.trim()
  if (event.guardrail_operation_id?.trim()) view.operationID = event.guardrail_operation_id.trim()
  if (event.guardrail_call_id?.trim()) view.callID = event.guardrail_call_id.trim()
  return view
}

export function guardrailActionVariant(action: GuardrailAction): 'muted' | 'warning' | 'danger' {
  switch (action) {
    case 'block':
      return 'danger'
    case 'review':
      return 'warning'
    default:
      return 'muted'
  }
}

export function guardrailActionLabel(action: GuardrailAction): string {
  switch (action) {
    case 'record':
      return '记录'
    case 'review':
      return '复核'
    case 'block':
      return '阻断'
    default:
      return '未标注动作'
  }
}

export function guardrailCallEventIndex(events: Event[], callID: string): number {
  const wanted = callID.trim()
  if (!wanted) return -1
  for (let i = 0; i < events.length; i++) {
    const event = events[i]
    if (event.call_id?.trim() === wanted) return i
    if (event.guardrail_call_id?.trim() === wanted) return i
  }
  return -1
}

export function guardrailEventStateLabel(state?: string): string {
  switch (state) {
    case 'pending':
      return '待审批'
    case 'approved':
      return '已批准'
    case 'rejected':
      return '已拒绝'
    case 'expired':
      return '已过期'
    case 'canceled':
      return '已取消'
    case '':
    case undefined:
      return ''
    default:
      return state
  }
}
