import { effectScope, nextTick, shallowRef, watch } from 'vue';
import { useMinimalInputMeasurement } from '../../src/views/chat/composables/useMinimalInputMeasurement';

const assert = (value, label, details) => {
  if (!value) throw new Error(`${label}: ${JSON.stringify(details)}`);
};
const rect = el => ({ width: el.getBoundingClientRect().width, height: el.getBoundingClientRect().height });
const near = (a, b) => Math.abs(a - b) < 0.02;
const frames = async (count = 8) => { for (let i = 0; i < count; i++) await new Promise(requestAnimationFrame); };
const button = '<span class="fake-button"></span>';
const toggle = '<div class="ic-ooc-toggle"><span class="fake-toggle"></span></div>';
const identity = '<div class="chat-input-actions__cell identity-switcher-cell identity-switcher-cell--minimal"><span class="identity-switcher identity-switcher--compact"></span></div>';
const toolbar = '<div class="tiptap-toolbar">' + Array.from({ length: 5 }, () => `<div class="tiptap-toolbar__group">${button.repeat(3)}</div>`).join('') + '</div>';
const report = { cases: 0, checks: [], observerErrors: [] };
window.addEventListener('error', event => {
  if (/ResizeObserver/.test(event.message)) report.observerErrors.push(event.message);
});

function fixture(options = {}) {
  const editing = options.editing ?? true;
  let stacked = options.stacked ?? false;
  let changes = 0;
  const container = document.createElement('div');
  container.style.cssText = `width:${options.width || 320}px;--chat-font-size:${(options.font || 15) / 16}rem;--chat-line-height:${options.line || 1.6};--custom-input-height:${options.customHeight || 80}px`;
  container.innerHTML = '<div class="chat-input-editor-row chat-input-editor-row--minimal"><div class="chat-input-minimal-side"></div><div class="chat-input-editor-main"><div class="chat-input-measure-shell"></div></div>' + (editing
    ? '<div class="chat-input-actions__cell chat-input-send-inline"><div class="edit-actions-group"><span style="width:44px;height:44px"></span><span style="width:44px;height:44px"></span></div></div>'
    : '<div class="chat-input-actions__cell empty-toggle"></div><div class="chat-input-minimal-actions"></div>') + '</div><div class="chat-input-measure-host" aria-hidden="true" inert></div>';
  document.body.append(container);
  const row = container.firstElementChild;
  const shell = row.querySelector('.chat-input-measure-shell');
  const host = container.lastElementChild;
  const mode = options.mode || 'plain';
  const customClass = options.customHeight ? ' chat-input--custom-height' : '';
  shell.innerHTML = mode === 'plain'
    ? `<div class="hybrid-input-wrapper"><div class="hybrid-input${customClass}" contenteditable="true"></div></div>`
    : `<div class="tiptap-editor${customClass}"><div class="tiptap-wrapper">${toolbar}<div class="tiptap-editor-wrapper"><div><div class="tiptap-content ProseMirror" contenteditable="true"></div></div></div></div></div>`;
  const editor = shell.querySelector('[contenteditable]');
  const setText = text => { editor.innerHTML = text || (mode === 'plain' ? '<span class="empty-line">\u200B</span>' : '<p><br></p>'); };
  setText(options.html || '测'.repeat(31));
  function controls(next) {
    stacked = next;
    row.classList.toggle('chat-input-editor-row--side-stacked', next);
    const side = row.querySelector(':scope > .chat-input-minimal-side');
    side.className = 'chat-input-minimal-side' + (editing && !next ? ' chat-input-minimal-side--editing-floating' : '');
    side.innerHTML = identity + (next ? `<div class="chat-input-minimal-side__aux">${toggle}</div>` : editing ? `<div class="chat-input-minimal-side__floating-toggle">${toggle}</div>` : '');
    if (!editing) {
      const empty = options.empty ?? false;
      row.querySelector('.empty-toggle').innerHTML = empty && !next ? toggle : '';
      row.querySelector('.empty-toggle').style.display = empty && !next ? '' : 'none';
      const actions = row.querySelector(':scope > .chat-input-minimal-actions');
      actions.className = 'chat-input-minimal-actions' + (!empty ? ' chat-input-minimal-actions--draft' : '') + (next ? ' chat-input-minimal-actions--stacked' : '');
      const plus = '<span class="chat-input-minimal-toggle fake-toggle"></span>';
      actions.innerHTML = next ? (empty ? plus : button + plus) : `<div class="chat-input-minimal-actions__primary">${empty ? '' : button}${plus}</div>`;
    }
  }
  controls(false);
  // Find threshold lengths against the actual reference markup before observing it.
  if (options.threshold) {
    let low = 1, high = 400;
    while (low < high) {
      const mid = Math.floor((low + high) / 2);
      setText('测'.repeat(mid));
      if (Math.round(rect(shell).height) >= options.threshold) high = mid;
      else low = mid + 1;
    }
    setText('测'.repeat(Math.max(0, low + (options.offset || 0))));
  }
  const expected = rect(shell);
  const contentBefore = editor.innerHTML;
  controls(options.stacked ?? false);
  const scope = effectScope();
  let sourceRef, hostRef, height;
  scope.run(() => {
    sourceRef = shallowRef(shell);
    hostRef = shallowRef(host);
    height = useMinimalInputMeasurement(sourceRef, hostRef);
    watch(height, value => {
      const next = value >= 104;
      if (next !== stacked) { changes++; controls(next); }
    });
  });
  return {
    container, row, shell, host, editor, height, sourceRef, hostRef, setText, expected, contentBefore,
    get stacked() { return stacked; }, get changes() { return changes; },
    verify() {
      const mirror = host.firstElementChild;
      const mirrored = rect(mirror.querySelector('.chat-input-measure-shell'));
      assert(near(expected.width, mirrored.width) && near(expected.height, mirrored.height), 'reference geometry changed', { options, expected, mirrored });
      assert(height.value === Math.round(expected.height), 'wrong measured height', { options, height: height.value, expected });
      assert(stacked === (height.value >= 104), 'wrong layout state', options);
      assert(editor.innerHTML === contentBefore, 'live editor mutated', options);
      assert(mirror.inert && mirror.getAttribute('aria-hidden') === 'true' && !mirror.querySelector('[contenteditable="true"], [id], [autofocus]'), 'mirror is not passive');
      report.cases++;
    },
    stop() { scope.stop(); assert(!host.firstElementChild, 'mirror leaked after scope disposal'); container.remove(); },
  };
}

async function run() {
  // Run fixtures in bounded batches, exercising both directions around 104/128px.
  for (const root of [14, 16, 20]) {
    document.documentElement.style.fontSize = `${root}px`;
    let batch = [];
    const flush = async () => {
      if (!batch.length) return;
      await frames();
      const counts = batch.map(item => item.changes);
      for (const item of batch) item.verify();
      await frames(3);
      batch.forEach((item, i) => { assert(item.changes === counts[i], 'layout did not settle'); item.stop(); });
      batch = [];
    };
    for (const font of [12, 15, 20, 22]) for (const line of [1.2, 1.6, 2]) for (const width of [240, 320, 375.5, 768]) {
      for (const stacked of [false, true]) for (const offset of [-1, 0, 1]) {
        batch.push(fixture({ font, line, width, stacked, offset, threshold: 104 }));
        if (batch.length === 24) await flush();
      }
    }
    await flush();
  }
  document.documentElement.style.fontSize = '16px';
  const contents = {
    plain: ['<span class="empty-line">\u200B</span>', '测试文字'.repeat(40), '开头<br><strong>粗体文字</strong><code>code text</code><br>结尾', '前文<span class="hybrid-input__mention" contenteditable="false">@成员</span>后文'],
    rich: ['<p class="is-editor-empty"><br></p>', '<p>' + 'mixed words 中文 '.repeat(30) + '</p>', '<h2>标题</h2><p><strong>粗体</strong><span style="font-size:28px">大字</span></p><ul><li><p>列表内容</p></li></ul>', '<blockquote><p>引用</p></blockquote><pre><code>code line\nnext line</code></pre><table><tbody><tr><td><p>表格内容</p></td></tr></tbody></table>'],
  };
  for (const mode of ['plain', 'rich']) for (const html of contents[mode]) {
    const batch = [];
    for (const editing of [false, true]) for (const width of [240, 375.5, 768]) for (const customHeight of [0, 80, 104, 128]) {
      batch.push(fixture({ mode, html, editing, width, customHeight, stacked: true }));
    }
    await frames(); batch.forEach(item => { item.verify(); item.stop(); });
  }
  // Empty non-editing rows have a separate IC/OOC cell in the reference layout.
  for (const stacked of [false, true]) {
    const item = fixture({ editing: false, empty: true, stacked, html: '<span class="empty-line">\u200B</span>' });
    await frames(); item.verify(); item.stop();
  }
  report.checks.push('threshold geometry, font/root sizes, rich DOM, empty drafts and custom heights');

  const item = fixture();
  await frames();
  assert(item.stacked, 'known regression must enter stacked layout');
  const initialHeight = rect(item.shell).height;
  item.setText('测'.repeat(30));
  assert(near(initialHeight, rect(item.shell).height), 'same-height edit fixture invalid');
  await frames(); assert(!item.stacked, 'same-height content edit was missed');
  item.setText(''); await frames(); assert(!item.stacked, 'clearing draft did not exit');
  item.editor.classList.add('chat-input--custom-height');
  for (const height of [128, 80, 120, 80]) {
    item.row.style.setProperty('--custom-input-height', `${height}px`);
    await frames(); assert(item.stacked === (height >= 104), 'manual height change was missed', height);
  }
  item.editor.classList.remove('chat-input--custom-height');
  item.setText('mixed test words '.repeat(4));
  item.container.style.fontFamily = 'Courier New, monospace';
  item.container.style.setProperty('--chat-font-size', '1.375rem');
  item.container.style.setProperty('--chat-line-height', '2');
  item.container.style.width = '480px'; await frames();
  const mirror = item.host.firstElementChild;
  assert(near(rect(mirror).width, rect(item.row).width), 'outer width did not synchronize');
  item.editor.focus(); const selection = getSelection(), range = document.createRange();
  range.setStart(item.editor.firstChild, 2); range.collapse(true); selection.removeAllRanges(); selection.addRange(range);
  const selectedNode = selection.anchorNode;
  item.editor.setAttribute('data-sync-check', 'true'); await frames();
  assert(document.activeElement === item.editor && selection.anchorNode === selectedNode && selection.anchorOffset === 2, 'focus or selection changed');
  item.sourceRef.value = null; await nextTick();
  assert(item.height.value === 0 && !item.host.firstElementChild, 'source removal did not clean up');
  item.sourceRef.value = item.shell; await frames(); assert(item.host.firstElementChild, 'source remount did not rebuild');
  item.stop();
  report.checks.push('same-height edits, empty reset, drag heights, inherited styles, focus, source remount and cleanup');

  for (const mode of ['plain', 'rich']) {
    const item = fixture({ mode, width: 480, html: mode === 'plain' ? '前文<span class="hybrid-input__image"><img id="late-image"></span>后文' : '<p>前文<img id="late-image">后文</p>' });
    const image = item.editor.querySelector('img');
    image.src = 'data:image/svg+xml;base64,' + btoa('<svg xmlns="http://www.w3.org/2000/svg" width="96" height="48"><rect width="96" height="48" fill="blue"/></svg>');
    await image.decode(); await frames();
    const cloned = item.host.querySelector('img'); await cloned.decode(); await frames(3);
    assert(rect(cloned).width > 0 && near(rect(cloned).height, rect(image).height), 'late image not measured', mode);
    item.stop();
  }
  customElements.define('measurement-probe', class extends HTMLElement { connectedCallback() { window.probeConnections = (window.probeConnections || 0) + 1; } });
  const passive = fixture({ html: '<measurement-probe style="display:inline-block;width:60px;height:50px"></measurement-probe><iframe style="width:80px;height:50px" src="about:blank"></iframe><canvas width="20" height="30"></canvas>' });
  await frames();
  assert(window.probeConnections === 1 && !passive.host.querySelector('iframe, canvas, measurement-probe, script'), 'active content was duplicated');
  passive.verify();
  passive.stop();
  report.checks.push('delayed plain/rich images and passive embedded content');
  assert(report.observerErrors.length === 0, 'ResizeObserver loop detected', report.observerErrors);
  return { ...report, passed: true };
}

window.minimalInputMeasurementResult = run();
