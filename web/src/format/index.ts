import type { FileItem } from '../types'

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'] as const

export function formatBytes(bytes: number = 0, decimals: number = 1): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const k = 1024
  const dm = decimals < 0 ? 0 : decimals
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  const idx = Math.max(0, Math.min(i, BYTE_UNITS.length - 1))
  return `${parseFloat((bytes / Math.pow(k, idx)).toFixed(dm))} ${BYTE_UNITS[idx]}`
}

function pad2(n: number): string {
  return n < 10 ? `0${n}` : `${n}`
}

export function formatDate(dateInput: string | number): string {
  if (!dateInput) return '-'
  const d = new Date(dateInput)
  if (Number.isNaN(d.getTime())) return 'Invalid Date'
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function getFileExtension(filename: string): string {
  if (!filename) return ''
  const dot = filename.lastIndexOf('.')
  return dot > -1 ? filename.slice(dot + 1).toLowerCase() : ''
}

export type FileCategory =
  | 'folder'
  | 'image'
  | 'video'
  | 'audio'
  | 'markdown'
  | 'code'
  | 'csv'
  | 'pdf'
  | 'archive'
  | 'document'
  | 'text'
  | 'binary'

const EXT_CATEGORY = new Map<string, FileCategory>([
  ...(['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'bmp', 'ico', 'avif'] as const).map((e) => [e, 'image'] as const),
  ...(['mp4', 'webm', 'mkv', 'avi', 'mov', 'flv'] as const).map((e) => [e, 'video'] as const),
  ...(['mp3', 'wav', 'ogg', 'flac', 'm4a', 'aac', 'opus'] as const).map((e) => [e, 'audio'] as const),
  ...(['md', 'markdown', 'mdown'] as const).map((e) => [e, 'markdown'] as const),
  ...(['csv', 'tsv'] as const).map((e) => [e, 'csv'] as const),
  ['pdf', 'pdf'],
  ...(['zip', 'tar', 'gz', 'bz2', 'xz', '7z', 'rar'] as const).map((e) => [e, 'archive'] as const),
  ...([
    'js', 'ts', 'jsx', 'tsx', 'vue', 'html', 'css', 'scss', 'json', 'yaml', 'yml',
    'go', 'rs', 'py', 'c', 'cpp', 'h', 'hpp', 'java', 'kt', 'php', 'rb', 'sh',
    'bash', 'sql', 'xml', 'toml', 'env', 'dockerfile', 'makefile'
  ] as const).map((e) => [e, 'code'] as const),
  ...(['txt', 'log', 'conf', 'cfg', 'ini', 'service'] as const).map((e) => [e, 'text'] as const),
  ...(['doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'odt', 'ods', 'odp'] as const).map((e) => [e, 'document'] as const)
])

const PREVIEWABLE_CATEGORIES = new Set<FileCategory>([
  'image', 'video', 'audio', 'markdown', 'csv', 'code', 'text', 'pdf'
])

export function getFileCategory(item: { name: string; is_dir: boolean; mime_type?: string }): FileCategory {
  if (item.is_dir) return 'folder'
  const ext = getFileExtension(item.name)
  const byExt = EXT_CATEGORY.get(ext)
  if (byExt) return byExt

  const mime = item.mime_type || ''
  if (mime.startsWith('image/')) return 'image'
  if (mime.startsWith('video/')) return 'video'
  if (mime.startsWith('audio/')) return 'audio'
  if (mime === 'application/pdf') return 'pdf'
  if (mime.startsWith('text/')) return 'text'
  return 'binary'
}

export function isPreviewable(item: FileItem): boolean {
  if (item.is_dir) return false
  return PREVIEWABLE_CATEGORIES.has(getFileCategory(item))
}

/**
 * A user-facing message for a caught error: the server's message when there
 * is one, a connection hint for network failures, otherwise `fallback`.
 */
export function errorMessage(err: unknown, fallback = 'Something went wrong. Please try again.'): string {
  if (err instanceof TypeError) {
    return "Can't reach CloudVault. Check your connection and try again."
  }
  if (err instanceof Error && err.message) return err.message
  return fallback
}

/**
 * Inline validation for file/folder names, mirroring what the server
 * accepts. Returns a message to show next to the field, or null when valid.
 */
export function validateItemName(raw: string): string | null {
  const name = raw.trim()
  if (!name) return 'Enter a name.'
  if (name === '.' || name.includes('..')) return 'Names can\'t contain “..”.'
  if (/[/\\\0]/.test(name)) return 'Names can\'t contain “/” or “\\”.'
  if (new TextEncoder().encode(name).length > 255) return 'That name is too long (255 bytes max).'
  return null
}
