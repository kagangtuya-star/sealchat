import { z } from 'zod'
import { mediaFxSpecSchema } from '../../../features/media-fx/media-fx-schema'
import {
  theaterPresentationPatchSchema,
  theaterPresentationSchema,
} from '../../../types/theaterPresentation'
import {
  STAGE_ACTION_DELAY_STEP_MS,
  STAGE_ACTION_MAX_DELAY_MS,
  STAGE_VIEWPORT_POSITION_DEFAULT,
  STAGE_VIEWPORT_POSITION_MAX,
  STAGE_VIEWPORT_POSITION_MIN,
  isSafeStageImageUrl,
  stageSceneOverlayBlendModes,
  stageSceneOverlayLayers,
} from '../shared/stage-types'
import { normalizeStageRandomTablePayload } from '../shared/stage-actions'

export const THEATER_BRIDGE_PROTOCOL = 'sealchat.theater' as const
export const THEATER_BRIDGE_VERSION = '1.1' as const
export const THEATER_BRIDGE_SUPPORTED_VERSIONS = ['1.1', '1.0'] as const
export type TheaterBridgeVersion = typeof THEATER_BRIDGE_SUPPORTED_VERSIONS[number]
const bridgeVersionSchema = z.enum(THEATER_BRIDGE_SUPPORTED_VERSIONS)
export const negotiateTheaterBridgeVersion = (versions: readonly string[]) => (
  THEATER_BRIDGE_SUPPORTED_VERSIONS.find(version => versions.includes(version))
)
export const THEATER_BRIDGE_MAX_MESSAGE_BYTES = 256 * 1024

export const THEATER_CHAT_MESSAGE_EVENT_NAMES = [
  'chat.message.created',
  'chat.message.updated',
  'chat.message.removed',
] as const

export const THEATER_STAGE_CAPABILITIES = [
  'stage.scene.read',
  'stage.scene.apply',
  'stage.action.trigger',
  ...THEATER_CHAT_MESSAGE_EVENT_NAMES,
] as const

export const THEATER_CHAT_CAPABILITIES = [
  'stage.scene.applied',
  'chat.audio.playback.snapshot.read',
  'chat.audio.playback.snapshot.apply',
  'chat.message.send',
  'chat.composer.insert',
  'chat.character.read',
  'chat.character.subscribe',
  'chat.character.select',
  'chat.character.variant.select',
  'chat.character.card.open',
  'chat.character.updated',
  'chat.character.selected',
  'chat.character.appearance.updated',
  'chat.character.variant.selected',
  'chat.clue.options.read',
  'chat.clue.access.read',
  ...THEATER_CHAT_MESSAGE_EVENT_NAMES,
] as const

export const bridgeEndpointSchema = z.enum(['host', 'stage', 'chat', 'plugin', 'broadcast'])
export const bridgeKindSchema = z.enum(['system', 'command', 'result', 'event'])

const nonEmptyIdSchema = z.string().trim().min(1).max(256)
const capabilitySchema = z.string().trim().min(1).max(128)
const theaterChatMessageEventNameSet = new Set<string>(THEATER_CHAT_MESSAGE_EVENT_NAMES)
const optionalSafeImageUrlSchema = z.string().max(8_192).refine(
  (value) => !value || isSafeStageImageUrl(value),
  'unsafe stage image URL',
)

export const bridgeMessageEnvelopeSchema = z.strictObject({
  protocol: z.literal(THEATER_BRIDGE_PROTOCOL),
  version: bridgeVersionSchema,
  id: nonEmptyIdSchema,
  correlationId: nonEmptyIdSchema.optional(),
  kind: bridgeKindSchema,
  source: bridgeEndpointSchema,
  target: bridgeEndpointSchema,
  worldId: nonEmptyIdSchema,
  channelId: nonEmptyIdSchema,
  sessionId: nonEmptyIdSchema,
  timestamp: z.number().int().nonnegative(),
  name: z.string().trim().min(1).max(128),
  payload: z.unknown(),
}).superRefine((message, context) => {
  if (message.kind === 'result' && !message.correlationId) {
    context.addIssue({
      code: 'custom',
      path: ['correlationId'],
      message: 'result message requires correlationId',
    })
  }
  if (message.kind === 'event' && theaterChatMessageEventNameSet.has(message.name)) {
    if (message.source !== 'chat') {
      context.addIssue({
        code: 'custom',
        path: ['source'],
        message: 'chat message events require chat source',
      })
    }
    if (message.target !== 'stage') {
      context.addIssue({
        code: 'custom',
        path: ['target'],
        message: 'chat message events require stage target',
      })
    }
  }
})

const stageObjectTransformSchema = z.strictObject({
  x: z.number().finite(),
  y: z.number().finite(),
  width: z.number().finite(),
  height: z.number().finite(),
  rotation: z.number().finite(),
  scale: z.number().finite().positive().max(100).optional(),
  scaleX: z.number().finite().positive().max(100).optional(),
  scaleY: z.number().finite().positive().max(100).optional(),
  z: z.number().finite(),
  order: z.number().finite(),
}).transform(({ scale, ...transform }) => ({
  ...transform,
  scaleX: transform.scaleX ?? scale ?? 1,
  scaleY: transform.scaleY ?? scale ?? 1,
}))

const stageImageRefSchema = z.strictObject({
  resourceId: nonEmptyIdSchema,
  url: z.string().trim().min(1).max(8_192).refine(isSafeStageImageUrl, 'unsafe stage image URL'),
  alt: z.string().max(2_048).optional(),
  mimeType: z.string().trim().min(1).max(256).optional(),
  animated: z.boolean().optional(),
  loopCount: z.number().int().min(1).max(65_535).optional(),
})

const stageImageAnnotationSchema = z.strictObject({
  version: z.literal(1),
  enabled: z.boolean(),
  text: z.string().max(2_000),
  style: z.enum(['card', 'bubble', 'tag', 'floating', 'footer']),
  placement: z.enum(['auto', 'top', 'right', 'bottom', 'left']),
  fontSize: z.number().int().min(10).max(36),
  textColor: z.string().regex(/^#[0-9a-fA-F]{6}$/),
  backgroundColor: z.string().regex(/^#[0-9a-fA-F]{6}$/),
  backgroundOpacity: z.number().finite().min(0).max(1),
  maxWidth: z.number().int().min(120).max(480),
  delayMs: z.number().int().min(0).max(1_000),
})

const characterDecorationSchema = z.strictObject({
  id: nonEmptyIdSchema,
  resource: stageImageRefSchema,
  enabled: z.boolean(),
  zIndex: z.number().finite(),
  settings: z.record(z.string(), z.unknown()),
  extensions: z.record(z.string(), z.unknown()),
})

export const characterAppearanceSchema = z.strictObject({
  displayName: z.string().max(512),
  color: z.string().max(256),
  avatar: stageImageRefSchema.nullable(),
  decorations: z.array(characterDecorationSchema).max(64),
  theaterPresentation: theaterPresentationSchema.nullable().optional(),
  extensions: z.record(z.string(), z.unknown()),
})

const characterAppearancePatchSchema = z.strictObject({
  displayName: z.string().max(512).optional(),
  color: z.string().max(256).optional(),
  avatar: stageImageRefSchema.nullable().optional(),
  decorations: z.array(characterDecorationSchema).max(64).optional(),
  theaterPresentation: theaterPresentationPatchSchema.nullable().optional(),
  extensions: z.record(z.string(), z.unknown()).optional(),
})

const chatCharacterVariantSchema = z.strictObject({
  variantId: nonEmptyIdSchema,
  keyword: z.string().max(512),
  selectorEmoji: z.string().max(2_048),
  note: z.string().max(4_096),
  enabled: z.boolean(),
  appearancePatch: characterAppearancePatchSchema,
  extensions: z.record(z.string(), z.unknown()),
})

const chatCharacterSnapshotSchema = z.strictObject({
  identityId: nonEmptyIdSchema,
  displayName: z.string().max(512),
  color: z.string().max(256),
  avatarUrl: optionalSafeImageUrlSchema,
  isTemporary: z.boolean(),
  icOocOnActivate: z.enum(['', 'ic', 'ooc']).optional(),
  activeVariantId: nonEmptyIdSchema.nullable(),
  activeVariantDisplayName: z.string().max(512).optional(),
  activeVariantColor: z.string().max(256).optional(),
  activeVariantAvatarUrl: optionalSafeImageUrlSchema.optional(),
  isActive: z.boolean(),
  revision: z.number().int().nonnegative(),
  updatedAt: z.number().int().nonnegative(),
  baseAppearance: characterAppearanceSchema,
  variants: z.array(chatCharacterVariantSchema).max(256),
  resolvedAppearance: characterAppearanceSchema,
  extensions: z.record(z.string(), z.unknown()),
})

const chatCharactersSnapshotPayloadShape = {
  revision: z.number().int().nonnegative(),
  updatedAt: z.number().int().nonnegative(),
  activeIdentityId: nonEmptyIdSchema.nullable(),
  characters: z.array(chatCharacterSnapshotSchema).max(512),
}
const chatCharacterSnapshotBaseSchema = z.strictObject(chatCharactersSnapshotPayloadShape)

const validateCharacterSnapshot = (
  snapshot: z.infer<typeof chatCharacterSnapshotBaseSchema>,
  context: z.RefinementCtx,
) => {
  const identityIds = new Set<string>()
  let activeCount = 0
  snapshot.characters.forEach((character, index) => {
    if (identityIds.has(character.identityId)) {
      context.addIssue({
        code: 'custom',
        path: ['characters', index, 'identityId'],
        message: 'duplicate character identityId',
      })
    }
    identityIds.add(character.identityId)
    if (character.revision !== snapshot.revision || character.updatedAt !== snapshot.updatedAt) {
      context.addIssue({
        code: 'custom',
        path: ['characters', index],
        message: 'character revision does not match snapshot',
      })
    }
    if (character.isActive) {
      activeCount += 1
      if (snapshot.activeIdentityId !== character.identityId) {
        context.addIssue({
          code: 'custom',
          path: ['characters', index, 'isActive'],
          message: 'active character does not match activeIdentityId',
        })
      }
    }
  })
  if ((snapshot.activeIdentityId === null && activeCount !== 0) || (snapshot.activeIdentityId !== null && activeCount !== 1)) {
    context.addIssue({
      code: 'custom',
      path: ['activeIdentityId'],
      message: 'snapshot must contain exactly one matching active character',
    })
  }
}

export const chatCharactersSnapshotPayloadSchema = chatCharacterSnapshotBaseSchema.superRefine(validateCharacterSnapshot)

const stageActionScheduleSchema = z.strictObject({
  delayMs: z.number().int().min(0).max(STAGE_ACTION_MAX_DELAY_MS).multipleOf(STAGE_ACTION_DELAY_STEP_MS),
  durationMs: z.number().int().min(0).max(STAGE_ACTION_MAX_DELAY_MS).multipleOf(STAGE_ACTION_DELAY_STEP_MS).optional(),
}).optional().default({ delayMs: 0 }).transform(({ delayMs }) => ({ delayMs }))

const chatSendActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('chat.send'),
  schedule: stageActionScheduleSchema,
  payload: z.strictObject({
    content: z.string().min(1).max(10_000),
    channelId: nonEmptyIdSchema.optional(),
    characterId: nonEmptyIdSchema.optional(),
  }),
})

const chatRandomTablePayloadSchema = z.strictObject({
  name: z.string().trim().min(1).max(128),
  formula: z.string().trim().regex(/^([1-9][0-9]*)d([1-9][0-9]*)(?:[+-][0-9]+)?$/i),
  entries: z.array(z.strictObject({
    min: z.number().int(),
    max: z.number().int(),
    text: z.string().trim().min(1).max(10_000),
  })).min(1).max(1_000),
}).superRefine((payload, context) => {
  if (!normalizeStageRandomTablePayload(payload)) {
    context.addIssue({ code: 'custom', message: 'invalid random table payload' })
  }
})

const chatRandomTableActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('chat.random-table'),
  schedule: stageActionScheduleSchema,
  payload: chatRandomTablePayloadSchema,
})

const chatInsertActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('chat.insert'),
  schedule: stageActionScheduleSchema,
  payload: z.strictObject({
    content: z.string().min(1).max(10_000),
  }),
})

const sceneApplyActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('scene.apply'),
  schedule: stageActionScheduleSchema,
  payload: z.strictObject({ sceneId: nonEmptyIdSchema }),
})

const effectPlayActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('effect.play'),
  schedule: stageActionScheduleSchema,
  payload: z.strictObject({ effectId: nonEmptyIdSchema, stop: z.boolean().optional() }),
})

const objectToggleActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('object.toggle'),
  schedule: stageActionScheduleSchema,
  payload: z.strictObject({ objectId: nonEmptyIdSchema }),
})

const objectTriggerActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('object.trigger'),
  schedule: stageActionScheduleSchema,
  payload: z.strictObject({ objectId: nonEmptyIdSchema }),
})

const clueAccessModeSchema = z.enum(['keep', 'inherit', 'none', 'view', 'edit'])
const clueActionTargetSchema = z.strictObject({ userId: z.string().trim().min(1).max(128), access: clueAccessModeSchema })
const clueActionEntrySchema = z.strictObject({
  id: z.string().trim().min(1).max(128),
  clueId: z.string().trim().min(1).max(128),
  targets: z.array(clueActionTargetSchema).max(256),
  present: z.boolean(),
  confirm: z.boolean(),
})
const clueExecutePayloadSchema = z.strictObject({
  version: z.literal(1),
  entries: z.array(clueActionEntrySchema).min(1).max(32),
}).superRefine((payload, context) => {
  const entryIDs = new Set<string>()
  payload.entries.forEach((entry, index) => {
    if (entryIDs.has(entry.id)) context.addIssue({ code: 'custom', path: ['entries', index, 'id'], message: 'duplicate clue entry id' })
    entryIDs.add(entry.id)
    const targetIDs = new Set<string>()
    entry.targets.forEach((target, targetIndex) => {
      if (targetIDs.has(target.userId)) context.addIssue({ code: 'custom', path: ['entries', index, 'targets', targetIndex, 'userId'], message: 'duplicate clue target userId' })
      targetIDs.add(target.userId)
    })
  })
})
const clueExecuteActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('clue.execute'),
  schedule: stageActionScheduleSchema,
  payload: clueExecutePayloadSchema,
})

const stageAtomicActionSchema = z.discriminatedUnion('type', [
  chatSendActionSchema,
  chatRandomTableActionSchema,
  chatInsertActionSchema,
  sceneApplyActionSchema,
  effectPlayActionSchema,
  clueExecuteActionSchema,
  objectToggleActionSchema,
  objectTriggerActionSchema,
])

const stageAtomicActionDescriptorSchema = z.discriminatedUnion('type', [
  chatSendActionSchema.omit({ id: true, schedule: true }),
  chatRandomTableActionSchema.omit({ id: true, schedule: true }),
  chatInsertActionSchema.omit({ id: true, schedule: true }),
  sceneApplyActionSchema.omit({ id: true, schedule: true }),
  effectPlayActionSchema.omit({ id: true, schedule: true }),
  clueExecuteActionSchema.omit({ id: true, schedule: true }),
  objectToggleActionSchema.omit({ id: true, schedule: true }),
  objectTriggerActionSchema.omit({ id: true, schedule: true }),
])

const stageSequenceActionSchema = z.strictObject({
  id: nonEmptyIdSchema,
  type: z.literal('action.sequence'),
  schedule: stageActionScheduleSchema,
  payload: z.strictObject({
    version: z.literal(1),
    name: z.string().max(128),
    steps: z.array(z.strictObject({
      id: nonEmptyIdSchema,
      sceneId: nonEmptyIdSchema.nullable(),
      disabled: z.boolean().optional(),
      timing: z.discriminatedUnion('mode', [
        z.strictObject({ mode: z.literal('after') }),
        z.strictObject({ mode: z.literal('delay'), delayMs: z.number().int().min(0).max(60_000) }),
        z.strictObject({ mode: z.literal('sync') }),
      ]),
      action: stageAtomicActionDescriptorSchema,
    })).max(32),
  }),
}).superRefine((action, context) => {
  const ids = new Set<string>()
  action.payload.steps.forEach((step, index) => {
    if (ids.has(step.id)) context.addIssue({ code: 'custom', path: ['payload', 'steps', index, 'id'], message: 'duplicate sequence step id' })
    ids.add(step.id)
  })
})

export const stageActionSchema = z.union([
  stageAtomicActionSchema,
  stageSequenceActionSchema,
])

const stageDrawingSchema = z.strictObject({
  tool: z.enum(['pen', 'highlighter', 'line', 'arrow', 'rectangle', 'ellipse', 'triangle', 'polygon']),
  style: z.strictObject({
    stroke: z.string().max(256),
    strokeWidth: z.number().finite().min(1).max(128),
    opacity: z.number().finite().min(0.05).max(1),
    fill: z.string().max(256).nullable(),
    dash: z.enum(['solid', 'dashed', 'dotted']),
  }),
  points: z.array(z.number().finite()).max(2_000).optional(),
  sides: z.number().int().min(5).max(12).optional(),
  smoothing: z.number().finite().min(0).max(1).optional(),
})

const stageObjectSchema = z.strictObject({
  id: nonEmptyIdSchema,
  parentId: nonEmptyIdSchema.nullable(),
  type: z.enum(['group', 'drawing', 'text', 'image', 'button', 'effect', 'iframe']),
  name: z.string().max(512),
  transform: stageObjectTransformSchema,
  // Optional on the wire so peers predating screen-fixed objects still parse as world objects.
  coordinateSpace: z.enum(['world', 'viewport']).default('world'),
  viewportX: z.number().finite().min(STAGE_VIEWPORT_POSITION_MIN).max(STAGE_VIEWPORT_POSITION_MAX).default(STAGE_VIEWPORT_POSITION_DEFAULT),
  viewportY: z.number().finite().min(STAGE_VIEWPORT_POSITION_MIN).max(STAGE_VIEWPORT_POSITION_MAX).default(STAGE_VIEWPORT_POSITION_DEFAULT),
  visible: z.boolean(),
  locked: z.boolean(),
  aspectRatioLocked: z.boolean(),
  interactive: z.boolean(),
  editable: z.boolean(),
  fill: z.string().max(256),
  drawing: stageDrawingSchema.optional(),
  text: z.string().max(100_000).optional(),
  image: stageImageRefSchema.optional(),
  annotation: stageImageAnnotationSchema.optional(),
  content: z.record(z.string(), z.unknown()).optional(),
  ownerUserId: nonEmptyIdSchema.nullable().optional(),
  characterIdentityId: nonEmptyIdSchema.nullable().optional(),
  actions: z.array(stageActionSchema).max(32),
  metadata: z.record(z.string(), z.unknown()),
}).superRefine((object, context) => {
  if (object.type !== 'drawing') return
  if (!object.drawing) {
    context.addIssue({ code: z.ZodIssueCode.custom, path: ['drawing'], message: '绘制对象缺少 drawing' })
    return
  }
  if (
    (object.drawing.tool === 'pen' || object.drawing.tool === 'highlighter')
    && (!object.drawing.points || object.drawing.points.length < 2 || object.drawing.points.length % 2 !== 0)
  ) context.addIssue({ code: z.ZodIssueCode.custom, path: ['drawing', 'points'], message: '自由笔迹 points 无效' })
})

const stageSurfaceStyleSchema = z.strictObject({
  brightness: z.number().finite().min(0).max(2),
  blurPx: z.number().finite().min(0).max(40),
  opacity: z.number().finite().min(0).max(1),
  zoom: z.number().finite().min(0.1).max(5),
  fit: z.enum(['fill', 'cover', 'contain', 'tile', 'center']),
  overlay: z.strictObject({
    enabled: z.boolean(),
    color: z.string().trim().min(1).max(64),
    opacity: z.number().finite().min(0).max(1),
  }),
  mediaFx: mediaFxSpecSchema.optional(),
})

const sceneTransitionTypeSchema = z.enum(['none', 'fade', 'slide', 'dissolve', 'zoom', 'mask', 'flip', 'blur', 'rotate', 'curtain'])
const sceneTransitionPhaseSchema = z.strictObject({
  type: sceneTransitionTypeSchema,
  durationMs: z.number().int().min(20).max(5_000),
})
const sceneTransitionSchema = z.strictObject({
  curtain: z.boolean(),
  enter: sceneTransitionPhaseSchema,
  exit: sceneTransitionPhaseSchema,
})
const stageAudioRefSchema = z.strictObject({
  assetId: z.string().trim().min(1).max(256),
  name: z.string().max(512),
  volume: z.number().finite().min(0).max(1),
})
const stageMusicAssetRefSchema = z.strictObject({
  assetId: z.string().trim().min(1).max(256),
  name: z.string().max(128),
})
const stageMusicTrackSnapshotSchema = z.strictObject({
  type: z.enum(['music', 'ambience', 'sfx']),
  asset: stageMusicAssetRefSchema.nullable(),
  volume: z.number().finite().min(0).max(1),
  fadeIn: z.number().int().min(0).max(60_000),
  fadeOut: z.number().int().min(0).max(60_000),
  loopEnabled: z.boolean(),
  playbackRate: z.number().finite().min(0.25).max(4),
  playlistMode: z.enum(['single', 'sequential', 'shuffle']).nullable(),
  playlist: z.array(stageMusicAssetRefSchema).max(64),
  playlistIndex: z.number().int().min(0).max(63),
})
export const stageMusicSnapshotSchema = z.strictObject({
  version: z.literal(1),
  tracks: z.array(stageMusicTrackSnapshotSchema).length(3),
})
const legacySceneTransitionSchema = z.strictObject({
  type: z.enum(['none', 'crossfade']),
  durationMs: z.number().int().min(0).max(60_000).optional(),
})

const stageSurfaceEmbedSchema = z.strictObject({
  type: z.literal('iframe'),
  iframe: z.strictObject({ url: z.string().max(8192), scale: z.number().finite().min(0.25).max(5) }),
  interactive: z.boolean(),
})

const stageSceneOverlaySchema = z.strictObject({
  version: z.literal(1),
  id: nonEmptyIdSchema,
  effectId: nonEmptyIdSchema,
  name: z.string().max(128),
  enabled: z.boolean(),
  opacity: z.number().finite().min(0).max(1),
  blendMode: z.enum(stageSceneOverlayBlendModes),
  layer: z.enum(stageSceneOverlayLayers),
  media: z.strictObject({
    resourceId: nonEmptyIdSchema,
    variant: z.string().optional(),
    mimeType: z.string().optional(),
    animated: z.boolean().optional(),
    loopCount: z.number().int().positive().max(65_535).optional(),
  }).optional(),
  params: z.record(z.string(), z.union([z.string(), z.number().finite(), z.boolean(), z.null()])),
})

const stageSceneStateSchema = z.strictObject({
  background: stageImageRefSchema.nullable(),
  foreground: stageImageRefSchema.nullable(),
  surfaceVariants: z.partialRecord(z.enum(['background', 'foreground']), z.strictObject({
    slots: z.array(z.strictObject({ id: nonEmptyIdSchema, name: z.string().max(128), image: stageImageRefSchema.nullable() })),
    activeId: nonEmptyIdSchema.nullable(),
    transition: z.strictObject({ type: z.enum(['none', 'fade', 'slide', 'dissolve', 'zoom', 'blur']), durationMs: z.number().int().min(20).max(5000) }),
  })).optional(),
  surfaceEmbeds: z.strictObject({
    background: stageSurfaceEmbedSchema.nullable(),
    foreground: stageSurfaceEmbedSchema.nullable(),
  }).default({ background: null, foreground: null }),
  surfaceStyles: z.strictObject({
    background: stageSurfaceStyleSchema,
    foreground: stageSurfaceStyleSchema,
  }),
  backgroundColor: z.string().max(256),
  fieldWidth: z.number().finite().positive(),
  fieldHeight: z.number().finite().positive(),
  fieldObjectFit: z.enum(['fill', 'cover', 'contain']),
  displayGrid: z.boolean(),
  gridOnTop: z.boolean().default(false),
  gridSize: z.number().finite().positive(),
  alignWithGrid: z.boolean(),
  sceneObjects: z.record(z.string(), stageObjectSchema),
  transition: sceneTransitionSchema.extend({
    // Existing snapshots predate this opt-out and keep object morphs enabled.
    disableObjectMorph: z.boolean().default(false),
  }),
  switchAudio: stageAudioRefSchema.nullable(),
  musicSnapshot: stageMusicSnapshotSchema.nullable(),
  sceneOverlays: z.array(stageSceneOverlaySchema).default([]),
  serverState: z.record(z.string(), z.unknown()).optional(),
})

const sceneFolderSchema = z.strictObject({
  id: nonEmptyIdSchema,
  name: z.string().trim().min(1).max(128),
})

const stageSceneSchema = z.strictObject({
  id: nonEmptyIdSchema,
  name: z.string().max(512),
  switchText: z.string().max(10_000),
  order: z.number().finite(),
  folderId: nonEmptyIdSchema.optional(),
  locked: z.boolean(),
  published: z.boolean().default(false),
  state: stageSceneStateSchema,
})

const stageWorkspaceStateSchema = z.strictObject({
  activeSceneId: nonEmptyIdSchema,
  liveState: stageSceneStateSchema,
  scenes: z.record(z.string(), stageSceneSchema),
  sceneFolders: z.array(sceneFolderSchema).max(200).optional(),
  persistentObjects: z.record(z.string(), stageObjectSchema),
  camera: z.strictObject({
    x: z.number().finite(),
    y: z.number().finite(),
    zoom: z.number().finite().positive(),
  }),
  selectedObjectId: nonEmptyIdSchema.nullable(),
})

export const readyPayloadSchema = z.strictObject({
  endpoint: z.enum(['stage', 'chat']),
  supportedVersions: z.array(z.string().trim().min(1).max(32)).min(1).max(16),
  capabilities: z.array(capabilitySchema).max(256),
})

export const initializePayloadSchema = z.strictObject({
  selectedVersion: bridgeVersionSchema,
  worldId: nonEmptyIdSchema,
  channelId: nonEmptyIdSchema,
  userId: z.string().max(256),
  permissions: z.array(capabilitySchema).max(256),
  capabilities: z.array(capabilitySchema).max(256),
  initialContext: z.strictObject({
    activeSceneId: nonEmptyIdSchema.nullable().optional(),
    activeCharacterId: nonEmptyIdSchema.nullable().optional(),
  }),
})

export const permissionsUpdatedPayloadSchema = z.strictObject({
  permissions: z.array(capabilitySchema).max(256),
})

export const initializedPayloadSchema = z.strictObject({
  endpoint: z.enum(['stage', 'chat']),
  selectedVersion: bridgeVersionSchema,
  capabilities: z.array(capabilitySchema).max(256),
})

export const suspendPayloadSchema = z.strictObject({})

export const bridgeErrorResultSchema = z.strictObject({
  ok: z.literal(false),
  error: z.strictObject({
    code: z.string().trim().min(1).max(128),
    message: z.string().max(2048),
    details: z.unknown().optional(),
  }),
})

export const stageSceneReadPayloadSchema = z.strictObject({})
export const stageSceneReadResultSchema = z.union([
  z.strictObject({
    ok: z.literal(true),
    state: stageWorkspaceStateSchema,
  }),
  bridgeErrorResultSchema,
])

export const applyScenePayloadSchema = z.strictObject({
  sceneId: nonEmptyIdSchema,
  transition: z.union([sceneTransitionSchema, legacySceneTransitionSchema]).optional(),
})

export const applySceneResultSchema = z.union([
  z.strictObject({
    ok: z.literal(true),
    sceneId: nonEmptyIdSchema,
  }),
  bridgeErrorResultSchema,
])

export const sceneAppliedPayloadSchema = z.strictObject({
  sceneId: nonEmptyIdSchema,
  previousSceneId: nonEmptyIdSchema.nullable(),
  transition: z.union([sceneTransitionSchema, legacySceneTransitionSchema]).optional(),
})

export const audioPlaybackSnapshotReadPayloadSchema = z.strictObject({})
export const audioPlaybackSnapshotReadResultSchema = z.union([
  z.strictObject({ ok: z.literal(true), snapshot: stageMusicSnapshotSchema.nullable() }),
  bridgeErrorResultSchema,
])
export const audioPlaybackSnapshotApplyPayloadSchema = z.strictObject({
  sceneId: nonEmptyIdSchema,
  sceneName: z.string().max(512),
  snapshot: stageMusicSnapshotSchema,
})
export const audioPlaybackSnapshotApplyResultSchema = z.union([
  z.strictObject({ ok: z.literal(true) }),
  bridgeErrorResultSchema,
])

export const chatClueOptionsReadPayloadSchema = z.strictObject({})
export const chatClueOptionsReadResultSchema = z.union([
  z.strictObject({
    ok: z.literal(true),
    clues: z.array(z.strictObject({
      id: nonEmptyIdSchema,
      title: z.string().max(512),
      kind: z.string().max(32),
      status: z.string().max(32),
      publishSeq: z.number().int().nonnegative(),
      sharedFolderId: nonEmptyIdSchema.optional(),
    })).max(1_000),
    roster: z.array(z.strictObject({
      userId: nonEmptyIdSchema,
      username: z.string().max(256),
      nickname: z.string().max(256),
      avatar: z.string().max(8_192),
      role: z.string().max(32),
    })).max(1_000),
  }),
  bridgeErrorResultSchema,
])
export const chatClueAccessReadPayloadSchema = z.strictObject({ clueId: z.string().trim().min(1).max(128) })
export const chatClueAccessReadResultSchema = z.union([
  z.strictObject({
    ok: z.literal(true),
    items: z.array(z.strictObject({
      userId: nonEmptyIdSchema,
      accessOverride: z.enum(['inherit', 'none', 'view', 'edit']),
      effectiveAccess: z.enum(['none', 'view', 'edit']),
    })).max(1_000),
  }),
  bridgeErrorResultSchema,
])

export const stageActionTriggeredPayloadSchema = z.strictObject({
  objectId: nonEmptyIdSchema,
  actionId: nonEmptyIdSchema,
  stepId: nonEmptyIdSchema.optional(),
  direct: z.literal(true).optional(),
  embedEvent: z.strictObject({
    eventId: nonEmptyIdSchema,
    formId: nonEmptyIdSchema,
    topic: z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$/),
  }).optional(),
  action: stageActionSchema,
  execution: z.strictObject({
    id: nonEmptyIdSchema,
    mode: z.enum(['parallel', 'sequential']),
    index: z.number().int().min(0).max(31),
    total: z.number().int().min(1).max(32),
  }).refine((value) => value.index < value.total, {
    message: 'execution index must be within total',
  }).optional(),
  pointer: z.strictObject({
    x: z.number().finite(),
    y: z.number().finite(),
  }).optional(),
})

// Only identifiers cross the bridge; the host re-reads the saved sequence.
export const stageSequenceTriggeredPayloadSchema = z.strictObject({
  sequenceId: nonEmptyIdSchema,
  triggerId: nonEmptyIdSchema,
  executionId: nonEmptyIdSchema,
})

export const chatMessageSendPayloadSchema = z.strictObject({
  content: z.string().min(1).max(10_000),
  channelId: nonEmptyIdSchema.optional(),
  characterId: nonEmptyIdSchema.optional(),
  preserveComposer: z.boolean().optional(),
})

export const chatMessageSendResultSchema = z.union([
  z.strictObject({
    ok: z.literal(true),
    messageId: nonEmptyIdSchema,
  }),
  bridgeErrorResultSchema,
])

export const chatComposerInsertPayloadSchema = z.strictObject({
  content: z.string().min(1).max(10_000),
})

export const chatComposerInsertResultSchema = z.union([
  z.strictObject({ ok: z.literal(true) }),
  bridgeErrorResultSchema,
])

const theaterDialogueActorAppearanceSchema = z.strictObject({
  displayName: z.string().max(512),
  color: z.string().max(256),
  avatar: stageImageRefSchema.nullable(),
  decorations: z.array(characterDecorationSchema).max(64),
  theaterPresentation: theaterPresentationSchema.nullable(),
  extensions: z.record(z.string(), z.unknown()),
})

export const theaterDialogueMessagePayloadSchema = z.strictObject({
  sourceChannelId: nonEmptyIdSchema.optional(),
  messageId: nonEmptyIdSchema,
  createdAt: z.number().int().nonnegative(),
  displayOrder: z.number().finite().optional(),
  icMode: z.enum(['ic', 'ooc']),
  isWhisper: z.boolean(),
  isArchived: z.boolean(),
  isDeleted: z.boolean(),
  contentText: z.string().max(200_000),
  contentRichText: z.string().max(200_000).optional(),
  hasPerformanceContent: z.boolean().optional(),
  actor: z.strictObject({
    userId: nonEmptyIdSchema.nullable(),
    identityId: nonEmptyIdSchema.nullable(),
    sharedIdentityId: nonEmptyIdSchema.nullable().optional(),
    variantId: nonEmptyIdSchema.nullable(),
    displayName: z.string().max(512),
    color: z.string().max(256),
    appearance: theaterDialogueActorAppearanceSchema,
  }),
})

export const theaterDialogueMessageRemovedPayloadSchema = z.strictObject({
  messageId: nonEmptyIdSchema,
})

export const chatCharacterReadPayloadSchema = z.strictObject({})
export const chatCharacterReadResultSchema = z.union([
  z.strictObject({
    ok: z.literal(true),
    snapshot: chatCharactersSnapshotPayloadSchema,
  }),
  bridgeErrorResultSchema,
])

export const selectCharacterPayloadSchema = z.strictObject({
  identityId: nonEmptyIdSchema,
})

export const selectCharacterVariantPayloadSchema = z.strictObject({
  identityId: nonEmptyIdSchema,
  variantId: nonEmptyIdSchema.nullable(),
})

export const openCharacterCardPayloadSchema = z.strictObject({
  identityId: nonEmptyIdSchema,
})

export const selectCharacterResultSchema = z.union([
  z.strictObject({
    ok: z.literal(true),
    snapshot: chatCharactersSnapshotPayloadSchema,
  }),
  bridgeErrorResultSchema,
])

export const openCharacterCardResultSchema = z.union([
  z.strictObject({ ok: z.literal(true) }),
  bridgeErrorResultSchema,
])

export const characterSelectedPayloadSchema = z.strictObject({
  ...chatCharactersSnapshotPayloadShape,
  identityId: nonEmptyIdSchema,
}).superRefine(validateCharacterSnapshot)

export const characterAppearanceUpdatedPayloadSchema = z.strictObject({
  ...chatCharactersSnapshotPayloadShape,
  identityId: nonEmptyIdSchema.nullable(),
}).superRefine(validateCharacterSnapshot)

export const characterVariantSelectedPayloadSchema = z.strictObject({
  ...chatCharactersSnapshotPayloadShape,
  identityId: nonEmptyIdSchema,
  variantId: nonEmptyIdSchema.nullable(),
}).superRefine(validateCharacterSnapshot)

const payloadSchemas = new Map<string, z.ZodType>([
  ['system:system.ready', readyPayloadSchema],
  ['system:system.initialize', initializePayloadSchema],
  ['system:system.permissions.updated', permissionsUpdatedPayloadSchema],
  ['system:system.initialized', initializedPayloadSchema],
  ['system:system.suspend', suspendPayloadSchema],
  ['command:stage.scene.read', stageSceneReadPayloadSchema],
  ['result:stage.scene.read.result', stageSceneReadResultSchema],
  ['command:stage.scene.apply', applyScenePayloadSchema],
  ['result:stage.scene.apply.result', applySceneResultSchema],
  ['event:stage.scene.applied', sceneAppliedPayloadSchema],
  ['command:chat.audio.playback.snapshot.read', audioPlaybackSnapshotReadPayloadSchema],
  ['result:chat.audio.playback.snapshot.read.result', audioPlaybackSnapshotReadResultSchema],
  ['command:chat.audio.playback.snapshot.apply', audioPlaybackSnapshotApplyPayloadSchema],
  ['result:chat.audio.playback.snapshot.apply.result', audioPlaybackSnapshotApplyResultSchema],
  ['command:chat.clue.options.read', chatClueOptionsReadPayloadSchema],
  ['result:chat.clue.options.read.result', chatClueOptionsReadResultSchema],
  ['command:chat.clue.access.read', chatClueAccessReadPayloadSchema],
  ['result:chat.clue.access.read.result', chatClueAccessReadResultSchema],
  ['event:stage.action.triggered', stageActionTriggeredPayloadSchema],
  ['event:stage.sequence.triggered', stageSequenceTriggeredPayloadSchema],
  ['command:chat.message.send', chatMessageSendPayloadSchema],
  ['result:chat.message.send.result', chatMessageSendResultSchema],
  ['command:chat.composer.insert', chatComposerInsertPayloadSchema],
  ['result:chat.composer.insert.result', chatComposerInsertResultSchema],
  ['command:chat.character.read', chatCharacterReadPayloadSchema],
  ['result:chat.character.read.result', chatCharacterReadResultSchema],
  ['command:chat.character.select', selectCharacterPayloadSchema],
  ['result:chat.character.select.result', selectCharacterResultSchema],
  ['command:chat.character.variant.select', selectCharacterVariantPayloadSchema],
  ['result:chat.character.variant.select.result', selectCharacterResultSchema],
  ['command:chat.character.card.open', openCharacterCardPayloadSchema],
  ['result:chat.character.card.open.result', openCharacterCardResultSchema],
  ['event:chat.character.updated', chatCharactersSnapshotPayloadSchema],
  ['event:chat.character.selected', characterSelectedPayloadSchema],
  ['event:chat.character.appearance.updated', characterAppearanceUpdatedPayloadSchema],
  ['event:chat.character.variant.selected', characterVariantSelectedPayloadSchema],
  ['event:chat.message.created', theaterDialogueMessagePayloadSchema],
  ['event:chat.message.updated', theaterDialogueMessagePayloadSchema],
  ['event:chat.message.removed', theaterDialogueMessageRemovedPayloadSchema],
])

export type BridgeEndpoint = z.infer<typeof bridgeEndpointSchema>
export type BridgeKind = z.infer<typeof bridgeKindSchema>
export type ReadyPayload = z.infer<typeof readyPayloadSchema>
export type InitializePayload = z.infer<typeof initializePayloadSchema>
export type PermissionsUpdatedPayload = z.infer<typeof permissionsUpdatedPayloadSchema>
export type InitializedPayload = z.infer<typeof initializedPayloadSchema>
export type SuspendPayload = z.infer<typeof suspendPayloadSchema>
export type BridgeErrorResult = z.infer<typeof bridgeErrorResultSchema>
export type StageSceneReadResult = z.infer<typeof stageSceneReadResultSchema>
export type ApplyScenePayload = z.infer<typeof applyScenePayloadSchema>
export type ApplySceneResult = z.infer<typeof applySceneResultSchema>
export type SceneAppliedPayload = z.infer<typeof sceneAppliedPayloadSchema>
export type StageMusicSnapshotPayload = z.infer<typeof stageMusicSnapshotSchema>
export type AudioPlaybackSnapshotReadResult = z.infer<typeof audioPlaybackSnapshotReadResultSchema>
export type AudioPlaybackSnapshotApplyPayload = z.infer<typeof audioPlaybackSnapshotApplyPayloadSchema>
export type AudioPlaybackSnapshotApplyResult = z.infer<typeof audioPlaybackSnapshotApplyResultSchema>
export type ChatClueOptionsReadResult = z.infer<typeof chatClueOptionsReadResultSchema>
export type ChatClueAccessReadResult = z.infer<typeof chatClueAccessReadResultSchema>
export type StageAction = z.infer<typeof stageActionSchema>
export type StageActionTriggeredPayload = z.infer<typeof stageActionTriggeredPayloadSchema>
export type StageSequenceTriggeredPayload = z.infer<typeof stageSequenceTriggeredPayloadSchema>
export type ChatMessageSendPayload = z.infer<typeof chatMessageSendPayloadSchema>
export type ChatMessageSendResult = z.infer<typeof chatMessageSendResultSchema>
export type ChatComposerInsertPayload = z.infer<typeof chatComposerInsertPayloadSchema>
export type ChatComposerInsertResult = z.infer<typeof chatComposerInsertResultSchema>
export type TheaterDialogueMessagePayload = z.infer<typeof theaterDialogueMessagePayloadSchema>
export type TheaterDialogueMessageRemovedPayload = z.infer<typeof theaterDialogueMessageRemovedPayloadSchema>
export type CharacterAppearance = z.infer<typeof characterAppearanceSchema>
export type ChatCharacterVariant = z.infer<typeof chatCharacterVariantSchema>
export type ChatCharacterSnapshot = z.infer<typeof chatCharacterSnapshotSchema>
export type ChatCharactersSnapshotPayload = z.infer<typeof chatCharactersSnapshotPayloadSchema>
export type ChatCharacterReadResult = z.infer<typeof chatCharacterReadResultSchema>
export type SelectCharacterPayload = z.infer<typeof selectCharacterPayloadSchema>
export type SelectCharacterVariantPayload = z.infer<typeof selectCharacterVariantPayloadSchema>
export type SelectCharacterResult = z.infer<typeof selectCharacterResultSchema>
export type OpenCharacterCardPayload = z.infer<typeof openCharacterCardPayloadSchema>
export type OpenCharacterCardResult = z.infer<typeof openCharacterCardResultSchema>
export type CharacterSelectedPayload = z.infer<typeof characterSelectedPayloadSchema>
export type CharacterAppearanceUpdatedPayload = z.infer<typeof characterAppearanceUpdatedPayloadSchema>
export type CharacterVariantSelectedPayload = z.infer<typeof characterVariantSelectedPayloadSchema>

export const isNewerCharacterSnapshot = (
  candidate: Pick<ChatCharactersSnapshotPayload, 'revision' | 'updatedAt'>,
  current: Pick<ChatCharactersSnapshotPayload, 'revision' | 'updatedAt'>,
) => candidate.updatedAt > current.updatedAt
  || (candidate.updatedAt === current.updatedAt && candidate.revision > current.revision)

export interface TheaterBridgeMessage<T = unknown> {
  protocol: typeof THEATER_BRIDGE_PROTOCOL
  version: TheaterBridgeVersion
  id: string
  correlationId?: string
  kind: BridgeKind
  source: BridgeEndpoint
  target: BridgeEndpoint
  worldId: string
  channelId: string
  sessionId: string
  timestamp: number
  name: string
  payload: T
}

export interface TheaterBridgeContext {
  worldId: string
  channelId: string
  sessionId: string
}

export const parseTheaterBridgeMessage = (input: unknown): TheaterBridgeMessage => {
  const message = bridgeMessageEnvelopeSchema.parse(input) as TheaterBridgeMessage
  const payloadSchema = payloadSchemas.get(`${message.kind}:${message.name}`)
  if (!payloadSchema) {
    throw new Error(`Unsupported theater bridge message: ${message.kind}:${message.name}`)
  }
  return {
    ...message,
    payload: payloadSchema.parse(message.payload),
  }
}

// Project only known workspace fields after validation, never similarly named user content.
export const projectTheaterBridgeMessage = (
  input: TheaterBridgeMessage,
  version: TheaterBridgeVersion,
): TheaterBridgeMessage => {
  const message = parseTheaterBridgeMessage({ ...input, version })
  if (version !== '1.0' || message.name !== 'stage.scene.read.result') return message
  const result = stageSceneReadResultSchema.parse(message.payload)
  if (!result.ok) return message
  const states = [result.state.liveState, ...Object.values(result.state.scenes).map(scene => scene.state)]
  for (const state of states) Reflect.deleteProperty(state.transition, 'disableObjectMorph')
  const collections = [result.state.persistentObjects, ...states.map(state => state.sceneObjects)]
  for (const objects of collections) {
    for (const object of Object.values(objects)) {
      Reflect.deleteProperty(object, 'coordinateSpace')
      Reflect.deleteProperty(object, 'viewportX')
      Reflect.deleteProperty(object, 'viewportY')
    }
  }
  return { ...message, payload: result }
}

export const createTheaterBridgeId = (prefix = 'msg') => {
  const value = typeof crypto !== 'undefined' && crypto.randomUUID
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(16).slice(2)}`
  return `${prefix}_${value}`
}

export const createTheaterBridgeMessage = <T>(
  context: TheaterBridgeContext,
  fields: Pick<TheaterBridgeMessage<T>, 'kind' | 'source' | 'target' | 'name' | 'payload'>
    & Partial<Pick<TheaterBridgeMessage<T>, 'id' | 'correlationId'>>,
): TheaterBridgeMessage<T> => ({
  protocol: THEATER_BRIDGE_PROTOCOL,
  version: THEATER_BRIDGE_VERSION,
  id: fields.id || createTheaterBridgeId(),
  correlationId: fields.correlationId,
  kind: fields.kind,
  source: fields.source,
  target: fields.target,
  worldId: context.worldId,
  channelId: context.channelId,
  sessionId: context.sessionId,
  timestamp: Date.now(),
  name: fields.name,
  payload: fields.payload,
})
