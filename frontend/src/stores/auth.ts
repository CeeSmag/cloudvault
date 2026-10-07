import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api } from '../api/client'
import { errorMessage } from '@/utils'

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
