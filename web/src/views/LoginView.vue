<script setup lang="ts">
import { errorMessage } from '@/format'
import { ref, computed, useId } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { Box, Lock, Eye, EyeOff, ArrowRight } from 'lucide-vue-next'

const authStore = useAuthStore()
const router = useRouter()
const route = useRoute()

const password = ref('')
const showPassword = ref(false)
const isLoading = ref(false)
const error = ref<string | null>(null)
const inputId = useId()
const errId = useId()
const sessionExpired = computed(() => route.query.expired === '1' && !error.value)

async function handleLogin() {
  if (isLoading.value) return
  if (!password.value) {
    error.value = 'Enter your master password to continue.'
    return
  }

  isLoading.value = true
  error.value = null

  try {
    await authStore.login(password.value)
    const r = route.query.redirect
    const redirect = typeof r === 'string' && r.startsWith('/') && !r.startsWith('//') && !r.startsWith('/login') ? r : '/'
    router.push(redirect)
  } catch (err) {
    error.value = errorMessage(err, 'That password didn\'t work. Check it and try again.')
    password.value = ''
  } finally {
    isLoading.value = false
  }
}
</script>

<template>
  <div class="min-h-dvh w-full flex items-center justify-center p-4 bg-vault-950 relative overflow-hidden select-none">
    <!-- Ambient glowing backgrounds -->
    <div class="absolute -top-40 -left-40 w-96 h-96 bg-primary-600/10 rounded-full blur-3xl pointer-events-none"></div>
    <div class="absolute -bottom-40 -right-40 w-96 h-96 bg-indigo-600/10 rounded-full blur-3xl pointer-events-none"></div>

    <!-- Login Card -->
    <div class="w-full max-w-sm bg-vault-900/90 backdrop-blur-xl border border-vault-800 rounded-3xl shadow-2xl p-6 sm:p-8 text-slate-200 z-10">
      <!-- Brand Logo Header -->
      <div class="flex flex-col items-center text-center mb-8">
        <div class="w-14 h-14 rounded-2xl bg-linear-to-tr from-primary-600 to-primary-400 flex items-center justify-center shadow-xl shadow-primary-900/50 text-white mb-4">
          <Box :size="32" class="stroke-[2.2]" />
        </div>
        <h1 class="text-xl font-bold tracking-tight text-white">CloudVault</h1>
        <p class="text-sm text-slate-400 mt-1">Your private file hub and media server</p>
      </div>

      <!-- Form -->
      <p
        v-if="sessionExpired"
        role="status"
        class="mb-5 rounded-xl border border-amber-700/60 bg-amber-950/60 px-3.5 py-2.5 text-sm text-amber-200"
      >
        Your session expired. Sign in again to continue where you left off.
      </p>

      <form @submit.prevent="handleLogin" class="space-y-5" novalidate>
        <div>
          <label :for="inputId" class="block text-sm font-medium text-slate-300 mb-2">Master password</label>
          <div class="relative">
            <Lock :size="16" class="absolute left-3.5 top-1/2 -translate-y-1/2 text-slate-500" aria-hidden="true" />
            <input
              :id="inputId"
              v-model="password"
              name="password"
              autocomplete="current-password"
              :aria-invalid="!!error"
              :aria-describedby="error ? errId : undefined"
              :type="showPassword ? 'text' : 'password'"
              placeholder="Enter master password"
              autofocus
              class="w-full bg-vault-950 border border-vault-700/80 rounded-xl pl-10 pr-10 py-2.5 text-base sm:text-sm text-slate-100 placeholder-slate-500 focus:outline-hidden focus:border-primary-500 focus:ring-1 focus:ring-primary-500 transition-all font-mono"
            />
            <button
              type="button"
              @click="showPassword = !showPassword"
              :aria-label="showPassword ? 'Hide password' : 'Show password'"
              :aria-pressed="showPassword"
              class="absolute right-1.5 top-1/2 -translate-y-1/2 p-2 rounded-lg text-slate-400 hover:text-slate-200"
            >
              <EyeOff v-if="showPassword" :size="16" />
              <Eye v-else :size="16" />
            </button>
          </div>
          <p v-if="error" :id="errId" role="alert" class="text-sm text-rose-400 mt-2 flex items-center gap-1.5">
            {{ error }}
          </p>
        </div>

        <button
          type="submit"
          :disabled="isLoading"
          :aria-busy="isLoading"
          class="w-full min-h-[44px] py-2.5 bg-primary-600 hover:bg-primary-500 text-white font-medium rounded-xl text-sm shadow-lg shadow-primary-950/60 transition-all flex items-center justify-center gap-2 group disabled:opacity-50"
        >
          <span>{{ isLoading ? 'Unlocking…' : 'Unlock Vault' }}</span>
          <ArrowRight aria-hidden="true" :size="14" class="group-hover:translate-x-0.5 transition-transform" />
        </button>
      </form>

      <!-- Security Notice -->
      <div class="mt-8 pt-6 border-t border-vault-800/80 text-center">
        <p class="text-xs text-slate-400 leading-relaxed">
          Signed, HTTP-only session · signs out automatically after 7 days
        </p>
      </div>
    </div>
  </div>
</template>
