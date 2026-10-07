/**
 * Helpers that keep folder structure when uploading.
 *
 * A folder picked with <input webkitdirectory> gives every File a
 * `webkitRelativePath` ("Project/.git/objects/ab/cdef"). A dropped folder
 * only exposes its top level through `dataTransfer.files`, so it must be
 * walked through the FileSystem entry API. Both end up as UploadSource
 * items whose relativePath is uploaded into the matching subfolder.
 */

export interface UploadSource {
  file: File
  /** Path relative to the upload target, including the file name. */
  relativePath: string
}

export interface DroppedItems {
  sources: UploadSource[]
  /** Relative paths of folders that contain no files (created explicitly). */
  emptyDirs: string[]
}

/** Sources for files from an <input type=file> (with or without webkitdirectory). */
export function sourcesFromFiles(files: File[]): UploadSource[] {
  return files.map((file) => ({ file, relativePath: file.webkitRelativePath || file.name }))
}

/** Join a vault folder path and a relative path ("/a" + "b/c" -> "/a/b/c"). */
export function joinPath(base: string, rel: string): string {
  const parts = [...base.split('/'), ...rel.split('/')].filter(Boolean)
  return '/' + parts.join('/')
}

/** Split "a/b/file.txt" into { dir: "a/b", name: "file.txt" }. */
export function splitRelative(rel: string): { dir: string; name: string } {
  const i = rel.lastIndexOf('/')
  return i === -1 ? { dir: '', name: rel } : { dir: rel.slice(0, i), name: rel.slice(i + 1) }
}

/** First path segment when the source lives inside a folder, else null. */
export function topFolder(rel: string): string | null {
  const i = rel.indexOf('/')
  return i === -1 ? null : rel.slice(0, i)
}

/** "Photos" -> "Photos (1)", "Photos (2)", ... not present in `taken` (lower-cased). */
export function uniqueName(name: string, taken: Set<string>): string {
  for (let n = 1; ; n++) {
    const candidate = `${name} (${n})`
    if (!taken.has(candidate.toLowerCase())) return candidate
  }
}

// Minimal typings for the FileSystem entry API used by drag and drop.
interface FsEntry {
  isFile: boolean
  isDirectory: boolean
  name: string
}
interface FsFileEntry extends FsEntry {
  file(ok: (f: File) => void, err: (e: unknown) => void): void
}
interface FsDirectoryEntry extends FsEntry {
  createReader(): { readEntries(ok: (e: FsEntry[]) => void, err: (e: unknown) => void): void }
}

function readFile(entry: FsFileEntry): Promise<File> {
  return new Promise((resolve, reject) => entry.file(resolve, reject))
}

async function readAllEntries(dir: FsDirectoryEntry): Promise<FsEntry[]> {
  const reader = dir.createReader()
  const all: FsEntry[] = []
  // readEntries returns results in batches (~100) until it returns [].
  for (;;) {
    const batch = await new Promise<FsEntry[]>((resolve, reject) => reader.readEntries(resolve, reject))
    if (batch.length === 0) return all
    all.push(...batch)
  }
}

async function walk(entry: FsEntry, prefix: string, out: DroppedItems): Promise<void> {
  const path = prefix ? `${prefix}/${entry.name}` : entry.name
  if (entry.isFile) {
    out.sources.push({ file: await readFile(entry as FsFileEntry), relativePath: path })
    return
  }
  if (entry.isDirectory) {
    const children = await readAllEntries(entry as FsDirectoryEntry)
    if (children.length === 0) out.emptyDirs.push(path)
    for (const child of children) await walk(child, path, out)
  }
}

/**
 * Everything dropped on the page, folders included. Entries are captured
 * synchronously (the DataTransfer is emptied once the drop handler yields).
 */
export async function collectDropped(dt: DataTransfer): Promise<DroppedItems> {
  const entries: FsEntry[] = []
  for (const item of Array.from(dt.items ?? [])) {
    if (item.kind !== 'file') continue
    const entry = (item as DataTransferItem & { webkitGetAsEntry?: () => FsEntry | null }).webkitGetAsEntry?.()
    if (entry) entries.push(entry)
  }
  const fallback = Array.from(dt.files ?? [])

  const out: DroppedItems = { sources: [], emptyDirs: [] }
  if (entries.length === 0) {
    out.sources = sourcesFromFiles(fallback)
    return out
  }
  for (const entry of entries) await walk(entry, '', out)
  return out
}
