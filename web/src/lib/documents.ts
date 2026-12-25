import { ApiError } from './api.ts'
import { fmtTime } from './format.ts'
import type { DocumentKind } from './types.ts'

export const DOCUMENT_KINDS: readonly DocumentKind[] = ['task', 'constraints']

export const DOCUMENT_META: Record<DocumentKind, { title: string; hint: string; placeholder: string }> = {
  task: {
    title: '任务文档',
    hint: '一份总的任务文档：范围、目标资产、已知条件、要取得的战果与验收口径自然写在一起即可。指挥官与执行者每轮读同一版原文，并据此判断目标是否达成。',
    placeholder: '例如：对授权范围内的 example.com 外网门户开展红队测试，优先打通一条可复现的利用链：拿到可执行命令的 Shell 或等价管理员控制，并留下可复核的原始证据；不修改业务数据，不测试授权范围外的资产。',
  },
  constraints: {
    title: '内置约束',
    hint: '任务文档之外的唯一硬线与清理记录要求。只有操作员能改；指挥官与执行者每轮读到的都是这一版原文。',
    placeholder: '约束（唯一硬线）：不要删除或修改真实数据……',
  },
}

export function recordedTime(value?: string): string | undefined {
  if (!value) return undefined
  if (value.startsWith('0001-01-01')) return undefined
  return value
}

export function revisionLine(revision: {
  revision: number
  updated_at?: string
  updated_by?: string
}): string {
  const at = recordedTime(revision.updated_at)
  return `第 ${revision.revision} 版 · ${at ? fmtTime(at) : '（时间未记录）'} · ${revision.updated_by || '（未记录）'}`
}

export function documentRevisionNote(
  kind: DocumentKind,
  doc: { revision: number; updated_at?: string; updated_by?: string },
): string {
  if (doc.revision <= 0) return '还没在这里改过：显示的是项目里的原文，保存一次就会有第 1 版'
  return revisionLine(doc)
}

export function documentSaveError(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'document_conflict') {
      return '文档已被改过，本次未保存。请先复制草稿，再刷新看当前版。'
    }
    if (error.status === 403) return '只有操作员能改任务文档和内置约束。'
    if (error.code === 'document_invalid') return error.message
    return error.message
  }
  return error instanceof Error ? error.message : String(error)
}
type DocumentBase = { revision: number }

export function draftChange(base: DocumentBase, current: DocumentBase | undefined) {
  if (!current) return '当前文档已不可用。草稿仍保留，可复制后取消编辑。'
  if (base.revision !== current.revision) return `草稿基于第 ${base.revision} 版，当前为第 ${current.revision} 版。`
  return ''
}

export function documentSaveBody(
  doc: DocumentBase,
  text: string,
): { text: string; revision: number } {
  return { text, revision: doc.revision }
}

export function historyMatches(doc: DocumentBase, history: {revisions: {revision: number}[]}) {
  return doc.revision === (history.revisions[0]?.revision ?? 0)
}
