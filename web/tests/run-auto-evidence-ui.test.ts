import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import type { AutoEvidenceDetail, Run } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let AutoEvidenceSection: any, api: any, ApiError: any
let renderer: ReactTestRenderer | undefined
let calls: string[] = []

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  AutoEvidenceSection = (await server.ssrLoadModule('/src/views/Runs.tsx')).AutoEvidenceSection
  ;({ api, ApiError } = await server.ssrLoadModule('/src/lib/api.ts'))
})

after(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  await server?.close()
})

function renderedText(node: any): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

function run(over: Partial<Run> = {}): Run {
  return {
    id: 'r_one', intent_id: 'in_one', node: 'local', status: 'done', started_at: '2026-12-30T11:00:00Z',
    ended_at: '2026-12-30T12:00:00Z', events: 12, declared_facts: 1,
    ...over,
  }
}

async function mount(record: Run) {
  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(AutoEvidenceSection, { run: record }))
  })
}

function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => renderedText(node).includes(label))
}

const detail: AutoEvidenceDetail = {
  run_id: 'r_one',
  intent_id: 'in_one',
  manifest: 'runs/r_one.auto-evidence.jsonl',
  header: {
    kind: 'header', run: 'r_one', intent: 'in_one', effective_limit: 2, limit_source: 'project',
    since: '2026-12-30T11:00:00Z', at: '2026-12-30T12:00:01Z', total: 3,
    counts: { total: 3, auto_registered: 1, omitted_limit: 1, error: 1 },
  },
  counts: { total: 3, auto_registered: 1, omitted_limit: 1, error: 1 },
  total: 3,
  entries: [
    { kind: 'entry', path: 'out/a.txt', disposition: 'auto_registered', evidence_id: 'ev_1', size: 12 },
    { kind: 'entry', path: 'out/b.txt', disposition: 'omitted_limit', size: 2048 },
    { kind: 'entry', path: 'out/secret.txt', disposition: 'error', error: '读取文件摘要失败：denied' },
  ],
}

test('auto evidence summary loads the manifest detail only after the operator asks', async () => {
  calls = []
  api.autoEvidence = async (id: string) => { calls.push(id); return detail }
  await mount(run({
    ingest: {
      status: 'settled', declared: 1, facts: 1, playbooks: 0, persisted_facts: 1, persisted_evidence: 1,
      persisted_playbooks: 0, cursor_before: 0, cursor_after: 2, committed: true,
      auto_evidence: {
        effective_limit: 2, limit_source: 'project', manifest: 'runs/r_one.auto-evidence.jsonl',
        manifest_at: '2026-12-30T12:00:01Z',
        counts: { total: 3, auto_registered: 1, omitted_limit: 1, error: 1 },
      },
    },
  }))
  const beforeClick = renderedText(renderer!.root)
  assert.match(beforeClick, /自动证据/)
  assert.match(beforeClick, /有效上限 2 份\/run（项目覆盖）/)
  assert.match(beforeClick, /runs\/r_one\.auto-evidence\.jsonl/)
  assert.match(beforeClick, /共 3 条：自动登记 1 · 超出上限未登记 1 · 出错 1/)
  assert.match(beforeClick, /读取自动证据清单/)
  assert.equal(calls.length, 0, 'the manifest detail is not requested until the operator opens it')
  assert.equal(renderer!.root.findAllByProps({ 'data-testid': 'run-auto-evidence-detail' }).length, 0)

  await act(async () => { button('读取自动证据清单')!.props.onClick() })
  assert.deepEqual(calls, ['r_one'])
  const afterClick = renderedText(renderer!.root)
  assert.match(afterClick, /清单头行/)
  assert.match(afterClick, /有效上限 2 份\/run（项目覆盖）/)
  assert.match(afterClick, /判定 12-30 \d{2}:00:01/)
  assert.match(afterClick, /只计 12-30 \d{2}:00:00 后修改的文件/)
  assert.match(afterClick, /自动证据逐文件处置|out\/a\.txt/)
  assert.match(afterClick, /out\/a\.txt/)
  assert.match(afterClick, /ev_1/)
  assert.match(afterClick, /自动登记/)
  assert.match(afterClick, /out\/b\.txt/)
  assert.match(afterClick, /超出上限未登记/)
  assert.match(afterClick, /out\/secret\.txt/)
  assert.match(afterClick, /读取文件摘要失败：denied/)
  assert.match(afterClick, /不含文件正文/)
  assert.equal(renderer!.root.findAllByProps({ 'aria-label': '自动证据逐文件处置' }).length > 0, true)

  await act(async () => { button('收起自动证据清单')!.props.onClick() })
  assert.equal(renderer!.root.findAllByProps({ 'data-testid': 'run-auto-evidence-detail' }).length, 0)
  assert.equal(calls.length, 1, 'collapsing and reopening does not refetch the manifest')
  await act(async () => { button('读取自动证据清单')!.props.onClick() })
  assert.equal(calls.length, 1)
  assert.match(renderedText(renderer!.root), /out\/a\.txt/)
})

test('manifest write failure stays visible from the ingest summary', async () => {
  calls = []
  api.autoEvidence = async (id: string) => { calls.push(id); return detail }
  await mount(run({
    ingest: {
      status: 'settled', declared: 0, facts: 0, playbooks: 0, persisted_facts: 0, persisted_evidence: 0,
      persisted_playbooks: 0, cursor_before: 0, cursor_after: 0, committed: true,
      auto_evidence: {
        effective_limit: 3, limit_source: 'instance', manifest_error: '无法定位项目 runs 目录',
        counts: { total: 2, auto_registered: 1, empty: 1 },
      },
    },
  }))
  const text = renderedText(renderer!.root)
  assert.match(text, /有效上限 3 份\/run（实例默认）/)
  assert.match(text, /自动证据清单未写入/)
  assert.match(text, /清单写入失败：无法定位项目 runs 目录/)
  assert.match(text, /共 2 条：自动登记 1 · 空文件 1/)
  assert.equal(button('读取自动证据清单') !== undefined, true, 'an operator may still check whether a manifest exists')
})

test('disabled auto evidence says so and does not offer a manifest read', async () => {
  calls = []
  api.autoEvidence = async (id: string) => { calls.push(id); return detail }
  await mount(run({
    ingest: {
      status: 'settled', declared: 0, facts: 0, playbooks: 0, persisted_facts: 0, persisted_evidence: 0,
      persisted_playbooks: 0, cursor_before: 0, cursor_after: 0, committed: true,
      auto_evidence: { effective_limit: 0, limit_source: 'instance', counts: { total: 0 } },
    },
  }))
  const text = renderedText(renderer!.root)
  assert.match(text, /有效上限 0（实例默认）· 不自动登记/)
  assert.match(text, /未启用自动登记（有效上限 0）/)
  assert.match(text, /不写自动证据清单/)
  assert.equal(button('读取自动证据清单'), undefined)
  assert.equal(calls.length, 0)
})

test('a run without a recorded summary or ingest is shown as unrecorded, not silently empty', async () => {
  calls = []
  api.autoEvidence = async (id: string) => { calls.push(id); throw new ApiError(404, '没有自动证据清单', undefined, { error: '没有自动证据清单：本轮未启用自动登记（有效上限为 0）、清单写入失败，或它是升级前的运行' }) }
  await mount(run({
    ingest: {
      status: 'settled', declared: 0, facts: 0, playbooks: 0, persisted_facts: 0, persisted_evidence: 0,
      persisted_playbooks: 0, cursor_before: 0, cursor_after: 0, committed: true,
    },
  }))
  let text = renderedText(renderer!.root)
  assert.match(text, /没有记录自动证据摘要/)
  assert.match(text, /不等于未启用自动登记/)
  await act(async () => { button('读取自动证据清单')!.props.onClick() })
  text = renderedText(renderer!.root)
  assert.deepEqual(calls, ['r_one'])
  assert.match(text, /没有自动证据清单：本轮未启用自动登记（有效上限为 0）、清单写入失败，或它是升级前的运行/)
  assert.equal(renderer!.root.findAllByProps({ 'data-testid': 'run-auto-evidence-detail' }).length, 0)
  assert.equal(button('读取自动证据清单') !== undefined, true, 'the operator can retry the read')

  await mount(run({ ingest: undefined }))
  text = renderedText(renderer!.root)
  assert.match(text, /尚未交接入账/)
  assert.match(text, /没有自动证据摘要/)
})

test('a failed manifest read shows the error instead of claiming there are no entries', async () => {
  api.autoEvidence = async () => { throw new ApiError(500, '读取自动证据清单失败：权限不足') }
  await mount(run({
    ingest: {
      status: 'settled', declared: 0, facts: 0, playbooks: 0, persisted_facts: 0, persisted_evidence: 0,
      persisted_playbooks: 0, cursor_before: 0, cursor_after: 0, committed: true,
      auto_evidence: {
        effective_limit: 1, limit_source: 'project', manifest: 'runs/r_one.auto-evidence.jsonl',
        counts: { total: 0 },
      },
    },
  }))
  await act(async () => { button('读取自动证据清单')!.props.onClick() })
  const text = renderedText(renderer!.root)
  assert.match(text, /读取自动证据清单失败：权限不足/)
  assert.doesNotMatch(text, /清单没有逐文件条目/)
})
