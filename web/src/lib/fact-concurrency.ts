import type { ConcurrentIntents } from './types.ts'

/**
 * The task book's line for a fact's derived overlap window, in the console's
 * own words: names, the real count when the list was capped, and the fixed
 * reminder that time overlap is not influence. Empty when nothing is listed.
 */
export function concurrentIntentsLine(view: ConcurrentIntents | null | undefined): string {
  if (!view || view.total <= 0) return ''
  const names = view.intents.map((row) => `${row.intent_id}《${row.title}》`).join('、')
  let line = `落账时同时在跑的其他意图：${names}`
  if (view.total > view.intents.length) {
    line += `（共 ${view.total} 条，只列前 ${view.intents.length} 条）`
  }
  return `${line}；只是时间重叠，不说明它们互相影响。`
}
