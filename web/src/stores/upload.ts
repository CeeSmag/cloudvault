import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { api, ApiError } from '../api/client'
import { useFileStore } from './files'
import { useSystemStore } from './system'
import { useToastStore } from './toast'
import type { UploadTask, ConflictResolution, ConflictItem, FileItem } from '../types'
import { errorMessage, formatBytes } from '@/utils'
import {
  type UploadSource,
  sourcesFromFiles,
  joinPath,
  splitRelative,
  topFolder,
  uniqueName
} from '@/utils/uploadSources'
import { normalizePath } from './files'

export const useUploadStore = defineStore('upload', () => {
  const queue = ref<UploadTask[]>([])
  const isUploading = ref<boolean>(false)
  const isMinimized = ref<boolean>(false)
  const isVisible = ref<boolean>(false)
  /** Paused by the user: nothing new starts until resume(). */
  const isPaused = ref<boolean>(false)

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

  interface UploadRoom {
    available: number
    reserve: number
    limit: number
  }

  /**
   * The room the server can still store uploads in: the free disk space
   * minus the reserve it keeps for the system, or less when the owner's
   * storage limit is closer. available is -1 when the server did not say, so
   * nothing is refused on a guess. Checking here means a file that cannot
   * fit fails at once instead of after a long upload.
   */
  async function uploadRoom(): Promise<UploadRoom> {
    const system = useSystemStore()
    await system.fetchStats()
    const stats = system.stats
    return {
      available: stats ? stats.upload_available_bytes : -1,
      reserve: stats?.disk_reserve_bytes ?? 0,
      limit: stats?.storage_mode === 'limit' ? stats.storage_limit_bytes : 0
    }
  }

  function noRoomMessage(size: number, room: UploadRoom) {
    if (room.limit > 0 && room.available === 0) {
      return `Storage is full: the ${formatBytes(room.limit)} storage limit is reached. Delete files or empty the trash.`
    }
    const base = `Not enough space (${formatBytes(size)}): only ${formatBytes(room.available)} is left`
    if (room.limit > 0) {
      return `${base} under the ${formatBytes(room.limit)} storage limit`
    }
    if (room.reserve > 0) {
      return `${base} on the server, after the ${formatBytes(room.reserve)} kept for the system`
    }
    return `${base} on the server`
  }

  /** Files from a file/folder picker (folders keep their structure). */
  async function enqueueFiles(files: File[], targetPath: string = '/') {
    await enqueueSources(sourcesFromFiles(files), targetPath)
  }

  /**
   * Queue files for upload, recreating their folder structure under
   * targetPath. When an uploaded folder's name already exists here the user
   * chooses once per folder: merge into it, keep both (new "Name (1)"
   * folder) or skip it.
   */
  async function enqueueSources(sources: UploadSource[], targetPath: string = '/', emptyDirs: string[] = []) {
    const fileStore = useFileStore()
    targetPath = normalizePath(targetPath)
    const existing = new Map<string, FileItem>()
    if (normalizePath(fileStore.currentPath) === targetPath) {
      fileStore.rawItems.forEach((item) => existing.set(item.name.toLowerCase(), item))
    }
    const taken = new Set(existing.keys())

    globalConflictChoice = null
    isVisible.value = true
    isMinimized.value = false

    // Resolve top-level folder clashes before anything is uploaded.
    const tops = new Map<string, UploadSource[]>()
    for (const s of sources) {
      const top = topFolder(s.relativePath)
      if (top) tops.set(top, [...(tops.get(top) ?? []), s])
    }
    for (const d of emptyDirs) {
      const top = topFolder(d) ?? d
      if (!tops.has(top)) tops.set(top, [])
    }
    const rename = new Map<string, string | null>() // null = skip
    const applyAll: { choice: ConflictResolution | null } = { choice: null }
    const clashing = [...tops.keys()].filter((t) => existing.has(t.toLowerCase()))
    for (const [i, top] of clashing.entries()) {
      const files = tops.get(top) ?? []
      let choice = applyAll.choice
      if (!choice) {
        choice = await promptConflictResolution(
          {
            isFolder: true,
            fileCount: files.length,
            file: files[0]?.file ?? new File([], top),
            targetPath,
            name: top,
            size: files.reduce((n, s) => n + s.file.size, 0),
            lastModified: Math.max(0, ...files.map((s) => s.file.lastModified)),
            existingItem: existing.get(top.toLowerCase())
          },
          clashing.length - i,
          (c) => (applyAll.choice = c)
        )
      }
      if (choice === 'skip') {
        rename.set(top, null)
      } else if (choice === 'rename') {
        const fresh = uniqueName(top, taken)
        taken.add(fresh.toLowerCase())
        rename.set(top, fresh)
      }
    }

    const mapRel = (rel: string): string | null => {
      const top = topFolder(rel) ?? rel
      if (!rename.has(top)) return rel
      const to = rename.get(top)
      return to === null || to === undefined ? null : to + rel.slice(top.length)
    }

    // Folders without files are created explicitly (uploads create the rest).
    for (const dir of emptyDirs) {
      const rel = mapRel(dir)
      if (rel === null) continue
      const { dir: parent, name } = splitRelative(rel)
      await api.createFolder(joinPath(targetPath, parent), name).catch(() => {
        // already exists: nothing to do
      })
    }

    const room = await uploadRoom()
    const newTasks: UploadTask[] = []
    for (const s of sources) {
      const rel = mapRel(s.relativePath)
      if (rel === null) continue
      const { dir, name } = splitRelative(rel)
      const task: UploadTask = {
        id: Math.random().toString(36).substring(2, 9),
        name,
        file: s.file,
        path: joinPath(targetPath, dir),
        totalBytes: s.file.size,
        sentBytes: 0,
        status: 'pending',
        progress: 0
      }
      // A file the server cannot store fails here, before a byte is sent.
      if (room.available >= 0 && s.file.size > room.available) {
        task.status = 'failed'
        task.error = noRoomMessage(s.file.size, room)
      }
      newTasks.push(task)
    }

    // Every file fits on its own, but together they do not: say so up front.
    const queued = newTasks.reduce((n, t) => (t.status === 'failed' ? n : n + t.totalBytes), 0)
    if (room.available > 0 && queued > room.available) {
      useToastStore().error(
        `These files need ${formatBytes(queued)}, and only ${formatBytes(room.available)} is left for uploads.`
      )
    }

    queue.value.push(...newTasks)
    if (newTasks.length === 0 && !isUploading.value) {
      if (emptyDirs.length) await fileStore.refresh()
      return
    }

    if (!isUploading.value && !isPaused.value) {
      processQueue()
    }
  }

  // Parallel workers; small files for the same folder share one request.
  const DEFAULT_PARALLEL = 4
  const BATCH_MAX_FILES = 25
  const BATCH_SMALL_FILE = 2 * 1024 * 1024
  const BATCH_MAX_BYTES = 8 * 1024 * 1024

  const maxParallel = computed(() => {
    const system = useSystemStore()
    const w = system.stats?.upload_workers
    return typeof w === 'number' && w >= 1 ? w : DEFAULT_PARALLEL
  })

  let runGeneration = 0
  // Conflict prompts are shown one at a time even with parallel workers.
  let promptChain: Promise<unknown> = Promise.resolve()

  function existingNamesFor(path: string): Map<string, FileItem> {
    const fileStore = useFileStore()
    const map = new Map<string, FileItem>()
    if (normalizePath(fileStore.currentPath) === path) {
      fileStore.rawItems.forEach((item) => map.set(item.name.toLowerCase(), item))
    }
    return map
  }

  /** Claim the next unit of work: one task, or a batch of small ones. */
  async function claimNext(gen: number): Promise<{ tasks: UploadTask[]; mode: ConflictResolution } | null> {
    for (;;) {
      if (gen !== runGeneration) return null
      const first = queue.value.find((t) => t.status === 'pending')
      if (!first) return null
      first.status = 'uploading' // claimed: no other worker takes it

      const existing = existingNamesFor(first.path).get(first.name.toLowerCase())
      let mode: ConflictResolution = 'overwrite'
      if (existing) {
        if (globalConflictChoice) {
          mode = globalConflictChoice
        } else {
          const ask = promptChain.then(() =>
            globalConflictChoice ??
            promptConflictResolution({
              file: first.file,
              targetPath: first.path,
              name: first.name,
              size: first.file.size,
              lastModified: first.file.lastModified,
              existingItem: existing
            })
          )
          promptChain = ask.catch(() => undefined)
          mode = await ask
        }
        if (gen !== runGeneration) {
          // Paused or cancelled while the question was open: put it back.
          if (first.status === 'uploading') first.status = 'pending'
          return null
        }
        if (first.status !== 'uploading') return null
        if (mode === 'skip') {
          first.status = 'skipped'
          first.sentBytes = first.totalBytes
          first.progress = 100
          continue
        }
        return { tasks: [first], mode }
      }

      const tasks = [first]
      if (first.totalBytes <= BATCH_SMALL_FILE) {
        const names = existingNamesFor(first.path)
        let bytes = first.totalBytes
        for (const t of queue.value) {
          if (tasks.length >= BATCH_MAX_FILES) break
          if (t.status !== 'pending' || t.path !== first.path || t.totalBytes > BATCH_SMALL_FILE) continue
          if (names.has(t.name.toLowerCase()) || bytes + t.totalBytes > BATCH_MAX_BYTES) continue
          t.status = 'uploading'
          tasks.push(t)
          bytes += t.totalBytes
        }
      }
      return { tasks, mode }
    }
  }

  async function uploadBatch(tasks: UploadTask[], mode: ConflictResolution) {
    const total = tasks.reduce((n, t) => n + t.totalBytes, 0) || 1
    const { promise, abort } = api.uploadFiles(
      tasks.map((t) => t.file),
      tasks[0].path,
      mode,
      (loaded, sent) => {
        const fraction = Math.min(1, loaded / (sent || total))
        for (const t of tasks) {
          t.sentBytes = Math.round(t.totalBytes * fraction)
          t.progress = Math.round(fraction * 100)
        }
      }
    )
    for (const t of tasks) t.xhr = { abort }
    try {
      await promise
      for (const t of tasks) {
        t.status = 'completed'
        t.progress = 100
        t.sentBytes = t.totalBytes
      }
    } catch (err) {
      const cancelled = err instanceof ApiError && err.message.includes('aborted')
      for (const t of tasks) {
        if (cancelled && !t.cancelRequested) {
          // Aborted because another file in the same batch was cancelled: retry it.
          t.status = 'pending'
          t.sentBytes = 0
          t.progress = 0
        } else {
          t.status = 'failed'
          t.error = cancelled ? 'Cancelled' : errorMessage(err, 'Upload failed')
        }
      }
    } finally {
      for (const t of tasks) t.xhr = undefined
    }
  }

  async function processQueue() {
    if (isUploading.value || isPaused.value) return
    isUploading.value = true
    startSpeedTracker()
    const gen = ++runGeneration

    const worker = async () => {
      for (;;) {
        const job = await claimNext(gen)
        if (!job) return
        await uploadBatch(job.tasks, job.mode)
      }
    }
    await Promise.all(Array.from({ length: maxParallel.value }, worker))

    if (gen === runGeneration) {
      isUploading.value = false
      stopSpeedTracker()
    }
    await useFileStore().refresh()
  }

  function promptConflictResolution(
    item: ConflictItem,
    remaining?: number,
    onApplyToAll?: (choice: ConflictResolution) => void
  ): Promise<ConflictResolution> {
    return new Promise((resolve) => {
      const remainingConflicts = remaining ?? queue.value.filter((t) => t.status === 'pending').length

      activeConflict.value = {
        item,
        remainingCount: remainingConflicts,
        resolve: (choice: ConflictResolution, applyToAll: boolean) => {
          if (applyToAll) {
            if (onApplyToAll) onApplyToAll(choice)
            else globalConflictChoice = choice
          }
          activeConflict.value = null
          resolve(choice)
        }
      }
    })
  }

  function abortTask(id: string) {
    const task = queue.value.find((t) => t.id === id)
    if (!task) return
    if (task.status === 'uploading') {
      task.cancelRequested = true
      task.xhr?.abort()
      if (!task.xhr) {
        task.status = 'failed'
        task.error = 'Cancelled'
      }
    } else if (task.status === 'pending') {
      task.status = 'failed'
      task.error = 'Cancelled'
    }
  }

  /**
   * Pause: nothing new starts and in-flight requests are stopped. The server
   * cannot continue a half-sent file, so those files start over on resume;
   * finished files are never sent again.
   */
  function pause() {
    if (isPaused.value) return
    isPaused.value = true
    runGeneration++
    for (const t of queue.value) {
      if (t.status === 'uploading') t.xhr?.abort() // returns to 'pending' (not cancelled)
    }
    isUploading.value = false
    stopSpeedTracker()
  }

  function resume() {
    if (!isPaused.value) return
    isPaused.value = false
    if (queue.value.some((t) => t.status === 'pending')) processQueue()
  }

  /** Stop everything: in-flight requests are aborted, waiting files dropped. */
  function abortAll() {
    isPaused.value = false
    runGeneration++ // workers stop claiming new files
    if (activeConflict.value) activeConflict.value.resolve('skip', true)
    queue.value.forEach((t) => {
      if (t.status === 'uploading' || t.status === 'pending') {
        t.cancelRequested = true
        t.xhr?.abort()
        t.status = 'failed'
        t.error = 'Cancelled'
      }
    })
    isUploading.value = false
    stopSpeedTracker()
    void useFileStore().refresh()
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
    isPaused,
    pause,
    resume,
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
    enqueueSources,
    abortTask,
    abortAll,
    clearCompleted
  }
})
