// Display helpers for the on-demand local host diagnostics panel. The server
// classifies each failed layer with a machine code and a fixed sentence; this
// module turns them into short console labels and keeps the "unknown" states
// distinct from false/zero. It renders no configuration path, credential or raw
// configuration because the server never sends one.

import type {
  HostDiagnosticBuild,
  HostDiagnostics,
  HostDiagnosticHub,
  HostDiagnosticManifest,
  HostDiagnosticProblem,
  HostDiagnosticScanScope,
} from './types'

/**
 * Human label for one failed/unknown layer. The code stays visible because the
 * fix differs per code: start the host (unreachable), add permission
 * (unauthorized), upgrade the build (endpoint_missing), wait/retry (timeout),
 * or accept that the Hub did not report the value (version_empty).
 */
export function diagnosticProblemText(problem?: HostDiagnosticProblem): string {
  if (!problem) return ''
  const reason = problem.reason?.trim() || '保持未知'
  switch (problem.code) {
    case 'unreachable':
      return `宿主不可达：${reason}`
    case 'timeout':
      return `读取超时：${reason}`
    case 'unauthorized':
      return `没有读取权限：${reason}`
    case 'endpoint_missing':
      return `接口缺失：${reason}`
    case 'version_empty':
      return `版本为空：${reason}`
    case 'decode_failed':
      return `回复无法解析：${reason}`
    case 'host_unavailable':
      return `诊断不可用：${reason}`
    case 'rejected':
      return `宿主拒绝读取：${reason}`
    case 'unavailable':
      return `不可用：${reason}`
    case 'read_failed':
      return `读取失败：${reason}`
    default:
      return reason
  }
}

/** Saker process build line, e.g. "v0.3.1 · abcdef123456（干净） · go1.27.3". */
export function sakerBuildLabel(build: HostDiagnosticBuild): string {
  if (!build.available) {
    return diagnosticProblemText(build.problem) || 'Saker 构建信息不可用'
  }
  const parts: string[] = [build.version?.trim() || '未标记版本']
  if (build.revision?.trim()) {
    const revision = build.revision.trim().slice(0, 12)
    if (build.dirty === true) parts.push(`${revision}（有未提交改动）`)
    else if (build.dirty === false) parts.push(`${revision}（干净）`)
    else parts.push(revision)
  }
  if (build.go_version?.trim()) parts.push(build.go_version.trim())
  if (build.build_tags?.trim()) parts.push(`tags ${build.build_tags.trim()}`)
  return parts.join(' · ')
}

/** Config-loaded state; undefined is "the Hub did not report it", not false. */
export function configLoadedLabel(loaded?: boolean): string {
  if (loaded === true) return '已载入'
  if (loaded === false) return '未载入'
  return '未知（Hub 未报告该字段）'
}

/** Tri-state boolean label used for LLM availability / API key configured. */
export function reportedBoolLabel(value: boolean | undefined, yes: string, no: string): string {
  if (value === true) return yes
  if (value === false) return no
  return '未知（Hub 未报告该字段）'
}

/** Hub version; empty stays explicitly unknown instead of borrowing another layer. */
export function hubVersionLabel(hub: HostDiagnosticHub): string {
  const version = hub.version?.trim()
  if (version) return version
  return '未知（Hub 未报告版本）'
}

/** Capability list the Hub declares, or an explicit "not declared". */
export function manifestCapabilityLabel(manifest: HostDiagnosticManifest): string {
  const capabilities = manifest.capabilities ?? []
  if (capabilities.length === 0) return '未声明能力'
  return capabilities.map(capability => capability.id?.trim() || capability.title?.trim() || '未命名').join('、')
}

/** Product declaration identity; empty fields stay unknown. */
export function manifestProductLabel(manifest: HostDiagnosticManifest): string {
  const product = manifest.product?.trim() || '产品未声明'
  const version = manifest.version?.trim() || '版本未声明'
  return `${product} · ${version}`
}

/**
 * One sentence stating the declaration is Hub-only. The scan node has no
 * /api/manifest route, so the Hub declaration must never be shown as the scan's.
 */
export function scanScopeLabel(scan: HostDiagnosticScanScope): string {
  return scan.note?.trim() || 'scan 节点不提供 /api/manifest；产品声明只代表 Hub。'
}

/** Whether the panel should show a warning strip for a layer. */
export function layerNeedsAttention(available: boolean, problem?: HostDiagnosticProblem): boolean {
  return !available || problem !== undefined
}

export function modelIdentityLabel(value: HostDiagnostics['saved']) {
  if (!value?.available) return '未知'
  return [value.provider, value.model].filter(Boolean).join(' / ') || '未指定'
}
