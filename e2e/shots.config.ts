import { defineConfig } from '@playwright/test'
import { baseURL } from './lib/environment'

// The documentation's screenshots (docs/docs/**/img), taken from the
// installation the e2e suite runs against: `make docs.shots`. A picture is
// rewritten only when it no longer matches the page, past what a relative
// time or a counter changes; UPDATE=all rewrites every one taken.
export default defineConfig({
  testDir: './shots',
  testMatch: '**/*.shot.ts',
  globalSetup: './lib/setup.ts',
  outputDir: './results/shots',
  snapshotPathTemplate: '../docs/docs/{arg}{ext}',
  updateSnapshots: 'changed',
  fullyParallel: false,
  workers: 1,
  timeout: 10 * 60_000,
  expect: { timeout: 30_000, toHaveScreenshot: { maxDiffPixelRatio: 0.002 } },
  reporter: [['list']],
  use: {
    baseURL: baseURL(),
    channel: process.env.E2E_CHANNEL ?? 'chrome',
    headless: true,
    locale: 'en-US',
    timezoneId: 'UTC',
    colorScheme: 'light',
    viewport: { width: 1280, height: 800 },
    actionTimeout: 30_000,
    navigationTimeout: 30_000,
    trace: 'retain-on-failure',
  },
})
