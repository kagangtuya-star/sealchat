import {
  EMBED_VIEWPORT_STATE,
  EMBED_VIEWPORT_SUBSCRIBE,
  parseEmbedViewportState,
  type EmbedViewportInsets,
} from '@channel-sdk/viewport'

export interface WebViewportState {
  insets: EmbedViewportInsets
  bleed: number
  transparent: boolean
  interactive: boolean
}

/**
 * 向所承载的 iframe 提供视口信息。只传布局数字，不涉及会话、capability 或资源，
 * 因此不要求 bridge policy；但只回应自己 iframe 发出的订阅，绝不向其它窗口广播。
 */
export const createWebViewportHost = (options: {
  getFrame: () => HTMLIFrameElement | null
  getState: () => WebViewportState
}) => {
  let subscriber: { source: MessageEventSource; origin: string } | null = null
  let sent = ''

  const send = (force = false) => {
    const frameWindow = options.getFrame()?.contentWindow
    if (!subscriber || !frameWindow || subscriber.source !== frameWindow) return
    const message = { type: EMBED_VIEWPORT_STATE, version: 1, ...options.getState() }
    const signature = JSON.stringify(message)
    if (!force && signature === sent) return
    sent = signature
    frameWindow.postMessage(message, subscriber.origin === 'null' ? '*' : subscriber.origin)
  }

  const handleMessage = (event: MessageEvent) => {
    const data = event.data
    if (!data || data.type !== EMBED_VIEWPORT_SUBSCRIBE || data.version !== 1) return
    const frameWindow = options.getFrame()?.contentWindow
    if (!event.source || event.source !== frameWindow) return
    subscriber = { source: event.source, origin: event.origin }
    send(true)
  }

  window.addEventListener('message', handleMessage)
  return {
    update: () => send(),
    stop: () => {
      window.removeEventListener('message', handleMessage)
      subscriber = null
    },
  }
}

/** 内部窗口自身也是被承载的页面：读取上层宿主的视口信息，再转交给内层网页。 */
export const subscribeParentViewport = (onState: (state: WebViewportState) => void) => {
  if (typeof window === 'undefined' || window.parent === window) return () => undefined
  const handleMessage = (event: MessageEvent) => {
    if (event.source !== window.parent) return
    const state = parseEmbedViewportState(event.data)
    if (state) onState({ insets: state.insets, bleed: state.bleed, transparent: state.transparent, interactive: state.interactive })
  }
  window.addEventListener('message', handleMessage)
  window.parent.postMessage({ type: EMBED_VIEWPORT_SUBSCRIBE, version: 1 }, '*')
  return () => window.removeEventListener('message', handleMessage)
}

/**
 * srcdoc 嵌入没有外部脚本也能使用 --sc-safe-*。只在源码引用这些变量时注入，
 * 因此旧嵌入的文档内容保持原样。
 */
export const srcdocViewportBootstrap = (source: string) => {
  if (!source.includes('--sc-safe-')) return ''
  return `<script>(function(){var f={left:0,top:0,right:0,bottom:0};`
    + `function a(){var w=innerWidth,h=innerHeight,r=function(v){return Math.round(v*100)/100+'px'},s=document.documentElement.style;`
    + `s.setProperty('--sc-safe-left',r(w*f.left));s.setProperty('--sc-safe-top',r(h*f.top));`
    + `s.setProperty('--sc-safe-width',r(w*(1-f.left-f.right)));s.setProperty('--sc-safe-height',r(h*(1-f.top-f.bottom)))}`
    + `addEventListener('message',function(e){var d=e.data;if(e.source!==parent||!d||d.type!=='${EMBED_VIEWPORT_STATE}'||d.version!==1||!d.insets)return;`
    + `['left','top','right','bottom'].forEach(function(k){var v=+d.insets[k];f[k]=v>0&&v<0.5?v:0});a()});`
    + `addEventListener('resize',a);a();parent.postMessage({type:'${EMBED_VIEWPORT_SUBSCRIBE}',version:1},'*')})();<\/script>`
}
