<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from './stores/auth'
import Sidebar from './components/layout/Sidebar.vue'
import UploadHUD from './components/upload/UploadHUD.vue'
import OptimizeHUD from './components/video/OptimizeHUD.vue'
import ConflictModal from './components/upload/ConflictModal.vue'
import ToastHost from './components/common/ToastHost.vue'

const route = useRoute()
const authStore = useAuthStore()

const isLoginPage = computed(() => route.path === '/login')

function focusMain() {
  const main = document.getElementById('main-content')
  main?.focus()
}
</script>

<template>
  <a
    href="#main-content"
    class="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-[80] focus:px-4 focus:py-2 focus:rounded-lg focus:bg-primary-600 focus:text-white"
    @click.prevent="focusMain"
  >Skip to content</a>
  <div class="h-[100dvh] w-full overflow-hidden flex bg-vault-950 font-sans text-slate-100">
    <!-- Main App Layout with Sidebar -->
    <template v-if="authStore.isAuthenticated && !isLoginPage">
      <Sidebar />
      <div class="flex-1 flex flex-col h-full overflow-hidden relative">
        <router-view />
      </div>
    </template>

    <!-- Login or Fullscreen view -->
    <template v-else>
      <router-view />
    </template>

    <!-- Global Floating Upload HUD -->
    <UploadHUD />

    <!-- Global Floating Video Optimization HUD -->
    <OptimizeHUD />

    <!-- Global Upload Conflict Modal -->
    <ConflictModal />

    <!-- Notifications (success / error feedback for every action) -->
    <ToastHost />
  </div>
</template>
