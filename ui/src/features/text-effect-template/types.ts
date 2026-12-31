export type TextEffectTemplateKind = 'inline' | 'stage'

export interface TextEffectTemplate {
  id: string
  scopeType: 'platform' | 'world'
  scopeId: string
  kind: TextEffectTemplateKind
  name: string
  css: string
  js: string
  jsHash: string
  enabled: boolean
  sortOrder: number
  createdAt: number
  updatedAt: number
}

/** `js` is empty whenever the server decided the script may not run in this context. */
export type RuntimeTextEffectTemplate = Pick<TextEffectTemplate, 'id' | 'scopeType' | 'kind' | 'name' | 'css' | 'js' | 'jsHash' | 'updatedAt'>
  & { requiresTrust: boolean }

export interface TextEffectTemplateMount {
  root: HTMLElement
  chars: HTMLElement[]
  /** Remaining time of a presentation in milliseconds; null for ordinary rich text. */
  duration: number | null
  signal: AbortSignal
}
