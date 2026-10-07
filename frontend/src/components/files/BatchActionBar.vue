<script setup lang="ts">
import { computed } from 'vue'
import { useFileStore } from '../../stores/files'
import { useToastStore } from '../../stores/toast'
import { formatBytes } from '../../utils'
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

// Folders download only as a zip. "Download" handles files; "Zip" is offered
// whenever it adds something (several items, or any folder).
const hasFiles = computed(() => fileStore.selectedItems.some((i) => !i.is_dir))
const showZip = computed(() => fileStore.selectedCount > 1 || fileStore.selectedItems.some((i) => i.is_dir))

function downloadFiles() {
  const { files, skippedFolders } = fileStore.downloadSelectedFiles()
  if (skippedFolders) {
    toast.info(`Downloading ${files} file${files === 1 ? '' : 's'}. Folders download only as a zip — use Zip for ${skippedFolders === 1 ? 'the folder' : `the ${skippedFolders} folders`}.`)
  } else if (files > 1) {
    toast.info(`Downloading ${files} files. Allow multiple downloads if your browser asks.`)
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
      class="fixed bottom-[max(1rem,env(safe-area-inset-bottom))] left-1/2 -translate-x-1/2 z-40 max-w-[calc(100vw-20px)] bg-vault-900/95 backdrop-blur-xl border border-vault-700/80 px-3 sm:px-4 py-2 sm:py-2.5 rounded-2xl shadow-2xl shadow-black/80 flex items-center gap-2 sm:gap-4 select-none"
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
          v-if="hasFiles"
          @click="downloadFiles"
          class="flex items-center gap-1.5 p-2.5 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Download (separate files)"
          aria-label="Download selected files"
        >
          <Download :size="15" class="text-primary-400" aria-hidden="true" />
          <span class="hidden md:inline">Download</span>
        </button>

        <button
          v-if="showZip"
          @click="fileStore.downloadSelected"
          class="flex items-center gap-1.5 p-2.5 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Download as one Zip"
          aria-label="Download selection as one zip file"
        >
          <FileArchive :size="15" class="text-amber-400" aria-hidden="true" />
          <span class="hidden md:inline">Zip</span>
        </button>

        <button
          @click="fileStore.copySelected"
          class="flex items-center gap-1.5 p-2 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Copy"
        >
          <Copy :size="15" class="text-sky-400" />
          <span class="hidden md:inline">Copy</span>
        </button>

        <button
          @click="fileStore.cutSelected"
          class="flex items-center gap-1.5 p-2 sm:px-3 sm:py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors font-medium shrink-0"
          title="Cut"
        >
          <Scissors :size="15" class="text-amber-400" />
          <span class="hidden md:inline">Cut</span>
        </button>

        <button
          @click="fileStore.deleteSelected"
          class="flex items-center gap-1.5 p-2 sm:px-3 sm:py-1.5 bg-rose-950/60 hover:bg-rose-900 active:bg-rose-900 text-rose-300 hover:text-rose-100 rounded-xl transition-colors font-medium border border-rose-800/50 shrink-0"
          title="Trash"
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
</template>
