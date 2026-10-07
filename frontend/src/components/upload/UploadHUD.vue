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
  Loader2
} from 'lucide-vue-next'

const uploadStore = useUploadStore()
const isExpanded = ref(true)

// Big folder uploads can queue thousands of files; render only the most
// relevant rows (active and failed first) to keep the page responsive.
const MAX_ROWS = 100
const order: Record<string, number> = { uploading: 0, failed: 1, pending: 2, skipped: 3, completed: 4 }
const visibleTasks = computed(() =>
  [...uploadStore.queue].sort((a, b) => order[a.status] - order[b.status]).slice(0, MAX_ROWS)
)
const hiddenCount = computed(() => Math.max(0, uploadStore.queue.length - MAX_ROWS))

function formatEta(seconds: number): string {
  if (seconds <= 0) return 'calculating...'
  if (seconds < 60) return `${seconds}s left`
  const mins = Math.floor(seconds / 60)
  const secs = seconds % 60
  return `${mins}m ${secs}s left`
}
</script>

<template>
  <transition
    enter-active-class="transform transition ease-out duration-300"
    enter-from-class="translate-y-16 opacity-0"
    enter-to-class="translate-y-0 opacity-100"
    leave-active-class="transform transition ease-in duration-200"
    leave-from-class="translate-y-0 opacity-100"
    leave-to-class="translate-y-16 opacity-0"
  >
    <div
      v-if="uploadStore.isVisible"
      class="fixed bottom-[max(1rem,env(safe-area-inset-bottom))] left-3 right-3 sm:left-auto sm:right-5 z-40 sm:w-96 bg-vault-900/95 backdrop-blur-xl border border-vault-700/80 rounded-2xl shadow-2xl shadow-black/80 overflow-hidden select-none flex flex-col text-xs"
    >
      <!-- HUD Header -->
      <div class="px-4 py-2.5 sm:py-3 bg-vault-850/80 border-b border-vault-800 flex items-center justify-between">
        <div class="flex items-center gap-2.5">
          <Loader2
            v-if="uploadStore.isUploading"
            :size="16"
            class="text-primary-400 animate-spin"
          />
          <CheckCircle2
            v-else-if="uploadStore.pendingCount === 0 && uploadStore.failedCount === 0"
            :size="16"
            class="text-emerald-400"
          />
          <AlertCircle
            v-else
            :size="16"
            class="text-amber-400"
          />

          <span class="font-semibold text-slate-200">
            {{ uploadStore.isUploading ? `Uploading (${uploadStore.completedCount}/${uploadStore.totalCount})` : uploadStore.failedCount ? `Finished · ${uploadStore.failedCount} not uploaded` : 'Uploads Finished' }}
          </span>
        </div>

        <div class="flex items-center gap-1">
          <button
            v-if="uploadStore.pendingCount > 0"
            @click="uploadStore.abortAll"
            class="px-2.5 py-1.5 text-rose-300 hover:text-white hover:bg-rose-600 rounded-lg transition-colors font-medium"
            title="Cancel all uploads"
            aria-label="Cancel all uploads"
          >
            Cancel all
          </button>
          <button
            @click="isExpanded = !isExpanded"
            class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Expand/Collapse"
            :aria-label="isExpanded ? 'Collapse upload list' : 'Expand upload list'"
            :aria-expanded="isExpanded"
          >
            <ChevronDown v-if="isExpanded" :size="15" />
            <ChevronUp v-else :size="15" />
          </button>
          <button
            @click="uploadStore.clearCompleted"
            class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Dismiss"
            aria-label="Dismiss finished uploads"
          >
            <X :size="15" />
          </button>
        </div>
      </div>

      <!-- Overall Progress & Speed Metrics -->
      <div class="p-3 bg-vault-900/80 border-b border-vault-800/80">
        <div class="flex items-center justify-between text-[11px] text-slate-400 mb-1.5 font-mono">
          <span>{{ formatBytes(uploadStore.sentBytes) }} / {{ formatBytes(uploadStore.totalBytes) }}</span>
          <span v-if="uploadStore.isUploading && uploadStore.speed > 0" class="text-primary-400 font-medium">
            {{ formatBytes(uploadStore.speed) }}/s • {{ formatEta(uploadStore.eta) }}
          </span>
          <span v-else>{{ uploadStore.overallProgress }}%</span>
        </div>

        <div class="w-full bg-vault-800 h-2 rounded-full overflow-hidden">
          <div
            class="bg-linear-to-r from-primary-600 to-indigo-400 h-full rounded-full transition-all duration-300"
            :style="{ width: `${uploadStore.overallProgress}%` }"
          ></div>
        </div>
      </div>

      <!-- Detailed File List (Expandable) -->
      <div v-if="isExpanded" class="max-h-48 sm:max-h-56 overflow-y-auto divide-y divide-vault-850/60 p-1">
        <div
          v-for="task in visibleTasks"
          :key="task.id"
          class="px-3 py-2 flex items-center justify-between gap-2 hover:bg-vault-850/40 rounded-lg group"
        >
          <div class="flex flex-col min-w-0 flex-1">
            <span class="text-slate-300 font-medium truncate text-[11px]" :title="task.name">
              {{ task.name }}
            </span>
            <div class="flex items-center gap-2 text-[10px] text-slate-500 mt-0.5">
              <span>{{ formatBytes(task.totalBytes) }}</span>
              <span v-if="task.status === 'uploading'">{{ task.progress }}%</span>
              <span v-else-if="task.status === 'completed'" class="text-emerald-400">Completed</span>
              <span v-else-if="task.status === 'skipped'" class="text-amber-400">Skipped</span>
              <span v-else-if="task.status === 'failed'" class="text-rose-400">{{ task.error || 'Failed' }}</span>
              <span v-else class="text-slate-500">Waiting...</span>
            </div>
            <!-- Individual progress line -->
            <div
              v-if="task.status === 'uploading'"
              class="w-full bg-vault-800 h-1 rounded-full overflow-hidden mt-1"
            >
              <div
                class="bg-primary-500 h-full rounded-full transition-all duration-150"
                :style="{ width: `${task.progress}%` }"
              ></div>
            </div>
          </div>

          <!-- Abort task button -->
          <button
            v-if="task.status === 'uploading' || task.status === 'pending'"
            @click="uploadStore.abortTask(task.id)"
            class="p-1.5 text-slate-400 hover:text-rose-400 rounded-sm transition-colors"
            title="Cancel this file"
            :aria-label="`Cancel ${task.name}`"
          >
            <X :size="13" />
          </button>
        </div>
        <p v-if="hiddenCount" class="px-3 py-2 text-[11px] text-slate-400">
          + {{ hiddenCount }} more files
        </p>
      </div>
    </div>
  </transition>
</template>
