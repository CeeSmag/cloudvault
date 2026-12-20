<script setup lang="ts">
import { ref, onBeforeUnmount } from 'vue'
import { useFileStore } from '../../stores/files'
import type { FileItem } from '../../types'
import { Music, Download, X } from 'lucide-vue-next'

const fileStore = useFileStore()

defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const audioRef = ref<HTMLAudioElement | null>(null)

onBeforeUnmount(() => {
  if (audioRef.value) {
    audioRef.value.pause()
    audioRef.value.src = ''
    audioRef.value.load()
  }
})
</script>

<template>
  <div
    class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/80 backdrop-blur-md select-none"
    @click.self="emit('close')"
  >
    <div class="w-full max-w-lg bg-vault-900 border border-vault-700/80 rounded-2xl shadow-2xl p-6 text-slate-200">
      <!-- Header -->
      <div class="flex items-center justify-between mb-6">
        <div class="flex items-center gap-3 min-w-0">
          <div class="p-3 rounded-2xl bg-rose-500/15 text-rose-400">
            <Music :size="24" />
          </div>
          <div class="min-w-0">
            <h3 class="text-sm font-semibold text-white truncate" :title="item.name">
              {{ item.name }}
            </h3>
            <p class="text-xs text-slate-400">Audio playback</p>
          </div>
        </div>

        <div class="flex items-center gap-1">
          <a
            :href="fileStore.getRawUrl(item.path)"
            :download="item.name"
            class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Download Audio"
          >
            <Download :size="18" />
          </a>
          <button
            @click="emit('close')"
            class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            title="Close"
          >
            <X :size="18" />
          </button>
        </div>
      </div>

      <!-- HTML5 Audio -->
      <audio
        ref="audioRef"
        controls
        autoplay
        class="w-full rounded-xl bg-vault-950 p-2 border border-vault-800"
        :src="fileStore.getRawUrl(item.path)"
      >
        Your browser does not support the audio element.
      </audio>
    </div>
  </div>
</template>
