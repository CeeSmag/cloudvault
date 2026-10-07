import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { api, ApiError } from '../api/client'
import { useFileStore } from './files'
import type { UploadTask, ConflictResolution, ConflictItem, FileItem } from '../types'
import { errorMessage } from '@/utils'

export const useUploadStore = defineStore('upload', () => {
  const queue = ref<UploadTask[]>([])
  const isUploading = ref<boolean>(false)
  const isMinimized = ref<boolean>(false)
  const isVisible = ref<boolean>(false)

  // Speed and ETA calculation
  const speed = ref<number>(0) // bytes / sec
  const eta = ref<number>(0) // seconds
  let speedInterval: ReturnType<typeof setInterval> | null = null
  let lastBytesTransferred = 0
  let lastTimestamp = 0

  // Conflict resolution prompt state
  const activeConflict = ref<{
    item: ConflictItem
    remainingCount: number
    resolve: (choice: ConflictResolution, applyToAll: boolean) => void
  } | null>(null)

  let globalConflictChoice: ConflictResolution | null = null

  // Computed metrics
  const activeTask = computed(() => queue.value.find((t) => t.status === 'uploading'))
  const pendingCount = computed(
    () => queue.value.filter((t) => t.status === 'pending' || t.status === 'uploading').length
  )
  const totalCount = computed(() => queue.value.length)
  const completedCount = computed(() => queue.value.filter((t) => t.status === 'completed').length)
  const failedCount = computed(() => queue.value.filter((t) => t.status === 'failed').length)

  const totalBytes = computed(() =>
    queue.value.reduce((acc, curr) => acc + (curr.totalBytes || 0), 0)
  )
  const sentBytes = computed(() =>
    queue.value.reduce((acc, curr) => acc + (curr.sentBytes || 0), 0)
  )
  const overallProgress = computed(() => {
    if (totalBytes.value === 0) return 0
    return Math.min(100, Math.round((sentBytes.value / totalBytes.value) * 100))
  })

  function startSpeedTracker() {
    lastBytesTransferred = sentBytes.value
    lastTimestamp = Date.now()

    if (speedInterval) clearInterval(speedInterval)
    speedInterval = setInterval(() => {
      const now = Date.now()
      const timeDelta = (now - lastTimestamp) / 1000
      if (timeDelta > 0.5) {
        const bytesDelta = sentBytes.value - lastBytesTransferred
        const currentSpeed = Math.max(0, bytesDelta / timeDelta)
        // Exponential moving average for smooth display
        speed.value = Math.round(speed.value * 0.4 + currentSpeed * 0.6)

        const remaining = totalBytes.value - sentBytes.value
        if (speed.value > 0) {
          eta.value = Math.max(0, Math.round(remaining / speed.value))
        } else {
          eta.value = 0
        }

        lastBytesTransferred = sentBytes.value
        lastTimestamp = now
      }
    }, 500)
  }

  function stopSpeedTracker() {
    if (speedInterval) {
      clearInterval(speedInterval)
      speedInterval = null
    }
    speed.value = 0
    eta.value = 0
  }

  async function enqueueFiles(files: File[], targetPath: string = '/') {
    const fileStore = useFileStore()
    const existingMap = new Map<string, FileItem>()
    fileStore.rawItems.forEach((item) => existingMap.set(item.name.toLowerCase(), item))

    globalConflictChoice = null
    isVisible.value = true
    isMinimized.value = false

    const newTasks: UploadTask[] = files.map((file) => ({
      id: Math.random().toString(36).substring(2, 9),
      name: file.name,
      file,
      path: targetPath,
      totalBytes: file.size,
      sentBytes: 0,
      status: 'pending',
      progress: 0
    }))

    queue.value.push(...newTasks)

    if (!isUploading.value) {
      processQueue()
    }
  }

  async function processQueue() {
    if (isUploading.value) return
    isUploading.value = true
    startSpeedTracker()

    const fileStore = useFileStore()

    while (true) {
      const nextTask = queue.value.find((t) => t.status === 'pending')
      if (!nextTask) break

      const existingMap = new Map<string, FileItem>()
      if (fileStore.currentPath === nextTask.path) {
        fileStore.rawItems.forEach((item) => existingMap.set(item.name.toLowerCase(), item))
      }

      // Check conflict
      let conflictChoice: ConflictResolution = 'overwrite'
      const existing = existingMap.get(nextTask.name.toLowerCase())

      if (existing) {
        if (globalConflictChoice) {
          conflictChoice = globalConflictChoice
        } else {
          // Pause queue and prompt user
          conflictChoice = await promptConflictResolution({
            file: nextTask.file,
            targetPath: nextTask.path,
            name: nextTask.name,
            size: nextTask.file.size,
            lastModified: nextTask.file.lastModified,
            existingItem: existing
          })
        }
      }

      if (conflictChoice === 'skip') {
        nextTask.status = 'skipped'
        nextTask.sentBytes = nextTask.totalBytes
        nextTask.progress = 100
        continue
      }

      // Upload via XHR
      nextTask.status = 'uploading'
      try {
        const { promise, abort } = api.uploadFile(
          nextTask.file,
          nextTask.path,
          conflictChoice,
          (loaded, total) => {
            nextTask.sentBytes = loaded
            nextTask.totalBytes = total
            nextTask.progress = Math.min(100, Math.round((loaded / total) * 100))
          }
        )

        nextTask.xhr = { abort }
        await promise
        nextTask.status = 'completed'
        nextTask.progress = 100
        nextTask.sentBytes = nextTask.totalBytes
      } catch (err) {
        if (err instanceof ApiError && err.message.includes('aborted')) {
          nextTask.status = 'failed'
          nextTask.error = 'Cancelled'
        } else {
          nextTask.status = 'failed'
          nextTask.error = errorMessage(err, 'Upload failed')
        }
      }
    }

    isUploading.value = false
    stopSpeedTracker()
    await fileStore.refresh()
  }

  function promptConflictResolution(item: ConflictItem): Promise<ConflictResolution> {
    return new Promise((resolve) => {
      const remainingConflicts = queue.value.filter(
        (t) => t.status === 'pending'
      ).length

      activeConflict.value = {
        item,
        remainingCount: remainingConflicts,
        resolve: (choice: ConflictResolution, applyToAll: boolean) => {
          if (applyToAll) {
            globalConflictChoice = choice
          }
          activeConflict.value = null
          resolve(choice)
        }
      }
    })
  }

  function abortTask(id: string) {
    const task = queue.value.find((t) => t.id === id)
    if (task) {
      if (task.status === 'uploading' && task.xhr) {
        task.xhr.abort()
      } else if (task.status === 'pending') {
        task.status = 'failed'
        task.error = 'Cancelled'
      }
    }
  }

  function abortAll() {
    queue.value.forEach((t) => {
      if (t.status === 'uploading' && t.xhr) {
        t.xhr.abort()
      } else if (t.status === 'pending') {
        t.status = 'failed'
        t.error = 'Cancelled'
      }
    })
    isUploading.value = false
    stopSpeedTracker()
  }

  function clearCompleted() {
    queue.value = queue.value.filter((t) => t.status === 'uploading' || t.status === 'pending')
    if (queue.value.length === 0) {
      isVisible.value = false
    }
  }

  return {
    queue,
    isUploading,
    isMinimized,
    isVisible,
    speed,
    eta,
    activeTask,
    pendingCount,
    totalCount,
    completedCount,
    failedCount,
    totalBytes,
    sentBytes,
    overallProgress,
    activeConflict,
    enqueueFiles,
    abortTask,
    abortAll,
    clearCompleted
  }
})
