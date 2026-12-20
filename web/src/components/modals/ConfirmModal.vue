<script setup lang="ts">
import { AlertCircle } from 'lucide-vue-next'
import ModalDialog from '@/components/ui/ModalDialog.vue'

const props = defineProps<{
  title: string
  message: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
  /** While true both buttons are disabled and the dialog cannot be dismissed. */
  busy?: boolean
  busyText?: string
}>()

const emit = defineEmits<{
  (e: 'confirm'): void
  (e: 'cancel'): void
}>()

function confirm() {
  if (!props.busy) emit('confirm')
}
</script>

<template>
  <ModalDialog role="alertdialog" :busy="busy" @close="emit('cancel')">
    <template #default="{ titleId }">
      <div class="flex items-center gap-3 mb-4">
        <div
          class="p-2.5 rounded-xl"
          :class="danger ? 'bg-rose-500/15 text-rose-400' : 'bg-amber-500/15 text-amber-400'"
          aria-hidden="true"
        >
          <AlertCircle :size="22" />
        </div>
        <h2 :id="titleId" class="text-base font-semibold text-white">{{ title }}</h2>
      </div>

      <p class="text-sm text-slate-300 mb-6 leading-relaxed wrap-break-word">
        {{ message }}
      </p>

      <div class="flex items-center justify-end gap-2">
        <button
          type="button"
          :disabled="busy"
          @click="emit('cancel')"
          class="min-h-[44px] px-4 py-2 text-sm font-medium text-slate-300 hover:text-white hover:bg-vault-800 rounded-xl transition-colors disabled:opacity-50"
        >
          {{ cancelText || 'Cancel' }}
        </button>
        <button
          type="button"
          :disabled="busy"
          :aria-busy="busy"
          @click="confirm"
          class="min-h-[44px] px-4 py-2 text-sm font-medium text-white rounded-xl shadow-md transition-colors disabled:opacity-60"
          :class="danger ? 'bg-rose-600 hover:bg-rose-500 shadow-rose-950/40' : 'bg-primary-600 hover:bg-primary-500 shadow-primary-950/40'"
        >
          {{ busy ? (busyText || 'Working…') : (confirmText || 'Confirm') }}
        </button>
      </div>
    </template>
  </ModalDialog>
</template>
