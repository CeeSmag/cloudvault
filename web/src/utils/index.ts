import dayjs from 'dayjs'
import type { FileItem } from '../types'

export function formatBytes(bytes: number = 0, decimals: number = 1): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const k = 1024
  const dm = decimals < 0 ? 0 : decimals
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  const idx = Math.max(0, Math.min(i, sizes.length - 1))
  return `${parseFloat((bytes / Math.pow(k, idx)).toFixed(dm))} ${sizes[idx]}`
}

export function formatDate(dateInput: string | number): string {
  if (!dateInput) return '-'
  return dayjs(dateInput).format('YYYY-MM-DD HH:mm')
}

function getFileExtension(filename: string): string {
  if (!filename) return ''
  const dot = filename.lastIndexOf('.')
  return dot > -1 ? filename.slice(dot + 1).toLowerCase() : ''
}

type FileCategory =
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

export function getFileCategory(item: { name: string; is_dir: boolean; mime_type?: string }): FileCategory {
  if (item.is_dir) return 'folder'
  const ext = getFileExtension(item.name)
  const mime = item.mime_type || ''

  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'bmp', 'ico', 'avif'].includes(ext) || mime.startsWith('image/')) {
    return 'image'
  }
  if (['mp4', 'webm', 'mkv', 'avi', 'mov', 'flv'].includes(ext) || mime.startsWith('video/')) {
    return 'video'
  }
  if (['mp3', 'wav', 'ogg', 'flac', 'm4a', 'aac', 'opus'].includes(ext) || mime.startsWith('audio/')) {
    return 'audio'
  }
  if (['md', 'markdown', 'mdown'].includes(ext)) {
    return 'markdown'
  }
  if (['csv', 'tsv'].includes(ext)) {
    return 'csv'
  }
  if (ext === 'pdf' || mime === 'application/pdf') {
    return 'pdf'
  }
  if (['zip', 'tar', 'gz', 'bz2', 'xz', '7z', 'rar'].includes(ext)) {
    return 'archive'
  }
  if (
    [
      'js', 'ts', 'jsx', 'tsx', 'vue', 'html', 'css', 'scss', 'json', 'yaml', 'yml',
      'go', 'rs', 'py', 'c', 'cpp', 'h', 'hpp', 'java', 'kt', 'php', 'rb', 'sh',
      'bash', 'sql', 'xml', 'toml', 'env', 'dockerfile', 'makefile'
    ].includes(ext)
  ) {
    return 'code'
  }
  if (['txt', 'log', 'conf', 'cfg', 'ini', 'service'].includes(ext) || mime.startsWith('text/')) {
    return 'text'
  }
  if (['doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'odt', 'ods', 'odp'].includes(ext)) {
    return 'document'
  }

  return 'binary'
}

export function isPreviewable(item: FileItem): boolean {
  if (item.is_dir) return false
  const cat = getFileCategory(item)
  return ['image', 'video', 'audio', 'markdown', 'csv', 'code', 'text', 'pdf'].includes(cat)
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
