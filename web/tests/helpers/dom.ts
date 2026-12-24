export function installFormElementShim(): void {
  const globals = globalThis as Record<string, unknown>
  if (!globals.HTMLFormElement) globals.HTMLFormElement = class HTMLFormElement {}
}
