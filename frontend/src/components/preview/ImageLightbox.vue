<script setup lang="ts">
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

// Touch swipe tracking
let touchStartX = 0
let touchStartY = 0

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

function zoomIn() {
  zoom.value = Math.min(zoom.value + 0.25, 4)
}

function zoomOut() {
  zoom.value = Math.max(zoom.value - 0.25, 0.25)
}

function rotate() {
  rotation.value = (rotation.value + 90) % 360
}

function resetTransform() {
  zoom.value = 1
  rotation.value = 0
}

function handleKeyDown(e: KeyboardEvent) {
  if (e.key === 'ArrowLeft') prevImage()
  if (e.key === 'ArrowRight') nextImage()
  if (e.key === 'Escape') emit('close')
}

function handleTouchStart(e: TouchEvent) {
  if (e.touches.length === 1) {
    touchStartX = e.touches[0].clientX
    touchStartY = e.touches[0].clientY
  }
}

function handleTouchEnd(e: TouchEvent) {
  if (zoom.value > 1) return // Don't swipe while zoomed in
  if (e.changedTouches.length === 1) {
    const deltaX = e.changedTouches[0].clientX - touchStartX
    const deltaY = e.changedTouches[0].clientY - touchStartY
    // Check if horizontal swipe was dominant and >= 50px
    if (Math.abs(deltaX) > 50 && Math.abs(deltaX) > Math.abs(deltaY) * 1.5) {
      if (deltaX > 0) {
        prevImage()
      } else {
        nextImage()
      }
    }
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeyDown)
})

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeyDown)
})
</script>

<template>
  <div
    class="fixed inset-0 z-50 flex flex-col bg-black/95 backdrop-blur-xl select-none"
    @touchstart="handleTouchStart"
    @touchend="handleTouchEnd"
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
          @click="rotate"
          class="hidden sm:block p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Rotate 90°"
        >
          <RotateCw :size="17" />
        </button>

        <a
          :href="`/api/fs/raw?path=${encodeURIComponent(item.path)}`"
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
    <div class="flex-1 relative flex items-center justify-center overflow-hidden p-2 sm:p-4">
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
        :src="`/api/fs/raw?path=${encodeURIComponent(item.path)}`"
        :alt="item.name"
        class="max-h-[85vh] max-w-full object-contain transition-transform duration-150 select-none shadow-2xl"
        :style="{
          transform: `scale(${zoom}) rotate(${rotation}deg)`
        }"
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
