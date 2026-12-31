import { shallowRef } from 'vue'

// Lets the scene overlay panel play world text on whichever chat window currently owns the
// live presentation, without a second broadcast path. A plain chat registers its own host;
// the split shell forwards to the focused pane. Permissions stay with the host and server.

export interface TextEffectControl {
  worldId: string
  channelId: string
  worldName: string
  channelName: string
  /** `revision` is the config the caller saw, so a play never uses an older saved version. */
  play: (scope: 'world' | 'channel', effectId: string, revision: string) => Promise<boolean>
  stop: (scope: 'world' | 'channel', effectId: string, revision: string) => Promise<boolean>
}

export const textEffectControl = shallowRef<TextEffectControl | null>(null)

export const TEXT_EFFECT_COMMAND = 'sealchat.embed.textEffectCommand'
export const TEXT_EFFECT_RESULT = 'sealchat.embed.textEffectResult'
export const TEXT_EFFECT_PLAYBACKS = 'sealchat.embed.textEffectPlaybacks'
