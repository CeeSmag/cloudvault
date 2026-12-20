<script setup lang="ts">
import { ref } from 'vue'
import 'pdfjs-dist/legacy/web/pdf_viewer.css'
import { useFileStore } from '../../stores/files'
import { usePdfViewer } from '../../composables/usePdfViewer'
import type { FileItem } from '../../types'
import {
  X,
  Download,
  Search,
  ChevronUp,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ZoomIn,
  ZoomOut,
  RotateCw,
  Maximize2,
  Columns2,
  Loader2,
  AlertTriangle,
  Lock
} from 'lucide-vue-next'

const props = defineProps<{ item: FileItem }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const fileStore = useFileStore()
const containerEl = ref<HTMLDivElement | null>(null)
const searchInput = ref<HTMLInputElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)

const {
  status,
  loadPercent,
  errorText,
  pageNumber,
  pageInput,
  pagesCount,
  scalePercent,
  fitMode,
  searchOpen,
  query,
  caseSensitive,
  matchTotal,
  matchLabel,
  password,
  passwordError,
  submitPassword,
  goToPage,
  commitPageInput,
  zoom,
  setFit,
  rotate,
  onTouchStart,
  onTouchMove,
  onTouchEnd,
  dispatchFind,
  openSearch,
  closeSearch
} = usePdfViewer(() => props.item, { containerEl, searchInput, passwordInput })
</script>

<template>
  <div class="fixed inset-0 z-50 flex flex-col bg-vault-950 select-none">
    <!-- Top bar -->
    <header class="shrink-0 border-b border-vault-800 bg-vault-900/95 pt-[env(safe-area-inset-top)]">
      <div class="h-14 px-2 sm:px-4 flex items-center gap-1 sm:gap-2">
        <h2 class="flex-1 min-w-0 text-sm font-semibold text-white truncate px-2" :title="item.name">{{ item.name }}</h2>
        <button type="button" class="pdf-btn" :aria-pressed="searchOpen" aria-label="Search in document" title="Search (Ctrl+F)" @click="searchOpen ? closeSearch() : openSearch()">
          <Search :size="19" aria-hidden="true" />
        </button>
        <a :href="fileStore.getRawUrl(item.path)" :download="item.name" class="pdf-btn" aria-label="Download PDF" title="Download">
          <Download :size="19" aria-hidden="true" />
        </a>
        <button type="button" class="pdf-btn" aria-label="Close PDF" title="Close (Esc)" @click="emit('close')">
          <X :size="21" aria-hidden="true" />
        </button>
      </div>

      <!-- Search bar -->
      <div v-if="searchOpen" class="px-2 sm:px-4 pb-2 flex items-center gap-1.5" role="search">
        <input
          ref="searchInput"
          v-model="query"
          type="search"
          enterkeyhint="search"
          aria-label="Search text in this PDF"
          placeholder="Search in document"
          class="flex-1 min-w-0 h-11 sm:h-9 bg-vault-950 border border-vault-700 rounded-xl px-3 text-base sm:text-sm text-slate-100 placeholder-slate-500 focus:outline-hidden focus:border-primary-500"
          @input="dispatchFind('')"
          @keydown.enter.prevent="dispatchFind('again', $event.shiftKey)"
          @keydown.esc.stop.prevent="closeSearch"
        />
        <span class="text-xs text-slate-400 w-20 text-center shrink-0" aria-live="polite">{{ matchLabel }}</span>
        <button type="button" class="pdf-btn" aria-label="Previous match" :disabled="!matchTotal" @click="dispatchFind('again', true)">
          <ChevronUp :size="19" aria-hidden="true" />
        </button>
        <button type="button" class="pdf-btn" aria-label="Next match" :disabled="!matchTotal" @click="dispatchFind('again')">
          <ChevronDown :size="19" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="pdf-btn text-xs font-semibold"
          :class="caseSensitive ? 'bg-primary-600! text-white!' : ''"
          :aria-pressed="caseSensitive"
          aria-label="Match case"
          title="Match case"
          @click="caseSensitive = !caseSensitive; dispatchFind('casesensitivitychange')"
        >Aa</button>
      </div>
    </header>

    <!-- Pages -->
    <div class="relative flex-1 min-h-0">
      <div
        ref="containerEl"
        class="pdf-scroll absolute inset-0 overflow-auto select-text"
        tabindex="0"
        aria-label="PDF pages"
        @touchstart.passive="onTouchStart"
        @touchmove="onTouchMove"
        @touchend.passive="onTouchEnd"
      >
        <div class="pdfViewer"></div>
      </div>

      <!-- Loading -->
      <div v-if="status === 'loading'" class="absolute inset-0 flex flex-col items-center justify-center gap-3 text-slate-300" role="status">
        <Loader2 :size="28" class="animate-spin text-primary-400" aria-hidden="true" />
        <p class="text-sm">Opening PDF… <span v-if="loadPercent">{{ loadPercent }}%</span></p>
      </div>

      <!-- Password -->
      <form v-if="status === 'password'" class="absolute inset-0 flex items-center justify-center p-4" @submit.prevent="submitPassword">
        <div class="w-full max-w-sm bg-vault-900 border border-vault-700 rounded-2xl p-6 space-y-4">
          <div class="flex items-center gap-2.5 text-slate-100 font-semibold">
            <Lock :size="20" class="text-primary-400" aria-hidden="true" /> This PDF is password protected
          </div>
          <label for="pdf-password" class="block text-sm text-slate-300">Password</label>
          <input
            id="pdf-password"
            ref="passwordInput"
            v-model="password"
            type="password"
            autocomplete="off"
            :aria-invalid="!!passwordError"
            class="w-full h-11 bg-vault-950 border border-vault-700 rounded-xl px-3 text-base text-slate-100 focus:outline-hidden focus:border-primary-500"
          />
          <p v-if="passwordError" role="alert" class="text-sm text-rose-400">{{ passwordError }}</p>
          <button type="submit" :disabled="!password" class="w-full min-h-11 rounded-xl bg-primary-600 hover:bg-primary-500 text-white font-medium disabled:opacity-60">Open</button>
        </div>
      </form>

      <!-- Error -->
      <div v-if="status === 'error'" class="absolute inset-0 flex flex-col items-center justify-center gap-3 p-6 text-center" role="alert">
        <AlertTriangle :size="28" class="text-rose-400" aria-hidden="true" />
        <p class="text-sm text-slate-200">{{ errorText }}</p>
        <a :href="fileStore.getRawUrl(item.path)" :download="item.name" class="min-h-11 inline-flex items-center gap-2 px-4 rounded-xl bg-primary-600 hover:bg-primary-500 text-white text-sm font-medium">
          <Download :size="16" aria-hidden="true" /> Download instead
        </a>
      </div>
    </div>

    <!-- Bottom toolbar: pages + zoom (thumb-reachable on phones) -->
    <footer
      v-if="status === 'ready'"
      class="shrink-0 border-t border-vault-800 bg-vault-900/95 px-2 sm:px-4 py-1.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] flex items-center justify-between gap-1 sm:gap-3"
    >
      <div class="flex items-center gap-1">
        <button type="button" class="pdf-btn" aria-label="Previous page" :disabled="pageNumber <= 1" @click="goToPage(pageNumber - 1)">
          <ChevronLeft :size="20" aria-hidden="true" />
        </button>
        <form class="flex items-center gap-1.5 text-sm text-slate-300" @submit.prevent="commitPageInput">
          <input
            v-model="pageInput"
            inputmode="numeric"
            aria-label="Page number"
            class="w-11 h-10 sm:h-8 text-center bg-vault-950 border border-vault-700 rounded-lg text-slate-100 focus:outline-hidden focus:border-primary-500"
            @blur="commitPageInput"
            @focus="($event.target as HTMLInputElement).select()"
          />
          <span class="whitespace-nowrap">/ {{ pagesCount }}</span>
        </form>
        <button type="button" class="pdf-btn" aria-label="Next page" :disabled="pageNumber >= pagesCount" @click="goToPage(pageNumber + 1)">
          <ChevronRight :size="20" aria-hidden="true" />
        </button>
      </div>

      <div class="flex items-center gap-0.5 sm:gap-1">
        <button type="button" class="pdf-btn" aria-label="Zoom out" @click="zoom(-1)"><ZoomOut :size="19" aria-hidden="true" /></button>
        <span class="hidden sm:inline text-xs text-slate-400 w-11 text-center" aria-live="polite">{{ scalePercent }}%</span>
        <button type="button" class="pdf-btn" aria-label="Zoom in" @click="zoom(1)"><ZoomIn :size="19" aria-hidden="true" /></button>
        <button
          type="button"
          class="pdf-btn"
          :aria-label="fitMode === 'page-width' ? 'Fit whole page' : 'Fit to width'"
          :title="fitMode === 'page-width' ? 'Fit whole page' : 'Fit width'"
          @click="setFit(fitMode === 'page-width' ? 'page-fit' : 'page-width')"
        >
          <Maximize2 v-if="fitMode === 'page-width'" :size="18" aria-hidden="true" />
          <Columns2 v-else :size="19" aria-hidden="true" />
        </button>
        <button type="button" class="pdf-btn" aria-label="Rotate pages" title="Rotate" @click="rotate">
          <RotateCw :size="18" aria-hidden="true" />
        </button>
      </div>
    </footer>
  </div>
</template>

<style scoped>
.pdf-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.5rem;
  height: 2.75rem;
  border-radius: 0.75rem;
  color: var(--color-slate-300);
  transition: background-color 0.15s, color 0.15s;
}
.pdf-btn:hover:not(:disabled) {
  background: var(--color-vault-800);
  color: #fff;
}
.pdf-btn:disabled {
  opacity: 0.4;
}
@media (min-width: 640px) {
  .pdf-btn {
    min-width: 2.25rem;
    height: 2.25rem;
  }
}
.pdf-scroll :deep(.pdfViewer) {
  padding: 0.75rem 0 1.5rem;
}
.pdf-scroll :deep(.pdfViewer .page) {
  margin: 0 auto 0.75rem;
  border: 0;
  box-shadow: 0 4px 24px rgb(0 0 0 / 0.45);
}
.pdf-scroll {
  touch-action: pan-x pan-y;
}
</style>
