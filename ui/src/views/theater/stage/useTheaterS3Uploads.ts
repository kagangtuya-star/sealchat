import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api } from '@/stores/_config'
import { getUploadTimeoutMs } from '@/utils/uploadTimeout'
import { formatTheaterS3Bytes, theaterS3ErrorMessage, theaterS3LibraryPath, theaterS3ScopeKey, type TheaterS3LibraryScope, type TheaterS3LibrarySettings } from './theater-s3-library'

type UploadTask = { id: number, name: string, progress: number, error: string, done: boolean }
type UploadJob = { task: UploadTask, file: File, prefix: string, scopeKey: string }
const maxUploadsInFlight = 2

export function useTheaterS3Uploads(props: { scope: TheaterS3LibraryScope, settings: TheaterS3LibrarySettings }, refresh: () => void) {
  const scopeKey = computed(() => theaterS3ScopeKey(props.scope))
  const uploads = ref<UploadTask[]>([])
  const activeUploads = computed(() => uploads.value.filter((task) => !task.done || task.error))
  const uploadQueue: UploadJob[] = []
  let uploadSequence = 0
  let uploadsInFlight = 0
  let disposed = false

  const sizeLimitFor = (file: File) => {
    const type = file.type.toLowerCase()
    if (type.startsWith('video/') || /\.(webm|mp4|m4v)$/i.test(file.name)) return props.settings.videoMaxBytes
    return props.settings.imageMaxBytes
  }

  const enqueueUploads = (files: File[], targetPrefix: string) => {
    if (!props.settings.canWrite || !files.length) return
    files.forEach((file) => {
      const task: UploadTask = { id: ++uploadSequence, name: file.name, progress: 0, error: '', done: false }
      const limit = sizeLimitFor(file)
      if (limit > 0 && file.size > limit) {
        task.error = `超过大小上限 ${formatTheaterS3Bytes(limit)}`
        task.done = true
        uploads.value = [...uploads.value, task]
        return
      }
      uploads.value = [...uploads.value, task]
      uploadQueue.push({ task, file, prefix: targetPrefix, scopeKey: scopeKey.value })
    })
    pumpUploads()
  }

  const updateUpload = (id: number, patch: Partial<UploadTask>) => {
    uploads.value = uploads.value.map((task) => (task.id === id ? { ...task, ...patch } : task))
  }

  const pumpUploads = () => {
    while (!disposed && uploadsInFlight < maxUploadsInFlight && uploadQueue.length) {
      const job = uploadQueue.shift()!
      if (job.scopeKey !== scopeKey.value) continue
      uploadsInFlight += 1
      void runUpload(job).finally(() => {
        uploadsInFlight -= 1
        pumpUploads()
        if (!uploadsInFlight && !uploadQueue.length) {
          uploads.value = uploads.value.filter((task) => task.error)
          if (!disposed && job.scopeKey === scopeKey.value) refresh()
        }
      })
    }
  }

  const runUpload = async (job: UploadJob) => {
    const form = new FormData()
    form.append('file', job.file)
    form.append('prefix', job.prefix)
    try {
      await api.post(theaterS3LibraryPath(props.scope, 'upload'), form, {
        headers: { 'Content-Type': 'multipart/form-data' },
        timeout: getUploadTimeoutMs(),
        onUploadProgress: (progress) => {
          if (progress.total) updateUpload(job.task.id, { progress: Math.round((progress.loaded / progress.total) * 100) })
        },
      })
      updateUpload(job.task.id, { progress: 100, done: true })
    } catch (reason) {
      updateUpload(job.task.id, { done: true, error: theaterS3ErrorMessage(reason, '上传失败') || '上传失败' })
    }
  }

  const dismissUpload = (id: number) => {
    uploads.value = uploads.value.filter((task) => task.id !== id)
  }

  watch(scopeKey, () => {
    uploadQueue.length = 0
    uploads.value = []
  })
  onBeforeUnmount(() => {
    disposed = true
    uploadQueue.length = 0
  })
  return { activeUploads, enqueueUploads, dismissUpload }
}
