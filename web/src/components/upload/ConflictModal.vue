<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import { useUploadStore } from '../../stores/upload'
import { formatBytes, formatDate } from '@/format'
import {
  AlertTriangle,
  FileDiff,
  Copy,
  ArrowRight,
  X
} from 'lucide-vue-next'
import type { ConflictResolution } from '../../types'

const uploadStore = useUploadStore()
const applyToAll = ref(false)
const isFolder = computed(() => !!uploadStore.activeConflict?.item.isFolder)

watch(
  () => uploadStore.activeConflict,
  (next) => {
    if (!next) applyToAll.value = false
  }
)

function resolve(choice: ConflictResolution) {
  if (uploadStore.activeConflict) {
    uploadStore.activeConflict.resolve(choice, applyToAll.value)
  }
}

function cancel() {
  uploadStore.abortAll()
}
</script>

<template>
  <!-- The upload waits for an answer, so the dialog cannot be dismissed
       (busy): Esc and the backdrop do nothing, Tab stays inside it, and the
       first button is focused. One of the choices has to be made. -->
  <ModalDialog
    v-if="uploadStore.activeConflict"
    role="alertdialog"
    busy
    width-class="max-w-md"
    @close="() => {}"
  >
    <template #default="{ titleId }">
      <!-- Title -->
      <div class="flex items-center gap-3 mb-4">
        <div class="p-2.5 rounded-xl bg-amber-500/10 text-amber-400 border border-amber-500/20">
          <AlertTriangle :size="22" />
        </div>
        <div>
          <h3 :id="titleId" class="text-base font-semibold text-white">{{ isFolder ? 'Folder Already Exists' : 'File Already Exists' }}</h3>
          <p class="text-xs text-slate-400">{{ isFolder ? 'A folder with this name is already here' : 'Choose how to resolve this duplicate' }}</p>
        </div>
      </div>

      <!-- File Name Banner -->
      <div class="bg-vault-950 p-3 rounded-xl border border-vault-800 text-xs font-mono text-primary-300 break-all mb-4">
        {{ uploadStore.activeConflict.item.name }}
      </div>

      <!-- Comparison Cards -->
      <div class="grid grid-cols-2 gap-3 mb-5 text-xs">
        <!-- Existing File -->
        <div class="bg-vault-950/60 p-3 rounded-xl border border-vault-800 flex flex-col justify-between">
          <span class="text-[10px] uppercase font-semibold text-slate-500 mb-1">Existing in Vault</span>
          <div class="space-y-1">
            <div class="font-medium text-slate-300">
              <template v-if="isFolder">{{ uploadStore.activeConflict.item.existingItem?.item_count ?? 0 }} items</template>
              <template v-else>{{ formatBytes(uploadStore.activeConflict.item.existingItem?.size || 0) }}</template>
            </div>
            <div class="text-[11px] text-slate-500">
              {{ formatDate(uploadStore.activeConflict.item.existingItem?.modified_at || '') }}
            </div>
          </div>
        </div>

        <!-- Incoming File -->
        <div class="bg-vault-950/60 p-3 rounded-xl border border-vault-800 flex flex-col justify-between">
          <span class="text-[10px] uppercase font-semibold text-primary-400 mb-1">Uploading</span>
          <div class="space-y-1">
            <div class="font-medium text-white">
              <template v-if="isFolder">{{ uploadStore.activeConflict.item.fileCount }} files · </template>{{ formatBytes(uploadStore.activeConflict.item.size) }}
            </div>
            <div class="text-[11px] text-slate-400">
              {{ formatDate(uploadStore.activeConflict.item.lastModified) }}
            </div>
          </div>
        </div>
      </div>

      <!-- Apply to All Checkbox -->
      <label
        v-if="uploadStore.activeConflict.remainingCount > 1"
        class="flex items-center gap-2.5 mb-5 cursor-pointer text-xs text-slate-300"
      >
        <input
          v-model="applyToAll"
          type="checkbox"
          class="w-4 h-4 rounded-sm border-vault-700 bg-vault-950 text-primary-600 focus:ring-primary-500 cursor-pointer"
        />
        <span>Apply to all remaining conflicts ({{ uploadStore.activeConflict.remainingCount }} {{ isFolder ? 'folders' : 'files' }})</span>
      </label>

      <!-- Action Buttons -->
      <div class="space-y-2">
        <button
          @click="resolve('overwrite')"
          class="w-full flex items-center justify-between px-4 py-2.5 bg-vault-800 hover:bg-vault-700 text-slate-200 hover:text-white rounded-xl transition-colors text-xs font-medium"
        >
          <div class="flex items-center gap-2.5">
            <FileDiff :size="16" class="text-amber-400" />
            <span>{{ isFolder ? 'Merge into existing folder (overwrite same names)' : 'Overwrite existing file' }}</span>
          </div>
          <ArrowRight :size="14" class="text-slate-500" />
        </button>

        <button
          @click="resolve('rename')"
          class="w-full flex items-center justify-between px-4 py-2.5 bg-primary-600 hover:bg-primary-500 text-white rounded-xl transition-colors text-xs font-medium shadow-md shadow-primary-950/40"
        >
          <div class="flex items-center gap-2.5">
            <Copy :size="16" />
            <span>{{ isFolder ? `Keep both (upload as a new folder)` : 'Auto-rename (Keep both)' }}</span>
          </div>
          <ArrowRight :size="14" />
        </button>

        <button
          @click="resolve('skip')"
          class="w-full flex items-center justify-between px-4 py-2.5 bg-vault-800/60 hover:bg-vault-800 text-slate-300 rounded-xl transition-colors text-xs font-medium"
        >
          <div class="flex items-center gap-2.5">
            <X :size="16" class="text-slate-400" />
            <span>{{ isFolder ? 'Skip this folder' : 'Skip this file' }}</span>
          </div>
          <ArrowRight :size="14" class="text-slate-500" />
        </button>
      </div>

      <div class="mt-4 pt-3 border-t border-vault-800 text-center">
        <button
          @click="cancel"
          class="text-xs text-slate-400 hover:text-rose-400 transition-colors"
        >
          Abort all uploads
        </button>
      </div>
    </template>
  </ModalDialog>
</template>
