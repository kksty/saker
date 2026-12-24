import { test } from 'node:test'
import assert from 'node:assert/strict'
import { FOCUS_FACT_LABEL_CHARS, factLabelFlip, focusFactLabel } from '../src/graph/render.ts'

test('the short label keeps the part after the class prefix', () => {
  assert.equal(focusFactLabel('示例：网关 OPTIONS 绕过鉴权'), '网关 OP…')
  assert.equal(focusFactLabel('示例：登录验证码可爆破'), '登录验证码…')
  const a = focusFactLabel('示例：网关 OPTIONS 绕过鉴权')
  const b = focusFactLabel('示例：网关白名单直通下游 actuator')
  assert.notEqual(a, b)
})

test('a label without a separator is clipped from the start', () => {
  assert.equal(focusFactLabel('网关 OPTIONS 绕过鉴权'), '网关 OP…')
  assert.equal(focusFactLabel('短标题'), '短标题')
  assert.equal(focusFactLabel(''), '')
})

test('a dangling separator falls back to the whole label', () => {
  assert.equal(focusFactLabel('事实：'), '事实：')
  assert.equal(focusFactLabel('事实： a'), '事实： a')
})

test('the clip never exceeds the documented width', () => {
  for (const label of ['示例：网关 OPTIONS 绕过鉴权', '网关 OPTIONS 绕过鉴权', '短标题']) {
    assert.ok(focusFactLabel(label).length <= FOCUS_FACT_LABEL_CHARS, label)
  }
})

test('a label flips when the dock would cover it', () => {
  assert.equal(factLabelFlip(1100, 40, 6, 1280, 0), false, 'no dock: it fits')
  assert.equal(factLabelFlip(1100, 40, 6, 1280, 380), true, 'dock 380 wide: it would hide')
  assert.equal(factLabelFlip(700, 40, 6, 1280, 380), false)
})

test('a flip never pushes the label off the left edge', () => {
  assert.equal(factLabelFlip(20, 60, 6, 1280, 380), false)
})

test('a negative inset counts as no inset', () => {
  assert.equal(factLabelFlip(1100, 40, 6, 1280, -50), factLabelFlip(1100, 40, 6, 1280, 0))
})

test('the left filter card is an inset too', () => {
  assert.equal(factLabelFlip(1100, 120, 6, 1280, 380, 0), true, 'no card: it flips')
  assert.equal(factLabelFlip(1100, 120, 6, 1280, 380, 240), true, 'cards leave room: still flips')
  assert.equal(factLabelFlip(300, 120, 6, 1280, 380, 240), false, 'left edge sits under the card')
  assert.equal(factLabelFlip(300, 120, 6, 1280, 380, -80), factLabelFlip(300, 120, 6, 1280, 380, 0))
})
