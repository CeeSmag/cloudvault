import { describe, it, expect, vi, beforeEach } from 'vitest'
import { usePinia } from '../test/helpers'
import { useAuthStore } from './auth'
import { api } from '../api/client'

describe('useAuthStore', () => {
  beforeEach(() => {
    usePinia()
  })

  it('checkAuth updates authentication state on success and failure', async () => {
    const store = useAuthStore()
    vi.spyOn(api, 'checkAuth').mockResolvedValueOnce(true)
    expect(await store.checkAuth()).toBe(true)
    expect(store.isAuthenticated).toBe(true)
    expect(store.isChecking).toBe(false)

    vi.spyOn(api, 'checkAuth').mockRejectedValueOnce(new Error('offline'))
    expect(await store.checkAuth()).toBe(false)
    expect(store.isAuthenticated).toBe(false)
    expect(store.isChecking).toBe(false)
  })

  it('login sets authenticated on success and captures error message on failure', async () => {
    const store = useAuthStore()
    vi.spyOn(api, 'login').mockResolvedValueOnce({ success: true })
    expect(await store.login('test-password')).toBe(true)
    expect(store.isAuthenticated).toBe(true)
    expect(store.authError).toBeNull()

    vi.spyOn(api, 'login').mockRejectedValueOnce(new Error('Invalid master password'))
    await expect(store.login('wrong')).rejects.toThrow('Invalid master password')
    expect(store.isAuthenticated).toBe(false)
    expect(store.authError).toBe('Invalid master password')
  })

  it('logout clears authentication even if the API call rejects', async () => {
    const store = useAuthStore()
    store.isAuthenticated = true
    vi.spyOn(api, 'logout').mockRejectedValueOnce(new Error('network drop'))
    await expect(store.logout()).rejects.toThrow('network drop')
    expect(store.isAuthenticated).toBe(false)
  })
})
