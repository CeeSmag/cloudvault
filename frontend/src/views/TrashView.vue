<script setup lang="ts">
import { errorMessage } from '@/utils'
import { ref, onMounted } from 'vue'
import { api } from '../api/client'
import { useSystemStore } from '../stores/system'
import { useLayoutStore } from '../stores/layout'
import type { TrashItem } from '../types'
import { formatBytes, formatDate } from '../utils'
import ConfirmModal from '../components/modals/ConfirmModal.vue'
import {
  Trash2,
  RotateCcw,
  RefreshCw,
  Clock,
  FolderOpen,
  FileText,
  Menu,
  Info,
  X
} from 'lucide-vue-next'

const systemStore = useSystemStore()
const layoutStore = useLayoutStore()
const items = ref<TrashItem[]>([])
const isLoading = ref(true)
const error = ref<string | null>(null)

const showEmptyModal = ref(false)
const itemToDelete = ref<TrashItem | null>(null)
const itemInfo = ref<TrashItem | null>(null)

onMounted(async () => {
  await loadTrash()
})

async function loadTrash() {
  isLoading.value = true
  error.value = null
  try {
    items.value = await api.listTrash()
  } catch (err) {
    error.value = errorMessage(err, 'Failed to load trash items')
  } finally {
    isLoading.value = false
  }
}

async function restore(id: string) {
  try {
    await api.restoreTrash(id)
    await loadTrash()
    await systemStore.fetchStats()
  } catch (err) {
    alert(errorMessage(err, 'Restore failed'))
  }
}

async function deletePermanently(id: string) {
  try {
    await api.deleteTrashPermanently(id)
    await loadTrash()
    await systemStore.fetchStats()
  } catch (err) {
    alert(errorMessage(err, 'Deletion failed'))
  }
}

async function emptyTrash() {
  try {
    await api.emptyTrash()
    await loadTrash()
    await systemStore.fetchStats()
    showEmptyModal.value = false
  } catch (err) {
    alert(errorMessage(err, 'Failed to empty trash'))
  }
}

function calculateDaysLeft(expiresAt: number, deletedAt: number): number {
  const now = Math.floor(Date.now() / 1000)
  const target = expiresAt > 0 ? expiresAt : deletedAt + 30 * 86400
  const diffSec = target - now
  return Math.max(0, Math.ceil(diffSec / 86400))
}
</script>

<template>
  <div class="flex-1 flex flex-col h-[100dvh] overflow-hidden bg-vault-950">
    <!-- Header -->
    <header class="h-14 md:h-16 border-b border-vault-800 bg-vault-900/90 backdrop-blur-md px-3 sm:px-6 flex items-center justify-between sticky top-0 z-30 select-none pt-[env(safe-area-inset-top)]">
      <div class="flex items-center gap-2 sm:gap-3">
        <!-- Mobile Drawer Toggle -->
        <button
          @click="layoutStore.toggleMobileSidebar"
          class="p-1.5 md:hidden text-slate-300 hover:text-white hover:bg-vault-800 rounded-lg shrink-0"
          title="Open Menu"
        >
          <Menu :size="20" />
        </button>

        <div class="p-2 rounded-xl bg-rose-500/15 text-rose-400 shrink-0">
          <Trash2 :size="18" />
        </div>
        <div class="min-w-0">
          <h2 class="text-sm sm:text-base font-bold text-white flex items-center gap-2 truncate">
            Trash Bin
            <span class="text-xs font-normal text-slate-500">
              ({{ items.length }})
            </span>
          </h2>
          <p class="text-[11px] text-slate-400 hidden sm:block">Items are permanently deleted after 30 days</p>
        </div>
      </div>

      <div class="flex items-center gap-2">
        <button
          @click="loadTrash"
          :class="{ 'animate-spin': isLoading }"
          class="p-2 text-slate-400 hover:text-white hover:bg-vault-800 rounded-lg transition-colors"
          title="Refresh"
        >
          <RefreshCw :size="16" />
        </button>

        <button
          v-if="items.length > 0"
          @click="showEmptyModal = true"
          class="px-2.5 sm:px-3.5 py-1.5 bg-rose-950/70 hover:bg-rose-900 active:bg-rose-900 text-rose-300 hover:text-rose-100 rounded-xl transition-colors text-xs font-medium border border-rose-800/60 shadow-md shadow-rose-950/40 flex items-center gap-1.5"
        >
          <Trash2 :size="14" />
          <span class="hidden sm:inline">Empty Trash</span>
          <span class="sm:hidden">Empty</span>
        </button>
      </div>
    </header>

    <!-- Main Table / List -->
    <main class="flex-1 overflow-y-auto p-3 sm:p-4 md:p-6 pb-12">
      <!-- Empty Trash State -->
      <div
        v-if="!isLoading && items.length === 0"
        class="flex flex-col items-center justify-center py-24 text-center select-none"
      >
        <div class="w-14 h-14 md:w-16 md:h-16 rounded-2xl bg-vault-900 border border-vault-800 flex items-center justify-center text-slate-500 mb-3 md:mb-4 shadow-inner">
          <Trash2 :size="28" class="stroke-[1.5]" />
        </div>
        <h3 class="text-sm font-semibold text-slate-300 mb-1">Trash is empty</h3>
        <p class="text-xs text-slate-500 max-w-xs">
          Items deleted from CloudVault remain safe here for 30 days before permanent purging.
        </p>
      </div>

      <!-- Trash Items Table -->
      <div
        v-else
        class="bg-vault-900/60 border border-vault-800/80 rounded-2xl overflow-x-auto shadow-xl"
      >
        <table class="w-full text-left border-collapse">
          <thead class="bg-vault-900/90 border-b border-vault-800 text-[11px] font-semibold text-slate-400 select-none">
            <tr>
              <th class="px-3 sm:px-5 py-3">Name</th>
              <th class="px-4 py-3 hidden lg:table-cell">Original Location</th>
              <th class="px-4 py-3 hidden sm:table-cell">Size</th>
              <th class="px-4 py-3 hidden md:table-cell">Deleted Date</th>
              <th class="px-4 py-3 hidden sm:table-cell">Retention</th>
              <th class="px-3 sm:px-4 py-3 text-right">Actions</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-vault-850/50">
            <tr
              v-for="item in items"
              :key="item.id"
              class="hover:bg-vault-850/40 transition-colors"
            >
              <td class="px-3 sm:px-5 py-3">
                <div class="flex items-center gap-2.5 sm:gap-3 min-w-0">
                  <FolderOpen v-if="item.is_dir" :size="20" class="text-amber-400 shrink-0" />
                  <FileText v-else :size="20" class="text-slate-400 shrink-0" />
                  <div class="flex flex-col min-w-0 flex-1">
                    <span class="font-medium text-xs sm:text-sm text-slate-200 truncate max-w-[140px] sm:max-w-xs md:max-w-md" :title="item.name">
                      {{ item.name }}
                    </span>
                    <!-- Mobile sub-label: Size & Retention visible on small screens -->
                    <span class="text-[11px] text-slate-500 sm:hidden flex items-center gap-1.5 mt-0.5">
                      <span>{{ formatBytes(item.size_bytes) }}</span>
                      <span>•</span>
                      <span class="text-amber-400 font-medium">
                        {{ calculateDaysLeft(item.expires_at, item.deleted_at) }}d left
                      </span>
                    </span>
                  </div>
                </div>
              </td>

              <td class="px-4 py-3 text-xs text-slate-400 font-mono truncate max-w-xs hidden lg:table-cell" :title="item.original_path">
                {{ item.original_path }}
              </td>

              <td class="px-4 py-3 text-xs text-slate-400 whitespace-nowrap hidden sm:table-cell">
                {{ formatBytes(item.size_bytes) }}
              </td>

              <td class="px-4 py-3 text-xs text-slate-400 whitespace-nowrap hidden md:table-cell">
                {{ formatDate(item.deleted_at * 1000) }}
              </td>

              <td class="px-4 py-3 text-xs whitespace-nowrap hidden sm:table-cell">
                <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-amber-950/60 text-amber-300 border border-amber-800/40 text-[11px] font-medium">
                  <Clock :size="11" />
                  {{ calculateDaysLeft(item.expires_at, item.deleted_at) }}d left
                </span>
              </td>

              <td class="px-3 sm:px-4 py-3 text-right whitespace-nowrap">
                <div class="flex items-center justify-end gap-1 sm:gap-1.5">
                  <!-- Info icon left of Restore -->
                  <button
                    @click="itemInfo = item"
                    class="p-1.5 text-slate-400 hover:text-sky-400 hover:bg-vault-800 active:bg-vault-800 rounded-lg transition-colors"
                    title="File Information"
                  >
                    <Info :size="15" />
                  </button>

                  <button
                    @click="restore(item.id)"
                    class="px-2 sm:px-3 py-1.5 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-lg transition-colors text-xs font-medium flex items-center gap-1 sm:gap-1.5 shadow-sm"
                    title="Restore to original location"
                  >
                    <RotateCcw :size="13" class="text-primary-400" />
                    <span>Restore</span>
                  </button>

                  <button
                    @click="itemToDelete = item"
                    class="p-1.5 text-slate-400 hover:text-rose-400 hover:bg-vault-800 active:bg-vault-800 rounded-lg transition-colors"
                    title="Delete permanently"
                  >
                    <Trash2 :size="15" />
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </main>

    <!-- Trashed File Information Modal -->
    <Teleport to="body">
      <div
        v-if="itemInfo"
        class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/70 backdrop-blur-sm select-none"
        @click="itemInfo = null"
        @touchstart.self.prevent="itemInfo = null"
      >
        <div
          @click.stop
          class="w-full max-w-sm sm:max-w-md bg-vault-900 border border-vault-700/80 rounded-2xl shadow-2xl p-5 sm:p-6 text-slate-200 animate-in fade-in zoom-in-95 duration-150"
        >
          <!-- Header -->
          <div class="flex items-center justify-between mb-4 pb-3 border-b border-vault-800">
            <div class="flex items-center gap-2.5 min-w-0">
              <div class="p-2 rounded-xl bg-sky-500/15 text-sky-400 shrink-0">
                <Info :size="20" />
              </div>
              <div class="min-w-0">
                <h3 class="text-sm sm:text-base font-semibold text-white truncate">File Information</h3>
                <p class="text-[11px] text-slate-400">Trash Details</p>
              </div>
            </div>
            <button
              @click="itemInfo = null"
              class="p-1.5 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
            >
              <X :size="16" />
            </button>
          </div>

          <!-- File Name & Icon -->
          <div class="flex items-center gap-3 bg-vault-950 p-3 rounded-xl border border-vault-800 mb-4">
            <FolderOpen v-if="itemInfo.is_dir" :size="24" class="text-amber-400 shrink-0" />
            <FileText v-else :size="24" class="text-slate-400 shrink-0" />
            <div class="min-w-0 flex-1">
              <p class="font-medium text-xs sm:text-sm text-white break-all">{{ itemInfo.name }}</p>
              <p class="text-[11px] text-slate-500 capitalize">{{ itemInfo.is_dir ? 'Folder' : 'File' }}</p>
            </div>
          </div>

          <!-- Properties List -->
          <div class="space-y-2.5 text-xs">
            <div class="flex items-start justify-between gap-2 py-1 border-b border-vault-850/60">
              <span class="text-slate-400 shrink-0">Original Location</span>
              <span class="text-slate-200 font-mono text-[11px] text-right break-all max-w-[200px] sm:max-w-xs">
                {{ itemInfo.original_path }}
              </span>
            </div>

            <div class="flex items-center justify-between gap-2 py-1 border-b border-vault-850/60">
              <span class="text-slate-400">File Size</span>
              <span class="text-slate-200 font-medium">
                {{ formatBytes(itemInfo.size_bytes) }}
                <span class="text-slate-500 font-normal text-[11px]">({{ itemInfo.size_bytes.toLocaleString() }} bytes)</span>
              </span>
            </div>

            <div class="flex items-center justify-between gap-2 py-1 border-b border-vault-850/60">
              <span class="text-slate-400">Deleted On</span>
              <span class="text-slate-200 font-medium">
                {{ formatDate(itemInfo.deleted_at * 1000) }}
              </span>
            </div>

            <div class="flex items-center justify-between gap-2 py-1 border-b border-vault-850/60">
              <span class="text-slate-400">Auto-Purge In</span>
              <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-amber-950/60 text-amber-300 border border-amber-800/40 text-[11px] font-medium">
                <Clock :size="11" />
                {{ calculateDaysLeft(itemInfo.expires_at, itemInfo.deleted_at) }} days remaining
              </span>
            </div>

            <div class="flex items-center justify-between gap-2 py-1">
              <span class="text-slate-400">Trash ID</span>
              <span class="text-slate-500 font-mono text-[10px] truncate max-w-[180px]" :title="itemInfo.id">
                {{ itemInfo.id }}
              </span>
            </div>
          </div>

          <!-- Actions -->
          <div class="mt-5 pt-3 border-t border-vault-800 flex items-center justify-end gap-2">
            <button
              @click="restore(itemInfo.id); itemInfo = null"
              class="px-3 py-2 bg-vault-800 hover:bg-vault-700 active:bg-vault-700 text-slate-200 hover:text-white rounded-xl text-xs font-medium flex items-center gap-1.5 transition-colors shadow-sm"
            >
              <RotateCcw :size="13" class="text-primary-400" />
              <span>Restore</span>
            </button>
            <button
              @click="itemInfo = null"
              class="px-4 py-2 bg-primary-600 hover:bg-primary-500 text-white rounded-xl text-xs font-medium transition-colors shadow-sm"
            >
              Close
            </button>
          </div>
        </div>
      </div>
    </Teleport>

    <!-- Empty Trash Confirmation Modal -->
    <ConfirmModal
      v-if="showEmptyModal"
      title="Empty Entire Trash Bin"
      message="Are you sure you want to permanently delete all items in the trash bin? This action cannot be reversed."
      confirm-text="Empty Trash"
      danger
      @confirm="emptyTrash"
      @cancel="showEmptyModal = false"
    />

    <!-- Single Delete Confirmation Modal -->
    <ConfirmModal
      v-if="itemToDelete"
      title="Delete Permanently"
      :message="`Permanently delete '${itemToDelete.name}'? This file will be erased forever.`"
      confirm-text="Delete Forever"
      danger
      @confirm="deletePermanently(itemToDelete.id); itemToDelete = null"
      @cancel="itemToDelete = null"
    />
  </div>
</template>
