import { defineConfig, mergeConfig } from 'vitest/config'
import viteConfig from './vite.config'

export default mergeConfig(viteConfig, defineConfig({
  test: {
    environment: 'jsdom',
    include: [
      'src/utils/**/*.test.ts',
      'src/stores/**/*.test.ts',
      'src/api/**/*.test.ts'
    ],
    restoreMocks: true
  }
}))
