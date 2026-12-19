import type { CanvasProgram } from '../canvas-types'
import { ashProgram } from './ash'
import { bubblesProgram } from './bubbles'
import { fireProgram } from './fire'
import { firefliesProgram } from './fireflies'
import { flashProgram } from './flash'
import { floatersProgram } from './floaters'
import { fogProgram } from './fog'
import { foliageProgram } from './foliage'
import { lightingProgram } from './lighting'
import { arcaneProgram } from './magic-arcane'
import { bloodProgram } from './magic-blood'
import { frostProgram } from './magic-frost'
import { holyProgram } from './magic-holy'
import { motesProgram } from './magic-motes'
import { natureProgram } from './magic-nature'
import { necroticProgram } from './magic-necrotic'
import { poisonProgram } from './magic-poison'
import { psychicProgram } from './magic-psychic'
import { voidProgram } from './magic-void'
import { precipitationProgram } from './precipitation'
import { pulseProgram } from './pulse'
import { sandstormProgram } from './sandstorm'
import { smokeProgram } from './smoke'
import { snowProgram } from './snow'

const programs: Record<string, CanvasProgram> = {
  precipitation: precipitationProgram,
  snow: snowProgram,
  fog: fogProgram,
  sandstorm: sandstormProgram,
  ash: ashProgram,
  floaters: floatersProgram,
  fire: fireProgram,
  fireflies: firefliesProgram,
  foliage: foliageProgram,
  bubbles: bubblesProgram,
  smoke: smokeProgram,
  'magic.arcane': arcaneProgram,
  'magic.holy': holyProgram,
  'magic.necrotic': necroticProgram,
  'magic.void': voidProgram,
  'magic.blood': bloodProgram,
  'magic.poison': poisonProgram,
  'magic.psychic': psychicProgram,
  'magic.frost': frostProgram,
  'magic.nature': natureProgram,
  'magic.motes': motesProgram,
  lighting: lightingProgram,
  flash: flashProgram,
  pulse: pulseProgram,
}

export const getCanvasProgram = (id: string): CanvasProgram | undefined => (
  Object.prototype.hasOwnProperty.call(programs, id) ? programs[id] : undefined
)
