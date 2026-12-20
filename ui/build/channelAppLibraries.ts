import fs from 'node:fs'
import path from 'node:path'
import type { Plugin } from 'vite'

// Platform-pinned libraries for Channel Apps (`builtins.three`). The version
// must equal service.ChannelAppThreeVersion and the locked ui dependency; the
// Go server serves these files from the embedded ui/dist.
export const CHANNEL_APP_THREE_VERSION = '0.185.1'
const THREE_FILES = ['three.module.js', 'three.core.js']

export function channelAppLibraries(uiRoot: string): Plugin {
  return {
    name: 'sealchat-channel-app-libraries',
    apply: 'build',
    generateBundle() {
      const threeRoot = path.join(uiRoot, 'node_modules/three')
      const installed = JSON.parse(fs.readFileSync(path.join(threeRoot, 'package.json'), 'utf8')).version
      if (installed !== CHANNEL_APP_THREE_VERSION) {
        this.error(`three ${installed} is installed, but Channel Apps pin ${CHANNEL_APP_THREE_VERSION}`)
      }
      for (const file of THREE_FILES) {
        this.emitFile({
          type: 'asset',
          fileName: `channel-app-libs/three/${CHANNEL_APP_THREE_VERSION}/${file}`,
          source: fs.readFileSync(path.join(threeRoot, 'build', file)),
        })
      }
    },
  }
}
