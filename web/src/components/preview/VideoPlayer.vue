<script setup lang="ts">
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import type Hls from 'hls.js'
import type { FileItem, VideoMetadata, SubtitleTrack } from '../../types'
import { api } from '../../api/client'
import { formatBytes } from '../../utils'
import {
  Download,
  X,
  Film,
  Zap,
  AlertCircle,
  Check,
  ChevronDown,
  Captions
} from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'change-item', item: FileItem): void
}>()

type StreamMode = 'auto' | 'direct' | 'stream_fast' | 'stream_720p' | 'stream_480p'

const activeItem = ref<FileItem>({ ...props.item })
const currentMode = ref<StreamMode>('auto')
const metadata = ref<VideoMetadata | null>(null)
const isLoadingMeta = ref(true)
const isBuffering = ref(true)
const hasError = ref(false)
const errorMessage = ref('')
const isModeDropdownOpen = ref(false)
const lastPlaybackTime = ref(0)

const videoRef = ref<HTMLVideoElement | null>(null)
let hlsInstance: Hls | null = null
let activeHLSPath: string | null = null

// Check if file is a container that browsers cannot direct-play natively
const ext = computed(() => {
  const parts = activeItem.value.name.toLowerCase().split('.')
  return parts.length > 1 ? parts.pop() || '' : ''
})

const isKnownIncompatibleContainer = computed(() => {
  return ['mkv', 'avi', 'flv', 'wmv', 'ts', 'vob', 'mov'].includes(ext.value)
})

const isDirectPlayUnsupported = computed(() => {
  if (isKnownIncompatibleContainer.value) {
    return true
  }
  if (metadata.value && metadata.value.can_direct_play === false) {
    return true
  }
  return false
})

const directPlayUnsupportedReason = computed(() => {
  const upperExt = ext.value ? `.${ext.value.toUpperCase()}` : 'this'
  if (isKnownIncompatibleContainer.value) {
    return `Direct Play (Raw File) is not supported for ${upperExt} files in your browser. Switch to Instant Stream (HLS) to play this video on the fly.`
  }
  if (metadata.value && metadata.value.can_direct_play === false) {
    const codecs = [metadata.value.video_codec, metadata.value.audio_codec]
      .filter(Boolean)
      .map((c) => c.toUpperCase())
      .join(' / ')
    const codecDetail = codecs ? ` (${codecs})` : ''
    return `Direct Play (Raw File) is not supported for this video's format${codecDetail} in your browser. Switch to Instant Stream (HLS) to play it on the fly.`
  }
  return 'Direct Play (Raw File) is not supported for this video in your browser. Switch to Instant Stream (HLS) to play it on the fly.'
})

const subtitleTracks = computed<SubtitleTrack[]>(() => {
  return metadata.value?.subtitles || []
})

const effectiveMode = computed<StreamMode>(() => {
  if (currentMode.value !== 'auto') {
    return currentMode.value
  }
  // 1. Incompatible containers (MKV, AVI, MOV, etc.) always stream via on-the-fly HLS
  if (isKnownIncompatibleContainer.value) {
    return 'stream_fast'
  }
  // 2. Probed metadata says it needs on-the-fly HLS streaming
  if (metadata.value) {
    if (metadata.value.can_direct_play === false || metadata.value.needs_stream) {
      return 'stream_fast'
    }
    if ((activeItem.value.size || 0) > 80 * 1024 * 1024 && !metadata.value.is_faststart) {
      return 'stream_fast'
    }
  }
  return 'direct'
})

const hlsQuality = computed<'original' | '720p' | '480p'>(() => {
  switch (effectiveMode.value) {
    case 'stream_720p':
      return '720p'
    case 'stream_480p':
      return '480p'
    default:
      return 'original'
  }
})

const modeLabel = computed(() => {
  switch (effectiveMode.value) {
    case 'stream_fast':
      return '⚡ Instant Stream (Original)'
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
      return 'Auto HLS'
    case 'stream_720p':
      return '720p'
    case 'stream_480p':
      return '480p'
    case 'direct':
    default:
      return 'Direct'
  }
})

function subtitleLabel(sub: SubtitleTrack): string {
  if (sub.title && sub.language) return `${sub.title} (${sub.language.toUpperCase()})`
  if (sub.title) return sub.title
  if (sub.language) return sub.language.toUpperCase()
  return `Track ${sub.index + 1}`
}

function destroyHls(stopServerSession = false) {
  if (hlsInstance) {
    hlsInstance.destroy()
    hlsInstance = null
  }
  if (stopServerSession && activeHLSPath) {
    const pathToStop = activeHLSPath
    activeHLSPath = null
    api.stopHLSStream(pathToStop)
  }
}

async function attachPlaybackSource(resumeTime = 0) {
  const videoEl = videoRef.value
  if (!videoEl) return

  destroyHls(false)
  hasError.value = false
  isBuffering.value = true

  if (effectiveMode.value === 'direct') {
    if (currentMode.value === 'direct' && isDirectPlayUnsupported.value) {
      isBuffering.value = false
      hasError.value = true
      errorMessage.value = directPlayUnsupportedReason.value
      videoEl.pause()
      videoEl.removeAttribute('src')
      videoEl.load()
      return
    }

    videoEl.src = api.getRawUrl(activeItem.value.path)
    videoEl.load()
    if (resumeTime > 0) {
      videoEl.currentTime = resumeTime
    }
    videoEl.play()?.catch((err: DOMException) => {
      if (err?.name === 'NotSupportedError') {
        handleVideoError()
      }
    })
    return
  }

  // On-the-fly HLS VOD streaming (works for MKV, AVI, HEVC, 10-bit, etc.)
  const m3u8Url = api.getHLSPlaylistUrl(activeItem.value.path, hlsQuality.value)
  activeHLSPath = activeItem.value.path

  try {
    const HlsClass = (await import('hls.js')).default
    if (HlsClass && HlsClass.isSupported()) {
      const hls = new HlsClass({
        maxBufferLength: 30,
        maxMaxBufferLength: 60,
        startPosition: resumeTime > 0 ? resumeTime : -1
      })
      hlsInstance = hls

      hls.on(HlsClass.Events.MANIFEST_PARSED, () => {
        videoEl.play()?.catch(() => {})
      })

      hls.on(HlsClass.Events.ERROR, (_event, data) => {
        if (!data.fatal) return
        if (data.response?.code === 507) {
          handleNoRoom()
          return
        }
        if (data.type === HlsClass.ErrorTypes.MEDIA_ERROR) {
          hls.recoverMediaError()
        } else {
          handleVideoError()
        }
      })

      hls.loadSource(m3u8Url)
      hls.attachMedia(videoEl)
      return
    }
  } catch {
    // Fall through to native HLS (iOS Safari / WebKit)
  }

  // Native HLS support (iOS Safari, iPadOS, macOS Safari)
  videoEl.src = m3u8Url
  videoEl.load()
  if (resumeTime > 0) {
    const onLoadedMeta = () => {
      videoEl.currentTime = resumeTime
      videoEl.removeEventListener('loadedmetadata', onLoadedMeta)
    }
    videoEl.addEventListener('loadedmetadata', onLoadedMeta)
  }
  videoEl.play()?.catch(() => {})
}

async function loadFile(item: FileItem, preferredMode: StreamMode = 'auto') {
  destroyHls(true)
  activeItem.value = { ...item }
  hasError.value = false
  errorMessage.value = ''
  isBuffering.value = true
  noRoom.value = false
  currentMode.value = preferredMode
  metadata.value = null
  isLoadingMeta.value = true
  lastPlaybackTime.value = 0

  try {
    const meta = await api.getVideoInfo(item.path)
    metadata.value = meta
  } catch (err) {
    console.warn('Could not probe video metadata:', err)
  } finally {
    isLoadingMeta.value = false
  }

  await nextTick()
  await attachPlaybackSource(0)
}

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
  destroyHls(true)
  if (videoRef.value) {
    videoRef.value.pause()
    videoRef.value.removeAttribute('src')
    videoRef.value.load()
  }
})

async function setMode(mode: StreamMode) {
  const currentVideoTime = videoRef.value?.currentTime || 0
  if (currentVideoTime > 0) {
    lastPlaybackTime.value = currentVideoTime
  }
  const resumeTime = currentVideoTime > 0 ? currentVideoTime : lastPlaybackTime.value
  currentMode.value = mode
  isModeDropdownOpen.value = false
  await attachPlaybackSource(resumeTime)
}

function handleTimeUpdate() {
  if (videoRef.value && videoRef.value.currentTime > 0) {
    lastPlaybackTime.value = videoRef.value.currentTime
  }
}

const NO_ROOM_MESSAGE =
  "The server's disk is too full to prepare this video. Free some space on the server, or download the file."

// Set when the server answered 507: its disk is down to the reserve, so it
// cannot prepare (transcode) the video.
const noRoom = ref(false)

/**
 * The server has no disk room to prepare the video. Lower qualities need room
 * too, so they are not tried; playing the file as it is stored needs none,
 * so that is tried when the format allows it.
 */
function handleNoRoom() {
  noRoom.value = true
  destroyHls(true)
  const mayPlayDirectly = metadata.value?.can_direct_play !== false && !isKnownIncompatibleContainer.value
  if (mayPlayDirectly && currentMode.value !== 'direct') {
    setMode('direct')
    return
  }
  isBuffering.value = false
  hasError.value = true
  errorMessage.value = NO_ROOM_MESSAGE
}

function handleVideoError() {
  if (isLoadingMeta.value || hasError.value) return
  // Direct play was the way around a full disk, and it failed too.
  if (noRoom.value && effectiveMode.value === 'direct') {
    isBuffering.value = false
    hasError.value = true
    errorMessage.value = NO_ROOM_MESSAGE
    return
  }
  console.warn('Video error on mode:', effectiveMode.value, 'for file:', activeItem.value.name)

  // 1. If initial automatic direct play failed, switch to on-the-fly HLS stream automatically
  if (effectiveMode.value === 'direct' && currentMode.value === 'auto') {
    setMode('stream_fast')
    return
  }
  // 2. If user explicitly selected Direct Play and it failed, show the unsupported error card
  if (effectiveMode.value === 'direct') {
    isBuffering.value = false
    hasError.value = true
    errorMessage.value = directPlayUnsupportedReason.value
    return
  }
  // 3. If original quality HLS stream failed, try 720p HLS stream
  if (effectiveMode.value === 'stream_fast') {
    setMode('stream_720p')
    return
  }
  isBuffering.value = false
  hasError.value = true
  errorMessage.value = 'Playback failed. Try switching to 720p or 480p stream below, or download the file directly.'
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
            <span v-if="subtitleTracks.length > 0" class="text-purple-400 hidden sm:inline-flex items-center gap-1">
              • <Captions :size="12" /> {{ subtitleTracks.length }} CC
            </span>
          </span>
        </div>
      </div>

      <!-- Center & Right Controls -->
      <div class="flex items-center gap-1.5 sm:gap-2 shrink-0">
        <!-- Stream Mode Selector -->
        <div class="relative">
          <button
            @click="isModeDropdownOpen = !isModeDropdownOpen"
            class="px-2.5 py-1.5 bg-vault-900 hover:bg-vault-850 border border-vault-750 rounded-lg text-xs font-medium text-slate-200 hover:text-white flex items-center gap-1.5 transition-colors shadow-xs"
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
                    <span>Instant Stream (HLS)</span>
                  </div>
                  <div class="text-[10px] text-slate-400">Plays MKV & any format on the fly</div>
                </div>
                <Check v-if="effectiveMode === 'stream_fast'" :size="15" class="text-amber-400 shrink-0" />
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

              <button
                @click="setMode('direct')"
                class="w-full flex items-center justify-between px-2.5 py-2 rounded-lg hover:bg-vault-800 text-left transition-colors"
                :class="effectiveMode === 'direct' ? 'bg-vault-800 text-primary-300 font-semibold' : 'text-slate-300'"
              >
                <div>
                  <div class="font-medium flex items-center gap-1.5">
                    <span>Direct Play (Raw File)</span>
                    <span
                      v-if="isDirectPlayUnsupported"
                      class="px-1.5 py-0.5 rounded text-[9px] font-semibold bg-amber-950/90 text-amber-400 border border-amber-800/70"
                    >
                      Unsupported
                    </span>
                  </div>
                  <div class="text-[10px]" :class="isDirectPlayUnsupported ? 'text-amber-400/90' : 'text-slate-400'">
                    {{ isDirectPlayUnsupported ? `Not supported for .${ext.toUpperCase() || 'raw'} in browser` : 'Plays original un-transcoded file' }}
                  </div>
                </div>
                <Check v-if="effectiveMode === 'direct'" :size="15" class="text-primary-400 shrink-0" />
              </button>
            </div>
          </div>
        </div>

        <!-- Download Original -->
        <a
          :href="api.getRawUrl(activeItem.path)"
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
              {{ effectiveMode.startsWith('stream') ? 'Starting on-the-fly stream...' : 'Buffering video...' }}
            </p>
            <p class="text-[11px] text-slate-500 mt-0.5">
              {{ effectiveMode.startsWith('stream') ? 'Streaming HLS segments on demand' : 'Loading directly from vault' }}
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
            <h4 class="text-sm font-semibold text-white">
              {{ effectiveMode === 'direct' ? 'Direct Play Not Supported' : 'Browser Playback Issue' }}
            </h4>
            <p class="text-xs text-slate-400 mt-1.5 leading-relaxed">
              {{ errorMessage }}
            </p>
          </div>
          <div class="flex flex-col gap-2 pt-2">
            <button
              v-if="effectiveMode === 'direct'"
              @click="setMode('stream_fast')"
              class="w-full px-4 py-2.5 bg-primary-600 hover:bg-primary-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Zap :size="15" />
              <span>Switch to Instant Stream (HLS)</span>
            </button>
            <button
              v-if="effectiveMode !== 'stream_720p'"
              @click="setMode('stream_720p')"
              class="w-full px-4 py-2.5 bg-emerald-600 hover:bg-emerald-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Zap :size="15" />
              <span>Play with 720p Mobile Stream</span>
            </button>
            <button
              v-else
              @click="setMode('stream_480p')"
              class="w-full px-4 py-2.5 bg-sky-600 hover:bg-sky-500 text-white rounded-xl text-xs font-semibold flex items-center justify-center gap-1.5 transition-colors shadow-md"
            >
              <Zap :size="15" />
              <span>Play with 480p Stream</span>
            </button>

            <a
              :href="api.getRawUrl(activeItem.path)"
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
        crossorigin="use-credentials"
        class="max-h-full max-w-full rounded-xl shadow-2xl border border-vault-800/60 bg-black transition-opacity duration-200"
        :class="{ 'opacity-60': isBuffering && !hasError, 'invisible': hasError }"
        @waiting="isBuffering = true"
        @playing="isBuffering = false; hasError = false"
        @canplay="isBuffering = false"
        @seeking="isBuffering = true"
        @seeked="isBuffering = false"
        @timeupdate="handleTimeUpdate"
        @error="handleVideoError"
      >
        <track
          v-for="sub in subtitleTracks"
          :key="sub.index"
          kind="subtitles"
          :label="subtitleLabel(sub)"
          :srclang="sub.language || 'en'"
          :src="api.getVideoSubtitleUrl(activeItem.path, sub.index)"
          :default="sub.index === 0"
        />
        Your browser does not support HTML5 video playback.
      </video>
    </div>
  </div>
</template>
