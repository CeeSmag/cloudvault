import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useToastStore } from './toast'

describe('toast store', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('shows and auto-dismisses confirmations, keeps errors longer', () => {
    vi.useFakeTimers()
    const t = useToastStore()
    t.success('Saved')
    t.error('Failed')
    expect(t.toasts.map((x) => x.kind)).toEqual(['success', 'error'])
    vi.advanceTimersByTime(4000)
    expect(t.toasts.map((x) => x.message)).toEqual(['Failed'])
    vi.advanceTimersByTime(5000)
    expect(t.toasts).toHaveLength(0)
    vi.useRealTimers()
  })

  it('caps the stack and dismisses by id', () => {
    const t = useToastStore()
    const ids = ['a', 'b', 'c', 'd', 'e'].map((m) => t.push('info', m, 0))
    expect(t.toasts.map((x) => x.message)).toEqual(['b', 'c', 'd', 'e'])
    t.dismiss(ids[4])
    expect(t.toasts.map((x) => x.message)).toEqual(['b', 'c', 'd'])
  })
})
