// The run-log panel's DOM: one `<span class="ops-row">` per visible line.
// Between two line changes only the line under the caret is rewritten, so the
// 34 ms typewriter never rebuilds the panel. Row markup ported from the OPS
// theme of agent-display (https://github.com/cyberdaddyleo/agent-display,
// commit b2f6cec). MIT License (the v4.0 release; the same code at ff44824), Copyright (c) 2026 cyberdaddy.
import { typedSegs, typerRows, type EventLine, type TyperState } from '../../data/typer.ts'

function bodyOf(line: EventLine, typed: number): HTMLElement {
  const body = document.createElement('span')
  body.className = 'ops-body'
  for (const seg of typedSegs(line, typed)) {
    const el = document.createElement('span')
    if (seg.tone) el.className = `ops-${seg.tone}`
    el.textContent = seg.text
    body.appendChild(el)
  }
  return body
}

export class TyperView {
  private readonly pre: HTMLElement
  private idle = ''

  constructor(pre: HTMLElement) {
    this.pre = pre
  }

  render(state: TyperState, fit: number, idle: string) {
    if (state.line < 0) {
      this.showIdle(idle)
      return
    }
    this.idle = ''
    const pre = this.pre
    const rows = typerRows(state, fit)
    while (pre.childElementCount > rows.length) pre.lastElementChild!.remove()
    rows.forEach((row, i) => {
      let el = pre.children[i] as HTMLElement | undefined
      if (!el || el.dataset.no !== String(row.line.no)) {
        el = this.build(row.line, pre.children[i] as HTMLElement | undefined)
      }
      el.classList.toggle('ops-cur', row.current)
      const typed = String(row.typed)
      if (el.dataset.typed !== typed) {
        el.dataset.typed = typed
        el.querySelector('.ops-body')!.replaceWith(bodyOf(row.line, row.typed))
      }
    })
  }

  private build(line: EventLine, old?: HTMLElement): HTMLElement {
    const row = document.createElement('span')
    row.className = 'ops-row'
    row.dataset.no = String(line.no)
    const no = document.createElement('span')
    no.className = 'ops-ln'
    no.textContent = String(line.no).padStart(3, '0')
    const caret = document.createElement('span')
    caret.className = 'ops-caret'
    caret.setAttribute('aria-hidden', 'true')
    const body = document.createElement('span')
    body.className = 'ops-body'
    row.append(no, body, caret)
    if (old) old.replaceWith(row)
    else this.pre.appendChild(row)
    return row
  }

  private showIdle(text: string) {
    if (this.idle === text && this.pre.childElementCount === 1) return
    this.idle = text
    this.pre.replaceChildren()
    const row = document.createElement('span')
    row.className = 'ops-row ops-empty'
    row.textContent = text
    this.pre.appendChild(row)
  }
}
