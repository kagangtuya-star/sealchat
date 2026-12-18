import type { ScreenOverlayAppDefinition } from './types'

const definitions = new Map<string, ScreenOverlayAppDefinition>()

/** Register (or replace) an overlay app. Registration itself loads nothing. */
export function registerScreenOverlayApp(definition: ScreenOverlayAppDefinition): void {
  const id = definition.id.trim()
  if (!id) throw new Error('screen overlay app id is required')
  definitions.set(id, { ...definition, id })
}

export function getScreenOverlayApp(id: string): ScreenOverlayAppDefinition | undefined {
  return definitions.get(id)
}

export function listScreenOverlayApps(): ScreenOverlayAppDefinition[] {
  return [...definitions.values()]
}
