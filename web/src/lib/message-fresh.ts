// "Which rows are new in this snapshot" for the live message page.
//
// The baseline is seeded by the first snapshot: a page load, a filter change or
// an instance/project toggle must not mark old history as just delivered. After
// that the previous snapshot is replaced wholesale, so a refresh that returns the
// same message ids again is not a new message (docs/03 §9.5). The functions are
// pure so the rule is testable without the React hook.

/** Shared empty answer: "no new rows" does not allocate per poll. */
export const NO_FRESH_KEYS: ReadonlySet<string> = new Set()

/**
 * Keys present in `items` but absent from the previous snapshot. A null/absent
 * baseline or list yields nothing: the first observation only seeds the
 * baseline.
 */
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

/** The next baseline. `undefined` items keeps the previous baseline. */
export function keySnapshot<T>(
  items: readonly T[] | undefined,
  keyOf: (item: T) => string,
): ReadonlySet<string> | null {
  if (!items) return null
  const next = new Set<string>()
  for (const item of items) next.add(keyOf(item))
  return next
}
