import { describe, it, expect, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { h } from 'vue'
import ModalDialog from './ModalDialog.vue'
import ConfirmModal from '../modals/ConfirmModal.vue'

afterEach(() => {
  document.body.innerHTML = ''
})

describe('ModalDialog', () => {
  it('is an accessible modal that closes on Esc and focuses its first field', async () => {
    const w = mount(ModalDialog, {
      attachTo: document.body,
      slots: { default: ({ titleId }: { titleId: string }) => [h('h2', { id: titleId }, 'Rename'), h('input', { id: 'f' })] }
    })
    const dialog = document.querySelector('[role="dialog"]') as HTMLElement
    expect(dialog.getAttribute('aria-modal')).toBe('true')
    expect(document.getElementById(dialog.getAttribute('aria-labelledby')!)?.textContent).toBe('Rename')
    expect(document.activeElement?.id).toBe('f')
    dialog.parentElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(w.emitted('close')).toHaveLength(1)
    w.unmount()
  })

  it('cannot be dismissed while busy', () => {
    const w = mount(ModalDialog, { attachTo: document.body, props: { busy: true }, slots: { default: () => 'x' } })
    const overlay = document.querySelector('[role="dialog"]')!.parentElement!
    overlay.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    overlay.click()
    expect(w.emitted('close')).toBeUndefined()
    w.unmount()
  })
})

describe('ConfirmModal', () => {
  it('disables both buttons while the action runs (no double submit)', async () => {
    const w = mount(ConfirmModal, {
      attachTo: document.body,
      props: { title: 'Move to Trash', message: 'Sure?', busy: true, busyText: 'Moving…' }
    })
    const buttons = Array.from(document.querySelectorAll('button'))
    expect(buttons.every((b) => b.disabled)).toBe(true)
    expect(buttons.some((b) => b.textContent?.includes('Moving…'))).toBe(true)
    buttons[1].click()
    expect(w.emitted('confirm')).toBeUndefined()
    w.unmount()
  })
})
