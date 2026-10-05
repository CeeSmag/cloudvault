<script setup lang="ts">
import { AlertCircle, X } from 'lucide-vue-next'

defineProps<{
  title: string
  message: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
}>()

const emit = defineEmits<{
  (e: 'confirm'): void
  (e: 'cancel'): void
}>()
</script>

<template>
  <Teleport to="body">
    <div
      class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/70 backdrop-blur-sm select-none"
      @click="emit('cancel')"
      @touchstart.self.prevent="emit('cancel')"
    >
      <div
        @click.stop
        class="w-full max-w-sm bg-vault-900 border border-vault-700/80 rounded-2xl shadow-2xl p-6 text-slate-200"
      >
      <div class="flex items-center gap-3 mb-4">
        <div
          class="p-2.5 rounded-xl"
          :class="danger ? 'bg-rose-500/15 text-rose-400' : 'bg-amber-500/15 text-amber-400'"
        >
          <AlertCircle :size="22" />
        </div>
        <div>
          <h3 class="text-base font-semibold text-white">{{ title }}</h3>
        </div>
      </div>

      <p class="text-xs text-slate-400 mb-6 leading-relaxed">
        {{ message }}
      </p>

      <div class="flex items-center justify-end gap-2">
        <button
          type="button"
          @click="emit('cancel')"
          class="px-4 py-2 text-xs font-medium text-slate-400 hover:text-white hover:bg-vault-800 rounded-xl transition-colors"
        >
          {{ cancelText || 'Cancel' }}
        </button>
        <button
          type="button"
          @click="emit('confirm')"
          class="px-4 py-2 text-xs font-medium text-white rounded-xl shadow-md transition-colors"
          :class="danger ? 'bg-rose-600 hover:bg-rose-500 shadow-rose-950/40' : 'bg-primary-600 hover:bg-primary-500 shadow-primary-950/40'"
        >
          {{ confirmText || 'Confirm' }}
        </button>
      </div>
    </div>
  </div>
</Teleport>
</template>
