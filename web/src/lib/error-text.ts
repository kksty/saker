/** Plain display text for caught values. Domain-specific errors are handled by each view. */
export function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}
