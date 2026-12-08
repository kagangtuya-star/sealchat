import base from '/home/xingchen/code/sealchat/ui/vite.config.ts'
export default async (env) => {
  const config = await (typeof base === 'function' ? base(env) : base)
  config.resolve.alias = [
    { find: /^zhlint\/dist\/zhlint\.es\.js$/, replacement: '/tmp/claude-1000/-home-xingchen-code-sealchat/3f269252-09e7-4b1a-a45a-ee18c2d60a70/scratchpad/build-stubs/zhlint.mjs' },
    { find: /^@tiptap\/extension-table$/, replacement: '/tmp/claude-1000/-home-xingchen-code-sealchat/3f269252-09e7-4b1a-a45a-ee18c2d60a70/scratchpad/build-stubs/tiptap-table.mjs' },
    { find: '@', replacement: '/home/xingchen/code/sealchat/ui/src' },
  ]
  return config
}
