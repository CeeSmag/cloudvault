import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { api, ApiError, RESUMABLE_UPLOAD_THRESHOLD_BYTES } from '../api/client'
import { useFileStore, normalizePath } from './files'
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
import {
  type UploadRoom,
  DEFAULT_BATCH_LIMITS,
  computeSmoothedSpeed,
  computeEtaSeconds,
  formatNoRoomMessage,
  collectBatchCandidates
} from '@/utils/uploadMetrics'

function maxLastModified(sources: UploadSource[]): number {
  let maxTs = 0
  for (const s of sources) {
    if (s.file.lastModified > maxTs) maxTs = s.file.lastModified
  }
  return maxTs
}

export const useUploadStore = defineStore('upload', () => {
  const queue = ref<UploadTask[]>([])
  const isUploading = ref<boolean>(false)
  const isVisible = ref<boolean>(false)
  /** Paused by the user: nothing new starts until resume(). */
  const isPaused = ref<boolean>(false)

  // Speed and ETA calculation
  const speed = ref<number>(0) // bytes / sec
  const eta = ref<number>(0) // seconds
  let speedInterval: ReturnType<typeof setInterval> | null = null
  let lastBytesTransferred = 0
  let lastTimestamp = 0

  // Cursor into queue.value for amortized O(1) pending lookup
  let pendingCursor = 0

  // Conflict resolution prompt state
  const activeConflict = ref<{
    item: ConflictItem
    remainingCount: number
    resolve: (choice: ConflictResolution, applyToAll: boolean) => void
  } | null>(null)

  let globalConflictChoice: ConflictResolution | null = null

  // Single-pass summary counters to avoid 6 separate O(N) scans per reactive tick
  const summary = computed(() => {
    let pending = 0
    let completed = 0
    let failed = 0
    let totalBytesSum = 0
    let sentBytesSum = 0
    for (const t of queue.value) {
      if (t.status === 'pending' || t.status === 'uploading') pending++
      else if (t.status === 'completed') completed++
      else if (t.status === 'failed') failed++
      totalBytesSum += t.totalBytes || 0
      sentBytesSum += t.sentBytes || 0
    }
    return { pending, completed, failed, totalBytes: totalBytesSum, sentBytes: sentBytesSum }
  })

  const pendingCount = computed(() => summary.value.pending)
  const totalCount = computed(() => queue.value.length)
  const completedCount = computed(() => summary.value.completed)
  const failedCount = computed(() => summary.value.failed)
  const totalBytes = computed(() => summary.value.totalBytes)
  const sentBytes = computed(() => summary.value.sentBytes)
  const overallProgress = computed(() => {
    const total = summary.value.totalBytes
    if (total === 0) return 0
    return Math.min(100, Math.round((summary.value.sentBytes / total) * 100))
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
        speed.value = computeSmoothedSpeed(speed.value, bytesDelta, timeDelta)
        eta.value = computeEtaSeconds(totalBytes.value - sentBytes.value, speed.value)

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
      for (const item of fileStore.rawItems) {
        existing.set(item.name.toLowerCase(), item)
      }
    }
    const taken = new Set(existing.keys())

    globalConflictChoice = null
    isVisible.value = true

    // Group by top-level folder in O(N) without array cloning.
    const tops = new Map<string, UploadSource[]>()
    for (const s of sources) {
      const top = topFolder(s.relativePath)
      if (!top) continue
      let list = tops.get(top)
      if (!list) {
        list = []
        tops.set(top, list)
      }
      list.push(s)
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
        let totalSize = 0
        for (const f of files) totalSize += f.file.size
        choice = await promptConflictResolution(
          {
            isFolder: true,
            fileCount: files.length,
            file: files[0]?.file ?? new File([], top),
            targetPath,
            name: top,
            size: totalSize,
            lastModified: maxLastModified(files),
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
      try {
        await api.createFolder(joinPath(targetPath, parent), name)
      } catch (err) {
        const alreadyExists =
          err instanceof ApiError && (err.status === 409 || err.code === 'destination_exists')
        if (!alreadyExists) {
          useToastStore().error(errorMessage(err, `Failed to create folder "${name}"`))
        }
      }
    }

    const room = await uploadRoom()
    const newTasks: UploadTask[] = []
    let queuedBytes = 0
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
        task.error = formatNoRoomMessage(s.file.size, room)
        task.file = undefined
      } else {
        queuedBytes += task.totalBytes
      }
      newTasks.push(task)
    }

    // Every file fits on its own, but together they do not: say so up front.
    if (room.available > 0 && queuedBytes > room.available) {
      useToastStore().error(
        `These files need ${formatBytes(queuedBytes)}, and only ${formatBytes(room.available)} is left for uploads.`
      )
    }

    // Avoid Function.prototype.apply stack overflow when pushing 100k+ tasks.
    for (const task of newTasks) {
      queue.value.push(task)
    }

    if (newTasks.length === 0 && !isUploading.value) {
      if (emptyDirs.length) await fileStore.refresh()
      return
    }

    if (!isUploading.value && !isPaused.value) {
      void processQueue()
    }
  }

  // Parallel workers; small files for the same folder share one request.
  const DEFAULT_PARALLEL = 4

  const maxParallel = computed(() => {
    const system = useSystemStore()
    const w = system.stats?.upload_workers
    return typeof w === 'number' && w >= 1 ? w : DEFAULT_PARALLEL
  })

  let runGeneration = 0
  // Conflict prompts are shown one at a time even with parallel workers.
  let promptChain: Promise<unknown> = Promise.resolve()

  function buildExistingCache(): {
    currentDir: string
    byName: Map<string, FileItem>
    nameSet: Set<string>
  } {
    const fileStore = useFileStore()
    const currentDir = normalizePath(fileStore.currentPath)
    const byName = new Map<string, FileItem>()
    const nameSet = new Set<string>()
    for (const item of fileStore.rawItems) {
      const lower = item.name.toLowerCase()
      byName.set(lower, item)
      nameSet.add(lower)
    }
    return { currentDir, byName, nameSet }
  }

  function findNextPending(): UploadTask | null {
    const list = queue.value
    while (pendingCursor < list.length) {
      const t = list[pendingCursor]
      if (t.status === 'pending') return t
      pendingCursor++
    }
    return null
  }

  /** Claim the next unit of work: one task, or a batch of small ones. */
  async function claimNext(
    gen: number,
    existingCache: { currentDir: string; byName: Map<string, FileItem>; nameSet: Set<string> }
  ): Promise<{ tasks: UploadTask[]; mode: ConflictResolution } | null> {
    const emptyNames = new Set<string>()
    for (;;) {
      if (gen !== runGeneration) return null
      const first = findNextPending()
      if (!first) return null
      first.status = 'uploading' // claimed: no other worker takes it

      const inCurrentDir = existingCache.currentDir === first.path
      const existing = inCurrentDir ? existingCache.byName.get(first.name.toLowerCase()) : undefined
      let mode: ConflictResolution = 'overwrite'
      if (existing) {
        if (globalConflictChoice) {
          mode = globalConflictChoice
        } else {
          const ask = promptChain.then(
            () =>
              globalConflictChoice ??
              promptConflictResolution({
                file: first.file ?? new File([], first.name),
                targetPath: first.path,
                name: first.name,
                size: first.totalBytes,
                lastModified: first.file?.lastModified ?? 0,
                existingItem: existing
              })
          )
          promptChain = ask.catch(() => undefined)
          mode = await ask
        }
        if (gen !== runGeneration) {
          if (first.status === 'uploading') {
            first.status = 'pending'
            pendingCursor = 0
          }
          return null
        }
        if (first.status !== 'uploading') return null
        if (mode === 'skip') {
          first.status = 'skipped'
          first.sentBytes = first.totalBytes
          first.progress = 100
          first.file = undefined
          continue
        }
        return { tasks: [first], mode }
      }

      const tasks = [first]
      const extra = collectBatchCandidates(
        queue.value,
        first,
        inCurrentDir ? existingCache.nameSet : emptyNames,
        DEFAULT_BATCH_LIMITS
      )
      for (const t of extra) {
        t.status = 'uploading'
        tasks.push(t)
      }
      return { tasks, mode }
    }
  }

  async function uploadBatch(tasks: UploadTask[], mode: ConflictResolution) {
    const useResumable =
      tasks.length === 1 &&
      tasks[0].file &&
      tasks[0].totalBytes >= RESUMABLE_UPLOAD_THRESHOLD_BYTES

    let promise: Promise<{ success: boolean; uploaded?: string[] }>
    let abort: () => void

    if (useResumable) {
      const task = tasks[0]
      const handle = api.uploadFileResumable(
        task.file!,
        task.path,
        mode,
        (loaded, total) => {
          const denom = total || task.totalBytes || 1
          task.sentBytes = Math.min(task.totalBytes, loaded)
          task.progress = Math.min(100, Math.round((loaded / denom) * 100))
        },
        { uploadId: task.uploadId }
      )
      task.uploadId = handle.uploadId
      promise = handle.promise
      abort = handle.abort
    } else {
      const total = tasks.reduce((n, t) => n + t.totalBytes, 0) || 1
      const files = tasks.map((t) => t.file!).filter(Boolean)
      const handle = api.uploadFiles(files, tasks[0].path, mode, (loaded, sent) => {
        const fraction = Math.min(1, loaded / (sent || total))
        for (const t of tasks) {
          t.sentBytes = Math.round(t.totalBytes * fraction)
          t.progress = Math.round(fraction * 100)
        }
      })
      promise = handle.promise
      abort = handle.abort
    }

    for (const t of tasks) t.xhr = { abort }
    try {
      await promise
      for (const t of tasks) {
        t.status = 'completed'
        t.progress = 100
        t.sentBytes = t.totalBytes
        t.file = undefined
        t.uploadId = undefined
      }
    } catch (err) {
      const cancelled =
        err instanceof ApiError && (err.code === 'aborted' || err.message.includes('aborted'))
      for (const t of tasks) {
        if (cancelled && !t.cancelRequested) {
          // Aborted due to pause or another file in the batch being cancelled: retry later.
          t.status = 'pending'
          if (!t.uploadId) {
            t.sentBytes = 0
            t.progress = 0
          }
          pendingCursor = 0
        } else {
          if (t.uploadId && t.cancelRequested) {
            void api.cancelUploadSession(t.uploadId)
            t.uploadId = undefined
          }
          t.status = 'failed'
          t.error = cancelled ? 'Cancelled' : errorMessage(err, 'Upload failed')
          t.file = undefined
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
    pendingCursor = 0
    const existingCache = buildExistingCache()

    const worker = async () => {
      for (;;) {
        const job = await claimNext(gen, existingCache)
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
        if (task.uploadId) {
          void api.cancelUploadSession(task.uploadId)
          task.uploadId = undefined
        }
        task.status = 'failed'
        task.error = 'Cancelled'
        task.file = undefined
      }
    } else if (task.status === 'pending') {
      if (task.uploadId) {
        void api.cancelUploadSession(task.uploadId)
        task.uploadId = undefined
      }
      task.status = 'failed'
      task.error = 'Cancelled'
      task.file = undefined
    }
  }

  /**
   * Pause: nothing new starts and in-flight requests are stopped. Resumable
   * large files retain their Upload-ID and resume from the last committed
   * chunk; small files restart cleanly on resume.
   */
  function pause() {
    if (isPaused.value) return
    isPaused.value = true
    runGeneration++
    pendingCursor = 0
    for (const t of queue.value) {
      if (t.status === 'uploading') t.xhr?.abort()
    }
    isUploading.value = false
    stopSpeedTracker()
  }

  function resume() {
    if (!isPaused.value) return
    isPaused.value = false
    pendingCursor = 0
    if (queue.value.some((t) => t.status === 'pending')) {
      void processQueue()
    }
  }

  /** Stop everything: in-flight requests are aborted, waiting files dropped. */
  function abortAll() {
    isPaused.value = false
    runGeneration++ // workers stop claiming new files
    pendingCursor = 0
    if (activeConflict.value) activeConflict.value.resolve('skip', true)
    for (const t of queue.value) {
      if (t.status === 'uploading' || t.status === 'pending') {
        t.cancelRequested = true
        t.xhr?.abort()
        if (t.uploadId) {
          void api.cancelUploadSession(t.uploadId)
          t.uploadId = undefined
        }
        t.status = 'failed'
        t.error = 'Cancelled'
        t.file = undefined
      }
    }
    isUploading.value = false
    stopSpeedTracker()
    void useFileStore().refresh()
  }

  function clearCompleted() {
    queue.value = queue.value.filter((t) => t.status === 'uploading' || t.status === 'pending')
    pendingCursor = 0
    if (queue.value.length === 0) {
      isVisible.value = false
    }
  }

  return {
    queue,
    isUploading,
    isVisible,
    isPaused,
    pause,
    resume,
    speed,
    eta,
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
