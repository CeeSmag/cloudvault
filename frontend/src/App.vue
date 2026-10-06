<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from './stores/auth'
import Sidebar from './components/layout/Sidebar.vue'
import UploadHUD from './components/upload/UploadHUD.vue'
import OptimizeHUD from './components/video/OptimizeHUD.vue'
import ConflictModal from './components/upload/ConflictModal.vue'

const route = useRoute()
const authStore = useAuthStore()

const isLoginPage = computed(() => route.path === '/login')
</script>

<template>
  <div class="h-screen w-screen overflow-hidden flex bg-vault-950 font-sans text-slate-100">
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
  </div>
</template>
