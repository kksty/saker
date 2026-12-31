import { useEffect, useState } from 'react'
import { Badge, Button, Callout } from '@cyber/ui'
import { api } from '@/lib/api'
import { errorText } from '@/lib/error-text'
import { fmtTime } from '@/lib/format'
import { useLoad } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import {
  compareBasisLabel,
  compareBasisTone,
  compareEffectiveDate,
  compareEffectiveDateText,
  compareEvidenceNotChecked,
  compareEvidenceNeedsAttention,
  compareEvidenceStatusLabel,
  compareEvidenceTone,
  compareFactDeepLink,
  compareIntentDeepLink,
  compareMentionAuthorLine,
  compareMentionFieldsText,
  compareMentionIsNoteLike,
  compareMentionKey,
  compareMentionNamesBoth,
  compareMentionNoteVersionText,
  compareMentionTargetsLabel,
  compareMentionTextLabel,
  compareMentionVersionText,
  compareMentionWrittenAtText,
  comparePathEdgeKind,
  comparePathEdgeLabel,
  comparePathLabel,
  comparePremiseItems,
  comparePremiseMentions,
  comparePremiseOwnerLabel,
  compareRecordTypeLabel,
  compareReferenceGroups,
  compareSideIsOldVersion,
  compareSideTitle,
  compareSideUnknownLines,
} from '@/lib/fact-compare'
import { compareSidePremisesView } from '@/lib/fact-premises'
import type {
  Fact,
  FactCompareMention,
  FactComparePath,
  FactCompareResult,
  FactCompareSide,
} from '@/lib/types'

interface CompareRequest {
  with: string
  claim?: number
  with_claim?: number
}

function claimInputValue(raw: number | undefined): string {
  return raw && raw > 0 ? String(raw) : ''
}

function parseClaimInput(raw: string): number | undefined {
  const value = raw.trim()
  if (!value) return undefined
  const n = Number(value)
  return Number.isInteger(n) && n > 0 ? n : undefined
}

export function FactCompare({
  fact,
  claimVersion,
  initialWith,
  initialWithClaim,
}: {
  fact: Fact
  claimVersion?: number
  initialWith?: string
  initialWithClaim?: number
}) {
  const [withID, setWithID] = useState(initialWith ?? '')
  const [leftClaimRaw, setLeftClaimRaw] = useState(claimInputValue(claimVersion))
  const [rightClaimRaw, setRightClaimRaw] = useState(claimInputValue(initialWithClaim))
  const [inputError, setInputError] = useState('')
  const [request, setRequest] = useState<CompareRequest | null>(
    initialWith ? { with: initialWith, claim: claimVersion, with_claim: initialWithClaim } : null,
  )

  const compare = useLoad<FactCompareResult | null>(
    () =>
      request
        ? api.factCompare(fact.id, { with: request.with, claim: request.claim, with_claim: request.with_claim })
        : Promise.resolve(null),
    [fact.id, request?.with, request?.claim, request?.with_claim],
  )

  useEffect(() => {
    setWithID(initialWith ?? '')
    setLeftClaimRaw(claimInputValue(claimVersion))
    setRightClaimRaw(claimInputValue(initialWithClaim))
    setInputError('')
    setRequest(initialWith ? { with: initialWith, claim: claimVersion, with_claim: initialWithClaim } : null)
    compare.setData(null)
  }, [fact.id, claimVersion, initialWith, initialWithClaim, compare.setData])

  function submit() {
    const withFact = withID.trim()
    if (!withFact) return
    const claim = parseClaimInput(leftClaimRaw)
    const withClaim = parseClaimInput(rightClaimRaw)
    if (leftClaimRaw.trim() && claim === undefined) {
      setInputError('左侧断言版本必须是从 1 开始的整数；留空表示当前版本。')
      return
    }
    if (rightClaimRaw.trim() && withClaim === undefined) {
      setInputError('右侧断言版本必须是从 1 开始的整数；留空表示当前版本。')
      return
    }
    setInputError('')
    compare.setData(null)
    setRequest({
      with: withFact,
      claim,
      with_claim: withClaim,
    })
  }

  return (
    <div className="space-y-2.5 border-t border-hairline pt-2.5" data-fact-compare>
      <div className="flex flex-wrap items-center gap-2">
        <span className="saker-eyebrow">对照（呈现分歧）</span>
        {claimVersion ? (
          <Badge size="sm" variant="muted" title="事实深链指定的断言版本；不是当前版本时，旧版正文按对照区读取">
            深链断言 v{claimVersion}
          </Badge>
        ) : null}
      </div>
      <div className="text-[12px] leading-relaxed text-ink-2">
        只读对照两版原件与版本。直接引用、间接关联、缺口分开显示；没有记录同时命名双方时不会补造关系。
      </div>

      <div className="flex flex-wrap items-end gap-1.5">
        <label className="flex min-w-0 flex-col gap-0.5 text-[11px] text-ink-3">
          对照事实 ID
          <input
            value={withID}
            onChange={(event) => setWithID(event.target.value)}
            placeholder="f_…（同一条事实可填自身 ID 对照不同断言版本）"
            className="w-64 rounded border border-hairline bg-surface-1 px-1.5 py-1 font-mono text-[12px] text-ink outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          />
        </label>
        <label className="flex flex-col gap-0.5 text-[11px] text-ink-3">
          左侧断言版本
          <input
            value={leftClaimRaw}
            onChange={(event) => setLeftClaimRaw(event.target.value)}
            placeholder="当前"
            inputMode="numeric"
            className="w-20 rounded border border-hairline bg-surface-1 px-1.5 py-1 font-mono text-[12px] text-ink outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          />
        </label>
        <label className="flex flex-col gap-0.5 text-[11px] text-ink-3">
          右侧断言版本
          <input
            value={rightClaimRaw}
            onChange={(event) => setRightClaimRaw(event.target.value)}
            placeholder="当前"
            inputMode="numeric"
            className="w-20 rounded border border-hairline bg-surface-1 px-1.5 py-1 font-mono text-[12px] text-ink outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          />
        </label>
        <Button size="xs" variant="soft" disabled={!withID.trim() || compare.loading || compare.refreshing} onClick={submit}>
          {compare.loading || compare.refreshing ? '读取中…' : '对照'}
        </Button>
      </div>
      {inputError ? <div className="text-[11px] text-warn" role="alert">{inputError}</div> : null}

      {compare.error ? (
        <Callout tone="warning">
          对照读不全：{compare.error}
          <div className="mt-1">
            <Button size="xs" variant="outline" onClick={compare.reload}>
              重试读取
            </Button>
          </div>
        </Callout>
      ) : null}

      {compare.data ? (
        <CompareView data={compare.data} />
      ) : !compare.loading && !compare.refreshing && request ? (
        <div className="text-[12px] text-ink-3">没有读到对照结果。</div>
      ) : null}
    </div>
  )
}

function CompareView({ data }: { data: FactCompareResult }) {
  const pathname = window.location.pathname
  return (
    <div className="space-y-2.5">
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge size="sm" variant={compareBasisTone(data.basis)}>{compareBasisLabel(data.basis)}</Badge>
        <span className="font-mono text-[11px] saker-nums text-ink-3" title="读取时点与账本快照">
          {fmtTime(data.read_at)} · 快照 #{data.snapshot_version.seq}
        </span>
      </div>
      <div className="text-[12px] leading-relaxed text-ink-2">{data.basis_note}</div>
      <div className="text-[11px] leading-relaxed text-ink-3">
        直接：记录字段或显式推导前提直接指向对照双方，并标出引用版本。间接：沿图谱关系可达，只说明关联路径，不代表双方抵触。
      </div>

      <div className="grid gap-2 md:grid-cols-2">
        <CompareSideCard side={data.left} other={data.right} pathname={pathname} />
        <CompareSideCard side={data.right} other={data.left} pathname={pathname} />
      </div>

      <CompareDirectBlock data={data} pathname={pathname} />
      {data.indirect ? <CompareIndirectBlock data={data} pathname={pathname} /> : null}
      <CompareGaps data={data} />
      {data.hints && data.hints.length > 0 ? (
        <div className="space-y-1">
          <div className="saker-eyebrow">未核实的线索（不计入引用）</div>
          {data.hints.map((hint, i) => (
            <div key={`${hint.from}:${i}`} className="rounded border border-warning/30 bg-warning/[0.06] px-2 py-1 text-[12px] text-ink-2">
              <div className="font-medium">线索 · 未核实</div>
              <div className="saker-break">{hint.text}</div>
              <div className="text-ink-3">{hint.note}</div>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  )
}

function CompareSideCard({
  side,
  other,
  pathname,
}: {
  side: FactCompareSide
  other: FactCompareSide
  pathname: string
}) {
  const assertion = side.assertion
  const factLink = compareFactDeepLink(pathname, side, other)
  const effective = compareEffectiveDate(side)
  return (
    <div className="rounded-md border border-hairline bg-surface-2/30 px-2.5 py-2" data-compare-side={side.fact_id}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="saker-break min-w-0 flex-1 font-mono text-[11px] text-ink" title={side.fact_id}>
          {compareSideTitle(side)}
        </span>
        {compareSideIsOldVersion(side) ? (
          <Badge size="sm" variant="muted" title="对照的是该事实的旧断言版本；旧版核验判断不套到新版本">
            旧版本
          </Badge>
        ) : null}
        {side.withdrawn ? (
          <Badge size="sm" variant="warning">已撤回</Badge>
        ) : null}
      </div>
      <div className="mt-1 flex flex-wrap items-center gap-1.5">
        <Button size="xs" variant="ghost" className="px-1 text-[11px]" onClick={() => navigate(factLink)} title="在事实图上打开这一版断言">
          事实深链（v{side.claim_version}）→
        </Button>
        {side.links
          .filter((link) => link.kind === 'intent')
          .map((link) => (
            <Button
              key={`intent:${link.id}`}
              size="xs"
              variant="ghost"
              className="px-1 text-[11px]"
              onClick={() => navigate(compareIntentDeepLink(pathname, link.id))}
              title="在意图图上定位这条事实的来源意图"
            >
              意图 {link.id} →
            </Button>
          ))}
      </div>

      {side.withdrawn && side.retraction ? (
        <Callout tone="warning">
          撤回理由：{side.retraction.reason || '未记录'}
          {side.retraction.by ? ` · ${side.retraction.by}` : ''}
          {side.retraction.at ? ` · ${fmtTime(side.retraction.at)}` : ''}
          <div className="mt-0.5">{side.retraction.note}</div>
        </Callout>
      ) : null}

      {assertion ? (
        <div className="mt-1.5 space-y-1">
          {assertion.withheld ? (
            <Callout tone="warning">
              本次读取未展示这一版的正文：{assertion.withheld.note || assertion.withheld.reason}
            </Callout>
          ) : (
            <>
              <div className="saker-break text-[12px] font-medium text-ink">{assertion.title || '（无标题）'}</div>
              {assertion.summary ? (
                <div className="saker-break text-[12px] leading-relaxed text-ink-2">{assertion.summary}</div>
              ) : null}
            </>
          )}
          {assertion.summary_truncated ? (
            <div className="text-[11px] text-warning">本次读取展示的摘要被裁剪；完整摘要不在这个视图里。</div>
          ) : null}
          {assertion.doc ? (
            <details className="rounded border border-hairline px-1.5 py-1">
              <summary className="cursor-pointer select-none text-[11px] text-ink-3">正文（{assertion.doc.length} 字）</summary>
              <div className="saker-break mt-1 max-h-64 overflow-auto whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2">
                {assertion.doc}
              </div>
            </details>
          ) : null}
        </div>
      ) : (
        <div className="mt-1.5 text-[12px] text-warning">该断言版本的内容未知；下面只列缺口与入口。</div>
      )}

      <div className="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-0.5 text-[11px]">
        <span className="text-ink-3">生效日</span>
        <span className={`saker-break ${effective.kind === 'provided' ? 'text-ink-2' : 'text-warning'}`}>
          {compareEffectiveDateText(side, fmtTime)}
        </span>
        <SideTime label="观察于" value={side.times.observed_at} />
        <SideTime label="首次创建" value={side.times.first_created_at} />
        <SideTime label="该版入账" value={side.times.entered_at} />
        <SideTime label="该版声明" value={side.times.declared_at} />
      </div>
      {side.times.unknown && side.times.unknown.length > 0 ? (
        <div className="text-[11px] leading-relaxed text-ink-3">
          {side.times.unknown.map((line, i) => (
            <div key={i}>未知：{line}</div>
          ))}
        </div>
      ) : null}
      {compareSideUnknownLines(side).length > (side.times.unknown?.length ?? 0) ? (
        <div className="text-[11px] leading-relaxed text-ink-3">
          {(side.unknown ?? []).map((line, i) => (
            <div key={i}>未知：{line}</div>
          ))}
        </div>
      ) : null}

      <CompareSidePremises side={side} pathname={pathname} />

      <div className="mt-1.5 border-t border-hairline pt-1.5">
        <div className="text-[11px] text-ink-3">原件（{side.evidence.length}）</div>
        {side.evidence.length === 0 ? (
          <div className="text-[12px] text-ink-3">该断言版本没有引用原件。</div>
        ) : (
          <div className="space-y-1">
            {side.evidence.map((ev) => (
              <div key={ev.id} className="rounded border border-hairline px-1.5 py-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="saker-break min-w-0 flex-1 font-mono text-[11px] text-ink-2" title={ev.uri || ev.id}>
                    {ev.name || ev.uri || ev.id}
                  </span>
                  <Badge size="sm" variant={compareEvidenceTone(ev.digest_status)}>{compareEvidenceStatusLabel(ev.digest_status)}</Badge>
                  {ev.found ? (
                    <a
                      href={api.evidenceDownloadURL(ev.id)}
                      download
                      className="text-[11px] text-ink-3 underline-offset-2 hover:text-ink hover:underline"
                    >
                      下载
                    </a>
                  ) : null}
                </div>
                {ev.digest_note ? <div className="text-[11px] text-ink-3">{ev.digest_note}</div> : null}
                {ev.attribution === 'unattributed' ? (
                  <div className="text-[11px] text-warning">{ev.attribution_note}</div>
                ) : null}
                {compareEvidenceNotChecked(ev) ? (
                  <div className="text-[11px] text-ink-3">摘要未在本读取中校验，不能当作已核验原件。</div>
                ) : null}
                {compareEvidenceNeedsAttention(ev) && ev.digest_status === 'no_row' ? (
                  <div className="text-[11px] text-warning">缺口：引用存在，账本没有对应原件行。</div>
                ) : null}
              </div>
            ))}
          </div>
        )}
        {side.missing_evidence_ids && side.missing_evidence_ids.length > 0 ? (
          <div className="mt-0.5 text-[11px] text-warning">缺原件行：{side.missing_evidence_ids.join('、')}</div>
        ) : null}
        {side.refs && side.refs.length > 0 ? (
          <div className="mt-1">
            <div className="text-[11px] text-ink-3">出处（打不开，{side.refs.length}）</div>
            {side.refs.map((ref, i) => (
              <div key={i} className="saker-break font-mono text-[11px] text-ink-3">
                {ref.scheme}:{ref.locator}
              </div>
            ))}
          </div>
        ) : null}
      </div>

      <div className="mt-1.5 border-t border-hairline pt-1.5">
        <div className="text-[11px] text-ink-3">该版核验判断（{side.reviews.length}）· 未交卷尝试（{side.review_attempts.length}）</div>
        {side.reviews.length === 0 ? (
          <div className="text-[12px] text-ink-3">该断言版本没有有效核验判断。</div>
        ) : (
          side.reviews.map((review) => (
            <div key={review.id} className="rounded border border-hairline px-1.5 py-1 text-[12px]">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge size="sm" variant={review.verdict === 'pass' ? 'success' : review.verdict === 'reject' ? 'danger' : 'warning'}>
                  {review.verdict}
                </Badge>
                <span className="font-mono text-[11px] text-ink-3">v{review.claim_version ?? '?'}</span>
                <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">{fmtTime(review.created_at)}</span>
              </div>
              {review.notes ? <div className="saker-break mt-0.5 text-ink-2">{review.notes}</div> : null}
              {review.diagnostic ? <div className="saker-break mt-0.5 text-ink-3">平台诊断：{review.diagnostic}</div> : null}
            </div>
          ))
        )}
        {side.review_attempts.length > 0 ? (
          <div className="mt-0.5 space-y-0.5">
            {side.review_attempts.map((attempt) => (
              <div key={attempt.id} className="text-[11px] text-ink-3">
                未交卷尝试：{attempt.diagnostic || '平台没有记录失败原因。'}
              </div>
            ))}
          </div>
        ) : null}
        {side.reviews_other_versions ? (
          <div className="text-[11px] text-ink-3">
            另有 {side.reviews_other_versions} 条判断绑定其他断言版本：只作计数，不套到本版。
          </div>
        ) : null}
        {side.reviews_unknown_version ? (
          <div className="text-[11px] text-ink-3">
            另有 {side.reviews_unknown_version} 条核验记录没有断言版本：不能套到本版。
          </div>
        ) : null}
      </div>

      <div className="mt-1.5 border-t border-hairline pt-1 font-mono text-[11px] saker-nums text-ink-3" title="历史修订沿用既有分页读法，不重算旧回执">
        历史修订：{side.history.query} · 版本 [{side.history.versions.join(', ')}] · {side.history.entries} 行
      </div>
      {side.history.note ? <div className="text-[11px] text-ink-3">{side.history.note}</div> : null}
    </div>
  )
}

function CompareSidePremises({ side, pathname }: { side: FactCompareSide; pathname: string }) {
  const view = compareSidePremisesView(side)
  return (
    <div className="mt-1.5 border-t border-hairline pt-1.5" data-compare-premises data-premise-state={view.state}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-[11px] text-ink-3">显式推导前提</span>
        <Badge
          size="sm"
          variant={view.state === 'recorded' ? 'primary' : view.state === 'explicit_empty' ? 'secondary' : 'muted'}
          title="作者在断言里显式写下的前提与当时版本；未记录不等于没有前提"
        >
          {view.label}
        </Badge>
      </div>
      {view.state === 'unknown' && (
        <div className="mt-0.5 text-[11px] leading-relaxed text-ink-3">
          未记录推导依据：无法判断这条断言依赖哪些旧断言，不能当作“没有前提”。
        </div>
      )}
      {view.state === 'explicit_empty' && (
        <div className="mt-0.5 text-[11px] leading-relaxed text-ink-2">
          作者明确声明没有把其他断言当作推导前提。
        </div>
      )}
      {view.state === 'recorded' && (
        <div className="mt-0.5 space-y-0.5">
          {view.items.map((item) => (
            <div key={`${item.fact_id}:${item.claim_version}`} className="flex flex-wrap items-center gap-1.5 text-[11px]">
              <button
                type="button"
                className="rounded bg-surface-2 px-1.5 py-0.5 font-mono text-ink-2 hover:text-primary"
                title={`打开 ${item.version_label}（引用时的版本，不改绑最新版）`}
                onClick={() => navigate(compareFactDeepLink(pathname, { fact_id: item.fact_id, claim_version: item.claim_version }))}
              >
                {item.version_label}
              </button>
              <Badge size="sm" variant={item.state === 'current' ? 'success' : 'warning'}>{item.state_label}</Badge>
              {item.note && <span className="saker-break text-ink-3">{item.note}</span>}
            </div>
          ))}
        </div>
      )}
      {view.note && <div className="mt-0.5 text-[11px] leading-relaxed text-ink-3">{view.note}</div>}
    </div>
  )
}

function SideTime({ label, value }: { label: string; value?: string }) {
  return (
    <>
      <span className="text-ink-3">{label}</span>
      <span className="saker-break text-ink-2">{value ? fmtTime(value) : '未知'}</span>
    </>
  )
}

function CompareDirectBlock({ data, pathname }: { data: FactCompareResult; pathname: string }) {
  const groups = compareReferenceGroups(data.direct_references)
  const premiseMentions = comparePremiseMentions(data.direct_references)
  const leftID = data.left.fact_id
  const rightID = data.right.fact_id
  const seen = new Set<string>()
  return (
    <div className="space-y-1.5 border-t border-hairline pt-2" data-fact-compare-direct>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="saker-eyebrow">直接引用</span>
        <span className="font-mono text-[11px] saker-nums text-ink-3">
          双方 {data.direct_references.shared_count} · 左 {data.direct_references.left_only_count} · 右 {data.direct_references.right_only_count}
          {data.direct_references.truncated ? ' · 部分列出' : ''}
        </span>
      </div>
      <div className="text-[12px] leading-relaxed text-ink-2">{data.direct_references.note}</div>
      {premiseMentions.length > 0 ? (
        <div className="space-y-1" data-fact-compare-premises>
          <div className="text-[11px] font-medium text-ink-2">显式推导前提（声明版本，直接依据）</div>
          <div className="text-[11px] text-ink-3">
            这些是作者在断言里明确写下的前提与当时版本；没有记录前提不等于没有依据。
          </div>
          {premiseMentions.map((mention) => (
            <PremiseMentionCard key={compareMentionKey(mention)} mention={mention} leftID={leftID} rightID={rightID} pathname={pathname} />
          ))}
        </div>
      ) : null}
      {groups.map((group) =>
        group.rows.length === 0 ? null : (
          <div key={group.key} className="space-y-1">
            <div className="text-[11px] font-medium text-ink-2">
              {group.label}（{group.rows.length}）
            </div>
            <div className="text-[11px] text-ink-3">{group.note}</div>
            {group.rows.map((mention) => {
              const key = compareMentionKey(mention)
              if (seen.has(key)) return null
              seen.add(key)
              const display: FactCompareMention = {
                ...mention,
                claim_versions: {
                  ...(mention.claim_versions?.[leftID] !== undefined ? { [leftID]: mention.claim_versions[leftID] } : {}),
                  ...(mention.claim_versions?.[rightID] !== undefined ? { [rightID]: mention.claim_versions[rightID] } : {}),
                },
                targets: [
                  ...(mention.targets.includes('left') ? (['left'] as const) : []),
                  ...(mention.targets.includes('right') ? (['right'] as const) : []),
                ],
              }
              return <MentionWithIDs key={key} mention={display} leftID={leftID} rightID={rightID} pathname={pathname} />
            })}
          </div>
        ),
      )}
    </div>
  )
}

function PremiseMentionCard({
  mention,
  leftID,
  rightID,
  pathname,
}: {
  mention: FactCompareMention
  leftID: string
  rightID: string
  pathname: string
}) {
  const items = comparePremiseItems(mention)
  return (
    <div className="rounded border border-hairline px-1.5 py-1 text-[12px]" data-fact-premise-mention>
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge size="sm" variant="primary">推导前提</Badge>
        <span className="text-[11px] text-ink-2">{comparePremiseOwnerLabel(mention, leftID, rightID)} 的声明前提</span>
        <span className="ml-auto font-mono text-[11px] text-ink-3" title={mention.record_id}>{mention.record_id}</span>
      </div>
      {mention.label ? <div className="saker-break text-[11px] text-ink-2">{mention.label}</div> : null}
      {items.length === 0 ? (
        <div className="text-[11px] text-warning">记录标记为显式前提，但没有可读的前提事实与版本。</div>
      ) : (
        <div className="mt-0.5 flex flex-wrap gap-1">
          {items.map((item) => (
            <button
              key={item.fact_id}
              type="button"
              className="rounded bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-2 hover:text-primary"
              title={item.claim_version ? `打开 ${item.fact_id} 的断言 v${item.claim_version}` : '打开事实；前提版本未记录'}
              onClick={() => navigate(compareFactDeepLink(pathname, { fact_id: item.fact_id, claim_version: item.claim_version ?? 0 }))}
            >
              {item.version_label}
            </button>
          ))}
        </div>
      )}
      <div className="text-[11px] text-ink-3">
        直接声明：仅列出作者写明的推导前提及版本；其余字段引用仍按「直接引用」分组单独显示。
      </div>
    </div>
  )
}

function MentionWithIDs({
  mention,
  leftID,
  rightID,
  pathname,
}: {
  mention: FactCompareMention
  leftID: string
  rightID: string
  pathname: string
}) {
  const noteLike = compareMentionIsNoteLike(mention)
  const noteVersionText = compareMentionNoteVersionText(mention)
  return (
    <div className="rounded border border-hairline px-1.5 py-1 text-[12px]">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="font-medium text-ink">{compareRecordTypeLabel(mention.record_type)}</span>
        <span className="saker-break min-w-0 font-mono text-[11px] text-ink-3" title={mention.record_id}>
          {mention.record_id}
        </span>
        <Badge size="sm" variant={compareMentionNamesBoth(mention) ? 'primary' : 'muted'}>
          {compareMentionTargetsLabel(mention)}
        </Badge>
        {!noteLike && mention.at ? (
          <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">{fmtTime(mention.at)}</span>
        ) : null}
      </div>
      {mention.label ? <div className="saker-break text-[11px] text-ink-2">{mention.label}</div> : null}
      {noteLike || noteVersionText ? (
        <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] text-ink-2">
          {noteLike ? (
            <>
              <span>{compareMentionAuthorLine(mention)}</span>
              <span>写于：{compareMentionWrittenAtText(mention, fmtTime)}</span>
            </>
          ) : null}
          {noteVersionText ? (
            <span title="笔记自身的修订号，不是它引用的断言版本">{noteVersionText}</span>
          ) : null}
        </div>
      ) : null}
      {mention.text ? (
        <div className="mt-0.5">
          <div className="text-[11px] text-ink-3">{compareMentionTextLabel(mention.record_type)}：</div>
          <div className="saker-break whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2">{mention.text}</div>
        </div>
      ) : noteLike ? (
        <div className="text-[11px] text-warning">本次读取没有这条笔记的正文。</div>
      ) : null}
      <div className="font-mono text-[11px] text-ink-3">{compareMentionFieldsText(mention)}</div>
      <div className="flex flex-wrap gap-x-3 text-[11px] text-ink-2">
        {mention.targets.includes('left') ? <span>左（{leftID}）：{compareMentionVersionText(mention, leftID)}</span> : null}
        {mention.targets.includes('right') ? <span>右（{rightID}）：{compareMentionVersionText(mention, rightID)}</span> : null}
      </div>
      {mention.record_versions && Object.keys(mention.record_versions).length > 0 ? (
        <div className="font-mono text-[11px] text-ink-3">
          记录版本（不是断言版本）：
          {Object.entries(mention.record_versions)
            .map(([id, version]) => `${id}@${version}`)
            .join('、')}
        </div>
      ) : null}
      {mention.intent_id ? (
        <button
          type="button"
          className="mt-0.5 text-[11px] text-primary underline-offset-2 hover:underline"
          onClick={() => navigate(compareIntentDeepLink(pathname, mention.intent_id as string))}
        >
          意图深链 {mention.intent_id} →
        </button>
      ) : null}
    </div>
  )
}

function CompareIndirectBlock({ data, pathname }: { data: FactCompareResult; pathname: string }) {
  const indirect = data.indirect
  if (!indirect) return null
  return (
    <div className="space-y-1 border-t border-hairline pt-2" data-fact-compare-indirect>
      <span className="saker-eyebrow">间接关联</span>
      <div className="text-[12px] leading-relaxed text-ink-2">{indirect.note}</div>
      {indirect.premise_paths !== undefined ? (
        <div className="space-y-1" data-fact-compare-premise-paths>
          <div className="text-[11px] font-medium text-ink-2">显式推导路径（已知依赖，只沿 fact→fact 前提边）</div>
          <div className="text-[11px] text-ink-3">
            按所选断言的 fact_id@claim_version 逐跳读取声明时的前提版本；版本缺失保留未知并列出缺口，不用当前版本补齐。以下影响范围另按当前账本计算。
          </div>
          {indirect.premise_paths.length === 0 ? (
            <div className="text-[12px] text-ink-3">
              未找到只经显式推导前提的路径；没有记录前提不等于没有依赖。下面的图谱可达路径只是关联，不是已知推导依赖。
            </div>
          ) : (
            indirect.premise_paths.map((path, i) => <ComparePathRow key={`premise:${i}`} path={path} pathname={pathname} />)
          )}
        </div>
      ) : null}
      <div className="text-[11px] font-medium text-ink-2">图谱可达路径（可能经意图挂载/产出，不代表已知推导依赖）</div>
      {indirect.paths.length === 0 ? (
        <div className="text-[12px] text-ink-3">本次查询未找到关联路径，仍可能存在更长的路径。</div>
      ) : (
        indirect.paths.map((path, i) => <ComparePathRow key={`path:${i}`} path={path} pathname={pathname} />)
      )}
      {indirect.left_impact || indirect.right_impact ? (
        <>
          <div className="text-[11px] font-medium text-ink-2">当前影响范围（按当前账本关系，不随所选历史断言版本）</div>
          <div className="grid gap-1 text-[11px] text-ink-3 md:grid-cols-2">
            <ImpactLine label="左侧影响范围" impact={indirect.left_impact} />
            <ImpactLine label="右侧影响范围" impact={indirect.right_impact} />
          </div>
        </>
      ) : null}
    </div>
  )
}

function ComparePathRow({ path, pathname }: { path: FactComparePath; pathname: string }) {
  return (
    <div className="rounded border border-hairline px-1.5 py-1 text-[12px]">
      <div className="saker-break font-mono text-[11px] text-ink-2">{comparePathLabel(path)}</div>
      <div className="text-[11px] text-ink-3">
        {path.hops} 跳 · {path.note ?? '间接关联不代表双方互相抵触'}
      </div>
      {path.gaps && path.gaps.length > 0 ? (
        <ul className="mt-0.5 list-disc space-y-0.5 pl-4 text-[11px] leading-relaxed text-warning" data-fact-compare-path-gaps>
          {path.gaps.map((gap, index) => (
            <li key={index} className="saker-break">{gap}</li>
          ))}
        </ul>
      ) : null}
      {path.edges && path.edges.length > 0 ? (
        <div className="mt-0.5 space-y-0.5" data-fact-compare-path-edges>
          {path.edges.map((edge, index) => {
            const kind = comparePathEdgeKind(edge)
            return (
              <div key={`${edge.source}:${edge.target}:${index}`} className="flex flex-wrap items-center gap-1 text-[11px]">
                <span className="text-ink-3">第 {index + 1} 跳</span>
                <Badge size="sm" variant={kind === 'fact_premise' ? 'primary' : 'muted'}>{comparePathEdgeLabel(edge)}</Badge>
                <span className="saker-break font-mono text-ink-3">{edge.source} → {edge.target}</span>
                {kind === 'fact_premise' ? <span className="text-ink-3">（经显式推导前提，间接）</span> : null}
              </div>
            )
          })}
        </div>
      ) : null}
      <div className="mt-0.5 flex flex-wrap gap-1">
        {path.nodes.map((node, index) => {
          if (node.startsWith('fact:')) {
            const id = node.slice(5)
            const version = path.node_claim_versions?.[index] ?? 0
            return (
              <button
                key={node}
                type="button"
                className="rounded bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-2 hover:text-primary"
                onClick={() => navigate(compareFactDeepLink(pathname, { fact_id: id, claim_version: version }))}
              >
                事实 {id}{version > 0 ? `@v${version}` : ''}
              </button>
            )
          }
          if (node.startsWith('intent:')) {
            const id = node.slice(7)
            return (
              <button
                key={node}
                type="button"
                className="rounded bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-2 hover:text-primary"
                onClick={() => navigate(compareIntentDeepLink(pathname, id))}
              >
                意图 {id}
              </button>
            )
          }
          return (
            <span key={node} className="rounded bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-3">
              {node}
            </span>
          )
        })}
      </div>
    </div>
  )
}

function ImpactLine({
  label,
  impact,
}: {
  label: string
  impact?: { fact: string; intents: string[]; goals: string[]; intents_total: number; goals_total: number }
}) {
  if (!impact) return null
  return (
    <div>
      {label}：意图 {impact.intents.length}/{impact.intents_total}、目标 {impact.goals.length}/{impact.goals_total}
      {impact.intents_total > impact.intents.length || impact.goals_total > impact.goals.length ? '（部分列出）' : ''}
    </div>
  )
}

function CompareGaps({ data }: { data: FactCompareResult }) {
  return (
    <div className="space-y-1 border-t border-hairline pt-2" data-fact-compare-gaps>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="saker-eyebrow">缺口与材料</span>
        <span className="font-mono text-[11px] saker-nums text-ink-3">{data.gaps.length}</span>
      </div>
      {data.gaps.length === 0 ? (
        <div className="text-[12px] text-ink-3">本次读取没有记录缺口。</div>
      ) : (
        <ul className="list-disc space-y-0.5 pl-4 text-[12px] leading-relaxed text-ink-2">
          {data.gaps.map((gap, i) => (
            <li key={i} className="saker-break">
              {gap}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
