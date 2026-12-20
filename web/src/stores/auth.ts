import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api } from '../api/client'
import { errorMessage } from '@/utils'
import { useFileStore } from './files'
import { useSelectionStore } from './selection'
import { useSystemStore } from './system'
import { useUploadStore } from './upload'

function clearPrivateLocalStorage() {
  try {
    const keys: string[] = []
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i)
      if (k && k.startsWith('cloudvault_pdf_page:')) {
        keys.push(k)
      }
    }
    for (const k of keys) {
      localStorage.removeItem(k)
    }
  } catch {
    // Ignore storage access errors in private/restricted browsers
  }
}

export const useAuthStore = defineStore('auth', () => {
  const isAuthenticated = ref<boolean>(false)
  const isChecking = ref<boolean>(true)
  const authError = ref<string | null>(null)

  async function checkAuth(): Promise<boolean> {
    isChecking.value = true
    try {
      const ok = await api.checkAuth()
      isAuthenticated.value = ok
      return ok
    } catch {
      isAuthenticated.value = false
      return false
    } finally {
      isChecking.value = false
    }
  }

  async function login(password: string): Promise<boolean> {
    authError.value = null
    try {
      await api.login(password)
      isAuthenticated.value = true
      return true
    } catch (err) {
      authError.value = errorMessage(err, 'Login failed')
      isAuthenticated.value = false
      throw err
    }
  }

  async function logout(): Promise<void> {
    try {
      await api.logout()
    } finally {
      isAuthenticated.value = false
      const fileStore = useFileStore()
      const selectionStore = useSelectionStore()
      const systemStore = useSystemStore()
      const uploadStore = useUploadStore()
      fileStore.rawItems = []
      fileStore.currentPath = '/'
      fileStore.searchQuery = ''
      fileStore.closePreview()
      selectionStore.clearSelection()
      selectionStore.clearClipboard()
      systemStore.stats = null
      uploadStore.abortAll()
      clearPrivateLocalStorage()
    }
  }

  return {
    isAuthenticated,
    isChecking,
    authError,
    checkAuth,
    login,
    logout
  }
})
