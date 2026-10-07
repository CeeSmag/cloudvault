import { defineStore } from 'pinia'
import { ref } from 'vue'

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

  // Stores live for the whole app; component lifecycle hooks never run here,
  // so the listener is registered directly (it previously never was, and
  // isMobile stayed at its page-load value after resizing or rotating).
  window.addEventListener('resize', handleResize)

  return {
    isMobileSidebarOpen,
    isMobile,
    toggleMobileSidebar,
    closeMobileSidebar
  }
})
