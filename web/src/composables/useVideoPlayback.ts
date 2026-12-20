import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick, type Ref } from 'vue'
import type Hls from 'hls.js'
import type { FileItem, VideoMetadata, SubtitleTrack } from '../types'
import { api } from '../api/client'

export type StreamMode = 'auto' | 'direct' | 'stream_fast' | 'stream_720p' | 'stream_480p'

const INCOMPATIBLE_CONTAINERS = new Set(['mkv', 'avi', 'flv', 'wmv', 'ts', 'vob', 'mov'])
const LARGE_NON_FASTSTART_BYTES = 80 * 1024 * 1024
const MAX_MEDIA_ERROR_RECOVERIES = 3
const NO_ROOM_MESSAGE =
  "The server's disk is too full to prepare this video. Free some space on the server, or download the file."

export function subtitleLabel(sub: SubtitleTrack): string {
  if (sub.title && sub.language) return `${sub.title} (${sub.language.toUpperCase()})`
  if (sub.title) return sub.title
  if (sub.language) return sub.language.toUpperCase()
  return `Track ${sub.index + 1}`
}

/**
 * Manages video metadata probing, stream-mode selection, HLS.js / native HLS
 * lifecycle, error fallback chain, and server session teardown.
 */
export function useVideoPlayback(itemSource: () => FileItem, videoRef: Ref<HTMLVideoElement | null>) {
  const activeItem = ref<FileItem>({ ...itemSource() })
  const currentMode = ref<StreamMode>('auto')
  const metadata = ref<VideoMetadata | null>(null)
  const isLoadingMeta = ref(true)
  const isBuffering = ref(true)
  const hasError = ref(false)
  const errorMessage = ref('')
  const lastPlaybackTime = ref(0)
  const noRoom = ref(false)

  let hlsInstance: Hls | null = null
  let activeHLSPath: string | null = null
  let disposed = false
  let loadGen = 0
  let metaController: AbortController | null = null
  let nativeMetaCleanup: (() => void) | null = null

  const ext = computed(() => {
    const parts = activeItem.value.name.toLowerCase().split('.')
    return parts.length > 1 ? parts.pop() || '' : ''
  })

  const isKnownIncompatibleContainer = computed(() => INCOMPATIBLE_CONTAINERS.has(ext.value))

  const isDirectPlayUnsupported = computed(() => {
    if (isKnownIncompatibleContainer.value) return true
    return metadata.value?.can_direct_play === false
  })

  const directPlayUnsupportedReason = computed(() => {
    const upperExt = ext.value ? `.${ext.value.toUpperCase()}` : 'this'
    if (isKnownIncompatibleContainer.value) {
      return `Direct Play (Raw File) is not supported for ${upperExt} files in your browser. Switch to Instant Stream (HLS) to play this video on the fly.`
    }
    if (metadata.value?.can_direct_play === false) {
      const codecs = [metadata.value.video_codec, metadata.value.audio_codec]
        .filter(Boolean)
        .map((c) => c.toUpperCase())
        .join(' / ')
      const codecDetail = codecs ? ` (${codecs})` : ''
      return `Direct Play (Raw File) is not supported for this video's format${codecDetail} in your browser. Switch to Instant Stream (HLS) to play it on the fly.`
    }
    return 'Direct Play (Raw File) is not supported for this video in your browser. Switch to Instant Stream (HLS) to play it on the fly.'
  })

  const subtitleTracks = computed<SubtitleTrack[]>(() => metadata.value?.subtitles || [])

  const effectiveMode = computed<StreamMode>(() => {
    if (currentMode.value !== 'auto') return currentMode.value
    if (isKnownIncompatibleContainer.value) return 'stream_fast'
    if (metadata.value) {
      if (metadata.value.can_direct_play === false || metadata.value.needs_stream) {
        return 'stream_fast'
      }
      if ((activeItem.value.size || 0) > LARGE_NON_FASTSTART_BYTES && !metadata.value.is_faststart) {
        return 'stream_fast'
      }
    }
    return 'direct'
  })

  const hlsQuality = computed<'original' | '720p' | '480p'>(() => {
    if (effectiveMode.value === 'stream_720p') return '720p'
    if (effectiveMode.value === 'stream_480p') return '480p'
    return 'original'
  })

  const modeLabel = computed(() => {
    switch (effectiveMode.value) {
      case 'stream_fast':
        return '⚡ Instant Stream (Original)'
      case 'stream_720p':
        return '📱 720p (Mobile/Smooth)'
      case 'stream_480p':
        return '📶 480p (Data Saver)'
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
      default:
        return 'Direct'
    }
  })

  function clearNativeMetaListener() {
    nativeMetaCleanup?.()
    nativeMetaCleanup = null
  }

  function destroyHls(stopServerSession = false) {
    clearNativeMetaListener()
    if (hlsInstance) {
      hlsInstance.destroy()
      hlsInstance = null
    }
    if (stopServerSession && activeHLSPath) {
      const pathToStop = activeHLSPath
      activeHLSPath = null
      void api.stopHLSStream(pathToStop)
    }
  }

  function failWith(message: string) {
    isBuffering.value = false
    hasError.value = true
    errorMessage.value = message
  }

  async function attachPlaybackSource(resumeTime = 0, gen = loadGen) {
    const videoEl = videoRef.value
    if (!videoEl || disposed || gen !== loadGen) return

    destroyHls(false)
    hasError.value = false
    isBuffering.value = true

    if (effectiveMode.value === 'direct') {
      if (currentMode.value === 'direct' && isDirectPlayUnsupported.value) {
        failWith(directPlayUnsupportedReason.value)
        videoEl.pause()
        videoEl.removeAttribute('src')
        videoEl.load()
        return
      }
      videoEl.src = api.getRawUrl(activeItem.value.path)
      videoEl.load()
      if (resumeTime > 0) videoEl.currentTime = resumeTime
      videoEl.play()?.catch((err: DOMException) => {
        if (err?.name === 'NotSupportedError') handleVideoError()
      })
      return
    }

    const m3u8Url = api.getHLSPlaylistUrl(activeItem.value.path, hlsQuality.value)
    activeHLSPath = activeItem.value.path

    try {
      const HlsClass = (await import('hls.js')).default
      if (disposed || gen !== loadGen) return
      if (HlsClass && HlsClass.isSupported()) {
        const hls = new HlsClass({
          maxBufferLength: 30,
          maxMaxBufferLength: 60,
          startPosition: resumeTime > 0 ? resumeTime : -1
        })
        hlsInstance = hls
        let mediaErrorRecoveries = 0

        hls.on(HlsClass.Events.MANIFEST_PARSED, () => {
          if (disposed || gen !== loadGen) return
          videoEl.play()?.catch(() => {})
        })

        hls.on(HlsClass.Events.ERROR, (_event, data) => {
          if (disposed || gen !== loadGen || !data.fatal) return
          if (data.response?.code === 507) {
            handleNoRoom()
            return
          }
          if (data.type === HlsClass.ErrorTypes.MEDIA_ERROR && mediaErrorRecoveries < MAX_MEDIA_ERROR_RECOVERIES) {
            mediaErrorRecoveries++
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
      if (disposed || gen !== loadGen) return
      // Fall through to native HLS (iOS Safari / WebKit)
    }

    if (disposed || gen !== loadGen) return
    videoEl.src = m3u8Url
    videoEl.load()
    if (resumeTime > 0) {
      const onLoadedMeta = () => {
        videoEl.currentTime = resumeTime
        clearNativeMetaListener()
      }
      videoEl.addEventListener('loadedmetadata', onLoadedMeta)
      nativeMetaCleanup = () => videoEl.removeEventListener('loadedmetadata', onLoadedMeta)
    }
    videoEl.play()?.catch(() => {})
  }

  async function loadFile(item: FileItem, preferredMode: StreamMode = 'auto') {
    metaController?.abort()
    const controller = new AbortController()
    metaController = controller
    const gen = ++loadGen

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
      const info = await api.getVideoInfo(item.path, controller.signal)
      if (disposed || gen !== loadGen) return
      metadata.value = info
    } catch (err) {
      if (disposed || gen !== loadGen || api.isAbortError(err)) return
      console.warn('Could not probe video metadata:', err)
    } finally {
      if (!disposed && gen === loadGen) {
        isLoadingMeta.value = false
        if (metaController === controller) metaController = null
      }
    }

    if (disposed || gen !== loadGen) return
    await nextTick()
    await attachPlaybackSource(0, gen)
  }

  async function setMode(mode: StreamMode) {
    const gen = ++loadGen
    const currentVideoTime = videoRef.value?.currentTime || 0
    if (currentVideoTime > 0) lastPlaybackTime.value = currentVideoTime
    const resumeTime = currentVideoTime > 0 ? currentVideoTime : lastPlaybackTime.value
    currentMode.value = mode
    await attachPlaybackSource(resumeTime, gen)
  }

  function handleTimeUpdate() {
    if (videoRef.value && videoRef.value.currentTime > 0) {
      lastPlaybackTime.value = videoRef.value.currentTime
    }
  }

  function handleNoRoom() {
    noRoom.value = true
    destroyHls(true)
    const mayPlayDirectly = metadata.value?.can_direct_play !== false && !isKnownIncompatibleContainer.value
    if (mayPlayDirectly && currentMode.value !== 'direct') {
      void setMode('direct')
      return
    }
    failWith(NO_ROOM_MESSAGE)
  }

  function handleVideoError() {
    if (disposed || isLoadingMeta.value || hasError.value) return
    if (noRoom.value && effectiveMode.value === 'direct') {
      failWith(NO_ROOM_MESSAGE)
      return
    }
    console.warn('Video error on mode:', effectiveMode.value, 'for file:', activeItem.value.name)

    if (effectiveMode.value === 'direct' && currentMode.value === 'auto') {
      void setMode('stream_fast')
      return
    }
    if (effectiveMode.value === 'direct') {
      failWith(directPlayUnsupportedReason.value)
      return
    }
    if (effectiveMode.value === 'stream_fast') {
      void setMode('stream_720p')
      return
    }
    failWith('Playback failed. Try switching to 720p or 480p stream below, or download the file directly.')
  }

  watch(
    itemSource,
    (newItem) => {
      if (newItem && newItem.path !== activeItem.value.path) {
        void loadFile(newItem)
      }
    },
    { deep: true }
  )

  onMounted(() => {
    void loadFile(itemSource())
  })

  onBeforeUnmount(() => {
    disposed = true
    loadGen++
    metaController?.abort()
    metaController = null
    destroyHls(true)
    if (videoRef.value) {
      videoRef.value.pause()
      videoRef.value.removeAttribute('src')
      videoRef.value.load()
    }
  })

  return {
    activeItem,
    metadata,
    isBuffering,
    hasError,
    errorMessage,
    ext,
    isDirectPlayUnsupported,
    subtitleTracks,
    effectiveMode,
    modeLabel,
    shortModeLabel,
    setMode,
    handleTimeUpdate,
    handleVideoError
  }
}
