// Stands in for every store of the browser regression; only the runtime request matters.
export const requests: Array<Record<string, string>> = []
export const server: { respond: (params: Record<string, string>) => { worldId: string, templates: unknown[] } } = {
  respond: () => ({ worldId: '', templates: [] }),
}
export const urlBase = ''
export const api = {
  get: async (_url: string, { params }: { params: Record<string, string> }) => {
    requests.push({ ...params })
    return { data: structuredClone(server.respond(params)) }
  },
}
const store = () => ({ info: {}, config: null, settings: {} })
export const useChatStore = store
export const useDisplayStore = store
export const useUserStore = store
export const useUtilsStore = store
export const chatEvent = { on() {}, off() {}, emit() {} }
