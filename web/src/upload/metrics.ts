import { formatBytes } from '@/format'
import type { UploadTask } from '../types'

export interface UploadRoom {
  available: number
  reserve: number
  limit: number
}

export interface BatchLimits {
  maxFiles: number
  smallFileBytes: number
  maxBatchBytes: number
}

export const DEFAULT_BATCH_LIMITS: BatchLimits = {
  maxFiles: 25,
  smallFileBytes: 2 * 1024 * 1024,
  maxBatchBytes: 8 * 1024 * 1024
}

/** Smooth upload speed using an exponential moving average (bytes/sec). */
export function computeSmoothedSpeed(prevSpeed: number, bytesDelta: number, timeDeltaSec: number): number {
  if (timeDeltaSec <= 0) return prevSpeed
  const currentSpeed = Math.max(0, bytesDelta / timeDeltaSec)
  return Math.round(prevSpeed * 0.4 + currentSpeed * 0.6)
}

/** Estimate remaining seconds from remaining bytes and speed (bytes/sec). */
export function computeEtaSeconds(remainingBytes: number, speedBytesPerSec: number): number {
  if (speedBytesPerSec <= 0 || remainingBytes <= 0) return 0
  return Math.max(0, Math.round(remainingBytes / speedBytesPerSec))
}

/** Human-readable error explaining why an upload cannot fit in available room. */
export function formatNoRoomMessage(size: number, room: UploadRoom): string {
  if (room.limit > 0 && room.available === 0) {
    return `Storage is full: the ${formatBytes(room.limit)} storage limit is reached. Delete files or empty the trash.`
  }
  const base = `Not enough space (${formatBytes(size)}): only ${formatBytes(room.available)} is left`
  if (room.limit > 0) {
    return `${base} under the ${formatBytes(room.limit)} storage limit`
  }
  if (room.reserve > 0) {
    return `${base} on the server, after the ${formatBytes(room.reserve)} kept for the system`
  }
  return `${base} on the server`
}

/**
 * Pick additional pending small files targeting the same folder as `first`
 * (excluding any that collide with existing names) up to the batch limits.
 */
export function collectBatchCandidates(
  queue: UploadTask[],
  first: UploadTask,
  existingNames: ReadonlySet<string>,
  limits: BatchLimits = DEFAULT_BATCH_LIMITS
): UploadTask[] {
  const picked: UploadTask[] = []
  if (first.totalBytes > limits.smallFileBytes) return picked

  let bytes = first.totalBytes
  for (const t of queue) {
    if (picked.length + 1 >= limits.maxFiles) break
    if (t.status !== 'pending' || t.path !== first.path || t.totalBytes > limits.smallFileBytes) continue
    if (existingNames.has(t.name.toLowerCase()) || bytes + t.totalBytes > limits.maxBatchBytes) continue
    picked.push(t)
    bytes += t.totalBytes
  }
  return picked
}
