<script setup lang="ts">
import { api } from '@/api/client'
import { ref, computed, onMounted, onUnmounted } from 'vue'
import type { FileItem } from '../../types'
import { useFileStore } from '../../stores/files'
import {
  ZoomIn,
  ZoomOut,
  RotateCw,
  ChevronLeft,
  ChevronRight,
  Download,
  X
} from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'change-item', item: FileItem): void
}>()

const fileStore = useFileStore()
const zoom = ref(1)
const rotation = ref(0)
/** Offset of the zoomed image, in CSS pixels. */
const pan = ref({ x: 0, y: 0 })

const MIN_ZOOM = 0.25
const MAX_ZOOM = 4
const SWIPE_MIN_PX = 50

// Touch tracking: one finger swipes between images (or drags the image when
// it is zoomed in), two fingers pinch to zoom. Zooming used to be the only
// gesture and a zoomed photo could not be moved, so most of it was off-screen.
let touchStartX = 0
let touchStartY = 0
let panStart = { x: 0, y: 0 }
let pinchStartDist = 0
let pinchStartZoom = 1
/** True while a finger or the mouse is moving the image: no CSS transition
 *  then, so the image follows the gesture instead of lagging behind it. */
const isPanning = ref(false)
const isPinching = ref(false)
const isDraggingImage = ref(false)

// Find sibling images in current directory
const imageSiblings = computed(() => {
  return fileStore.sortedItems.filter((i) => {
    if (i.is_dir) return false
    const ext = i.name.split('.').pop()?.toLowerCase() || ''
    return ['jpg', 'jpeg', 'png', 'gif', 'webp', 'svg', 'bmp', 'avif'].includes(ext)
  })
})

const currentIndex = computed(() => {
  return imageSiblings.value.findIndex((i) => i.path === props.item.path)
})

const hasPrev = computed(() => currentIndex.value > 0)
const hasNext = computed(() => currentIndex.value < imageSiblings.value.length - 1)

function prevImage() {
  if (hasPrev.value) {
    resetTransform()
    emit('change-item', imageSiblings.value[currentIndex.value - 1])
  }
}

function nextImage() {
  if (hasNext.value) {
    resetTransform()
    emit('change-item', imageSiblings.value[currentIndex.value + 1])
  }
}

function setZoom(value: number) {
  zoom.value = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, value))
  if (zoom.value <= 1) pan.value = { x: 0, y: 0 }
}

function zoomIn() {
  setZoom(zoom.value + 0.25)
}

function zoomOut() {
  setZoom(zoom.value - 0.25)
}

function rotate() {
  rotation.value = (rotation.value + 90) % 360
}

/** Double tap / double click toggles between fit and 2x. */
function toggleZoom() {
  setZoom(zoom.value > 1 ? 1 : 2)
}

function resetTransform() {
  zoom.value = 1
  rotation.value = 0
  pan.value = { x: 0, y: 0 }
}

function handleKeyDown(e: KeyboardEvent) {
  if (e.key === 'ArrowLeft') prevImage()
  if (e.key === 'ArrowRight') nextImage()
  if (e.key === 'Escape') emit('close')
  if (e.key === '+' || e.key === '=') zoomIn()
  if (e.key === '-') zoomOut()
  if (e.key === '0') resetTransform()
}

function distance(a: Touch, b: Touch): number {
  return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
}

function handleTouchStart(e: TouchEvent) {
  if (e.touches.length === 2) {
    isPinching.value = true
    isDraggingImage.value = false
    isPanning.value = true
    pinchStartDist = distance(e.touches[0], e.touches[1])
    pinchStartZoom = zoom.value
    return
  }
  if (e.touches.length === 1) {
    isPinching.value = false
    touchStartX = e.touches[0].clientX
    touchStartY = e.touches[0].clientY
    panStart = { ...pan.value }
    isDraggingImage.value = zoom.value > 1
    isPanning.value = isDraggingImage.value
  }
}

function handleTouchMove(e: TouchEvent) {
  if (isPinching.value && e.touches.length === 2) {
    e.preventDefault()
    const ratio = distance(e.touches[0], e.touches[1]) / (pinchStartDist || 1)
    setZoom(pinchStartZoom * ratio)
    return
  }
  if (isDraggingImage.value && e.touches.length === 1) {
    e.preventDefault()
    pan.value = {
      x: panStart.x + (e.touches[0].clientX - touchStartX),
      y: panStart.y + (e.touches[0].clientY - touchStartY)
    }
  }
}

function handleTouchEnd(e: TouchEvent) {
  if (isPinching.value) {
    if (e.touches.length === 0) {
      isPinching.value = false
      isPanning.value = false
    }
    return
  }
  if (isDraggingImage.value) {
    isDraggingImage.value = false
    isPanning.value = false
    return
  }
  if (zoom.value > 1) return // Don't swipe while zoomed in
  if (e.changedTouches.length === 1) {
    const deltaX = e.changedTouches[0].clientX - touchStartX
    const deltaY = e.changedTouches[0].clientY - touchStartY
    // Check if horizontal swipe was dominant and >= 50px
    if (Math.abs(deltaX) > SWIPE_MIN_PX && Math.abs(deltaX) > Math.abs(deltaY) * 1.5) {
      if (deltaX > 0) {
        prevImage()
      } else {
        nextImage()
      }
    }
  }
}

// Mouse: drag the zoomed image, wheel (with Ctrl, as browsers send for a
// trackpad pinch) zooms.
let mouseStart: { x: number; y: number } | null = null

function handleMouseDown(e: MouseEvent) {
  if (zoom.value <= 1) return
  e.preventDefault()
  mouseStart = { x: e.clientX, y: e.clientY }
  panStart = { ...pan.value }
  isPanning.value = true
}

function handleMouseMove(e: MouseEvent) {
  if (!mouseStart) return
  pan.value = {
    x: panStart.x + (e.clientX - mouseStart.x),
    y: panStart.y + (e.clientY - mouseStart.y)
  }
}

function handleMouseUp() {
  mouseStart = null
  isPanning.value = false
}

function handleWheel(e: WheelEvent) {
  if (!e.ctrlKey) return
  e.preventDefault()
  setZoom(zoom.value * (e.deltaY < 0 ? 1.1 : 1 / 1.1))
}

onMounted(() => {
  window.addEventListener('keydown', handleKeyDown)
  window.addEventListener('mousemove', handleMouseMove)
  window.addEventListener('mouseup', handleMouseUp)
})

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeyDown)
  window.removeEventListener('mousemove', handleMouseMove)
  window.removeEventListener('mouseup', handleMouseUp)
})
</script>

<template>
  <div
    class="fixed inset-0 z-50 flex flex-col bg-black/95 backdrop-blur-xl select-none"
    @touchstart="handleTouchStart"
    @touchmove="handleTouchMove"
    @touchend="handleTouchEnd"
    @touchcancel="handleTouchEnd"
    @wheel="handleWheel"
  >
    <!-- Top Bar -->
    <div class="h-14 sm:h-16 px-3 sm:px-6 flex items-center justify-between border-b border-vault-850/80 bg-vault-950/60 z-20 pt-[env(safe-area-inset-top)]">
      <div class="flex items-center gap-2 sm:gap-3 min-w-0">
        <h3 class="text-xs sm:text-sm font-semibold text-white truncate max-w-[160px] sm:max-w-sm" :title="item.name">
          {{ item.name }}
        </h3>
        <span class="text-[11px] sm:text-xs text-slate-500 font-mono shrink-0">
          ({{ currentIndex + 1 }}/{{ imageSiblings.length }})
        </span>
      </div>

      <!-- Controls -->
      <div class="flex items-center gap-1 sm:gap-1.5">
        <button
          @click="zoomIn"
          class="p-1.5 sm:p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Zoom In"
        >
          <ZoomIn :size="17" />
        </button>
        <button
          @click="zoomOut"
          class="p-1.5 sm:p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Zoom Out"
        >
          <ZoomOut :size="17" />
        </button>
        <button
          v-if="zoom !== 1 || pan.x || pan.y"
          @click="resetTransform"
          class="px-2 py-1 text-[11px] font-mono text-slate-300 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Reset zoom (0)"
          aria-label="Reset zoom"
        >
          {{ Math.round(zoom * 100) }}%
        </button>
        <button
          @click="rotate"
          class="p-1.5 sm:p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Rotate 90°"
          aria-label="Rotate 90 degrees"
        >
          <RotateCw :size="17" />
        </button>

        <a
          :href="api.getRawUrl(item.path)"
          :download="item.name"
          class="p-1.5 sm:p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Download Image"
        >
          <Download :size="17" />
        </a>

        <button
          @click="emit('close')"
          class="p-1.5 sm:p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors ml-1"
          title="Close (Esc)"
        >
          <X :size="19" />
        </button>
      </div>
    </div>

    <!-- Center Stage -->
    <div
      class="flex-1 relative flex items-center justify-center overflow-hidden p-2 sm:p-4"
      :class="zoom > 1 ? 'touch-none cursor-grab' : ''"
    >
      <!-- Previous Arrow (Hidden on small touchscreens to leave screen clear for swipe) -->
      <button
        v-if="hasPrev"
        @click="prevImage"
        class="hidden sm:flex absolute left-6 z-30 p-3 rounded-full bg-vault-900/80 hover:bg-vault-800 text-white shadow-xl transition-all hover:scale-110"
        title="Previous"
      >
        <ChevronLeft :size="24" />
      </button>

      <!-- Image Element -->
      <img
        :src="api.getRawUrl(item.path)"
        :alt="item.name"
        draggable="false"
        class="max-h-[85dvh] max-w-full object-contain select-none shadow-2xl"
        :class="isPanning ? '' : 'transition-transform duration-150'"
        :style="{
          transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom}) rotate(${rotation}deg)`
        }"
        @dblclick="toggleZoom"
        @mousedown="handleMouseDown"
      />

      <!-- Next Arrow -->
      <button
        v-if="hasNext"
        @click="nextImage"
        class="hidden sm:flex absolute right-6 z-30 p-3 rounded-full bg-vault-900/80 hover:bg-vault-800 text-white shadow-xl transition-all hover:scale-110"
        title="Next"
      >
        <ChevronRight :size="24" />
      </button>
    </div>
  </div>
</template>
