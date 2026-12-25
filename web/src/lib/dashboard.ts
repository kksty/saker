import type { BoardResponse, BoardView, FleetProject, Goal, ProjectInfo } from './types'

export function sumCounts(counts: (number | undefined)[]) {
  let total = 0
  for (const count of counts) {
    if (count == null || !Number.isSafeInteger(count) || count < 0) return undefined
    total += count
  }
  return total
}

export type FleetLane = FleetProject & { runningLimited?: boolean }

export function fleetLane(project: FleetProject, node: string): FleetLane {
  if (!node) return project
  const running = project.running.filter(row => row.node === node)
  return {
    ...project,
    running,
    recent_runs: project.recent_runs.filter(run => run.node === node),
    intents: { ...project.intents, running: running.length },
    runningLimited: project.running.length !== project.intents.running || project.running.some(row => !row.node),
  }
}

export function runningSummary(lanes: FleetLane[]) {
  return {
    count: sumCounts(lanes.map(lane => lane.intents.running)),
    limited: lanes.some(lane => lane.runningLimited),
  }
}

export function remainingGoals(goals: FleetProject['goals']) {
  if (sumCounts([goals?.total, goals?.met, goals?.closed ?? 0]) === undefined) return undefined
  const left = goals.total - goals.met - (goals.closed ?? 0)
  return left >= 0 ? left : undefined
}

export function cumulativeTokens({ usage }: Pick<FleetProject, 'usage'>) {
  return usage?.known === false ? undefined : sumCounts([usage?.total_tokens])
}

export function openGoalsForPanel(
  goals: readonly Goal[] | undefined,
  board?: Pick<BoardResponse, 'goals'>,
): { id: string; statement: string }[] {
  const items = goals !== undefined
    ? goals.filter((goal) => !goal.closed && !goal.met).map((goal) => ({ id: goal.id, statement: goal.statement }))
    : (board?.goals?.open ?? []).map((goal) => ({ id: goal.id, statement: goal.statement }))
  const currentID = board?.goals?.current_goal_id
  if (!currentID) return items
  return items.toSorted((a, b) => Number(b.id === currentID) - Number(a.id === currentID))
}

export function capacityReading(board: Pick<BoardView, 'capacity' | 'runs'>, project?: Pick<ProjectInfo, 'max_runs_effective'>) {
  const base: NonNullable<BoardView['capacity']> =
    board.capacity ?? ({ running: board.runs.running, limit: project?.max_runs_effective, free: undefined } as NonNullable<BoardView['capacity']>)
  if (base.instance_limit == null && base.instance_free == null) return base
  const projectFree = base.limit === 0 ? undefined : base.free
  const instanceFree = base.instance_limit && base.instance_free != null ? base.instance_free : undefined
  const candidates = [projectFree, instanceFree].filter((value): value is number => value != null)
  return {
    ...base,
    free: candidates.length ? Math.min(...candidates) : base.free,
    project_free: projectFree,
    instance_free: base.instance_free,
  }
}

export function runDistribution(projects: Pick<FleetProject, 'runs'>[]) {
  const values = (key: keyof FleetProject['runs']) => sumCounts(projects.map(p => p.runs?.[key]))
  const total = values('total')
  const parts = [
    { label: '完成', color: 'var(--success)', value: values('done') },
    { label: '在跑', color: 'var(--info)', value: values('running') },
    { label: '失败', color: 'var(--destructive)', value: values('failed') },
    { label: '取消', color: 'var(--ink-3)', value: values('canceled') },
  ]
  if (total === undefined || total !== sumCounts(parts.map(p => p.value))) return undefined
  return { total, parts: parts.map(p => ({ ...p, value: p.value! })) }
}

export function orderProjects(projects: ProjectInfo[], order: string) {
  if (order === 'name') return [...projects].sort((a, b) => a.name.localeCompare(b.name, 'zh-CN', { numeric: true }))
  if (order === 'running') return [...projects].sort((a, b) => (b.running ?? -1) - (a.running ?? -1))
  return projects
}

export function minuteUsage(projects: Pick<FleetProject, 'token_series'>[], snapshot: string, minutes: number, node: string) {
  const end = Math.floor(Date.parse(snapshot) / 60_000)
  if (!Number.isFinite(end) || ![30, 60, 180].includes(minutes)) return undefined
  const start = end - minutes + 1
  const values = new Array<number>(minutes).fill(0)
  for (const project of projects) {
    for (const point of project.token_series ?? []) {
      if (node && point.node !== node) continue
      const index = Math.floor(Date.parse(point.at) / 60_000) - start
      if (!Number.isFinite(index) || index < 0 || index >= minutes || !(point.tokens > 0) || !Number.isSafeInteger(point.tokens)) continue
      values[index] += point.tokens
    }
  }
  const peak = Math.max(...values)
  if (!peak) return undefined
  return { start: start * 60_000, values, peak, total: values.reduce((a, b) => a + b, 0) }
}
