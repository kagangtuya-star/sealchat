<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import type { ColorId, Editor, ShapeRecord, SizeId } from '@quickdrawjs/core'
import Inspector from '@/components/world-clue-board/ClueBoardDrawingInspector.vue'
import { useFloatingPanel } from '../screen-overlay/useFloatingPanel'
import { useScreenDrawingStore } from './store'

const props = defineProps<{ editor: Editor; viewport: { width: number; height: number }; history: { undo: number; redo: number }; portal?: HTMLElement }>()
const emit = defineEmits<{ color: [ColorId]; size: [SizeId]; paste: []; clear: [] }>()
const store = useScreenDrawingStore()
const { element, position, drag, reset } = useFloatingPanel(store.prefs.inspectorPosition, inspectorPosition => store.setPrefs({ inspectorPosition }))
const editor = props.editor
function selection() {
  const shapes = [...editor.selection].map(id => editor.store.get(id)).filter((s): s is ShapeRecord => s?.typeName === 'shape')
  const first = shapes[0]?.props
  return { kinds: shapes.map(s => s.type), align: first?.align ?? 'start', bend: first?.bend ?? 0,
    geo: first?.geo ?? editor.geoKind, tool: editor.tool, pen: editor.penMode,
    styles: { ...editor.styles, ...Object.fromEntries(Object.entries(editor.currentStyles()).filter(([, v]) => v)) } }
}
const selected = ref(selection())
const refresh = () => { selected.value = selection() }
const cleanups = (['selection', 'styles', 'tool', 'penmode'] as const).map(event => editor.on(event, refresh))
cleanups.push(editor.store.listen(() => { if (editor.selection.size) refresh() }))
onBeforeUnmount(() => cleanups.forEach(fn => fn()))
function change(key: 'geo' | 'bend' | 'align', value: number | string) {
  editor.store.transact(() => {
    for (const id of editor.selection) {
      const shape = editor.store.get(id)
      if (shape?.typeName === 'shape') editor.store.update(id, { props: { ...shape.props, [key]: value } })
    }
  })
  refresh()
}
</script>

<template>
  <div ref="element" data-overlay-hit class="screen-inspector" :class="store.prefs.dock"
    :style="position && { left: `${position.x}px`, top: `${position.y}px`, bottom: 'auto', right: 'auto' }"
    @dblclick="($event.target as Element).closest('header') && reset()">
      <Inspector screen :portal="portal" theme="light" grid="none" v-bind="selected.styles" :active-tool="selected.tool"
        :geo-kind="selected.geo" :pen-mode="selected.pen" :selected-align="selected.align" :selected-bend="selected.bend"
        :has-selection="!!selected.kinds.length" :selected-kinds="selected.kinds"
        :can-undo="history.undo > 0" :can-redo="history.redo > 0" :collapsed="!!store.prefs.folded"
        :max-height="Math.max(120, viewport.height - 96)" @drag-start="drag"
        @toggle-collapse="store.setPrefs({ folded: !store.prefs.folded })" @close="store.setPrefs({ inspector: false })"
        @color="emit('color', $event)" @size="emit('size', $event)" @dash="editor.setStyle('dash', $event)"
        @font="editor.setStyle('font', $event)" @fill="editor.setStyle('fill', $event)"
        @geo="editor.setGeoKind($event); change('geo', $event)" @bend="change('bend', $event)" @align="change('align', $event)"
        @pen-mode="editor.setPenMode($event)" @undo="editor.store.undo()" @redo="editor.store.redo()"
        @front="editor.bringToFront()" @back="editor.sendToBack()" @delete="editor.deleteSelection()"
        @copy="editor.copySelection()" @cut="editor.copySelection(); editor.deleteSelection()" @paste="emit('paste')" @clear="emit('clear')" />
  </div>
</template>

<style scoped>
.screen-inspector { position: absolute; right: 16px; z-index: 1; }
.screen-inspector.bottom { bottom: 80px; }
.screen-inspector.top { top: 80px; }
@media (max-width: 600px) { .screen-inspector { right: 8px; } }
</style>
