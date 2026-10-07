<script setup lang="ts">
import { api } from '@/api/client'
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import type { FileItem } from '../../types'
import { getFileCategory } from '../../utils'
import ImageLightbox from './ImageLightbox.vue'
import VideoPlayer from './VideoPlayer.vue'
import AudioPlayer from './AudioPlayer.vue'
import MarkdownViewer from './MarkdownViewer.vue'
import CsvViewer from './CsvViewer.vue'
import CodeEditor from './CodeEditor.vue'
import { X, Download } from 'lucide-vue-next'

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
      @change-item="handleChangeItem"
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

    <!-- PDF Viewer -->
    <div
      v-else-if="category === 'pdf'"
      class="fixed inset-0 z-50 flex flex-col bg-black/95 backdrop-blur-xl select-none"
    >
      <div class="h-16 px-6 flex items-center justify-between border-b border-vault-850/80 bg-vault-950/60 z-20">
        <h3 class="text-sm font-semibold text-white truncate max-w-md" :title="activeItem.name">
          {{ activeItem.name }}
        </h3>
        <div class="flex items-center gap-2">
          <a
            :href="api.getRawUrl(activeItem.path)"
            :download="activeItem.name"
            class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Download PDF"
          >
            <Download :size="18" />
          </a>
          <button
            @click="emit('close')"
            class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Close (Esc)"
          >
            <X :size="20" />
          </button>
        </div>
      </div>
      <div class="flex-1 p-4">
        <iframe
          :src="api.getRawUrl(activeItem.path)"
          class="w-full h-full rounded-xl border border-vault-800 bg-white"
        ></iframe>
      </div>
    </div>

    <!-- Code / Text Editor -->
    <CodeEditor
      v-else-if="['code', 'text'].includes(category) || forceEditor"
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
            :href="api.getRawUrl(activeItem.path)"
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
