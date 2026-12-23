import { useIFormStore } from '@/stores/iform';
import { useUserStore } from '@/stores/user';
import type { ChannelIForm } from '@/types/iform';
import { getPersonalPresentation, setPersonalPresentation } from '@/features/web-presentation/personalPresentation';
import {
  STANDARD_WEB_PRESENTATION,
  resolveIFormPresentation,
  type WebPresentation,
  type WebPresentationSurface,
} from '@/features/web-presentation/webPresentation';

/** 频道控件在当前用户、当前频道下的最终呈现，以及个人覆盖的读写。 */
export const useIFormPresentation = () => {
  const iform = useIFormStore();
  const user = useUserStore();
  const target = (formId: string, surface: WebPresentationSurface) => ({
    userId: String(user.info?.id || ''),
    channelId: String(iform.visibleChannelId || ''),
    formId,
    surface,
  });
  const personal = (formId: string, surface: WebPresentationSurface) => getPersonalPresentation(target(formId, surface));
  return {
    personal,
    /** 频道成员共用的结果，不含个人覆盖。 */
    shared: (form: ChannelIForm | undefined, surface: WebPresentationSurface) => resolveIFormPresentation(form, surface),
    resolve: (form: ChannelIForm | undefined, surface: WebPresentationSurface) => (
      resolveIFormPresentation(form, surface, form ? personal(form.id, surface) : null)
    ),
    setPersonal: (formId: string, surface: WebPresentationSurface, value: WebPresentation | null) => (
      setPersonalPresentation(target(formId, surface), value)
    ),
    restoreStandard: (formId: string, surface: WebPresentationSurface) => (
      setPersonalPresentation(target(formId, surface), { ...STANDARD_WEB_PRESENTATION })
    ),
  };
};
