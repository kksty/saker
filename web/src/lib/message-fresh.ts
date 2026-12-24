export const NO_FRESH_KEYS: ReadonlySet<string> = new Set()

export function freshKeysSince<T>(
  known: ReadonlySet<string> | null,
  items: readonly T[] | undefined,
  keyOf: (item: T) => string,
): ReadonlySet<string> {
  if (!known || !items) return NO_FRESH_KEYS
  const next = new Set<string>()
  for (const item of items) {
    const key = keyOf(item)
    if (!known.has(key)) next.add(key)
  }
  return next.size > 0 ? next : NO_FRESH_KEYS
}

export function keySnapshot<T>(
  items: readonly T[] | undefined,
  keyOf: (item: T) => string,
): ReadonlySet<string> | null {
  if (!items) return null
  const next = new Set<string>()
  for (const item of items) next.add(keyOf(item))
  return next
}
