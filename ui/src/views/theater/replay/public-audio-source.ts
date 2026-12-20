// A same-origin media element still sends cookies, even with crossOrigin="anonymous".
export async function fetchPublicAudioSource(url: string, signal: AbortSignal): Promise<string> {
  const response = await fetch(url, { credentials: 'omit', signal })
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  const blob = await response.blob()
  if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
  const src = URL.createObjectURL(blob)
  signal.addEventListener('abort', () => URL.revokeObjectURL(src), { once: true })
  return src
}
