import type { TextEffectTemplate } from './types'

export const TEXT_EFFECT_TEMPLATE_FORMAT = 'sealchat-text-effect'
export const TEXT_EFFECT_TEMPLATE_VERSION = 1

/** One structure for single and batch exports. IDs, scope, state and authors stay behind. */
export const buildTextEffectTemplateDocument = (templates: Array<Pick<TextEffectTemplate, 'kind' | 'name' | 'css' | 'js'>>) => ({
  format: TEXT_EFFECT_TEMPLATE_FORMAT,
  version: TEXT_EFFECT_TEMPLATE_VERSION,
  templates: templates.map(({ kind, name, css, js }) => ({ kind, name, css, js })),
})

export const textEffectTemplateFileName = (name: string) => (
  `sealchat-text-effect-${name.trim().replace(/[^a-zA-Z0-9一-龥_-]+/g, '_').slice(0, 60) || 'templates'}.json`
)

/** The server validates format and content; this only reads JSON. */
export const parseTextEffectTemplateFile = (text: string): unknown => {
  try {
    return JSON.parse(text.replace(/^\ufeff/, ''))
  } catch {
    throw new Error('文件不是有效的 JSON')
  }
}
