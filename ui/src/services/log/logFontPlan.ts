import type { PlatformFontAsset, PlatformFontSubsetManifest } from '../font/platformFontTypes';
import { singleFontFamily } from '../font/fontUtils';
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
export const restoreLogFontIds = async (doc: FrameDocument, families: () => Promise<Map<string, string>>) => {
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
        const family = singleFontFamily(el.style.getPropertyValue(property));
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
  const css = faces.map(face => {
    const format = inferPlatformFontFormat(face.name, face.mime);
    // meta 的 weight/style 不是任意 CSS 注入入口。
    const weight = /^(normal|bold|[1-9]00)( [1-9]00)?$/.test(meta?.weight || '') ? meta!.weight : '400';
    const style = /^(normal|italic|oblique)$/.test(meta?.style || '') ? meta!.style : 'normal';
    return `@font-face{font-family:"sc-log-platform-${id}";src:url("__LOGASSET_${face.token}__")${format ? ` format("${format}")` : ''};font-weight:${weight};font-style:${style};font-display:swap;${face.range ? `unicode-range:${face.range};` : ''}}`;
  }).join('\n');
  return { tokens: faces.map(face => face.token), css, subset };
};
