<script setup lang="ts">
import { computed } from 'vue'
import { useOptimizeStore } from '../../stores/optimize'
import { useUploadStore } from '../../stores/upload'
import { useFileStore } from '../../stores/files'
import type { OptimizeJob } from '../../types'
import {
  ChevronDown,
  ChevronUp,
  X,
  CheckCircle2,
  AlertCircle,
  Loader2,
  Sparkles,
  Play
} from 'lucide-vue-next'

const optimizeStore = useOptimizeStore()
const uploadStore = useUploadStore()
const fileStore = useFileStore()

const allJobsList = computed(() => Object.values(optimizeStore.jobs))

function formatEta(seconds?: number): string {
  if (!seconds || seconds <= 0) return 'calculating...'
  if (seconds < 60) return `${seconds}s left`
  const mins = Math.floor(seconds / 60)
  const secs = seconds % 60
  return `${mins}m ${secs}s left`
}

function handlePlayConverted(job: OptimizeJob) {
  fileStore.openPreview({
    name: job.dest_filename || 'video_web.mp4',
    path: job.dest_path,
    is_dir: false,
    size: 0,
    mime_type: 'video/mp4',
    created_at: Date.now(),
    modified_at: Date.now(),
    permissions: '-rw-r--r--'
  })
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
      v-if="optimizeStore.isHUDVisible && allJobsList.length > 0"
      class="fixed left-3 right-3 sm:left-auto sm:right-5 z-40 sm:w-96 bg-vault-900/95 backdrop-blur-xl border border-vault-700/80 rounded-2xl shadow-2xl shadow-black/80 overflow-hidden select-none flex flex-col text-xs transition-all duration-300"
      :class="uploadStore.isVisible ? 'bottom-[max(8.5rem,calc(env(safe-area-inset-bottom)+8rem))]' : 'bottom-[max(1rem,env(safe-area-inset-bottom))]'"
    >
      <!-- HUD Header -->
      <div class="px-4 py-2.5 sm:py-3 bg-vault-850/80 border-b border-vault-800 flex items-center justify-between">
        <div class="flex items-center gap-2.5">
          <Loader2
            v-if="optimizeStore.hasActiveJobs"
            :size="16"
            class="text-purple-400 animate-spin"
          />
          <CheckCircle2
            v-else-if="optimizeStore.hasCompletedJobs && !optimizeStore.failedJobs.length"
            :size="16"
            class="text-emerald-400"
          />
          <AlertCircle
            v-else
            :size="16"
            class="text-amber-400"
          />

          <span class="font-semibold text-slate-200 flex items-center gap-1.5">
            <Sparkles :size="13" class="text-purple-400" />
            <span v-if="optimizeStore.hasActiveJobs">
              Web Optimizing ({{ optimizeStore.activeJobs.length }})
            </span>
            <span v-else-if="optimizeStore.hasCompletedJobs">
              Conversion Complete
            </span>
            <span v-else>
              Optimization Notice
            </span>
          </span>
        </div>

        <div class="flex items-center gap-1">
          <button
            @click="optimizeStore.isHUDExpanded = !optimizeStore.isHUDExpanded"
            class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Expand/Collapse"
          >
            <ChevronDown v-if="optimizeStore.isHUDExpanded" :size="15" />
            <ChevronUp v-else :size="15" />
          </button>
          <button
            @click="optimizeStore.clearCompleted(); if (!optimizeStore.hasActiveJobs) optimizeStore.isHUDVisible = false"
            class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Dismiss"
          >
            <X :size="15" />
          </button>
        </div>
      </div>

      <!-- Overall Active Progress Bar (Shown when active) -->
      <div v-if="optimizeStore.hasActiveJobs" class="p-3 bg-vault-900/80 border-b border-vault-800/80">
        <div class="flex items-center justify-between text-[11px] text-slate-400 mb-1.5 font-mono">
          <span class="text-purple-300 font-medium">Converting video</span>
          <span v-if="optimizeStore.activeJobs[0]" class="text-purple-400 font-medium">
            {{ optimizeStore.activeJobs[0].speed || 'encoding' }} • {{ formatEta(optimizeStore.activeJobs[0].eta_seconds) }}
          </span>
          <span v-else>{{ optimizeStore.overallProgress }}%</span>
        </div>

        <div class="w-full bg-vault-800 h-2 rounded-full overflow-hidden">
          <div
            class="bg-linear-to-r from-purple-600 to-indigo-400 h-full rounded-full transition-all duration-300"
            :style="{ width: `${optimizeStore.overallProgress}%` }"
          ></div>
        </div>
      </div>

      <!-- Detailed Task List (Expandable) -->
      <div v-if="optimizeStore.isHUDExpanded" class="max-h-52 sm:max-h-60 overflow-y-auto divide-y divide-vault-850/60 p-1">
        <div
          v-for="job in allJobsList"
          :key="job.src_path"
          class="px-3 py-2.5 flex items-center justify-between gap-2 hover:bg-vault-850/40 rounded-lg group"
        >
          <div class="flex flex-col min-w-0 flex-1">
            <span class="text-slate-200 font-medium truncate text-[11px]" :title="job.dest_filename || job.src_path">
              {{ job.dest_filename || job.src_path }}
            </span>

            <div class="flex items-center gap-2 text-[10px] text-slate-400 mt-0.5 font-mono">
              <span v-if="job.status === 'converting'" class="text-purple-400 font-medium">
                {{ job.progress?.toFixed(0) || 0 }}% • {{ job.speed || 'encoding' }} • {{ formatEta(job.eta_seconds) }}
              </span>
              <span v-else-if="job.status === 'completed'" class="text-emerald-400 font-medium">
                Ready for smooth playback
              </span>
              <span v-else-if="job.status === 'failed'" class="text-rose-400">
                {{ job.error || 'Optimization failed' }}
              </span>
              <span v-else-if="job.status === 'cancelled'" class="text-slate-500">
                Cancelled
              </span>
              <span v-else class="text-slate-400">
                Ready
              </span>
            </div>

            <!-- Single job mini progress bar -->
            <div
              v-if="job.status === 'converting'"
              class="w-full bg-vault-800 h-1 rounded-full overflow-hidden mt-1.5"
            >
              <div
                class="bg-purple-500 h-full rounded-full transition-all duration-200"
                :style="{ width: `${job.progress || 0}%` }"
              ></div>
            </div>
          </div>

          <!-- Actions -->
          <div class="flex items-center gap-1.5 shrink-0">
            <!-- Play Button if completed -->
            <button
              v-if="job.status === 'completed' && job.dest_path"
              @click="handlePlayConverted(job)"
              class="px-2.5 py-1 bg-emerald-600 hover:bg-emerald-500 text-white rounded-lg text-[11px] font-semibold flex items-center gap-1 transition-colors shadow-xs"
              title="Play converted MP4"
            >
              <Play :size="12" class="fill-current" />
              <span>Play</span>
            </button>

            <!-- Abort Button if converting -->
            <button
              v-if="job.status === 'converting'"
              @click="optimizeStore.cancelJob(job.src_path)"
              class="p-1.5 text-slate-400 hover:text-rose-400 rounded-sm transition-colors"
              title="Cancel optimization"
            >
              <X :size="13" />
            </button>

            <!-- Dismiss completed/failed job -->
            <button
              v-else
              @click="optimizeStore.dismissJob(job.src_path)"
              class="p-1.5 text-slate-400 hover:text-white rounded-sm transition-colors"
              title="Dismiss"
            >
              <X :size="13" />
            </button>
          </div>
        </div>
      </div>
    </div>
  </transition>
</template>
