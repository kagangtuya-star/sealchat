import { api } from '@/stores/_config'
import type { UICustomizationManageScope } from '@/services/ui-customization/api'
import { normalizeUICustomizationPolicy, type UICustomizationPolicy } from '@/services/ui-customization/types'
import type { TextEffectTemplateRequest } from './runtime'
import type { RuntimeTextEffectTemplate, TextEffectTemplate } from './types'

export type TextEffectTemplateInput = Partial<Pick<TextEffectTemplate, 'kind' | 'name' | 'css' | 'js' | 'enabled'>>

const base = (scope: UICustomizationManageScope) => scope.type === 'platform'
  ? '/api/v1/admin/text-effect-templates'
  : `/api/v1/worlds/${encodeURIComponent(scope.worldId)}/text-effect-templates`

export const loadTextEffectTemplates = async (params: TextEffectTemplateRequest) => (
  await api.get<{ worldId: string, templates: RuntimeTextEffectTemplate[] }>('/api/v1/text-effect-templates/runtime', { params })
).data

/** World lists also contain the enabled platform templates, which are read-only there. */
export const listTextEffectTemplates = async (scope: UICustomizationManageScope) => {
  const { data } = await api.get<{ templates: TextEffectTemplate[], policy?: Partial<UICustomizationPolicy> }>(base(scope))
  return { templates: data.templates ?? [], policy: normalizeUICustomizationPolicy(data.policy) }
}
export const createTextEffectTemplate = async (scope: UICustomizationManageScope, input: TextEffectTemplateInput) => (
  await api.post<TextEffectTemplate>(base(scope), input)
).data
export const updateTextEffectTemplate = async (scope: UICustomizationManageScope, id: string, input: TextEffectTemplateInput) => (
  await api.patch<TextEffectTemplate>(`${base(scope)}/${encodeURIComponent(id)}`, input)
).data
export const deleteTextEffectTemplate = async (scope: UICustomizationManageScope, id: string) => {
  await api.delete(`${base(scope)}/${encodeURIComponent(id)}`)
}
export const reorderTextEffectTemplates = async (scope: UICustomizationManageScope, ids: string[]) => {
  await api.post(`${base(scope)}/reorder`, { ids })
}
export const importTextEffectTemplates = async (scope: UICustomizationManageScope, document: unknown) => (
  await api.post<{ templates: TextEffectTemplate[] }>(`${base(scope)}/import`, document)
).data.templates ?? []
