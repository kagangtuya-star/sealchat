import type { TheaterS3LibraryEntry } from './theater-s3-library'

// Only the synchronous commit may mutate the stage. Stale batches must not
// start queued requests, commit late responses or publish a final selection.
export async function runTheaterS3StageImport<T>(
  entries: TheaterS3LibraryEntry[],
  isCurrent: () => boolean,
  prepare: (entry: TheaterS3LibraryEntry) => Promise<T>,
  commit: (result: T, index: number) => string,
) {
  const createdIds: string[] = []
  const errors: string[] = []
  let cursor = 0
  const worker = async () => {
    while (cursor < entries.length && isCurrent()) {
      const index = cursor++
      try {
        const prepared = await prepare(entries[index])
        if (!isCurrent()) return
        createdIds[index] = commit(prepared, index)
      } catch (error) {
        if (!isCurrent()) return
        errors.push(error instanceof Error ? error.message : 'S3 素材导入失败')
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(3, entries.length) }, worker))
  return isCurrent() ? { createdIds: createdIds.filter(Boolean), errors } : null
}
