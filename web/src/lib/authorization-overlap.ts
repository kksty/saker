import type { AuthorizationRequest } from './types.ts'

export interface AuthorizationOverlap {
  statusLabel: string
  resolution?: string
  bodyState?: string
  contradicts: boolean
}

const STATUS_LABEL: Record<string, string> = {
  pending: '等你决定',
  resolved: '已处理',
  dismissed: '已驳回',
}

function bodyStateOf(action: string | undefined): string | undefined {
  const text = (action ?? '').trim()
  if (!text.startsWith('【')) return undefined
  const end = text.indexOf('】')
  if (end <= 1) return undefined
  return text.slice(0, end + 1)
}

export function authorizationOverlap(
  request: Pick<AuthorizationRequest, 'status' | 'resolution' | 'resolved_at' | 'action'>,
): AuthorizationOverlap {
  const status = String(request.status ?? '')
  const statusLabel = STATUS_LABEL[status] ?? (status || '状态未记录')
  const resolution = request.resolution?.trim() || undefined
  const resolved = Boolean(request.resolved_at)
  const bodyState = bodyStateOf(request.action)
  const contradicts =
    (status === 'pending' && Boolean(bodyState)) ||
    (status !== 'pending' && Boolean(resolution) && Boolean(resolved) && status !== 'resolved')
  return {
    statusLabel,
    ...(status !== 'pending' && resolution ? { resolution } : {}),
    ...(bodyState ? { bodyState } : {}),
    contradicts,
  }
}

export function authorizationOverlapNote(overlap: AuthorizationOverlap): string {
  if (!overlap.contradicts) return ''
  if (overlap.resolution && overlap.statusLabel === '已驳回') {
    return `状态是「${overlap.statusLabel}」，但你的处理记录是「${overlap.resolution}」：请求被驳回了，相关工作又恢复了。两件事都成立，按需要重新提请求或跟进那条工作。`
  }
  if (overlap.bodyState) {
    return `正文自带状态「${overlap.bodyState}」，而控制台记录仍是「${overlap.statusLabel}」：正文由指挥官写入，状态由平台记录，两者不一致时以状态为准，但请核对这件事是否真的已经发生。`
  }
  return `状态是「${overlap.statusLabel}」，处理记录是「${overlap.resolution ?? '未记录'}」：两者可能指向不同阶段，按现状判断。`
}
