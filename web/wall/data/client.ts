// The wall's reads of the Saker API: four GETs, bound to the project named in
// the page's address. The request contract (error text from the server's
// `error` field, a 401 that sends the browser to the login page) is the
// console's own (web/src/lib/api.ts); the client is separate because the wall
// takes its project from `/p/<id>/wall`, or from `?p=<id>` under the dev server.
import type { BoardResponse, ProjectInfo, Run, WorkerView } from '../../src/lib/types.ts'
import type { RunEvents } from './types.ts'

/** Events read per poll. The panel shows about a dozen and types out the newest. */
export const EVENT_WINDOW = 60

export class WallApiError extends Error {
  status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

const decode = (value: string) => {
  try {
    return decodeURIComponent(value)
  } catch {
    // A damaged escape must not prevent the wall opening.
    return value
  }
}

/** `?p=<id>` first; otherwise `/p/<id>/…`, the same prefix the console's projectID() reads. */
export function wallProjectID(url: { pathname: string; search: string }): string {
  const query = new URLSearchParams(url.search).get('p')
  if (query) return decode(query)
  const m = /^\/p\/([^/]+)(?:\/|$)/.exec(url.pathname)
  return m ? decode(m[1]) : ''
}

function shape(ok: unknown, message: string): void {
  if (!ok) throw new Error(message)
}

async function getJSON(url: string): Promise<unknown> {
  const res = await fetch(url, { headers: { 'Content-Type': 'application/json' } })
  const text = await res.text()
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = text
    }
  }
  if (!res.ok) {
    if (res.status === 401) {
      // The session is gone: go the way the console goes, and come back here.
      const next = window.location.pathname + window.location.search
      window.location.assign(`/login?next=${encodeURIComponent(next)}`)
      throw new WallApiError(401, '需要登录')
    }
    const message =
      body && typeof body === 'object' && 'error' in body ? String((body as { error: unknown }).error) : `HTTP ${res.status}`
    throw new WallApiError(res.status, message)
  }
  return body
}

export interface WallClient {
  board(): Promise<BoardResponse>
  workers(): Promise<WorkerView[]>
  runs(): Promise<Run[]>
  /** The newest events of one run, oldest first, with the journal's whole length. */
  runEvents(runID: string): Promise<RunEvents>
  /** The project's name, or undefined when the list does not carry the project. */
  projectName(): Promise<string | undefined>
}

export function wallClient(projectID: string): WallClient {
  const base = `/p/${encodeURIComponent(projectID)}`
  return {
    board: async () => {
      const body = await getJSON(`${base}/api/board`)
      const page = body as Partial<BoardResponse> | null
      shape(
        page && typeof page.intents?.total === 'number' && typeof page.goals?.met === 'number' && Array.isArray(page.recent_findings) && Array.isArray(page.running_intents),
        '项目指标响应格式异常',
      )
      return page as BoardResponse
    },
    workers: async () => {
      const body = (await getJSON(`${base}/api/workers`)) as { workers?: unknown } | null
      shape(Array.isArray(body?.workers), '执行者名单响应格式异常')
      return body!.workers as WorkerView[]
    },
    runs: async () => {
      const body = (await getJSON(`${base}/api/runs`)) as { runs?: unknown } | null
      shape(Array.isArray(body?.runs), '运行列表响应格式异常')
      return body!.runs as Run[]
    },
    runEvents: async (runID) => {
      const body = (await getJSON(`${base}/api/runs/${encodeURIComponent(runID)}/events?limit=${EVENT_WINDOW}`)) as {
        events?: unknown
        total?: unknown
      } | null
      shape(Array.isArray(body?.events) && typeof body?.total === 'number', '运行事件响应格式异常')
      return { runID, total: body!.total as number, events: body!.events as RunEvents['events'] }
    },
    projectName: async () => {
      const body = (await getJSON('/api/projects')) as { projects?: unknown } | null
      shape(Array.isArray(body?.projects), '项目列表响应格式异常')
      return (body!.projects as ProjectInfo[]).find((p) => p.id === projectID)?.name
    },
  }
}
