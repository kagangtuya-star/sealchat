// Prepare concurrently, but leave all stage mutations to one synchronous edit.
export async function prepareStageMediaBatch<Entry, Result extends object>(
  entries: Entry[],
  isCurrent: () => boolean,
  prepare: (entry: Entry) => Promise<Result>,
  progress: (completed: number) => void,
) {
  const prepared: (Result | undefined)[] = []
  const errors: string[] = []
  let cursor = 0
  let completed = 0
  const worker = async () => {
    while (cursor < entries.length && isCurrent()) {
      const index = cursor++
      try {
        prepared[index] = await prepare(entries[index])
      } catch (error) {
        if (!isCurrent()) return
        errors.push(error instanceof Error ? error.message : '素材导入失败')
      }
      if (isCurrent()) progress(++completed)
    }
  }
  await Promise.all(Array.from({ length: Math.min(3, entries.length) }, worker))
  return isCurrent() ? { prepared: prepared.filter((item): item is Result => item !== undefined), errors } : null
}

// Pack rows in source order. Reserve a full grid step so independent corner
// snapping cannot make adjacent images overlap.
export function stageMediaPositions(
  sizes: { width: number, height: number }[],
  origin: { x: number, y: number },
  gap: number,
) {
  if (sizes.length <= 1) return sizes.map(() => origin)
  const area = sizes.reduce((sum, size) => sum + (size.width + gap) * (size.height + gap), 0)
  const target = Math.sqrt(area * 1.6)
  const rows: { width: number, height: number, points: { x: number, y: number }[] }[] = []
  for (const { width, height } of sizes) {
    let row = rows[rows.length - 1]
    if (!row || row.width + gap + width / 2 > target) {
      row = { width: 0, height: 0, points: [] }
      rows.push(row)
    }
    if (row.width) row.width += gap
    row.points.push({ x: row.width + width / 2, y: height / 2 })
    row.width += width
    row.height = Math.max(row.height, height)
  }
  const totalHeight = rows.reduce((sum, row) => sum + row.height + gap, -gap)
  let top = origin.y - totalHeight / 2
  return rows.flatMap(row => {
    const left = origin.x - row.width / 2
    const centers = row.points.map(point => ({ x: left + point.x, y: top + point.y }))
    top += row.height + gap
    return centers
  })
}
