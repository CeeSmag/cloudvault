import { defineStore } from 'pinia'
import { ref, onMounted, onUnmounted } from 'vue'

export const useLayoutStore = defineStore('layout', () => {
  const isMobileSidebarOpen = ref<boolean>(false)
  const isMobile = ref<boolean>(window.innerWidth < 768)

  function toggleMobileSidebar() {
    isMobileSidebarOpen.value = !isMobileSidebarOpen.value
  }

  function closeMobileSidebar() {
    isMobileSidebarOpen.value = false
  }

  function handleResize() {
    isMobile.value = window.innerWidth < 768
    if (!isMobile.value) {
      isMobileSidebarOpen.value = false
    }
  }

  onMounted(() => {
    window.addEventListener('resize', handleResize)
  })

  onUnmounted(() => {
    window.removeEventListener('resize', handleResize)
  })

  return {
    isMobileSidebarOpen,
    isMobile,
    toggleMobileSidebar,
    closeMobileSidebar
  }
})
