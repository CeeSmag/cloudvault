import type {
  FileItem,
  TrashItem,
  FileProperties,
  StorageStats,
  ConflictResolution,
  VideoMetadata,
  BatchOp,
  BatchResponse,
  RestoreTrashResponse
} from '../types'

export class ApiError extends Error {
  status: number
  code?: string
  requestId?: string

  constructor(message: string, status: number, code?: string, requestId?: string) {
    super(message)
    this.status = status
    this.code = code
    this.requestId = requestId
    this.name = 'ApiError'
  }
}

export const RESUMABLE_UPLOAD_THRESHOLD_BYTES = 16 * 1024 * 1024
export const RESUMABLE_CHUNK_BYTES = 8 * 1024 * 1024
const BATCH_CHUNK_SIZE = 500

// Called when an authenticated request comes back 401 (session expired
// or revoked). main.ts wires it to "go to the login page".
let onUnauthorized: (() => void) | null = null
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError'
}

/** fetch() that turns HTTP errors into ApiError (preserving code & request_id). */
async function send(url: string, options: RequestInit = {}): Promise<Response> {
  const res = await fetch(url, options)

  if (res.status === 401) {
    onUnauthorized?.()
    throw new ApiError('Your session has expired. Please sign in again.', res.status, 'unauthorized')
  }

  if (!res.ok) {
    let errMsg = `Request failed: ${res.status} ${res.statusText}`
    let errCode: string | undefined
    let reqId: string | undefined
    try {
      const errJson = await res.json()
      if (errJson && typeof errJson === 'object') {
        if (typeof errJson.error === 'string' && errJson.error) errMsg = errJson.error
        if (typeof errJson.code === 'string' && errJson.code) errCode = errJson.code
        if (typeof errJson.request_id === 'string' && errJson.request_id) reqId = errJson.request_id
      }
    } catch {
      // Non-JSON error body
    }
    throw new ApiError(errMsg, res.status, errCode, reqId)
  }
  return res
}

async function request<T>(url: string, options: RequestInit = {}): Promise<T> {
  const res = await send(url, {
    ...options,
    headers: {
      Accept: 'application/json',
      ...(options.headers || {})
    }
  })

  if (res.status === 204 || res.headers.get('content-length') === '0') {
    return {} as T
  }

  const contentType = res.headers.get('content-type') || ''
  if (!contentType.includes('application/json')) {
    const text = await res.text()
    if (!text.trim()) {
      return {} as T
    }
    throw new ApiError(
      `Unexpected response format (${contentType || 'unknown content type'})`,
      res.status,
      'invalid_response'
    )
  }

  return res.json()
}

function mutationHeaders(ifMatch?: string): Record<string, string> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (ifMatch) headers['If-Match'] = ifMatch
  return headers
}

function uploadChunkXHR(
  url: string,
  formData: FormData,
  headers: Record<string, string>,
  onProgress?: (loaded: number, total: number) => void
): { promise: Promise<{ status: number; body: Record<string, unknown> }>; abort: () => void } {
  const xhr = new XMLHttpRequest()
  const promise = new Promise<{ status: number; body: Record<string, unknown> }>((resolve, reject) => {
    xhr.upload.addEventListener('progress', (e) => {
      if (e.lengthComputable && onProgress) {
        onProgress(e.loaded, e.total)
      }
    })

    xhr.addEventListener('load', () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve({ status: xhr.status, body: JSON.parse(xhr.responseText || '{}') })
        } catch {
          resolve({ status: xhr.status, body: { success: true } })
        }
      } else {
        if (xhr.status === 401) onUnauthorized?.()
        let msg = `Upload failed with status ${xhr.status}`
        let code: string | undefined
        let reqId: string | undefined
        try {
          const data = JSON.parse(xhr.responseText)
          if (data?.error) msg = data.error
          if (data?.code) code = data.code
          if (data?.request_id) reqId = data.request_id
        } catch {
          // non-JSON error body
        }
        reject(new ApiError(msg, xhr.status, code, reqId))
      }
    })

    xhr.addEventListener('error', () => {
      reject(new ApiError('Network error during upload', 0, 'network_error'))
    })

    xhr.addEventListener('abort', () => {
      reject(new ApiError('Upload aborted by user', 0, 'aborted'))
    })

    xhr.open('POST', url)
    for (const [k, v] of Object.entries(headers)) {
      xhr.setRequestHeader(k, v)
    }
    xhr.send(formData)
  })

  return { promise, abort: () => xhr.abort() }
}

function generateUploadId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `u-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

export const api = {
  isAbortError,

  // Authentication
  async login(password: string): Promise<{ success: boolean }> {
    const res = await fetch('/api/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password })
    })
    if (!res.ok) {
      let errMsg = 'Invalid password'
      let errCode: string | undefined
      let reqId: string | undefined
      try {
        const j = await res.json()
        if (j.error) errMsg = j.error
        if (j.code) errCode = j.code
        if (j.request_id) reqId = j.request_id
      } catch {
        // non-JSON error body: keep the default message
      }
      throw new ApiError(errMsg, res.status, errCode, reqId)
    }
    return res.json()
  },

  async logout(): Promise<void> {
    await fetch('/api/logout', { method: 'POST' })
  },

  async checkAuth(): Promise<boolean> {
    try {
      // Lightweight probe: /api/fs/stats walks the whole vault.
      const res = await fetch('/api/session')
      return res.ok
    } catch {
      return false
    }
  },

  async ping(signal?: AbortSignal): Promise<{ version?: string; status?: string }> {
    return request<{ version?: string; status?: string }>('/api/ping', signal ? { signal } : {})
  },

  // File System
  async listFiles(path: string = '/', itemCount: boolean = true, signal?: AbortSignal): Promise<FileItem[]> {
    const url = itemCount
      ? `/api/fs/list?path=${encodeURIComponent(path)}&item_count=1`
      : `/api/fs/list?path=${encodeURIComponent(path)}`
    return request<FileItem[]>(url, signal ? { signal } : {})
  },

  async searchFiles(query: string, path: string = '/', signal?: AbortSignal): Promise<FileItem[]> {
    return request<FileItem[]>(
      `/api/fs/search?query=${encodeURIComponent(query)}&path=${encodeURIComponent(path)}`,
      signal ? { signal } : {}
    )
  },

  async createFolder(path: string, name: string): Promise<{ success: boolean; path: string }> {
    return request('/api/fs/mkdir', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, name, type: 'directory' })
    })
  },

  async createFile(path: string, name: string): Promise<{ success: boolean; path: string }> {
    return request('/api/fs/new', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, name, type: 'file' })
    })
  },

  async renameItem(
    path: string,
    newName: string,
    ifMatch?: string
  ): Promise<{ success: boolean; new_path: string }> {
    return request('/api/fs/rename', {
      method: 'POST',
      headers: mutationHeaders(ifMatch),
      body: JSON.stringify({ path, new_name: newName, src: path })
    })
  },

  async copyItems(
    paths: string[],
    dest: string,
    ifMatch?: string
  ): Promise<{ success: boolean; copied: string[] }> {
    return request('/api/fs/copy', {
      method: 'POST',
      headers: mutationHeaders(ifMatch),
      body: JSON.stringify({ paths, dest })
    })
  },

  async moveItems(
    paths: string[],
    dest: string,
    overwrite?: boolean,
    ifMatch?: string
  ): Promise<{ success: boolean; moved: string[]; failed?: { path: string; error: string; code: string }[] }> {
    const payload: { paths: string[]; dest: string; overwrite?: boolean } = { paths, dest }
    if (overwrite !== undefined) {
      payload.overwrite = overwrite
    }
    return request('/api/fs/cut', {
      method: 'POST',
      headers: mutationHeaders(ifMatch),
      body: JSON.stringify(payload)
    })
  },

  async moveToTrash(path: string, ifMatch?: string): Promise<{ success: boolean; item: TrashItem }> {
    return request('/api/fs/trash', {
      method: 'POST',
      headers: mutationHeaders(ifMatch),
      body: JSON.stringify({ path })
    })
  },

  async batchOps(ops: BatchOp[], stopOnError: boolean = false): Promise<BatchResponse> {
    return request<BatchResponse>('/api/fs/batch', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ops, stop_on_error: stopOnError })
    })
  },

  /**
   * Move multiple items to the trash via POST /api/fs/batch (single round-trip
   * per chunk of up to 500 items). Reports how many succeeded and every path
   * that failed along with its server error message.
   */
  async batchMoveToTrash(paths: string[]): Promise<{ moved: number; failed: { path: string; message: string }[] }> {
    if (paths.length === 0) return { moved: 0, failed: [] }

    const failed: { path: string; message: string }[] = []
    let moved = 0

    for (let start = 0; start < paths.length; start += BATCH_CHUNK_SIZE) {
      const slice = paths.slice(start, start + BATCH_CHUNK_SIZE)
      const ops: BatchOp[] = slice.map((p, idx) => ({
        id: String(start + idx),
        op: 'trash',
        path: p
      }))
      const pathById = new Map(ops.map((o) => [o.id, o.path!]))
      const res = await api.batchOps(ops)
      for (const r of res.results || []) {
        if (r.ok) {
          moved++
        } else {
          failed.push({
            path: pathById.get(r.id) ?? '',
            message: r.error || 'Failed'
          })
        }
      }
    }
    return { moved, failed }
  },

  // Trash Bin
  async listTrash(signal?: AbortSignal): Promise<TrashItem[]> {
    return request<TrashItem[]>('/api/fs/trash', signal ? { signal } : {})
  },

  async restoreTrash(id: string): Promise<RestoreTrashResponse> {
    return request<RestoreTrashResponse>('/api/fs/trash/restore', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id })
    })
  },

  async deleteTrashPermanently(id: string): Promise<{ success: boolean }> {
    return request(`/api/fs/trash?id=${encodeURIComponent(id)}`, {
      method: 'DELETE'
    })
  },

  async emptyTrash(): Promise<{ success: boolean }> {
    return request('/api/fs/trash?all=true', {
      method: 'DELETE'
    })
  },

  // File Properties & Content
  async getProperties(path: string, signal?: AbortSignal): Promise<FileProperties> {
    return request<FileProperties>(
      `/api/fs/properties?path=${encodeURIComponent(path)}`,
      signal ? { signal } : {}
    )
  },

  // The server returns the file as plain text (not JSON).
  async getContent(path: string, signal?: AbortSignal): Promise<{ content: string }> {
    const res = await send(`/api/fs/content?path=${encodeURIComponent(path)}`, {
      headers: { Accept: 'text/plain' },
      ...(signal ? { signal } : {})
    })
    return { content: await res.text() }
  },

  async saveContent(path: string, content: string, ifMatch?: string): Promise<{ success: boolean }> {
    return request('/api/fs/content', {
      method: 'POST',
      headers: mutationHeaders(ifMatch),
      body: JSON.stringify({ path, content })
    })
  },

  // System & Stats
  async getStats(signal?: AbortSignal): Promise<StorageStats> {
    return request<StorageStats>('/api/fs/stats', signal ? { signal } : {})
  },

  // URL helpers
  getDownloadUrl(path: string): string {
    return `/api/fs/raw?path=${encodeURIComponent(path)}`
  },

  getArchiveDownloadUrl(paths: string[]): string {
    // One `paths` parameter per item so names containing commas survive;
    // zip=1 makes even a single file come back as a .zip.
    return `/api/fs/download?${paths.map((p) => `paths=${encodeURIComponent(p)}`).join('&')}&zip=1`
  },

  getRawUrl(path: string): string {
    return `/api/fs/raw?path=${encodeURIComponent(path)}`
  },

  getThumbnailUrl(path: string): string {
    return `/api/fs/thumbnail?path=${encodeURIComponent(path)}`
  },

  /**
   * Upload one or more files into the same folder in a single request, with
   * progress and cancellation (XHR). Small files are batched by the upload
   * store so a folder of many tiny files doesn't pay one round trip each.
   */
  uploadFiles(
    files: File[],
    targetPath: string,
    conflictMode: ConflictResolution = 'overwrite',
    onProgress?: (loaded: number, total: number) => void
  ): { promise: Promise<{ success: boolean; uploaded?: string[] }>; abort: () => void } {
    const formData = new FormData()
    formData.append('path', targetPath)
    formData.append('conflict', conflictMode)
    for (const file of files) {
      formData.append('files', file)
      formData.append('mtimes', String(file.lastModified || Date.now()))
    }
    const { promise, abort } = uploadChunkXHR('/api/fs/upload', formData, {}, onProgress)
    return {
      promise: promise.then((r) => r.body as { success: boolean; uploaded?: string[] }),
      abort
    }
  },

  async getUploadStatus(uploadId: string): Promise<{ received: number }> {
    return request<{ received: number }>(`/api/fs/upload/status?id=${encodeURIComponent(uploadId)}`)
  },

  async cancelUploadSession(uploadId: string): Promise<void> {
    try {
      await request(`/api/fs/upload?id=${encodeURIComponent(uploadId)}`, { method: 'DELETE' })
    } catch {
      // Best-effort spool cleanup
    }
  },

  /**
   * Upload a large file in chunks using the server's resumable spool protocol
   * (Upload-ID / Upload-Offset / Upload-Length). If resumed with an existing
   * uploadId, probes /api/fs/upload/status first and continues from the
   * committed byte offset.
   */
  uploadFileResumable(
    file: File,
    targetPath: string,
    conflictMode: ConflictResolution = 'overwrite',
    onProgress?: (loaded: number, total: number) => void,
    options: { uploadId?: string; chunkSize?: number } = {}
  ): { uploadId: string; promise: Promise<{ success: boolean; uploaded?: string[] }>; abort: () => void } {
    const uploadId = options.uploadId || generateUploadId()
    const chunkSize = options.chunkSize || RESUMABLE_CHUNK_BYTES
    const totalBytes = file.size
    let aborted = false
    let currentAbort: (() => void) | null = null

    const run = async (): Promise<{ success: boolean; uploaded?: string[] }> => {
      let offset = 0
      if (options.uploadId) {
        try {
          const st = await api.getUploadStatus(uploadId)
          if (typeof st.received === 'number' && st.received > 0 && st.received < totalBytes) {
            offset = st.received
            onProgress?.(offset, totalBytes)
          }
        } catch {
          // Spool missing or expired: start cleanly from 0
          offset = 0
        }
      }

      while (offset < totalBytes || totalBytes === 0) {
        if (aborted) throw new ApiError('Upload aborted by user', 0, 'aborted')

        const end = Math.min(totalBytes, offset + chunkSize)
        const slice = file.slice(offset, end)
        const formData = new FormData()
        if (offset === 0) {
          formData.append('path', targetPath)
          formData.append('conflict', conflictMode)
          formData.append('mtimes', String(file.lastModified || Date.now()))
        }
        formData.append('files', slice, file.name)

        const headers: Record<string, string> = { 'Upload-ID': uploadId }
        if (offset === 0) {
          headers['Upload-Length'] = String(totalBytes)
        } else {
          headers['Upload-Offset'] = String(offset)
        }

        const chunkStart = offset
        const chunkLen = end - offset
        const req = uploadChunkXHR('/api/fs/upload', formData, headers, (loaded, sent) => {
          const chunkFrac = sent > 0 ? Math.min(1, loaded / sent) : 1
          onProgress?.(Math.min(totalBytes, chunkStart + Math.round(chunkLen * chunkFrac)), totalBytes)
        })
        currentAbort = req.abort

        const resp = await req.promise
        currentAbort = null
        offset = end
        onProgress?.(offset, totalBytes)

        if (offset >= totalBytes) {
          return resp.body as { success: boolean; uploaded?: string[] }
        }
      }
      return { success: true }
    }

    return {
      uploadId,
      promise: run(),
      abort: () => {
        aborted = true
        currentAbort?.()
      }
    }
  },

  async getVideoInfo(path: string, signal?: AbortSignal): Promise<VideoMetadata> {
    return request<VideoMetadata>(
      `/api/fs/video/info?path=${encodeURIComponent(path)}`,
      signal ? { signal } : {}
    )
  },

  getHLSPlaylistUrl(path: string, quality: 'original' | '720p' | '480p' = 'original'): string {
    return `/api/fs/video/hls/index.m3u8?path=${encodeURIComponent(path)}&quality=${encodeURIComponent(quality)}`
  },

  getVideoSubtitleUrl(path: string, trackIndex: number): string {
    return `/api/fs/video/subtitles?path=${encodeURIComponent(path)}&track=${trackIndex}`
  },

  async stopHLSStream(path: string): Promise<void> {
    try {
      await request(`/api/fs/video/hls?path=${encodeURIComponent(path)}`, {
        method: 'DELETE'
      })
    } catch {
      // Best-effort cleanup on unmount
    }
  }
}
