// The Embed SDK has one source: tools/channel-app/packages/sdk. The public
// IIFE/ESM files under api/embed are generated from it (build:sdk).
export * from '../../../tools/channel-app/packages/sdk/src/types'
export {
  ChannelEmbedClient,
  SealChatEmbed,
  SealChatEmbedError,
  resolveAppAssetURL,
  type ChannelClientTransport,
} from '../../../tools/channel-app/packages/sdk/src/frontend'
