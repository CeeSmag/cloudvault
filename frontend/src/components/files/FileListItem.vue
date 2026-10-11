<script setup lang="ts">
import { api } from '@/api/client'
import type { FileItem } from '../../types'
import { useFileStore } from '../../stores/files'
import { useLayoutStore } from '../../stores/layout'
import { formatBytes, formatDate, isPreviewable } from '../../utils'
import { createActivator, createDoubleTapDetector } from '../../utils/tap'
import FileIcon from '../common/FileIcon.vue'
import {
  Download,
  Trash2,
  MoreVertical,
  Edit2
} from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
  isSelected: boolean
}>()

const emit = defineEmits<{
  (e: 'navigate', item: FileItem): void
  (e: 'preview', item: FileItem): void
  (e: 'context-menu', event: MouseEvent, item: FileItem): void
  (e: 'rename', item: FileItem): void
  (e: 'delete', item: FileItem): void
}>()

const fileStore = useFileStore()
const layoutStore = useLayoutStore()

const isDoubleActivation = createDoubleTapDetector()

// One gesture opens the item once, however many events it produces.
const handleOpen = createActivator(() => {
  if (props.item.is_dir) {
    emit('navigate', props.item)
  } else if (isPreviewable(props.item)) {
    emit('preview', props.item)
  } else {
    // Non-previewable file: direct download on double-click
    const a = document.createElement('a')
    a.href = api.getRawUrl(props.item.path)
    a.download = props.item.name
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  }
})

function handleRowClick(e: MouseEvent) {
  // If user tapped checkbox or action button, do not handle row click
  if ((e.target as HTMLElement).closest('.stop-propagation')) {
    return
  }

  // 1. If at least one file is already checked/selected (multi-select mode):
  // "if one file is checked by touching the box the rest of the files/folders can be checked as well but anywhere on there borders."
  if (fileStore.selectedCount > 0) {
    fileStore.toggleSelect(props.item.path, e)
    return
  }

  // 2. No files are checked yet (selectedCount === 0):
  // "selecting a file/folder make it only happen when touching the [check box]"
  // Touching anywhere on the border/card does NOT select the file.

  // 3. Double touch on mobile to open:
  // "1- on mobile phones to open a file or folder make it double touch."
  if (isDoubleActivation(e)) {
    handleOpen(e.timeStamp)
    return
  }

  // On desktop PC, if user holds Ctrl, Cmd or Shift, allow keyboard multi-selection
  if (!layoutStore.isMobile && (e.ctrlKey || e.metaKey || e.shiftKey)) {
    fileStore.toggleSelect(props.item.path, e)
  }
}

function handleDoubleClick(e: MouseEvent) {
  // Double-click opening on desktop (only when not in batch selection mode).
  // The click handler above may already have opened it for this gesture;
  // handleOpen drops the repeat.
  if (fileStore.selectedCount === 0) {
    handleOpen(e.timeStamp)
  }
}

function handleDownload(e: MouseEvent) {
  e.stopPropagation()
  if (props.item.is_dir) {
    const a = document.createElement('a')
    a.href = api.getArchiveDownloadUrl([props.item.path])
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  } else {
    const a = document.createElement('a')
    a.href = api.getRawUrl(props.item.path)
    a.download = props.item.name
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  }
}

function openMenu(e: MouseEvent) {
  e.stopPropagation()
  emit('context-menu', e, props.item)
}
</script>

<template>
  <tr
    data-file-item="true"
    @click="handleRowClick"
    @dblclick="handleDoubleClick"
    @contextmenu.stop.prevent="emit('context-menu', $event, item)"
    class="border-b border-vault-850/60 transition-colors cursor-pointer select-none group active:bg-vault-800/60"
    :class="isSelected ? 'bg-primary-600/15' : 'hover:bg-vault-850/50'"
  >
    <!-- Checkbox column (with touch-friendly padding) -->
    <td
      class="w-10 px-3 md:px-4 py-3 text-center stop-propagation cursor-pointer"
      @click.stop="fileStore.toggleSelect(item.path)"
    >
      <label class="flex items-center justify-center p-1 -m-1 cursor-pointer" @click.stop>
        <input
          type="checkbox"
          :aria-label="`Select ${item.name}`"
          :checked="isSelected"
          @change="fileStore.toggleSelect(item.path)"
          class="w-4 h-4 rounded-sm border-vault-700 bg-vault-900 text-primary-600 focus:ring-primary-500 focus:ring-offset-vault-950 cursor-pointer pointer-events-auto"
        />
      </label>
    </td>

    <!-- Name & Icon column -->
    <td class="px-2 md:px-3 py-3">
      <div class="flex items-center gap-2.5 md:gap-3 min-w-0">
        <FileIcon :item="item" :size="20" class="shrink-0" />
        <div class="flex flex-col min-w-0 flex-1">
          <span
            class="font-medium text-xs md:text-sm text-slate-200 group-hover:text-white truncate max-w-[200px] sm:max-w-sm md:max-w-md rounded-sm"
            :title="item.name"
            tabindex="0"
            role="button"
            :aria-label="item.is_dir ? `Open folder ${item.name}` : `Open ${item.name}`"
            @keydown.enter.prevent="handleOpen($event.timeStamp)"
            @keydown.space.prevent="handleOpen($event.timeStamp)"
          >
            {{ item.name }}
          </span>
          <!-- Mobile sub-label: Size & Date visible under name on small screens -->
          <span class="text-[11px] text-slate-500 sm:hidden">
            <span v-if="item.is_dir">{{ item.item_count !== undefined ? `${item.item_count} items` : 'Folder' }}</span>
            <span v-else>{{ formatBytes(item.size || 0) }}</span>
            • {{ fileStore.sortKey === 'created_at' ? `Uploaded ${formatDate(item.created_at)}` : formatDate(item.modified_at) }}
          </span>
        </div>
      </div>
    </td>

    <!-- Size column (Desktop / Tablet) -->
    <td class="px-4 py-3 text-xs text-slate-400 whitespace-nowrap hidden sm:table-cell">
      <span v-if="item.is_dir" class="text-slate-500">
        {{ item.item_count !== undefined ? `${item.item_count} items` : '-' }}
      </span>
      <span v-else>
        {{ formatBytes(item.size || 0) }}
      </span>
    </td>

    <!-- Uploaded / Date Added column -->
    <td class="px-4 py-3 text-xs text-slate-400 whitespace-nowrap hidden md:table-cell">
      {{ formatDate(item.created_at) }}
    </td>

    <!-- Modified Date column -->
    <td class="px-4 py-3 text-xs text-slate-400 whitespace-nowrap hidden lg:table-cell">
      {{ formatDate(item.modified_at) }}
    </td>

    <!-- Permissions column -->
    <td class="px-4 py-3 text-xs font-mono text-slate-500 whitespace-nowrap hidden xl:table-cell">
      {{ item.permissions || '-' }}
    </td>

    <!-- Actions column -->
    <td class="px-2 md:px-4 py-3 text-right whitespace-nowrap w-12 sm:w-28 stop-propagation" @click.stop>
      <!-- Desktop hover actions -->
      <div class="hidden sm:flex items-center justify-end gap-1 opacity-0 group-hover:opacity-100 transition-opacity">
        <button
          @click.stop="handleDownload"
          class="stop-propagation p-1.5 text-slate-400 hover:text-white hover:bg-vault-800 rounded-lg transition-colors"
          title="Download"
        >
          <Download :size="15" />
        </button>
        <button
          @click.stop="emit('rename', item)"
          class="stop-propagation p-1.5 text-slate-400 hover:text-white hover:bg-vault-800 rounded-lg transition-colors"
          title="Rename"
        >
          <Edit2 :size="15" />
        </button>
        <button
          @click.stop="emit('delete', item)"
          class="stop-propagation p-1.5 text-slate-400 hover:text-rose-400 hover:bg-vault-800 rounded-lg transition-colors"
          title="Move to Trash"
        >
          <Trash2 :size="15" />
        </button>
        <button
          @click.stop="openMenu"
          class="stop-propagation p-1.5 text-slate-400 hover:text-white hover:bg-vault-800 rounded-lg transition-colors"
          title="More Options"
        >
          <MoreVertical :size="15" />
        </button>
      </div>

      <!-- Mobile: Always visible 3-dot trigger with touch target -->
      <div class="sm:hidden flex justify-end stop-propagation">
        <button
          @click.stop="openMenu"
          class="stop-propagation p-2 text-slate-400 active:text-white rounded-lg active:bg-vault-800"
          title="Options"
        >
          <MoreVertical :size="18" />
        </button>
      </div>
    </td>
  </tr>
</template>
