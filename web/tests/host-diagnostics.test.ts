// The diagnostics panel is opened on demand and shows one reason per failed
// layer. These tests pin the display contract: each failure code gets its own
// sentence, missing fields stay "unknown" instead of false, and the product
// declaration is always labelled as Hub-only (the scan has no /api/manifest).

import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  configLoadedLabel,
  diagnosticProblemText,
  hubVersionLabel,
  layerNeedsAttention,
  manifestCapabilityLabel,
  manifestProductLabel,
  reportedBoolLabel,
  sakerBuildLabel,
  modelIdentityLabel,
  scanScopeLabel,
} from '../src/lib/host-diagnostics.ts'
import type { HostDiagnosticBuild, HostDiagnosticProblem } from '../src/lib/types.ts'

function problem(code: string, reason = '保持未知'): HostDiagnosticProblem {
  return { code, reason }
}

test('每个失败码显示不同原因，读屏也能分辨修复方向', () => {
  const labels = [
    ['unreachable', '宿主不可达'],
    ['timeout', '读取超时'],
    ['unauthorized', '没有读取权限'],
    ['endpoint_missing', '接口缺失'],
    ['version_empty', '版本为空'],
    ['decode_failed', '回复无法解析'],
    ['host_unavailable', '诊断不可用'],
    ['rejected', '宿主拒绝读取'],
  ] as const
  const seen = new Set<string>()
  for (const [code, prefix] of labels) {
    const text = diagnosticProblemText(problem(code, '具体原因'))
    assert.ok(text.startsWith(prefix), `${code} -> ${text}`)
    assert.ok(text.includes('具体原因'), `${code} lost the server reason`)
    seen.add(prefix)
  }
  assert.equal(seen.size, labels.length, 'two codes collapsed to the same label')
  // An unknown future code still shows the server's sentence, not a guess.
  assert.equal(diagnosticProblemText(problem('future_code', '未来的原因')), '未来的原因')
  assert.equal(diagnosticProblemText(undefined), '')
})

test('配置载入与布尔字段保留“未报告”这个第三态', () => {
  assert.equal(configLoadedLabel(true), '已载入')
  assert.equal(configLoadedLabel(false), '未载入')
  assert.match(configLoadedLabel(undefined), /未知/)
  assert.equal(reportedBoolLabel(true, '可用', '不可用'), '可用')
  assert.equal(reportedBoolLabel(false, '可用', '不可用'), '不可用')
  assert.match(reportedBoolLabel(undefined, '可用', '不可用'), /未知/)
})

test('Hub 版本为空时显示未知，不借用其他层', () => {
  assert.equal(hubVersionLabel({ available: true, source: 'SystemService.GetStatus', version: 'v1.2.3' }), 'v1.2.3')
  assert.match(hubVersionLabel({ available: true, source: 'SystemService.GetStatus' }), /未知/)
  assert.match(hubVersionLabel({ available: true, source: 'SystemService.GetStatus', version: '   ' }), /未知/)
})

test('Saker 构建行区分开发构建、修订与脏工作树', () => {
  const clean: HostDiagnosticBuild = {
    available: true,
    source: 'debug.ReadBuildInfo',
    version: '(devel)',
    revision: 'abcdef0123456789',
    dirty: false,
    go_version: 'go1.27.3',
  }
  const text = sakerBuildLabel(clean)
  assert.ok(text.includes('(devel)'), text)
  assert.ok(text.includes('abcdef012345'), text)
  assert.ok(text.includes('干净'), text)
  assert.ok(text.includes('go1.27.3'), text)

  const dirty = sakerBuildLabel({ ...clean, dirty: true })
  assert.ok(dirty.includes('有未提交改动'), dirty)

  const unknownRevision = sakerBuildLabel({ ...clean, revision: '', dirty: undefined })
  assert.ok(!unknownRevision.includes('干净') && !unknownRevision.includes('有未提交'), unknownRevision)

  const unavailable = sakerBuildLabel({
    available: false,
    source: 'debug.ReadBuildInfo',
    problem: problem('unavailable', '当前进程没有可读的 Go 构建信息'),
  })
  assert.match(unavailable, /不可用/)
})

test('产品声明只列能力 ID，空声明显示未声明', () => {
  assert.equal(
    manifestCapabilityLabel({
      available: true,
      source: 'GET /api/manifest',
      scope: 'hub',
      capabilities: [
        { id: 'core', title: 'Cyber Harness' },
        { id: 'scan', title: 'Scan' },
      ],
    }),
    'core、scan',
  )
  assert.equal(manifestCapabilityLabel({ available: true, source: 'GET /api/manifest', scope: 'hub' }), '未声明能力')
  assert.equal(
    manifestProductLabel({ available: true, source: 'GET /api/manifest', scope: 'hub', product: 'cyber-harness', version: 'v1.2.3' }),
    'cyber-harness · v1.2.3',
  )
  assert.match(manifestProductLabel({ available: true, source: 'GET /api/manifest', scope: 'hub' }), /未声明/)
})

test('面板始终说明产品声明只代表 Hub，scan 没有该接口', () => {
  const note = scanScopeLabel({
    manifest_available: false,
    version_known: false,
    note: 'scan 节点不提供 /api/manifest，也没有自报版本的只读接口',
  })
  assert.match(note, /scan 节点不提供 \/api\/manifest/)
  const fallback = scanScopeLabel({ manifest_available: false, version_known: false, note: '' })
  assert.match(fallback, /scan/)
  assert.match(fallback, /Hub/)
})

test('未读取版本（空版本）仍提示该层需要解释，但不能当成读取失败', () => {
  assert.equal(layerNeedsAttention(true), false)
  assert.equal(layerNeedsAttention(true, problem('version_empty')), true)
  assert.equal(layerNeedsAttention(false), true)
  assert.equal(layerNeedsAttention(false, problem('unreachable')), true)
})

// Unreadable and explicitly empty settings have different meanings.
test('saved model label distinguishes missing evidence from an unset name', () => {
  assert.equal(modelIdentityLabel(undefined), '未知')
  assert.equal(modelIdentityLabel({ available: false }), '未知')
  assert.equal(modelIdentityLabel({ available: true }), '未指定')
  assert.equal(modelIdentityLabel({ available: true, provider: 'test', model: 'alias' }), 'test / alias')
})
