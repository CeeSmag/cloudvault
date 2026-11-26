import { describe, it, expect } from 'vitest'
import {
  computeSmoothedSpeed,
  computeEtaSeconds,
  formatNoRoomMessage,
  collectBatchCandidates,
  DEFAULT_BATCH_LIMITS
} from './uploadMetrics'
import type { UploadTask } from '../types'

function task(name: string, totalBytes: number, overrides: Partial<UploadTask> = {}): UploadTask {
  return {
    id: name,
    name,
    file: new File([], name),
    path: '/docs',
    totalBytes,
    sentBytes: 0,
    status: 'pending',
    progress: 0,
    ...overrides
  }
}

describe('uploadMetrics', () => {
  it('smooths speed with exponential moving average and guards non-positive delta', () => {
    expect(computeSmoothedSpeed(100, 500, 0)).toBe(100)
    expect(computeSmoothedSpeed(100, 500, -1)).toBe(100)
    expect(computeSmoothedSpeed(0, 1000, 2)).toBe(300) // 0*0.4 + 500*0.6
    expect(computeSmoothedSpeed(1000, 2000, 1)).toBe(1600) // 400 + 1200
    expect(computeSmoothedSpeed(1000, -500, 1)).toBe(400) // negative bytes clamped to 0
  })

  it('computes ETA seconds safely', () => {
    expect(computeEtaSeconds(1000, 0)).toBe(0)
    expect(computeEtaSeconds(1000, -10)).toBe(0)
    expect(computeEtaSeconds(0, 100)).toBe(0)
    expect(computeEtaSeconds(-50, 100)).toBe(0)
    expect(computeEtaSeconds(1000, 250)).toBe(4)
  })

  it('formats storage full / limit / reserve / raw space errors', () => {
    expect(formatNoRoomMessage(2048, { available: 0, reserve: 0, limit: 1024 })).toContain(
      'Storage is full: the 1 KB storage limit is reached'
    )
    expect(formatNoRoomMessage(2048, { available: 512, reserve: 0, limit: 1024 })).toContain(
      'under the 1 KB storage limit'
    )
    expect(formatNoRoomMessage(2048, { available: 512, reserve: 1024, limit: 0 })).toContain(
      'after the 1 KB kept for the system'
    )
    expect(formatNoRoomMessage(2048, { available: 512, reserve: 0, limit: 0 })).toBe(
      'Not enough space (2 KB): only 512 B is left on the server'
    )
  })

  it('collects eligible batch candidates respecting size, folder, collision, and count limits', () => {
    const first = task('a.txt', 100, { status: 'uploading' })
    const queue = [
      first,
      task('b.txt', 200),
      task('existing.txt', 100),
      task('other-dir.txt', 100, { path: '/photos' }),
      task('too-big.bin', 600),
      task('already-done.txt', 100, { status: 'completed' }),
      task('c.txt', 150),
      task('over-budget.txt', 200),
      task('d.txt', 50)
    ]

    const picked = collectBatchCandidates(queue, first, new Set(['existing.txt']), {
      maxFiles: 4,
      smallFileBytes: 500,
      maxBatchBytes: 500
    })
    expect(picked.map((t) => t.name)).toEqual(['b.txt', 'c.txt', 'd.txt'])

    // First task over smallFileBytes never batches additional files.
    const huge = task('movie.mp4', DEFAULT_BATCH_LIMITS.smallFileBytes + 1, { status: 'uploading' })
    expect(collectBatchCandidates([huge, task('tiny.txt', 10)], huge, new Set())).toEqual([])

    // Respects maxFiles cap (maxFiles = 2 means first + 1 candidate).
    const capped = collectBatchCandidates(
      [first, task('b.txt', 10), task('c.txt', 10)],
      first,
      new Set(),
      { maxFiles: 2, smallFileBytes: 500, maxBatchBytes: 500 }
    )
    expect(capped.map((t) => t.name)).toEqual(['b.txt'])
  })
})
