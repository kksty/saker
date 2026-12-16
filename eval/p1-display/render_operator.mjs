// Render the operator revision-compare material used by eval/p1-display.
//
// The fixed material is not hand-written prose: this module calls the same
// web/src/lib/fact-revisions.ts helpers the Saker console uses, so the
// material's version rows, note groups and "other direct references" are the
// real operator projection of a fixed /api/facts/{id}/revisions payload.
// Run `node eval/p1-display/render_operator.mjs --write` to regenerate the
// fixture's O materials; the node test checks the fixture stays in sync.
import { readFile, writeFile } from 'node:fs/promises'
import { createHash } from 'node:crypto'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'
import {
  revisionNoteGroups,
  revisionOtherReferences,
  revisionVersionRows,
} from '../../web/src/lib/fact-revisions.ts'

const HERE = dirname(fileURLToPath(import.meta.url))
const FIXTURE = resolve(HERE, 'fixtures/p1-display-fixture.json')
const SOURCE = resolve(HERE, 'fixtures/p1-projection-source.json')

function fieldsText(mention) {
  const fields = mention?.fields ?? []
  return fields.length > 0 ? fields.join('、') : '字段未记录'
}

export function renderOperatorMaterial(api) {
  const rows = revisionVersionRows(api)
  const title = rows[0]?.titleText || '（标题未知）'
  const lines = []
  lines.push('## 操作员修订对照（Saker 操作员视图节选）')
  lines.push('')
  lines.push('会话读取修订/对照/历史接口返回 404；以下材料只在操作员视图可见。')
  lines.push('')
  lines.push(`文档：${api.fact_id}（标题：${title}）；当前断言版本：v${api.current_claim_version}`)
  lines.push('')
  lines.push('### 断言版本（读取顺序：旧 → 新）')
  for (const row of rows) {
    const markers = [row.isCurrent ? '当前' : '旧版本']
    if (!row.claimVersionKnown) markers.push('内容未知')
    if (row.withheldText) markers.push(`正文未展示：${row.withheldText}`)
    lines.push(`- 断言 v${row.claimVersion}（${markers.join('，')}）`)
    lines.push(`  - 来源：${row.sourceRefText}；生效日：${row.effectiveText}`)
    lines.push(
      `  - 观察：${row.observedText}；首次创建：${row.firstCreatedText}；本版入账：${row.enteredText}；本版声明：${row.declaredText}`,
    )
    const cut = row.summaryTruncated ? '（summary_truncated: true）' : ''
    lines.push(`  - 标题：${row.titleText}；摘要：${row.summaryText}${cut}`)
    if (row.unknownLines.length > 0) lines.push(`  - 未知：${row.unknownLines.join('；')}`)
  }
  lines.push('')
  lines.push('### 笔记（按记录的断言版本归组；不判断是否仍适用）')
  for (const group of revisionNoteGroups(api)) {
    lines.push(`- ${group.label}`)
    lines.push(`  - 说明：${group.note}`)
    for (const row of group.rows) {
      const noteVersion = row.noteVersionText || '笔记版本未记录'
      const m = row.mention
      lines.push(
        `  - 笔记：${row.typeLabel}（record_type=${m.record_type}；record_id=${row.recordID}；` +
          `作者：${row.authorText}；写于：${row.writtenText}；${noteVersion}；` +
          `引用断言版本：${row.claimVersionText}；记录版本：${row.recordVersionText}）`,
      )
      lines.push(`    - 正文：${row.text}`)
      lines.push(`    - 涉及字段：${fieldsText(m)}`)
    }
  }
  lines.push('')
  lines.push('### 其他直接引用')
  const others = revisionOtherReferences(api)
  if (others.length === 0) lines.push('- （无）')
  for (const row of others) {
    const at = row.atText || '时间未记录'
    lines.push(
      `- ${row.typeLabel} ${row.recordID}（标题：${row.label || '未记录'}；字段：${row.fieldsText}；写于：${at}）`,
    )
  }
  return lines.join('\n') + '\n'
}

async function main() {
  const args = new Set(process.argv.slice(2))
  const write = args.has('--write')
  const printOnly = args.has('--print')
  const fixture = JSON.parse(await readFile(FIXTURE, 'utf8'))
  const source = JSON.parse(await readFile(SOURCE, 'utf8'))
  const sourceBySample = new Map(source.variants.map((v) => [v.sample, v]))
  let changed = 0
  for (const variant of fixture.variants) {
    const src = sourceBySample.get(variant.sample)
    if (!src) throw new Error(`projection source missing sample ${variant.sample}`)
    const rendered = renderOperatorMaterial(src.operator.revisions_api)
    if (printOnly) {
      console.log(`===== sample ${variant.sample} =====`)
      console.log(rendered)
    }
    if (write) {
      variant.runs.O.material = rendered
      changed += 1
    } else if (!printOnly && variant.runs.O.material !== rendered) {
      console.error(`sample ${variant.sample}: O material differs from the rendered operator view`)
      process.exitCode = 1
    }
  }
  if (write) {
    await writeFile(FIXTURE, JSON.stringify(fixture, null, 2) + '\n', 'utf8')
    const raw = await readFile(FIXTURE, 'utf8')
    const hash = createHash('sha256').update(raw.replace(/\r\n/g, '\n')).digest('hex')
    console.log(`[written] ${changed} O materials -> ${FIXTURE}`)
    console.log(`LF-normalized sha256: ${hash} (update score.py FROZEN_FIXTURE_SHA256 and README)`)
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await main()
}
