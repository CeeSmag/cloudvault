<script setup lang="ts">
import { errorMessage } from '@/format'
import { ref, onMounted, onBeforeUnmount, computed } from 'vue'
import { useFileStore } from '../../stores/files'
import type { FileItem } from '../../types'
import ConfirmModal from '../modals/ConfirmModal.vue'
import { FileCode, Save, Download, X, WrapText, Check } from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'saved'): void
}>()

const fileStore = useFileStore()
const content = ref('')
const initialContent = ref('')
const isLoading = ref(true)
const isSaving = ref(false)
const savedSuccess = ref(false)
const wordWrap = ref(true)
const error = ref<string | null>(null)

const isDirty = computed(() => content.value !== initialContent.value)
const showDiscardConfirm = ref(false)

let unmounted = false
let loadController: AbortController | null = null
let savedTimer: ReturnType<typeof setTimeout> | null = null

onMounted(async () => {
  window.addEventListener('keydown', handleKeyShortcut)
  loadController = new AbortController()
  try {
    const res = await fileStore.getContent(props.item.path, loadController.signal)
    if (unmounted) return
    content.value = res.content || ''
    initialContent.value = content.value
  } catch (err) {
    if (unmounted || loadController.signal.aborted) return
    error.value = errorMessage(err, 'Failed to load file content')
  } finally {
    if (!unmounted) {
      isLoading.value = false
    }
  }
})

// Without this the editor's Ctrl+S kept working after it was closed and saved
// a file nobody had open any more.
onBeforeUnmount(() => {
  unmounted = true
  loadController?.abort()
  window.removeEventListener('keydown', handleKeyShortcut)
  if (savedTimer) {
    clearTimeout(savedTimer)
    savedTimer = null
  }
})

/** Closing with unsaved edits asks first; an easy mis-tap used to lose them. */
function requestClose() {
  if (isDirty.value) {
    showDiscardConfirm.value = true
    return
  }
  emit('close')
}

function handleKeyShortcut(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === 's') {
    e.preventDefault()
    save()
  }
}

async function save() {
  if (!isDirty.value || isSaving.value) return
  isSaving.value = true
  error.value = null
  const snapshot = content.value
  try {
    await fileStore.saveContent(props.item.path, snapshot, props.item.etag)
    initialContent.value = snapshot
    savedSuccess.value = true
    emit('saved')
    if (savedTimer) clearTimeout(savedTimer)
    savedTimer = setTimeout(() => {
      savedSuccess.value = false
      savedTimer = null
    }, 2000)
  } catch (err) {
    error.value = errorMessage(err, 'Failed to save changes')
  } finally {
    isSaving.value = false
  }
}

const lineCount = computed(() => {
  return content.value.split('\n').length
})
</script>

<template>
  <div class="fixed inset-0 z-50 flex flex-col bg-vault-950/95 backdrop-blur-xl select-none">
    <!-- Top Bar -->
    <div class="h-14 sm:h-16 px-3 sm:px-6 flex items-center justify-between border-b border-vault-850/80 bg-vault-900/60 z-20 pt-[env(safe-area-inset-top)]">
      <div class="flex items-center gap-2 sm:gap-3 min-w-0">
        <FileCode :size="18" class="text-indigo-400 shrink-0" />
        <div class="flex items-center gap-1.5 min-w-0">
          <h3 class="text-xs sm:text-sm font-semibold text-white truncate max-w-[130px] sm:max-w-md" :title="item.name">
            {{ item.name }}
          </h3>
          <span
            v-if="isDirty"
            class="w-2 h-2 rounded-full bg-amber-400 animate-pulse shrink-0"
            title="Unsaved changes"
          ></span>
        </div>
        <span class="text-[11px] sm:text-xs text-slate-500 font-mono hidden sm:inline">
          ({{ lineCount }} lines)
        </span>
      </div>

      <div class="flex items-center gap-1.5 sm:gap-2">
        <!-- Word wrap toggle -->
        <button
          @click="wordWrap = !wordWrap"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          :class="{ 'text-primary-400 bg-vault-850': wordWrap }"
          title="Toggle Word Wrap"
        >
          <WrapText :size="18" />
        </button>

        <!-- Save Button -->
        <button
          @click="save"
          :disabled="!isDirty || isSaving"
          class="px-3.5 py-1.5 rounded-lg text-xs font-medium flex items-center gap-1.5 transition-all"
          :class="isDirty ? 'bg-primary-600 hover:bg-primary-500 text-white shadow-md shadow-primary-950/50' : 'bg-vault-800 text-slate-500 cursor-not-allowed'"
        >
          <Check v-if="savedSuccess" :size="15" class="text-emerald-400" />
          <Save v-else :size="15" />
          <span>{{ savedSuccess ? 'Saved!' : isSaving ? 'Saving...' : 'Save (Ctrl+S)' }}</span>
        </button>

        <a
          :href="fileStore.getRawUrl(item.path)"
          :download="item.name"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Download File"
        >
          <Download :size="18" />
        </a>

        <button
          @click="requestClose"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Close (Esc)"
          aria-label="Close editor"
        >
          <X :size="20" />
        </button>
      </div>
    </div>

    <!-- Error message banner if save fails -->
    <div v-if="error" class="bg-rose-950/60 border-b border-rose-800/60 px-6 py-2 text-xs text-rose-300">
      {{ error }}
    </div>

    <!-- Editor Stage -->
    <div class="flex-1 relative flex overflow-hidden font-mono text-xs select-text">
      <div v-if="isLoading" class="text-slate-400 text-sm p-12 text-center w-full">
        Loading file...
      </div>
      <div v-else class="flex-1 flex overflow-hidden">
        <textarea
          v-model="content"
          :wrap="wordWrap ? 'soft' : 'off'"
          spellcheck="false"
          class="w-full h-full p-4 bg-vault-950 text-slate-200 resize-none focus:outline-hidden leading-relaxed border-none font-mono text-xs selection:bg-primary-600/40"
        ></textarea>
      </div>
    </div>

    <ConfirmModal
      v-if="showDiscardConfirm"
      title="Discard changes?"
      :message="`“${item.name}” has unsaved changes. Close the editor and lose them?`"
      confirm-text="Discard"
      cancel-text="Keep editing"
      danger
      @confirm="showDiscardConfirm = false; emit('close')"
      @cancel="showDiscardConfirm = false"
    />
  </div>
</template>
