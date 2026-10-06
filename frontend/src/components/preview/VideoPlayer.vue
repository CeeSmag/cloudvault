<script setup lang="ts">
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import type { FileItem, VideoMetadata } from '../../types'
import { api } from '../../api/client'
import { useOptimizeStore } from '../../stores/optimize'
import { formatBytes } from '../../utils'
import {
  Download,
  X,
  Film,
  Zap,
  RefreshCw,
  AlertCircle,
  Check,
  ChevronDown,
  Sparkles,
  Loader2
} from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'change-item', item: FileItem): void
}>()

const optimizeStore = useOptimizeStore()

type StreamMode = 'auto' | 'direct' | 'stream_fast' | 'stream_720p' | 'stream_480p'

// Internal reactive item tracking to keep UI and playback state completely in sync
const activeItem = ref<FileItem>({ ...props.item })

const currentMode = ref<StreamMode>('auto')
const metadata = ref<VideoMetadata | null>(null)
const isLoadingMeta = ref(true)
const isBuffering = ref(true)
const hasError = ref(false)
const errorMessage = ref('')
const isModeDropdownOpen = ref(false)

const videoRef = ref<HTMLVideoElement | null>(null)

// Check if currently playing file is already web-optimized
const isCurrentFileWebOptimized = computed(() => {
  return activeItem.value.name.toLowerCase().endsWith('_web.mp4')
})

// Background optimization state from store
const currentJob = computed(() => optimizeStore.getJob(activeItem.value.path))
const isJobConverting = computed(() => !isCurrentFileWebOptimized.value && currentJob.value?.status === 'converting')
const isJobReady = computed(() => {
  if (isCurrentFileWebOptimized.value) return false
  return (
    currentJob.value?.status === 'completed' ||
    currentJob.value?.status === 'exists' ||
    !!currentJob.value?.already_exists
  )
})

// Check if file is non-native format (MKV, AVI, etc.)
const ext = computed(() => {
  const parts = activeItem.value.name.toLowerCase().split('.')
  return parts.length > 1 ? parts.pop() || '' : ''
})

const isKnownIncompatibleContainer = computed(() => {
  return ['mkv', 'avi', 'flv', 'wmv', 'ts', 'vob'].includes(ext.value)
})

const effectiveMode = computed<StreamMode>(() => {
  if (currentMode.value !== 'auto') {
    return currentMode.value
  }
  // In auto mode:
  // 1. Web-optimized MP4 files ALWAYS direct play with FastStart native decode
  if (isCurrentFileWebOptimized.value) {
    return 'direct'
  }
  // 2. Incompatible containers default to fast remux stream
  if (isKnownIncompatibleContainer.value) {
    return 'stream_fast'
  }
  if (metadata.value?.needs_stream) {
    return 'stream_fast'
  }
  // 3. Large non-faststart files start faster via fast stream
  if ((activeItem.value.size || 0) > 80 * 1024 * 1024 && metadata.value && !metadata.value.is_faststart) {
    return 'stream_fast'
  }
  return 'direct'
})

const videoSrc = computed(() => {
  const p = encodeURIComponent(activeItem.value.path)
  switch (effectiveMode.value) {
    case 'stream_fast':
      return `/api/fs/video/stream?path=${p}&quality=original`
    case 'stream_720p':
      return `/api/fs/video/stream?path=${p}&quality=720p`
    case 'stream_480p':
      return `/api/fs/video/stream?path=${p}&quality=480p`
    case 'direct':
    default:
      return `/api/fs/raw?path=${p}`
  }
})

const modeLabel = computed(() => {
  switch (effectiveMode.value) {
    case 'stream_fast':
      return '⚡ Fast Stream (Instant)'
    case 'stream_720p':
      return '📱 720p (Mobile/Smooth)'
    case 'stream_480p':
      return '📶 480p (Data Saver)'
    case 'direct':
    default:
      return '📁 Direct Play (Raw)'
  }
})

const shortModeLabel = computed(() => {
  switch (effectiveMode.value) {
    case 'stream_fast':
      return 'Fast'
    case 'stream_720p':
      return '720p'
    case 'stream_480p':
      return '480p'
    case 'direct':
    default:
      return 'Direct'
  }
})

function formatEta(seconds?: number): string {
  if (!seconds || seconds <= 0) return 'calculating...'
  if (seconds < 60) return `~${seconds}s left`
  const mins = Math.floor(seconds / 60)
  const secs = seconds % 60
  return `~${mins}m ${secs}s left`
}

async function loadFile(item: FileItem, preferredMode: StreamMode = 'auto') {
  activeItem.value = { ...item }
  hasError.value = false
  errorMessage.value = ''
  isBuffering.value = true
  currentMode.value = item.name.toLowerCase().endsWith('_web.mp4') ? 'direct' : preferredMode
  metadata.value = null
  isLoadingMeta.value = true

  if (!item.name.toLowerCase().endsWith('_web.mp4')) {
    optimizeStore.checkStatus(item.path).catch(() => {})
  }

  try {
    const meta = await api.getVideoInfo(item.path)
    metadata.value = meta
  } catch (err) {
    console.warn('Could not probe video metadata:', err)
  } finally {
    isLoadingMeta.value = false
  }

  await nextTick()
  if (videoRef.value) {
    videoRef.value.load()
    videoRef.value.play().catch((e) => {
      console.info('Autoplay deferred or waiting for user interaction:', e)
    })
  }
}

// Watch for external item changes (e.g. user navigation)
watch(
  () => props.item,
  (newItem) => {
    if (newItem && newItem.path !== activeItem.value.path) {
      loadFile(newItem)
    }
  },
  { deep: true }
)

onMounted(() => {
  loadFile(props.item)
})

onBeforeUnmount(() => {
  if (videoRef.value) {
    videoRef.value.pause()
    videoRef.value.src = ''
    videoRef.value.load()
  }
})

function setMode(mode: StreamMode) {
  currentMode.value = mode
  isModeDropdownOpen.value = false
  hasError.value = false
  isBuffering.value = true
  if (videoRef.value) {
    videoRef.value.load()
    videoRef.value.play().catch(() => {})
  }
}

function handleVideoError() {
  console.warn('Video error on mode:', effectiveMode.value, 'for file:', activeItem.value.name)
  // 1. If direct play errored on a non-stream mode:
  if (effectiveMode.value === 'direct') {
    if (!isCurrentFileWebOptimized.value) {
      console.info('Direct playback failed, switching to Fast Stream...')
      setMode('stream_fast')
      return
    } else {
      console.info('Direct MP4 playback failed, fallback to 720p Mobile Stream...')
      setMode('stream_720p')
      return
    }
  }
  // 2. If fast stream remux errored:
  if (effectiveMode.value === 'stream_fast') {
    console.info('Fast stream remux failed on this device, auto-fallback to 720p Mobile Stream...')
    setMode('stream_720p')
    return
  }
  isBuffering.value = false
  hasError.value = true
  errorMessage.value = 'Playback failed. Your browser cannot decode this format directly. Try 720p or 480p mobile stream below.'
}

async function playOptimizedVersion() {
  const job = currentJob.value
  const targetPath = job?.dest_path || job?.target_path
  const targetName = job?.dest_filename || job?.target || `${activeItem.value.name}_web.mp4`
  if (!targetPath) return

  // 1. Reset error state immediately so error modal vanishes!
  hasError.value = false
  errorMessage.value = ''
  currentMode.value = 'direct'
  isBuffering.value = true

  // 2. Fetch real file properties (size) in background
  let realSize = activeItem.value.size || 0
  try {
    const prop = await api.getProperties(targetPath)
    if (prop && prop.size) realSize = prop.size
  } catch {}

  const newItem: FileItem = {
    name: targetName,
    path: targetPath,
    is_dir: false,
    size: realSize,
    mime_type: 'video/mp4',
    created_at: Date.now(),
    modified_at: Date.now(),
    permissions: '-rw-r--r--'
  }

  activeItem.value = newItem
  emit('change-item', newItem)

  // 3. User gesture synchronous play!
  if (videoRef.value) {
    videoRef.value.src = `/api/fs/raw?path=${encodeURIComponent(targetPath)}`
    videoRef.value.load()
    videoRef.value.play().catch((err) => {
      console.warn('Direct play catch:', err)
    })
  }

  // 4. Update metadata in background
  api.getVideoInfo(targetPath).then((m) => {
    metadata.value = m
  }).catch(() => {})
}

async function triggerOptimize() {
  if (isJobConverting.value) return
  try {
    const job = await optimizeStore.startOptimization(activeItem.value.path)
    if (job.status === 'exists' || job.already_exists) {
      playOptimizedVersion()
    }
  } catch (err: any) {
    console.warn('Could not start optimization:', err)
  }
}
</script>

<template>
  <div class="fixed inset-0 z-50 flex flex-col bg-black/95 backdrop-blur-xl select-none">
    <!-- Top Bar -->
    <div class="h-14 sm:h-16 px-3 sm:px-6 flex items-center justify-between border-b border-vault-850/80 bg-vault-950/80 z-20 pt-[env(safe-area-inset-top)] gap-2">
      <!-- Title & Details -->
      <div class="flex items-center gap-2.5 sm:gap-3 min-w-0 flex-1">
        <Film :size="18" class="text-purple-400 shrink-0" />
        <div class="flex flex-col min-w-0">
          <h3 class="text-xs sm:text-sm font-semibold text-white truncate max-w-[140px] sm:max-w-xs md:max-w-md" :title="activeItem.name">
            {{ activeItem.name }}
          </h3>
          <span class="text-[11px] text-slate-400 truncate flex items-center gap-1.5">
            <span>{{ formatBytes(activeItem.size || 0) }}</span>
            <span v-if="metadata?.duration" class="text-slate-500">• {{ Math.floor(metadata.duration / 60) }}m {{ Math.floor(metadata.duration % 60) }}s</span>
            <span v-if="metadata?.video_codec" class="text-slate-500 hidden sm:inline">• {{ metadata.video_codec.toUpperCase() }}</span>
          </span>
        </div>
      </div>

      <!-- Center & Right Controls -->
      <div class="flex items-center gap-1.5 sm:gap-2 shrink-0">
        <!-- Stream Mode Selector -->
        <div class="relative">
          <button
            @click="isModeDropdownOpen = !isModeDropdownOpen"
            class="px-2.5 py-1.5 bg-vault-900 hover:bg-vault-850 border border-vault-750 rounded-lg text-xs font-medium text-slate-200 hover:text-white flex items-center gap-1.5 transition-colors shadow-sm"
            title="Change video stream mode"
          >
            <Zap v-if="effectiveMode.startsWith('stream')" :size="14" class="text-amber-400 shrink-0" />
            <Film v-else :size="14" class="text-primary-400 shrink-0" />
            <span class="hidden sm:inline">{{ modeLabel }}</span>
            <span class="sm:hidden">{{ shortModeLabel }}</span>
            <ChevronDown :size="13" class="text-slate-400 shrink-0" />
          </button>

          <!-- Mode Dropdown Backdrop -->
          <div
            v-if="isModeDropdownOpen"
            class="fixed inset-0 z-40"
            @click="isModeDropdownOpen = false"
          />

          <!-- Mode Dropdown Menu -->
          <div
            v-if="isModeDropdownOpen"
            class="absolute right-0 mt-1.5 w-60 bg-vault-900 border border-vault-750 rounded-xl shadow-2xl p-1.5 text-xs text-slate-200 select-none z-50 divide-y divide-vault-800/80 animate-in fade-in zoom-in-95 duration-100"
          >
            <div class="px-2.5 py-1.5 text-[10px] font-semibold uppercase tracking-wider text-slate-400">
              Playback Quality & Speed
            </div>

            <div class="py-1 space-y-0.5">
              <button
                @click="setMode('stream_fast')"
                class="w-full flex items-center justify-between px-2.5 py-2 rounded-lg hover:bg-vault-800 text-left transition-colors"
                :class="effectiveMode === 'stream_fast' ? 'bg-vault-800 text-amber-300 font-semibold' : 'text-slate-300'"
              >
                <div>
                  <div class="flex items-center gap-1.5 font-medium">
                    <Zap :size="13" class="text-amber-400" />
                    <span>Fast Stream (Remux)</span>
                  </div>
                  <div class="text-[10px] text-slate-400">Instant startup for large files & MKV</div>
                </div>
                <Check v-if="effectiveMode === 'stream_fast'" :size="15" class="text-amber-400 shrink-0" />
              </button>

              <button
                @click="setMode('direct')"
                class="w-full flex items-center justify-between px-2.5 py-2 rounded-lg hover:bg-vault-800 text-left transition-colors"
                :class="effectiveMode === 'direct' ? 'bg-vault-800 text-primary-300 font-semibold' : 'text-slate-300'"
              >
                <div>
                  <div class="font-medium">Direct Play (Raw File)</div>
                  <div class="text-[10px] text-slate-400">Plays original un-transcoded file</div>
                </div>
                <Check v-if="effectiveMode === 'direct'" :size="15" class="text-primary-400 shrink-0" />
              </button>

              <button
                @click="setMode('stream_720p')"
                class="w-full flex items-center justify-between px-2.5 py-2 rounded-lg hover:bg-vault-800 text-left transition-colors"
                :class="effectiveMode === 'stream_720p' ? 'bg-vault-800 text-emerald-300 font-semibold' : 'text-slate-300'"
              >
                <div>
                  <div class="font-medium">720p Mobile Stream</div>
                  <div class="text-[10px] text-slate-400">Low buffering on cellular / Wi-Fi</div>
                </div>
                <Check v-if="effectiveMode === 'stream_720p'" :size="15" class="text-emerald-400 shrink-0" />
              </button>

              <button
                @click="setMode('stream_480p')"
                class="w-full flex items-center justify-between px-2.5 py-2 rounded-lg hover:bg-vault-800 text-left transition-colors"
                :class="effectiveMode === 'stream_480p' ? 'bg-vault-800 text-sky-300 font-semibold' : 'text-slate-300'"
              >
                <div>
                  <div class="font-medium">480p Data Saver</div>
                  <div class="text-[10px] text-slate-400">Smooth playback on weak networks</div>
                </div>
                <Check v-if="effectiveMode === 'stream_480p'" :size="15" class="text-sky-400 shrink-0" />
              </button>
            </div>
          </div>
        </div>

        <!-- Optimize Button / Status (Desktop / Tablet) -->
        <button
          v-if="!isCurrentFileWebOptimized && isJobReady"
          @click="playOptimizedVersion"
          class="hidden sm:flex items-center gap-1.5 px-2.5 py-1.5 bg-purple-900/60 hover:bg-purple-800 border border-purple-700 text-purple-200 rounded-lg text-xs font-medium transition-colors shadow-sm"
          title="Play web-optimized MP4"
        >
          <Sparkles :size="14" class="text-purple-400" />
          <span>Play Web MP4</span>
        </button>

        <div
          v-else-if="!isCurrentFileWebOptimized && isJobConverting"
          class="hidden sm:flex items-center gap-1.5 px-2.5 py-1.5 bg-purple-950/70 border border-purple-800 text-purple-300 rounded-lg text-xs font-mono"
        >
          <Loader2 :size="14" class="animate-spin text-purple-400" />
          <span>Converting: {{ currentJob?.progress?.toFixed(0) || 0 }}%</span>
        </div>

        <button
          v-else-if="!isCurrentFileWebOptimized && (isKnownIncompatibleContainer || (metadata && (!metadata.is_faststart || metadata.needs_stream)))"
          @click="triggerOptimize"
          class="hidden sm:flex items-center gap-1.5 px-2.5 py-1.5 bg-vault-900 hover:bg-vault-850 border border-vault-750 text-purple-300 hover:text-purple-200 rounded-lg text-xs font-medium transition-colors"
          title="Create permanent web-optimized MP4"
        >
          <Sparkles :size="14" class="text-purple-400" />
          <span>Optimize Video</span>
        </button>

        <!-- Download Original -->
        <a
          :href="`/api/fs/raw?path=${encodeURIComponent(activeItem.path)}`"
          :download="activeItem.name"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Download Video File"
        >
          <Download :size="17" />
        </a>

        <!-- Close -->
        <button
          @click="emit('close')"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Close (Esc)"
        >
          <X :size="19" />
        </button>
      </div>
    </div>

    <!-- Video Stage -->
    <div class="flex-1 relative flex items-center justify-center p-2 sm:p-4 pb-[max(1rem,env(safe-area-inset-bottom))] overflow-hidden">
      <!-- Buffering / Loading Indicator Overlay -->
      <div
        v-if="isBuffering && !hasError"
        class="absolute inset-0 z-10 flex flex-col items-center justify-center pointer-events-none"
      >
        <div class="bg-vault-950/80 backdrop-blur-md px-5 py-4 rounded-2xl border border-vault-800 shadow-2xl flex flex-col items-center gap-3">
          <div class="w-8 h-8 rounded-full border-2 border-primary-500/30 border-t-primary-500 animate-spin" />
          <div class="text-center">
            <p class="text-xs font-semibold text-slate-200">
              {{ effectiveMode.startsWith('stream') ? 'Starting fast stream...' : 'Buffering video...' }}
            </p>
            <p class="text-[11px] text-slate-500 mt-0.5">
              {{ effectiveMode.startsWith('stream') ? 'Transcoding on-the-fly for instant playback' : 'Loading directly from vault' }}
            </p>
          </div>
        </div>
      </div>

      <!-- Playback Error Fallback Card (Centered Absolute Overlay) -->
      <div
        v-if="hasError"
        class="absolute inset-0 z-30 flex items-center justify-center p-4 bg-black/85 backdrop-blur-md"
      >
        <div class="bg-vault-900 border border-vault-700/80 rounded-2xl p-5 sm:p-6 max-w-sm w-full text-center shadow-2xl space-y-4 mx-auto animate-in fade-in zoom-in-95 duration-150">
          <div class="w-12 h-12 rounded-2xl bg-amber-950/80 border border-amber-800/80 flex items-center justify-center mx-auto text-amber-400">
            <AlertCircle :size="24" />
          </div>
          <div>
            <h4 class="text-sm font-semibold text-white">Browser Playback Issue</h4>
            <p class="text-xs text-slate-400 mt-1.5 leading-relaxed">
              {{ errorMessage }}
            </p>
          </div>
          <div class="flex flex-col gap-2 pt-2">
            <!-- 1. If Web-Optimized MP4 is already completed or exists -->
            <button
              v-if="!isCurrentFileWebOptimized && isJobReady"
              @click="playOptimizedVersion"
              class="w-full px-4 py-2.5 bg-gradient-to-r from-purple-600 to-indigo-600 hover:from-purple-500 hover:to-indigo-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-all shadow-lg shadow-purple-950/50"
            >
              <Sparkles :size="15" />
              <span>Play Web-Optimized MP4 (Ready)</span>
            </button>

            <!-- 2. If actively converting: Live In-Modal Progress Bar -->
            <div
              v-else-if="!isCurrentFileWebOptimized && isJobConverting"
              class="w-full bg-vault-950/90 border border-purple-500/50 rounded-xl p-3.5 space-y-2 text-left shadow-inner"
            >
              <div class="flex items-center justify-between text-xs">
                <span class="font-medium text-purple-300 flex items-center gap-1.5">
                  <Loader2 :size="13" class="animate-spin text-purple-400" />
                  Converting for Web Playback
                </span>
                <span class="font-mono text-purple-200 font-bold">
                  {{ currentJob?.progress?.toFixed(0) || 0 }}%
                </span>
              </div>
              <div class="w-full bg-vault-800 h-2 rounded-full overflow-hidden">
                <div
                  class="bg-gradient-to-r from-purple-600 to-indigo-400 h-full rounded-full transition-all duration-300"
                  :style="{ width: `${currentJob?.progress || 0}%` }"
                />
              </div>
              <div class="flex items-center justify-between text-[11px] text-slate-400 font-mono">
                <span>{{ currentJob?.speed || 'encoding' }}</span>
                <span>{{ formatEta(currentJob?.eta_seconds) }}</span>
              </div>
            </div>

            <!-- 3. If idle and not already web-optimized: Convert button -->
            <button
              v-else-if="!isCurrentFileWebOptimized"
              @click="triggerOptimize"
              class="w-full px-4 py-2.5 bg-purple-600 hover:bg-purple-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Sparkles :size="15" />
              <span>Convert to Web-Optimized MP4</span>
            </button>

            <!-- Transcode Stream buttons -->
            <button
              v-if="effectiveMode !== 'stream_720p'"
              @click="setMode('stream_720p')"
              class="w-full px-4 py-2.5 bg-emerald-600 hover:bg-emerald-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Zap :size="15" />
              <span>Play with 720p Mobile Stream</span>
            </button>
            <button
              v-else-if="effectiveMode !== 'stream_480p'"
              @click="setMode('stream_480p')"
              class="w-full px-4 py-2.5 bg-sky-600 hover:bg-sky-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Zap :size="15" />
              <span>Play with 480p Stream</span>
            </button>
            <button
              v-if="effectiveMode === 'direct'"
              @click="setMode('stream_fast')"
              class="w-full px-4 py-2.5 bg-primary-600 hover:bg-primary-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Zap :size="15" />
              <span>Play with Fast Stream</span>
            </button>

            <a
              :href="`/api/fs/raw?path=${encodeURIComponent(activeItem.path)}`"
              :download="activeItem.name"
              class="w-full px-4 py-2 bg-vault-800 hover:bg-vault-700 text-slate-200 rounded-xl text-xs font-medium flex items-center justify-center gap-1.5 transition-colors"
            >
              <Download :size="15" />
              <span>Download Video</span>
            </a>
          </div>
        </div>
      </div>

      <!-- The Native Video Element -->
      <video
        ref="videoRef"
        controls
        autoplay
        playsinline
        preload="auto"
        class="max-h-[82vh] max-w-full rounded-xl shadow-2xl border border-vault-800/60 bg-black transition-opacity duration-200"
        :class="{ 'opacity-60': isBuffering && !hasError, 'invisible': hasError }"
        :src="videoSrc"
        @waiting="isBuffering = true"
        @playing="isBuffering = false; hasError = false"
        @canplay="isBuffering = false"
        @seeking="isBuffering = true"
        @seeked="isBuffering = false"
        @error="handleVideoError"
      >
        Your browser does not support HTML5 video playback.
      </video>
    </div>
  </div>
</template>
