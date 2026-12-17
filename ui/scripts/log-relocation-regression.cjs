// node --test scripts/log-relocation-regression.cjs
// 执行工作台真实命令与事件处理，避免依赖浏览器或后端。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const ts = require('typescript');
const vue = require('vue');
const read = file => fs.readFileSync(path.join(__dirname, '../src', file), 'utf8');
const source = read('views/log/components/LogWorkbench.vue').match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const ast = ts.createSourceFile('workbench.ts', source, ts.ScriptTarget.Latest, true);

function setup(t) {
  const names = new Set(['visualDestination', 'executeVisualMove', 'placeAt', 'onDrop', 'relocation', 'frameRelocation', 'relocateDialog', 'relocateScrollId',
    'cancelRelocate', 'startRelocate', 'relocateDestination', 'confirmRelocate', 'relocateSummary',
    'pickRelocateTarget', 'onFrameEvent', 'onGlobalKey', 'onEscape', 'windowOrder', 'ctxMenu', 'openContextMenu',
    'batchDialog', 'closeBatchDialog', 'exitMulti', 'batchTarget', 'afterBatchMove',
    'sectionMulti', 'multiReadonly', 'itemChannel', 'sameChannelOfIds', 'revealMovedInMergedSection',
    'channelLegendEntries', 'channelFocus', 'channelFocusAnnouncement', 'setChannelFocus']);
  const statements = ast.statements.filter(node => {
    if (ts.isVariableStatement(node)) return node.declarationList.declarations.some(decl => names.has(decl.name.getText(ast)));
    return ts.isExpressionStatement(node) && /^(watch|onBeforeUnmount)\(/.test(node.getText(ast)) && node.getText(ast).includes('cancelRelocate');
  });
  const requests = [], dialogs = [], notices = [], selected = [], drops = [], cleanup = [];
  const items = vue.shallowRef(['a', 'b', 'c'].map(id => ({ message: { id }, version: 1, capabilities: { reorder: true } })));
  const win = {
    items, byId: id => items.value.find(item => item.message.id === id),
    indexOf: id => items.value.findIndex(item => item.message.id === id),
    load: () => { win.loads++; }, loads: 0, markOwnWrite() {},
  };
  const context = {
    ...loadChannels(), sourceChannelName: id => id,
    ref: vue.ref, computed: vue.computed, watch: vue.watch,
    onBeforeUnmount: fn => cleanup.push(fn), buildTimer: null, themeObserver: null, historyOverlayObserver: null,
    window: { removeEventListener() {} }, onResizeEnd() {},
    sectionId: vue.ref('s1'), projectId: vue.ref('p1'), currentSection: vue.ref({ source: { channelId: 'ch1' } }),
    previewPublish: vue.ref(false), busy: vue.ref(false), win,
    selection: { select: (...args) => selected.push(args), clear: () => selected.push(['clear']), multi: vue.ref(false), exitMulti() {} },
    planMessageDrop: loadPlanner(), relocateMessagesBatch: async () => {}, sourceChannelId: vue.ref('ch1'), querySection: vue.ref({ id: 's1' }),
    nodeCache: new Map(['a', 'b', 'c'].map(id => [id, { node: { kind: 'message', speakerName: id, plainText: '<正文> '.repeat(80) } }])),
    toast: { info: text => notices.push(text) },
    dialog: { warning: options => { const entry = { ...options, destroy() { entry.destroyed = true; } }; dialogs.push(entry); return entry; } },
    target: item => ({ messageId: item.message.id }),
    reorderMessage: async (...args) => requests.push(args),
    runCommand: async (_label, command, after) => { context.busy.value = true; try { await command(); after(); } finally { context.busy.value = false; } },
    draft: vue.ref({ elements: [] }), caps: vue.ref({ editDraft: true }), orderedIds: vue.ref(['a', 'b', 'c']),
    editorShow: vue.ref(false), insertShow: vue.ref(false), focusElementId: vue.ref(null),
    openEditor: () => drops.push('edit'), openPanel: () => drops.push('panel'), insertAtMessage: () => drops.push('insert'),
    draftCtl: { paused: vue.ref(false), status: vue.ref('saved'), update: () => drops.push('resize') },
    proofreadPanelRef: vue.ref(null),
  };
  context.composition = vue.computed(() => ({ nodes: items.value.flatMap(it => [
    { id: it.message.id, kind: 'message' }, ...context.draft.value.elements.filter(e => e.anchor.messageId === it.message.id)
      .map(e => ({ id: `el-${e.id}`, kind: 'element', fields: { text: e.id } })),
  ]) }));
  const scope = vue.effectScope();
  scope.run(() => vm.runInNewContext(ts.transpileModule(statements.map(node => node.getText(ast)).join('\n')
    + '\nglobalThis.hooks = { relocation, frameRelocation, startRelocate, cancelRelocate, pickRelocateTarget, onFrameEvent, onGlobalKey, onDrop };', {
    compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS },
  }).outputText, context));
  t.after(() => scope.stop());
  return { ...context, ...context.hooks, requests, dialogs, notices, selected, drops, cleanup };
}

function loadChannels() {
  const exports = {};
  vm.runInNewContext(ts.transpileModule(read('views/log/logChannels.ts'), { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS } }).outputText, { exports });
  return exports;
}

function loadPlanner() {
  const exports = {};
  vm.runInNewContext(ts.transpileModule(read('views/log/logDropOps.ts'), { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS } }).outputText, { exports });
  return exports.planMessageDrop;
}

test('点击 after A 元素下方：普通 reorder 即可，原锚点不变；点上方则提交原子命令', async t => {
  for (const side of ['after','before']) {
    const h = setup(t);
    const e = { id: 'E', anchor: { kind:'message', messageId:'a', sectionId:'s1', side:'after' }, order:9 };
    h.draft.value.elements = [e];
    h.startRelocate(['c']);
    h.onFrameEvent({type:'select',nodeId:'el-E',side});
    assert.match(h.dialogs[0].content, side === 'before' ? /元素「E」上方/ : /元素「E」下方/);
    if (side === 'after') {
      await h.dialogs[0].onPositiveClick();
      assert.deepEqual(structuredClone(h.requests[0][1].placements),[]);
      assert.equal(h.requests[0][1].afterId,'a');
    } else {
      let placements;
      h.draftCtl.placeElements = async p => { placements = p; };
      await h.dialogs[0].onPositiveClick();
      assert.equal(placements[0].anchor.messageId,'c');
      assert.equal(placements[0].anchor.side,'after');
    }
  }
});

test('只允许单条有权限原消息启动；排除自身、未加载节点和等价位置', t => {
  const h = setup(t);
  for (const ids of [[], ['a', 'b'], ['el-x'], ['missing']]) h.startRelocate(ids);
  h.win.items.value[0].capabilities.reorder = false;
  h.startRelocate(['a']);
  assert.equal(h.relocation.value.active, false);
  h.startRelocate(['b']);
  assert.deepEqual(structuredClone(h.frameRelocation.value).sourceMessageIds, ['b']);
  for (const id of [null, 'b', 'el-x', 'missing', 'a']) h.pickRelocateTarget(id);
  assert.equal(h.dialogs.length, 0);
  assert.equal(h.requests.length, 0);
  assert.equal(h.notices.length, 1);
  assert.equal(h.relocation.value.active, true);
});

test('select 选目标不改变选择；确认取消后仍可选其他目标，摘要为短纯文本', t => {
  const h = setup(t);
  h.startRelocate(['a']);
  h.onFrameEvent({ type: 'select', nodeId: 'c', shift: true, additive: true });
  assert.equal(h.selected.length, 1);
  assert.equal(h.dialogs.length, 1);
  const first = h.dialogs[0];
  assert.equal(first.title, '确认重定位');
  assert.ok(first.content.length < 160);
  assert.equal(typeof first.content, 'string');
  first.onAfterLeave();
  assert.equal(h.relocation.value.active, true);
  assert.equal(h.relocation.value.target, null);
  h.pickRelocateTarget('b');
  assert.equal(h.dialogs.length, 2);
  assert.equal(h.requests.length, 0);
});

test('固定 after 仅执行一次 reorder，刷新并保持源消息选中；拖动排序仍支持 before', async t => {
  const h = setup(t);
  h.startRelocate(['a']); h.pickRelocateTarget('b');
  await h.dialogs[0].onPositiveClick();
  assert.equal(h.requests.length, 1);
  assert.deepEqual(JSON.parse(JSON.stringify(h.requests[0])), [{ messageId: 'a' }, { afterId: 'b', placements: [] }]);
  assert.equal(h.win.loads, 1);
  assert.equal(h.relocation.value.active, false);
  assert.equal(h.selected.at(-1)[0], 'a');
  h.onDrop('c', 'a', 'before');
  await Promise.resolve();
  assert.equal(h.requests[1][1].beforeId, 'a');
});

test('分页追加自然提供新目标；确认前顺序变化时重新检查等价位置', async t => {
  const h = setup(t);
  h.startRelocate(['a']);
  h.win.items.value = h.win.items.value.concat({ message: { id: 'd' }, version: 1, capabilities: {} });
  await vue.nextTick();
  assert.equal(h.relocation.value.active, true);
  h.pickRelocateTarget('d');
  assert.equal(h.dialogs.length, 1);
  h.win.items.value = [h.win.byId('b'), h.win.byId('c'), h.win.byId('d'), h.win.byId('a')];
  await h.dialogs[0].onPositiveClick();
  assert.equal(h.requests.length, 0);
  assert.equal(h.relocation.value.active, false);
});

for (const exit of ['section', 'source', 'publish', 'missing', 'permission', 'escape', 'frameEscape', 'cancel', 'unmount']) {
  test(`${exit} 退出重定位并销毁当前确认框`, async t => {
    const h = setup(t);
    h.startRelocate(['a']); h.pickRelocateTarget('c');
    if (exit === 'section') h.sectionId.value = 's2';
    if (exit === 'source') h.currentSection.value = { source: { channelId: 'ch2' } };
    if (exit === 'publish') h.previewPublish.value = true;
    if (exit === 'missing') h.win.items.value = h.win.items.value.slice(1);
    if (exit === 'permission') h.win.items.value = h.win.items.value.map(item => ({ ...item, capabilities: { reorder: false } }));
    if (exit === 'escape') h.onGlobalKey({ key: 'Escape' });
    if (exit === 'frameEscape') h.onFrameEvent({ type: 'key', key: 'Escape' });
    if (exit === 'cancel') h.cancelRelocate();
    if (exit === 'unmount') h.cleanup.forEach(fn => fn());
    await vue.nextTick();
    assert.equal(h.relocation.value.active, false);
    assert.equal(h.dialogs[0].destroyed, true);
  });
}

test('普通点击保持 Shift/additive；重定位期间拦截其他画布写操作', t => {
  const h = setup(t);
  h.onFrameEvent({ type: 'select', nodeId: 'b', shift: true, additive: true });
  assert.deepEqual(JSON.parse(JSON.stringify(h.selected[0])), ['b', { shift: true, additive: true }]);
  h.startRelocate(['a']);
  for (const type of ['open', 'drop', 'action', 'imageResize']) h.onFrameEvent({ type, nodeId: 'b', targetId: 'c', side: 'after', action: 'edit' });
  assert.equal(h.requests.length, 0);
  assert.equal(h.drops.length, 0);
});

test('iframe 设计状态同时标记源与其他原消息，发布模式与退出后无重定位 class', () => {
  const runtime = read('services/log/pagination/logFrameRuntime.js');
  const makeNode = (id, kind) => {
    const classes = new Set();
    return { classes, getAttribute: key => key === 'data-log-kind' ? kind : id,
      classList: { toggle: (name, enabled) => enabled ? classes.add(name) : classes.delete(name) } };
  };
  const nodes = [makeNode('a', 'message'), makeNode('b', 'message'), makeNode('el-x', 'element')];
  const bodyClasses = new Set();
  const listeners = {}, posted = [];
  const root = { addEventListener(key, fn) { listeners[key] = fn; }, querySelectorAll: () => nodes };
  const context = { Set, Map, document: { getElementById: () => root, addEventListener() {}, body: {
    classList: { toggle: (name, enabled) => enabled ? bodyClasses.add(name) : bodyClasses.delete(name) },
  } }, window: { addEventListener() {}, getSelection() { return null; } } };
  context.portMock = { postMessage: event => posted.push(event) };
  vm.runInNewContext(runtime.replace(/\}\)\(\);\s*$/, 'port = portMock; globalThis.hooks = { current, applyRelocation }; })();'), context);
  const { current, applyRelocation } = context.hooks;
  current.design = true;
  current.relocation = { sourceMessageIds: ['a'] };
  applyRelocation();
  assert.ok(nodes[0].classes.has('log-relocate-source'));
  assert.ok(nodes[1].classes.has('log-relocate-target'));
  assert.ok(nodes[2].classes.has('log-relocate-target'));
  for (const [index, y, expected] of [[1, 2, 'after'], [2, 2, 'before'], [2, 70, 'after']]) {
    nodes[index].getBoundingClientRect = () => ({ top: 0, height: 100 });
    listeners.click({ target: { closest: () => nodes[index] }, clientY: y, preventDefault() {} });
    assert.equal(posted.at(-1).side, expected);
    assert.equal(posted.at(-1).nodeId, index === 1 ? 'b' : 'el-x');
  }
  nodes.push(makeNode('c', 'message'));
  applyRelocation();
  assert.ok(nodes[3].classes.has('log-relocate-target'));
  for (const change of ['publish', 'cancel']) {
    if (change === 'publish') current.design = false;
    else { current.design = true; current.relocation = null; }
    applyRelocation();
    assert.equal(bodyClasses.size, 0);
    assert.ok(nodes.every(node => node.classes.size === 0));
  }
});

test('合并多频道片段：重定位只接受同频道目标，帧状态携带频道；跨频道启动被拒绝', async t => {
  const h = setup(t);
  const ch = { a: 'A', b: 'B', c: 'A' };
  h.win.items.value = ['a', 'b', 'c'].map(id => ({ message: { id, channel: { id: ch[id] } }, version: 1, capabilities: { reorder: true } }));
  h.querySection.value = { id: 's1', source: { channelId: 'A', channelIds: ['A', 'B'] } };
  h.caps.value = { editDraft: true, supportsMultiChannelSources: true };
  h.startRelocate(['c']);
  assert.equal(h.relocation.value.active, true);
  assert.equal(h.frameRelocation.value.channel, 'A');
  h.onFrameEvent({ type: 'select', nodeId: 'b' });
  assert.equal(h.dialogs.length, 0);
  assert.match(h.notices.at(-1), /只能在同一频道的消息之间调整/);
  h.onFrameEvent({ type: 'select', nodeId: 'a' });
  assert.equal(h.dialogs.length, 1);
  await h.dialogs[0].onPositiveClick();
  assert.equal(h.requests.length, 1);
  assert.equal(h.requests[0][1].afterId, 'a');
  h.cancelRelocate();
  // 选择跨两个频道时不能进入重定位。
  h.selection.multi.value = true;
  h.startRelocate(['a', 'b']);
  assert.equal(h.relocation.value.active, false);
  // 旧服务端：多频道片段只读。
  h.caps.value = { editDraft: true };
  h.selection.multi.value = false;
  h.startRelocate(['c']);
  assert.equal(h.relocation.value.active, false);
});
