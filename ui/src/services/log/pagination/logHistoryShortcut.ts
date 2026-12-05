export type LogHistoryAction = 'undo' | 'redo';
export type LogHistoryAvailability = Record<LogHistoryAction, boolean>;

// Keep this self-contained: the sandboxed preview runs the same function.
export function logHistoryShortcut(event: KeyboardEvent, available: LogHistoryAvailability): LogHistoryAction | null {
  if (event.defaultPrevented || event.isComposing || event.altKey || event.repeat) return null;
  const target = event.target as Element | null;
  if (target?.closest?.('input, textarea, select, [contenteditable], .tiptap, .ProseMirror, [role="textbox"], [role="dialog"], [role="combobox"], [role="listbox"], [role="menu"]')) return null;
  const key = event.key.toLowerCase();
  const action = key === 'z' && (event.ctrlKey || event.metaKey) ? (event.shiftKey ? 'redo' : 'undo')
    : key === 'y' && event.ctrlKey && !event.metaKey && !event.shiftKey ? 'redo' : null;
  return action && available[action] ? action : null;
}
