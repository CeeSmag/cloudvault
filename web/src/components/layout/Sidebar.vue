<script setup lang="ts">
import { onMounted, computed, ref, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useSystemStore } from '../../stores/system'
import { useLayoutStore } from '../../stores/layout'
import { formatBytes } from '../../utils'
import { copyText } from '../../utils/clipboard'
import { useToastStore } from '../../stores/toast'
import {
  HardDrive,
  Trash2,
  FolderOpen,
  Wifi,
  WifiOff,
  Copy,
  Check,
  Box,
  X
} from 'lucide-vue-next'

const route = useRoute()
const router = useRouter()
const systemStore = useSystemStore()
const layoutStore = useLayoutStore()
const toast = useToastStore()

const copiedTs = ref(false)

/**
 * While the drawer is closed on a phone it is only moved off-screen, so it
 * stayed in the tab order and was read out by screen readers. `inert` takes
 * it out of both until it is opened.
 */
const isHidden = computed(() => layoutStore.isMobile && !layoutStore.isMobileSidebarOpen)

// Storage stats walk the whole vault on the server, so refresh them slowly
// via the system store and on tab focus; actions refresh them explicitly.
function refreshIfVisible() {
  if (!document.hidden) void systemStore.fetchStats()
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && layoutStore.isMobileSidebarOpen) layoutStore.closeMobileSidebar()
}

onMounted(async () => {
  systemStore.startPolling(60000)
  document.addEventListener('visibilitychange', refreshIfVisible)
  window.addEventListener('keydown', onKeydown)
  await systemStore.init()
})

onUnmounted(() => {
  systemStore.stopPolling()
  document.removeEventListener('visibilitychange', refreshIfVisible)
  window.removeEventListener('keydown', onKeydown)
})

const isFilesActive = computed(() => route.path === '/')
const isTrashActive = computed(() => route.path === '/trash')

// With a storage limit the bar fills up to the limit; otherwise it is the
// whole disk.
const storageLimit = computed(() =>
  systemStore.stats?.storage_mode === 'limit' ? systemStore.stats.storage_limit_bytes : 0
)
const storageFull = computed(() => !!systemStore.stats && systemStore.stats.upload_available_bytes <= 0)

const diskUsagePercent = computed(() => {
  const stats = systemStore.stats
  if (!stats) return 0
  if (storageLimit.value > 0) {
    return Math.min(100, Math.round((stats.storage_used_bytes / storageLimit.value) * 100))
  }
  if (!stats.disk_total_bytes) return 0
  const used = stats.disk_used_bytes || stats.vault_bytes
  return Math.min(100, Math.round((used / stats.disk_total_bytes) * 100))
})

function navigateTo(path: string) {
  router.push(path)
  layoutStore.closeMobileSidebar()
}

async function copyTailscaleUrl() {
  const url = systemStore.stats?.tailscale?.url
  if (!url) return
  if (await copyText(url)) {
    copiedTs.value = true
    setTimeout(() => {
      copiedTs.value = false
    }, 2000)
  } else {
    toast.error('Could not copy the address. Select it and copy it by hand.')
  }
}
</script>

<template>
  <div>
    <!-- Mobile Backdrop Overlay -->
    <transition
      enter-active-class="transition-opacity ease-out duration-200"
      enter-from-class="opacity-0"
      enter-to-class="opacity-100"
      leave-active-class="transition-opacity ease-in duration-150"
      leave-from-class="opacity-100"
      leave-to-class="opacity-0"
    >
      <div
        v-if="layoutStore.isMobileSidebarOpen"
        @click="layoutStore.closeMobileSidebar"
        @touchstart.self.prevent="layoutStore.closeMobileSidebar"
        @touchmove.self.prevent
        class="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs md:hidden"
      ></div>
    </transition>

    <!-- Sidebar Element (Desktop static, Mobile slide-over) -->
    <aside
      @click.stop
      :inert="isHidden || undefined"
      :aria-hidden="isHidden || undefined"
      class="fixed inset-y-0 left-0 z-50 overflow-y-auto overscroll-contain w-72 max-w-[85vw] bg-vault-900 border-r border-vault-800 shadow-2xl flex flex-col justify-between select-none transition-transform duration-300 ease-in-out md:static md:w-64 md:h-dvh md:translate-x-0 md:bg-vault-900/60 md:backdrop-blur-md md:shadow-none shrink-0"
      :class="layoutStore.isMobileSidebarOpen ? 'translate-x-0' : '-translate-x-full md:translate-x-0'"
    >
      <!-- Top: Logo & Main Navigation -->
      <div class="flex flex-col">
        <!-- App Brand Header -->
        <div class="h-16 px-5 border-b border-vault-800 flex items-center justify-between">
          <div class="flex items-center gap-3">
            <div class="w-9 h-9 rounded-xl bg-linear-to-tr from-primary-600 to-indigo-400 flex items-center justify-center shadow-lg shadow-primary-900/40 text-white shrink-0">
              <Box :size="22" class="stroke-[2.2]" />
            </div>
            <div>
              <h1 class="text-base font-bold tracking-tight text-white flex items-center gap-1.5">
                CloudVault
                <span class="text-[10px] font-semibold uppercase tracking-wider px-1.5 py-0.5 rounded-sm bg-primary-950 text-primary-300 border border-primary-800/60">
                  {{ systemStore.serverVersion ? `v${systemStore.serverVersion.replace(/^v/, '')}` : 'v2.0' }}
                </span>
              </h1>
              <p class="text-[11px] text-slate-400">Private Cloud & Stream</p>
            </div>
          </div>

          <!-- Close button for mobile -->
          <button
            @click="layoutStore.closeMobileSidebar"
            class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 md:hidden"
            title="Close Menu"
          >
            <X :size="20" />
          </button>
        </div>

        <!-- Navigation Links -->
        <nav class="p-3 space-y-1">
          <button
            @click="navigateTo('/')"
            :class="isFilesActive ? 'bg-primary-600/15 text-primary-300 border border-primary-500/30 font-medium' : 'text-slate-400 hover:text-slate-200 hover:bg-vault-800/60 border border-transparent'"
            class="w-full flex items-center justify-between px-3.5 py-3 rounded-xl transition-all text-sm group"
          >
            <div class="flex items-center gap-3">
              <FolderOpen :size="19" :class="isFilesActive ? 'text-primary-400' : 'text-slate-400 group-hover:text-slate-200'" />
              <span>All Files</span>
            </div>
            <span v-if="systemStore.stats?.file_count" class="text-xs text-slate-500">
              {{ systemStore.stats.file_count }}
            </span>
          </button>

          <button
            @click="navigateTo('/trash')"
            :class="isTrashActive ? 'bg-primary-600/15 text-primary-300 border border-primary-500/30 font-medium' : 'text-slate-400 hover:text-slate-200 hover:bg-vault-800/60 border border-transparent'"
            class="w-full flex items-center justify-between px-3.5 py-3 rounded-xl transition-all text-sm group"
          >
            <div class="flex items-center gap-3">
              <Trash2 :size="19" :class="isTrashActive ? 'text-rose-400' : 'text-slate-400 group-hover:text-rose-400'" />
              <span>Trash Bin</span>
            </div>
            <span
              v-if="systemStore.stats && systemStore.stats.trash_count > 0"
              class="text-[11px] font-semibold px-2 py-0.5 rounded-full bg-rose-950 text-rose-300 border border-rose-800/60"
            >
              {{ systemStore.stats.trash_count }}
            </span>
          </button>
        </nav>
      </div>

      <!-- Bottom: System Status, Storage & Tailscale -->
      <div class="p-4 border-t border-vault-800 space-y-3 pb-[max(1rem,env(safe-area-inset-bottom))]">
        <!-- Storage Capacity Gauge -->
        <div class="bg-vault-950/70 p-3 rounded-xl border border-vault-800/80">
          <div class="flex items-center justify-between text-xs mb-1.5">
            <span class="flex items-center gap-1.5 font-medium text-slate-300">
              <HardDrive :size="14" class="text-primary-400" />
              Storage Pool
            </span>
            <span class="text-slate-400">
              {{ formatBytes(systemStore.stats?.vault_bytes || 0) }}
            </span>
          </div>
          <div class="w-full bg-vault-800 h-1.5 rounded-full overflow-hidden mb-1">
            <div
              class="h-full rounded-full transition-all duration-500"
              :class="storageFull ? 'bg-red-500' : 'bg-linear-to-r from-primary-500 to-indigo-400'"
              :style="{ width: `${diskUsagePercent || 15}%` }"
            ></div>
          </div>
          <div class="flex justify-between text-[10px] text-slate-500">
            <span>{{ systemStore.stats?.file_count || 0 }} files, {{ systemStore.stats?.dir_count || 0 }} folders</span>
            <span v-if="storageLimit > 0">{{ formatBytes(storageLimit) }} limit</span>
            <span v-else-if="systemStore.stats?.disk_total_bytes">
              {{ formatBytes(systemStore.stats.disk_total_bytes) }}
            </span>
          </div>
          <p v-if="storageFull" class="mt-1 text-[10px] text-red-400">
            Storage is full. Delete files or empty the trash.
          </p>
        </div>

        <!-- Tailscale Mesh Badge -->
        <div class="bg-vault-950/70 p-3 rounded-xl border border-vault-800/80">
          <div class="flex items-center justify-between mb-1.5">
            <div class="flex items-center gap-1.5 text-xs font-medium text-slate-300">
              <Wifi
                v-if="systemStore.stats?.tailscale?.online"
                :size="14"
                class="text-emerald-400 animate-pulse"
              />
              <WifiOff v-else :size="14" class="text-amber-400" />
              <span>Tailscale Mesh</span>
            </div>
            <span
              :class="systemStore.stats?.tailscale?.online ? 'bg-emerald-950 text-emerald-400 border-emerald-800/60' : 'bg-amber-950 text-amber-400 border-amber-800/60'"
              class="text-[10px] font-semibold px-1.5 py-0.5 rounded-sm border"
            >
              {{ systemStore.stats?.tailscale?.online ? 'Connected' : 'Offline' }}
            </span>
          </div>
          <div v-if="systemStore.stats?.tailscale?.url" class="flex items-center justify-between text-[11px] text-slate-400 bg-vault-900 px-2 py-1 rounded-sm border border-vault-800 mt-2">
            <span class="truncate mr-2 font-mono text-[10px]">{{ systemStore.stats.tailscale.url }}</span>
            <button
              @click="copyTailscaleUrl"
              class="text-slate-400 hover:text-white transition-colors p-1"
              title="Copy Tailscale Address"
            >
              <Check v-if="copiedTs" :size="13" class="text-emerald-400" />
              <Copy v-else :size="13" />
            </button>
          </div>
        </div>
      </div>
    </aside>
  </div>
</template>
