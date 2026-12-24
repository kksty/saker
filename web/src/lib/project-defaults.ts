export const DEFAULT_PROJECT_CONSTRAINTS =
  '硬约束（唯一一条）：不要删除或修改真实数据——不改配置、不删文件、不锁账号。\n' +
  '\n授权资产：\n' +
  '- （在这里填写要测的资产，例如 10.0.0.0/24、example.com 或某个 host:port）'

export function projectDescriptionDraft(enabled: boolean, text: string): string {
  return enabled ? text.trim() : ''
}
