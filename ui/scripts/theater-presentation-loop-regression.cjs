// Exercise the real SFC setup and source selector without a browser or extra dependencies.
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const Module = require('node:module')
const ts = require('typescript')
const compiler = require('@vue/compiler-sfc')
const Vue = require('vue')
const root = path.resolve(__dirname, '..')
const filename = path.join(root, 'src/components/theater-presentation/TheaterPresentationMedia.vue')
const originalLoad = Module._load, originalResolve = Module._resolveFilename
const originalTsLoader = require.extensions['.ts']
const display = Vue.reactive({ settings: { preferStaticAvatarDecoration: false } })
const compile = source => ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS } }).outputText
Module._load = function (request, ...args) {
  if (request === 'vue') return { ...Vue, onMounted() {} }
  if (request === '@/composables/useAttachmentResolver') return { resolveAttachmentUrl: value => value || '' }
  if (request === '@/stores/display') return { useDisplayStore: () => display }
  return originalLoad.call(this, request, ...args)
}
Module._resolveFilename = function (request, parent, ...args) {
  if (request.startsWith('@/')) request = path.join(root, 'src', request.slice(2))
  return originalResolve.call(this, request, parent, ...args)
}
require.extensions['.ts'] = (module, file) => module._compile(compile(fs.readFileSync(file, 'utf8')), file)

async function run() {
  const descriptor = compiler.parse(fs.readFileSync(filename, 'utf8'), { filename }).descriptor
  const compiled = new Module(filename, module)
  compiled.filename = filename; compiled.paths = Module._nodeModulePaths(path.dirname(filename))
  compiled._compile(compile(compiler.compileScript(descriptor, { id: 'play-count-regression' }).content), filename)
  assert.match(descriptor.template.content, /:loop="loopCount === 0"/)
  const { theaterMediaRefSchema } = require('../src/types/theaterPresentation.ts')
  for (const count of [undefined, 0, 1, 3]) {
    const media = { assetId: 'a', resourceAttachmentId: 'display', fallbackAttachmentId: 'fallback', kind: 'animated_image', mimeType: 'video/webm', width: 600, height: 700, ...(count === undefined ? {} : { loopCount: count }) }
    assert.equal(theaterMediaRefSchema.safeParse(media).success, true)
    assert.equal(theaterMediaRefSchema.safeParse({ ...media, loopCount: -1 }).success, false)
    const props = Vue.reactive({ media, active: true, playbackRate: 1 })
    const scope = Vue.effectScope()
    const state = scope.run(() => compiled.exports.default.setup(props, { expose() {}, emit() {} }))
    const video = Vue.markRaw({ paused: true, ended: false, currentTime: 0, videoWidth: 600, videoHeight: 700, plays: 0,
      play() { this.paused = false; this.ended = false; this.plays++; return Promise.resolve() },
      pause() { this.paused = true },
    })
    state.videoRef.value = video
    state.handleVideoLoaded()
    assert.equal(video.plays, 1)
    video.currentTime = 0.5
    props.active = false; await Vue.nextTick(); assert.equal(video.paused, true)
    props.active = true; await Vue.nextTick(); assert.equal(video.currentTime, 0.5)
    props.media = { ...props.media }; await Vue.nextTick()
    assert.equal(video.plays, 2, 'presentation clones do not restart playback')
    props.playbackRate = 2; await Vue.nextTick(); assert.equal(video.playbackRate, 2)
    if (count > 0) {
      for (let play = 1; play <= count; play++) {
        video.ended = true; video.paused = true; video.currentTime = 2
        state.handleVideoEnded({ currentTarget: video })
        assert.equal(video.plays, 2 + Math.min(play, count - 1))
      }
      assert.equal(video.currentTime, 2, 'finite playback holds the final frame')
      const finishedPlays = video.plays
      props.active = false; await Vue.nextTick()
      props.active = true; await Vue.nextTick()
      state.handleVideoLoaded()
      assert.equal(video.plays, finishedPlays, 'viewport resume and repeated load do not replay a completed clip')
      props.media = { ...props.media, resourceAttachmentId: 'new-display' }; await Vue.nextTick()
      state.handleVideoLoaded()
      assert.equal(video.plays, finishedPlays + 1, 'new source resets the play budget')
      state.handleVideoEnded({ currentTarget: {} })
      assert.equal(video.plays, finishedPlays + 1, 'events from replaced elements are ignored')
    } else {
      assert.equal(state.loopCount.value, 0, 'missing metadata keeps the legacy loop default')
    }
    props.active = false; await Vue.nextTick()
    state.handleError(); await Vue.nextTick()
    assert.equal(state.candidate.value.kind, 'image', 'decode failure still uses the static fallback')
    scope.stop()
  }
  const scope = Vue.effectScope()
  const state = scope.run(() => compiled.exports.default.setup(Vue.reactive({ media: { kind: 'video', mimeType: 'video/webm', resourceAttachmentId: 'video', loopCount: 1 }, active: true, playbackRate: 1 }), { expose() {}, emit() {} }))
  assert.equal(state.loopCount.value, 0, 'ordinary video playback stays unchanged')
  scope.stop()
  console.log('theater presentation loop lifecycle regression tests passed')
}
run().catch(error => { console.error(error); process.exitCode = 1 }).finally(() => {
  Module._load = originalLoad; Module._resolveFilename = originalResolve
  if (originalTsLoader) require.extensions['.ts'] = originalTsLoader; else delete require.extensions['.ts']
})
