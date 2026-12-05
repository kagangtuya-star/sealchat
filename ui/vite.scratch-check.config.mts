import { defineConfig, mergeConfig } from 'vite';
import base from './vite.config';
const resolved = typeof base === 'function' ? await base({ command: 'build', mode: 'production' }) : base;
export default mergeConfig(resolved, {
  plugins: [{ name: 'stub-missing-deps', enforce: 'pre', resolveId(id) {
    if (id.startsWith('zhlint') || id.startsWith('@tiptap/extension-table')) return '/tmp/claude-1000/-home-xingchen-code-sealchat/e059e57b-4321-40d6-b249-4f5bac4d6189/scratchpad/stub-missing.mjs';
  } }],
});
