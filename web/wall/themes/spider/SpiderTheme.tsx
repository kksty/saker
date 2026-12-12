// Layout adapted from agent-display SPIDER.
// https://github.com/cyberdaddyleo/agent-display, commit b2f6cec, MIT License.
// Copyright (c) 2026 cyberdaddy.
import type { CSSProperties } from 'react'
import { PHASE_LABEL, isPhaseActive, phaseOf } from '../../../src/lib/decider.ts'
import { bandItems, hubCaption } from '../../data/adapt.ts'
import { FACT_KINDS, sceneWorkers, SLOT_COUNT } from '../../data/scene.ts'
import type { WallThemeProps } from '../../themes.tsx'
import { OpsStageView } from '../ops/Stage.tsx'
import { OpsTyperPanel } from '../ops/TyperPanel.tsx'
import { ContextMeter, FixedBoard, SceneFeed, SceneHeader, ScenePanel, WorkerCard } from '../shared/scene-ui.tsx'
import { SpiderRoom } from './Room.tsx'
import './spider.css'

export default function SpiderTheme(props: WallThemeProps) {
  const { data } = props
  const { board, workers = [] } = data
  const slots = sceneWorkers(board, workers, data.slots)
  const phase = phaseOf(board?.decider)
  const { met = 0, total: goals = 0 } = board?.goals ?? {}
  const counts = FACT_KINDS.map((kind) => board?.facts.by_kind[kind] ?? 0)
  const facts = board?.facts.total ?? 0
  const evidenced = board?.facts.with_evidence ?? 0
  const last = board?.decider
  const contextTokens = isPhaseActive(phase) ? last?.context_tokens : undefined
  const contextWindow = isPhaseActive(phase) ? last?.context_window : undefined
  const coverage = board?.coverage_summary
  return <main className="spider-theme">
    <FixedBoard>
      <div className="spider-layout">
        <SceneHeader {...props} name="SPIDER">
          <div className="spider-goal"><span>目标已达成</span><b>{met} / {goals}</b><progress value={met} max={goals || 1} /></div>
        </SceneHeader>
        <section className="spider-roster" aria-label="执行者工位">
          <article className="scene-worker" data-state={isPhaseActive(phase) ? 'running' : 'idle'}>
            <small>00 / 指挥官</small><strong>指挥官</strong><span>{PHASE_LABEL[phase] ?? phase}</span>
            <ContextMeter tokens={contextTokens} window={contextWindow} ratio={contextTokens != null && contextWindow ? contextTokens / contextWindow : null} />
          </article>
          {slots.map((slot, i) => <div className="spider-slot" style={{ '--slot-ink': `var(--slot-${i % 7})` } as CSSProperties} key={i}>
            <WorkerCard slot={slot} number={i + 1} />
          </div>)}
          <article className="scene-worker spider-coverage">
            <small>覆盖</small>
            <strong>{coverage?.tested ?? 0} 已测 / {coverage?.untested ?? 0} 未测</strong>
            <span>{coverage?.hosts ?? 0} 主机</span>
            {workers.length > SLOT_COUNT && <span>另有 {workers.length - SLOT_COUNT} 个执行者</span>}
          </article>
        </section>
        <section className="spider-stage">
          <SpiderRoom workers={slots} feed={data.feed} goals={goals} met={met} facts={facts}
            active={board?.intents.running ?? 0} commander={Boolean(board?.decider)} commanderActive={isPhaseActive(phase)} />
          <div className="spider-side">
            <div className="ops-root spider-wheel">
              <h2>账本飞轮</h2>
              <OpsStageView goals={board?.goals.open ?? []} caption={hubCaption(board)} band={bandItems(board)} />
            </div>
            <ScenePanel title="账本事件" className="spider-feed"><SceneFeed rows={data.feed} limit={5} /></ScenePanel>
          </div>
        </section>
        <section className="spider-details">
          <ScenePanel title="证据台">
            <div className="spider-evidence"><b>{evidenced} / {facts}</b> 带证据的事实 <span>{facts ? Math.round(100 * evidenced / facts) : 0}%</span></div>
            <div className="spider-categories">{FACT_KINDS.map((kind, i) => <span key={kind}>{kind}<b>{counts[i]}</b></span>)}</div>
            <ol className="spider-facts">{[...(board?.recent_findings ?? []), ...(board?.recent_notes ?? [])].toSorted((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at)).slice(0, 3).map((fact) => <li key={fact.id}>
              <span title={fact.title}>{fact.title}</span><b>{fact.evidence ?? 0} 证据</b>
            </li>)}</ol>
          </ScenePanel>
          <ScenePanel title="指挥官上一轮" className="spider-decision">
            {last?.last_digest && <p>{last.last_digest}</p>}
            {last?.last_actions?.map((action, i) => <p key={i}>{[action.kind, action.id, action.text].filter(Boolean).join(' · ')}</p>)}
            {last?.last_notes?.map((note, i) => <p key={i}>{note}</p>)}
          </ScenePanel>
          <OpsTyperPanel events={data.runEvents} meta={data.runEvents?.runID ?? ''} />
        </section>
      </div>
    </FixedBoard>
  </main>
}
