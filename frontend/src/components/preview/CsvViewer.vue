<script setup lang="ts">
import { errorMessage } from '@/utils'
import { ref, onMounted, computed } from 'vue'
import { api } from '../../api/client'
import type { FileItem } from '../../types'
import { FileSpreadsheet, Search, Download, X } from 'lucide-vue-next'

const props = defineProps<{
  item: FileItem
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const isLoading = ref(true)
const error = ref<string | null>(null)
const headers = ref<string[]>([])
const rows = ref<string[][]>([])
const filterQuery = ref('')

onMounted(async () => {
  try {
    const res = await api.getContent(props.item.path)
    parseCsv(res.content || '')
  } catch (err) {
    error.value = errorMessage(err, 'Failed to load CSV file')
  } finally {
    isLoading.value = false
  }
})

function parseCsv(text: string) {
  const lines = text.split(/\r?\n/).filter((l) => l.trim().length > 0)
  if (lines.length === 0) return

  // Detect delimiter: comma vs tab vs semicolon
  const firstLine = lines[0]
  let delimiter = ','
  if (firstLine.includes('\t')) delimiter = '\t'
  else if (firstLine.includes(';') && !firstLine.includes(',')) delimiter = ';'

  // Helper for simple quoted CSV parsing
  const parseLine = (line: string): string[] => {
    const pattern = new RegExp(
      '(\\s*' +
        (delimiter === '\t' ? '\\t' : delimiter) +
        '|\\r?\\n|\\r|^)' +
        '(?:"([^"]*(?:""[^"]*)*)"|([^"' +
        (delimiter === '\t' ? '\\t' : delimiter) +
        '\\r\\n]*))',
      'gi'
    )
    const row: string[] = []
    let match: RegExpExecArray | null = null
    while ((match = pattern.exec(line))) {
      let val = match[2] ? match[2].replace(/""/g, '"') : match[3]
      row.push(val !== undefined ? val.trim() : '')
    }
    return row.length > 0 ? row : line.split(delimiter).map((s) => s.trim())
  }

  headers.value = parseLine(lines[0])
  rows.value = lines.slice(1).map(parseLine)
}

const filteredRows = computed(() => {
  if (!filterQuery.value.trim()) return rows.value
  const q = filterQuery.value.toLowerCase()
  return rows.value.filter((row) => row.some((cell) => cell.toLowerCase().includes(q)))
})
</script>

<template>
  <div class="fixed inset-0 z-50 flex flex-col bg-vault-950/95 backdrop-blur-xl select-none">
    <!-- Top Bar -->
    <div class="h-14 sm:h-16 px-3 sm:px-6 flex items-center justify-between border-b border-vault-850/80 bg-vault-900/60 z-20 pt-[env(safe-area-inset-top)]">
      <div class="flex items-center gap-2 sm:gap-3 min-w-0">
        <FileSpreadsheet :size="18" class="text-teal-400 shrink-0" />
        <h3 class="text-xs sm:text-sm font-semibold text-white truncate max-w-[130px] sm:max-w-md" :title="item.name">
          {{ item.name }}
        </h3>
        <span class="text-[11px] sm:text-xs text-slate-500 font-mono hidden sm:inline">
          ({{ rows.length }} rows, {{ headers.length }} cols)
        </span>
      </div>

      <div class="flex items-center gap-2 sm:gap-3">
        <!-- Search filter -->
        <div class="relative w-36 sm:w-48 md:w-64">
          <Search :size="13" class="absolute left-2.5 top-1/2 -translate-y-1/2 text-slate-400" />
          <input
            v-model="filterQuery"
            type="text"
            placeholder="Filter table rows..."
            class="w-full bg-vault-950 border border-vault-800 rounded-lg pl-8 pr-3 py-1 text-xs text-slate-200 placeholder-slate-500 focus:outline-hidden focus:border-teal-500"
          />
        </div>

        <a
          :href="api.getRawUrl(item.path)"
          :download="item.name"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Download CSV"
        >
          <Download :size="18" />
        </a>

        <button
          @click="emit('close')"
          class="p-2 text-slate-400 hover:text-white rounded-lg hover:bg-vault-800 transition-colors"
          title="Close (Esc)"
        >
          <X :size="20" />
        </button>
      </div>
    </div>

    <!-- Table Stage -->
    <div class="flex-1 overflow-auto p-4 select-text">
      <div v-if="isLoading" class="text-slate-400 text-sm py-12 text-center">
        Loading spreadsheet...
      </div>
      <div v-else-if="error" class="text-rose-400 text-sm py-12 text-center">
        {{ error }}
      </div>
      <table v-else class="w-full text-left border-collapse border border-vault-800 text-xs">
        <thead class="bg-vault-900 sticky top-0 border-b border-vault-800 z-10">
          <tr>
            <th class="w-12 px-3 py-2 text-slate-500 font-mono border-r border-vault-800 text-center">#</th>
            <th
              v-for="(header, i) in headers"
              :key="i"
              class="px-4 py-2 font-semibold text-slate-200 border-r border-vault-800 whitespace-nowrap"
            >
              {{ header }}
            </th>
          </tr>
        </thead>
        <tbody class="divide-y divide-vault-850/60 font-mono">
          <tr
            v-for="(row, rIdx) in filteredRows"
            :key="rIdx"
            class="hover:bg-vault-900/60 transition-colors"
          >
            <td class="px-3 py-1.5 text-slate-500 text-center border-r border-vault-850/60 text-[10px]">
              {{ rIdx + 1 }}
            </td>
            <td
              v-for="(cell, cIdx) in headers"
              :key="cIdx"
              class="px-4 py-1.5 text-slate-300 border-r border-vault-850/60 whitespace-nowrap"
            >
              {{ row[cIdx] !== undefined ? row[cIdx] : '' }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
