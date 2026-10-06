<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import type { FileItem, VideoMetadata } from '../../types'
import { api } from '../../api/client'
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
  Sparkles
} from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

type StreamMode = 'auto' | 'direct' | 'stream_fast' | 'stream_720p' | 'stream_480p'

const currentMode = ref<StreamMode>('auto')
const metadata = ref<VideoMetadata | null>(null)
const isLoadingMeta = ref(true)
const isBuffering = ref(true)
const hasError = ref(false)
const errorMessage = ref('')
const isModeDropdownOpen = ref(false)

// Background optimization state
const isOptimizing = ref(false)
const optimizeSuccess = ref(false)
const optimizeMessage = ref('')

const videoRef = ref<HTMLVideoElement | null>(null)

// Check if file is non-native format (MKV, AVI, etc.)
const ext = computed(() => {
  const parts = props.item.name.toLowerCase().split('.')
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
  if (isKnownIncompatibleContainer.value) {
    return 'stream_fast'
  }
  if (metadata.value?.needs_stream) {
    return 'stream_fast'
  }
  // Large files (>80MB) that aren't faststart start much faster via stream_fast
  if ((props.item.size || 0) > 80 * 1024 * 1024 && metadata.value && !metadata.value.is_faststart) {
    return 'stream_fast'
  }
  return 'direct'
})

const videoSrc = computed(() => {
  const p = encodeURIComponent(props.item.path)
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

onMounted(async () => {
  try {
    isLoadingMeta.value = true
    const meta = await api.getVideoInfo(props.item.path)
    metadata.value = meta
  } catch (err) {
    console.warn('Could not probe video metadata:', err)
  } finally {
    isLoadingMeta.value = false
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
  // 1. If direct play errored on a non-stream mode, automatically switch to fast stream
  if (effectiveMode.value === 'direct') {
    console.info('Direct playback failed, switching to Fast Stream...')
    setMode('stream_fast')
    return
  }
  // 2. If fast stream remux errored (e.g. mobile Safari unable to decode raw container timestamps), auto-fallback to 720p transcode!
  if (effectiveMode.value === 'stream_fast') {
    console.info('Fast stream remux failed on this device, auto-fallback to 720p Mobile Stream...')
    setMode('stream_720p')
    return
  }
  isBuffering.value = false
  hasError.value = true
  errorMessage.value = 'Playback failed. Your browser cannot decode this format directly. Try 720p mobile transcode below.'
}

async function triggerOptimize() {
  if (isOptimizing.value) return
  isOptimizing.value = true
  optimizeSuccess.value = false
  optimizeMessage.value = ''
  try {
    const res = await api.optimizeVideo(props.item.path)
    optimizeSuccess.value = true
    optimizeMessage.value = `Creating optimized web MP4 (${res.target}) in background...`
    setTimeout(() => {
      optimizeMessage.value = ''
    }, 6000)
  } catch (err: any) {
    optimizeMessage.value = err?.message || 'Failed to start optimization'
  } finally {
    isOptimizing.value = false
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
          <h3 class="text-xs sm:text-sm font-semibold text-white truncate max-w-[140px] sm:max-w-xs md:max-w-md" :title="item.name">
            {{ item.name }}
          </h3>
          <span class="text-[11px] text-slate-400 truncate flex items-center gap-1.5">
            <span>{{ formatBytes(item.size || 0) }}</span>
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
            class="absolute right-0 mt-1.5 w-60 bg-vault-900 border border-vault-700/80 rounded-xl shadow-2xl p-1.5 text-xs text-slate-200 select-none z-50 divide-y divide-vault-800/80 animate-in fade-in zoom-in-95 duration-100"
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

        <!-- Optimize Button (Desktop / Tablet) -->
        <button
          v-if="isKnownIncompatibleContainer || (metadata && (!metadata.is_faststart || metadata.needs_stream))"
          @click="triggerOptimize"
          :disabled="isOptimizing"
          class="hidden sm:flex items-center gap-1.5 px-2.5 py-1.5 bg-vault-900 hover:bg-vault-850 border border-vault-750 text-purple-300 hover:text-purple-200 rounded-lg text-xs font-medium transition-colors"
          title="Create permanent web-optimized MP4"
        >
          <RefreshCw v-if="isOptimizing" :size="14" class="animate-spin text-purple-400" />
          <Sparkles v-else :size="14" class="text-purple-400" />
          <span>{{ isOptimizing ? 'Optimizing...' : 'Optimize Video' }}</span>
        </button>

        <!-- Download Original -->
        <a
          :href="`/api/fs/raw?path=${encodeURIComponent(item.path)}`"
          :download="item.name"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Download Original Video"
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

    <!-- Optimization Banner Notification -->
    <div
      v-if="optimizeMessage"
      class="bg-purple-950/90 border-b border-purple-800/80 px-4 py-2 text-xs text-purple-200 flex items-center justify-between z-20 animate-in fade-in"
    >
      <div class="flex items-center gap-2">
        <Sparkles :size="15" class="text-purple-400 shrink-0" />
        <span>{{ optimizeMessage }}</span>
      </div>
      <button @click="optimizeMessage = ''" class="p-1 hover:text-white">
        <X :size="14" />
      </button>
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
            <button
              v-if="!isOptimizing && !optimizeSuccess"
              @click="triggerOptimize"
              class="w-full px-4 py-2.5 bg-purple-600 hover:bg-purple-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Sparkles :size="15" />
              <span>Convert to Web-Optimized MP4</span>
            </button>
            <a
              :href="`/api/fs/raw?path=${encodeURIComponent(item.path)}`"
              :download="item.name"
              class="w-full px-4 py-2 bg-vault-800 hover:bg-vault-700 text-slate-200 rounded-xl text-xs font-medium flex items-center justify-center gap-1.5 transition-colors"
            >
              <Download :size="15" />
              <span>Download Original</span>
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
