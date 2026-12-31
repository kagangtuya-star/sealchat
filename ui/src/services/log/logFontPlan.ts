import type { PlatformFontAsset, PlatformFontSubsetManifest } from '../font/platformFontTypes';
import { singleFontFamily, uniquePlatformFontIds } from '../font/fontUtils';
import {
  inferPlatformFontFormat,
  isSafePlatformFontChunkName,
  isValidPlatformFontUnicodeRange,
  selectPlatformFontChunksForText,
  type PlatformFontChunk,
} from '../font/platformFontSubsetRuntime';
import type { FrameDocument } from './pagination/logFrameHost';

export const logPlatformFontId = (family: string): string => {
  const match = /^platform:([A-Za-z0-9_-]{1,100})$/.exec(family.trim());
  return match?.[1] || '';
};

/** 只探测具体字体名，不将通用族、复杂转义或字体资源别名作为 local() 输入。 */
export const logSystemFontCandidates = (stack: string): string[] => {
  const names: string[] = [];
  for (const part of stack.split(',')) {
    const name = singleFontFamily(part);
    if (!/^[\p{L}\p{M}\p{N} ._-]{1,120}$/u.test(name) || /^sc-log-platform-/i.test(name)) break;
    names.push(name);
  }
  return names;
};

export const missingLogSystemFonts = async (stacks: string[]): Promise<string[]> => {
  const probes = new Map<string, Promise<boolean | undefined>>();
  const probe = (name: string) => {
    const key = name.toLowerCase();
    if (!probes.has(key) && probes.size < 32) {
      const task = new FontFace('sc-log-probe', `local("${name}")`).load()
        .then(() => true, (err: unknown) => err instanceof DOMException && err.name === 'NetworkError' ? false : undefined);
      probes.set(key, task);
    }
    return probes.get(key);
  };
  const missing = new Set<string>();
  const checks = stacks.map(async stack => {
    const names = logSystemFontCandidates(stack);
    if (!names.length) return;
    const results = await Promise.all(names.map(probe));
    // 若后续候选可用，不将首选项单独报为缺失；超限或探测异常也不能推断为缺失。
    if (results.every(result => result === false)) names.forEach(name => missing.add(name));
  });
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    await Promise.race([Promise.all(checks), new Promise<void>(resolve => { timer = setTimeout(resolve, 1500); })]);
  } finally {
    clearTimeout(timer);
  }
  return Array.from(missing);
};

export const logFontChunkToken = (id: string, chunk: PlatformFontChunk): string => {
  // 文件名只用于稳定标识；取字节时重新匹配已验证清单，不从 token 解码路径。
  const key = Array.from(new TextEncoder().encode(chunk.name), byte => byte.toString(16).padStart(2, '0')).join('');
  return `platform-font:${id}:chunk:${key}`;
};

export interface LogFontText { text: string; reliable: boolean }

const textFontFields = [['data-platform-font-id', 'font-family']];
const rubyFontFields = [
  ['data-platform-font-id', '--ruby-font-family'],
  ['data-ruby-base-font-asset-id', '--ruby-base-font-family'],
  ['data-ruby-rt-font-asset-id', '--ruby-rt-font-family'],
];

/** 旧版粘贴可能只留下 CSS 字体名。只修复已清洗的正文副本，不改消息、模板或缓存的原始块。 */
export const restoreLogFontIds = async (
  doc: FrameDocument,
  families: () => Promise<Map<string, string>>,
  prefer?: (stack: string) => string,
) => {
  const holder = document.createElement('template');
  let ids: Map<string, string> | undefined;
  let blocks: FrameDocument['blocks'] | undefined;
  for (const [index, block] of doc.blocks.entries()) {
    if (!block.html.includes('font-family:')) continue;
    holder.innerHTML = block.html;
    let changed = false;
    for (const el of holder.content.querySelectorAll<HTMLElement>('.log-body :is(span,mark,ruby)[style]')) {
      for (const [attr, property] of el.localName === 'ruby' ? rubyFontFields : textFontFields) {
        if (el.hasAttribute(attr)) continue;
        const stack = el.style.getPropertyValue(property);
        const preferred = prefer?.(stack) ?? stack;
        if (preferred !== stack) {
          el.style.setProperty(property, preferred);
          changed = true;
        }
        const family = singleFontFamily(stack);
        if (!family) continue;
        ids ??= await families();
        const id = ids.get(family);
        if (!id) continue;
        el.setAttribute(attr, id);
        el.style.setProperty(property, `"sc-log-platform-${id}", "${family}", var(--log-font-family)`);
        changed = true;
      }
    }
    if (changed) {
      blocks ??= doc.blocks.slice();
      blocks[index] = { ...block, html: holder.innerHTML };
    }
  }
  return blocks ? { ...doc, blocks } : doc;
};

type LogFontFace = Pick<PlatformFontAsset, 'id' | 'family' | 'weight' | 'style'>;
const weightOf = (weight = '') => weight === 'bold' ? '700' : /^[1-9]00( [1-9]00)?$/.test(weight) ? weight : '400';
const styleOf = (style?: string) => style === 'italic' || style === 'oblique' ? style : 'normal';
const validAlias = (name: string) => /^[\p{L}\p{M}\p{N} ._-]{1,120}$/u.test(name) &&
  !/^(?:sc-log-platform-|__LOGASSET_|(?:inherit|initial|unset|revert|revert-layer)$)/i.test(name);
// 与后台 logPDFLocalizedFamilies 对齐。上传表单默认使用文件名，CSS 则可能使用中英文族名。
const localizedFamilies = new Map<string, string[]>();
for (const names of [
  ['KaiTi', '楷体', 'simkai'], ['FangSong', '仿宋', 'simfang'],
  ['SimHei', '黑体'], ['SimSun', '宋体'], ['NSimSun', '新宋体'],
  ['Microsoft YaHei', '微软雅黑', 'msyh'],
]) {
  for (const name of names) localizedFamilies.set(name.toLowerCase(), names);
}
const familyKey = (value: string) => {
  const name = singleFontFamily(value);
  if (!validAlias(name)) return '';
  const key = name.toLowerCase();
  return localizedFamilies.get(key)?.[0].toLowerCase() ?? key;
};

// 同族的不同字重、斜体由浏览器选字面；相同描述符有歧义时只接受显式 ID。
export const logFontCatalog = (fonts: LogFontFace[]) => {
  const faces = new Map<string, LogFontFace | null>();
  for (const font of fonts) {
    const name = familyKey(font.family);
    if (!name || !validAlias(font.family.trim()) || !/^[A-Za-z0-9_-]{1,100}$/.test(font.id)) continue;
    const key = `${name}:${weightOf(font.weight)}:${styleOf(font.style)}`;
    faces.set(key, faces.has(key) ? null : font);
  }
  const catalog = new Map<string, LogFontFace[]>();
  for (const font of faces.values()) {
    if (!font) continue;
    const key = familyKey(font.family);
    const group = catalog.get(key) || [];
    group.push(font);
    catalog.set(key, group);
  }
  return catalog;
};

/** 只改渲染副本。样式包与明确的资源引用优先，然后是平台字面，最后才是本机候选。 */
export const bindLogFontFamilies = async (doc: FrameDocument, catalog: ReturnType<typeof logFontCatalog>) => {
  const aliases = new Map<string, string>();
  const unifiedId = doc.page?.unifyPlatformFont ? logPlatformFontId(doc.page.fontFamily) : '';
  if (!catalog.size && !unifiedId) return { doc, aliases };
  const bundled = new Set<string>();
  const declarations: CSSStyleDeclaration[] = [];
  const variables = new Map<string, CSSStyleDeclaration[]>();
  const sheet = doc.css && typeof CSSStyleSheet !== 'undefined' && typeof CSSStyleSheet.prototype.replaceSync === 'function'
    ? new CSSStyleSheet() : null;
  const visit = (rules: CSSRuleList) => {
    for (const rule of Array.from(rules)) {
      if (rule instanceof CSSFontFaceRule) {
        const name = familyKey(rule.style.fontFamily);
        if (name) bundled.add(name);
      } else if ('style' in rule) {
        const style = (rule as CSSStyleRule).style;
        if (style.fontFamily || style.font) declarations.push(style);
        for (const name of Array.from(style)) {
          if (name.startsWith('--')) {
            const list = variables.get(name) || [];
            list.push(style);
            variables.set(name, list);
          }
        }
      }
      if ('cssRules' in rule) visit((rule as CSSGroupingRule).cssRules);
    }
  };
  if (sheet) {
    sheet.replaceSync(doc.css);
    visit(sheet.cssRules);
  }

  const pending = new Set<string>(['--log-font-family']);
  const explicitFace = (part: string) => bundled.has(familyKey(part)) || /^["']?sc-log-platform-/i.test(part.trim());
  const preferStack = (stack: string, unify = false) => {
    // 仅重排简单的候选列表，不拆开引号内的逗号或函数参数。
    if (!stack || /[()]/.test(stack) || /["']/.test(stack.replace(/"[^",]*"|'[^',]*'/g, ''))) return stack;
    if (unify && !/^(inherit|initial|unset|revert|revert-layer)$/i.test(stack.trim()) && CSS.supports('font-family', stack)) {
      // 只替换样式包的系统候选，不改 @font-face、资源 ID 或正文局部格式。
      const explicit = new Set(stack.split(',').map(part => part.trim()).filter(explicitFace));
      explicit.add(`"sc-log-platform-${unifiedId}"`);
      return Array.from(explicit).join(', ');
    }
    const priority: string[] = [], platform: string[] = [], system: string[] = [];
    for (const part of stack.split(',')) {
      const name = familyKey(part);
      const faces = catalog.get(name);
      if (explicitFace(part)) {
        priority.push(part.trim());
      } else if (faces) {
        for (const face of faces) aliases.set(face.id, face.family.trim());
        platform.push(part.trim());
      } else system.push(part.trim());
    }
    return platform.length ? [...priority, ...platform, ...system].join(', ') : stack;
  };
  const prefer = (stack: string, unify = false) => {
    if (!stack.includes('var(')) return preferStack(stack, unify);
    for (const match of stack.matchAll(/var\(\s*(--[\w-]+)/g)) pending.add(match[1]);
    const value = stack.replace(/var\(\s*(--[\w-]+)\s*,\s*([^()]+)\)/g,
      (_, key, fallback) => `var(${key}, ${preferStack(fallback, unify)})`);
    if (unify) {
      // 只拆分简单的混合列表；含嵌套回退的变量保持原结构。
      const parts = value.split(',').map(part => part.trim());
      if (parts.every(part => /^var\(\s*--[\w-]+\s*\)$/.test(part) || CSS.supports('font-family', part) && !/[()]/.test(part))) {
        return parts.filter(part => part.startsWith('var(') || explicitFace(part)).join(', ');
      }
      return value;
    }
    // 混合变量与字面名称时保留作者的变量位置，仍注册直接引用的字面。
    for (const part of stack.split(',')) if (!/[()]/.test(part)) preferStack(part);
    return value;
  };
  const unique = uniquePlatformFontIds(Array.from(catalog.entries())
    .filter(([name, faces]) => !bundled.has(name) && faces.length === 1).flatMap(([, faces]) => faces));
  if (catalog.size) doc = await restoreLogFontIds(doc, async () => unique, prefer);
  let changed = false;
  const apply = (style: CSSStyleDeclaration, name: string) => {
    const value = style.getPropertyValue(name);
    const next = prefer(value, !!unifiedId);
    if (value === next) return;
    style.setProperty(name, next, style.getPropertyPriority(name));
    changed = true;
  };
  for (const style of declarations) {
    if (style.fontFamily) apply(style, 'font-family');
    else if (!unifiedId) prefer(style.font);
    else {
      // 含变量的 font 简写不会被 CSSOM 展开。只追踪末尾字体变量，避免改写字重、字号或行高。
      const family = style.font.match(/var\(\s*(--[\w-]+)(?:\s*,[^()]*)?\)\s*$/);
      if (family) pending.add(family[1]);
    }
  }
  const rootVars = { ...doc.rootVars };
  // Set 迭代会访问新发现的变量，重复引用和循环引用只处理一次。
  for (const name of pending) {
    if (rootVars[name]) rootVars[name] = prefer(rootVars[name], !!unifiedId);
    for (const style of variables.get(name) || []) apply(style, name);
  }
  const css = changed && sheet ? Array.from(sheet.cssRules, rule => rule.cssText).join('\n') : doc.css;
  return { doc: { ...doc, rootVars, css }, aliases };
};

/** Final sanitized body attributes identify fonts independently of their chat family names. */
export const collectLogPlatformFontIds = (doc: FrameDocument): string[] => {
  const ids = new Set<string>();
  const pageId = logPlatformFontId(doc.page.fontFamily);
  if (pageId) ids.add(pageId);
  const holder = document.createElement('template');
  for (const block of doc.blocks) {
    holder.innerHTML = block.html;
    holder.content.querySelectorAll('[data-platform-font-id],[data-ruby-base-font-asset-id],[data-ruby-rt-font-asset-id]').forEach(el => {
      for (const attr of ['data-platform-font-id', 'data-ruby-base-font-asset-id', 'data-ruby-rt-font-asset-id']) {
        const id = el.getAttribute(attr) || '';
        if (/^[A-Za-z0-9_-]{1,100}$/.test(id)) ids.add(id);
      }
    });
  }
  return Array.from(ids);
};

export const collectLogFontText = (doc: FrameDocument): LogFontText => {
  const points = new Set<string>();
  const add = (text: string) => { for (const char of text) points.add(char); };
  const holder = document.createElement('template');
  let reliable = true;
  for (const html of [...doc.blocks.map(block => block.html), doc.headerHtml, doc.footerHtml]) {
    if (!html) continue;
    holder.innerHTML = html;
    holder.content.querySelectorAll('script,style,template').forEach(node => node.remove());
    add(holder.content.textContent || '');
    holder.content.querySelectorAll('img').forEach(img => add(`${img.getAttribute('alt') || ''}图片不可用图片加载失败`));
    if (holder.content.querySelector('[data-log-fill="pageNumber"],[data-log-toc-target]')) add('0123456789');
    if (holder.content.querySelector('.log-clue__source-label')) add('：');
    if (holder.content.querySelector('[style*="content"]')) reliable = false;
  }
  // 静态伪元素文本同样参与分片；动态 attr()/counter()/var() 无法可靠预判时使用完整字体。
  if (/\bcontent\s*:/i.test(doc.css)) {
    try {
      const sheet = new CSSStyleSheet();
      sheet.replaceSync(doc.css);
      const visit = (rules: CSSRuleList) => {
        for (const rule of Array.from(rules)) {
          const content = (rule as CSSStyleRule).style?.getPropertyValue('content').trim();
          if (content && content !== 'none' && content !== 'normal') {
            const rest = content.replace(/"((?:\\.|[^"\\])*)"|'((?:\\.|[^'\\])*)'/g, (_all, double: string, single: string) => {
              add((double ?? single).replace(/\\([0-9a-f]{1,6})\s?|\\(.)/gi, (_escape, hex: string, char: string) =>
                hex ? String.fromCodePoint(Math.min(Number.parseInt(hex, 16), 0x10FFFF)) : char));
              return '';
            });
            if (rest.trim()) reliable = false;
          }
          if ('cssRules' in rule) visit((rule as CSSGroupingRule).cssRules);
        }
      };
      visit(sheet.cssRules);
    } catch { reliable = false; }
  }
  return { text: Array.from(points).join(''), reliable };
};

export interface LogFontPlan { tokens: string[]; css: string; subset: boolean }

export const buildLogFontPlan = (
  id: string,
  text: LogFontText,
  meta?: PlatformFontAsset,
  manifest?: PlatformFontSubsetManifest,
  forceFull = false,
  alias?: string,
): LogFontPlan => {
  if (!text.text && text.reliable) return { tokens: [], css: '', subset: false };
  const chunks = manifest?.chunks;
  const valid = Array.isArray(chunks) && chunks.length > 0 && chunks.every(chunk =>
    chunk && typeof chunk.name === 'string' && isSafePlatformFontChunkName(chunk.name) &&
    typeof chunk.unicodeRange === 'string' && isValidPlatformFontUnicodeRange(chunk.unicodeRange));
  const selected = !forceFull && text.reliable && meta?.deliveryMode === 'subset' && valid
    ? selectPlatformFontChunksForText(chunks, text.text) : [];
  const subset = selected.length > 0;
  const faces = subset ? selected.map(chunk => ({ token: logFontChunkToken(id, chunk), name: chunk.name, mime: chunk.mimeType, range: chunk.unicodeRange }))
    : [{ token: `platform-font:${id}:full`, name: meta?.sourceFileName || '', mime: meta?.sourceMimeType, range: undefined }];
  const names = [`sc-log-platform-${id}`];
  if (alias && validAlias(alias) && familyKey(alias)) {
    names.push(...(localizedFamilies.get(alias.toLowerCase()) ?? [alias]));
  }
  const css = faces.map(face => {
    const format = inferPlatformFontFormat(face.name, face.mime);
    // meta 的 weight/style 不是任意 CSS 注入入口。
    return names.map(name => `@font-face{font-family:"${name}";src:url("__LOGASSET_${face.token}__")${format ? ` format("${format}")` : ''};font-weight:${weightOf(meta?.weight)};font-style:${styleOf(meta?.style)};font-display:swap;${face.range ? `unicode-range:${face.range};` : ''}}`).join('\n');
  }).join('\n');
  return { tokens: faces.map(face => face.token), css, subset };
};
