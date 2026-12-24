import { useRef, useState } from 'react'
import { ChevronDown, ListChecks } from 'lucide-react'
import { Button, Field, Input } from '@cyber/ui'
import { api } from '@/lib/api'
import {
  EMPTY_MANIFEST_DRAFT,
  manifestDraftFrom,
  manifestKeyHint,
  manifestPatch,
  type ManifestDraft,
  type ManifestModeChoice,
} from '@/lib/goal-manifest'
import type { CoverageManifest } from '@/lib/types'

export function GoalManifestSection({
  goal,
  busy,
  create = false,
  onPatchChange,
}: {
  goal: { id: string; coverage_manifest?: CoverageManifest }
  busy: boolean
  create?: boolean
  onPatchChange: (patch: CoverageManifest | null | undefined) => void
}) {
  const [open, setOpen] = useState(false)
  const carriesField = create || goal.coverage_manifest !== undefined
  const [baseline, setBaseline] = useState<ManifestDraft | undefined>(() =>
    carriesField ? manifestDraftFrom(create ? null : goal.coverage_manifest) : undefined,
  )
  const [draft, setDraft] = useState<ManifestDraft>(() =>
    carriesField ? manifestDraftFrom(create ? null : goal.coverage_manifest) : { ...EMPTY_MANIFEST_DRAFT, members: [], excluded: [] },
  )
  const [cleared, setCleared] = useState(false)
  const fetching = useRef(false)

  function report(nextBaseline: ManifestDraft | undefined, nextDraft: ManifestDraft) {
    onPatchChange(nextBaseline === undefined ? undefined : manifestPatch(nextBaseline, nextDraft))
  }
  function update(next: ManifestDraft) {
    setDraft(next)
    setCleared(false)
    report(baseline, next)
  }
  function openSection() {
    setOpen(true)
    if (create || baseline !== undefined || fetching.current) return
    fetching.current = true
    api
      .goals()
      .then((rows: Array<{ id: string; coverage_manifest?: CoverageManifest }>) => {
        const full = rows.find((g) => g.id === goal.id)
        const loaded = manifestDraftFrom(full?.coverage_manifest ?? null)
        setBaseline(loaded)
        setDraft(loaded)
        report(loaded, loaded)
      })
      .catch(() => {})
      .finally(() => {
        fetching.current = false
      })
  }

  const unknownBaseline = baseline === undefined
  const disabled = busy || unknownBaseline
  const memberOptions = draft.members.map((m, i) => ({ key: m.key.trim(), fallback: `成员 ${i + 1}` }))
  return (
    <div className="rounded-lg border border-hairline bg-surface-2/40">
      <button
        type="button"
        aria-expanded={open}
        onClick={openSection}
        className="flex w-full items-center gap-1.5 px-2.5 py-2 text-left text-[12px] font-medium text-ink-2 transition-colors hover:text-ink"
      >
        <ListChecks className="h-3.5 w-3.5 shrink-0 text-ink-3" aria-hidden="true" />
        验收清单（可选）
        <span className="ml-auto flex items-center gap-1 text-[11px] font-normal text-ink-3">
          {open ? '收起' : '不声明时不影响目标'}
          <ChevronDown
            className={`h-3.5 w-3.5 shrink-0 transition-transform duration-150 ${open ? '' : '-rotate-90'}`}
            aria-hidden="true"
          />
        </span>
      </button>
      {open && (
        <div className="space-y-2 border-t border-hairline p-2.5">
          <p className="text-[11px] leading-4 text-ink-3">
            清单随目标定义一起保存；改动会让目标修订号 +1 并撤回当前达成收据。清单自己的 revision 只在清单内容变化时递增。
          </p>
          {unknownBaseline && <p className="text-[11px] leading-4 text-ink-3">读不到当前清单：先不改动清单，保存时服务端沿用已保存的那份。</p>}
          <Field label="清单模式">
            <select
              aria-label="清单模式"
              disabled={disabled}
              value={draft.mode}
              onChange={(e) => update({ ...draft, mode: (e.target.value as ManifestModeChoice) })}
              className="h-8 w-full rounded-md border border-hairline bg-surface px-2 text-[12px] text-ink disabled:opacity-50"
            >
              <option value="none">不声明</option>
              <option value="any">至少一项有结果</option>
              <option value="all">逐项清单</option>
            </select>
          </Field>
          {draft.mode !== 'none' && (
            <>
              <Field label="来源（Source）" hint="必填：这份清单来自哪里，例如 goal-document@v3">
                <Input
                  disabled={disabled}
                  placeholder="goal-document@v3"
                  value={draft.source}
                  onChange={(e) => update({ ...draft, source: e.target.value })}
                />
              </Field>
              {draft.mode === 'all' && (
                <>
                  {draft.members.map((m, i) => {
                    const hint = manifestKeyHint(m.key)
                    return (
                      <div key={i} className="space-y-1.5 rounded-md border border-hairline p-2">
                        <Field
                          label={`成员 ${i + 1} Key`}
                          hint={hint ?? 'host|endpoint|/path、host|prefix|/path 或 host|host|host-id'}
                        >
                          <Input
                            disabled={disabled}
                            placeholder="host|endpoint|/path"
                            value={m.key}
                            onChange={(e) =>
                              update({
                                ...draft,
                                members: draft.members.map((row, j) => (j === i ? { ...row, key: e.target.value } : row)),
                              })
                            }
                          />
                        </Field>
                        <Field label={`成员 ${i + 1} Label（可选）`}>
                          <Input
                            disabled={disabled}
                            value={m.label}
                            onChange={(e) =>
                              update({
                                ...draft,
                                members: draft.members.map((row, j) => (j === i ? { ...row, label: e.target.value } : row)),
                              })
                            }
                          />
                        </Field>
                        <Field label={`成员 ${i + 1} Condition（可选）`}>
                          <Input
                            disabled={disabled}
                            value={m.condition}
                            onChange={(e) =>
                              update({
                                ...draft,
                                members: draft.members.map((row, j) => (j === i ? { ...row, condition: e.target.value } : row)),
                              })
                            }
                          />
                        </Field>
                        <Button
                          variant="outline"
                          disabled={disabled}
                          onClick={() => update({ ...draft, members: draft.members.filter((_, j) => j !== i) })}
                        >
                          删除成员
                        </Button>
                      </div>
                    )
                  })}
                  <Button
                    variant="outline"
                    disabled={disabled}
                    onClick={() => update({ ...draft, members: [...draft.members, { key: '', label: '', condition: '' }] })}
                  >
                    添加成员
                  </Button>
                  {draft.excluded.map((x, i) => (
                    <div key={`x${i}`} className="space-y-1.5 rounded-md border border-hairline p-2">
                      <Field label={`排除 ${i + 1}`}>
                        <select
                          aria-label={`排除 ${i + 1} 的成员`}
                          disabled={disabled}
                          value={x.key}
                          onChange={(e) =>
                            update({
                              ...draft,
                              excluded: draft.excluded.map((row, j) => (j === i ? { ...row, key: e.target.value } : row)),
                            })
                          }
                          className="h-8 w-full rounded-md border border-hairline bg-surface px-2 text-[12px] text-ink disabled:opacity-50"
                        >
                          <option value="">从成员里选择</option>
                          {memberOptions.map((opt, j) => (
                            <option key={j} value={opt.key}>
                              {opt.key || opt.fallback}
                            </option>
                          ))}
                        </select>
                      </Field>
                      <Field label={`排除 ${i + 1} 理由`}>
                        <Input
                          disabled={disabled}
                          value={x.reason}
                          onChange={(e) =>
                            update({
                              ...draft,
                              excluded: draft.excluded.map((row, j) => (j === i ? { ...row, reason: e.target.value } : row)),
                            })
                          }
                        />
                      </Field>
                      <Button
                        variant="outline"
                        disabled={disabled}
                        onClick={() => update({ ...draft, excluded: draft.excluded.filter((_, j) => j !== i) })}
                      >
                        删除排除
                      </Button>
                    </div>
                  ))}
                  <Button
                    variant="outline"
                    disabled={disabled}
                    onClick={() => update({ ...draft, excluded: [...draft.excluded, { key: '', reason: '' }] })}
                  >
                    添加排除
                  </Button>
                </>
              )}
            </>
          )}
          {cleared && <p className="text-[11px] leading-4 text-ink-3">已标记清除，保存修改后生效。</p>}
          {!create && baseline !== undefined && baseline.mode !== 'none' && !cleared && (
            <Button
              variant="outline"
              disabled={disabled}
              onClick={() => {
                setCleared(true)
                setDraft({ ...EMPTY_MANIFEST_DRAFT, members: [], excluded: [] })
                report(baseline, { ...EMPTY_MANIFEST_DRAFT, members: [], excluded: [] })
              }}
            >
              清除清单
            </Button>
          )}
          {cleared && (
            <Button
              variant="outline"
              disabled={disabled}
              onClick={() => {
                setCleared(false)
                const restored = baseline ?? { ...EMPTY_MANIFEST_DRAFT, members: [], excluded: [] }
                setDraft(restored)
                report(baseline, restored)
              }}
            >
              撤销清除
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
