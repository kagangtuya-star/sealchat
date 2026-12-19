import { onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api } from '@/stores/_config'
import { backgroundWorld, foregroundWorld, type WorldGlassManagement } from '@/composables/useWorldGlassBackground'
import { particleBase, particleWorld, type ParticleManagement } from '@/features/scene-overlay/particles'
import { listDrafts } from '@/features/screen-drawing/api'
import { labels, layers, type Catalog } from './composition'

export function usePresentationCatalog(worldId: string) {
  const catalog = shallowRef<Catalog>({ background: [], foreground: [], particles: [], board: [] })
  const loading = ref(false)
  const permissions = shallowRef({ background: false, foreground: false, particles: false })
  const error = ref('')
  let generation = 0
  const reload = async () => {
    const token = ++generation
    loading.value = true
    const [bg, fg, particles, boards] = await Promise.allSettled([
      api.get<WorldGlassManagement>(backgroundWorld.presets(worldId)),
      api.get<WorldGlassManagement>(foregroundWorld.presets(worldId)),
      api.get<ParticleManagement & { canManage: boolean }>(`${particleBase(worldId)}/presets`),
      listDrafts(worldId),
    ])
    if (token !== generation) return
    const failed = layers.filter((_, i) => [bg, fg, particles, boards][i].status === 'rejected')
    error.value = failed.length ? `${failed.map(k => labels[k]).join('、')}加载失败` : ''
    permissions.value = {
      background: bg.status === 'fulfilled' && bg.value.data.canManage,
      foreground: fg.status === 'fulfilled' && fg.value.data.canManage,
      particles: particles.status === 'fulfilled' && particles.value.data.canManage,
    }
    catalog.value = {
      background: bg.status === 'fulfilled' ? bg.value.data.presets : [],
      foreground: fg.status === 'fulfilled' ? fg.value.data.presets : [],
      particles: particles.status === 'fulfilled' ? particles.value.data.presets : [],
      board: boards.status === 'fulfilled' ? boards.value.filter(item => item.scope === 'shared') : [],
    }
    loading.value = false
  }
  watch([() => backgroundWorld.worldGlassState.value?.revision, () => foregroundWorld.worldGlassState.value?.revision,
    () => particleWorld.value?.revision], reload, { immediate: true })
  onBeforeUnmount(() => { generation++ })
  return { catalog, loading, error, permissions, reload }
}
