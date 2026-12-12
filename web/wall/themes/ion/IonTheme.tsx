import { useState } from 'react'
import { projectNote } from '../../data/adapt.ts'
import { recentFacts } from '../../../src/lib/recent-facts.ts'
import { FACT_KINDS, sceneWorkers } from '../../data/scene.ts'
import type { WallThemeProps } from '../../themes.tsx'
import { IonPlasma } from './Plasma.tsx'
import { OpsTyperPanel } from '../ops/TyperPanel.tsx'
import { FixedBoard, SceneFeed, SceneHeader, ScenePanel, WorkerCard } from '../shared/scene-ui.tsx'
import './ion.css'

export default function IonTheme(props: WallThemeProps) {
  const { data } = props
  const { board } = data
  const [flat, setFlat] = useState(false)
  const workers = sceneWorkers(board, data.workers ?? [], data.slots).filter((slot) => slot !== null)
  const status = board ? projectNote(board) : undefined
  const latest = data.feed.at(-1)
  const columns = [
    { name: '目标', rows: board?.goals.open.map((goal) => ({ id: goal.id, text: goal.statement })) },
    { name: '待办意图', rows: board?.open_intents.map((intent) => ({ id: intent.id, text: intent.title })) },
    { name: '在跑意图', rows: board?.running_intents.map((intent) => ({ id: intent.id, text: intent.title })) },
    { name: '等待与停止', rows: [...(board?.waiting_intents ?? []).map((intent) => ({ id: intent.id, text: intent.title, detail: '等待中' })),
      ...(board?.stopped_intents ?? []).map((intent) => ({ id: intent.id, text: intent.title, detail: '已停止' }))] },
    { name: '近期事实', rows: recentFacts(board).map((fact) => ({ id: fact.id, text: fact.title, detail: fact.kind })) },
    { name: '账本分类', rows: FACT_KINDS.map((kind) => ({ id: kind, text: kind, detail: String(board?.facts.by_kind[kind] ?? 0) })) },
  ]
  return <main className="ion-theme" data-signal={latest?.verb}>
    <FixedBoard>
      <div className="ion-layout">
        <SceneHeader {...props} name="ION">
          <div className="ion-status"><b>{status?.main}</b><span title={status?.sub}>{status?.sub}</span></div>
          <button className="ion-perspective" type="button" aria-pressed={flat} onClick={() => setFlat((previous) => !previous)}>
            {flat ? '透视视图' : '平面视图'}
          </button>
        </SceneHeader>
        <div className="ion-stage" data-flat={flat}>
          <div className="ion-circuit" aria-hidden="true" />
          <IonPlasma latest={latest} />
          <div className="ion-cards">
            {columns.map(({ name, rows }) => <section className="ion-column" key={name} aria-label={name}>
              <h2>{name}</h2>
              <ul>{rows?.map((row) => <li key={row.id}><span title={row.text}>{row.text}</span>
                {'detail' in row && typeof row.detail === 'string' && <small>{row.detail}</small>}</li>)}</ul>
            </section>)}
          </div>
        </div>
        <div className="ion-lower">
          <ScenePanel title="执行者上下文">
            <div className="ion-workers">{workers.slice(0, 8).map((worker, i) => <WorkerCard key={worker.worker.intent_id} slot={worker} number={i + 1} />)}</div>
            {(data.workers?.length ?? 0) > 8 && <p>另有 {(data.workers?.length ?? 0) - 8} 个执行者</p>}
          </ScenePanel>
          <ScenePanel title="账本事件" className="ion-feed"><SceneFeed rows={data.feed} limit={8} /></ScenePanel>
          <OpsTyperPanel events={data.runEvents} meta={data.runEvents?.runID ?? ''} />
        </div>
      </div>
    </FixedBoard>
  </main>
}
