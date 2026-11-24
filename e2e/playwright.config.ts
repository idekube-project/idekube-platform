import { defineConfig } from '@playwright/test'
import { baseURL } from './lib/environment'

// The specs share one installation and change its settings and plugins, so
// they run one at a time.
export default defineConfig({
  testDir: './specs',
  // The accounts of accounts.yaml, for the specs that sign in as one of them.
  globalSetup: './lib/setup.ts',
  outputDir: './results',
  fullyParallel: false,
  workers: 1,
  timeout: 15 * 60_000,
  expect: { timeout: 30_000 },
  reporter: [['list'], ['html', { outputFolder: 'report', open: 'never' }]],
  // Specs that need more than one installation of their own are tagged and
  // left out unless asked for: @canvas needs `make minikube.canvas`, @workers
  // a second worker, @failures kills pods and containers through minikube.
  grepInvert: process.env.E2E_ALL ? undefined : /@canvas|@workers|@failures/,
  use: {
    baseURL: baseURL(),
    channel: process.env.E2E_CHANNEL ?? 'chrome',
    headless: true,
    locale: 'en-US',
    viewport: { width: 1440, height: 1000 },
    // A step that waits longer is stuck: fail it while the cause shows.
    actionTimeout: 30_000,
    navigationTimeout: 30_000,
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
})
