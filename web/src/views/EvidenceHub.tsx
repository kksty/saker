// 证据/发现 group (docs/34 §1.2): 漏洞 / 证据 / HTTP 流量 / 资产 share one page.
// A container, not a rewrite: each child keeps its own <Page> header and logic.
// 漏洞排在 tab 条首位，但默认 tab 仍是证据：`?view=evidence` 这条既有深链不能
// 因为合并而落到漏洞页，深链 `?view=vulns` 由 GraphView 的别名显式指向漏洞 tab。

import { ShieldAlert, Paperclip, ArrowLeftRight, Boxes } from 'lucide-react'
import { TabbedPage, type TabItem } from '@/components/TabBar'
import { Assets } from './Assets'
import { EvidenceView } from './Evidence'
import { Traffic } from './Traffic'
import { Vulns } from './Vulns'

export type EvidenceTab = 'vulns' | 'evidence' | 'traffic' | 'assets'

const EVIDENCE_TABS: readonly TabItem<EvidenceTab>[] = [
  { id: 'vulns', label: '漏洞', icon: ShieldAlert },
  { id: 'evidence', label: '证据', icon: Paperclip },
  { id: 'traffic', label: 'HTTP 流量', icon: ArrowLeftRight },
  { id: 'assets', label: '资产', icon: Boxes },
]

export function EvidenceHub({
  tab,
  onTab,
  lockedProject,
}: {
  tab: EvidenceTab
  onTab: (t: EvidenceTab) => void
  /** The open project, passed through to the shared vulnerability library so the
   *  tab reads that project's slice instead of the instance-wide list. */
  lockedProject: string
}) {
  return (
    <TabbedPage tabs={EVIDENCE_TABS} tab={tab} onTab={onTab} ariaLabel="证据">
      {tab === 'vulns' ? (
        <Vulns lockedProject={lockedProject} />
      ) : tab === 'evidence' ? (
        <EvidenceView />
      ) : tab === 'traffic' ? (
        <Traffic />
      ) : (
        <Assets />
      )}
    </TabbedPage>
  )
}
