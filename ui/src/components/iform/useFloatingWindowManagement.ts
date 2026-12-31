import { useIFormStore } from '@/stores/iform';
import { useWebPresentationEdit } from '@/features/web-presentation/editSession';
import { useIFormPresentation } from './useIFormPresentation';

/** 频道应用浮窗的管理动作；窗口菜单、浮窗入口和频道应用抽屉共用。 */
export const useFloatingWindowManagement = () => {
  const iform = useIFormStore();
  const presentation = useIFormPresentation();
  const { startEdit, stopEdit } = useWebPresentationEdit();
  return {
    edit(windowId: string, settings = false) {
      const state = iform.getFloatingState(windowId);
      if (!state) return;
      if (state.minimized) iform.toggleFloatingMinimize(windowId);
      iform.bringFloatingToFront(windowId);
      startEdit('iform', windowId, settings);
    },
    restoreStandard(windowId: string) {
      const state = iform.getFloatingState(windowId);
      if (state) presentation.restoreStandard(state.formId, 'floating');
    },
    resetPosition(windowId: string) {
      const state = iform.getFloatingState(windowId);
      if (!state) return;
      iform.updateFloatingRect(windowId, {
        x: Math.round((window.innerWidth - state.width) / 2),
        y: Math.round((window.innerHeight - state.height) / 2),
        width: state.width,
        height: state.height,
      });
      iform.bringFloatingToFront(windowId);
    },
    close(windowId: string) {
      stopEdit('iform', windowId);
      iform.closeFloating(windowId);
    },
  };
};
