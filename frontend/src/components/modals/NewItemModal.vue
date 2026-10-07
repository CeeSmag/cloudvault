<script setup lang="ts">
import { errorMessage } from '@/utils'
import { ref, onMounted, nextTick } from 'vue'
import { api } from '../../api/client'
import { useFileStore } from '../../stores/files'
import { FolderPlus, FilePlus, X } from 'lucide-vue-next'

const props = defineProps<{
  type: 'folder' | 'file'
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'created', name: string): void
}>()

const fileStore = useFileStore()
const name = ref('')
const inputRef = ref<HTMLInputElement | null>(null)
const error = ref<string | null>(null)
const isSubmitting = ref(false)

onMounted(() => {
  nextTick(() => {
    inputRef.value?.focus()
  })
})

async function submit() {
  const trimmed = name.value.trim()
  if (!trimmed) {
    error.value = 'Name cannot be empty'
    return
  }

  isSubmitting.value = true
  error.value = null
  try {
    if (props.type === 'folder') {
      await api.createFolder(fileStore.currentPath, trimmed)
    } else {
      await api.createFile(fileStore.currentPath, trimmed)
    }
    await fileStore.refresh()
    emit('created', trimmed)
    emit('close')
  } catch (err) {
    error.value = errorMessage(err, 'Operation failed')
  } finally {
    isSubmitting.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <div
      class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/70 backdrop-blur-sm select-none"
      @click="emit('close')"
      @touchstart.self.prevent="emit('close')"
    >
      <div
        @click.stop
        class="w-full max-w-sm bg-vault-900 border border-vault-700/80 rounded-2xl shadow-2xl p-6 text-slate-200"
      >
      <!-- Title -->
      <div class="flex items-center justify-between mb-4">
        <div class="flex items-center gap-2.5">
          <div class="p-2 rounded-xl bg-primary-600/15 text-primary-400">
            <FolderPlus v-if="type === 'folder'" :size="20" />
            <FilePlus v-else :size="20" />
          </div>
          <h3 class="text-base font-semibold text-white">
            {{ type === 'folder' ? 'New Folder' : 'New Text File' }}
          </h3>
        </div>
        <button
          @click="emit('close')"
          class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
        >
          <X :size="16" />
        </button>
      </div>

      <form @submit.prevent="submit" class="space-y-4">
        <div>
          <label class="block text-xs font-medium text-slate-400 mb-1.5">
            {{ type === 'folder' ? 'Folder Name' : 'File Name (e.g. notes.txt)' }}
          </label>
          <input
            ref="inputRef"
            v-model="name"
            type="text"
            placeholder="Enter name..."
            class="w-full bg-vault-950 border border-vault-700 rounded-xl px-3.5 py-2.5 text-base sm:text-sm text-slate-200 placeholder-slate-500 focus:outline-none focus:border-primary-500 focus:ring-1 focus:ring-primary-500"
          />
          <p v-if="error" class="text-xs text-rose-400 mt-1.5">{{ error }}</p>
        </div>

        <div class="flex items-center justify-end gap-2 pt-2">
          <button
            type="button"
            @click="emit('close')"
            class="px-4 py-2 text-xs font-medium text-slate-400 hover:text-white hover:bg-vault-800 rounded-xl transition-colors"
          >
            Cancel
          </button>
          <button
            type="submit"
            :disabled="isSubmitting"
            class="px-4 py-2 text-xs font-medium bg-primary-600 hover:bg-primary-500 text-white rounded-xl shadow-md shadow-primary-950/40 transition-colors disabled:opacity-50"
          >
            {{ isSubmitting ? 'Creating...' : 'Create' }}
          </button>
        </div>
      </form>
    </div>
  </div>
</Teleport>
</template>
