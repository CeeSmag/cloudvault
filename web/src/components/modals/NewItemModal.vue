<script setup lang="ts">
import ModalDialog from '@/components/ui/ModalDialog.vue'
import { errorMessage, validateItemName } from '@/format'
import { useToastStore } from '../../stores/toast'
import { ref, onMounted, nextTick, useId } from 'vue'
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
const inputId = useId()
const errId = useId()
const toast = useToastStore()

onMounted(() => {
  nextTick(() => {
    inputRef.value?.focus()
  })
})

async function submit() {
  if (isSubmitting.value) return
  const trimmed = name.value.trim()
  error.value = validateItemName(trimmed)
  if (error.value) {
    inputRef.value?.focus()
    return
  }

  isSubmitting.value = true
  error.value = null
  try {
    if (props.type === 'folder') {
      await fileStore.createFolder(trimmed)
    } else {
      await fileStore.createFile(trimmed)
    }
    await fileStore.refresh()
    toast.success(`${props.type === 'folder' ? 'Folder' : 'File'} “${trimmed}” created`)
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
  <ModalDialog :busy="isSubmitting" width-class="max-w-sm" @close="emit('close')">
    <template #default="{ titleId }">
      <!-- Title -->
      <div class="flex items-center justify-between mb-4">
        <div class="flex items-center gap-2.5">
          <div class="p-2 rounded-xl bg-primary-600/15 text-primary-400">
            <FolderPlus v-if="type === 'folder'" :size="20" />
            <FilePlus v-else :size="20" />
          </div>
          <h2 :id="titleId" class="text-base font-semibold text-white">
            {{ type === 'folder' ? 'New Folder' : 'New Text File' }}
          </h2>
        </div>
        <button
          @click="emit('close')"
          :disabled="isSubmitting"
          aria-label="Close"
          class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors disabled:opacity-40"
        >
          <X :size="16" />
        </button>
      </div>

      <form @submit.prevent="submit" class="space-y-4">
        <div>
          <label :for="inputId" class="block text-sm font-medium text-slate-300 mb-1.5">
            {{ type === 'folder' ? 'Folder Name' : 'File Name (e.g. notes.txt)' }}
          </label>
          <input
            :id="inputId"
            ref="inputRef"
            v-model="name"
            type="text"
            :aria-invalid="!!error"
            :aria-describedby="error ? errId : undefined"
            autocomplete="off"
            spellcheck="false"
            placeholder="Enter name..."
            class="w-full bg-vault-950 border border-vault-700 rounded-xl px-3.5 py-2.5 text-base sm:text-sm text-slate-200 placeholder-slate-500 focus:outline-hidden focus:border-primary-500 focus:ring-1 focus:ring-primary-500"
          />
          <p v-if="error" :id="errId" role="alert" class="text-sm text-rose-400 mt-1.5">{{ error }}</p>
        </div>

        <div class="flex items-center justify-end gap-2 pt-2">
          <button
            type="button"
            :disabled="isSubmitting"
            @click="emit('close')"
            class="min-h-[44px] px-4 py-2 text-sm font-medium text-slate-300 hover:text-white hover:bg-vault-800 rounded-xl transition-colors disabled:opacity-40"
          >
            Cancel
          </button>
          <button
            type="submit"
            :disabled="isSubmitting"
            :aria-busy="isSubmitting"
            class="min-h-[44px] px-4 py-2 text-sm font-medium bg-primary-600 hover:bg-primary-500 text-white rounded-xl shadow-md shadow-primary-950/40 transition-colors disabled:opacity-60"
          >
            {{ isSubmitting ? 'Creating…' : 'Create' }}
          </button>
        </div>
      </form>
    </template>
  </ModalDialog>
</template>
