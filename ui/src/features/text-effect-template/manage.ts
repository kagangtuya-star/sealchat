import type { UICustomizationManageScope } from '@/services/ui-customization/api'
import type { UICustomizationPolicy } from '@/services/ui-customization/types'
import { textEffectTemplates } from './index'
import type { TextEffectTemplate } from './types'

export const TEXT_EFFECT_TEMPLATE_MAX = 100

export const textEffectErrorText = (error: any, fallback: string): string => error?.response?.data?.message || error?.message || fallback

/**
 * Whether looking at a stored template may run its script without being asked. Imported and
 * disabled scripts wait for a review; world scripts need this browser's trust, author included.
 */
export const mayRunTextEffectScript = (
  template: Pick<TextEffectTemplate, 'id' | 'scopeType' | 'js' | 'jsHash' | 'enabled'>, scope: UICustomizationManageScope, policy: UICustomizationPolicy,
) => template.enabled && Boolean(template.js) && (template.scopeType === 'platform'
  || (scope.type === 'world' && policy.allowWorldJs && textEffectTemplates.isTrusted(template.id, template.jsHash)))
