<script setup lang="ts">
import { ref, computed, defineAsyncComponent, onMounted, onBeforeUnmount } from 'vue'
import { useFileStore } from '../../stores/files'
import type { FileItem } from '../../types'
import { getFileCategory } from '../../utils'

const fileStore = useFileStore()

// Lazy-load every preview viewer so opening the explorer or one file type
// never downloads parsers (PDF.js, marked/DOMPurify, HLS.js) for other formats.
const ImageLightbox = defineAsyncComponent(() => import('./ImageLightbox.vue'))
const VideoPlayer = defineAsyncComponent(() => import('./VideoPlayer.vue'))
const AudioPlayer = defineAsyncComponent(() => import('./AudioPlayer.vue'))
const MarkdownViewer = defineAsyncComponent(() => import('./MarkdownViewer.vue'))
const CsvViewer = defineAsyncComponent(() => import('./CsvViewer.vue'))
const CodeEditor = defineAsyncComponent(() => import('./CodeEditor.vue'))
const PdfViewer = defineAsyncComponent(() => import('./PdfViewer.vue'))

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'change-item', item: FileItem): void
}>()

const activeItem = ref<FileItem>(props.item)
const forceEditor = ref<boolean>(false)

const category = computed(() => {
  if (forceEditor.value) return 'code'
  return getFileCategory(activeItem.value)
})

// Every preview closes with Esc (the image lightbox handles its own keys).
// While typing in the editor, Esc is left alone so edits are never lost.
const root = ref<HTMLElement | null>(null)
let returnFocusTo: HTMLElement | null = null

function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape' || category.value === 'image') return
  const t = e.target as HTMLElement | null
  if (t && (t.tagName === 'TEXTAREA' || t.tagName === 'INPUT' || t.isContentEditable)) return
  emit('close')
}

onMounted(() => {
  returnFocusTo = document.activeElement as HTMLElement | null
  root.value?.focus()
  window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  returnFocusTo?.focus?.()
})

function handleChangeItem(newItem: FileItem) {
  activeItem.value = newItem
  forceEditor.value = false
  emit('change-item', newItem)
}
</script>

<template>
  <div ref="root" role="dialog" aria-modal="true" :aria-label="`Preview of ${activeItem.name}`" tabindex="-1" class="focus:outline-hidden">
    <!-- Image Lightbox -->
    <ImageLightbox
      v-if="category === 'image'"
      :item="activeItem"
      @close="emit('close')"
      @change-item="handleChangeItem"
    />

    <!-- Video Player -->
    <VideoPlayer
      v-else-if="category === 'video'"
      :item="activeItem"
      @close="emit('close')"
    />

    <!-- Audio Player -->
    <AudioPlayer
      v-else-if="category === 'audio'"
      :item="activeItem"
      @close="emit('close')"
    />

    <!-- Markdown Viewer -->
    <MarkdownViewer
      v-else-if="category === 'markdown'"
      :item="activeItem"
      @close="emit('close')"
      @edit="forceEditor = true"
    />

    <!-- CSV Viewer -->
    <CsvViewer
      v-else-if="category === 'csv'"
      :item="activeItem"
      @close="emit('close')"
    />

    <!-- PDF reader (PDF.js): works on phones, where an <iframe> shows only page 1 -->
    <PdfViewer
      v-else-if="category === 'pdf'"
      :item="activeItem"
      @close="emit('close')"
    />

    <!-- Code / Text Editor -->
    <CodeEditor
      v-else-if="category === 'code' || category === 'text'"
      :item="activeItem"
      @close="emit('close')"
    />

    <!-- Fallback / Unsupported -->
    <div
      v-else
      class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/80 backdrop-blur-md select-none"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-sm bg-vault-900 border border-vault-700/80 rounded-2xl shadow-2xl p-6 text-slate-200 text-center">
        <h3 class="text-base font-semibold text-white mb-2">No Preview Available</h3>
        <p class="text-xs text-slate-400 mb-6">
          This file format cannot be viewed directly in the browser.
        </p>
        <div class="flex items-center justify-center gap-3">
          <a
            :href="fileStore.getRawUrl(activeItem.path)"
            :download="activeItem.name"
            class="px-4 py-2 bg-primary-600 hover:bg-primary-500 text-white rounded-xl text-xs font-medium transition-colors shadow-md"
          >
            Download File
          </a>
          <button
            @click="emit('close')"
            class="px-4 py-2 bg-vault-800 hover:bg-vault-700 text-slate-300 rounded-xl text-xs font-medium transition-colors"
          >
            Close
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
