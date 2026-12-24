import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const webRoot = fileURLToPath(new URL('..', import.meta.url))
const repoRoot = fileURLToPath(new URL('../..', import.meta.url))
const read = (path: string) => readFileSync(path, 'utf8')
const slash = (path: string) => path.replace(/\\/g, '/')

function filesUnder(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name)
    return entry.isDirectory() ? filesUnder(path) : [path]
  })
}

const wallSources = filesUnder(join(webRoot, 'wall')).filter((path) => /\.(ts|tsx|css|html)$/.test(path))
const ported = [
  ...['ops', 'spider', 'neural'].flatMap((theme) => filesUnder(join(webRoot, 'wall/themes', theme))),
  join(webRoot, 'wall/wall.css'),
]

const upstreamLicence = `MIT License

Copyright (c) 2026 cyberdaddy

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`

const DEMO_LEFTOVERS: [string, RegExp][] = [
  ['the generated sample code', /CODEBITS|codeSets/],
  ['the sample-data badge', /示例数据/],
  ['the upstream watermark', /DEVELOPED BY/],
  ['CDN links', /googleapis|jsdelivr/],
  ['web fonts', /@import|@font-face/],
  ['the light and paper modes', /prefers-color-scheme|data-theme/],
]

function assertClean(text: string, where: string): void {
  for (const [what, pattern] of DEMO_LEFTOVERS) {
    assert.doesNotMatch(text, pattern, `${where}: ${what} must not come back`)
  }
}

test('the wall sources carry none of the upstream demo: no sample content, web fonts or light modes', () => {
  assert.ok(wallSources.length >= 15, `expected the wall's sources, found ${wallSources.length} files`)
  for (const path of wallSources) assertClean(read(path), slash(path).slice(slash(webRoot).length))
})

test('what ships is the same: the embedded wall bundles carry none of it either', () => {
  const assets = readdirSync(join(repoRoot, 'internal/web/static/assets'))
  const bundles = assets.filter((name) => /^(wall|SpiderTheme|NeuralTheme|IonTheme)-.*\.js$/.test(name))
  assert.equal(bundles.length, 4)
  for (const bundle of bundles) assertClean(read(join(repoRoot, 'internal/web/static/assets', bundle)), `static/assets/${bundle}`)
  const html = read(join(repoRoot, 'internal/web/static/wall/index.html'))
  assert.doesNotMatch(html, /NeuralTheme-/, 'the NEURAL renderer must stay out of the default theme preloads')
})

test('every ported file names the upstream and the licence the port is made under', () => {
  assert.ok(ported.length >= 10, `expected the ported files, found ${ported.length}`)
  for (const path of ported) {
    const text = read(path)
    assert.match(text, /github\.com\/cyberdaddyleo\/agent-display/, slash(path))
    assert.match(text, /Copyright \(c\) 2026 cyberdaddy/, slash(path))
    assert.match(text, /b2f6cec/, slash(path))
  }
})

test('NOTICE names the wall theme\'s upstream, the commit and the licence', () => {
  const notice = read(join(repoRoot, 'NOTICE')).replace(/\r\n/g, '\n')
  const at = notice.indexOf('Wall theme (agent-display)')
  assert.notEqual(at, -1, 'NOTICE needs a section for the wall theme')
  const section = notice.slice(at)
  assert.match(section, /https:\/\/github\.com\/cyberdaddyleo\/agent-display\) at commit b2f6cec \(release\s+v4\.0\)/)
  assert.match(section, /b2f6cec/)
  assert.ok(section.includes(upstreamLicence), 'the licence text is the upstream LICENSE, verbatim')
})

test('the roster line is held to its column: a long unbroken title is cut, not painted over the next one', () => {
  const css = read(join(webRoot, 'wall/themes/ops/ops.css'))
  assert.match(css, /\.ops-agents \.ops-b\{display:grid;grid-template-columns:minmax\(0,1fr\);gap:2px;min-width:0\}/)
})

test('the palette is the black-and-red one, and the canvases read it off the stylesheet', () => {
  const css = read(join(webRoot, 'wall/themes/ops/ops.css'))
  const palette: Record<string, string> = {
    '--bg': '#0a0c10',
    '--panel': '#0d1015',
    '--band': '#0b0e13',
    '--ink': '#e7eaf0',
    '--ink2': '#a9b2c1',
    '--mute': '#788294',
    '--hair': '#1b2129',
    '--hair2': '#222a34',
    '--accent': '#f2554d',
    '--bar': '#6cb6ff',
    '--chip-fg': '#0a0c10',
    '--scan': 'rgba(231,234,240,.025)',
    '--c-line': '#b4bdcb',
    '--c-hi': '#ffd9d5',
    '--c-hot': '#ff5f56',
    '--c-text': '#dfe3ea',
    '--c-dim': '#788294',
  }
  for (const [name, value] of Object.entries(palette)) {
    assert.match(css, new RegExp(`${name}:${value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}(?!\\w)`), `${name} changed`)
  }
  const scripts = filesUnder(join(webRoot, 'wall/themes/ops')).filter((path) => /\.tsx?$/.test(path))
  assert.ok(scripts.length >= 8)
  for (const path of scripts) {
    assert.doesNotMatch(read(path), /['"`]#[0-9a-f]{3,8}['"`]/i, `${slash(path)} hard-codes a colour`)
  }
  assert.match(read(join(webRoot, 'wall/themes/ops/stage.ts')), /getPropertyValue/)
  assert.match(read(join(webRoot, 'wall/themes/ops/SolverPanel.tsx')), /getPropertyValue/)
})

test('two Vite entries, two React roots: the wall mounts no part of the console shell', () => {
  assert.match(
    read(join(webRoot, 'vite.config.ts')),
    /input:\s*\{\s*main:\s*'index\.html',\s*wall:\s*'wall\/index\.html'\s*\}/,
  )
  assert.match(read(join(webRoot, 'tsconfig.json')), /"include":\s*\[[^\]]*"wall"[^\]]*\]/)
  const shell = read(join(webRoot, 'wall/index.html'))
  assert.match(shell, /<html lang="zh-CN">/)
  assert.match(shell, /<div id="root"><\/div>/)
  assert.match(shell, /<script type="module" src="\/wall\/main\.tsx"><\/script>/)
  const entry = read(join(webRoot, 'wall/main.tsx'))
  assert.match(entry, /import '\.\/wall\.css'/)
  assert.doesNotMatch(entry, /src\/|app\.css/)
  assert.doesNotMatch(read(join(webRoot, 'src/main.tsx')), /wall/)
})

test('the wall keeps its controls and ledger rows readable after changing viewport size', () => {
  const shared = read(join(webRoot, 'wall/themes/shared/scene.css'))
  const compact = shared.slice(shared.indexOf('@media (max-width: 960px)'))
  assert.match(compact, /\.scene-frame\s*\{[^}]*overflow:\s*auto/)
  assert.match(compact, /\.scene-board\s*\{[^}]*width:\s*auto[^}]*transform:\s*none/)
  assert.match(compact, /\.scene-header button\s*\{[^}]*min-height:\s*44px/)
  const spider = read(join(webRoot, 'wall/themes/spider/spider.css'))
  assert.match(spider, /\.spider-side\s*\{[^}]*grid-template-rows:\s*minmax\(0,1fr\) auto/)
  const ops = read(join(webRoot, 'wall/themes/ops/ops.css'))
  assert.match(ops, /\.ops-stat \.ops-k\s*\{[^}]*font-size:\s*11px/)
})

test('the embedded wall shell loads the built bundle and is served to revalidate', () => {
  const html = read(join(repoRoot, 'internal/web/static/wall/index.html'))
  assert.match(html, /<html lang="zh-CN">/)
  assert.match(html, /<script type="module" crossorigin src="\/static\/assets\/wall-[A-Za-z0-9_-]+\.js"><\/script>/)
  assert.doesNotMatch(html, /wall\/main\.tsx/)
  assert.match(html, /href="\/static\/saker-favicon\.svg"/)
  const bundle = readdirSync(join(repoRoot, 'internal/web/static/assets')).find((name) => /^wall-.*\.js$/.test(name))
  assert.ok(html.includes(`/static/assets/${bundle}`), 'the shell names the wall bundle that is embedded')

  const web = read(join(repoRoot, 'internal/web/web.go'))
  const wall = web.slice(web.indexOf('func Wall() http.HandlerFunc'))
  assert.match(wall, /files\.ReadFile\("static\/wall\/index\.html"\)/)
  assert.match(wall, /"Cache-Control", "no-cache"/)
  assert.match(
    read(join(repoRoot, 'cmd/saker/hub.go')),
    /mux\.HandleFunc\("GET \/\{\$}", web\.Index\(\)\)\s+mux\.HandleFunc\("GET \/wall", web\.Wall\(\)\)/,
    'the wall route sits beside the console route of a project',
  )
})

test('both consoles open the wall of the project in view, beside the page', () => {
  const link = (id: string) => `href={\`/p/\${encodeURIComponent(${id})}/wall\`} target="_blank" rel="noreferrer"`
  const graph = read(join(webRoot, 'src/views/GraphView.tsx'))
  const links = graph.slice(graph.indexOf('function ProjectConsoleLinks'), graph.indexOf('export function GraphView'))
  assert.ok(links.includes(link('project')), 'the project rail links the wall of the project it shows')
  assert.ok(graph.includes('<ProjectConsoleLinks project={current} />'), 'the rail footer is told which project is in view')
  const overview = read(join(webRoot, 'src/views/Overview.tsx'))
  const actions = overview.slice(overview.indexOf('actions={'), overview.indexOf('scroll={false}'))
  assert.ok(actions.includes(link('current')), 'the overview header links the same wall')
  assert.ok(actions.includes('variant="outline"'), 'the wall button is an outlined one, not a second primary action')
})
