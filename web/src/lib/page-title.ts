export const APP_NAME = 'Saker'

export function pageTitle(parts: (string | null | undefined)[]): string {
  const named = parts
    .map((part) => part?.trim())
    .filter((part): part is string => Boolean(part))
  return [APP_NAME, ...named].join(' · ')
}
