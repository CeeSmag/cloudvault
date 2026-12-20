<script setup lang="ts">
import { ref, computed } from 'vue'
import { useUploadStore } from '../../stores/upload'
import { formatBytes } from '../../utils'
import {
  ChevronDown,
  ChevronUp,
  X,
  CheckCircle2,
  AlertCircle,
  Loader2,
  Pause,
  Play,
  Ban
} from 'lucide-vue-next'

const uploadStore = useUploadStore()
const isExpanded = ref(true)

// Big folder uploads can queue thousands of files; collect at most MAX_ROWS in
// priority order in O(N) without copying or sorting the whole queue.
const MAX_ROWS = 100
const STATUS_ORDER = ['uploading', 'failed', 'pending', 'skipped', 'completed'] as const

const visibleTasks = computed(() => {
  const queue = uploadStore.queue
  if (queue.length === 0) return []
  const buckets: Record<(typeof STATUS_ORDER)[number], typeof queue> = {
    uploading: [],
    failed: [],
    pending: [],
    skipped: [],
    completed: []
  }
  for (const t of queue) {
    const bucket = buckets[t.status]
    if (bucket && bucket.length < MAX_ROWS) {
      bucket.push(t)
    }
  }
  const result: typeof queue = []
  for (const status of STATUS_ORDER) {
    for (const t of buckets[status]) {
      result.push(t)
      if (result.length >= MAX_ROWS) return result
    }
  }
  return result
})
const hiddenCount = computed(() => Math.max(0, uploadStore.queue.length - MAX_ROWS))

const hasWork = computed(() => uploadStore.pendingCount > 0)

const title = computed(() => {
  const done = `${uploadStore.completedCount}/${uploadStore.totalCount}`
  if (uploadStore.isPaused && hasWork.value) return `Paused (${done})`
  if (uploadStore.isUploading) return `Uploading (${done})`
  if (uploadStore.failedCount) return `Finished · ${uploadStore.failedCount} not uploaded`
  return 'Uploads finished'
})

function formatEta(seconds: number): string {
  if (seconds <= 0) return 'calculating…'
  if (seconds < 60) return `${seconds}s left`
  const mins = Math.floor(seconds / 60)
  const secs = seconds % 60
  return `${mins}m ${secs}s left`
}
</script>

<template>
  <transition
    enter-active-class="transition ease-out duration-300"
    enter-from-class="translate-y-16 opacity-0"
    enter-to-class="translate-y-0 opacity-100"
    leave-active-class="transition ease-in duration-200"
    leave-from-class="translate-y-0 opacity-100"
    leave-to-class="translate-y-16 opacity-0"
  >
    <section
      v-if="uploadStore.isVisible"
      aria-label="Uploads"
      class="fixed bottom-[max(0.75rem,env(safe-area-inset-bottom))] left-3 right-3 sm:left-auto sm:right-5 z-40 sm:w-96 bg-vault-900/95 backdrop-blur-xl border border-vault-700/80 rounded-2xl shadow-2xl shadow-black/80 overflow-hidden select-none flex flex-col text-sm sm:text-xs"
    >
      <!-- Header: status + collapse / close -->
      <div class="pl-4 pr-2 py-1.5 bg-vault-850/80 border-b border-vault-800 flex items-center justify-between gap-2">
        <div class="flex items-center gap-2.5 min-w-0" role="status" aria-live="polite">
          <Loader2 v-if="uploadStore.isUploading" :size="16" class="text-primary-400 animate-spin shrink-0" aria-hidden="true" />
          <Pause v-else-if="uploadStore.isPaused && hasWork" :size="16" class="text-amber-400 shrink-0" aria-hidden="true" />
          <CheckCircle2 v-else-if="uploadStore.failedCount === 0" :size="16" class="text-emerald-400 shrink-0" aria-hidden="true" />
          <AlertCircle v-else :size="16" class="text-amber-400 shrink-0" aria-hidden="true" />
          <span class="font-semibold text-slate-200 truncate">{{ title }}</span>
        </div>

        <div class="flex items-center shrink-0">
          <button
            type="button"
            @click="isExpanded = !isExpanded"
            class="w-11 h-11 sm:w-8 sm:h-8 flex items-center justify-center text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            :title="isExpanded ? 'Hide file list' : 'Show file list'"
            :aria-label="isExpanded ? 'Hide file list' : 'Show file list'"
            :aria-expanded="isExpanded"
          >
            <ChevronDown v-if="isExpanded" :size="18" aria-hidden="true" />
            <ChevronUp v-else :size="18" aria-hidden="true" />
          </button>
          <!-- Close only once nothing is left to upload (Cancel all stops uploads) -->
          <button
            v-if="!hasWork"
            type="button"
            @click="uploadStore.clearCompleted"
            class="w-11 h-11 sm:w-8 sm:h-8 flex items-center justify-center text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Close"
            aria-label="Close upload window"
          >
            <X :size="18" aria-hidden="true" />
          </button>
        </div>
      </div>

      <!-- Overall progress -->
      <div class="px-4 py-3 bg-vault-900/80 border-b border-vault-800/80">
        <div class="flex items-center justify-between gap-2 text-xs text-slate-400 mb-1.5 font-mono">
          <span>{{ formatBytes(uploadStore.sentBytes) }} / {{ formatBytes(uploadStore.totalBytes) }}</span>
          <span v-if="uploadStore.isUploading && uploadStore.speed > 0" class="text-primary-300 font-medium truncate">
            {{ formatBytes(uploadStore.speed) }}/s • {{ formatEta(uploadStore.eta) }}
          </span>
          <span v-else>{{ uploadStore.overallProgress }}%</span>
        </div>
        <div
          class="w-full bg-vault-800 h-2 rounded-full overflow-hidden"
          role="progressbar"
          aria-label="Upload progress"
          :aria-valuenow="uploadStore.overallProgress"
          aria-valuemin="0"
          aria-valuemax="100"
        >
          <div
            class="h-full rounded-full transition-[width] duration-300"
            :class="uploadStore.isPaused ? 'bg-amber-500' : 'bg-linear-to-r from-primary-600 to-primary-400'"
            :style="{ width: `${uploadStore.overallProgress}%` }"
          ></div>
        </div>

        <!-- Primary actions: large, easy to tap on phones -->
        <div v-if="hasWork" class="mt-3 grid grid-cols-2 gap-2">
          <button
            v-if="!uploadStore.isPaused"
            type="button"
            @click="uploadStore.pause"
            class="min-h-11 sm:min-h-9 flex items-center justify-center gap-2 rounded-xl bg-vault-800 hover:bg-vault-700 text-slate-100 font-medium transition-colors"
          >
            <Pause :size="16" aria-hidden="true" /> Pause
          </button>
          <button
            v-else
            type="button"
            @click="uploadStore.resume"
            class="min-h-11 sm:min-h-9 flex items-center justify-center gap-2 rounded-xl bg-primary-600 hover:bg-primary-500 text-white font-medium transition-colors"
          >
            <Play :size="16" aria-hidden="true" /> Resume
          </button>
          <button
            type="button"
            @click="uploadStore.abortAll"
            class="min-h-11 sm:min-h-9 flex items-center justify-center gap-2 rounded-xl bg-vault-800 hover:bg-rose-600 text-rose-300 hover:text-white font-medium transition-colors"
          >
            <Ban :size="16" aria-hidden="true" /> Cancel all
          </button>
        </div>
        <p v-if="uploadStore.isPaused && hasWork" class="mt-2 text-xs text-slate-400">
          Files that were mid-upload will start over when you resume.
        </p>
      </div>

      <!-- File list -->
      <ul v-if="isExpanded" class="max-h-[30vh] sm:max-h-56 overflow-y-auto divide-y divide-vault-850/60 p-1">
        <li
          v-for="task in visibleTasks"
          :key="task.id"
          class="pl-3 pr-1 py-1.5 flex items-center justify-between gap-2 rounded-lg"
        >
          <div class="flex flex-col min-w-0 flex-1">
            <span class="text-slate-200 font-medium truncate text-sm sm:text-xs" :title="task.name">
              {{ task.name }}
            </span>
            <div class="flex items-center gap-2 text-xs sm:text-[11px] text-slate-400 mt-0.5">
              <span>{{ formatBytes(task.totalBytes) }}</span>
              <span v-if="task.status === 'uploading'">{{ task.progress }}%</span>
              <span v-else-if="task.status === 'completed'" class="text-emerald-400">Completed</span>
              <span v-else-if="task.status === 'skipped'" class="text-amber-400">Skipped</span>
              <span v-else-if="task.status === 'failed'" class="text-rose-400">{{ task.error || 'Failed' }}</span>
              <span v-else-if="uploadStore.isPaused" class="text-amber-300">Paused</span>
              <span v-else>Waiting…</span>
            </div>
            <div v-if="task.status === 'uploading'" class="w-full bg-vault-800 h-1 rounded-full overflow-hidden mt-1">
              <div class="bg-primary-500 h-full rounded-full transition-[width] duration-150" :style="{ width: `${task.progress}%` }"></div>
            </div>
          </div>

          <button
            v-if="task.status === 'uploading' || task.status === 'pending'"
            type="button"
            @click="uploadStore.abortTask(task.id)"
            class="w-11 h-11 sm:w-8 sm:h-8 shrink-0 flex items-center justify-center text-slate-400 hover:text-rose-400 rounded-lg transition-colors"
            title="Cancel this file"
            :aria-label="`Cancel ${task.name}`"
          >
            <X :size="16" aria-hidden="true" />
          </button>
        </li>
        <li v-if="hiddenCount" class="px-3 py-2 text-xs text-slate-400">+ {{ hiddenCount }} more files</li>
      </ul>
    </section>
  </transition>
</template>
