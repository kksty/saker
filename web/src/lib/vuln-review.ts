import type { VulnEntry } from './types'

/** Whether the copied review can be read as a judgment of the entry's current
 *  assertion. Old library entries without binding fields are unknown, never
 *  current; a review of an older assertion is stale and must not be displayed
 *  as the current verdict. Mirrors internal/vulnlib.Entry.ReviewBinding. */
export type VulnReviewBinding = 'bound' | 'stale' | 'unknown' | 'none'

export function vulnReviewBinding(
  v: Pick<VulnEntry, 'claim_version' | 'claim_hash' | 'review'>,
): VulnReviewBinding {
  const review = v.review
  if (!review) return 'none'
  const currentVersion = v.claim_version ?? 0
  const currentHash = v.claim_hash ?? ''
  const reviewVersion = review.claim_version ?? 0
  const reviewHash = review.claim_hash ?? ''
  if (!currentVersion || !currentHash || !reviewVersion || !reviewHash) return 'unknown'
  if (currentVersion === reviewVersion && currentHash === reviewHash) return 'bound'
  return 'stale'
}

/** Short list badge for a review that cannot be shown as current. */
export function vulnReviewBindingBadge(
  v: Pick<VulnEntry, 'claim_version' | 'claim_hash' | 'review'>,
): string {
  switch (vulnReviewBinding(v)) {
    case 'stale':
      return '核验绑定旧断言'
    case 'unknown':
      return '核验绑定未知'
    default:
      return ''
  }
}

/** Detail explanation for a review that is not bound to the current assertion.
 *  It deliberately does not restate the old verdict as a current pass/fail. */
export function vulnReviewBindingNote(
  v: Pick<VulnEntry, 'claim_version' | 'claim_hash' | 'review'>,
): string {
  const binding = vulnReviewBinding(v)
  if (binding === 'stale') {
    return (
      `当前断言 v${v.claim_version ?? 0} 没有绑定核验记录；库中保留的是旧断言 ` +
      `v${v.review?.claim_version ?? 0} 的核验记录，不适用于当前内容。`
    )
  }
  if (binding === 'unknown') {
    return '核验记录缺少断言绑定字段（旧库条目），无法核对是否针对当前断言；不显示为通过或失败。'
  }
  if (binding === 'none') {
    return '当前断言没有绑定核验记录。'
  }
  return ''
}
