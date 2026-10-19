import { defineConfig, devices } from '@playwright/test'

/**
 * Browser tests for the web app, run against the real `./cloudvault` binary
 * (so the embedded production bundle is what is tested, not a dev server).
 *
 * `e2e/serve.sh` starts a throwaway server with its own temporary HOME and
 * storage; the real installation, config and service are never touched.
 *
 * Run them with `npm run test:e2e` after `scripts/build.sh`. The unit tests
 * (`npm test`) need no browsers and stay the default.
 */
const port = Number(process.env.CLOUDVAULT_E2E_PORT || 8799)

export default defineConfig({
  testDir: './e2e',
  // Every test signs in and changes files on the shared server.
  workers: 1,
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  timeout: 30_000,
  expect: { timeout: 7_000 },
  reporter: process.env.CI ? [['github'], ['list']] : [['list']],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure'
  },
  projects: [
    // A PC with a mouse and a keyboard.
    {
      name: 'pc',
      use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 } }
    },
    // An Android phone: touch, no hover, phone-sized viewport.
    {
      name: 'android',
      use: { ...devices['Pixel 7'] }
    },
    // An iPhone-sized screen with touch. It runs on Chromium because
    // Playwright's WebKit build needs system libraries Arch/CachyOS does not
    // ship (libicu74, libenchant-2-2, libflite1, libmanette-0.2-0). Install
    // those and set CLOUDVAULT_E2E_WEBKIT=1 to also run the real Safari
    // engine, which is worth doing before a release.
    {
      name: 'iphone',
      use: { ...devices['iPhone 14'], defaultBrowserType: 'chromium' }
    },
    ...(process.env.CLOUDVAULT_E2E_WEBKIT
      ? [{ name: 'iphone-webkit', use: { ...devices['iPhone 14'] } }]
      : [])
  ],
  webServer: {
    command: 'bash e2e/serve.sh',
    url: `http://127.0.0.1:${port}/api/ping`,
    reuseExistingServer: false,
    timeout: 30_000,
    // Stop the server with SIGTERM so e2e/serve.sh can remove its temporary home.
    gracefulShutdown: { signal: 'SIGTERM', timeout: 5_000 },
    stdout: 'pipe',
    stderr: 'pipe'
  }
})
