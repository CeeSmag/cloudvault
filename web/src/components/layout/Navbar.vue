<script setup lang="ts">
import { ref, computed, watch, nextTick, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { useFileStore } from '../../stores/files'
import { useAuthStore } from '../../stores/auth'
import { useUploadStore } from '../../stores/upload'
import { useLayoutStore } from '../../stores/layout'
import type { SortKey, SortOrder } from '../../types'
import {
  FolderPlus,
  FilePlus,
  Upload,
  RefreshCw,
  LayoutGrid,
  List,
  Search,
  X,
  LogOut,
  ChevronRight,
  Home,
  Menu,
  MoreVertical,
  ChevronLeft,
  ArrowUpDown,
  Check
} from 'lucide-vue-next'

const fileStore = useFileStore()
const authStore = useAuthStore()
const uploadStore = useUploadStore()
const layoutStore = useLayoutStore()
const router = useRouter()

// Keep the current folder visible when the path is longer than the space.
const crumbsEl = ref<HTMLElement | null>(null)
watch(
  () => fileStore.currentPath,
  async () => {
    await nextTick()
    if (crumbsEl.value) crumbsEl.value.scrollLeft = crumbsEl.value.scrollWidth
  },
  { immediate: true }
)

const searchInput = ref<string>(fileStore.searchQuery)
watch(
  () => fileStore.searchQuery,
  (val) => {
    if (val !== searchInput.value) searchInput.value = val
  }
)
const isMobileSearchOpen = ref<boolean>(false)
const mobileSearchEl = ref<HTMLInputElement | null>(null)
const isMobileMenuOpen = ref<boolean>(false)
const isDesktopSortOpen = ref<boolean>(false)
const isSortModalOpen = ref<boolean>(false)
const fileInputRef = ref<HTMLInputElement | null>(null)
const folderInputRef = ref<HTMLInputElement | null>(null)

const sortOptions: { label: string; key: SortKey; order: SortOrder }[] = [
  { label: 'Upload Date (Newest first)', key: 'created_at', order: 'desc' },
  { label: 'Upload Date (Oldest first)', key: 'created_at', order: 'asc' },
  { label: 'Name (A to Z)', key: 'name', order: 'asc' },
  { label: 'Name (Z to A)', key: 'name', order: 'desc' },
  { label: 'Modified Date (Newest first)', key: 'modified_at', order: 'desc' },
  { label: 'Modified Date (Oldest first)', key: 'modified_at', order: 'asc' },
  { label: 'File Size (Largest first)', key: 'size', order: 'desc' },
  { label: 'File Size (Smallest first)', key: 'size', order: 'asc' },
  { label: 'Type (A to Z)', key: 'type', order: 'asc' },
  { label: 'Type (Z to A)', key: 'type', order: 'desc' }
]

const currentSortLabel = computed(() => {
  const k = fileStore.sortKey
  const o = fileStore.sortOrder
  if (k === 'created_at') return o === 'desc' ? 'Uploaded (Newest)' : 'Uploaded (Oldest)'
  if (k === 'modified_at') return o === 'desc' ? 'Modified (Newest)' : 'Modified (Oldest)'
  if (k === 'size') return o === 'desc' ? 'Size (Largest)' : 'Size (Smallest)'
  if (k === 'name') return o === 'asc' ? 'Name (A-Z)' : 'Name (Z-A)'
  if (k === 'type') return o === 'asc' ? 'Type (A-Z)' : 'Type (Z-A)'
  return 'Sort'
})

function applySort(key: SortKey, order: SortOrder) {
  fileStore.setSort(key, order)
  isDesktopSortOpen.value = false
  isSortModalOpen.value = false
}

const emit = defineEmits<{
  (e: 'new-folder'): void
  (e: 'new-file'): void
}>()

// Each search walks the folder tree on the server, so the keystrokes are
// let settle first: typing "report" now sends one search instead of six.
const SEARCH_DEBOUNCE_MS = 250
let searchTimer: ReturnType<typeof setTimeout> | null = null

function onSearch() {
  fileStore.searchQuery = searchInput.value
  const q = searchInput.value
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    fileStore.performServerSearch(q)
  }, SEARCH_DEBOUNCE_MS)
}

function clearSearch() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  searchInput.value = ''
  fileStore.searchQuery = ''
  fileStore.performServerSearch('')
  isMobileSearchOpen.value = false
}

onUnmounted(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

// Safari ignores `autofocus` on an element inserted later, so the field is
// focused by hand when the phone search bar opens.
async function openMobileSearch() {
  isMobileSearchOpen.value = true
  await nextTick()
  mobileSearchEl.value?.focus()
}

function triggerFileUpload() {
  isMobileMenuOpen.value = false
  fileInputRef.value?.click()
}

function triggerFolderUpload() {
  isMobileMenuOpen.value = false
  folderInputRef.value?.click()
}

function handleFileInput(e: Event) {
  const target = e.target as HTMLInputElement
  if (target.files && target.files.length > 0) {
    uploadStore.enqueueFiles(Array.from(target.files), fileStore.currentPath)
    target.value = ''
  }
}

async function handleLogout() {
  isMobileMenuOpen.value = false
  await authStore.logout()
  router.push('/login')
}

function navigateUp() {
  if (fileStore.currentPath === '/' || fileStore.currentPath === '') return
  const parts = fileStore.currentPath.split('/').filter(Boolean)
  parts.pop()
  const parent = '/' + parts.join('/')
  fileStore.loadPath(parent)
}
</script>

<template>
  <header class="h-14 md:h-16 border-b border-vault-800 bg-vault-900/90 backdrop-blur-md px-3 md:px-5 flex items-center justify-between gap-2 md:gap-4 sticky top-0 z-30 select-none pt-[env(safe-area-inset-top)]">
    <!-- Hidden file inputs -->
    <input
      ref="fileInputRef"
      type="file"
      multiple
      class="hidden"
      @change="handleFileInput"
    />
    <input
      ref="folderInputRef"
      type="file"
      webkitdirectory
      class="hidden"
      @change="handleFileInput"
    />

    <!-- Mobile Full-Width Search Overlay -->
    <div
      v-if="isMobileSearchOpen"
      class="absolute inset-x-0 inset-y-0 bg-vault-900 z-40 px-3 flex items-center gap-2 md:hidden pt-[env(safe-area-inset-top)]"
    >
      <Search :size="16" class="text-slate-400 shrink-0" />
      <input
        ref="mobileSearchEl"
        v-model="searchInput"
        @input="onSearch"
        @keydown.esc="clearSearch"
        type="search"
        enterkeyhint="search"
        aria-label="Search files"
        placeholder="Search files in vault…"
        class="flex-1 min-w-0 bg-vault-950 border border-vault-700 rounded-lg px-3 py-2 text-base text-slate-100 placeholder-slate-500 focus:outline-hidden focus:border-primary-500"
      />
      <button
        @click="clearSearch"
        aria-label="Close search"
        class="p-2 text-slate-400 hover:text-white rounded-lg"
      >
        <X :size="18" />
      </button>
    </div>

    <!-- Left: Hamburger (Mobile) + Breadcrumbs -->
    <div class="flex items-center gap-1.5 md:gap-2 min-w-0 flex-1">
      <!-- Hamburger Menu Button on Mobile -->
      <button
        @click="layoutStore.toggleMobileSidebar"
        class="p-2 md:hidden text-slate-300 hover:text-white hover:bg-vault-800 rounded-lg transition-colors shrink-0"
        title="Open navigation menu"
        aria-label="Open navigation menu"
      >
        <Menu :size="20" />
      </button>

      <!-- Up Directory Button on Mobile if not root -->
      <button
        v-if="fileStore.currentPath !== '/' && fileStore.currentPath !== ''"
        @click="navigateUp"
        class="p-2 md:hidden text-slate-400 hover:text-white rounded-md shrink-0"
        title="Go up one folder"
        aria-label="Go up one folder"
      >
        <ChevronLeft :size="18" />
      </button>

      <!-- Breadcrumbs Path -->
      <nav ref="crumbsEl" aria-label="Folder path" class="flex items-center min-w-32 text-xs md:text-sm font-medium text-slate-300 overflow-x-auto no-scrollbar py-1">
        <template v-for="(crumb, idx) in fileStore.breadcrumbs" :key="crumb.path">
          <button
            @click="fileStore.loadPath(crumb.path)"
            class="flex items-center gap-1 px-1.5 md:px-2 py-1 rounded-md hover:bg-vault-800 hover:text-white transition-colors shrink-0"
            :class="{ 'text-primary-400 font-semibold': idx === fileStore.breadcrumbs.length - 1 }"
            :aria-current="idx === fileStore.breadcrumbs.length - 1 ? 'location' : undefined"
          >
            <Home v-if="idx === 0" :size="15" class="text-primary-400 shrink-0" aria-hidden="true" />
            <span class="max-w-[120px] md:max-w-none truncate">{{ crumb.name }}</span>
          </button>
          <ChevronRight
            v-if="idx < fileStore.breadcrumbs.length - 1"
            :size="13"
            class="text-slate-500 shrink-0 mx-0.5"
            aria-hidden="true"
          />
        </template>
      </nav>
    </div>

    <!-- Center: Desktop Search Input -->
    <div class="hidden md:block relative w-40 lg:w-48 xl:w-60 2xl:w-80 shrink">
      <Search :size="16" class="absolute left-3 top-1/2 -translate-y-1/2 text-slate-400 pointer-events-none" />
      <input
        v-model="searchInput"
        @input="onSearch"
        @keydown.esc="clearSearch"
        type="search"
        aria-label="Search files"
        placeholder="Search files…"
        class="w-full bg-vault-950/80 border border-vault-700/80 rounded-lg pl-9 pr-8 py-1.5 text-xs md:text-sm text-slate-200 placeholder-slate-500 focus:outline-hidden focus:border-primary-500 focus:ring-1 focus:ring-primary-500 transition-all"
      />
      <button
        v-if="searchInput"
        @click="clearSearch"
        aria-label="Clear search"
        class="absolute right-1.5 top-1/2 -translate-y-1/2 p-1 text-slate-400 hover:text-slate-200"
      >
        <X :size="14" />
      </button>
    </div>

    <!-- Right: Actions Toolbar -->
    <div class="flex items-center gap-1 md:gap-1.5 shrink-0">
      <!-- Mobile Search Icon Button -->
      <button
        @click="openMobileSearch"
        class="p-2 md:hidden text-slate-300 hover:text-white hover:bg-vault-800 rounded-lg transition-colors"
        title="Search"
        aria-label="Search"
      >
        <Search :size="18" />
      </button>

      <!-- Desktop Action Buttons -->
      <div class="hidden md:flex items-center gap-1.5">
        <button
          @click="emit('new-folder')"
          title="Create Folder"
          class="p-2 text-slate-300 hover:text-white hover:bg-vault-800 rounded-lg transition-colors flex items-center gap-1.5 text-xs font-medium"
        >
          <FolderPlus :size="18" class="text-primary-400" />
          <span class="hidden lg:inline">New Folder</span>
        </button>

        <button
          @click="emit('new-file')"
          title="Create Text File"
          class="p-2 text-slate-300 hover:text-white hover:bg-vault-800 rounded-lg transition-colors flex items-center gap-1.5 text-xs font-medium"
        >
          <FilePlus :size="18" class="text-sky-400" />
          <span class="hidden lg:inline">New File</span>
        </button>
      </div>

      <!-- Upload Button (Always Visible) -->
      <button
        @click="triggerFileUpload"
        title="Upload Files"
        aria-label="Upload Files"
        class="px-2.5 md:px-3 py-1.5 bg-primary-600 hover:bg-primary-500 active:bg-primary-700 text-white rounded-lg transition-colors flex items-center gap-1.5 text-xs font-medium shadow-md shadow-primary-900/30"
      >
        <Upload :size="15" />
        <span class="hidden sm:inline">Upload</span>
      </button>

      <!-- Desktop View Switcher, Sort & Refresh -->
      <div class="hidden md:flex items-center gap-1.5">
        <div class="h-5 w-px bg-vault-800 mx-1"></div>

        <!-- Desktop Sort Menu -->
        <div class="relative">
          <button
            @click="isDesktopSortOpen = !isDesktopSortOpen"
            :aria-expanded="isDesktopSortOpen"
            aria-haspopup="menu"
            :aria-label="`Sort files: ${currentSortLabel}`"
            class="px-2.5 py-1.5 bg-vault-950/70 hover:bg-vault-800 border border-vault-800 rounded-lg text-xs font-medium text-slate-300 hover:text-white flex items-center gap-1.5 transition-colors"
            title="Sort files"
          >
            <ArrowUpDown :size="14" class="text-primary-400" />
            <span class="max-w-[130px] truncate">{{ currentSortLabel }}</span>
          </button>

          <!-- Desktop Backdrop -->
          <div
            v-if="isDesktopSortOpen"
            class="fixed inset-0 z-40"
            @click="isDesktopSortOpen = false"
          />

          <!-- Desktop Dropdown -->
          <div
            v-if="isDesktopSortOpen"
            class="absolute right-0 mt-1.5 w-56 bg-vault-900 border border-vault-700/80 rounded-xl shadow-2xl p-1 text-xs text-slate-200 select-none z-50 animate-in fade-in zoom-in-95 duration-100 divide-y divide-vault-800/60"
          >
            <div class="px-2.5 py-1.5 text-[10px] font-semibold uppercase tracking-wider text-slate-400">
              Sort By
            </div>
            <div class="py-1">
              <button
                v-for="opt in sortOptions"
                :key="`desktop-${opt.key}-${opt.order}`"
                @click="applySort(opt.key, opt.order)"
                class="w-full flex items-center justify-between px-2.5 py-1.5 rounded-lg hover:bg-vault-800 text-left transition-colors"
                :class="fileStore.sortKey === opt.key && fileStore.sortOrder === opt.order ? 'text-primary-400 font-semibold bg-vault-850' : 'text-slate-300'"
              >
                <span>{{ opt.label }}</span>
                <Check
                  v-if="fileStore.sortKey === opt.key && fileStore.sortOrder === opt.order"
                  :size="14"
                  class="text-primary-400 shrink-0 ml-1.5"
                />
              </button>
            </div>
          </div>
        </div>

        <div class="flex items-center bg-vault-950/70 p-0.5 rounded-lg border border-vault-800">
          <button
            @click="fileStore.setViewMode('list')"
            :class="fileStore.viewMode === 'list' ? 'bg-vault-800 text-white' : 'text-slate-400 hover:text-slate-200'"
            class="p-1.5 rounded-md transition-colors"
            title="List view"
            aria-label="List view"
            :aria-pressed="fileStore.viewMode === 'list'"
          >
            <List :size="16" />
          </button>
          <button
            @click="fileStore.setViewMode('grid')"
            :class="fileStore.viewMode === 'grid' ? 'bg-vault-800 text-white' : 'text-slate-400 hover:text-slate-200'"
            class="p-1.5 rounded-md transition-colors"
            title="Grid view"
            aria-label="Grid view"
            :aria-pressed="fileStore.viewMode === 'grid'"
          >
            <LayoutGrid :size="16" />
          </button>
        </div>

        <button
          @click="fileStore.refresh()"
          :class="{ 'animate-spin': fileStore.isLoading }"
          title="Refresh folder"
          aria-label="Refresh folder"
          class="p-2 text-slate-400 hover:text-white hover:bg-vault-800 rounded-lg transition-colors"
        >
          <RefreshCw :size="16" />
        </button>

        <div class="h-5 w-px bg-vault-800 mx-1"></div>

        <button
          @click="handleLogout"
          title="Lock & sign out"
          aria-label="Lock and sign out"
          class="p-2 text-slate-400 hover:text-rose-400 hover:bg-vault-800 rounded-lg transition-colors"
        >
          <LogOut :size="16" />
        </button>
      </div>

      <!-- Mobile More Actions Dropdown Menu -->
      <div class="relative md:hidden">
        <button
          @click="isMobileMenuOpen = !isMobileMenuOpen"
          class="p-2 text-slate-300 hover:text-white hover:bg-vault-800 active:bg-vault-800 rounded-lg transition-colors"
          title="More options"
          aria-label="More options"
          :aria-expanded="isMobileMenuOpen"
          aria-haspopup="menu"
        >
          <MoreVertical :size="18" />
        </button>

        <!-- Dropdown Modal / Popup on Mobile (Teleported to body to cover full viewport) -->
        <Teleport to="body">
          <transition
            enter-active-class="transition-opacity ease-out duration-150"
            enter-from-class="opacity-0"
            enter-to-class="opacity-100"
            leave-active-class="transition-opacity ease-in duration-100"
            leave-from-class="opacity-100"
            leave-to-class="opacity-0"
          >
            <div
              v-if="isMobileMenuOpen"
              class="fixed inset-0 z-50 bg-black/60 backdrop-blur-xs md:hidden"
              @click="isMobileMenuOpen = false"
              @touchstart.self.prevent="isMobileMenuOpen = false"
              @touchmove.self.prevent
              @keydown.esc="isMobileMenuOpen = false"
            >
              <div
                class="absolute top-[calc(env(safe-area-inset-top)+3.75rem)] right-3 w-56 bg-vault-900 border border-vault-700/80 rounded-2xl shadow-2xl p-1.5 text-xs text-slate-200 select-none divide-y divide-vault-800/80 animate-in fade-in zoom-in-95 duration-150"
                @click.stop
              >
                <div class="py-1">
                  <button
                    @click="emit('new-folder'); isMobileMenuOpen = false"
                    class="w-full flex items-center gap-2.5 px-3 py-2.5 hover:bg-vault-800 active:bg-vault-800 rounded-xl transition-colors text-left"
                  >
                    <FolderPlus :size="16" class="text-primary-400" />
                    <span>New Folder</span>
                  </button>
                  <button
                    @click="emit('new-file'); isMobileMenuOpen = false"
                    class="w-full flex items-center gap-2.5 px-3 py-2.5 hover:bg-vault-800 active:bg-vault-800 rounded-xl transition-colors text-left"
                  >
                    <FilePlus :size="16" class="text-sky-400" />
                    <span>New File</span>
                  </button>
                  <button
                    @click="triggerFolderUpload"
                    class="w-full flex items-center gap-2.5 px-3 py-2.5 hover:bg-vault-800 active:bg-vault-800 rounded-xl transition-colors text-left"
                  >
                    <Upload :size="16" class="text-emerald-400" />
                    <span>Upload Folder</span>
                  </button>
                </div>

                <div class="py-1">
                  <button
                    @click="isMobileMenuOpen = false; isSortModalOpen = true"
                    class="w-full flex items-center justify-between px-3 py-2.5 hover:bg-vault-800 active:bg-vault-800 rounded-xl transition-colors text-left"
                  >
                    <div class="flex items-center gap-2.5">
                      <ArrowUpDown :size="16" class="text-primary-400" />
                      <span>Sort By</span>
                    </div>
                    <span class="text-[11px] text-slate-400 truncate max-w-[90px]">{{ currentSortLabel }}</span>
                  </button>
                  <button
                    @click="fileStore.setViewMode(fileStore.viewMode === 'list' ? 'grid' : 'list'); isMobileMenuOpen = false"
                    class="w-full flex items-center justify-between px-3 py-2.5 hover:bg-vault-800 active:bg-vault-800 rounded-xl transition-colors text-left"
                  >
                    <div class="flex items-center gap-2.5">
                      <LayoutGrid v-if="fileStore.viewMode === 'list'" :size="16" class="text-slate-400" />
                      <List v-else :size="16" class="text-slate-400" />
                      <span>Switch View Mode</span>
                    </div>
                    <span class="text-[11px] text-slate-500 uppercase">{{ fileStore.viewMode === 'list' ? 'Grid' : 'List' }}</span>
                  </button>
                  <button
                    @click="fileStore.refresh(); isMobileMenuOpen = false"
                    class="w-full flex items-center gap-2.5 px-3 py-2.5 hover:bg-vault-800 active:bg-vault-800 rounded-xl transition-colors text-left"
                  >
                    <RefreshCw :size="16" class="text-slate-400" />
                    <span>Refresh Directory</span>
                  </button>
                </div>

                <div class="py-1">
                  <button
                    @click="handleLogout"
                    class="w-full flex items-center gap-2.5 px-3 py-2.5 hover:bg-rose-950/60 active:bg-rose-950/80 text-rose-300 rounded-xl transition-colors text-left"
                  >
                    <LogOut :size="16" class="text-rose-400" />
                    <span>Lock & Logout</span>
                  </button>
                </div>
              </div>
            </div>
          </transition>
        </Teleport>

        <!-- Mobile Sort Modal (Teleported to body) -->
        <Teleport to="body">
          <transition
            enter-active-class="transition-opacity ease-out duration-150"
            enter-from-class="opacity-0"
            enter-to-class="opacity-100"
            leave-active-class="transition-opacity ease-in duration-100"
            leave-from-class="opacity-100"
            leave-to-class="opacity-0"
          >
            <div
              v-if="isSortModalOpen"
              class="fixed inset-0 z-50 bg-black/60 backdrop-blur-xs flex items-end sm:items-center justify-center p-0 sm:p-4"
              @click="isSortModalOpen = false"
              @touchstart.self.prevent="isSortModalOpen = false"
              @touchmove.self.prevent
            >
              <div
                class="w-full sm:max-w-sm bg-vault-900 border border-vault-700/80 rounded-t-3xl sm:rounded-2xl shadow-2xl p-4 sm:p-5 text-xs text-slate-200 select-none pb-[calc(env(safe-area-inset-bottom)+1.25rem)] sm:pb-5 animate-in fade-in slide-in-from-bottom duration-200 max-h-[85vh] overflow-y-auto"
                @click.stop
              >
                <div class="flex items-center justify-between pb-3 mb-2 border-b border-vault-800">
                  <div class="flex items-center gap-2">
                    <ArrowUpDown :size="18" class="text-primary-400" />
                    <h3 class="text-sm font-semibold text-white">Sort By</h3>
                  </div>
                  <button
                    @click="isSortModalOpen = false"
                    class="p-1 text-slate-400 hover:text-white rounded-lg"
                    title="Close"
                  >
                    <X :size="18" />
                  </button>
                </div>

                <div class="space-y-1">
                  <button
                    v-for="opt in sortOptions"
                    :key="`mobile-${opt.key}-${opt.order}`"
                    @click="applySort(opt.key, opt.order)"
                    class="w-full flex items-center justify-between px-3.5 py-3 rounded-xl transition-colors text-left"
                    :class="fileStore.sortKey === opt.key && fileStore.sortOrder === opt.order ? 'bg-primary-950/80 border border-primary-800/80 text-primary-200 font-semibold shadow-xs' : 'hover:bg-vault-800 active:bg-vault-800 text-slate-300'"
                  >
                    <span class="text-xs sm:text-sm">{{ opt.label }}</span>
                    <Check
                      v-if="fileStore.sortKey === opt.key && fileStore.sortOrder === opt.order"
                      :size="16"
                      class="text-primary-400 shrink-0 ml-2"
                    />
                  </button>
                </div>
              </div>
            </div>
          </transition>
        </Teleport>
      </div>
    </div>
  </header>
</template>
