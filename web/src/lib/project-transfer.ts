// Export/import receipts for whole-project transfer (docs/07 §3).
//
// The export handler returns the package's manifest and the import handler
// returns the manifest it accepted. Neither response proves the browser saved
// the file, and a 201 does not prove the restore is complete:
// `manifest.missing` names originals the exporter already could not find. The
// receipt therefore states what is actually known at each step:
//   - the server generated / accepted the package (response received),
//   - the browser was asked to download it (export only; saved = unknown),
//   - the restore was verified in an isolated directory (never claimed here).
//
// The import receipt is stored by project id in sessionStorage so it stays
// visible after gotoProject(), following AppendGoalDialog's pending-receipt
// pattern. Restricted storage only loses the post-redirect receipt; it must
// never make a successful import look failed or a failed import look imported.

import { fmtBytes, fmtInt, fmtTime } from './format.ts'
import type { ProjectExportManifest, ProjectExportResult, ProjectImportResult, ProjectInfo } from './types.ts'

export type TransferKind = 'export' | 'import'

export interface ProjectTransferReceipt {
  kind: TransferKind
  /** Package file name; export only (an uploaded file has no server-side name). */
  name?: string
  /** Project the receipt belongs to; import receipts are stored under it. */
  projectId: string
  projectName: string
  /** Export only: the download request was handed to the browser. The file may
   *  or may not have been saved; the page cannot tell. */
  downloadRequested?: boolean
  /** Console clock when the receipt was recorded, not the package's exported_at. */
  recordedAt: string
  manifest: ProjectExportManifest
}

export interface TransferStage {
  key: 'generated' | 'imported' | 'download' | 'restore'
  label: string
  detail: string
  /** done = observed here; unknown = this page cannot confirm it, and says so. */
  state: 'done' | 'unknown'
}

export const TRANSFER_RECEIPT_PREFIX = 'saker:project-transfer:'

export function receiptStorageKey(projectId: string): string {
  return `${TRANSFER_RECEIPT_PREFIX}${projectId}`
}

type ReceiptStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value)
}

function isManifest(value: unknown): value is ProjectExportManifest {
  if (!isRecord(value)) return false
  if (typeof value.format !== 'string' || typeof value.version !== 'number') return false
  if (typeof value.exported_at !== 'string') return false
  if (!isRecord(value.project) || typeof value.project.id !== 'string' || typeof value.project.name !== 'string') return false
  const counts = value.counts
  if (!isRecord(counts)) return false
  for (const key of ['intents', 'facts', 'evidence', 'runs', 'files', 'bytes'] as const) {
    if (typeof counts[key] !== 'number') return false
  }
  if (!Array.isArray(value.files)) return false
  if (value.missing !== undefined) {
    if (!Array.isArray(value.missing) || !value.missing.every((uri) => typeof uri === 'string')) return false
  }
  return true
}

/** The recorded gaps exactly as the server listed them; never filtered or filled. */
export function manifestMissing(manifest: ProjectExportManifest): string[] {
  return Array.isArray(manifest.missing) ? manifest.missing : []
}

export function transferCounts(manifest: ProjectExportManifest): { label: string; value: string }[] {
  const counts = manifest.counts
  return [
    { label: '意图', value: fmtInt(counts.intents) },
    { label: '事实', value: fmtInt(counts.facts) },
    { label: '证据', value: fmtInt(counts.evidence) },
    { label: '运行', value: fmtInt(counts.runs) },
    { label: '文件', value: fmtInt(counts.files) },
    { label: '大小', value: counts.bytes > 0 ? fmtBytes(counts.bytes) : '0 B' },
  ]
}

export function transferVersionLabel(version: number): string {
  return `格式版本 ${version}`
}

/** `清单记录了 N 个已知缺失原件…` or the explicit no-known-gaps answer. */
export function transferMissingSummary(manifest: ProjectExportManifest): string {
  const missing = manifestMissing(manifest)
  if (missing.length === 0) {
    return '清单没有已知缺失项（导出时未记录缺失，不等于已核验恢复）'
  }
  return `清单记录了 ${fmtInt(missing.length)} 个已知缺失原件（导出时已不在，导入无法补回）`
}

export function transferTitle(receipt: ProjectTransferReceipt): string {
  return receipt.kind === 'export'
    ? '项目包已生成（服务端）'
    : '项目包已导入，恢复结果未核验'
}

/**
 * The three states the operator must not conflate: server side done, browser
 * download requested (not confirmed saved), restore verified (not done here).
 */
export function transferStages(receipt: ProjectTransferReceipt): TransferStage[] {
  const missing = manifestMissing(receipt.manifest).length
  const gapDetail = missing > 0
    ? `清单记录了 ${fmtInt(missing)} 个已知缺失原件（导出时已不在，导入无法补回）；请对照清单定位。`
    : '清单没有已知缺失项，但这不等于原件齐全。'
  if (receipt.kind === 'export') {
    return [
      {
        key: 'generated',
        label: '服务端：项目包已生成',
        detail: `${receipt.name ? `包 ${receipt.name}；` : ''}导出清单来自服务端响应，只说明生成步骤完成。`,
        state: 'done',
      },
      {
        key: 'download',
        label: receipt.downloadRequested ? '浏览器：已发起下载请求' : '浏览器：未发起下载请求',
        detail: receipt.downloadRequested
          ? '是否保存到本机由浏览器决定，本页无法确认；请查看浏览器下载记录。'
          : '本页只收到服务端响应，没有向浏览器发起下载。',
        state: 'done',
      },
      {
        key: 'restore',
        label: '恢复：未核验',
        detail: `导出不验证恢复结果；要确认能否恢复，请在空临时目录导入并抽查原件。${gapDetail}`,
        state: 'unknown',
      },
    ]
  }
  return [
    {
      key: 'imported',
      label: '服务端：项目包已接收并解出',
      detail: `项目「${receipt.projectName}」已创建并以暂停状态打开；这只说明接口接受了包。`,
      state: 'done',
    },
    {
      key: 'restore',
      label: '恢复：未核验',
      detail: `导入后恢复是否完整尚未核验，请重开项目并抽查原件。${gapDetail}`,
      state: 'unknown',
    },
  ]
}

/** The manifest's identification rows for the receipt card. `title` keeps the
 *  server's raw exported_at beside the local formatted value so the operator can
 *  check the exact timestamp against the manifest. */
export function transferManifestMeta(receipt: ProjectTransferReceipt): { label: string; value: string; mono?: boolean; title?: string }[] {
  const manifest = receipt.manifest
  const rows: { label: string; value: string; mono?: boolean; title?: string }[] = []
  if (receipt.name) rows.push({ label: '包名', value: receipt.name, mono: true })
  rows.push({ label: '导出时间', value: fmtTime(manifest.exported_at), mono: false, title: manifest.exported_at })
  rows.push({ label: '格式版本', value: transferVersionLabel(manifest.version), mono: true })
  rows.push({ label: '包内项目', value: `${manifest.project.name}（${manifest.project.id}）`, mono: false })
  if (manifest.source_version) rows.push({ label: '来源构建', value: manifest.source_version, mono: true })
  return rows
}

export function buildExportReceipt(
  project: Pick<ProjectInfo, 'id' | 'name'>,
  result: ProjectExportResult,
  downloadRequested: boolean,
  now: Date = new Date(),
): ProjectTransferReceipt {
  return {
    kind: 'export',
    name: result.name,
    projectId: project.id,
    projectName: project.name,
    downloadRequested,
    recordedAt: now.toISOString(),
    manifest: result.manifest,
  }
}

export function buildImportReceipt(result: ProjectImportResult, now: Date = new Date()): ProjectTransferReceipt {
  return {
    kind: 'import',
    projectId: result.project.id,
    projectName: result.project.name,
    recordedAt: now.toISOString(),
    manifest: result.manifest,
  }
}

export function saveTransferReceipt(storage: ReceiptStorage, receipt: ProjectTransferReceipt): void {
  try {
    storage.setItem(receiptStorageKey(receipt.projectId), JSON.stringify(receipt))
  } catch {
    // Restricted storage or quota: the receipt is a convenience for the next
    // page, never a reason to report the transfer itself failed.
  }
}

/** The stored receipt for one project, or null when absent/unreadable/foreign. */
export function loadTransferReceipt(storage: ReceiptStorage, projectId: string): ProjectTransferReceipt | null {
  try {
    const raw = storage.getItem(receiptStorageKey(projectId))
    if (!raw) return null
    const value: unknown = JSON.parse(raw)
    if (!isRecord(value)) return null
    if (value.kind !== 'export' && value.kind !== 'import') return null
    if (value.projectId !== projectId) return null
    if (typeof value.projectName !== 'string' || typeof value.recordedAt !== 'string') return null
    if (!isManifest(value.manifest)) return null
    return {
      kind: value.kind,
      name: typeof value.name === 'string' ? value.name : undefined,
      projectId: value.projectId,
      projectName: value.projectName,
      downloadRequested: value.downloadRequested === true,
      recordedAt: value.recordedAt,
      manifest: value.manifest,
    }
  } catch {
    return null
  }
}

export function clearTransferReceipt(storage: ReceiptStorage, projectId: string): void {
  try {
    storage.removeItem(receiptStorageKey(projectId))
  } catch {
    // Restricted storage: there is nothing stored to clear.
  }
}
