import { defineConfig, devices } from '@playwright/test'

export default defineConfig({
  testDir: 'tests',
  use: { baseURL: 'http://localhost:4318' },
  projects: [
    {
      name: 'chromium',
      // The default headless shell draws WebGL on the CPU at a few frames per second. Use the GPU on a Mac.
      use: { ...devices['Desktop Chrome'], channel: 'chromium', launchOptions: { args: process.platform === 'darwin' ? ['--use-angle=metal'] : [] } },
    },
    { name: 'webkit', use: devices['Desktop Safari'] },
  ],
  // The production build, not the dev server: what gets deployed is what gets tested.
  webServer: { command: 'bun run build && bunx vite preview --port 4318 --strictPort', url: 'http://localhost:4318' },
})
