import { ChevronDown } from 'lucide-react'
import { fmtInt } from '@/lib/format'

export interface ProjectTokenUsage {
  total_tokens?: number
  subagent_tokens?: number
  subagent_sessions?: { open: number; closed: number; unknown: number }
  input_tokens?: number
  output_tokens?: number
  cached_input_tokens?: number
  requests?: number
  missing?: number
  missing_usage?: number
  unknown_usage_runs?: number
  known?: boolean
}

function num(n?: number): string {
  return n === undefined || n === null ? '—' : fmtInt(n)
}

const CAPSULE =
  'group relative inline-flex h-6 shrink-0 items-center gap-1 whitespace-nowrap rounded-sm font-mono text-[11px] text-ink-3 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-offset-2 focus-visible:ring-offset-background'

function Figure({ label, value }: { label: string; value: string }) {
  return (
    <>
      <span className="text-ink-3">{label}</span>
      <span className="saker-nums text-right font-medium text-ink-2">{value}</span>
    </>
  )
}

export function ProjectTokens({ usage }: { usage?: ProjectTokenUsage }) {
  const unknown = !usage || usage.known === false
  const missing = usage?.missing_usage ?? usage?.missing ?? 0
  const unknownRuns = usage?.unknown_usage_runs ?? 0
  return (
    <span
      data-testid="project-tokens"
      role="group"
      tabIndex={0}
      aria-label={unknown ? '模型 token 用量未知，悬停查看说明' : '模型 token 用量，悬停查看明细'}
      className={CAPSULE}
    >
      {unknown ? (
        <span>
          tokens <span className="font-semibold text-ink-2">—</span>
        </span>
      ) : (
        <span>
          tokens <span className="saker-nums text-[11px] font-semibold text-ink">{num(usage.total_tokens)}</span>
        </span>
      )}
      {usage?.subagent_tokens !== undefined && (
        <span className="rounded bg-surface-1 px-1.5 text-ink-2">
          Subagent <span className="saker-nums font-semibold">{num(usage.subagent_tokens)}</span>
        </span>
      )}
      <ChevronDown className="h-3.5 w-3.5 text-ink-3 transition-transform motion-reduce:transition-none group-hover:rotate-180 group-focus-within:rotate-180" />
      { }
      <span className="pointer-events-none absolute left-0 top-full z-30 w-60 rounded-lg border border-hairline bg-popover p-2.5 text-[11px] opacity-0 shadow-elevated transition-opacity group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100 lg:left-auto lg:right-0">
        {unknown ? (
          <span className="block leading-relaxed text-ink-3">痕迹库尚无模型上报用量。</span>
        ) : (
          <>
            <span className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
              {usage.subagent_tokens !== undefined && <Figure label="其中 Subagent" value={num(usage.subagent_tokens)} />}
              {usage.subagent_sessions && (
                <>
                  <Figure label="子会话开放中" value={num(usage.subagent_sessions.open)} />
                  <Figure label="子会话已结束" value={num(usage.subagent_sessions.closed)} />
                  <Figure label="子会话状态未知" value={num(usage.subagent_sessions.unknown)} />
                </>
              )}
              <Figure label="入" value={num(usage.input_tokens)} />
              <Figure label="出" value={num(usage.output_tokens)} />
              <Figure label="缓存" value={num(usage.cached_input_tokens)} />
              {usage.requests !== undefined && <Figure label="请求" value={num(usage.requests)} />}
            </span>
            <span className="mt-2 block border-t border-hairline pt-1.5 leading-relaxed text-ink-3">
              只记录模型上报用量；缓存输入是输入的子集，已计入总数。
            </span>
          </>
        )}
        {missing > 0 && <span className="mt-1 block text-ink-3">其中 {fmtInt(missing)} 次请求未上报用量。</span>}
        {unknownRuns > 0 && <span className="mt-1 block text-ink-3">{fmtInt(unknownRuns)} 个 run 的用量未知。</span>}
      </span>
    </span>
  )
}
