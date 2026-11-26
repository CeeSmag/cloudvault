/** @type {import('@stryker-mutator/api/core').PartialStrykerOptions} */
export default {
  packageManager: 'npm',
  testRunner: 'vitest',
  vitest: {
    configFile: 'vitest.stryker.config.ts'
  },
  mutate: [
    'src/utils/**/*.ts',
    'src/stores/auth.ts',
    'src/stores/layout.ts',
    'src/stores/system.ts',
    'src/stores/toast.ts',
    '!src/**/*.test.ts',
    '!src/test/**'
  ],
  reporters: ['progress', 'clear-text', 'html', 'json'],
  htmlReporter: {
    fileName: 'reports/mutation/index.html'
  },
  jsonReporter: {
    fileName: 'reports/mutation/mutation.json'
  },
  thresholds: {
    high: 80,
    low: 65,
    break: 55
  },
  concurrency: 4,
  timeoutMS: 15000,
  ignoreStatic: true
}
