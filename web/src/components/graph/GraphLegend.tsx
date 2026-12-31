import { useId } from 'react'
import { ChevronDown, Map } from 'lucide-react'
import { useSessionState } from '@/lib/session-state'
import { DEFAULT_GRAPH_PALETTE, type GraphPalette } from '@/graph/palette'

const FACT_KINDS = ['vuln', 'cred', 'access', 'host', 'service', 'loot', 'artifact', 'source', 'note'] as const

const INTENT_STATUSES: readonly [string, string, string?][] = [
  ['排队/等待', 'pending', '排队（pending）和等待意图（waiting）都还没有执行，统一用琥珀色；等待意图不是停放，它会被唤醒。'],
  ['执行中', 'running'],
  ['已停止', 'stopped', 'pending 且带停止字段：上一轮运行失败或被叫停，不自动派发，需显式派发、重试或续跑。'],
  ['完成', 'done'],
  ['停放', 'parked', '已停放，不再出现在工作视图；需要时可显式重开。'],
]

function Dot({ color }: { color: string }) {
  return <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: color }} aria-hidden="true" />
}

function Line({ color, style }: { color: string; style: 'solid' | 'dashed' | 'dotted' | 'double' }) {
  if (style === 'double') {
    return (
      <span className="flex h-3 w-4 shrink-0 flex-col justify-center gap-[2px]" aria-hidden="true">
        <span className="h-0.5 w-4 rounded-full" style={{ background: color }} />
        <span className="h-0.5 w-4 rounded-full" style={{ background: color }} />
      </span>
    )
  }
  return (
    <span
      className="h-0 w-4 shrink-0"
      style={{
        borderTopWidth: 2,
        borderTopStyle: style === 'dotted' ? 'dotted' : style === 'dashed' ? 'dashed' : 'solid',
        borderColor: color,
      }}
      aria-hidden="true"
    />
  )
}

function StatusLine({ intents }: { intents: GraphPalette['intents'] }) {
  return (
    <span
      className="h-0.5 w-4 shrink-0 rounded-full"
      style={{
        background: `linear-gradient(90deg, ${intents.pending}, ${intents.running}, ${intents.done})`,
      }}
      aria-hidden="true"
    />
  )
}

function Ring({ color, dashed = false, width = 1 }: { color: string; dashed?: boolean; width?: number }) {
  return (
    <span
      className="h-3 w-3 shrink-0 rounded-full"
      style={{ border: `${width}px ${dashed ? 'dashed' : 'solid'} ${color}` }}
      aria-hidden="true"
    />
  )
}

function DoubleRing({ color }: { color: string }) {
  return (
    <span
      className="flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full border"
      style={{ borderColor: color, opacity: 0.55 }}
      aria-hidden="true"
    >
      <span className="h-2 w-2 rounded-full border-2" style={{ borderColor: color }} />
    </span>
  )
}

function CrossedDot({ color, crossColor }: { color: string; crossColor: string }) {
  return (
    <span
      className="relative flex h-3 w-3 shrink-0 items-center justify-center rounded-full"
      style={{ background: color }}
      aria-hidden="true"
    >
      <span className="text-[9px] font-bold leading-none" style={{ color: crossColor }}>
        ×
      </span>
    </span>
  )
}

function OriginGlyph({ shape, color }: { shape: 'diamond' | 'double-ring'; color: string }) {
  if (shape === 'diamond') {
    return (
      <span className="flex h-3.5 w-3.5 shrink-0 items-center justify-center" aria-hidden="true">
        <span className="h-2 w-2 rotate-45" style={{ background: color }} />
      </span>
    )
  }
  return (
    <span className="flex h-3.5 w-3.5 shrink-0 items-center justify-center" aria-hidden="true">
      <span
        className="flex h-3.5 w-3.5 items-center justify-center rounded-full border"
        style={{ borderColor: color }}
      >
        <span
          className="h-1.5 w-1.5 rounded-full border"
          style={{ borderColor: color }}
        />
      </span>
    </span>
  )
}

function Row({ children, title }: { children: React.ReactNode; title?: string }) {
  return (
    <span
      className="-mx-1 flex items-center gap-1.5 rounded px-1 py-0.5 text-ink-2 transition-colors hover:bg-surface-2 hover:text-ink"
      title={title}
    >
      {children}
    </span>
  )
}

function GroupTitle({ children }: { children: React.ReactNode }) {
  return <div className="mb-1 mt-2.5 border-t border-hairline pt-2 text-[11px] font-semibold text-ink first:mt-0 first:border-0 first:pt-0">{children}</div>
}

function Hint({ children }: { children: React.ReactNode }) {
  return <div className="mt-1.5 text-[11px] leading-relaxed text-ink-3">{children}</div>
}

export function GraphLegend({ className, palette = DEFAULT_GRAPH_PALETTE }: { className?: string; palette?: GraphPalette }) {
  const { colors, boundaries, edges, facts, goals, intents, rings } = palette
  const [open, setOpen] = useSessionState('graph.legendOpen', false)
  const bodyID = useId()

  return (
    <div
      className={`saker-graph-dock flex min-h-8 w-full flex-col overflow-hidden rounded-xl border border-hairline bg-card text-caption shadow-lifted ${
        open ? 'min-h-40 flex-1' : 'shrink-0'
      } ${className ?? ''}`}
      data-testid="graph-legend"
    >
      <button
        type="button"
        onClick={() => setOpen(value => !value)}
        aria-expanded={open}
        aria-controls={open ? bodyID : undefined}
        className="flex min-h-8 w-full shrink-0 items-center gap-1.5 px-2.5 py-1 text-left transition-colors hover:bg-surface-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
      >
        <Map className="size-3.5 shrink-0 text-info" aria-hidden="true" />
        <span className="saker-section-title">图例</span>
        {!open && (
          <span className="ml-auto hidden items-center gap-2 whitespace-nowrap text-[11px] text-ink-3 @sm/graph:flex">
            <span className="flex items-center gap-1"><Dot color={colors.info} />事实</span>
            <span className="flex items-center gap-1"><span className="h-2 w-3 rounded-full border" style={{ borderColor: intents.running }} aria-hidden="true" />意图</span>
          </span>
        )}
        <ChevronDown className={`ml-auto size-4 shrink-0 text-ink-3 ${open ? '' : '-rotate-90'}`} aria-hidden="true" />
      </button>

      {open && (
        <div id={bodyID} className="saker-scroll saker-graph-legend-body min-h-0 flex-1 overflow-y-auto border-t border-hairline px-3 py-2.5">
          <GroupTitle>事实（节点）</GroupTitle>
          <div className="grid grid-cols-2 gap-x-3 gap-y-0.5">
            {FACT_KINDS.map((name) => (
              <Row key={name}>
                <Dot color={facts[name] ?? colors.ink3} />
                {name}
              </Row>
            ))}
            <Row title="账本里出现图例之外的 fact.kind 时按中性灰绘制，不丢弃；筛选条只列上面这些常用类型">
              <Dot color={colors.ink3} />
              其他类型
            </Row>
            <Row title="任务文档是图的起点">
              <span
                className="h-2 w-3.5 shrink-0 rounded-sm border"
                style={{ borderColor: colors.ink3 }}
                aria-hidden="true"
              />
              项目/任务文档
            </Row>
            <Row title="目标不单独上图：达成后作为终点接到承载证据的事实上，带 ✓ 角标与缓慢呼吸光环；未达成时只在左下「目标进度」卡显示">
              <span
                className="h-2 w-3.5 shrink-0 rounded-sm border"
                style={{ borderColor: goals.met }}
                aria-hidden="true"
              />
              目标（达成后）
            </Row>
            <Row title="事实本身仍在账本里，但已被作者或操作员撤回（withdrawn）：画布保留事实色，再画一个 ×。与「引用边界」的虚环不是同一件事">
              <CrossedDot color={colors.ink2} crossColor={colors.background} />
              已撤回
            </Row>
          </div>

          <GroupTitle>意图状态（节点 / 产出边）</GroupTitle>
          <div className="grid grid-cols-2 gap-x-3 gap-y-0.5">
            {INTENT_STATUSES.map(([name, key, hint]) => (
              <Row key={key} title={hint}>
                <span
                  className="h-2 w-3.5 shrink-0 rounded-sm border"
                  style={{ borderColor: intents[key] ?? colors.ink3 }}
                  aria-hidden="true"
                />
                {name}
              </Row>
            ))}
            <Row title="还没有产出任何事实的意图：画布只画一个虚环（颜色仍跟随意图状态），产出事实后虚环消失">
              <Ring color={colors.ink3} dashed />
              未产出（虚环）
            </Row>
          </div>
          <Hint>
            排队/等待同色（尚未执行）；已停止指 pending 且带停止字段（上一轮失败或被叫停），
            不会自动派发，需显式派发、重试或续跑。
          </Hint>

          <GroupTitle>发起者（第二通道 · 形状）</GroupTitle>
          <div className="space-y-0.5">
            <Row title="created_by_participant_id = commander：指挥官发起，执行者执行">
              <OriginGlyph shape="diamond" color={palette.originMarker} />
              指挥官（实心菱形）
            </Row>
            <Row title="created_by_participant_id = operator：操作员直接发起">
              <OriginGlyph shape="double-ring" color={palette.originMarker} />
              操作员（双环）
            </Row>
            <Row title="旧数据或无法分类的参与者：不画标记，避免把猜测写成发起者">
              <span className="flex h-3.5 w-3.5 shrink-0 items-center justify-center text-ink-3/70" aria-hidden="true">
                —
              </span>
              未记录（不画）
            </Row>
          </div>
          <Hint>
            状态色是第一通道，发起者只用形状区分，形状画在 pill 左上角；不画连线，免得把「谁发起」误读成因果。
          </Hint>

          <GroupTitle>选中的链路</GroupTitle>
          <div className="space-y-0.5">
            <Row title="选中节点后，画布用 1、2、3…… 标出主干顺序">
              <span
                className="saker-nums flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full border text-[9px] font-semibold"
                style={{ borderColor: colors.info, color: colors.ink }}
                aria-hidden="true"
              >
                1
              </span>
              画布上的主干顺序
            </Row>
            <Row title="主干之间的边加粗：整条链按顺序读下来，跨节点的线就是顺序本身">
              <span className="h-0.5 w-4 shrink-0 rounded" style={{ background: colors.ink2 }} aria-hidden="true" />
              主干边（加粗）
            </Row>
            <Row title="一跳旁支：同一个事实还被哪些意图消费、这些意图又产出了什么；留在图上，但比主干暗一档">
              <Dot color={colors.ink3} />
              旁支（次亮）
            </Row>
            <Row title="链路之外的节点只是压暗，不隐藏：全量闭包始终在图上">
              <Dot color={colors.hairline} />
              其余（压暗但可见）
            </Row>
          </div>
          <Hint>
            链路是 DAG：主干回答「怎么走到这一步」，旁支回答「这个事实还能喂给谁」。
          </Hint>

          <GroupTitle>关系（边）</GroupTitle>
          <div className="space-y-0.5">
            <Row title="意图边（步骤 → 产出的每个事实）：颜色跟随意图状态；它表示这次工作产出了什么，不是前提。运行中时显示流动彗星">
              <StatusLine intents={intents} />
              产出（颜色跟随意图状态）
            </Row>
            <Row title="运行中：正在执行的意图产出边和未失效的必要前提边是红色虚线，并沿边显示流动彗星；系统开启减少动效时保留静态红色虚线，不流动">
              <Line color={intents.running} style="dashed" />
              运行中（流动彗星）
            </Row>
            <Row title="from_fact_ids：意图挂载的必要前提，说明这次判断依据哪些事实及版本；蓝色实线。存活事实（含 note、source、playbook）都可作必要前提，不按类型或核验状态设闸；事实→事实的显式推导前提共用该线型，只是断言依据">
              <Line color={edges.premise} style="solid" />
              必要前提
            </Row>
            <Row title="挂载的事实已撤回或不存在：粉色点线，只标注该条前提当前失效，不拦派发；事实被更正或恢复后恢复蓝色实线">
              <Line color={edges.premiseBlocked} style="dotted" />
              必要前提失效（粉色点线）
            </Row>
            <Row title="context_fact_ids：阅读选择，只影响本次阅读的引用，绿色虚线；不是必要前提">
              <Line color={edges.reference} style="dashed" />
              引用（绿色虚线）
            </Row>
            <Row title="pinned_fact_ids：阅读选择，明确固定优先出现在焦点里的上下文，绿色实线双线；不是必要前提">
              <Line color={edges.pin} style="double" />
              固定（绿色实线双线）
            </Row>
            <Row title="事实支持已达成目标所依据的证据（账本 supports 边）；金色细点线">
              <Line color={edges.supports} style="dotted" />
              支持目标
            </Row>
            <Row title="旧卡片的盖章只记录了证据 id 时，由承载该证据的事实连到目标；朴素金色实线，与上面的依据边区分">
              <Line color={edges.goal} style="solid" />
              目标证据（旧盖章）
            </Row>

            <Row title="任务文档到初始意图：图的起点，不是事实关系；灰色细线">
              <Line color={edges.brief} style="solid" />
              任务文档
            </Row>
            <Row title="service 事实落到同名 host 事实上的分组线（宿主机归属）；灰色点线，不算因果">
              <Line color={edges.host} style="dotted" />
              宿主机分组
            </Row>
          </div>
          <Hint>
            必要前提说明这次判断挂载了哪些事实及版本，不是派发闸门；引用/固定只是阅读选择。引用、同实体与
            宿主机分组只表示「读到/属于」，不会被画成因果链。
          </Hint>

          <GroupTitle>画布状态（环，不改节点色）</GroupTitle>
          <div className="grid grid-cols-2 gap-x-3 gap-y-0.5">
            <Row title="点击选中的节点：白色实环；右侧详情面板解释内容">
              <Ring color={rings.selection} width={2} />
              选中（白环）
            </Row>
            <Row title="指针停在节点或边上：灰色细环，仅作预览；点击才固定">
              <Ring color={rings.hover} />
              悬停（灰环）
            </Row>
            <Row title="画布方向键选中的节点：天蓝色环，可与选中/悬停同时出现">
              <Ring color={rings.keyboard} width={2} />
              键盘焦点（蓝环）
            </Row>
            <Row title="搜索命中的节点：红色细环。命中不会被选中态的压暗藏起来">
              <Ring color={rings.match} />
              搜索命中（红环）
            </Row>
            <Row title="搜索结果列表当前的这一项：实红环 + 淡红外环；↑↓ 只移动它，Enter 才定位">
              <DoubleRing color={rings.activeMatch} />
              当前搜索（双环）
            </Row>
            <Row title="事实的 claim_version 高于最新一次核验的版本：琥珀色虚线外环表示现在核验的是旧断言">
              <Ring color={rings.review} dashed />
              旧断言核验
            </Row>
            <Row title="该意图的 run 记录了非致命告警，悬停看详情">
              <span
                className="flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full text-[11px] font-bold"
                style={{ background: colors.warning, color: colors.background }}
                aria-hidden="true"
              >
                !
              </span>
              警告数
            </Row>
            <Row title="Subagent 节点通过虚线连接父运行所属的意图或项目。旧运行仅有调用次数时显示“助×N”">
              <span className="h-3 w-4 shrink-0 rounded border" style={{ borderColor: colors.ai }} aria-hidden="true" />
              Subagent
            </Row>
          </div>

          <Hint>
            选中、悬停、搜索和键盘焦点只加环，不改节点颜色；方块第二行显示实际使用的模型。
            Subagent 卡片显示模式、状态和已上报的用量。
          </Hint>

          <GroupTitle>引用边界（虚环）</GroupTitle>
          <div className="grid grid-cols-2 gap-x-3 gap-y-0.5">
            <Row title="引用指向的记录不在当前快照（账本里仍然存在）。这不是孤立事实，也不是缺失；点开加载它的邻域">
              <Ring color={boundaries.not_loaded} dashed />
              未载入（可展开）
            </Row>
            <Row title="引用指向的 id 在账本里也不存在：点开不会变出内容">
              <Ring color={boundaries.missing} dashed />
              引用缺失
            </Row>
            <Row title="引用的事实已被作者或操作员撤回：记录与证据仍在账本里，但不作为结论或前提">
              <Ring color={boundaries.withdrawn} dashed />
              已撤回引用
            </Row>
          </div>
          <Hint>
            引用边界是「指向的记录不在图上」，三种状态由后端 boundary.state 给出；
            只有「未载入」能点开加载邻域，缺失、已撤回都不会点出内容。
          </Hint>
          <Hint>悬停看详情 · 滚轮缩放 · 拖拽节点（位置保留，重新布局复位） · 右侧面板左缘可拖动调宽</Hint>
        </div>
      )}
    </div>
  )
}
