// Classic-script entry: `/api/v1/channel-embed-sdk.js` keeps the v1 globals.
import { SealChatEmbed, SealChatEmbedError } from './frontend'

;(window as any).SealChatEmbed = SealChatEmbed
;(window as any).SealChatEmbedError = SealChatEmbedError
