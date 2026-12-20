<script setup lang="ts">
import { ref, computed } from 'vue'
import type { FileItem } from '../../types'
import { formatBytes, getFileCategory } from '@/format'
import { useFileItemInteraction } from '../../composables/useFileItemInteraction'
import FileIcon from '@/components/ui/FileIcon.vue'
import { MoreVertical, Play } from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
  isSelected: boolean
}>()

const emit = defineEmits<{
  (e: 'navigate', item: FileItem): void
  (e: 'preview', item: FileItem): void
  (e: 'context-menu', event: MouseEvent, item: FileItem): void
}>()

const thumbError = ref(false)

const category = computed(() => getFileCategory(props.item))
// Categories the server can make a thumbnail for (video frame, PDF first
// page, audio cover art); anything without one falls back to the icon.
const hasThumb = computed(() => ['image', 'video', 'pdf', 'audio'].includes(category.value))

const {
  fileStore,
  handleOpen,
  handleItemClick: handleCardClick,
  handleDoubleClick
} = useFileItemInteraction(() => props.item, {
  onNavigate: (item) => emit('navigate', item),
  onPreview: (item) => emit('preview', item)
})
</script>

<template>
  <div
    data-file-item="true"
    @click="handleCardClick"
    @dblclick="handleDoubleClick"
    @contextmenu.stop.prevent="emit('context-menu', $event, item)"
    class="group relative flex flex-col bg-vault-900/70 border rounded-2xl p-2 sm:p-2.5 transition-all duration-150 cursor-pointer select-none active:bg-vault-850"
    :class="isSelected ? 'border-primary-500 bg-primary-600/10 shadow-lg shadow-primary-950/40 ring-1 ring-primary-500' : 'border-vault-800/80 hover:border-vault-700 hover:bg-vault-850/60'"
  >
    <!-- Top Bar: Checkbox & More Menu -->
    <div class="absolute top-2 left-2 right-2 sm:top-2.5 sm:left-2.5 sm:right-2.5 flex items-center justify-between z-10">
      <div
        class="stop-propagation transition-opacity duration-150 p-1.5 -m-1 rounded-lg cursor-pointer"
        :class="isSelected ? 'opacity-100' : 'opacity-80 sm:opacity-0 sm:group-hover:opacity-100 focus-within:opacity-100'"
        @click.stop="fileStore.toggleSelect(item.path)"
      >
        <label class="flex items-center justify-center p-1 -m-1 cursor-pointer" @click.stop>
          <input
            type="checkbox"
            :aria-label="`Select ${item.name}`"
            :checked="isSelected"
            @change="fileStore.toggleSelect(item.path)"
            class="w-4 h-4 rounded-sm border-vault-700 bg-vault-900/90 text-primary-600 focus:ring-primary-500 cursor-pointer shadow-xs pointer-events-auto"
          />
        </label>
      </div>

      <button
        @click.stop="emit('context-menu', $event, item)"
        class="stop-propagation p-1.5 rounded-lg bg-vault-950/70 text-slate-400 hover:text-white backdrop-blur-md opacity-100 sm:opacity-0 sm:group-hover:opacity-100 transition-opacity"
        title="More Actions"
      >
        <MoreVertical :size="15" />
      </button>
    </div>

    <!-- Preview / Thumbnail Area -->
    <div class="relative h-28 sm:h-32 w-full rounded-xl bg-vault-950/60 flex items-center justify-center overflow-hidden mb-2 border border-vault-850/50">
      <template v-if="hasThumb && !thumbError">
        <img
          :src="fileStore.getThumbnailUrl(item.path)"
          :alt="item.name"
          @error="thumbError = true"
          loading="lazy"
          decoding="async"
          class="w-full h-full object-cover transition-transform duration-300 group-hover:scale-105"
          :class="category === 'pdf' ? 'object-top bg-white' : ''"
        />
        <span
          v-if="category === 'video'"
          class="absolute inset-0 m-auto w-10 h-10 rounded-full bg-black/55 backdrop-blur-sm flex items-center justify-center text-white pointer-events-none"
          aria-hidden="true"
        >
          <Play :size="18" class="fill-current ml-0.5" />
        </span>
        <span
          v-else-if="category === 'pdf'"
          class="absolute bottom-1.5 right-1.5 px-1.5 py-0.5 rounded-md bg-rose-600 text-white text-[10px] font-bold tracking-wide pointer-events-none"
          aria-hidden="true"
        >PDF</span>
      </template>
      <FileIcon v-else :item="item" :size="40" />
    </div>

    <!-- File Meta -->
    <div class="flex flex-col px-1">
      <span
        class="font-medium text-xs text-slate-200 group-hover:text-white truncate rounded-sm"
        :title="item.name"
        tabindex="0"
        role="button"
        :aria-label="item.is_dir ? `Open folder ${item.name}` : `Open ${item.name}`"
        @keydown.enter.prevent="handleOpen($event.timeStamp)"
        @keydown.space.prevent="handleOpen($event.timeStamp)"
      >
        {{ item.name }}
      </span>
      <div class="flex items-center justify-between text-[11px] text-slate-400 mt-0.5">
        <span v-if="item.is_dir">
          {{ item.item_count !== undefined ? `${item.item_count} items` : 'Folder' }}
        </span>
        <span v-else>
          {{ formatBytes(item.size || 0) }}
        </span>
      </div>
    </div>
  </div>
</template>
