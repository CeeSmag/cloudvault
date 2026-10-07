<script setup lang="ts">
import { errorMessage } from '@/utils'
import { ref, watch, onMounted, onUnmounted } from 'vue'
import { useFileStore } from '../stores/files'
import { useUploadStore } from '../stores/upload'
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
import PreviewModal from '../components/preview/PreviewModal.vue'
import {
  ArrowUp,
  ArrowDown,
  FolderOpen,
  ClipboardPaste,
  X,
  UploadCloud,
  Sparkles
} from 'lucide-vue-next'

const fileStore = useFileStore()
const uploadStore = useUploadStore()

// Modals State
const showNewModal = ref(false)
const newItemType = ref<'folder' | 'file'>('folder')
const renamingItem = ref<FileItem | null>(null)
const propertiesItem = ref<FileItem | null>(null)
const deletingItem = ref<FileItem | null>(null)
const previewingItem = ref<FileItem | null>(null)

watch(() => fileStore.previewItem, (val) => {
  if (val) {
    previewingItem.value = val
  }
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

onMounted(async () => {
  await fileStore.loadPath(fileStore.currentPath)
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

function openNewItem(type: 'folder' | 'file') {
  newItemType.value = type
  showNewModal.value = true
}

function handleContextMenu(event: MouseEvent, item: FileItem) {
  event.preventDefault()
  event.stopPropagation()
  contextMenu.value = {
    visible: true,
    x: Math.min(event.clientX, window.innerWidth - 220),
    y: Math.min(event.clientY, window.innerHeight - 300),
    item
  }
}

function handleBackgroundContextMenu(event: MouseEvent) {
  const target = event.target as HTMLElement
  if (target.closest('[data-file-item]') || target.closest('button') || target.closest('input')) {
    return
  }
  event.preventDefault()
  const menuWidth = 220
  const menuHeight = 320
  const x = Math.min(event.clientX, window.innerWidth - menuWidth)
  const y = Math.min(event.clientY, window.innerHeight - menuHeight)
  contextMenu.value = {
    visible: true,
    x: Math.max(10, x),
    y: Math.max(10, y),
    item: null
  }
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
  previewingItem.value = item
}

function handleDragOver(e: DragEvent) {
  e.preventDefault()
  isDragging.value = true
}

function handleDragLeave(e: DragEvent) {
  e.preventDefault()
  isDragging.value = false
}

function handleDrop(e: DragEvent) {
  e.preventDefault()
  isDragging.value = false
  if (e.dataTransfer && e.dataTransfer.files.length > 0) {
    uploadStore.enqueueFiles(Array.from(e.dataTransfer.files), fileStore.currentPath)
  }
}

const optimizeNotification = ref<string>('')

async function handleOptimizeVideo(item: FileItem) {
  try {
    const res = await api.optimizeVideo(item.path)
    optimizeNotification.value = `Web optimization started for '${item.name}' (${res.target})`
    setTimeout(() => {
      fileStore.refresh()
    }, 4000)
    setTimeout(() => {
      optimizeNotification.value = ''
      fileStore.refresh()
    }, 9000)
  } catch (err) {
    optimizeNotification.value = `Failed to optimize: ${errorMessage(err, 'Error')}`
    setTimeout(() => {
      optimizeNotification.value = ''
    }, 5000)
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
  if (!deletingItem.value) return
  if (fileStore.selectedPaths.has(deletingItem.value.path) && fileStore.selectedCount > 1) {
    await fileStore.deleteSelected()
  } else {
    await fileStore.deleteItem(deletingItem.value.path)
  }
  deletingItem.value = null
}
</script>

<template>
  <div
    class="flex-1 flex flex-col h-[100dvh] overflow-hidden bg-vault-950 relative select-none"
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
          @click="fileStore.pasteClipboard()"
          class="px-2.5 py-1 bg-primary-600 hover:bg-primary-500 text-white rounded-lg font-medium transition-colors shadow-sm text-xs"
        >
          Paste Here
        </button>
        <button
          @click="fileStore.clearClipboard()"
          class="p-1 hover:text-white rounded"
          title="Cancel"
        >
          <X :size="14" />
        </button>
      </div>
    </div>

    <!-- Optimization Notification Banner -->
    <div
      v-if="optimizeNotification"
      class="bg-purple-950/90 border-b border-purple-850 px-4 md:px-6 py-2 flex items-center justify-between text-xs text-purple-200 animate-in fade-in"
    >
      <div class="flex items-center gap-2 truncate mr-2">
        <Sparkles :size="16" class="text-purple-400 shrink-0" />
        <span class="truncate">{{ optimizeNotification }}</span>
      </div>
      <button @click="optimizeNotification = ''" class="p-1 hover:text-white rounded">
        <X :size="14" />
      </button>
    </div>

    <!-- Main Content Area -->
    <main
      class="flex-1 overflow-y-auto p-3 sm:p-4 md:p-6 pb-28 md:pb-24"
      @click="handleMainClick"
      @contextmenu.prevent="handleBackgroundContextMenu"
    >
      <!-- Empty folder message -->
      <div
        v-if="!fileStore.isLoading && fileStore.sortedItems.length === 0"
        class="flex flex-col items-center justify-center py-20 text-center select-none"
      >
        <div class="w-14 h-14 md:w-16 md:h-16 rounded-2xl bg-vault-900 border border-vault-800 flex items-center justify-center text-slate-500 mb-3 md:mb-4 shadow-inner">
          <FolderOpen :size="28" class="stroke-[1.5]" />
        </div>
        <h3 class="text-sm font-semibold text-slate-300 mb-1">This folder is empty</h3>
        <p class="text-xs text-slate-500 max-w-xs mb-4">
          Tap Upload in the top bar to add photos, videos, or documents to this directory.
        </p>
        <button
          @click="openNewItem('folder')"
          class="px-4 py-2 bg-vault-900 hover:bg-vault-800 border border-vault-700/80 rounded-xl text-xs font-medium text-slate-300 hover:text-white transition-colors"
        >
          Create Folder
        </button>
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
                  :checked="fileStore.isAllSelected"
                  @change="fileStore.selectAll"
                  class="w-4 h-4 rounded border-vault-700 bg-vault-900 text-primary-600 focus:ring-primary-500 cursor-pointer"
                />
              </th>
              <th class="px-2 md:px-3 py-3 cursor-pointer hover:text-white transition-colors" @click="fileStore.toggleSort('name')">
                <div class="flex items-center gap-1.5">
                  <span>Name</span>
                  <ArrowUp v-if="fileStore.sortKey === 'name' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'name' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </div>
              </th>
              <th class="px-4 py-3 cursor-pointer hover:text-white transition-colors hidden sm:table-cell" @click="fileStore.toggleSort('size')">
                <div class="flex items-center gap-1.5">
                  <span>Size</span>
                  <ArrowUp v-if="fileStore.sortKey === 'size' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'size' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </div>
              </th>
              <th class="px-4 py-3 cursor-pointer hover:text-white transition-colors hidden md:table-cell" @click="fileStore.toggleSort('created_at')">
                <div class="flex items-center gap-1.5">
                  <span>Uploaded</span>
                  <ArrowUp v-if="fileStore.sortKey === 'created_at' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'created_at' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </div>
              </th>
              <th class="px-4 py-3 cursor-pointer hover:text-white transition-colors hidden lg:table-cell" @click="fileStore.toggleSort('modified_at')">
                <div class="flex items-center gap-1.5">
                  <span>Modified</span>
                  <ArrowUp v-if="fileStore.sortKey === 'modified_at' && fileStore.sortOrder === 'asc'" :size="12" class="text-primary-400" />
                  <ArrowDown v-else-if="fileStore.sortKey === 'modified_at' && fileStore.sortOrder === 'desc'" :size="12" class="text-primary-400" />
                </div>
              </th>
              <th class="px-4 py-3 hidden xl:table-cell">Permissions</th>
              <th class="px-2 md:px-4 py-3 text-right">Actions</th>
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
      @paste="fileStore.pasteClipboard()"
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
