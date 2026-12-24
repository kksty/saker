import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { BoardResponse, Run, WorkerView } from '../src/lib/types.ts'
import { usePoll } from '../src/lib/hooks.ts'
import { completedWorkers, diffFeed, pushFeed, seedFeed, type FeedRow } from './data/adapt.ts'
import { appendContextSample, type ContextSample } from '../src/lib/context-history.ts'
import { EMPTY_SLOTS, reconcileWorkers } from './data/scene.ts'
import { wallClient, wallProjectID } from './data/client.ts'
import { activeRunID, latestFinishedRun } from './data/typer.ts'
import type { RunEvents, WallData } from './data/types.ts'
import {
  DEFAULT_THEME,
  WALL_THEMES,
  nextTheme,
  storeTheme,
  storedTheme,
  themeByID,
  type WallTheme,
} from './themes.tsx'

const POLL_MS = 5000
const NAME_MS = 60000
const NO_PROJECT = '地址里没有项目 id：用 /p/<id>/wall 打开大屏'

const noProject = () => Promise.reject(new Error(NO_PROJECT))
const pad = (n: number) => String(n).padStart(2, '0')

export function WallApp() {
  const projectID = useMemo(() => wallProjectID(window.location), [])
  const client = useMemo(() => (projectID ? wallClient(projectID) : undefined), [projectID])

  const board = usePoll<BoardResponse>(() => (client ? client.board() : noProject()), client ? POLL_MS : 0, [client])
  const workers = usePoll<WorkerView[]>(() => (client ? client.workers() : noProject()), client ? POLL_MS : 0, [client])
  const name = usePoll<string | undefined>(() => (client ? client.projectName() : noProject()), client ? NAME_MS : 0, [client])

  const [followed, setFollowed] = useState<string | undefined>(undefined)
  const liveRun = activeRunID(workers.data, followed, Date.now())
  if (liveRun !== followed) setFollowed(liveRun)
  const readHistory = Boolean(client && workers.data && !workers.data.some((worker) => worker.running))
  const runs = usePoll<Run[] | undefined>(
    () => readHistory ? client?.runs() ?? Promise.resolve(undefined) : Promise.resolve(undefined),
    readHistory ? NAME_MS : 0,
    [client, readHistory, board.data?.runs.total, board.data?.runs.done, board.data?.runs.failed, board.data?.runs.canceled],
  )
  const historicalRun = readHistory ? latestFinishedRun(runs.data) : undefined
  const runID = liveRun ?? historicalRun

  const [feed, setFeed] = useState<readonly FeedRow[]>([])
  const [slots, setSlots] = useState(EMPTY_SLOTS)
  const [contextHistory, setContextHistory] = useState<readonly ContextSample[]>([])
  const previousBoard = useRef<BoardResponse>()
  const previousWorkers = useRef<WorkerView[]>()
  useEffect(() => {
    const next = board.data
    if (!next || previousBoard.current === next) return
    const previous = previousBoard.current
    previousBoard.current = next
    const changes = previous ? diffFeed(previous, next) : seedFeed(next)
    if (changes.length) setFeed((rows) => pushFeed(rows, changes))
    setContextHistory((history) => appendContextSample(history, previous, next))
  }, [board.data])
  useEffect(() => {
    const next = workers.data
    if (!next || previousWorkers.current === next) return
    const changes = completedWorkers(previousWorkers.current, next)
    previousWorkers.current = next
    if (changes.length) setFeed((rows) => pushFeed(rows, changes))
    setSlots((current) => reconcileWorkers(current, next))
  }, [workers.data])

  const events = usePoll<RunEvents | undefined>(
    () => (client && runID ? client.runEvents(runID) : Promise.resolve(undefined)),
    client && runID ? POLL_MS : 0,
    [client, runID],
  )

  const runEvents = useMemo(() => {
    return events.data && events.data.runID === runID ? { ...events.data, historical: !liveRun } : undefined
  }, [events.data, runID, liveRun])

  const failures: string[] = []
  const note = (label: string, error: string | undefined) => {
    if (error) failures.push(`${label}：${error}`)
  }
  if (projectID) {
    note('项目指标', board.error)
    note('执行者名单', workers.error)
    if (readHistory) note('运行列表', runs.error)
    if (runID) note('运行事件', events.error)
    note('项目名（暂以项目 id 显示）', name.error)
  }
  const kept = Boolean(board.data || workers.data)
  const message = projectID
    ? failures.length
      ? `读取失败，${kept ? '显示上次读到的数据' : '尚无数据'}。${failures.join('；')}`
      : ''
    : NO_PROJECT

  const data: WallData = {
    projectID,
    projectName: name.data ?? projectID,
    board: board.data,
    workers: workers.data,
    runEvents,
    feed,
    slots,
    contextHistory,
  }

  useEffect(() => {
    document.title = name.data ? `${name.data} · 作战大屏` : 'SAKER 作战大屏'
  }, [name.data])

  const [themeID, setThemeID] = useState(() => storedTheme())
  const theme: WallTheme = themeByID(themeID) ?? DEFAULT_THEME
  useEffect(() => {
    storeTheme(theme.id)
    document.documentElement.dataset.wallTheme = theme.id
  }, [theme.id])

  const [picker, setPicker] = useState(false)
  const pickerOpen = useRef(false)
  pickerOpen.current = picker
  const opener = useRef<HTMLElement | null>(null)
  const panel = useRef<HTMLDivElement>(null)
  const latest = useRef(theme)
  latest.current = theme

  const openPicker = useCallback(() => {
    opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    setPicker(true)
  }, [])
  const closePicker = useCallback(() => {
    setPicker(false)
    opener.current?.focus()
  }, [])

  useEffect(() => {
    if (!picker) return
    const current = panel.current?.querySelector<HTMLElement>('[aria-current="true"]') ?? panel.current?.querySelector<HTMLElement>('.wall-tcard')
    current?.focus()
  }, [picker])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && pickerOpen.current) {
        setPicker(false)
        opener.current?.focus()
        return
      }
      const tag = e.target instanceof Element ? e.target.tagName : ''
      if ((e.key === 't' || e.key === 'T') && !e.metaKey && !e.ctrlKey && !e.altKey && !e.isComposing && !/INPUT|TEXTAREA|SELECT/.test(tag)) {
        setThemeID(nextTheme(latest.current.id).id)
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  return (
    <>
      {message && (
        <div className="wall-err" role="alert">
          {message}
        </div>
      )}
      <div className="wall-theme" data-wall-theme={theme.id}>
        <Suspense fallback={<p className="wall-loading" role="status">正在加载主题…</p>}>
          <theme.Component data={data} onPickTheme={openPicker} />
        </Suspense>
      </div>
      {picker && (
        <div
          className="wall-picker"
          onClick={(e) => {
            if (e.target === e.currentTarget) closePicker()
          }}
        >
          <div className="wall-pk" role="dialog" aria-modal="true" aria-labelledby="wall-pk-title" ref={panel}>
            <div className="wall-pk-h">
              <b id="wall-pk-title">SAKER 作战大屏</b>
              <span>THEME SERIES · 主题</span>
              <button className="wall-pk-x" type="button" aria-label="关闭" onClick={closePicker}>
                ✕
              </button>
            </div>
            <div className="wall-pk-list">
              {WALL_THEMES.map((entry, i) => (
                <button
                  key={entry.id}
                  className="wall-tcard"
                  type="button"
                  aria-current={entry.id === theme.id}
                  onClick={() => {
                    setThemeID(entry.id)
                    closePicker()
                  }}
                >
                  <span className={`wall-sw wall-sw-${entry.id}`} aria-hidden="true" />
                  <span className="wall-tn">
                    <b>
                      {pad(i + 1)} · {entry.label}
                    </b>
                    <small>{entry.blurb}</small>
                  </span>
                  <em>当前</em>
                </button>
              ))}
            </div>
            <div className="wall-pk-f">
              <span>按 T 键直接轮换主题 · 选择会被记住</span>
              <span>OPS / SPIDER / NEURAL · agent-display（MIT）</span>
            </div>
          </div>
        </div>
      )}
    </>
  )
}
