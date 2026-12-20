import { TheaterEffectRuntime } from '@/views/theater/effects/theater-effect-runtime'
import { TheaterSequenceRuntime } from '@/views/theater/sequences/theater-sequence-runtime'
import { choiceOf, sequenceIssue, type Layer, type Scene, type WorldSequence, type WorldStep, type Choice, type ResourceKind } from './composition'
import { createPresentationMessageSource } from '@/views/theater/shared/presentation-message-source'
import type { StageSequenceStep } from '@/views/theater/shared/stage-types'
import { runStageActionSequence, STAGE_ACTION_CANCELLED } from '@/views/theater/stage/theater-action-sequence-runtime'
import type { WorldPresentationConfig } from './world-presentation-config'
import type { PresentationScope } from './world-presentation-api'

export type WorldPresentationTarget = ResourceKind | 'control'

/** Channel live control handed to the console; config is the last saved one (null while it loads). */
export interface WorldPresentationLiveControl {
  config: WorldPresentationConfig | null
  error: string
  scene?: Scene
  inherited?: Scene
  overrides?: Scene['layers']
  followWorld: (layer?: Layer) => Promise<boolean>
  scope: PresentationScope
  selectScope: (scope: PresentationScope) => void
  worldName: string
  channelId: string
  channelName: string
  activeEffects: string[]
  play: (kind: WorldPresentationTarget, id: string, mode?: string) => Promise<boolean>
  retry: () => void
}

type EffectStep = StageSequenceStep & { action: Extract<StageSequenceStep['action'], { type: 'effect.play' }> }

export const isWorldEffectStep = (step: WorldStep): step is EffectStep => step.action.type === 'effect.play' && !step.sceneId

export const canPlayWorldSequence = (sequence: WorldSequence, config: WorldPresentationConfig) => !sequenceIssue(sequence, config)

export const canTriggerSequence = (sequence: WorldSequence) => sequence.allowLiveChanges ||
  !sequence.steps.some(step => !step.disabled && !step.sceneId && step.action.type === 'presentation.apply' && step.action.payload.kind !== 'wait')

export const createWorldPresentationAuthority = (
  getConfig: () => WorldPresentationConfig,
  publish: (kind: WorldPresentationTarget, targetId: string, messageId: string) => void,
) => {
  const messages = createPresentationMessageSource()
  const effects = new TheaterEffectRuntime({
    messageSource: messages,
    getObjects: () => getConfig().effects,
    onMessageTrigger: (id, messageId) => publish('effect', id, messageId),
  })
  const sequences = new TheaterSequenceRuntime({
    messageSource: messages,
    getSequences: () => getConfig().sequences,
    onTrigger: (id, _, messageId) => {
      const config = getConfig()
      const sequence = config.sequences.find((item) => item.id === id)
      if (messageId && sequence && canTriggerSequence(sequence) && canPlayWorldSequence(sequence, config)) publish('sequence', id, messageId)
    },
  })
  return {
    receive: messages.publish,
    dispose() { effects.dispose(); sequences.dispose() },
  }
}

export const playWorldSequence = async (
  sequence: WorldSequence,
  executionId: string,
  play: (effectId: string, triggerId: string) => void,
  signal: AbortSignal,
  apply?: (choice: Choice) => void,
) => {
  const steps = sequence.steps.filter(step => !step.disabled && choiceOf(step))
  if (!sequence.enabled || !steps.length) return
  for (let loop = 0; loop < sequence.loopCount && !signal.aborted; loop += 1) {
    const outcome = await runStageActionSequence(steps, async (step) => {
      if (signal.aborted) return STAGE_ACTION_CANCELLED
      if (isWorldEffectStep(step)) play(step.action.payload.effectId, `${executionId}:${loop}:${step.id}`)
      else if (step.action.type === 'presentation.apply') apply?.(step.action.payload)
    }, signal)
    if (outcome === STAGE_ACTION_CANCELLED) return
  }
}
