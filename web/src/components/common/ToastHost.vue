<script setup lang="ts">
import { CheckCircle2, AlertCircle, Info, X } from 'lucide-vue-next'
import { useToastStore } from '../../stores/toast'

const toastStore = useToastStore()
</script>

<template>
  <!-- Polite region for confirmations; errors use role="alert" to interrupt.
       Shown at the top so they never cover the upload / conversion windows. -->
  <div
    class="fixed z-70 top-[max(0.75rem,env(safe-area-inset-top))] md:top-20 left-1/2 -translate-x-1/2 md:left-auto md:right-6 md:translate-x-0 w-[calc(100%-1.5rem)] max-w-sm flex flex-col gap-2 pointer-events-none"
    aria-live="polite"
    aria-relevant="additions"
  >
    <div
      v-for="t in toastStore.toasts"
      :key="t.id"
      :role="t.kind === 'error' ? 'alert' : 'status'"
      class="pointer-events-auto flex items-start gap-2.5 rounded-xl border px-3.5 py-3 text-sm shadow-2xl bg-vault-900"
      :class="{
        'border-emerald-700 text-slate-100': t.kind === 'success',
        'border-rose-700 text-slate-100': t.kind === 'error',
        'border-vault-700 text-slate-100': t.kind === 'info'
      }"
    >
      <CheckCircle2 v-if="t.kind === 'success'" :size="18" class="text-emerald-400 shrink-0 mt-px" aria-hidden="true" />
      <AlertCircle v-else-if="t.kind === 'error'" :size="18" class="text-rose-400 shrink-0 mt-px" aria-hidden="true" />
      <Info v-else :size="18" class="text-sky-400 shrink-0 mt-px" aria-hidden="true" />
      <p class="flex-1 leading-snug wrap-break-word">{{ t.message }}</p>
      <button
        type="button"
        class="p-1 -m-1 rounded-md text-slate-400 hover:text-white"
        aria-label="Dismiss notification"
        @click="toastStore.dismiss(t.id)"
      >
        <X :size="16" aria-hidden="true" />
      </button>
    </div>
  </div>
</template>
