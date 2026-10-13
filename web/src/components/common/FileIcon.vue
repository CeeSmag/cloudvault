<script setup lang="ts">
import { computed } from 'vue'
import {
  Folder,
  Image as ImageIcon,
  Film,
  Music,
  FileText,
  FileSpreadsheet,
  FileCode,
  Archive,
  File as GenericFile
} from 'lucide-vue-next'
import { getFileCategory } from '../../utils'
import type { FileItem } from '../../types'

const props = defineProps<{
  item: Partial<FileItem> & { name: string; is_dir: boolean; mime_type?: string }
  size?: number
}>()

const category = computed(() => getFileCategory(props.item))
const iconSize = computed(() => props.size || 20)
</script>

<template>
  <span class="inline-flex items-center justify-center shrink-0">
    <Folder
      v-if="category === 'folder'"
      :size="iconSize"
      class="text-amber-400 fill-amber-400/20"
    />
    <ImageIcon
      v-else-if="category === 'image'"
      :size="iconSize"
      class="text-emerald-400 fill-emerald-400/10"
    />
    <Film
      v-else-if="category === 'video'"
      :size="iconSize"
      class="text-purple-400 fill-purple-400/10"
    />
    <Music
      v-else-if="category === 'audio'"
      :size="iconSize"
      class="text-rose-400 fill-rose-400/10"
    />
    <FileSpreadsheet
      v-else-if="category === 'csv'"
      :size="iconSize"
      class="text-teal-400 fill-teal-400/10"
    />
    <FileCode
      v-else-if="category === 'code'"
      :size="iconSize"
      class="text-indigo-400 fill-indigo-400/10"
    />
    <Archive
      v-else-if="category === 'archive'"
      :size="iconSize"
      class="text-orange-400 fill-orange-400/10"
    />
    <FileText
      v-else-if="['markdown', 'text', 'document', 'pdf'].includes(category)"
      :size="iconSize"
      class="text-sky-400 fill-sky-400/10"
    />
    <GenericFile
      v-else
      :size="iconSize"
      class="text-slate-400 fill-slate-400/10"
    />
  </span>
</template>
