<script setup lang="ts">
import { errorMessage } from '@/utils'
import { ref } from 'vue'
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

async function handleLogin() {
  if (!password.value) {
    error.value = 'Please enter your master password'
    return
  }

  isLoading.value = true
  error.value = null

  try {
    await authStore.login(password.value)
    const redirect = (route.query.redirect as string) || '/'
    router.push(redirect)
  } catch (err) {
    error.value = errorMessage(err, 'Incorrect master password')
  } finally {
    isLoading.value = false
  }
}
</script>

<template>
  <div class="min-h-[100dvh] w-full flex items-center justify-center p-4 bg-vault-950 relative overflow-hidden select-none">
    <!-- Ambient glowing backgrounds -->
    <div class="absolute -top-40 -left-40 w-96 h-96 bg-primary-600/10 rounded-full blur-3xl pointer-events-none"></div>
    <div class="absolute -bottom-40 -right-40 w-96 h-96 bg-indigo-600/10 rounded-full blur-3xl pointer-events-none"></div>

    <!-- Login Card -->
    <div class="w-full max-w-sm bg-vault-900/90 backdrop-blur-xl border border-vault-800 rounded-3xl shadow-2xl p-6 sm:p-8 text-slate-200 z-10">
      <!-- Brand Logo Header -->
      <div class="flex flex-col items-center text-center mb-8">
        <div class="w-14 h-14 rounded-2xl bg-gradient-to-tr from-primary-600 to-indigo-400 flex items-center justify-center shadow-xl shadow-primary-900/50 text-white mb-4">
          <Box :size="32" class="stroke-[2.2]" />
        </div>
        <h1 class="text-xl font-bold tracking-tight text-white">CloudVault</h1>
        <p class="text-xs text-slate-400 mt-1">Private Encrypted File Hub & Stream</p>
      </div>

      <!-- Form -->
      <form @submit.prevent="handleLogin" class="space-y-5">
        <div>
          <label class="block text-xs font-medium text-slate-400 mb-2">Master Password</label>
          <div class="relative">
            <Lock :size="16" class="absolute left-3.5 top-1/2 -translate-y-1/2 text-slate-500" />
            <input
              v-model="password"
              :type="showPassword ? 'text' : 'password'"
              placeholder="Enter master password..."
              autofocus
              class="w-full bg-vault-950 border border-vault-700/80 rounded-xl pl-10 pr-10 py-2.5 text-base sm:text-sm text-slate-100 placeholder-slate-500 focus:outline-none focus:border-primary-500 focus:ring-1 focus:ring-primary-500 transition-all font-mono"
            />
            <button
              type="button"
              @click="showPassword = !showPassword"
              class="absolute right-3.5 top-1/2 -translate-y-1/2 text-slate-500 hover:text-slate-300"
            >
              <EyeOff v-if="showPassword" :size="16" />
              <Eye v-else :size="16" />
            </button>
          </div>
          <p v-if="error" class="text-xs text-rose-400 mt-2 flex items-center gap-1.5">
            {{ error }}
          </p>
        </div>

        <button
          type="submit"
          :disabled="isLoading"
          class="w-full py-2.5 bg-primary-600 hover:bg-primary-500 text-white font-medium rounded-xl text-xs shadow-lg shadow-primary-950/60 transition-all flex items-center justify-center gap-2 group disabled:opacity-50"
        >
          <span>{{ isLoading ? 'Unlocking...' : 'Unlock Vault' }}</span>
          <ArrowRight :size="14" class="group-hover:translate-x-0.5 transition-transform" />
        </button>
      </form>

      <!-- Security Notice -->
      <div class="mt-8 pt-6 border-t border-vault-800/80 text-center">
        <p class="text-[11px] text-slate-500 leading-relaxed">
          Protected by Argon2id cryptographic hashing and session tokens.
        </p>
      </div>
    </div>
  </div>
</template>
