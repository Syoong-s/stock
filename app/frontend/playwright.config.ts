import { defineConfig } from '@playwright/test'

const reuse = process.env.GUANWEI_REUSE === '1'

// The integration suite drives the desktop components and Go bridge using
// simulated network providers. Never point this runner at the native profile.
export default defineConfig({
  testDir: './tests',
  timeout: 120_000,
  workers: 1,
  reporter: 'list',
  use: {
    baseURL: 'http://127.0.0.1:5173',
    viewport: { width: 1280, height: 836 },
    colorScheme: 'light',
    reducedMotion: 'reduce',
    launchOptions: { executablePath: process.env.CHROME || undefined },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
  webServer: [
    {
      command: 'go run ./cmd/preview',
      cwd: '..',
      timeout: 180000,
      gracefulShutdown: { signal: 'SIGTERM', timeout: 5000 },
      ...(reuse ? { port: 38192, reuseExistingServer: true } : { wait: { stdout: /Guanwei preview ready/ } }),
    },
    {
      command: 'npm run dev',
      ...(reuse
        ? { url: 'http://127.0.0.1:5173', reuseExistingServer: true }
        : { wait: { stdout: /ready in/ } }),
    },
  ],
})
