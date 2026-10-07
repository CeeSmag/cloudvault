import { describe, it, expect } from 'vitest'
import { collectDropped, joinPath, sourcesFromFiles, splitRelative, topFolder, uniqueName } from './uploadSources'

function fileWithPath(name: string, rel: string) {
  const f = new File(['x'], name)
  Object.defineProperty(f, 'webkitRelativePath', { value: rel })
  return f
}

describe('path helpers', () => {
  it('joins and splits relative paths', () => {
    expect(joinPath('/', 'Proj/.git/objects/ab')).toBe('/Proj/.git/objects/ab')
    expect(joinPath('/Docs/', '')).toBe('/Docs')
    expect(splitRelative('Proj/src/main.go')).toEqual({ dir: 'Proj/src', name: 'main.go' })
    expect(splitRelative('main.go')).toEqual({ dir: '', name: 'main.go' })
    expect(topFolder('Proj/a/b')).toBe('Proj')
    expect(topFolder('loose.txt')).toBeNull()
  })
  it('finds a free "Name (n)"', () => {
    expect(uniqueName('Proj', new Set(['proj', 'proj (1)']))).toBe('Proj (2)')
  })
  it('keeps the folder path from a folder picker', () => {
    const s = sourcesFromFiles([fileWithPath('cdef', 'Proj/.git/objects/ab/cdef'), new File(['y'], 'a.txt')])
    expect(s.map((x) => x.relativePath)).toEqual(['Proj/.git/objects/ab/cdef', 'a.txt'])
  })
})

// Fake FileSystem entries as the browser provides them on drop.
const fileEntry = (name: string) => ({ isFile: true, isDirectory: false, name, file: (ok: (f: File) => void) => ok(new File(['x'], name)) })
const dirEntry = (name: string, children: unknown[]) => ({
  isFile: false,
  isDirectory: true,
  name,
  createReader: () => {
    let done = false
    return { readEntries: (ok: (e: unknown[]) => void) => { ok(done ? [] : children); done = true } }
  }
})

describe('collectDropped', () => {
  it('walks dropped folders, keeping structure and empty folders', async () => {
    const tree = dirEntry('Proj', [fileEntry('main.go'), dirEntry('.git', [dirEntry('objects', [dirEntry('ab', [fileEntry('cdef')])])]), dirEntry('empty', [])])
    const dt = { items: [{ kind: 'file', webkitGetAsEntry: () => tree }, { kind: 'file', webkitGetAsEntry: () => fileEntry('loose.txt') }], files: [] } as unknown as DataTransfer
    const out = await collectDropped(dt)
    expect(out.sources.map((s) => s.relativePath).sort()).toEqual(['Proj/.git/objects/ab/cdef', 'Proj/main.go', 'loose.txt'])
    expect(out.emptyDirs).toEqual(['Proj/empty'])
  })
  it('falls back to plain files when entries are unavailable', async () => {
    const dt = { items: [], files: [new File(['x'], 'a.txt')] } as unknown as DataTransfer
    expect((await collectDropped(dt)).sources.map((s) => s.relativePath)).toEqual(['a.txt'])
  })
})
