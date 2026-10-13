<script setup lang="ts">
import { computed, ref } from 'vue'
import { useFileStore } from '../../stores/files'
import { useToastStore } from '../../stores/toast'
import { useUploadStore } from '../../stores/upload'
import { useOptimizeStore } from '../../stores/optimize'
import { errorMessage, formatBytes } from '../../utils'
import ConfirmModal from '../modals/ConfirmModal.vue'
import {
  Download,
  FileArchive,
  Trash2,
  Copy,
  Scissors,
  X
} from 'lucide-vue-next'

const fileStore = useFileStore()
const toast = useToastStore()
const uploadStore = useUploadStore()
const optimizeStore = useOptimizeStore()

// Only files selected: normal Download or Zip. Any folder selected: Zip only
// (folders download only as a zip).
const hasFolder = computed(() => fileStore.selectedItems.some((i) => i.is_dir))

// The upload and conversion windows sit at the bottom of a phone screen and
// covered this bar. While one of them is up the bar moves under the header
// instead; on wider screens they do not overlap and it stays at the bottom.
const hudVisible = computed(() => uploadStore.isVisible || optimizeStore.isHUDVisible)

const showTrashConfirm = ref(false)
const isTrashing = ref(false)

function downloadFiles() {
  const { files } = fileStore.downloadSelectedFiles()
  if (files > 1) {
    toast.info(`Downloading ${files} files. Allow multiple downloads if your browser asks.`)
  }
}

function copySelected() {
  const n = fileStore.selectedCount
  fileStore.copySelected()
  toast.info(`${n} item${n === 1 ? '' : 's'} copied. Open a folder and choose “Paste here”.`)
}

function cutSelected() {
  const n = fileStore.selectedCount
  fileStore.cutSelected()
  toast.info(`${n} item${n === 1 ? '' : 's'} cut. Open a folder and choose “Paste here”.`)
}

async function confirmTrash() {
  if (isTrashing.value) return
  isTrashing.value = true
  try {
    const { moved, failed } = await fileStore.deleteSelected()
    if (failed.length) {
      toast.error(`Moved ${moved} item${moved === 1 ? '' : 's'} to the trash; ${failed.length} could not be moved.`)
    } else {
      toast.success(`Moved ${moved} item${moved === 1 ? '' : 's'} to the trash`)
    }
    showTrashConfirm.value = false
  } catch (err) {
    toast.error(errorMessage(err, "Couldn't move the selection to the trash."))
  } finally {
    isTrashing.value = false
  }
}
</script>

<template>
  <transition
    enter-active-class="transform transition ease-out duration-200"
    enter-from-class="translate-y-12 opacity-0"
    enter-to-class="translate-y-0 opacity-100"
    leave-active-class="transform transition ease-in duration-150"
    leave-from-class="translate-y-0 opacity-100"
    leave-to-class="translate-y-12 opacity-0"
  >
    <div
      v-if="fileStore.selectedCount > 0"
      class="fixed left-1/2 -translate-x-1/2 z-40 max-w-[calc(100vw-20px)] bg-vault-900/95 backdrop-blur-xl border border-vault-700/80 px-3 sm:px-4 py-2 sm:py-2.5 rounded-2xl shadow-2xl shadow-black/80 flex items-center gap-2 sm:gap-4 select-none"
      :class="hudVisible
        ? 'top-[calc(env(safe-area-inset-top)+3.75rem)] sm:top-auto sm:bottom-[max(1rem,env(safe-area-inset-bottom))]'
        : 'bottom-[max(1rem,env(safe-area-inset-bottom))]'"
    >
      <!-- Selected Count & Total Size -->
      <div class="flex items-center gap-1.5 sm:gap-2 border-r border-vault-700/80 pr-2 sm:pr-4 text-xs shrink-0">
        <span class="w-5 h-5 sm:w-6 sm:h-6 rounded-full bg-primary-600/30 text-primary-300 font-semibold flex items-center justify-center text-[11px] sm:text-xs">
          {{ fileStore.selectedCount }}
        </span>
        <span class="text-slate-200 font-medium hidden sm:inline">Selected</span>
        <span class="text-slate-400 text-[11px] sm:text-xs">({{ formatBytes(fileStore.selectedTotalBytes) }})</span>
      </div>

      <!-- Action Buttons -->
      <div class="flex items-center gap-1 sm:gap-1.5 text-xs">
        <button
          v-if="!hasFolder"
          @click="downloadFiles"
          class="flex items-center gap-1.5 p-2.5 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Download (separate files)"
          aria-label="Download selected files"
        >
          <Download :size="15" class="text-primary-400" aria-hidden="true" />
          <span class="hidden md:inline">Download</span>
        </button>

        <button
          @click="fileStore.downloadSelected"
          class="flex items-center gap-1.5 p-2.5 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Download as one Zip"
          aria-label="Download selection as one zip file"
        >
          <FileArchive :size="15" class="text-amber-400" aria-hidden="true" />
          <span class="hidden md:inline">Zip</span>
        </button>

        <button
          @click="copySelected"
          class="flex items-center gap-1.5 p-2 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Copy"
        >
          <Copy :size="15" class="text-sky-400" />
          <span class="hidden md:inline">Copy</span>
        </button>

        <button
          @click="cutSelected"
          class="flex items-center gap-1.5 p-2 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Cut"
        >
          <Scissors :size="15" class="text-amber-400" />
          <span class="hidden md:inline">Cut</span>
        </button>

        <button
          @click="showTrashConfirm = true"
          class="flex items-center gap-1.5 p-2 sm:px-3 sm:py-1.5 bg-rose-950/60 hover:bg-rose-900 active:bg-rose-900 text-rose-300 hover:text-rose-100 rounded-xl transition-colors font-medium border border-rose-800/50 shrink-0"
          title="Move selection to Trash"
          aria-label="Move selection to Trash"
        >
          <Trash2 :size="15" class="text-rose-400" />
          <span class="hidden sm:inline">Trash</span>
        </button>
      </div>

      <!-- Clear selection button -->
      <button
        @click="fileStore.clearSelection"
        class="p-1.5 text-slate-400 hover:text-white rounded-lg transition-colors ml-0.5 shrink-0"
        title="Deselect"
      >
        <X :size="16" />
      </button>
    </div>
  </transition>

  <!-- Deleting many items at once asks first, like deleting a single one -->
  <ConfirmModal
    v-if="showTrashConfirm"
    title="Move to Trash"
    :message="`Move ${fileStore.selectedCount} selected item${fileStore.selectedCount === 1 ? '' : 's'} to the trash bin?`"
    confirm-text="Move to Trash"
    danger
    :busy="isTrashing"
    busy-text="Moving…"
    @confirm="confirmTrash"
    @cancel="showTrashConfirm = false"
  />
</template>
