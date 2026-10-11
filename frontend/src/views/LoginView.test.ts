import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import LoginView from './LoginView.vue'
import { api, ApiError } from '../api/client'
import { router } from '../router'
import { useAuthStore } from '../stores/auth'
import { usePinia, PHONE, DESKTOP } from '../test/helpers'

let mounted: VueWrapper[] = []

async function login() {
  const w = mount(LoginView, { attachTo: document.body, global: { plugins: [router] } })
  mounted.push(w)
  await flushPromises()
  return w
}

beforeEach(async () => {
  usePinia(DESKTOP)
  vi.spyOn(api, 'checkAuth').mockResolvedValue(false)
  await router.push('/login')
})

afterEach(() => {
  mounted.forEach((w) => w.unmount())
  mounted = []
  document.body.innerHTML = ''
})

describe('LoginView', () => {
  it('signs in and goes to the files', async () => {
    vi.spyOn(api, 'login').mockResolvedValue({ success: true })
    const push = vi.spyOn(router, 'push').mockResolvedValue()
    const w = await login()
    await w.get('input').setValue('test-password')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(api.login).toHaveBeenCalledWith('test-password')
    expect(useAuthStore().isAuthenticated).toBe(true)
    expect(push).toHaveBeenCalledWith('/')
  })

  it('returns to the page the user wanted', async () => {
    vi.spyOn(api, 'login').mockResolvedValue({ success: true })
    await router.push('/login?redirect=/trash')
    const push = vi.spyOn(router, 'push').mockResolvedValue()
    const w = await login()
    await w.get('input').setValue('test-password')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(push).toHaveBeenCalledWith('/trash')
  })

  it('ignores an off-site redirect', async () => {
    vi.spyOn(api, 'login').mockResolvedValue({ success: true })
    await router.push('/login?redirect=https://evil.example.com')
    const push = vi.spyOn(router, 'push').mockResolvedValue()
    const w = await login()
    await w.get('input').setValue('test-password')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(push).toHaveBeenCalledWith('/')
  })

  it('shows the server message for a wrong password and clears the field', async () => {
    vi.spyOn(api, 'login').mockRejectedValue(new ApiError('Invalid password', 401))
    const w = await login()
    await w.get('input').setValue('nope')
    await w.get('form').trigger('submit')
    await flushPromises()
    const error = w.get('[role=alert]')
    expect(error.text()).toBe('Invalid password')
    expect((w.get('input').element as HTMLInputElement).value).toBe('')
    expect(w.get('input').attributes('aria-invalid')).toBe('true')
    expect(w.get('input').attributes('aria-describedby')).toBe(error.attributes('id'))
  })

  it('asks for a password instead of posting an empty one', async () => {
    const spy = vi.spyOn(api, 'login')
    const w = await login()
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(spy).not.toHaveBeenCalled()
    expect(w.get('[role=alert]').text()).toContain('Enter your master password')
  })

  it('explains a lost connection', async () => {
    vi.spyOn(api, 'login').mockRejectedValue(new TypeError('Failed to fetch'))
    const w = await login()
    await w.get('input').setValue('x')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toContain("Can't reach CloudVault")
  })

  it('mentions an expired session when sent back here', async () => {
    await router.push('/login?expired=1')
    const w = await login()
    expect(w.get('[role=status]').text()).toContain('session expired')
  })

  it('can reveal the password, which matters most on a phone keyboard', async () => {
    usePinia(PHONE)
    const w = await login()
    const input = w.get('input')
    expect(input.attributes('type')).toBe('password')
    // 16px text, so iOS does not zoom in on the field.
    expect(input.classes()).toContain('text-base')
    await w.get('button[aria-label="Show password"]').trigger('click')
    expect(w.get('input').attributes('type')).toBe('text')
    expect(w.get('button[aria-label="Hide password"]').attributes('aria-pressed')).toBe('true')
  })

  it('cannot be submitted twice while it is checking', async () => {
    let release!: () => void
    vi.spyOn(api, 'login').mockImplementation(
      () => new Promise((resolve) => (release = () => resolve({ success: true })))
    )
    vi.spyOn(router, 'push').mockResolvedValue()
    const w = await login()
    await w.get('input').setValue('test-password')
    await w.get('form').trigger('submit')
    await w.get('form').trigger('submit')
    expect(api.login).toHaveBeenCalledTimes(1)
    expect(w.get('button[type=submit]').attributes('aria-busy')).toBe('true')
    expect(w.text()).toContain('Unlocking…')
    release()
    await flushPromises()
  })
})
