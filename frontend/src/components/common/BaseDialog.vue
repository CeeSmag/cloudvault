<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref, useId } from 'vue'

/**
 * Shared modal shell: overlay, dialog semantics (role/aria-modal/label),
 * Esc and backdrop to close, initial focus, Tab kept inside the dialog and
 * focus returned to the trigger on close. Content goes in the default slot;
 * give the heading the id exposed as `titleId`.
 */
const props = withDefaults(defineProps<{
  /** Prevent closing (Esc/backdrop) while an action is running. */
  busy?: boolean
  widthClass?: string
  role?: 'dialog' | 'alertdialog'
}>(), { busy: false, widthClass: 'max-w-sm', role: 'dialog' })

const emit = defineEmits<{ (e: 'close'): void }>()

const titleId = useId()
const panel = ref<HTMLElement | null>(null)
let previouslyFocused: HTMLElement | null = null

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

function requestClose() {
  if (!props.busy) emit('close')
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.stopPropagation()
    requestClose()
    return
  }
  if (e.key !== 'Tab' || !panel.value) return
  const items = Array.from(panel.value.querySelectorAll<HTMLElement>(FOCUSABLE))
  if (items.length === 0) return
  const first = items[0]
  const last = items[items.length - 1]
  if (e.shiftKey && document.activeElement === first) {
    e.preventDefault()
    last.focus()
  } else if (!e.shiftKey && document.activeElement === last) {
    e.preventDefault()
    first.focus()
  }
}

onMounted(() => {
  previouslyFocused = document.activeElement as HTMLElement | null
  const target =
    panel.value?.querySelector<HTMLElement>('[autofocus], input:not([type=hidden]), textarea') ??
    panel.value?.querySelector<HTMLElement>(FOCUSABLE)
  ;(target ?? panel.value)?.focus()
})

onBeforeUnmount(() => {
  previouslyFocused?.focus?.()
})

defineExpose({ titleId })
</script>

<template>
  <Teleport to="body">
    <div
      class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/70 backdrop-blur-xs"
      @click.self="requestClose"
      @keydown="onKeydown"
    >
      <div
        ref="panel"
        :role="role"
        aria-modal="true"
        :aria-labelledby="titleId"
        tabindex="-1"
        class="w-full bg-vault-900 border border-vault-700/80 rounded-2xl shadow-2xl p-6 text-slate-200 focus:outline-hidden"
        :class="widthClass"
      >
        <slot :title-id="titleId" />
      </div>
    </div>
  </Teleport>
</template>
