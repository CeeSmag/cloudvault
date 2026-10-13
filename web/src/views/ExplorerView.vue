<script setup lang="ts">
import { errorMessage } from '@/utils'
import { ref, computed, watch, onMounted, onUnmounted, defineAsyncComponent } from 'vue'
import { useRoute } from 'vue-router'
import { useFileStore } from '../stores/files'
import { useUploadStore } from '../stores/upload'
import { useOptimizeStore } from '../stores/optimize'
import { useToastStore } from '../stores/toast'
import { collectDropped } from '../utils/uploadSources'
import { api } from '../api/client'
import type { FileItem } from '../types'
import Navbar from '../components/layout/Navbar.vue'
import FileListItem from '../components/files/FileListItem.vue'
import FileGridCard from '../components/files/FileGridCard.vue'
import BatchActionBar from '../components/files/BatchActionBar.vue'
import ContextMenu from '../components/files/ContextMenu.vue'
import NewItemModal from '../components/modals/NewItemModal.vue'
import RenameModal from '../components/modals/RenameModal.vue'
import PropertiesModal from '../components/modals/PropertiesModal.vue'
import ConfirmModal from '../components/modals/ConfirmModal.vue'
import {
  ArrowUp,
  ArrowDown,
  FolderOpen,
  ClipboardPaste,
  X,
  UploadCloud,
  AlertTriangle,
  RefreshCw,
  Home
} from 'lucide-vue-next'

// Previews (video player, markdown, CSV, code editor) load on first use.
const PreviewModal = defineAsyncComponent(() => import('../components/preview/PreviewModal.vue'))

const fileStore = useFileStore()
const route = useRoute()
const uploadStore = useUploadStore()
const optimizeStore = useOptimizeStore()
const toast = useToastStore()

// The upload and conversion windows sit over the bottom of a phone screen,
// so the list gets enough room below to scroll clear of them.
const hudVisible = computed(() => uploadStore.isVisible || optimizeStore.isHUDVisible)

// Modals State
const showNewModal = ref(false)
const newItemType = ref<'folder' | 'file'>('folder')
const renamingItem = ref<FileItem | null>(null)
const propertiesItem = ref<FileItem | null>(null)
const deletingItem = ref<FileItem | null>(null)
const isDeleting = ref(false)
const isPasting = ref(false)
const previewingItem = ref<FileItem | null>(null)

watch(() => fileStore.previewItem, (val) => {
  if (val) handlePreview(val)
})

// Context Menu State
const contextMenu = ref<{
  visible: boolean
  x: number
  y: number
  item: FileItem | null
}>({
  visible: false,
  x: 0,
  y: 0,
  item: null
})

// Upload inputs ref
const fileUploadInput = ref<HTMLInputElement | null>(null)
const folderUploadInput = ref<HTMLInputElement | null>(null)

// Drag and drop state
const isDragging = ref(false)

// The open folder comes from the URL (#/?path=...), so refresh, Back/Forward
// and deep links all land in the right place.
watch(
  () => route.query.path,
  (p) => fileStore.fetchDir(typeof p === 'string' ? p : '/'),
  { immediate: true }
)

onMounted(() => {
  window.addEventListener('keydown', handleGlobalKeydown)
})

onUnmounted(() => {
  window.removeEventListener('keydown', handleGlobalKeydown)
})

function handleGlobalKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    fileStore.clearSelection()
    contextMenu.value.visible = false
  }
  if ((e.ctrlKey || e.metaKey) && e.key === 'a' && !['INPUT', 'TEXTAREA'].includes((e.target as HTMLElement).tagName)) {
    e.preventDefault()
    fileStore.selectAll()
  }
}

function ariaSort(key: string): 'ascending' | 'descending' | 'none' {
  if (fileStore.sortKey !== key) return 'none'
  return fileStore.sortOrder === 'asc' ? 'ascending' : 'descending'
}

function openNewItem(type: 'folder' | 'file') {
  newItemType.value = type
  showNewModal.value = true
}

// The menu measures itself and stays inside the window, so the pointer
// position is passed through unchanged (fixed estimates used to push long
// menus off the bottom edge).
function handleContextMenu(event: MouseEvent, item: FileItem) {
  event.preventDefault()
  event.stopPropagation()
  contextMenu.value = { visible: true, x: event.clientX, y: event.clientY, item }
}

function handleBackgroundContextMenu(event: MouseEvent) {
  const target = event.target as HTMLElement
  if (target.closest('[data-file-item]') || target.closest('button') || target.closest('input')) {
    return
  }
  event.preventDefault()
  contextMenu.value = { visible: true, x: event.clientX, y: event.clientY, item: null }
}

function handleMainClick(e: MouseEvent) {
  const target = e.target as HTMLElement
  if (target.closest('[data-file-item]') || target.closest('button') || target.closest('input')) {
    return
  }
  fileStore.clearSelection()
  contextMenu.value.visible = false
}

function triggerUploadFiles() {
  fileUploadInput.value?.click()
}

function triggerUploadFolder() {
  folderUploadInput.value?.click()
}

function handleFileUpload(e: Event) {
  const target = e.target as HTMLInputElement
  if (target.files && target.files.length > 0) {
    uploadStore.enqueueFiles(Array.from(target.files), fileStore.currentPath)
    target.value = ''
  }
}

function handleCurrentFolderProperties() {
  const currentPath = fileStore.currentPath || '/'
  const parts = currentPath.split('/').filter(Boolean)
  const dirName = parts.length > 0 ? parts[parts.length - 1] : 'Home'
  propertiesItem.value = {
    name: dirName,
    path: currentPath,
    is_dir: true,
    size: 0,
    mime_type: 'inode/directory',
    created_at: '',
    modified_at: new Date().toISOString(),
    permissions: ''
  }
}

function handleNavigate(item: FileItem) {
  fileStore.loadPath(item.path)
}

function handlePreview(item: FileItem) {
  // The context menu's "Open Folder" sends folders here too; they are opened,
  // not previewed (they used to land on the "No Preview Available" card).
  if (item.is_dir) {
    fileStore.loadPath(item.path)
    return
  }
  previewingItem.value = item
}

/** True for a drag that carries files (not selected text or a link). */
function hasFiles(e: DragEvent): boolean {
  const types = e.dataTransfer?.types
  return !!types && Array.from(types).includes('Files')
}

// dragenter/dragleave also fire while the pointer crosses rows inside the
// page, so they are counted: the overlay only disappears once the drag has
// really left the window (it used to flicker over every row).
let dragDepth = 0

function handleDragEnter(e: DragEvent) {
  if (!hasFiles(e)) return
  dragDepth++
  isDragging.value = true
}

function handleDragOver(e: DragEvent) {
  if (!hasFiles(e)) return
  e.preventDefault()
  isDragging.value = true
}

function handleDragLeave(e: DragEvent) {
  if (!hasFiles(e)) return
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) isDragging.value = false
}

async function handleDrop(e: DragEvent) {
  e.preventDefault()
  dragDepth = 0
  isDragging.value = false
  if (!e.dataTransfer) return
  // Dropped folders are walked so their subfolders are kept.
  const { sources, emptyDirs } = await collectDropped(e.dataTransfer)
  if (sources.length || emptyDirs.length) {
    uploadStore.enqueueSources(sources, fileStore.currentPath, emptyDirs)
  }
}

async function handleOptimizeVideo(item: FileItem) {
  try {
    await api.optimizeVideo(item.path)
    toast.info(`Converting “${item.name}” to a web-friendly MP4. Progress appears in the corner.`)
    setTimeout(() => fileStore.refresh(), 4000)
  } catch (err) {
    toast.error(errorMessage(err, `Couldn't start converting “${item.name}”.`))
  }
}

async function handlePaste() {
  if (isPasting.value) return
  const count = fileStore.clipboard.paths.length
  const op = fileStore.clipboard.op
  isPasting.value = true
  try {
    await fileStore.pasteClipboard()
    toast.success(`${op === 'cut' ? 'Moved' : 'Copied'} ${count} item${count === 1 ? '' : 's'} here`)
  } catch (err) {
    toast.error(errorMessage(err, 'Paste failed. Nothing was changed.'))
  } finally {
    isPasting.value = false
  }
}

function handleContextMenuDownload(item: FileItem) {
  if (fileStore.selectedPaths.has(item.path) && fileStore.selectedCount > 1) {
    fileStore.downloadSelected()
  } else {
    fileStore.downloadItem(item)
  }
}

function handleContextMenuCopy(item: FileItem) {
  if (fileStore.selectedPaths.has(item.path) && fileStore.selectedCount > 1) {
    fileStore.copySelected()
  } else {
    fileStore.copyItem(item)
  }
}

function handleContextMenuCut(item: FileItem) {
  if (fileStore.selectedPaths.has(item.path) && fileStore.selectedCount > 1) {
    fileStore.cutSelected()
  } else {
    fileStore.cutItem(item)
  }
}

async function handleDeleteConfirm() {
  const item = deletingItem.value
  if (!item || isDeleting.value) return
  isDeleting.value = true
  try {
    if (fileStore.selectedPaths.has(item.path) && fileStore.selectedCount > 1) {
      const { moved, failed } = await fileStore.deleteSelected()
      if (failed.length) {
        toast.error(`Moved ${moved} item${moved === 1 ? '' : 's'} to the trash; ${failed.length} could not be moved.`)
      } else {
        toast.success(`Moved ${moved} item${moved === 1 ? '' : 's'} to the trash`)
      }
    } else {
      await fileStore.deleteItem(item.path)
      toast.success(`Moved “${item.name}” to the trash`)
    }
    deletingItem.value = null
  } catch (err) {
    toast.error(errorMessage(err, `Couldn't move “${item.name}” to the trash.`))
  } finally {
    isDeleting.value = false
  }
}
</script>

<template>
  <div
    class="flex-1 flex flex-col h-dvh overflow-hidden bg-vault-950 relative select-none"
    @dragenter="handleDragEnter"
    @dragover="handleDragOver"
    @dragleave="handleDragLeave"
    @drop="handleDrop"
  >
    <!-- Top Navigation Bar -->
    <Navbar
      @new-folder="openNewItem('folder')"
      @new-file="openNewItem('file')"
    />

    <!-- Clipboard Banner if items are copied or cut -->
    <div
      v-if="fileStore.clipboard.op"
      class="bg-primary-950/80 border-b border-primary-800/60 px-4 md:px-6 py-2 flex items-center justify-between text-xs text-primary-200"
    >
      <div class="flex items-center gap-2 truncate mr-2">
        <ClipboardPaste :size="16" class="text-primary-400 shrink-0" />
        <span class="truncate">
          {{ fileStore.clipboard.paths.length }} item(s) in clipboard ({{ fileStore.clipboard.op === 'cut' ? 'Cut' : 'Copy' }})
        </span>
      </div>
      <div class="flex items-center gap-2 shrink-0">
        <button
          @click="handlePaste"
          :disabled="isPasting"
          :aria-busy="isPasting"
          class="min-h-[36px] px-3 py-1 bg-primary-600 hover:bg-primary-500 text-white rounded-lg font-medium transition-colors shadow-xs text-xs disabled:opacity-60"
        >
          {{ isPasting ? 'Pasting…' : 'Paste here' }}
        </button>
        <button
          @click="fileStore.clearClipboard()"
          class="p-2 hover:text-white rounded-sm"
          aria-label="Clear clipboard"
          title="Clear clipboard"
        >
          <X :size="14" />
        </button>
      </div>
    </div>

    <!-- Main Content Area -->
    <main
      id="main-content"
      tabindex="-1"
      aria-label="Files"
      class="flex-1 overflow-y-auto p-3 sm:p-4 md:p-6 focus:outline-hidden"
      :class="hudVisible ? 'pb-[21rem] md:pb-28' : 'pb-28 md:pb-24'"
      @click="handleMainClick"
      @contextmenu.prevent="handleBackgroundContextMenu"
    >
      <!-- Loading skeleton (first load of a folder) -->
      <div
        v-if="fileStore.isLoading && fileStore.sortedItems.length === 0"
        class="bg-vault-900/60 border border-vault-800/80 rounded-2xl overflow-hidden"
        role="status"
        aria-label="Loading folder"
      >
        <div v-for="n in 6" :key="n" class="flex items-center gap-3 px-4 py-3.5 border-b border-vault-850/50 last:border-0">
          <div class="w-4 h-4 rounded-sm bg-vault-800 animate-pulse"></div>
          <div class="w-5 h-5 rounded-sm bg-vault-800 animate-pulse"></div>
          <div class="h-3 rounded-sm bg-vault-800 animate-pulse" :style="{ width: `${30 + ((n * 17) % 40)}%` }"></div>
        </div>
      </div>

      <!-- Load error: say what happened and offer a way forward -->
      <div
        v-else-if="fileStore.error"
        role="alert"
        class="flex flex-col items-center justify-center py-16 text-center"
      >
        <div class="w-14 h-14 rounded-2xl bg-rose-950/60 border border-rose-800/60 flex items-center justify-center text-rose-400 mb-4" aria-hidden="true">
          <AlertTriangle :size="26" />
        </div>
        <h2 class="text-base font-semibold text-slate-100 mb-1">Couldn't open this folder</h2>
        <p class="text-sm text-slate-400 max-w-sm mb-5">{{ fileStore.error }}</p>
        <div class="flex flex-wrap items-center justify-center gap-2">
          <button
            type="button"
            @click="fileStore.refresh()"
            class="min-h-[44px] px-4 py-2 bg-primary-600 hover:bg-primary-500 text-white rounded-xl text-sm font-medium flex items-center gap-2"
          >
            <RefreshCw :size="16" aria-hidden="true" /> Try again
          </button>
          <button
            v-if="fileStore.currentPath !== '/'"
            type="button"
            @click="fileStore.loadPath('/')"
            class="min-h-[44px] px-4 py-2 bg-vault-900 hover:bg-vault-800 border border-vault-700 rounded-xl text-sm font-medium text-slate-200 flex items-center gap-2"
          >
            <Home :size="16" aria-hidden="true" /> Go to Home
          </button>
        </div>
      </div>

      <!-- Empty folder (or no search results) -->
      <div
        v-else-if="!fileStore.isLoading && fileStore.sortedItems.length === 0"
        class="flex flex-col items-center justify-center py-20 text-center"
      >
        <div class="w-14 h-14 md:w-16 md:h-16 rounded-2xl bg-vault-900 border border-vault-800 flex items-center justify-center text-slate-400 mb-3 md:mb-4 shadow-inner" aria-hidden="true">
          <FolderOpen :size="28" class="stroke-[1.5]" />
        </div>
        <template v-if="fileStore.searchQuery">
          <h2 class="text-base font-semibold text-slate-200 mb-1">No matches for “{{ fileStore.searchQuery }}”</h2>
          <p class="text-sm text-slate-400 max-w-xs">Try a shorter or different name. Search looks in this folder and its subfolders.</p>
        </template>
        <template v-else>
          <h2 class="text-base font-semibold text-slate-200 mb-1">This folder is empty</h2>
          <p class="text-sm text-slate-400 max-w-xs mb-5">Upload photos, videos or documents, or drop files anywhere on this page.</p>
          <div class="flex flex-wrap items-center justify-center gap-2">
            <button
              type="button"
              @click="triggerUploadFiles"
              class="min-h-[44px] px-4 py-2 bg-primary-600 hover:bg-primary-500 text-white rounded-xl text-sm font-medium flex items-center gap-2"
            >
              <UploadCloud :size="16" aria-hidden="true" /> Upload files
            </button>
            <button
              type="button"
              @click="openNewItem('folder')"
              class="min-h-[44px] px-4 py-2 bg-vault-900 hover:bg-vault-800 border border-vault-700/80 rounded-xl text-sm font-medium text-slate-200 hover:text-white transition-colors"
            >
              Create folder
            </button>
          </div>
        </template>
      </div>

      <!-- List View Mode -->
      <div
        v-else-if="fileStore.viewMode === 'list'"
        class="bg-vault-900/60 border border-vault-800/80 rounded-2xl overflow-hidden shadow-xl"
      >
        <table class="w-full text-left border-collapse">
          <thead
            @contextmenu.stop
            class="bg-vault-900/90 border-b border-vault-800 text-[11px] font-semibold text-slate-400 select-none"
          >
            <tr>
              <th class="w-10 px-3 md:px-4 py-3 text-center">
                <input
                  type="checkbox"
                  aria-label="Select all items"
                  :checked="fileStore.isAllSelected"
                  @change="fileStore.selectAll"
                  class="w-4 h-4 rounded-sm border-vault-700 bg-vault-900 text-primary-600 focus:ring-primary-500 cursor-pointer"
                />
              </th>
              <th class="px-2 md:px-3 py-3" :aria-sort="ariaSort('name')">
                <button type="button" @click="fileStore.toggleSort('name')" class="flex items-center gap-1.5 hover:text-white transition-colors rounded-sm">
                  <span>Name</span>
                  <ArrowUp v-if="fileStore.sortKey === 'name' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'name' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </button>
              </th>
              <th class="px-4 py-3 hidden sm:table-cell" :aria-sort="ariaSort('size')">
                <button type="button" @click="fileStore.toggleSort('size')" class="flex items-center gap-1.5 hover:text-white transition-colors rounded-sm">
                  <span>Size</span>
                  <ArrowUp v-if="fileStore.sortKey === 'size' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'size' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </button>
              </th>
              <th class="px-4 py-3 hidden md:table-cell" :aria-sort="ariaSort('created_at')">
                <button type="button" @click="fileStore.toggleSort('created_at')" class="flex items-center gap-1.5 hover:text-white transition-colors rounded-sm">
                  <span>Uploaded</span>
                  <ArrowUp v-if="fileStore.sortKey === 'created_at' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'created_at' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </button>
              </th>
              <th class="px-4 py-3 hidden lg:table-cell" :aria-sort="ariaSort('modified_at')">
                <button type="button" @click="fileStore.toggleSort('modified_at')" class="flex items-center gap-1.5 hover:text-white transition-colors rounded-sm">
                  <span>Modified</span>
                  <ArrowUp v-if="fileStore.sortKey === 'modified_at' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'modified_at' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </button>
              </th>
              <th class="px-4 py-3 hidden xl:table-cell">Permissions</th>
              <th class="px-2 md:px-4 py-3 text-right"><span class="sr-only md:not-sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-vault-850/50">
            <FileListItem
              v-for="item in fileStore.sortedItems"
              :key="item.path"
              :item="item"
              :is-selected="fileStore.selectedPaths.has(item.path)"
              @navigate="handleNavigate"
              @preview="handlePreview"
              @context-menu="handleContextMenu"
              @rename="renamingItem = $event"
              @delete="deletingItem = $event"
            />
          </tbody>
        </table>
      </div>

      <!-- Mosaic / Grid Gallery View Mode -->
      <div
        v-else
        class="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6 gap-2.5 sm:gap-3.5"
      >
        <FileGridCard
          v-for="item in fileStore.sortedItems"
          :key="item.path"
          :item="item"
          :is-selected="fileStore.selectedPaths.has(item.path)"
          @navigate="handleNavigate"
          @preview="handlePreview"
          @context-menu="handleContextMenu"
        />
      </div>
    </main>

    <!-- Floating Batch Actions Toolbar -->
    <BatchActionBar />

    <!-- Hidden file & folder inputs for context menu uploads -->
    <input
      ref="fileUploadInput"
      type="file"
      multiple
      class="hidden"
      @change="handleFileUpload"
    />
    <input
      ref="folderUploadInput"
      type="file"
      webkitdirectory
      directory
      multiple
      class="hidden"
      @change="handleFileUpload"
    />

    <!-- Context Menu / Mobile Action Sheet -->
    <ContextMenu
      :visible="contextMenu.visible"
      :x="contextMenu.x"
      :y="contextMenu.y"
      :item="contextMenu.item"
      :current-path="fileStore.currentPath"
      :has-clipboard="!!fileStore.clipboard.op && fileStore.clipboard.paths.length > 0"
      :clipboard-count="fileStore.clipboard.paths.length"
      :clipboard-op="fileStore.clipboard.op"
      @close="contextMenu.visible = false"
      @preview="handlePreview"
      @download="handleContextMenuDownload"
      @rename="renamingItem = $event"
      @copy="handleContextMenuCopy"
      @cut="handleContextMenuCut"
      @trash="deletingItem = $event"
      @properties="propertiesItem = $event"
      @upload-files="triggerUploadFiles"
      @upload-folder="triggerUploadFolder"
      @new-folder="openNewItem('folder')"
      @new-file="openNewItem('file')"
      @paste="handlePaste"
      @properties-current="handleCurrentFolderProperties"
      @optimize-video="handleOptimizeVideo"
      @refresh="fileStore.refresh()"
      @select-all="fileStore.selectAll()"
    />

    <!-- Drag and Drop Overlay Indicator (Desktop) -->
    <div
      v-if="isDragging"
      class="fixed inset-0 z-50 bg-primary-950/80 backdrop-blur-md border-4 border-dashed border-primary-500 rounded-2xl m-4 flex flex-col items-center justify-center text-white pointer-events-none select-none"
    >
      <UploadCloud :size="64" class="text-primary-400 mb-4 animate-bounce" />
      <h2 class="text-xl font-bold">Drop files to upload</h2>
      <p class="text-sm text-primary-300">Files will be uploaded to {{ fileStore.currentPath }}</p>
    </div>

    <!-- Modals -->
    <NewItemModal
      v-if="showNewModal"
      :type="newItemType"
      @close="showNewModal = false"
    />

    <RenameModal
      v-if="renamingItem"
      :item="renamingItem"
      @close="renamingItem = null"
    />

    <PropertiesModal
      v-if="propertiesItem"
      :item="propertiesItem"
      @close="propertiesItem = null"
    />

    <ConfirmModal
      v-if="deletingItem"
      title="Move to Trash"
      :message="`Are you sure you want to move '${deletingItem.name}' to the trash bin?`"
      confirm-text="Move to Trash"
      danger
      :busy="isDeleting"
      busy-text="Moving…"
      @confirm="handleDeleteConfirm"
      @cancel="deletingItem = null"
    />

    <!-- Media Previews -->
    <PreviewModal
      v-if="previewingItem"
      :item="previewingItem"
      @close="previewingItem = null; fileStore.closePreview()"
      @change-item="previewingItem = $event"
    />
  </div>
</template>
