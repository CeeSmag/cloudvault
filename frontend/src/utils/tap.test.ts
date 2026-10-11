import { describe, it, expect, vi } from 'vitest'
import { createActivator, createDoubleTapDetector } from './tap'

describe('createActivator', () => {
  it('opens once per gesture, however many events it produces', () => {
    const open = vi.fn()
    const activate = createActivator(open)
    // The click tracker and the browser's own dblclick, 2ms apart.
    activate(1000)
    activate(1002)
    expect(open).toHaveBeenCalledTimes(1)
  })

  it('opens again for the next gesture, even a quick one', () => {
    const open = vi.fn()
    const activate = createActivator(open)
    activate(1000)
    // Closing a preview and reopening the same file must work right away.
    activate(1200)
    expect(open).toHaveBeenCalledTimes(2)
  })

  it('works without a timestamp', () => {
    const open = vi.fn()
    const activate = createActivator(open)
    activate()
    expect(open).toHaveBeenCalledTimes(1)
  })
})

describe('createDoubleTapDetector', () => {
  it('a single tap is not a double tap', () => {
    const isDouble = createDoubleTapDetector()
    expect(isDouble({ timeStamp: 500 })).toBe(false)
  })

  it('two quick taps on the same item are', () => {
    const isDouble = createDoubleTapDetector(350)
    expect(isDouble({ timeStamp: 500 })).toBe(false)
    expect(isDouble({ timeStamp: 600 })).toBe(true)
  })

  it('two slow taps are not', () => {
    const isDouble = createDoubleTapDetector(350)
    expect(isDouble({ timeStamp: 500 })).toBe(false)
    expect(isDouble({ timeStamp: 1400 })).toBe(false)
  })

  it('ignores the browser\'s click counter, which keeps counting across elements', () => {
    // Chromium reports detail 2 or 3 for the first tap on a file right after
    // a click elsewhere (closing a dialog), which used to open the file.
    const isDouble = createDoubleTapDetector()
    expect(isDouble({ detail: 3, timeStamp: 10 } as { timeStamp: number })).toBe(false)
  })

  it('a third tap starts a new pair instead of opening again', () => {
    const isDouble = createDoubleTapDetector(350)
    isDouble({ timeStamp: 100 })
    expect(isDouble({ timeStamp: 200 })).toBe(true)
    expect(isDouble({ timeStamp: 300 })).toBe(false)
  })
})
