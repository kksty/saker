import { lazy, type ComponentType } from 'react'
import type { WallData } from './data/types.ts'
import { OpsTheme } from './themes/ops/OpsTheme.tsx'

export interface WallThemeProps {
  data: WallData
  onPickTheme: () => void
}

export interface WallTheme {
  id: string
  label: string
  blurb: string
  Component: ComponentType<WallThemeProps>
}

const SpiderTheme = lazy(() => import('./themes/spider/SpiderTheme.tsx'))
const NeuralTheme = lazy(() => import('./themes/neural/NeuralTheme.tsx'))
const IonTheme = lazy(() => import('./themes/ion/IonTheme.tsx'))

export const WALL_THEMES: readonly WallTheme[] = [
  { id: 'ops', label: 'OPS 调度飞轮', blurb: '目标汇聚 · 账本环带 · 执行记录', Component: OpsTheme },
  { id: 'spider', label: 'SPIDER 协作室', blurb: '执行者工位 · 覆盖 · 证据台', Component: SpiderTheme },
  { id: 'neural', label: 'NEURAL 神经星环', blurb: '神经团 · 上下文增长 · 突触日志', Component: NeuralTheme },
  { id: 'ion', label: 'ION 账本电路', blurb: '透视卡墙 · 账本事件 · 运行记录', Component: IonTheme },
]

export const DEFAULT_THEME = WALL_THEMES[0]

export function themeByID(id: string | null | undefined): WallTheme | undefined {
  return WALL_THEMES.find((theme) => theme.id === id)
}

export function nextTheme(id: string): WallTheme {
  const at = WALL_THEMES.findIndex((theme) => theme.id === id)
  return WALL_THEMES[(at + 1) % WALL_THEMES.length]
}

export const THEME_KEY = 'saker-wall-theme'

export function storedTheme(): string | null {
  try {
    return localStorage.getItem(THEME_KEY)
  } catch {
    return null
  }
}

export function storeTheme(id: string): void {
  try {
    localStorage.setItem(THEME_KEY, id)
  } catch {
  }
}
