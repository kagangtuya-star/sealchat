// Template CSS is untrusted text. It is parsed into balanced rules and written back, so
// that every selector can only match inside an instance of the template and keyframes get
// private names. Anything that is not understood is left out and reported by name.

export interface ScopedTextEffectCss {
  css: string
  /** Parts that have no effect, for the editor. */
  ignored: string[]
}

export const textEffectClass = (kind: string, id: string) => `sc-fx-${kind}-${id}`

const MAX_DEPTH = 12
const isSpace = (char: string) => char === ' ' || char === '\n' || char === '\t' || char === '\r' || char === '\f'
const isName = (char: string | undefined) => char !== undefined && /[\w\-\u0080-\uffff]/.test(char)

const fail = (message: string): never => { throw new Error(message) }

/** Index just after the string that starts at `from`. */
const skipString = (text: string, from: number) => {
  const quote = text[from]
  for (let i = from + 1; i < text.length; i += 1) {
    if (text[i] === '\\') { i += 1; continue }
    if (text[i] === quote) return i + 1
    if (text[i] === '\n' || text[i] === '\r' || text[i] === '\f') break
  }
  return fail('CSS 字符串缺少结束引号')
}

/** An unquoted url() is a single token; browsers do not look for quotes or brackets inside. */
const skipUrl = (text: string, from: number) => {
  if ((text[from] !== 'u' && text[from] !== 'U') || isName(text[from - 1])) return from
  const match = /^url\(\s*(?!["'\s])/i.exec(text.slice(from, from + 64))
  if (!match) return from
  const end = text.indexOf(')', from)
  if (end < 0 || /["'(\\\s]/.test(text.slice(from + match[0].length, end).trim())) fail('CSS url() 格式不正确，请使用引号')
  return end + 1
}

const stripComments = (css: string) => {
  let result = ''
  for (let i = 0; i < css.length;) {
    if (css[i] === '"' || css[i] === "'") {
      const end = skipString(css, i)
      result += css.slice(i, end)
      i = end
    } else if (css[i] === '\\') {
      result += css.slice(i, i + 2)
      i += 2
    } else if (css.startsWith('/*', i)) {
      const end = css.indexOf('*/', i + 2)
      if (end < 0) fail('CSS 注释缺少结束标记')
      result += ' '
      i = end + 2
    } else {
      const end = skipUrl(css, i)
      if (end > i) { result += css.slice(i, end); i = end } else result += css[i++]
    }
  }
  return result
}

const closers: Record<string, string> = { '(': ')', '[': ']', '{': '}' }

/**
 * Walks top-level characters. Nested brackets, strings, escapes and urls are skipped as a
 * whole, exactly like CSS component values, so a stray bracket can never end a rule early.
 */
const scan = (text: string, from: number, stop: (char: string, index: number) => boolean) => {
  for (let i = from; i < text.length;) {
    const char = text[i]
    if (char === '\\') { i += 2; continue }
    if (char === '"' || char === "'") { i = skipString(text, i); continue }
    const url = skipUrl(text, i)
    if (url > i) { i = url; continue }
    if (stop(char, i)) return i
    if (closers[char]) { i = blockEnd(text, i); continue }
    i += 1
  }
  return text.length
}

/** Index just after the bracket that closes the one at `from`. */
const blockEnd = (text: string, from: number): number => {
  const end = scan(text, from + 1, (char) => char === closers[text[from]])
  return end < text.length ? end + 1 : fail('CSS 括号没有成对闭合')
}

type Item = { type: 'declaration', text: string } | { type: 'rule', prelude: string, body: string }

const parseItems = (text: string, declarations: boolean): Item[] => {
  const items: Item[] = []
  for (let i = 0; i < text.length;) {
    if (isSpace(text[i]) || text[i] === ';') { i += 1; continue }
    const custom = declarations && text.startsWith('--', i)
    const end = scan(text, i, (char) => char === ';' || (char === '{' && !custom) || (char === '}' && fail('CSS 括号没有成对闭合')))
    const prelude = text.slice(i, end).trim()
    if (text[end] !== '{') {
      if (declarations || prelude.startsWith('@')) items.push({ type: 'declaration', text: prelude })
      else fail(`CSS 规则缺少花括号：${prelude.slice(0, 40)}`)
      i = end + 1
      continue
    }
    const close = blockEnd(text, end)
    items.push({ type: 'rule', prelude, body: text.slice(end + 1, close - 1) })
    i = close
  }
  return items
}

const splitTop = (text: string, separator: string) => {
  const parts: string[] = []
  for (let i = 0; i <= text.length;) {
    const end = scan(text, i, (char) => char === separator)
    parts.push(text.slice(i, end))
    i = end + 1
  }
  return parts
}

const contractClass = /^\.(root|text|char)(?![\w\-\\\u0080-\uffff])/

/** Rewrites `.root`, `.text` and `.char`, wherever they appear in a selector. */
const renameClasses = (selector: string, scope: string) => {
  let result = ''
  for (let i = 0; i < selector.length;) {
    const char = selector[i]
    let end = i + 1
    if (char === '\\') end = i + 2
    else if (char === '"' || char === "'") end = skipString(selector, i)
    else if (char === '[') end = blockEnd(selector, i)
    else if (char === '.') {
      const match = contractClass.exec(selector.slice(i, i + 6))
      if (match) {
        // Doubled, so templates win over the plain class rules of the renderers.
        result += `.${scope}-${match[1]}`.repeat(2)
        i += match[0].length
        continue
      }
    }
    result += selector.slice(i, end)
    i = end
  }
  return result
}

const scopeSelector = (selector: string, scope: string) => splitTop(selector, ',').map((part) => {
  const complex = part.trim()
  if (!complex || complex.endsWith('\\')) fail('CSS 选择器不完整')
  // The last compound is the element that receives the styles; it must be inside the instance.
  let insert = -1
  scan(complex, 0, (char, index) => {
    if (isSpace(char) || char === '>' || char === '+' || char === '~' || char === '|') insert = -1
    else if (insert < 0 && char === ':' && /^::|^:(?:before|after|first-line|first-letter)(?![\w-])/i.test(complex.slice(index, index + 16))) insert = index
    return false
  })
  const at = insert < 0 ? complex.length : insert
  return `${renameClasses(complex.slice(0, at), scope)}:where(.${scope}-root, .${scope}-root *)${renameClasses(complex.slice(at), scope)}`
}).join(', ')

const keyframesRule = /^@(?:-webkit-)?keyframes\s+(?:"([^"\\]+)"|'([^'\\]+)'|([\w\-\u0080-\uffff]+))$/i
const groupRule = /^@(?:media|supports|container)\b/i

const collectKeyframes = (items: Item[], scope: string, names: Map<string, string>, declarations = false, depth = 0) => {
  if (depth > MAX_DEPTH) fail('CSS 嵌套过深')
  for (const item of items) {
    if (item.type !== 'rule') continue
    const match = keyframesRule.exec(item.prelude)
    if (match) {
      const name = match[1] ?? match[2] ?? match[3]
      if (!names.has(name)) names.set(name, `${scope}-k${names.size}`)
    } else if (!item.prelude.startsWith('@') || groupRule.test(item.prelude)) {
      const nested = declarations || !item.prelude.startsWith('@')
      collectKeyframes(parseItems(item.body, nested), scope, names, nested, depth + 1)
    }
  }
}

const renameAnimations = (value: string, names: Map<string, string>) => value.replace(
  /"([^"\\]*)"|'([^'\\]*)'|[\w\-\u0080-\uffff]+/g,
  (token, double?: string, single?: string) => names.get(double ?? single ?? token) ?? token,
)

export const scopeTextEffectCss = (source: string, scope: string): ScopedTextEffectCss => {
  // An escaped function name could hide a url(, which follows other bracket rules.
  if (/\\(?:[0-9a-f]{1,6}\s?|[^0-9a-f])[\w\-\u0080-\uffff]*\(/i.test(source)) fail('CSS 函数名不能包含转义')
  const ignored = new Set<string>()
  const names = new Map<string, string>()

  const declaration = (text: string) => {
    if (text.startsWith('@')) { ignored.add(text.split(/[\s(]/, 1)[0]); return '' }
    const colon = text.indexOf(':')
    const property = text.slice(0, colon).trim()
    const value = text.slice(colon + 1).trim()
    if (colon < 1 || !/^-{0,2}[a-z_\u0080-\uffff][\w\-\u0080-\uffff]*$/i.test(property)) { ignored.add(text.slice(0, 40)); return '' }
    // Text effects stay with their text; a fixed element would cover the page.
    if (/^position$/i.test(property) && !/^(?:static|relative|absolute)\s*(?:!\s*important)?$/i.test(value)) {
      ignored.add(`position: ${value.slice(0, 20)}`)
      return ''
    }
    return `${property}: ${/^(?:-webkit-)?animation(?:-name)?$/i.test(property) ? renameAnimations(value, names) : value};`
  }

  const write = (items: Item[], declarations: boolean): string => items.map((item) => {
    if (item.type === 'declaration') return declaration(item.text)
    const { prelude, body } = item
    const keyframes = keyframesRule.exec(prelude)
    if (keyframes && !declarations) {
      const frames = parseItems(body, false).map((frame) => {
        if (frame.type !== 'rule' || !/^(?:from|to|[\d.]+%)(?:\s*,\s*(?:from|to|[\d.]+%))*$/i.test(frame.prelude)) {
          return fail(`关键帧「${(keyframes[1] ?? keyframes[2] ?? keyframes[3])}」包含无效的时间点`)
        }
        return `${frame.prelude} { ${parseItems(frame.body, true).map((entry) => entry.type === 'declaration' ? declaration(entry.text) : '').join(' ')} }`
      })
      return `@keyframes ${names.get(keyframes[1] ?? keyframes[2] ?? keyframes[3])} { ${frames.join(' ')} }`
    }
    if (prelude.startsWith('@')) {
      if (groupRule.test(prelude)) return `${prelude} { ${write(parseItems(body, declarations), declarations)} }`
      ignored.add(prelude.split(/[\s({]/, 1)[0])
      return ''
    }
    return `${scopeSelector(prelude, scope)} { ${write(parseItems(body, true), true)} }`
  }).filter(Boolean).join('\n')

  const items = parseItems(stripComments(source.replace(/\0/g, '\ufffd')), false)
  collectKeyframes(items, scope, names)
  const css = write(items, false)
  return { css, ignored: [...ignored] }
}

/** Second opinion from the browser's own parser: every rule must carry the scope. */
export const isScopedStyleSheet = (rules: CSSRuleList, scope: string): boolean => Array.from(rules).every((rule) => {
  const { selectorText, name, cssRules } = rule as CSSStyleRule & CSSKeyframesRule
  if (typeof selectorText === 'string') return selectorText.includes(`.${scope}-root`)
  if (rule.cssText.startsWith('@keyframes')) return name.startsWith(`${scope}-k`)
  return /^@(?:media|supports|container)\b/.test(rule.cssText) && isScopedStyleSheet(cssRules, scope)
})
