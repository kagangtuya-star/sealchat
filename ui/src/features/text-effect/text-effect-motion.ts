import type { TextEffectEnter, TextEffectExit } from './text-effect-config'

// Entrances and exits of the whole text. Each runs on its own element, so they never
// compete with placement, the continuous motion or the per-character effects.
// Distances use the frame size, so a small caption and a full screen title both read well.

interface TextEffectPhase { frames: Keyframe[], easing: string }

const out = 'cubic-bezier(.16, 1, .3, 1)'
const into = 'cubic-bezier(.7, 0, .84, 0)'
const smooth = 'cubic-bezier(.4, 0, .2, 1)'
// Clip insets stay outside the box at rest, otherwise they would cut glows and shadows.
const open = 'inset(-40% -40% -40% -40%)'

const enter: Record<Exclude<TextEffectEnter, 'none'>, TextEffectPhase> = {
  fade: { easing: 'ease-out', frames: [{ opacity: 0 }, { opacity: 1 }] },
  rise: { easing: out, frames: [{ opacity: 0, transform: 'translateY(90px)' }, { opacity: 1, transform: 'none' }] },
  sink: { easing: out, frames: [{ opacity: 0, transform: 'translateY(-90px)' }, { opacity: 1, transform: 'none' }] },
  'slide-left': { easing: out, frames: [{ opacity: 0, transform: 'translateX(320px)' }, { opacity: 1, transform: 'none' }] },
  'slide-right': { easing: out, frames: [{ opacity: 0, transform: 'translateX(-320px)' }, { opacity: 1, transform: 'none' }] },
  zoom: { easing: out, frames: [{ opacity: 0, transform: 'scale(.86)' }, { opacity: 1, transform: 'none' }] },
  elastic: { easing: 'linear', frames: [
    { offset: 0, opacity: 0, transform: 'scale(.3)', easing: 'cubic-bezier(.2, .7, .4, 1)' },
    { offset: 0.42, opacity: 1, transform: 'scale(1.13)', easing: 'ease-in-out' },
    { offset: 0.64, transform: 'scale(.95)', easing: 'ease-in-out' },
    { offset: 0.82, transform: 'scale(1.025)', easing: 'ease-in-out' },
    { offset: 1, opacity: 1, transform: 'none' },
  ] },
  blur: { easing: 'cubic-bezier(.2, .6, .3, 1)', frames: [
    { opacity: 0, filter: 'blur(28px)', transform: 'scale(1.06)' },
    { offset: 0.55, opacity: 0.85 },
    { opacity: 1, filter: 'blur(0px)', transform: 'none' },
  ] },
  'wipe-x': { easing: smooth, frames: [
    { clipPath: 'inset(-40% 100% -40% -40%)', transform: 'translateX(-24px)' },
    { clipPath: open, transform: 'none' },
  ] },
  'wipe-y': { easing: smooth, frames: [
    { clipPath: 'inset(50% -40% 50% -40%)', opacity: 0.4 }, { clipPath: open, opacity: 1 },
  ] },
  impact: { easing: 'linear', frames: [
    { offset: 0, opacity: 0, transform: 'scale(3.2)', filter: 'blur(14px)', easing: 'cubic-bezier(.55, 0, 1, .45)' },
    { offset: 0.38, opacity: 1, transform: 'scale(.92)', filter: 'blur(0px)', easing: 'ease-out' },
    { offset: 0.5, transform: 'translate(-14px, 8px) scale(1.03)' },
    { offset: 0.6, transform: 'translate(11px, -7px) scale(1.01)' },
    { offset: 0.72, transform: 'translate(-7px, 4px)' },
    { offset: 0.85, transform: 'translate(3px, -2px)' },
    { offset: 1, opacity: 1, transform: 'none', filter: 'blur(0px)' },
  ] },
  slam: { easing: 'linear', frames: [
    { offset: 0, opacity: 0, transform: 'translateY(-520px) scaleY(1.25)', easing: 'cubic-bezier(.6, 0, 1, .6)' },
    { offset: 0.45, opacity: 1, transform: 'translateY(0) scale(1.08, .78)', easing: 'cubic-bezier(.2, .7, .4, 1)' },
    { offset: 0.66, transform: 'translateY(-26px) scale(.985, 1.03)', easing: 'ease-in' },
    { offset: 0.84, transform: 'translateY(0) scale(1.015, .97)', easing: 'ease-out' },
    { offset: 1, opacity: 1, transform: 'none' },
  ] },
  push: { easing: 'cubic-bezier(.05, .8, .15, 1)', frames: [
    { opacity: 0, transform: 'perspective(900px) translateZ(-1600px)' },
    { offset: 0.3, opacity: 1 },
    { opacity: 1, transform: 'perspective(900px) translateZ(0)' },
  ] },
  glitch: { easing: 'steps(1, end)', frames: [
    { offset: 0, opacity: 0, transform: 'translateX(-46px) skewX(-16deg)', clipPath: 'inset(12% -40% 62% -40%)' },
    { offset: 0.1, opacity: 1, transform: 'translateX(32px) skewX(9deg)', clipPath: 'inset(58% -40% 8% -40%)', filter: 'hue-rotate(70deg) contrast(1.4)' },
    { offset: 0.22, opacity: 0.25, transform: 'translateX(-18px)', clipPath: 'inset(-40% -40% 44% -40%)' },
    { offset: 0.34, opacity: 1, transform: 'translate(14px, -5px) skewX(-6deg)', clipPath: 'inset(30% -40% -40% -40%)', filter: 'hue-rotate(-60deg)' },
    { offset: 0.48, opacity: 0.6, transform: 'translateX(-9px)', clipPath: open, filter: 'none' },
    { offset: 0.6, opacity: 1, transform: 'translateX(22px) skewX(12deg)', clipPath: 'inset(-40% -40% 70% -40%)' },
    { offset: 0.7, opacity: 1, transform: 'none', clipPath: open },
    { offset: 0.82, opacity: 0.5, transform: 'translateX(-5px)', clipPath: open },
    { offset: 0.9, opacity: 1, transform: 'none', clipPath: open, filter: 'none' },
    { offset: 1, opacity: 1, transform: 'none', clipPath: open, filter: 'none' },
  ] },
}

const exit: Record<Exclude<TextEffectExit, 'none'>, TextEffectPhase> = {
  fade: { easing: 'ease-in', frames: [{ opacity: 1 }, { opacity: 0 }] },
  rise: { easing: into, frames: [{ opacity: 1, transform: 'none' }, { opacity: 0, transform: 'translateY(-90px)' }] },
  sink: { easing: into, frames: [{ opacity: 1, transform: 'none' }, { opacity: 0, transform: 'translateY(90px)' }] },
  'slide-left': { easing: into, frames: [{ opacity: 1, transform: 'none' }, { opacity: 0, transform: 'translateX(-320px)' }] },
  'slide-right': { easing: into, frames: [{ opacity: 1, transform: 'none' }, { opacity: 0, transform: 'translateX(320px)' }] },
  zoom: { easing: into, frames: [{ opacity: 1, transform: 'none' }, { opacity: 0, transform: 'scale(1.3)' }] },
  shrink: { easing: into, frames: [{ opacity: 1, transform: 'none' }, { opacity: 0, transform: 'scale(.7)' }] },
  blur: { easing: 'ease-in', frames: [
    { opacity: 1, filter: 'blur(0px)', transform: 'none' },
    { offset: 0.5, opacity: 0.8 },
    { opacity: 0, filter: 'blur(30px)', transform: 'scale(1.05)' },
  ] },
  'wipe-x': { easing: smooth, frames: [{ clipPath: open }, { clipPath: 'inset(-40% -40% -40% 100%)' }] },
  'wipe-y': { easing: smooth, frames: [{ clipPath: open, opacity: 1 }, { clipPath: 'inset(50% -40% 50% -40%)', opacity: 0.4 }] },
  push: { easing: into, frames: [
    { opacity: 1, transform: 'perspective(900px) translateZ(0)' },
    { offset: 0.6, opacity: 0.9 },
    { opacity: 0, transform: 'perspective(900px) translateZ(620px)' },
  ] },
  glitch: { easing: 'steps(1, end)', frames: [
    { offset: 0, opacity: 1, transform: 'none', clipPath: open, filter: 'none' },
    { offset: 0.15, opacity: 0.7, transform: 'translateX(-20px) skewX(-8deg)', clipPath: 'inset(30% -40% -40% -40%)', filter: 'hue-rotate(70deg)' },
    { offset: 0.3, opacity: 1, transform: 'translateX(26px)', clipPath: 'inset(-40% -40% 52% -40%)' },
    { offset: 0.45, opacity: 0.3, transform: 'translateX(-9px)', clipPath: open, filter: 'none' },
    { offset: 0.58, opacity: 0.9, transform: 'translate(34px, 6px) skewX(14deg)', clipPath: 'inset(62% -40% 6% -40%)' },
    { offset: 0.76, opacity: 0.5, transform: 'translateX(-40px)', clipPath: 'inset(8% -40% 76% -40%)' },
    { offset: 0.9, opacity: 0, transform: 'none' },
    { offset: 1, opacity: 0, transform: 'none' },
  ] },
  afterimage: { easing: 'cubic-bezier(.4, 0, .7, .6)', frames: [
    { opacity: 1, transform: 'none', filter: 'drop-shadow(0 0 0 rgba(255,255,255,0)) drop-shadow(0 0 0 rgba(255,255,255,0)) blur(0px)' },
    { offset: 0.45, opacity: 0.7, transform: 'translateX(10px)', filter: 'drop-shadow(-26px 0 2px rgba(255,255,255,.4)) drop-shadow(-46px 0 5px rgba(255,255,255,.22)) blur(1px)' },
    { opacity: 0, transform: 'translateX(46px) skewX(-5deg)', filter: 'drop-shadow(-90px 0 10px rgba(255,255,255,.16)) drop-shadow(-130px 0 18px rgba(255,255,255,.08)) blur(10px)' },
  ] },
}

const reducedPhase = { enter: enter.fade, exit: exit.fade }

/** Starts one phase at `delay` relative to now; a negative delay resumes it part-way. */
export const animateTextEffectPhase = (
  el: HTMLElement, phase: 'enter' | 'exit', effect: TextEffectEnter | TextEffectExit,
  duration: number, delay: number, reduced = false,
) => {
  if (effect === 'none' || duration <= 0) return null
  const spec = reduced ? reducedPhase[phase]
    : phase === 'enter' ? enter[effect as keyof typeof enter] : exit[effect as keyof typeof exit]
  // An exit only takes effect once it starts, so its first frame never touches the resting text.
  return el.animate(spec.frames, { duration, delay, easing: spec.easing, fill: phase === 'enter' ? 'both' : 'forwards' })
}

export const textEffectEnterLabels: Record<TextEffectEnter, string> = {
  none: '无', fade: '淡入', rise: '上浮', sink: '下沉', 'slide-left': '向左滑入', 'slide-right': '向右滑入',
  zoom: '缓慢放大', elastic: '弹性缩放', blur: '模糊凝聚', 'wipe-x': '横向揭幕', 'wipe-y': '纵向揭幕',
  impact: '冲击', slam: '砸落', push: '快速推进', glitch: '故障显现',
}
export const textEffectExitLabels: Record<TextEffectExit, string> = {
  none: '无', fade: '淡出', rise: '上浮', sink: '下沉', 'slide-left': '向左滑出', 'slide-right': '向右滑出',
  zoom: '放大消散', shrink: '缩小退场', blur: '模糊消散', 'wipe-x': '横向收幕', 'wipe-y': '纵向收幕',
  push: '迎面推出', glitch: '故障消失', afterimage: '残影消散',
}
