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
    hint: '按「取得立足点」填入起点与终点：以拿到 Shell 或等价管理员控制为目标，会建立会话。',
    presetID: 'foothold',
  },
  {
    id: 'daily-pentest',
    label: '日常渗透',
    hint: '按「广覆盖 · 停在拿 Shell 前」填入起点与终点：要覆盖面与有价值的漏洞，不要求 Shell。',
    presetID: 'broad-coverage-hold',
  },
]

export function scenarioPreset(scenario: ProjectScenario): GoalPreset | undefined {
  return GOAL_PRESETS.find((preset) => preset.id === scenario.presetID)
}
