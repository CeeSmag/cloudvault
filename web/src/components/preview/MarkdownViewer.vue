<script setup lang="ts">
import { errorMessage } from '@/format'
import { ref, onMounted, onBeforeUnmount, computed } from 'vue'
import { marked } from 'marked'
import { sanitizeMarkdownHtml } from '@/dom/sanitize'
import { useFileStore } from '../../stores/files'
import type { FileItem } from '../../types'
import { FileText, Edit2, Code, Eye, Download, X } from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'edit'): void
}>()

const fileStore = useFileStore()
const rawContent = ref('')
const isLoading = ref(true)
const viewMode = ref<'rendered' | 'raw'>('rendered')
const error = ref<string | null>(null)
let controller: AbortController | null = null

onMounted(async () => {
  controller = new AbortController()
  try {
    const res = await fileStore.getContent(props.item.path, controller.signal)
    if (controller.signal.aborted) return
    rawContent.value = res.content || ''
  } catch (err) {
    if (controller.signal.aborted) return
    error.value = errorMessage(err, 'Failed to load markdown content')
  } finally {
    if (!controller.signal.aborted) {
      isLoading.value = false
    }
  }
})

onBeforeUnmount(() => {
  controller?.abort()
})

// Markdown comes from user files: always sanitise the generated HTML so a
// stored document can never inject scripts or event handlers.
const renderedHtml = computed(() => {
  if (!rawContent.value) return ''
  let html: string
  try {
    html = marked.parse(rawContent.value, { async: false }) as string
  } catch {
    return ''
  }
  return sanitizeMarkdownHtml(html)
})
</script>

<template>
  <div class="fixed inset-0 z-50 flex flex-col bg-vault-950/95 backdrop-blur-xl select-none">
    <!-- Top Bar -->
    <div class="h-14 sm:h-16 px-3 sm:px-6 flex items-center justify-between border-b border-vault-850/80 bg-vault-900/60 z-20 pt-[env(safe-area-inset-top)]">
      <div class="flex items-center gap-2 sm:gap-3 min-w-0">
        <FileText :size="18" class="text-sky-400 shrink-0" />
        <h3 class="text-xs sm:text-sm font-semibold text-white truncate max-w-[140px] sm:max-w-md" :title="item.name">
          {{ item.name }}
        </h3>
      </div>

      <div class="flex items-center gap-1.5 sm:gap-2">
        <!-- Rendered vs Raw Toggle -->
        <div class="flex items-center bg-vault-950 p-0.5 rounded-lg border border-vault-800 text-xs">
          <button
            @click="viewMode = 'rendered'"
            :class="viewMode === 'rendered' ? 'bg-vault-800 text-white' : 'text-slate-400 hover:text-slate-200'"
            class="px-2.5 py-1 rounded-md transition-colors flex items-center gap-1.5"
          >
            <Eye :size="13" />
            <span>Preview</span>
          </button>
          <button
            @click="viewMode = 'raw'"
            :class="viewMode === 'raw' ? 'bg-vault-800 text-white' : 'text-slate-400 hover:text-slate-200'"
            class="px-2.5 py-1 rounded-md transition-colors flex items-center gap-1.5"
          >
            <Code :size="13" />
            <span>Raw</span>
          </button>
        </div>

        <button
          @click="emit('edit')"
          class="px-3 py-1.5 bg-vault-800 hover:bg-vault-700 text-slate-200 hover:text-white rounded-lg transition-colors text-xs font-medium flex items-center gap-1.5"
        >
          <Edit2 :size="14" />
          <span>Edit File</span>
        </button>

        <a
          :href="fileStore.getRawUrl(item.path)"
          :download="item.name"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Download Markdown"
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

    <!-- Content Stage -->
    <div class="flex-1 overflow-y-auto p-6 md:p-12 flex justify-center select-text">
      <div v-if="isLoading" class="text-slate-400 text-sm py-12">
        Loading document...
      </div>
      <div v-else-if="error" class="text-rose-400 text-sm py-12">
        {{ error }}
      </div>
      <div v-else class="w-full max-w-4xl">
        <!-- Rendered HTML (sanitised with DOMPurify in renderedHtml) -->
        <!-- eslint-disable vue/no-v-html -->
        <article
          v-if="viewMode === 'rendered'"
          class="markdown-body"
          v-html="renderedHtml"
        ></article>
        <!-- eslint-enable vue/no-v-html -->

        <!-- Raw Text -->
        <pre
          v-else
          class="w-full p-4 bg-vault-900/80 rounded-xl border border-vault-800 font-mono text-xs text-slate-300 whitespace-pre-wrap leading-relaxed"
        >{{ rawContent }}</pre>
      </div>
    </div>
  </div>
</template>
