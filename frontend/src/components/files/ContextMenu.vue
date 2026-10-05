<script setup lang="ts">
import { onMounted, onUnmounted, computed } from 'vue'
import type { FileItem } from '../../types'
import { isPreviewable, getFileCategory } from '../../utils'
import {
  Eye,
  Download,
  Edit2,
  Copy,
  Scissors,
  Trash2,
  Info,
  X,
  Upload,
  FolderPlus,
  FilePlus,
  ClipboardPaste,
  RefreshCw,
  CheckSquare,
  Sparkles
} from 'lucide-vue-next'

const props = defineProps<{
  visible: boolean
  x: number
  y: number
  item: FileItem | null
  currentPath?: string
  hasClipboard?: boolean
  clipboardCount?: number
  clipboardOp?: 'copy' | 'cut' | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'preview', item: FileItem): void
  (e: 'download', item: FileItem): void
  (e: 'rename', item: FileItem): void
  (e: 'copy', item: FileItem): void
  (e: 'cut', item: FileItem): void
  (e: 'trash', item: FileItem): void
  (e: 'properties', item: FileItem): void
  (e: 'optimize-video', item: FileItem): void
  (e: 'upload-files'): void
  (e: 'upload-folder'): void
  (e: 'new-folder'): void
  (e: 'new-file'): void
  (e: 'paste'): void
  (e: 'properties-current'): void
  (e: 'refresh'): void
  (e: 'select-all'): void
}>()

const isItemMenu = computed(() => props.item !== null)
const canPreview = computed(() => (props.item ? isPreviewable(props.item) : false))

function handleDocumentClick() {
  emit('close')
}

function handleKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape') emit('close')
}

onMounted(() => {
  window.addEventListener('click', handleDocumentClick)
  window.addEventListener('keydown', handleKeyDown)
  window.addEventListener('scroll', handleDocumentClick, true)
})

onUnmounted(() => {
  window.removeEventListener('click', handleDocumentClick)
  window.removeEventListener('keydown', handleKeyDown)
  window.removeEventListener('scroll', handleDocumentClick, true)
})
</script>

<template>
  <Teleport to="body">
    <div v-if="visible">
      <!-- Desktop Backdrop Overlay (prevents background click-through) -->
      <div
        class="hidden sm:block fixed inset-0 z-40 bg-transparent"
        @click="emit('close')"
        @contextmenu.prevent="emit('close')"
      ></div>

      <!-- Desktop Context Menu (sm+ screens) -->
      <div
        class="hidden sm:block fixed z-50 min-w-52 bg-vault-900/95 backdrop-blur-xl border border-vault-700/80 rounded-2xl shadow-2xl shadow-black/80 py-1.5 select-none text-xs text-slate-200"
        :style="{ top: `${y}px`, left: `${x}px` }"
        @click.stop
      >
        <!-- Mode 1: Context Menu for an Item -->
        <template v-if="isItemMenu && item">
        <div class="px-3.5 py-2 border-b border-vault-800 text-[11px] font-semibold text-slate-400 truncate max-w-56">
          {{ item.name }}
        </div>

        <div class="py-1">
          <button
            v-if="canPreview || item.is_dir"
            @click="emit('preview', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Eye :size="15" class="text-primary-400" />
            <span>{{ item.is_dir ? 'Open Folder' : 'Preview' }}</span>
          </button>

          <button
            @click="emit('download', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Download :size="15" class="text-slate-400" />
            <span>{{ item.is_dir ? 'Download as Zip' : 'Download' }}</span>
          </button>

          <button
            @click="emit('rename', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Edit2 :size="15" class="text-slate-400" />
            <span>Rename</span>
          </button>

          <button
            v-if="!item.is_dir && getFileCategory(item) === 'video'"
            @click="emit('optimize-video', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left text-purple-300"
          >
            <Sparkles :size="15" class="text-purple-400" />
            <span>Optimize for Web</span>
          </button>

          <div class="h-px bg-vault-800 my-1"></div>

          <button
            @click="emit('copy', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Copy :size="15" class="text-sky-400" />
            <span>Copy</span>
          </button>

          <button
            @click="emit('cut', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Scissors :size="15" class="text-amber-400" />
            <span>Cut</span>
          </button>

          <div class="h-px bg-vault-800 my-1"></div>

          <button
            @click="emit('trash', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-rose-950/60 text-rose-300 hover:text-rose-100 transition-colors text-left"
          >
            <Trash2 :size="15" class="text-rose-400" />
            <span>Move to Trash</span>
          </button>

          <button
            @click="emit('properties', item); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Info :size="15" class="text-slate-400" />
            <span>Properties</span>
          </button>
        </div>
      </template>

      <!-- Mode 2: Empty Space / Background Context Menu -->
      <template v-else>
        <div class="px-3.5 py-2 border-b border-vault-800 text-[11px] font-semibold text-slate-400 truncate max-w-56 flex items-center justify-between">
          <span>Folder Options</span>
          <span class="font-mono text-[10px] text-slate-500">{{ currentPath || '/' }}</span>
        </div>

        <div class="py-1">
          <!-- Upload actions -->
          <button
            @click="emit('upload-files'); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Upload :size="15" class="text-primary-400" />
            <span>Upload Files</span>
          </button>

          <button
            @click="emit('upload-folder'); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Upload :size="15" class="text-emerald-400" />
            <span>Upload Folder</span>
          </button>

          <div class="h-px bg-vault-800 my-1"></div>

          <!-- New folder / new file -->
          <button
            @click="emit('new-folder'); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <FolderPlus :size="15" class="text-amber-400" />
            <span>New Folder</span>
          </button>

          <button
            @click="emit('new-file'); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <FilePlus :size="15" class="text-sky-400" />
            <span>New File</span>
          </button>

          <!-- Paste action (if clipboard has items) -->
          <template v-if="hasClipboard">
            <div class="h-px bg-vault-800 my-1"></div>
            <button
              @click="emit('paste'); emit('close')"
              class="w-full flex items-center gap-2.5 px-3.5 py-2 bg-primary-600/15 hover:bg-primary-600/25 text-primary-300 hover:text-white transition-colors text-left font-medium"
            >
              <ClipboardPaste :size="15" class="text-primary-400" />
              <span>Paste ({{ clipboardCount }} items)</span>
            </button>
          </template>

          <div class="h-px bg-vault-800 my-1"></div>

          <!-- Properties for current dir -->
          <button
            @click="emit('properties-current'); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <Info :size="15" class="text-slate-400" />
            <span>Folder Properties</span>
          </button>

          <button
            @click="emit('select-all'); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <CheckSquare :size="15" class="text-slate-400" />
            <span>Select All (Ctrl+A)</span>
          </button>

          <button
            @click="emit('refresh'); emit('close')"
            class="w-full flex items-center gap-2.5 px-3.5 py-2 hover:bg-vault-800 hover:text-white transition-colors text-left"
          >
            <RefreshCw :size="15" class="text-slate-400" />
            <span>Refresh</span>
          </button>
        </div>
      </template>
    </div>

    <!-- Mobile Action Sheet (on phone screens) -->
    <transition
      enter-active-class="transition-opacity ease-out duration-150"
      enter-from-class="opacity-0"
      enter-to-class="opacity-100"
      leave-active-class="transition-opacity ease-in duration-100"
      leave-from-class="opacity-100"
      leave-to-class="opacity-0"
    >
      <div
        v-if="visible"
        class="sm:hidden fixed inset-0 z-50 bg-black/60 backdrop-blur-sm flex flex-col justify-end"
        @click="emit('close')"
        @touchstart.self.prevent="emit('close')"
      >
        <div
          class="bg-vault-900 border-t border-vault-700/80 rounded-t-3xl p-4 pb-[max(1.5rem,env(safe-area-inset-bottom))] shadow-2xl space-y-3 animate-in slide-in-from-bottom duration-200"
          @click.stop
        >
          <div class="w-12 h-1 bg-vault-700 rounded-full mx-auto mb-1"></div>

          <!-- Header -->
          <div class="text-center px-4 pb-2 border-b border-vault-800">
            <p class="font-semibold text-sm text-white truncate">{{ isItemMenu ? item?.name : 'Folder Actions' }}</p>
            <p class="text-xs text-slate-500 font-mono mt-0.5">{{ isItemMenu ? item?.path : currentPath || '/' }}</p>
          </div>

          <!-- Action Items (Mobile) -->
          <div v-if="isItemMenu && item" class="grid grid-cols-1 gap-1 text-sm">
            <button
              v-if="canPreview || item.is_dir"
              @click="emit('preview', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Eye :size="18" class="text-primary-400" />
              <span>{{ item.is_dir ? 'Open Folder' : 'Preview' }}</span>
            </button>

            <button
              @click="emit('download', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Download :size="18" class="text-slate-400" />
              <span>{{ item.is_dir ? 'Download as Zip' : 'Download File' }}</span>
            </button>

            <button
              @click="emit('rename', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Edit2 :size="18" class="text-slate-400" />
              <span>Rename</span>
            </button>

            <button
              v-if="!item.is_dir && getFileCategory(item) === 'video'"
              @click="emit('optimize-video', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-purple-300"
            >
              <Sparkles :size="18" class="text-purple-400" />
              <span>Optimize for Web</span>
            </button>

            <button
              @click="emit('copy', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Copy :size="18" class="text-sky-400" />
              <span>Copy</span>
            </button>

            <button
              @click="emit('cut', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Scissors :size="18" class="text-amber-400" />
              <span>Cut</span>
            </button>

            <button
              @click="emit('properties', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Info :size="18" class="text-slate-400" />
              <span>Properties</span>
            </button>

            <button
              @click="emit('trash', item); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl bg-rose-950/40 text-rose-300 active:bg-rose-900/60"
            >
              <Trash2 :size="18" class="text-rose-400" />
              <span>Move to Trash</span>
            </button>
          </div>

          <!-- Mobile Background Actions -->
          <div v-else class="grid grid-cols-1 gap-1 text-sm">
            <button
              @click="emit('upload-files'); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Upload :size="18" class="text-primary-400" />
              <span>Upload Files</span>
            </button>

            <button
              @click="emit('new-folder'); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <FolderPlus :size="18" class="text-amber-400" />
              <span>New Folder</span>
            </button>

            <button
              v-if="hasClipboard"
              @click="emit('paste'); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl bg-primary-600/15 text-primary-300 active:bg-primary-600/25 font-medium"
            >
              <ClipboardPaste :size="18" class="text-primary-400" />
              <span>Paste ({{ clipboardCount }} items)</span>
            </button>

            <button
              @click="emit('properties-current'); emit('close')"
              class="flex items-center gap-3 w-full px-4 py-3 rounded-xl hover:bg-vault-800 active:bg-vault-800 text-slate-200"
            >
              <Info :size="18" class="text-slate-400" />
              <span>Folder Properties</span>
            </button>
          </div>

          <button
            @click="emit('close')"
            class="w-full py-3 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-300 font-medium rounded-xl text-sm"
          >
            Cancel
          </button>
        </div>
      </div>
    </transition>
  </div>
</Teleport>
</template>
