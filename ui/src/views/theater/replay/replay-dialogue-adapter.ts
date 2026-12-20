import { normalizeTheaterPresentation } from '@/types/theaterPresentation'
import { hasPerformanceContent } from '@/utils/tiptap-performance-parser'
import { isTipTapJson } from '@/utils/tiptap-render'
import { normalizeBridgePlainText } from '@/bridge/sealchatBridgeSerializer'
import type { TheaterDialogueMessage } from '../bridge/theater-dialogue-queue'
import { extractVisibleText, type ReplayMessageData, type ReplayTheaterSnapshot } from './replay-engine'

export function hasReplayVoice(msg?: ReplayMessageData | null): boolean {
  const tts = msg?.tts
  return !!tts && (!tts.status || ['ready', 'done', 'completed'].includes(tts.status))
}

export function replayMessageSpeakerName(msg: ReplayMessageData): string {
  const identityName = typeof msg.identity?.displayName === 'string' ? msg.identity.displayName.trim() : ''
  if (identityName) return identityName
  const memberNick = typeof msg.member?.nick === 'string' ? msg.member.nick.trim() : ''
  if (memberNick) return memberNick
  const userNick = typeof msg.user?.nick === 'string' ? msg.user.nick.trim() : ''
  if (userNick) return userNick
  const userName = typeof msg.user?.name === 'string' ? msg.user.name.trim() : ''
  if (userName) return userName
  return '未知角色'
}

export function replayMessageToDialogueMessage(
  msg: ReplayMessageData,
  fallbackChannelId = '',
): TheaterDialogueMessage | null {
  const rawContent = typeof msg.content === 'string' ? msg.content : ''
  const plainText = normalizeBridgePlainText(rawContent)
  if (!plainText.trim()) return null

  const rich = isTipTapJson(rawContent) ? rawContent : undefined
  const presentation = msg.identity?.theaterPresentation
    ? normalizeTheaterPresentation(msg.identity.theaterPresentation as never)
    : null

  const fallbackIdentityId = msg.identity?.id?.trim()
    || msg.user?.id?.trim()
    || `replay-speaker:${msg.id}`

  return {
    sourceChannelId: msg.channel?.id || fallbackChannelId || undefined,
    messageId: msg.id,
    createdAt: Number(msg.createdAt ?? msg.created_at ?? Date.now()),
    displayOrder: typeof msg.displayOrder === 'number'
      ? msg.displayOrder
      : typeof msg.display_order === 'number'
        ? msg.display_order
        : undefined,
    icMode: 'ic',
    isWhisper: false,
    isArchived: false,
    isDeleted: false,
    contentText: plainText,
    contentRichText: rich,
    hasPerformanceContent: rich ? hasPerformanceContent(rich) : false,
    actor: {
      userId: msg.user?.id || null,
      identityId: fallbackIdentityId,
      sharedIdentityId: msg.identity?.sharedIdentityId || null,
      variantId: msg.identity?.variantId || null,
      displayName: replayMessageSpeakerName(msg),
      color: typeof msg.identity?.color === 'string' ? msg.identity.color : '',
      appearance: {
        theaterPresentation: presentation,
      },
    },
  }
}

export interface MatchedReplayKeywordEffect {
  effectId: string
  sceneId: string
}

const normalizeKeywordText = (value: string) => value.normalize('NFKC').toLocaleLowerCase()
const normalizeActorName = (value: string) => value.normalize('NFKC').trim()

/**
 * Matches keyword-triggered effect objects in the current replay stage snapshot
 * against a newly displayed dialogue message.
 */
export function matchReplayKeywordEffects(
  snapshot: ReplayTheaterSnapshot,
  msg: ReplayMessageData,
): MatchedReplayKeywordEffect[] {
  const text = normalizeKeywordText(extractVisibleText(msg.content))
  if (!text) return []

  const speakerName = normalizeActorName(replayMessageSpeakerName(msg))
  const userId = (msg.user?.id || '').trim()
  const activeSceneId = snapshot.activeSceneId || ''
  const activeScene = activeSceneId ? snapshot.scenes[activeSceneId] : null

  const candidates: Array<{ sceneId: string; obj: Record<string, unknown> }> = []
  for (const obj of Object.values(snapshot.persistentObjects || {})) {
    candidates.push({ sceneId: '', obj })
  }
  if (activeScene && activeScene.objects) {
    for (const obj of Object.values(activeScene.objects)) {
      candidates.push({ sceneId: activeSceneId, obj })
    }
  }

  const matched: MatchedReplayKeywordEffect[] = []
  for (const { sceneId, obj } of candidates) {
    if ((obj.kind !== 'effect' && obj.type !== 'effect') || obj.visible === false) continue
    const content = obj.content as Record<string, unknown> | undefined
    const effect = content?.effect as Record<string, unknown> | undefined
    if (!effect) continue
    const keywords = Array.isArray(effect.keywords) ? effect.keywords : []
    if (!keywords.length) continue

    const targetUserId = typeof effect.targetUserId === 'string' ? effect.targetUserId.trim() : ''
    if (targetUserId && targetUserId !== userId) continue
    const rawTargetActor = typeof effect.targetActorName === 'string' ? effect.targetActorName.trim() : ''
    if (rawTargetActor) {
      const targetActorNames = rawTargetActor.split(';').map(normalizeActorName).filter(Boolean)
      if (targetActorNames.length && !targetActorNames.includes(speakerName)) continue
    }

    const hit = keywords.some((kw) => typeof kw === 'string' && kw.trim() && text.includes(normalizeKeywordText(kw.trim())))
    if (hit && typeof obj.id === 'string' && obj.id) {
      matched.push({ effectId: obj.id, sceneId })
    }
  }
  return matched
}
