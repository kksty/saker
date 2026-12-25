import { test } from 'node:test'
import assert from 'node:assert/strict'
import { clipGraphemes, fitGraphemes, graphemeLength, graphemeList } from '../src/lib/graphemes.ts'
import { matchSegments, matchSnippet } from '../src/lib/graph-search.ts'
import { fitText, focusFactLabel, wrapText } from '../src/graph/render.ts'
import { typedSegs, type EventLine } from '../wall/data/typer.ts'

const combining = 'e\u0301'
const zwj = '👩‍💻'
const flag = '🇨🇳'

function ctxByUTF16() {
  return { font: 'test', measureText(text: string) { return { width: text.length } } }
}

test('graph search snippets cut only between graphemes', () => {
  for (const symbol of [combining, zwj, flag]) {
    const label = symbol.repeat(8) + '目标末尾'
    const segments = matchSnippet(label, '目标')
    assert.equal(segments.map((part) => part.text).join(''), symbol.repeat(3) + '…' + symbol.repeat(2) + '目标末尾')
    assert.equal(segments.filter((part) => part.hit).map((part) => part.text).join(''), '目标')
    assert.equal(segments.filter((part) => !part.hit && part.text !== '…').every((part) => graphemeList(part.text).every((cluster) => label.includes(cluster))), true)
  }
})

test('a search hit whose lower-case form expands still maps to the original text', () => {
  assert.deepEqual(matchSegments('İ目标', '目标'), [
    { text: 'İ', hit: false },
    { text: '目标', hit: true },
  ])
})

test('canvas fitText and the shared fitter never split a grapheme', () => {
  const ctx = ctxByUTF16()
  assert.equal(fitText(ctx as unknown as CanvasRenderingContext2D, combining.repeat(8), 10), combining.repeat(4) + '…')
  assert.equal(fitText(ctx as unknown as CanvasRenderingContext2D, zwj.repeat(8), 8), zwj + '…')
  assert.equal(fitText(ctx as unknown as CanvasRenderingContext2D, flag + '🇺🇸', 4), '…')
  assert.equal(fitGraphemes('abc', (text) => text.length, 10), 'abc')
  assert.equal(graphemeLength(combining + zwj + flag), 3)
})

test('canvas wrapping keeps ZWJ emoji and combining sequences whole', () => {
  const ctx = ctxByUTF16() as unknown as CanvasRenderingContext2D
  assert.deepEqual(wrapText(ctx, zwj.repeat(6), 6, 3), [zwj, zwj, zwj + '…'])
  assert.deepEqual(wrapText(ctx, combining.repeat(5), 4, 2), [combining + combining, combining + '…'])
})

test('focus labels clip by grapheme and keep flags intact', () => {
  assert.equal(focusFactLabel('示例：' + zwj.repeat(8)), zwj.repeat(5) + '…')
  assert.equal(clipGraphemes(flag + '🇺🇸🇯🇵', 2), flag + '…')
  assert.equal(clipGraphemes(combining.repeat(5), 3), combining.repeat(2) + '…')
})

test('wall typewriter counts and slices graphemes instead of code points', () => {
  const segs: EventLine['segs'] = [{ text: combining + zwj + flag, tone: '' }]
  const line: EventLine = { no: 1, segs, length: 3 }
  assert.deepEqual(typedSegs(line, 1), [{ text: combining, tone: '' }])
  assert.deepEqual(typedSegs(line, 2), [{ text: combining + zwj, tone: '' }])
  assert.deepEqual(typedSegs(line, 3), segs)
})
