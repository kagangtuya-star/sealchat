/** 触屏没有预先悬停；浏览器已选定外圈为目标，单纯隐藏外圈不会重新命中这次按下。 */
export const passBleedPointerDown = (root: HTMLElement, event: PointerEvent) => {
  event.stopPropagation()
  // 多个外圈重叠时一次穿过它们及其渲染层，避免外圈互相转发同一次按下。
  const skipped = new Set<Element>()
  const target = root.ownerDocument.elementsFromPoint(event.clientX, event.clientY).find(element => {
    if (root.contains(element)) return false
    const viewport = element.closest('.web-presentation-viewport')
    if (!viewport) return true
    if (element.classList.contains('web-presentation-viewport__ring')) skipped.add(viewport)
    return !skipped.has(viewport)
  })
  // 不穿过其它 iframe 的文档边界，也不合成 click 或用户激活。
  if (!target || target.tagName === 'IFRAME') return
  if (event.pointerType !== 'mouse') {
    // 触摸的隐式捕获原本属于即将移除的外圈。先转交，允许目标监听器再次接管。
    try {
      target.setPointerCapture(event.pointerId)
    } catch {
      // 指针已取消或目标已卸载，不能开启没有结束事件的拖动。
      return
    }
  }
  if (!target.dispatchEvent(new PointerEvent('pointerdown', event))) event.preventDefault()
}
