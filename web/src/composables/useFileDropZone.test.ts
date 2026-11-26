import { describe, it, expect, vi } from 'vitest'
import { useFileDropZone, hasDraggedFiles } from './useFileDropZone'

function makeDragEvent(types: string[], files: File[] = []): DragEvent {
  return {
    preventDefault: vi.fn(),
    dataTransfer: {
      types,
      files,
      items: []
    }
  } as unknown as DragEvent
}

describe('useFileDropZone', () => {
  it('detects file drags vs text drags', () => {
    expect(hasDraggedFiles(makeDragEvent(['Files']))).toBe(true)
    expect(hasDraggedFiles(makeDragEvent(['text/plain']))).toBe(false)
    expect(hasDraggedFiles({} as DragEvent)).toBe(false)
  })

  it('tracks nested dragenter/dragleave without flickering', () => {
    const onDrop = vi.fn()
    const dz = useFileDropZone(onDrop)

    const textEv = makeDragEvent(['text/plain'])
    dz.handleDragEnter(textEv)
    expect(dz.isDragging.value).toBe(false)

    const fileEv = makeDragEvent(['Files'])
    dz.handleDragEnter(fileEv)
    dz.handleDragEnter(fileEv)
    expect(dz.isDragging.value).toBe(true)

    dz.handleDragLeave(fileEv)
    expect(dz.isDragging.value).toBe(true)
    dz.handleDragLeave(fileEv)
    expect(dz.isDragging.value).toBe(false)

    dz.handleDragOver(fileEv)
    expect(fileEv.preventDefault).toHaveBeenCalled()
    expect(dz.isDragging.value).toBe(true)
  })

  it('dispatches collected files on drop and resets drag state', async () => {
    const onDrop = vi.fn()
    const dz = useFileDropZone(onDrop)
    const file = new File(['hello'], 'note.txt', { type: 'text/plain' })
    const ev = makeDragEvent(['Files'], [file])

    dz.handleDragEnter(ev)
    await dz.handleDrop(ev)

    expect(dz.isDragging.value).toBe(false)
    expect(ev.preventDefault).toHaveBeenCalled()
    expect(onDrop).toHaveBeenCalledTimes(1)
    expect(onDrop.mock.calls[0][0].sources).toHaveLength(1)
    expect(onDrop.mock.calls[0][0].sources[0].relativePath).toBe('note.txt')
  })
})
