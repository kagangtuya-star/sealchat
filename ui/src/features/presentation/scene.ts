import { shallowRef } from 'vue'
import type { Scene } from './composition'

// Only the keyed, non-embedded chat host owns this layer. Personal preferences
// and the existing world/channel resolvers keep updating underneath it.
export const liveScene = shallowRef<Scene>()
