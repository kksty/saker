// 文档修订对照: the operator-facing revision read of one fact.
//
// Loaded on demand (the "修订对照" toggle calls GET /api/facts/{id}/revisions on
// first open) so the fact panel stays quiet and existing reads are not disturbed
// by an extra request. Once open it lists every assertion version in the read's
// own order (oldest→newest), with the effective date kept apart from the
// observation/entry/declaration clocks. Notes stay next to the assertion
// version they recorded; a note with no recorded version, or with a version
// this read does not contain, stays in its own explicit group instead of being
// folded into a nearby version.
//
// Read-only. Nothing here decides whether a note still applies or which version
// is right: it presents the material and names the gaps.
import { useId, useState } from 'react'
import { Badge, Button, Callout } from '@cyber/ui'
import { api } from '@/lib/api'
import { errorText } from '@/lib/error-text'
import { fmtTime } from '@/lib/format'
import { useLoad } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import {
  compareEvidenceNeedsAttention,
  compareEvidenceNotChecked,
  compareEvidenceStatusLabel,
  compareEvidenceTone,
  compareFactDeepLink,
  compareIntentDeepLink,
  compareMentionAuthorLine,
} from '@/lib/fact-compare'
import {
  revisionNoteGroups,
  revisionOtherReferences,
  revisionVersionRows,
  type RevisionNoteGroup,
  type RevisionNoteRow,
  type RevisionOtherRow,
  type RevisionVersionRow,
} from '@/lib/fact-revisions'
import type { Fact, FactRevisionsResult } from '@/lib/types'

export function FactRevisions({ fact }: { fact: Fact }) {
  const [open, setOpen] = useState(false)
  const [asked, setAsked] = useState(false)
  const bodyID = useId()
  const revisions = useLoad<FactRevisionsResult | null>(
    // Nothing is requested until the operator opens the section. The null
    // promise keeps the hook's shape without touching the API on mount.
    () => (asked ? api.factRevisions(fact.id) : Promise.resolve(null)),
    [fact.id, asked],
  )
  // A response for another fact id is never shown under this fact. GraphNodePanel
  // also keys this component by fact id; this guard keeps the component honest
  // when used directly.
  const data = revisions.data && revisions.data.fact_id === fact.id ? revisions.data : undefined
  const busy = revisions.loading || revisions.refreshing
  const loading = asked && !data && !revisions.error && busy
  const refreshing = asked && Boolean(data) && busy

  function toggle() {
    if (!open) setAsked(true)
    setOpen(!open)
  }

  function reload() {
    setAsked(true)
    revisions.reload()
  }

  return (
    <div className="space-y-2.5 border-t border-hairline pt-2.5" data-fact-revisions>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="saker-eyebrow">文档修订对照</span>
        <Button
          size="xs"
          variant={open ? 'soft' : 'outline'}
          aria-expanded={open}
          aria-controls={bodyID}
          onClick={toggle}
        >
          {open ? '收起修订对照' : '修订对照'}
        </Button>
        {refreshing ? (
          <span role="status" className="text-[11px] text-ink-3">
            刷新中…
          </span>
        ) : null}
      </div>
      <div className="text-[12px] leading-relaxed text-ink-2">
        逐版列出这条文档的断言：生效日、观察、首次创建、入账与声明时间分列，未记录就写未记录；引用它的笔记按记录的断言版本归组，笔记是否仍适用由读者判断。
      </div>

      {open ? (
        <div id={bodyID} role="region" aria-label="文档修订对照结果" className="space-y-2.5">
          {revisions.error ? (
            <Callout tone="warning">
              修订读不全：{errorText(revisions.error)}
              {data ? ' 下面保留上次读到的结果。' : ''}
              <div className="mt-1">
                <Button size="xs" variant="outline" onClick={reload}>
                  重试读取
                </Button>
              </div>
            </Callout>
          ) : null}
          {data ? (
            <RevisionsView data={data} pathname={typeof window !== 'undefined' ? window.location.pathname : ''} onRefresh={reload} refreshing={refreshing} />
          ) : loading ? (
            <div role="status" className="text-[12px] text-ink-3">
              正在读取修订与笔记…
            </div>
          ) : revisions.error ? null : (
            <div className="text-[12px] text-ink-3">没有读到修订记录。</div>
          )}
        </div>
      ) : null}
    </div>
  )
}

function RevisionsView({
  data,
  pathname,
  onRefresh,
  refreshing,
}: {
  data: FactRevisionsResult
  pathname: string
  onRefresh: () => void
  refreshing: boolean
}) {
  const rows = revisionVersionRows(data, fmtTime)
  const noteGroups = revisionNoteGroups(data, fmtTime)
  const otherRefs = revisionOtherReferences(data, fmtTime)
  const noteCount = noteGroups.reduce((sum, group) => sum + group.rows.length, 0)
  const direct = data.direct_references

  return (
    <div className="space-y-2.5" data-fact-revisions-result>
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge size="sm" variant="primary" title="当前断言版本号（current_claim_version）；不是内容判断">
          当前断言 v{data.current_claim_version}
        </Badge>
        <span className="font-mono text-[11px] saker-nums text-ink-3" title="读取时点与账本快照">
          {fmtTime(data.read_at)} · 快照 #{data.snapshot_version.seq}
        </span>
        <span className="saker-break min-w-0 font-mono text-[11px] text-ink-3" title={data.fact_id}>
          事实 {data.fact_id}
        </span>
        <Button size="xs" variant="ghost" className="ml-auto px-1 text-[11px]" disabled={refreshing} onClick={onRefresh}>
          {refreshing ? '刷新中…' : '刷新'}
        </Button>
      </div>
      <div className="text-[11px] leading-relaxed text-ink-3">
        版本按原始读取顺序（旧→新）列出；旧版本保留，不因已撤回或后来更正而隐藏。生效日只来自该版记录，缺失时写「未提供」，内容未知的版本写「未知」。
      </div>
      {direct.truncated ? (
        <Callout tone="warning">
          本次读取的直接引用被截断：服务端只列出了部分记录（双方 {direct.shared_count} 条、左 {direct.left_only_count} 条、右 {direct.right_only_count} 条）。
          未列出的记录不能当作不存在，请用现有对照区按事实 ID 查看。
        </Callout>
      ) : null}

      <section className="space-y-1.5" aria-label="断言版本（旧到新）">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="saker-eyebrow">断言版本（旧→新）</span>
          <span className="font-mono text-[11px] saker-nums text-ink-3">{rows.length} 版</span>
        </div>
        {rows.length === 0 ? (
          <div className="text-[12px] text-ink-3">这次读取没有返回断言版本。</div>
        ) : (
          rows.map((row) => <VersionCard key={row.key} row={row} pathname={pathname} />)
        )}
      </section>

      <NotesSection groups={noteGroups} count={noteCount} pathname={pathname} />
      <OtherReferencesSection rows={otherRefs} direct={direct} pathname={pathname} />
    </div>
  )
}

function RevisionField({
  label,
  text,
  tone = 'value',
  mono = false,
}: {
  label: string
  text: string
  tone?: 'value' | 'gap'
  mono?: boolean
}) {
  return (
    <>
      <span className="text-ink-3">{label}</span>
      <span className={`saker-break ${mono ? 'font-mono' : ''} ${tone === 'gap' ? 'text-warning' : 'text-ink-2'}`}>
        {text}
      </span>
    </>
  )
}

function VersionCard({ row, pathname }: { row: RevisionVersionRow; pathname: string }) {
  const side = row.side
  const assertion = side.assertion
  const factLink = compareFactDeepLink(pathname, { fact_id: row.factID, claim_version: row.claimVersion })
  const sourceIsGap = row.sourceRefText === '未知' || row.sourceRefText === '来源未记录'

  return (
    <div className="rounded-md border border-hairline bg-surface-2/30 px-2.5 py-2" data-revision-version={row.claimVersion}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="saker-break min-w-0 font-mono text-[11px] text-ink" title={row.factID}>
          {row.factID} · 断言 v{row.claimVersion}
          {row.claimVersionKnown ? '' : '（内容未知）'}
        </span>
        {row.isCurrent ? (
          <Badge size="sm" variant="primary" title="current_claim_version 指名的当前断言版本">
            当前
          </Badge>
        ) : (
          <Badge size="sm" variant="muted" title="旧断言版本；原样保留，旧版核验判断不套到新版本">
            旧版本
          </Badge>
        )}
        {side.withdrawn ? (
          <Badge size="sm" variant="warning">
            已撤回
          </Badge>
        ) : null}
        {row.summaryTruncated ? (
          <Badge size="sm" variant="warning" title="本次读取展示的摘要被裁剪；完整摘要不在这个视图里">
            摘要已截断
          </Badge>
        ) : null}
        <Button
          size="xs"
          variant="ghost"
          className="ml-auto px-1 text-[11px]"
          onClick={() => navigate(factLink)}
          title="在事实图上打开这一版断言"
        >
          事实深链（v{row.claimVersion}）→
        </Button>
      </div>

      {side.withdrawn && side.retraction ? (
        <Callout tone="warning" className="mt-1">
          撤回理由：{side.retraction.reason || '未记录'}
          {side.retraction.by ? ` · ${side.retraction.by}` : ''}
          {side.retraction.at ? ` · ${fmtTime(side.retraction.at)}` : ''}
          <div className="mt-0.5">{side.retraction.note}</div>
        </Callout>
      ) : null}

      <div className="mt-1.5 grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-0.5 text-[11px]">
        <RevisionField label="来源" text={row.sourceRefText} tone={sourceIsGap ? 'gap' : 'value'} mono />
        <RevisionField label="生效日" text={row.effectiveText} tone={row.effectiveKind === 'provided' ? 'value' : 'gap'} />
        <RevisionField label="观察" text={row.observedText} />
        <RevisionField label="首次创建" text={row.firstCreatedText} />
        <RevisionField label="该版入账" text={row.enteredText} />
        <RevisionField label="该版声明" text={row.declaredText} />
      </div>

      {assertion ? (
        <div className="mt-1.5 space-y-1">
          {row.withheldText ? (
            <Callout tone="warning">本次读取未展示这一版的正文：{row.withheldText}</Callout>
          ) : (
            <>
              <div className="saker-break text-[12px] font-medium text-ink">{row.titleText}</div>
              <div className="saker-break text-[12px] leading-relaxed text-ink-2">{row.summaryText}</div>
            </>
          )}
          {assertion.doc ? (
            <details className="rounded border border-hairline px-1.5 py-1">
              <summary className="cursor-pointer select-none text-[11px] text-ink-3">
                正文（{assertion.doc.length} 字）
              </summary>
              <div
                tabIndex={0}
                role="region"
                aria-label={`断言 v${row.claimVersion} 正文`}
                className="saker-break mt-1 max-h-64 overflow-auto whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2"
              >
                {assertion.doc}
              </div>
            </details>
          ) : null}
        </div>
      ) : (
        <div className="mt-1.5 text-[12px] text-warning">该断言版本的内容未知；下面只列缺口与入口。</div>
      )}

      {row.unknownLines.length > 0 ? (
        <div className="mt-1 text-[11px] leading-relaxed text-ink-3">
          {row.unknownLines.map((line, i) => (
            <div key={i} className="saker-break">
              未知：{line}
            </div>
          ))}
        </div>
      ) : null}

      <VersionProvenance row={row} />
    </div>
  )
}

/** This version's originals and unopenable refs, kept with the version they belong to. */
function VersionProvenance({ row }: { row: RevisionVersionRow }) {
  const side = row.side
  if (!side.assertion) return null
  const refs = side.refs ?? []
  const missing = side.missing_evidence_ids ?? []
  return (
    <div className="mt-1.5 border-t border-hairline pt-1.5">
      {side.evidence.length === 0 ? (
        <div className="text-[11px] text-ink-3">该断言版本没有引用原件。</div>
      ) : (
        <details className="rounded border border-hairline px-1.5 py-1">
          <summary className="cursor-pointer select-none text-[11px] text-ink-3">
            原件（{side.evidence.length}）
          </summary>
          <div className="mt-1 space-y-1">
            {side.evidence.map((ev) => (
              <div key={ev.id} className="rounded border border-hairline px-1.5 py-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="saker-break min-w-0 flex-1 font-mono text-[11px] text-ink-2" title={ev.uri || ev.id}>
                    {ev.name || ev.uri || ev.id}
                  </span>
                  <Badge size="sm" variant={compareEvidenceTone(ev.digest_status)}>
                    {compareEvidenceStatusLabel(ev.digest_status)}
                  </Badge>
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
        </details>
      )}
      {missing.length > 0 ? (
        <div className="mt-0.5 text-[11px] text-warning">缺原件行：{missing.join('、')}</div>
      ) : null}
      {refs.length > 0 ? (
        <div className="mt-1">
          <div className="text-[11px] text-ink-3">出处（打不开，{refs.length}）</div>
          {refs.map((ref, i) => (
            <div key={`${ref.scheme}:${ref.locator}:${i}`} className="saker-break font-mono text-[11px] text-ink-3">
              {ref.scheme}:{ref.locator}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  )
}

function NotesSection({
  groups,
  count,
  pathname,
}: {
  groups: RevisionNoteGroup[]
  count: number
  pathname: string
}) {
  return (
    <section className="space-y-1.5 border-t border-hairline pt-2" aria-label="笔记与引用版本" data-fact-revisions-notes>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="saker-eyebrow">笔记与引用版本</span>
        <span className="font-mono text-[11px] saker-nums text-ink-3">
          {count} 条 · {groups.length} 组
        </span>
      </div>
      <div className="text-[11px] leading-relaxed text-ink-3">
        笔记按它记录的引用断言版本（claim_versions 中这条事实的版本）归组；版本未记录或本读取没有该版本时单独成组，不归到相近版本。只陈列笔记材料，不判断笔记是否仍适用。
      </div>
      {groups.length === 0 ? (
        <div className="text-[12px] text-ink-3">本次读取没有引用这条事实的笔记。</div>
      ) : (
        groups.map((group) => (
          <div key={group.key} className="space-y-1" data-revision-note-group={group.key}>
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11px] font-medium text-ink-2">
                {group.label}（{group.rows.length}）
              </span>
              {group.kind === 'unrecorded' ? (
                <Badge size="sm" variant="warning" title="笔记提到了这条事实，但没有记录引用的是哪一版断言">
                  版本未知
                </Badge>
              ) : null}
              {group.kind === 'missing' ? (
                <Badge size="sm" variant="warning" title="笔记记录的断言版本不在本次读取的版本列表里；单独保留">
                  版本不存在
                </Badge>
              ) : null}
            </div>
            <div className="text-[11px] leading-relaxed text-ink-3">{group.note}</div>
            {group.rows.map((row) => (
              <NoteCard key={row.key} row={row} pathname={pathname} />
            ))}
          </div>
        ))
      )}
    </section>
  )
}

function NoteCard({ row, pathname }: { row: RevisionNoteRow; pathname: string }) {
  return (
    <div className="rounded border border-hairline px-1.5 py-1 text-[12px]" data-revision-note={row.recordID}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="font-medium text-ink">{row.typeLabel}</span>
        <span className="saker-break min-w-0 font-mono text-[11px] text-ink-3" title={row.recordID}>
          {row.recordID}
        </span>
        {row.noteVersionText ? (
          <Badge size="sm" variant="muted" title="笔记自身的修订号，不是它引用的断言版本">
            {row.noteVersionText}
          </Badge>
        ) : null}
      </div>
      {row.mention.label ? <div className="saker-break text-[11px] text-ink-2">{row.mention.label}</div> : null}
      <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] text-ink-2">
        <span>{compareMentionAuthorLine(row.mention)}</span>
        <span>写于：{row.writtenText}</span>
      </div>
      <div className="mt-0.5 text-[11px] text-ink-3">{row.textLabel}：</div>
      {row.text ? (
        <div className="saker-break whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2">{row.text}</div>
      ) : (
        <div className="text-[11px] text-warning">本次读取没有这条笔记的正文。</div>
      )}
      <div className="mt-0.5 saker-break font-mono text-[11px] text-ink-3">引用断言版本：{row.claimVersionText}</div>
      <div className="saker-break font-mono text-[11px] text-ink-3">记录版本（不是断言版本）：{row.recordVersionText}</div>
      {row.intentID ? (
        <button
          type="button"
          className="mt-0.5 text-[11px] text-primary underline-offset-2 hover:underline"
          onClick={() => navigate(compareIntentDeepLink(pathname, row.intentID as string))}
        >
          意图深链 {row.intentID} →
        </button>
      ) : null}
    </div>
  )
}

function OtherReferencesSection({
  rows,
  direct,
  pathname,
}: {
  rows: RevisionOtherRow[]
  direct: FactRevisionsResult['direct_references']
  pathname: string
}) {
  return (
    <section className="space-y-1.5 border-t border-hairline pt-2" aria-label="其他直接引用" data-fact-revisions-references>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="saker-eyebrow">其他直接引用（不是笔记）</span>
        <span className="font-mono text-[11px] saker-nums text-ink-3">
          {rows.length} 条 · 全部直接引用 {direct.shared_count} 条
        </span>
      </div>
      <div className="text-[11px] leading-relaxed text-ink-3">
        意图、交接、目标回执、运行冻结输入、打法与核验记录等直接引用按记录类型和记录 ID 分开列出；同名或同标题不合并。笔记正文与引用版本在上面的「笔记与引用版本」里，两类都不省略。
      </div>
      {rows.length === 0 ? (
        <div className="text-[12px] text-ink-3">本次读取没有其他直接引用。</div>
      ) : (
        rows.map((row) => <OtherReferenceCard key={row.key} row={row} pathname={pathname} />)
      )}
    </section>
  )
}

function OtherReferenceCard({ row, pathname }: { row: RevisionOtherRow; pathname: string }) {
  return (
    <div className="rounded border border-hairline px-1.5 py-1 text-[12px]" data-revision-reference={row.recordID}>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="font-medium text-ink">{row.typeLabel}</span>
        <span className="saker-break min-w-0 font-mono text-[11px] text-ink-3" title={row.recordID}>
          {row.recordID}
        </span>
        {row.atText ? (
          <span className="ml-auto font-mono text-[11px] saker-nums text-ink-3">{row.atText}</span>
        ) : null}
      </div>
      {row.label ? <div className="saker-break text-[11px] text-ink-2">{row.label}</div> : null}
      {row.authorText ? <div className="text-[11px] text-ink-2">作者：{row.authorText}</div> : null}
      {row.text ? (
        <div className="mt-0.5">
          <div className="text-[11px] text-ink-3">{row.textLabel}：</div>
          <div className="saker-break whitespace-pre-wrap text-[12px] leading-relaxed text-ink-2">{row.text}</div>
        </div>
      ) : null}
      <div className="font-mono text-[11px] text-ink-3">{row.fieldsText}</div>
      <div className="saker-break font-mono text-[11px] text-ink-3">引用断言版本：{row.claimVersionText}</div>
      <div className="saker-break font-mono text-[11px] text-ink-3">记录版本（不是断言版本）：{row.recordVersionText}</div>
      {row.intentID ? (
        <button
          type="button"
          className="mt-0.5 text-[11px] text-primary underline-offset-2 hover:underline"
          onClick={() => navigate(compareIntentDeepLink(pathname, row.intentID as string))}
        >
          意图深链 {row.intentID} →
        </button>
      ) : null}
    </div>
  )
}
