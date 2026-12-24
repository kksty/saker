import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fmtBytes, fmtDuration, fmtInt, fmtTime, fmtUptime, oneLine } from '../src/lib/format.ts'

test('oneLine clips only between visible characters', () => {
  for (const symbol of ['😀', '👩‍💻', 'e\u0301']) {
    assert.equal(oneLine('甲' + symbol + '乙', 2), '甲' + symbol + '…')
    assert.equal(oneLine('甲' + symbol, 2), '甲' + symbol)
  }
  assert.equal(oneLine('\r\n甲乙丙\n第二行', 2), '甲乙…')
})

test('fmtTime renders MM-DD HH:mm:ss and is deterministic for an explicit zone', () => {
  assert.equal(fmtTime('2026-11-01T02:03:04Z', 'UTC'), '11-01 02:03:04')
  assert.equal(fmtTime('2026-11-01T02:03:04+08:00', 'Asia/Shanghai'), '11-01 02:03:04')
  assert.equal(fmtTime('2026-11-01T02:03:04+08:00', 'UTC'), '10-31 18:03:04')
  assert.equal(fmtTime('2026-11-01T00:00:00Z', 'UTC'), '11-01 00:00:00')
  assert.equal(fmtTime(''), '—')
  assert.equal(fmtTime('not-a-date'), 'not-a-date')
})

test('the default fmtTime path stays the operator local zone (compatibility)', () => {
  const iso = '2026-11-01T02:03:04Z'
  const local = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, '0')
  assert.equal(
    fmtTime(iso),
    `${pad(local.getMonth() + 1)}-${pad(local.getDate())} ${pad(local.getHours())}:${pad(local.getMinutes())}:${pad(local.getSeconds())}`,
  )
})

test('fmtInt groups with a pinned en-US formatter, matching the previous toLocaleString', () => {
  assert.equal(fmtInt(1234567), '1,234,567')
  assert.equal(fmtInt(999), '999')
  assert.equal(fmtInt(0), '0')
  assert.equal(fmtInt(-1234), '-1,234')
  assert.equal(fmtInt(undefined), '0')
})

test('fmtDuration is deterministic when the caller injects the clock', () => {
  const from = '2026-11-01T00:00:00Z'
  const now = Date.parse('2026-11-01T00:00:05Z')
  assert.equal(fmtDuration(from, undefined, now), '5s')
  assert.equal(fmtDuration(from, '2026-11-01T00:01:05Z', now), '1m05s')
  assert.equal(fmtDuration(from, '2026-11-01T02:03:05Z', now), '2h03m')
  assert.equal(fmtDuration(from, '2026-11-01T00:00:05Z', 0), '5s')
  assert.equal(fmtDuration('', undefined, now), '—')
  assert.equal(fmtDuration('bad', undefined, now), '—')
})

test('fmtBytes keeps the console byte table (1024 divisor, one decimal below 10)', () => {
  assert.equal(fmtBytes(undefined), '—')
  assert.equal(fmtBytes(0), '—')
  assert.equal(fmtBytes(-1), '—')
  assert.equal(fmtBytes(512), '512B')
  assert.equal(fmtBytes(1024), '1.0K')
  assert.equal(fmtBytes(1536), '1.5K')
  assert.equal(fmtBytes(10240), '10K')
  assert.equal(fmtBytes(1024 * 1024), '1.0M')
  assert.equal(fmtBytes(1024 * 1024 * 1024 * 1024), '1.0T')
})

test('fmtUptime keeps the unattended chip contract', () => {
  assert.equal(fmtUptime(undefined), '—')
  assert.equal(fmtUptime(0), '—')
  assert.equal(fmtUptime(-10), '—')
  assert.equal(fmtUptime(59), '1m')
  assert.equal(fmtUptime(3600), '1h00m')
  assert.equal(fmtUptime(11520), '3h12m')
})
