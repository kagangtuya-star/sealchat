import { readonly, ref, watch, type Ref } from 'vue';

// Clone layout, not another editor or embedded browsing context.
const passiveElements = new Set(['IFRAME', 'OBJECT', 'EMBED', 'VIDEO', 'AUDIO', 'CANVAS']);

const cloneMeasurementNode = (source: Node): Node => {
  if (!(source instanceof Element)) {
    return source.cloneNode(false);
  }
  if (source.tagName === 'SCRIPT') {
    return document.createComment('measurement');
  }
  const passive = passiveElements.has(source.tagName) || source.localName.includes('-');
  const clone = passive
    ? document.createElement('span')
    : source.cloneNode(false) as Element;
  if (passive) {
    const rect = source.getBoundingClientRect();
    const style = getComputedStyle(source);
    Object.assign((clone as HTMLElement).style, {
      display: style.display === 'inline' ? 'inline-block' : style.display,
      boxSizing: 'border-box',
      width: `${rect.width}px`,
      height: `${rect.height}px`,
      margin: style.margin,
      verticalAlign: style.verticalAlign,
    });
  } else {
    for (const child of source.childNodes) {
      clone.appendChild(cloneMeasurementNode(child));
    }
  }
  for (const attribute of [...clone.attributes]) {
    if (['id', 'name', 'autofocus', 'srcdoc'].includes(attribute.name) || attribute.name.startsWith('on')) {
      clone.removeAttribute(attribute.name);
    }
  }
  if (clone.hasAttribute('contenteditable')) clone.setAttribute('contenteditable', 'false');
  if (clone instanceof HTMLImageElement) clone.loading = 'eager';
  return clone;
};

export const useMinimalInputMeasurement = (
  sourceRef: Ref<HTMLElement | null>,
  hostRef: Ref<HTMLElement | null>,
) => {
  const measuredHeight = ref(0);

  watch([sourceRef, hostRef], ([source, host], _, onCleanup) => {
    measuredHeight.value = 0;
    const row = source?.closest<HTMLElement>('.chat-input-editor-row--minimal');
    if (!source || !row || !host) return;

    const mirror = row.cloneNode(false) as HTMLElement;
    mirror.inert = true;
    mirror.setAttribute('aria-hidden', 'true');
    mirror.setAttribute('data-input-measurement', '');
    host.appendChild(mirror);
    let frame = 0;
    let contentDirty = true;
    let rowWidth = 0;
    let mirrorShell: HTMLElement | null = null;

    const measure = () => {
      frame = 0;
      if (!row.isConnected || row.getBoundingClientRect().width <= 0) return;
      if (contentDirty) {
        contentDirty = false;
        rebuild();
      }
      // The outer row keeps its width when side controls move. The live editor does not.
      mirror.style.width = `${row.getBoundingClientRect().width}px`;
      if (mirrorShell) measuredHeight.value = Math.round(mirrorShell.getBoundingClientRect().height);
    };
    const schedule = (syncContent = false) => {
      contentDirty ||= syncContent;
      if (!frame) frame = requestAnimationFrame(measure);
    };
    const resizeObserver = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver((entries) => {
      for (const entry of entries) {
        if (entry.target === row) {
          const width = row.getBoundingClientRect().width;
          if (width === rowWidth) continue;
          rowWidth = width;
        }
        schedule();
      }
    });

    const rebuild = () => {
      if (mirrorShell) resizeObserver?.unobserve(mirrorShell);
      mirrorShell = null;
      mirror.replaceChildren();
      mirror.className = row.className;
      mirror.classList.remove('chat-input-editor-row--side-stacked');
      // Keep inherited custom heights and scoped styles, without occupying layout space.
      mirror.style.cssText = row.style.cssText;
      Object.assign(mirror.style, {
        position: 'fixed', left: '-100000px', top: '0', visibility: 'hidden',
        pointerEvents: 'none', margin: '0', height: 'auto', minHeight: '0',
        maxHeight: 'none', minWidth: '0', maxWidth: 'none',
      });
      const side = row.querySelector<HTMLElement>(':scope > .chat-input-minimal-side');
      const main = source.parentElement;
      const editActions = row.querySelector<HTMLElement>(':scope > .chat-input-send-inline');
      const actions = row.querySelector<HTMLElement>(':scope > .chat-input-minimal-actions');
      if (!side || !main) return;

      const sideClone = side.cloneNode(false) as HTMLElement;
      sideClone.classList.toggle('chat-input-minimal-side--editing-floating', Boolean(editActions));
      // IC/OOC is floating in edit mode, or a separate cell in the reference layout.
      const identity = side.querySelector(':scope > .identity-switcher-cell');
      if (identity) sideClone.appendChild(cloneMeasurementNode(identity));
      mirror.appendChild(sideClone);
      const mainClone = main.cloneNode(false) as HTMLElement;
      mirrorShell = cloneMeasurementNode(source) as HTMLElement;
      mainClone.appendChild(mirrorShell);
      mirror.appendChild(mainClone);

      if (editActions) {
        mirror.appendChild(cloneMeasurementNode(editActions));
      } else if (actions) {
        if (!actions.classList.contains('chat-input-minimal-actions--draft')) {
          const toggle = side.querySelector('.ic-ooc-toggle')
            ?? row.querySelector(':scope > .chat-input-actions__cell .ic-ooc-toggle');
          if (toggle) {
            const cell = side.cloneNode(false) as HTMLElement;
            cell.className = 'chat-input-actions__cell';
            cell.appendChild(cloneMeasurementNode(toggle));
            mirror.appendChild(cell);
          }
        }
        const actionsClone = actions.cloneNode(false) as HTMLElement;
        actionsClone.classList.remove('chat-input-minimal-actions--stacked');
        // Draft actions already have a fixed width; an empty draft only reserves Plus.
        const toggle = actions.querySelector('.chat-input-minimal-toggle');
        if (toggle) actionsClone.appendChild(cloneMeasurementNode(toggle));
        mirror.appendChild(actionsClone);
      }
      resizeObserver?.observe(mirrorShell);
    };

    const mutationObserver = new MutationObserver(() => schedule(true));
    mutationObserver.observe(row, { subtree: true, childList: true, characterData: true, attributes: true });
    resizeObserver?.observe(row);
    // Track box changes too; capture loads inside editors capped by max-height.
    const sourceResizeObserver = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => schedule(true));
    sourceResizeObserver?.observe(source);
    const handleLoad = () => schedule(true);
    source.addEventListener('load', handleLoad, true);
    window.addEventListener('resize', handleLoad);
    document.fonts?.addEventListener('loadingdone', handleLoad);
    schedule(true);

    onCleanup(() => {
      mutationObserver.disconnect();
      resizeObserver?.disconnect();
      sourceResizeObserver?.disconnect();
      source.removeEventListener('load', handleLoad, true);
      window.removeEventListener('resize', handleLoad);
      document.fonts?.removeEventListener('loadingdone', handleLoad);
      if (frame) cancelAnimationFrame(frame);
      mirror.remove();
    });
  }, { flush: 'post', immediate: true });

  return readonly(measuredHeight);
};
