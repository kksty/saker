import test from 'node:test'
import assert from 'node:assert/strict'
import {
  COVERAGE_EMPTY_TEXT,
  COVERAGE_BLIND_PREVIEW,
  coverageBlindPreview,
  coverageConditionLabel,
  coverageDiscovered,
  coverageReadError,
  coverageSummaryText,
} from '../src/lib/coverage.ts'
import type { CoverageCell, CoverageResponse } from '../src/lib/types.ts'

function row(selector: string, condition?: string): CoverageCell {
  return {
    key: `10.0.0.5\x00endpoint\x00${selector}\x00${condition ?? ''}`,
    host: '10.0.0.5',
    selector_kind: 'endpoint',
    selector,
    condition,
    condition_known: !!condition,
    tested: false,
    last_seen: '2026-12-07T10:00:00Z',
  }
}

function response(overrides: Partial<CoverageResponse> = {}): CoverageResponse {
  return { cells: [], blind_spots: [], tested: 0, untested: 0, hosts: [], has_more: false, note: '', ...overrides }
}

test('摘要用服务端全量计数，不用盲区页长度', () => {
  const r = response({ tested: 12, untested: 30, blind_spots: [row('/a'), row('/b')] })
  assert.equal(coverageDiscovered(r), 42)
  assert.equal(coverageSummaryText(r), '已测 12 / 已发现 42')
})

test('空账本显示 0/0，读取失败显示读取失败而不是 0', () => {
  assert.equal(coverageSummaryText(response()), '已测 0 / 已发现 0')
  assert.equal(COVERAGE_EMPTY_TEXT, '账本里还没有可派生的作用域 cell')
  assert.match(coverageReadError(new Error('HTTP 500')), /^读取失败：HTTP 500/)
  assert.match(coverageReadError('断网'), /^读取失败：断网/)
  assert.doesNotMatch(coverageReadError(new Error('boom')), /已测 0|已发现 0/)
})

test('条件未记录不冒充 anonymous', () => {
  assert.equal(coverageConditionLabel(row('/admin', 'auth=anonymous')), 'auth=anonymous')
  assert.equal(coverageConditionLabel(row('/admin')), '条件未记录')
  assert.equal(coverageConditionLabel(row('/admin', '   ')), '条件未记录')
})

test('盲区预览最多十条且保持稳定顺序，不改输入', () => {
  const spots = Array.from({ length: 14 }, (_, i) => row(`/route/${String(i).padStart(2, '0')}`))
  const r = response({ blind_spots: spots })

  const preview = coverageBlindPreview(r)
  assert.equal(preview.length, COVERAGE_BLIND_PREVIEW)
  assert.equal(preview[0].selector, '/route/00')
  assert.equal(preview.at(-1)?.selector, '/route/09')
  assert.equal(spots.length, 14, '预览不能截断响应本身')

  assert.deepEqual(coverageBlindPreview(r, 2).map((c) => c.selector), ['/route/00', '/route/01'])
  assert.deepEqual(coverageBlindPreview(response(), 10), [])
})
