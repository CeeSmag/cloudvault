<script setup lang="ts">
import type { FileItem } from '../../types'
import { Download, X, Film } from 'lucide-vue-next'

defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()
</script>

<template>
  <div class="fixed inset-0 z-50 flex flex-col bg-black/95 backdrop-blur-xl select-none">
    <!-- Top Bar -->
    <div class="h-14 sm:h-16 px-4 sm:px-6 flex items-center justify-between border-b border-vault-850/80 bg-vault-950/60 z-20 pt-[env(safe-area-inset-top)]">
      <div class="flex items-center gap-2.5 sm:gap-3 min-w-0">
        <Film :size="18" class="text-purple-400 shrink-0" />
        <h3 class="text-xs sm:text-sm font-semibold text-white truncate max-w-[200px] sm:max-w-md" :title="item.name">
          {{ item.name }}
        </h3>
      </div>

      <div class="flex items-center gap-1.5">
        <a
          :href="`/api/fs/raw?path=${encodeURIComponent(item.path)}`"
          :download="item.name"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Download Video"
        >
          <Download :size="17" />
        </a>

        <button
          @click="emit('close')"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Close (Esc)"
        >
          <X :size="19" />
        </button>
      </div>
    </div>

    <!-- Video Stage -->
    <div class="flex-1 flex items-center justify-center p-2 sm:p-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
      <video
        controls
        autoplay
        playsinline
        class="max-h-[80vh] max-w-full rounded-xl shadow-2xl border border-vault-800/60 bg-black"
        :src="`/api/fs/raw?path=${encodeURIComponent(item.path)}`"
      >
        Your browser does not support the video tag.
      </video>
    </div>
  </div>
</template>
