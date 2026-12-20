<script setup lang="ts">
import ModalDialog from '@/components/ui/ModalDialog.vue'
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { useFileStore } from '../../stores/files'
import type { FileItem, FileProperties } from '../../types'
import { formatBytes, formatDate } from '@/format'
import { copyText } from '@/dom/clipboard'
import { useToastStore } from '../../stores/toast'
import FileIcon from '@/components/ui/FileIcon.vue'
import { Info, X, Copy, Check } from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const fileStore = useFileStore()
const properties = ref<FileProperties | null>(null)
const copied = ref(false)
let controller: AbortController | null = null

onMounted(async () => {
  controller = new AbortController()
  try {
    properties.value = await fileStore.getProperties(props.item.path, controller.signal)
  } catch {
    if (controller.signal.aborted) return
    // Fallback to basic file item info
    properties.value = {
      name: props.item.name,
      path: props.item.path,
      is_dir: props.item.is_dir,
      size: props.item.size,
      mime_type: props.item.mime_type,
      created_at: props.item.created_at,
      modified_at: props.item.modified_at,
      permissions: props.item.permissions
    }
  }
})

onBeforeUnmount(() => {
  controller?.abort()
})

async function copySha() {
  const sha = properties.value?.sha256
  if (!sha) return
  if (await copyText(sha)) {
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 2000)
  } else {
    useToastStore().error('Could not copy the checksum. Select it and copy it by hand.')
  }
}
</script>

<template>
  <ModalDialog width-class="max-w-md" @close="emit('close')">
    <template #default="{ titleId }">
      <!-- Title -->
      <div class="flex items-center justify-between mb-5">
        <div class="flex items-center gap-3">
          <div class="p-2 rounded-xl bg-primary-600/15 text-primary-400">
            <Info :size="20" />
          </div>
          <h2 :id="titleId" class="text-base font-semibold text-white">Item Properties</h2>
        </div>
        <button
          @click="emit('close')"
          aria-label="Close"
          class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
        >
          <X :size="16" />
        </button>
      </div>

      <!-- Item Hero Banner -->
      <div class="flex items-center gap-3 p-3.5 bg-vault-950 rounded-xl border border-vault-800 mb-4">
        <FileIcon :item="item" :size="32" />
        <div class="min-w-0 flex-1">
          <h4 class="font-medium text-sm text-white truncate" :title="item.name">{{ item.name }}</h4>
          <p class="text-xs text-slate-400 font-mono truncate">{{ item.path }}</p>
        </div>
      </div>

      <!-- Properties Grid -->
      <div class="space-y-2.5 text-xs">
        <div class="flex justify-between py-1.5 border-b border-vault-800/80">
          <span class="text-slate-400">Type</span>
          <span class="font-medium text-slate-200">{{ properties?.mime_type || (item.is_dir ? 'Directory' : 'File') }}</span>
        </div>

        <div class="flex justify-between py-1.5 border-b border-vault-800/80">
          <span class="text-slate-400">Size</span>
          <span class="font-medium text-slate-200">
            {{ formatBytes(properties?.size || item.size) }} ({{ properties?.size || item.size }} bytes)
          </span>
        </div>

        <div class="flex justify-between py-1.5 border-b border-vault-800/80">
          <span class="text-slate-400">Date Added</span>
          <span class="font-medium text-slate-200">{{ formatDate(properties?.created_at || item.created_at) }}</span>
        </div>

        <div class="flex justify-between py-1.5 border-b border-vault-800/80">
          <span class="text-slate-400">Last Modified</span>
          <span class="font-medium text-slate-200">{{ formatDate(properties?.modified_at || item.modified_at) }}</span>
        </div>

        <div class="flex justify-between py-1.5 border-b border-vault-800/80">
          <span class="text-slate-400">Permissions</span>
          <span class="font-mono text-slate-200">{{ properties?.permissions || item.permissions }}</span>
        </div>

        <div v-if="properties?.sha256" class="pt-1">
          <div class="flex items-center justify-between text-slate-400 mb-1">
            <span>SHA-256 Checksum</span>
            <button
              @click="copySha"
              class="flex items-center gap-1 text-[11px] text-primary-400 hover:text-primary-300"
            >
              <Check v-if="copied" :size="12" />
              <Copy v-else :size="12" />
              <span>{{ copied ? 'Copied' : 'Copy' }}</span>
            </button>
          </div>
          <div class="bg-vault-950 p-2 rounded-lg font-mono text-[10px] text-slate-300 break-all select-all border border-vault-850">
            {{ properties.sha256 }}
          </div>
        </div>
      </div>

      <div class="mt-6 flex justify-end">
        <button
          @click="emit('close')"
          class="px-4 py-2 bg-vault-800 hover:bg-vault-700 text-white rounded-xl text-xs font-medium transition-colors"
        >
          Close
        </button>
      </div>
    </template>
  </ModalDialog>
</template>
