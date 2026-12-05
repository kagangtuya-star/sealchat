/*!
 * Chinese-mode normalization adapted from PDFCopy:
 * https://github.com/pdfcopy/pdfcopy.github.io/blob/master/index.html
 *
 * MIT License
 * Copyright (c) 2018
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

/** PDFCopy 中文模式：转换全角字母、数字并移除所有空白，标点留给后续处理。 */
export const normalizePdfCopiedText = (text: string): string => text
  .replace(/[０-９Ａ-Ｚａ-ｚ]/g, char => String.fromCharCode(char.charCodeAt(0) - 0xFEE0))
  .replace(/\s/g, '')

interface PdfPasteContext {
  before: string
  after: string
  isCommandLike: (content: string) => boolean
  shortcutTriggers: readonly string[]
}

// 保守跳过带代码或序列化消息标记的草稿，避免删除有语法意义的空白。
const STRUCTURED_CONTENT = /`|^\s*~{3,}|<at\b|\[\[(?:图片|IMG|IMAGE|ATTACHMENT|EMOJI):/imu

/** 仅清理本次粘贴内容；使用替换选区后的完整草稿判断命令与结构保护。 */
export const normalizePdfPasteText = (text: string, context: PdfPasteContext): string => {
  const originalDraft = context.before + text + context.after
  if (STRUCTURED_CONTENT.test(originalDraft)) return text

  const normalized = normalizePdfCopiedText(text)
  const normalizedDraft = context.before + normalized + context.after
  const isProtected = (draft: string) => context.isCommandLike(draft)
    || context.shortcutTriggers.some(trigger => !!trigger && draft.trimStart().startsWith(trigger))

  return isProtected(originalDraft) || isProtected(normalizedDraft) ? text : normalized
}
