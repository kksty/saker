import type { HTTPFlowRecord } from './types.ts'

export function bodyPreview(base64 = '', limit = 65536): {text: string; size: number; truncated: boolean; binary: boolean} {
  const bytes = Uint8Array.from(atob(base64), c => c.charCodeAt(0))
  const prefix = bytes.subarray(0, limit)
  try {
    const text = new TextDecoder('utf-8', {fatal:true}).decode(prefix, {stream:bytes.length > limit})
    if (text.includes('\u0000')) throw new Error('binary')
    return {text, size:bytes.length, truncated:bytes.length > limit, binary:false}
  } catch {
    return {text:Array.from(prefix, b => b.toString(16).padStart(2, '0')).join(' '), size:bytes.length, truncated:bytes.length > limit, binary:true}
  }
}

export interface CapturePreviewFlags {
  previewOnly: boolean
  truncated: boolean
  partial: boolean
}

export function capturePreviewFlags(
  record: Pick<HTTPFlowRecord, 'preview_only' | 'truncated'> & { error?: string },
): CapturePreviewFlags {
  const error = (record.error ?? '').toLowerCase()
  const previewOnly = record.preview_only === true || error.includes('preview only')
  const truncated = record.truncated === true || error.includes('body truncated')
  return { previewOnly, truncated, partial: previewOnly || truncated }
}

export function capturePreviewBadge(flags: CapturePreviewFlags): string {
  if (flags.previewOnly && flags.truncated) return '仅预览 · 已截断'
  if (flags.previewOnly) return '仅预览'
  if (flags.truncated) return '已截断'
  return ''
}

export function capturePreviewNote(flags: CapturePreviewFlags): string {
  const notes: string[] = []
  if (flags.previewOnly) {
    notes.push(
      '仅预览：扫描节点没有保存这次交换的完整正文（traffic.body_storage 不是 disk）。默认只生成最多 4 KiB 的预览；在 cyber.yaml 开启 traffic.body_storage=disk 后才会保留完整正文。',
    )
  }
  if (flags.truncated) {
    notes.push(
      '已截断：保存的正文比实际观测到的短（受单条 8 MiB 上限或磁盘预算限制）。不要把这里的字节数当作完整响应长度；需要原文时请在宿主侧调整 traffic 限制后重放。',
    )
  }
  return notes.join(' ')
}
