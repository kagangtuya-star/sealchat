import type { TheaterDialogueMessage } from '../bridge/theater-dialogue-queue'
import { stageTextTrigger } from '../effects/theater-effect-runtime'
import { TheaterSequenceRuntime } from '../sequences/theater-sequence-runtime'
import { theaterSequencesFromServerState } from '../sequences/theater-sequence-types'
import { createPresentationMessageSource } from '../shared/presentation-message-source'
import { runStageActionSequence, STAGE_ACTION_CANCELLED } from '../stage/theater-action-sequence-runtime'

// Scene sequences play ordinary FX locally. Text FX and stage mutations have
// their own recorded events; never dispatch live actions from an archive.
export function createReplaySequences(play: (id: string, trigger: string, stop: boolean) => void) {
  const messages = createPresentationMessageSource()
  const lifetime = new AbortController()
  const running = new Set<string>()
  let sequences = theaterSequencesFromServerState(undefined)
  let time = 0
  let speed = 1
  let scene = ''
  let channel = ''
  const runtime = new TheaterSequenceRuntime({
    messageSource: messages,
    getSequences: () => sequences,
    now: () => time,
    async onTrigger(id, _, messageId) {
      const sequence = sequences.find(item => item.id === id)
      if (!messageId || !sequence || running.has(id)) return
      const execution = stageTextTrigger(channel, scene, id, messageId)
      const steps = sequence.steps.map(step => step.timing.mode === 'delay'
        ? { ...step, timing: { ...step.timing, delayMs: step.timing.delayMs / speed } } : step)
      running.add(id)
      try {
        for (let loop = 0; loop < sequence.loopCount; loop++) {
          const result = await runStageActionSequence(steps, async step => {
            if (step.action.type === 'scene.apply') return STAGE_ACTION_CANCELLED
            if (step.action.type !== 'effect.play' || (step.sceneId && step.sceneId !== scene)) return
            const { effectId, stop } = step.action.payload
            play(effectId, `${execution}:${loop}:${step.id}`, !!stop)
          }, lifetime.signal)
          if (result === STAGE_ACTION_CANCELLED) break
        }
      } finally {
        running.delete(id)
      }
    },
  })
  return {
    update(sceneId: string, state: Record<string, unknown> | undefined) {
      scene = sceneId
      sequences = theaterSequencesFromServerState(state)
      runtime.reconcile(scene)
    },
    receive(message: TheaterDialogueMessage, rate: number) {
      time = message.createdAt
      speed = rate
      channel = message.sourceChannelId ?? ''
      messages.publish(message)
    },
    dispose() {
      lifetime.abort()
      runtime.dispose()
    },
  }
}
