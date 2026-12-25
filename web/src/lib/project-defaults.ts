export const DEFAULT_PROJECT_CONSTRAINTS =
  '硬约束（唯一一条）：不要删除或修改真实数据——不改配置、不删文件、不锁账号。'

export function projectDescriptionDraft(enabled: boolean, text: string): string {
  return enabled ? text.trim() : ''
}
