import { reactive, watch, type Ref } from 'vue'
import type { MusicCard, NetworkMusic } from '@/components/audio/networkMusic'
import type { ReplayEngineState, ReplayMusic } from './replay-engine'

// Only accept canonical resource URLs. Never read an embed or HTML from a take.
export function replayMusicCard(item: ReplayMusic): MusicCard | null {
  const { url, platform, title } = item
  if (url.length > 4096) return null
  const card = (embed: string, height: number) => ({ url, platform, title, embed, height })
  const net = url.match(/^https:\/\/music\.163\.com\/(playlist|album|song|program)\?id=([1-9]\d{0,18})$/)
  if (platform === '网易云音乐' && net) {
    const type = ['playlist', 'album', 'song', 'program'].indexOf(net[1])
    const h = type < 2 ? 320 : 66
    return card(`https://music.163.com/outchain/player?type=${type}&id=${net[2]}&auto=0&height=${h}`, h + 20)
  }
  const qq = url.match(/^https:\/\/i\.y\.qq\.com\/v8\/playsong\.html\?songid=([1-9]\d{0,18})$/)
  if (platform === 'QQ音乐' && qq) return card(`https://i.y.qq.com/n2/m/outchain/player/index.html?songid=${qq[1]}&songtype=0`, 86)
  if (platform === 'SoundCloud' && /^https:\/\/soundcloud\.com\/[\w-]+\/(?:sets\/)?[\w-]+$/.test(url)) {
    return card(`https://w.soundcloud.com/player/?url=${encodeURIComponent(url)}&show_comments=false`, 166)
  }
  const mix = url.match(/^https:\/\/www\.mixcloud\.com(\/[\w-]+\/(?:sets\/)?[\w-]+\/)$/)
  if (platform === 'Mixcloud' && mix) return card(`https://www.mixcloud.com/widget/iframe/?feed=${encodeURIComponent(mix[1])}`, 180)
  const apple = url.match(/^https:\/\/music\.apple\.com(\/[a-z]{2}(?:-[a-z]{2})?\/(?:album|song|playlist)\/(?:[^/?#\\]+\/)?[\w.-]+(?:\?i=[1-9]\d{0,18})?)$/)
  if (platform === 'Apple Music' && apple) return card(`https://embed.music.apple.com${apple[1]}`, 350)
  const deezer = url.match(/^https:\/\/www\.deezer\.com\/(?:[a-z]{2}\/)?((?:track|album|playlist)\/\d+)$/)
  if (platform === 'Deezer' && deezer) return card(`https://widget.deezer.com/widget/dark/${deezer[1]}`, 300)
  const tidal = url.match(/^https:\/\/tidal\.com\/(?:browse\/)?(track|album|playlist)\/([\w-]+)$/)
  if (platform === 'TIDAL' && tidal) return card(`https://embed.tidal.com/${tidal[1]}s/${tidal[2]}`, 320)
  const audiomack = url.match(/^https:\/\/audiomack\.com(\/[\w-]+\/(?:song|album|playlist)\/[\w-]+)$/)
  if (platform === 'Audiomack' && audiomack) return card(`https://audiomack.com/embed${audiomack[1]}`, 320)
  if (platform === 'Bandcamp' && /^https:\/\/bandcamp\.com\/EmbeddedPlayer\/(?:album|track)=\d+\/size=large\/$/.test(url)) return card(url, 350)
  return null
}

export function useReplayMusic(state: Ref<ReplayEngineState | null>, paused: Ref<boolean>, volume: Ref<number>) {
  const music = reactive({
    current: null as NetworkMusic['current'],
    offset: 0, following: false, expanded: true, status: 'off',
    toggleFollow() {
      music.following = !music.following
      music.expanded = music.following
    },
  })
  watch(() => state.value?.currentMusic, item => {
    const card = item && replayMusicCard(item)
    music.current = item && card ? {
      id: item.id, card, started: Date.now(), position: item.position, paused: item.paused, world: false,
    } : null
  })
  watch([() => music.current, paused, () => state.value?.playbackPaused, () => state.value?.fastForward], ([item, local, stopped, fast]) => {
    if (!item) return
    const suspend = Boolean(local || stopped || fast || state.value?.currentMusic?.paused)
    if (item.paused === suspend) return
    const now = Date.now()
    if (!item.paused) item.position += Math.max(0, now - item.started)
    item.started = now
    item.paused = suspend
  })
  watch([() => music.current?.id, () => music.following, () => volume.value > 0], () => {
    music.status = music.following && volume.value > 0 ? 'loading' : 'off'
  })
  return music
}
