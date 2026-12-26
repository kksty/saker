export type ProjectKind = 'pentest'

export interface ProjectKindOption {
  id: ProjectKind
  label: string
}

export const PROJECT_KINDS: readonly ProjectKindOption[] = [
  { id: 'pentest', label: '渗透测试' },
]

export const DEFAULT_PROJECT_KIND: ProjectKind = 'pentest'

export function projectKindLabel(kind: ProjectKind): string {
  return PROJECT_KINDS.find((option) => option.id === kind)?.label ?? kind
}

export interface TaskTemplate {
  id: string
  label: string
  hint: string
  task: string
  kinds: readonly ProjectKind[]
}

export function taskTemplatesFor(kind: ProjectKind): readonly TaskTemplate[] {
  return TASK_TEMPLATES.filter((template) => template.kinds.includes(kind))
}

export const TASK_TEMPLATES: readonly TaskTemplate[] = [
  {
    id: 'daily-pentest',
    label: '日常渗透',
    hint: '日常 Web/API 渗透与广覆盖漏洞挖掘：填写范围、已知入口、目标与验收口径。',
    kinds: ['pentest'],
    task: `【授权范围】
请填写授权域名、IP、端口、账号或测试时间窗口；未列出的资产不在本任务范围内。

【已知条件】
请填写已有入口、测试账号或凭据、历史结论，以及需要回避的生产操作。

【目标与验收】
本次要求广覆盖、尽可能多挖漏洞：在授权范围内扩展入口、参数与测试面，尽可能发现并验证更多可复现问题，不只沿一条路径走到黑。每个结论给出原始请求/响应或命令输出、影响说明与前置条件；未覆盖的授权资产或入口说明原因与后续建议。不设固定漏洞数量或配额。`,
  },
  {
    id: 'attack-defense',
    label: '攻防演练',
    hint: '面向靶场、演练或竞赛环境的任务：填写演练规则、计分方式与授权边界。',
    kinds: ['pentest'],
    task: `【演练范围与规则】
请填写演练目标环境、允许的测试时间、计分或判定规则（如目标判定物、得分点、规则指定的证明原文、禁止操作）以及不得测试的资产。

【已知条件】
请填写已发放的入口、账号、靶标列表、规则文件或历史结果。

【目标与验收】
在演练规则和授权范围内争取目标分数或达成指定演练目标；每个得分点或结果需保留可复核的操作记录、请求/响应、命令输出或目标判定物/规则指定的证明原文，并说明所用路径与前置条件。不得影响授权范围外的系统；触发规则限制时立即停止并记录。`,
  },
  {
    id: 'intranet-pentest',
    label: '内网渗透',
    hint: '从已控入口进入授权内网：填写内网范围、已知凭据与希望验证的访问路径。',
    kinds: ['pentest'],
    task: `【授权范围】
请填写已控入口、可测试的内网网段或主机、可用账号/凭据与允许的操作；未列出的资产不在本任务范围内。

【已知条件】
请填写当前入口的权限、已确认的拓扑线索、历史结论或需要回避的操作。

【目标与验收】
在授权范围内验证从已控入口到指定内网资产的可达性、访问边界与权限影响；记录每一步所用的入口、凭据或漏洞与原始证据，明确前置条件和未覆盖资产。以可复现路径和证据为准，不要求触及全部资产。`,
  },
  {
    id: 'retest',
    label: '漏洞复测',
    hint: '对已修复或待确认的问题复测：填写上次结论、证据与本次复测环境。',
    kinds: ['pentest'],
    task: `【复测范围】
请填写待复测的问题编号或标题、上次结论与证据编号、目标环境或版本，以及本次复测时间窗口。

【已知条件】
请附上原复现步骤、修复说明或变更版本。

【目标与验收】
按原步骤复测并给出「已修复 / 仍存在 / 无法复现」的结论；保留本次原始请求/响应或命令输出，并说明与上次结论的对照和差异。仍存在时给出当前影响与前置条件；不要改写历史事实。`,
  },
  {
    id: 'surface-mapping',
    label: '暴露面测绘',
    hint: '对授权资产做端口、服务与归属清点；只做测绘与只读核验。',
    kinds: ['pentest'],
    task: `【授权范围】
请填写授权 IP、域名、端口范围、时间窗口与禁止扫描的资产。

【已知条件】
请填写已知资产种子、历史测绘结果或需要复核的范围。

【目标与验收】
完成授权范围内的资产、端口与服务识别，给出开放端口、服务指纹、归属判定与来源；不可达或无法确认的项说明依据。本任务只做测绘与只读核验，不进行漏洞利用。`,
  },
  {
    id: 'ctf',
    label: 'CTF 夺旗',
    hint: '面向 CTF 赛题的任务：按赛题规则拿到所有 flag。',
    kinds: ['pentest'],
    task: `【赛题规则】
请填写赛题地址、允许的测试时间、赛题规则与禁止操作。

【目标与验收】
拿到所有 flag（按赛题规则完成全部题目）；每个 flag 或关键结果保留可复核的操作记录、请求/响应或命令输出，并说明所用路径与前置条件。遵守赛题规则；触发规则限制或完成提交后立即停止并记录，不得影响赛题范围外的系统。`,
  },
]
