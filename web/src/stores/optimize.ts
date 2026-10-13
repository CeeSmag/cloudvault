import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { api } from '../api/client'
import type { OptimizeJob } from '../types'
import { errorMessage } from '@/utils'

function normalizePath(p: string): string {
  return p.replace(/^\/+/, '')
}

export const useOptimizeStore = defineStore('optimize', () => {
  const jobs = ref<Record<string, OptimizeJob>>({})
  const isHUDVisible = ref<boolean>(false)
  const isHUDExpanded = ref<boolean>(true)
  let pollingTimer: number | null = null

  const activeJobs = computed(() => {
    return Object.values(jobs.value).filter((j) => j.status === 'converting')
  })

  const completedJobs = computed(() => {
    return Object.values(jobs.value).filter((j) => j.status === 'completed')
  })

  const failedJobs = computed(() => {
    return Object.values(jobs.value).filter((j) => j.status === 'failed')
  })

  const hasActiveJobs = computed(() => activeJobs.value.length > 0)
  const hasCompletedJobs = computed(() => completedJobs.value.length > 0)

  // Overall average progress across active jobs
  const overallProgress = computed(() => {
    if (activeJobs.value.length === 0) return 0
    const sum = activeJobs.value.reduce((acc, j) => acc + (j.progress || 0), 0)
    return Math.round(sum / activeJobs.value.length)
  })

  function getJob(srcPath: string): OptimizeJob | undefined {
    return jobs.value[normalizePath(srcPath)]
  }

  async function checkStatus(srcPath: string): Promise<OptimizeJob> {
    const norm = normalizePath(srcPath)
    try {
      const job = await api.getOptimizeStatus(srcPath)
      // Normalize src_path if not filled
      if (!job.src_path) job.src_path = norm
      jobs.value[norm] = job

      if (job.status === 'converting') {
        isHUDVisible.value = true
        startPolling()
      }
      return job
    } catch (err) {
      console.warn('Failed to query optimize status:', err)
      return {
        src_path: norm,
        dest_path: '',
        dest_filename: '',
        status: 'idle',
        progress: 0
      }
    }
  }

  async function startOptimization(srcPath: string, force = false): Promise<OptimizeJob> {
    const norm = normalizePath(srcPath)
    try {
      const res = await api.optimizeVideo(srcPath, force)
      const job: OptimizeJob = {
        src_path: norm,
        dest_path: res.dest_path || res.target_path || '',
        dest_filename: res.dest_filename || res.target || '',
        status: res.status || 'converting',
        already_exists: res.already_exists,
        progress: res.progress || 0,
        speed: res.speed || 'starting...',
        eta_seconds: res.eta_seconds || 0,
        message: res.message
      }

      jobs.value[norm] = job

      if (job.status === 'converting') {
        isHUDVisible.value = true
        startPolling()
      }

      return job
    } catch (err) {
      const failedJob: OptimizeJob = {
        src_path: norm,
        dest_path: '',
        dest_filename: '',
        status: 'failed',
        progress: 0,
        error: errorMessage(err, 'Failed to start optimization')
      }
      jobs.value[norm] = failedJob
      isHUDVisible.value = true
      throw err
    }
  }

  async function cancelJob(srcPath: string): Promise<void> {
    const norm = normalizePath(srcPath)
    try {
      await api.cancelOptimize(srcPath)
    } catch (err) {
      console.warn('Error cancelling job:', err)
    } finally {
      if (jobs.value[norm]) {
        jobs.value[norm].status = 'cancelled'
      }
      if (activeJobs.value.length === 0) {
        stopPolling()
      }
    }
  }

  function dismissJob(srcPath: string) {
    const norm = normalizePath(srcPath)
    delete jobs.value[norm]
    if (Object.keys(jobs.value).length === 0) {
      isHUDVisible.value = false
    }
  }

  function clearCompleted() {
    for (const key of Object.keys(jobs.value)) {
      if (jobs.value[key].status !== 'converting') {
        delete jobs.value[key]
      }
    }
    if (activeJobs.value.length === 0) {
      isHUDVisible.value = false
    }
  }

  function startPolling() {
    if (pollingTimer !== null) return
    pollingTimer = window.setInterval(async () => {
      const active = activeJobs.value
      if (active.length === 0) {
        stopPolling()
        return
      }

      for (const j of active) {
        try {
          const updated = await api.getOptimizeStatus(j.src_path)
          if (updated && updated.status) {
            jobs.value[normalizePath(j.src_path)] = {
              ...j,
              ...updated
            }
          }
        } catch (err) {
          console.warn('Failed to poll status for', j.src_path, err)
        }
      }

      if (activeJobs.value.length === 0) {
        stopPolling()
      }
    }, 1500)
  }

  function stopPolling() {
    if (pollingTimer !== null) {
      clearInterval(pollingTimer)
      pollingTimer = null
    }
  }

  return {
    jobs,
    isHUDVisible,
    isHUDExpanded,
    activeJobs,
    completedJobs,
    failedJobs,
    hasActiveJobs,
    hasCompletedJobs,
    overallProgress,
    getJob,
    checkStatus,
    startOptimization,
    cancelJob,
    dismissJob,
    clearCompleted,
    startPolling,
    stopPolling
  }
})
