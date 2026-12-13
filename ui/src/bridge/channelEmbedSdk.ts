// Production uses the same snapshot as the IIFE/ESM files under api/embed.
export * from '@channel-sdk/types'
export {
  ChannelEmbedClient,
  SealChatEmbed,
  SealChatEmbedError,
  resolveAppAssetURL,
  type ChannelClientTransport,
} from '@channel-sdk/frontend'
