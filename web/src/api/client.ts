import type {
  FileItem,
  TrashItem,
  FileProperties,
  StorageStats,
  ConflictResolution,
  VideoMetadata,
  OptimizeJob
} from '../types'

export class ApiError extends Error {
  status: number
  constructor(message: string, status: number) {
    super(message)
    this.status = status
    this.name = 'ApiError'
  }
}

// Called when an authenticated request comes back 401 (session expired
// or revoked). main.ts wires it to "go to the login page".
let onUnauthorized: (() => void) | null = null
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

/** fetch() that turns HTTP errors into ApiError (server message when given). */
async function send(url: string, options: RequestInit = {}): Promise<Response> {
  const res = await fetch(url, options)

  if (res.status === 401) {
    onUnauthorized?.()
    throw new ApiError('Your session has expired. Please sign in again.', res.status)
  }

  if (!res.ok) {
    let errMsg = `Request failed: ${res.status} ${res.statusText}`
    try {
      const errJson = await res.json()
      if (errJson && errJson.error) {
        errMsg = errJson.error
      }
    } catch {
      // Non-JSON error body
    }
    throw new ApiError(errMsg, res.status)
  }
  return res
}

async function request<T>(url: string, options: RequestInit = {}): Promise<T> {
  const res = await send(url, {
    ...options,
    headers: {
      'Accept': 'application/json',
      ...(options.headers || {})
    }
  })

  // Handle empty responses
  const contentType = res.headers.get('content-type') || ''
  if (!contentType.includes('application/json')) {
    return {} as T
  }

  return res.json()
}

export const api = {
  // Authentication
  async login(password: string): Promise<{ success: boolean }> {
    const res = await fetch('/api/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password })
    })
    if (!res.ok) {
      let errMsg = 'Invalid password'
      try {
        const j = await res.json()
        if (j.error) errMsg = j.error
      } catch {
        // non-JSON error body: keep the default message
      }
      throw new ApiError(errMsg, res.status)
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

  // File System
  async listFiles(path: string = '/', itemCount: boolean = true): Promise<FileItem[]> {
    const url = itemCount
      ? `/api/fs/list?path=${encodeURIComponent(path)}&item_count=1`
      : `/api/fs/list?path=${encodeURIComponent(path)}`
    return request<FileItem[]>(url)
  },

  async searchFiles(query: string, path: string = '/'): Promise<FileItem[]> {
    return request<FileItem[]>(
      `/api/fs/search?query=${encodeURIComponent(query)}&path=${encodeURIComponent(path)}`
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

  async renameItem(path: string, newName: string): Promise<{ success: boolean; new_path: string }> {
    return request('/api/fs/rename', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, new_name: newName, src: path })
    })
  },

  async copyItems(paths: string[], dest: string): Promise<{ success: boolean; copied: string[] }> {
    return request('/api/fs/copy', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths, dest })
    })
  },

  async moveItems(
    paths: string[],
    dest: string,
    overwrite?: boolean
  ): Promise<{ success: boolean; moved: string[]; failed?: { path: string; error: string; code: string }[] }> {
    const payload: { paths: string[]; dest: string; overwrite?: boolean } = { paths, dest }
    if (overwrite !== undefined) {
      payload.overwrite = overwrite
    }
    return request('/api/fs/cut', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    })
  },

  async moveToTrash(path: string): Promise<{ success: boolean; item: TrashItem }> {
    return request('/api/fs/trash', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path })
    })
  },

  /**
   * Move several items to the trash. The server has no batch route, so this
   * walks the list; one failure no longer hides the rest (it used to stop at
   * the first error and report nothing), and the names that failed come back
   * so the caller can say what happened.
   */
  async batchMoveToTrash(paths: string[]): Promise<{ moved: number; failed: { path: string; message: string }[] }> {
    const failed: { path: string; message: string }[] = []
    let moved = 0
    for (const p of paths) {
      try {
        await api.moveToTrash(p)
        moved++
      } catch (err) {
        failed.push({ path: p, message: err instanceof Error ? err.message : 'Failed' })
      }
    }
    return { moved, failed }
  },

  // Trash Bin
  async listTrash(): Promise<TrashItem[]> {
    return request<TrashItem[]>('/api/fs/trash')
  },

  async restoreTrash(id: string): Promise<{ success: boolean; message: string }> {
    return request('/api/fs/trash/restore', {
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
  async getProperties(path: string): Promise<FileProperties> {
    return request<FileProperties>(`/api/fs/properties?path=${encodeURIComponent(path)}`)
  },

  // The server returns the file as plain text (not JSON).
  async getContent(path: string): Promise<{ content: string }> {
    const res = await send(`/api/fs/content?path=${encodeURIComponent(path)}`, {
      headers: { Accept: 'text/plain' }
    })
    return { content: await res.text() }
  },

  async saveContent(path: string, content: string): Promise<{ success: boolean }> {
    return request('/api/fs/content', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, content })
    })
  },

  // System & Stats
  async getStats(): Promise<StorageStats> {
    return request<StorageStats>('/api/fs/stats')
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
    const xhr = new XMLHttpRequest()
    const formData = new FormData()

    formData.append('path', targetPath)
    formData.append('conflict', conflictMode)
    for (const file of files) {
      formData.append('files', file)
      formData.append('mtimes', String(file.lastModified || Date.now()))
    }

    const promise = new Promise<{ success: boolean; uploaded?: string[] }>((resolve, reject) => {
      xhr.upload.addEventListener('progress', (e) => {
        if (e.lengthComputable && onProgress) {
          onProgress(e.loaded, e.total)
        }
      })

      xhr.addEventListener('load', () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            resolve(JSON.parse(xhr.responseText))
          } catch {
            resolve({ success: true })
          }
        } else {
          if (xhr.status === 401) onUnauthorized?.()
          let msg = `Upload failed with status ${xhr.status}`
          try {
            const data = JSON.parse(xhr.responseText)
            if (data.error) msg = data.error
          } catch {
            // non-JSON error body: keep the default message
          }
          reject(new ApiError(msg, xhr.status))
        }
      })

      xhr.addEventListener('error', () => {
        reject(new ApiError('Network error during upload', 0))
      })

      xhr.addEventListener('abort', () => {
        reject(new ApiError('Upload aborted by user', 0))
      })

      xhr.open('POST', '/api/fs/upload')
      xhr.send(formData)
    })

    return {
      promise,
      abort: () => xhr.abort()
    }
  },

  async getVideoInfo(path: string): Promise<VideoMetadata> {
    return request<VideoMetadata>(`/api/fs/video/info?path=${encodeURIComponent(path)}`)
  },

  async getOptimizeStatus(path: string): Promise<OptimizeJob> {
    return request<OptimizeJob>(`/api/fs/video/optimize?path=${encodeURIComponent(path)}`)
  },

  async optimizeVideo(path: string, force = false): Promise<OptimizeJob> {
    return request<OptimizeJob>('/api/fs/video/optimize', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, force })
    })
  },

  async cancelOptimize(path: string): Promise<{ success: boolean; cancelled: boolean }> {
    return request<{ success: boolean; cancelled: boolean }>(`/api/fs/video/optimize?path=${encodeURIComponent(path)}`, {
      method: 'DELETE'
    })
  }
}
