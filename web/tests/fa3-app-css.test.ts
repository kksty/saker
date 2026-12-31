import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const css = readFileSync(fileURLToPath(new URL('../src/app.css', import.meta.url)), 'utf8').replace(
  /\/\*[\s\S]*?\*\//g,
  '',
)

test('the node sheet is compact at the default width and on touch screens', () => {
  assert.match(css, /\.saker-node-sheet\s*\{[^}]*font-size:\s*12px/)
  assert.match(css, /\.saker-node-sheet\s*:is\(\.text-body, \.text-ui\)\s*\{[^}]*font-size:\s*12px/)
  assert.match(css, /\.saker-node-sheet \.text-caption\s*\{[^}]*font-size:\s*11px/)
  assert.match(css, /@container node-sheet \(width < 300px\)/)
  assert.match(css, /@media \(pointer: coarse\)\s*\{[^}]*\.saker-node-index button, \.saker-node-relations button\s*\{[^}]*min-height:\s*38px/)
})

test('a narrow graph keeps both counter popovers and toolbar controls reachable', () => {
  assert.match(css, /\.saker-graph-meta > \.group > \.bg-popover\s*\{[^}]*left: auto;[^}]*right: 0;/)
  assert.match(css, /\.saker-graph-toolbar\s*\{[^}]*max-inline-size:\s*calc\(100cqi[^}]*overflow-x:\s*auto;/)
})

function token(name: string, scope: 'light' | 'dark'): string | null {
  const start = scope === 'light' ? css.indexOf(':root {') : css.indexOf('.dark {')
  assert.ok(start >= 0, `${scope} token block is reachable`)
  const end = css.indexOf('\n}', start)
  const block = css.slice(start, end)
  const match = new RegExp(`${name}:\\s*([^;]+);`).exec(block)
  return match ? match[1].trim() : null
}

function luminance(color: string): number {
  assert.match(color, /^#[0-9a-f]{6}$/i)
  const channel = (offset: number) => {
    const value = Number.parseInt(color.slice(offset, offset + 2), 16) / 255
    return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5)
}

test('both themes use the original reds and cool-grey surfaces', () => {
  assert.equal(token('--primary', 'light'), '#c92a2a')
  assert.equal(token('--background', 'light'), '#f4f5f7')
  assert.equal(token('--surface-1', 'light'), '#eef0f4')
  assert.equal(token('--primary', 'dark'), '#f2554d')
  assert.equal(token('--background', 'dark'), '#0a0c10')
  assert.equal(token('--surface-1', 'dark'), '#0d1015')
})

test('main copy and resting action labels keep WCAG AA contrast in both themes', () => {
  for (const theme of ['light', 'dark'] as const) {
    for (const [text, background] of [
      ['--ink-1', '--background'], ['--ink-2', '--card'],
      ['--primary', '--surface-1'], ['--primary-foreground', '--primary-solid'],
      ['--destructive', '--card'],
      ['--info', '--card'], ['--warning', '--card'], ['--success', '--card'],
    ]) {
      const foreground = token(text, theme)
      const backdrop = token(background, theme)
      assert.ok(foreground && backdrop, `${theme}: missing ${text} or ${background}`)
      const a = luminance(foreground)
      const b = luminance(backdrop)
      const contrast = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
      assert.ok(contrast >= 4.5, `${theme}: ${text} on ${background} is ${contrast.toFixed(2)}:1`)
    }
  }
})

test('the shell declares its colour scheme and never reintroduces viewport units', () => {
  assert.match(css, /color-scheme:\s*dark/)
  assert.match(css, /html:not\(\.dark\)\s*\{[^}]*color-scheme:\s*light/)
  assert.equal(css.includes('100vh'), false, 'no 100vh in the shell stylesheet')
  assert.equal(css.includes('100vw'), false, 'no 100vw in the shell stylesheet')
})

test('the app shell handles the dynamic viewport and the device safe area', () => {
  assert.match(css, /@supports \(height: 100dvh\)\s*\{[\s\S]*?height:\s*100dvh/)
  assert.match(css, /env\(safe-area-inset-bottom, 0px\)/)
  assert.match(css, /env\(safe-area-inset-top, 0px\)/)
  assert.match(css, /env\(safe-area-inset-right, 0px\)/)
})

test('scroll regions reserve their gutter and never chain their scroll', () => {
  const root = /html\s*\{([^}]*)\}/.exec(css)?.[1] ?? ''
  assert.match(root, /overflow:\s*hidden/)
  assert.match(root, /overscroll-behavior:\s*none/)
  assert.doesNotMatch(root, /scrollbar-gutter/)
  assert.match(css, /\.saker-scroll\s*\{[^}]*overscroll-behavior:\s*contain/)
  assert.match(css, /\.saker-scroll\s*\{[^}]*scrollbar-gutter:\s*stable/)
  assert.match(css, /\.saker-graph-overlay-scroll\s*\{[^}]*overscroll-behavior:\s*contain/)
})

test('the graph stage is a size container, not a viewport breakpoint', () => {
  assert.match(css, /container:\s*graph\s*\/\s*size/)
  assert.match(css, /100cqi/)
  assert.match(css, /100cqb/)
  for (const query of ['inline-size < 40rem', 'inline-size < 44rem', 'inline-size < 38rem']) {
    assert.ok(css.includes(query), `container query for ${query}`)
  }
  assert.match(css, /@container graph \(inline-size >= 44rem\)/)
  assert.match(css, /@media \(pointer: coarse\)\s*\{[^}]*saker-dock-handle/)
  assert.match(css, /--graph-overlay-height:\s*calc\(100cqb[^;]*--graph-footer-space/)
  assert.match(css, /\.saker-graph-stack\s*\{[^}]*max-block-size:[^;]*--graph-overlay-height/)
})

test('reduced motion is a global backstop, not the forbidden duration override', () => {
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)/)
  assert.match(css, /animation-iteration-count:\s*1 !important/)
  assert.match(css, /transition:\s*color 120ms ease, background-color 120ms ease, border-color 120ms ease/)
  assert.equal(/animation-duration:\s*0?\.0*1m?s/.test(css), false, 'no global 0.01ms duration override')
})

test('navigation and page bodies are not animated', () => {
  assert.equal(css.includes('view-transition'), false, 'no View Transitions rules')
  for (const legacy of [
    'saker-rise',
    'saker-stagger',
    'saker-scan-track',
    'saker-slide-in',
    'saker-live',
    'saker-breath',
    'saker-ripple',
    'saker-operation-dialog',
    'saker-operation-success',
  ]) {
    assert.equal(css.includes(`.${legacy}`), false, `.${legacy} must stay removed`)
  }
  const animations = [...css.matchAll(/animation:\s*(saker-[\w-]+)/g)].map((match) => match[1])
  assert.deepEqual(animations, ['saker-progress'], 'the pending-action progress bar is the only keyframe animation')
  assert.match(css, /\.saker-progress-indeterminate\s*\{[^}]*animation:\s*none/)
})
