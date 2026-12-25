import { GOAL_PRESETS, type GoalPreset } from './goal-presets.ts'

export interface ProjectScenario {
  id: string
  label: string
  hint: string
  presetID: string
}

export const PROJECT_SCENARIOS: readonly ProjectScenario[] = [
  {
    id: 'red-team',
    label: '红队',
    hint: '按「取得立足点」写入任务文档：把已知入口与拿到 Shell 或等价管理员控制的战果合成一段。',
    presetID: 'foothold',
  },
  {
    id: 'daily-pentest',
    label: '日常渗透',
    hint: '按「广覆盖 · 停在拿 Shell 前」写入任务文档：把已知入口与广覆盖、有价值漏洞的战果合成一段。',
    presetID: 'broad-coverage-hold',
  },
]

export function scenarioPreset(scenario: ProjectScenario): GoalPreset | undefined {
  return GOAL_PRESETS.find((preset) => preset.id === scenario.presetID)
}
