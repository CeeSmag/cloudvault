export interface FileItem {
  name: string
  path: string
  is_dir: boolean
  size: number
  size_bytes?: number
  mime_type: string
  created_at: string | number
  modified_at: string | number
  permissions: string
  item_count?: number
  etag?: string
  dir_etag?: string
}

export interface TrashItem {
  id: string
  name: string
  original_path: string
  is_dir: boolean
  size_bytes: number
  deleted_at: number // unix epoch seconds
  expires_at: number // unix epoch seconds
}

export interface FileProperties {
  name: string
  path: string
  is_dir: boolean
  size: number
  mime_type: string
  created_at: string | number
  modified_at: string | number
  permissions: string
  sha256?: string
}

export interface StorageStats {
  vault_bytes: number
  disk_total_bytes: number
  disk_free_bytes: number
  disk_used_bytes: number
  /** Space kept free for the system; uploads never use it. */
  disk_reserve_bytes: number
  /**
   * What can still be stored: the free disk space minus the reserve, or less
   * when the storage limit is closer.
   */
  upload_available_bytes: number
  /** "limit" when the owner capped the storage folder, "max" otherwise. */
  storage_mode: 'max' | 'limit'
  /** The cap on what the storage folder holds (0 in "max" mode). */
  storage_limit_bytes: number
  /** What the storage folder holds: files and trash. */
  storage_used_bytes: number
  file_count: number
  dir_count: number
  trash_count: number
  upload_workers?: number
  upload_workers_mode?: 'auto' | 'manual'
  cpu_cores?: number
  tailscale?: {
    online: boolean
    description: string
    url: string
  }
}

export type ViewMode = 'list' | 'grid'
export type SortKey = 'name' | 'size' | 'modified_at' | 'created_at' | 'type'
export type SortOrder = 'asc' | 'desc'

export interface UploadTask {
  id: string
  name: string
  file?: File
  path: string
  totalBytes: number
  sentBytes: number
  status: 'pending' | 'uploading' | 'completed' | 'failed' | 'skipped'
  error?: string
  progress: number // 0-100
  xhr?: { abort: () => void }
  /** Resumable upload session ID when using chunked uploads for large files. */
  uploadId?: string
  /** Set when the user cancelled this file (vs. a batch-mate being cancelled). */
  cancelRequested?: boolean
}

export interface BatchOp {
  id: string
  op: 'mkdir' | 'rename' | 'cut' | 'copy' | 'trash'
  path?: string
  src?: string
  dest?: string
  name?: string
  overwrite?: boolean
  permanent?: boolean
  if_match?: string
  key?: string
}

export interface BatchOpResult {
  id: string
  ok: boolean
  status?: number
  code?: string
  error?: string
  etag?: string
  item_id?: string
  parent_id?: string
  item?: unknown
  replayed?: boolean
  skipped?: boolean
}

export interface BatchResponse {
  results: BatchOpResult[]
}

export interface RestoreTrashResponse {
  success: boolean
  message: string
  restored_path?: string
  renamed?: boolean
}

export interface ConflictItem {
  /** True when a whole uploaded folder clashes with an existing folder/file. */
  isFolder?: boolean
  /** Number of files inside the uploaded folder (folder conflicts only). */
  fileCount?: number
  file: File
  targetPath: string
  name: string
  size: number
  lastModified: number
  existingItem?: FileItem
}

export type ConflictResolution = 'overwrite' | 'rename' | 'skip'

export interface SubtitleTrack {
  index: number
  codec: string
  language?: string
  title?: string
}

export interface VideoMetadata {
  duration: number
  width: number
  height: number
  video_codec: string
  video_profile?: string
  pix_fmt?: string
  audio_codec: string
  format_name: string
  bitrate: number
  is_faststart: boolean
  can_direct_play?: boolean
  can_direct_remux?: boolean
  needs_stream: boolean
  recommended: 'direct' | 'stream'
  subtitles?: SubtitleTrack[]
}

