import { describe, it, expect, vi } from 'vitest'
import { defineComponent } from 'vue'
import { mount } from '@vue/test-utils'
import { useExplorerShortcuts } from './useExplorerShortcuts'

describe('useExplorerShortcuts', () => {
  it('handles Escape and Ctrl/Cmd+A, ignores text inputs, and unregisters on unmount', () => {
    const onEscape = vi.fn()
    const onSelectAll = vi.fn()

    const Host = defineComponent({
      setup() {
        useExplorerShortcuts({ onEscape, onSelectAll })
        return () => null
      }
    })

    const w = mount(Host)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(onEscape).toHaveBeenCalledTimes(1)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', ctrlKey: true }))
    expect(onSelectAll).toHaveBeenCalledTimes(1)

    // Typing Ctrl+A inside an input must not trigger select-all.
    const input = document.createElement('input')
    document.body.appendChild(input)
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', ctrlKey: true, bubbles: true }))
    expect(onSelectAll).toHaveBeenCalledTimes(1)
    input.remove()

    w.unmount()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(onEscape).toHaveBeenCalledTimes(1)
  })
})
