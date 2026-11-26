import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig } from '@playwright/test'
import { baseURL } from './lib/environment'

const groupsPath = resolve(dirname(fileURLToPath(import.meta.url)), '../scripts/test/groups.json')
const knownGroups = Object.keys(JSON.parse(readFileSync(groupsPath, 'utf8')) as Record<string, unknown>)

const tier = process.env.TIER ?? 'standard'
if (!['standard', 'extended', 'extended-only'].includes(tier)) {
  throw new Error(`unknown TIER=${tier}; expected standard, extended, or extended-only`)
}

const rawGroup = (process.env.GROUP ?? '').trim()
const selectedGroups =
  !rawGroup || rawGroup === 'all'
    ? []
    : rawGroup
        .split(',')
        .map((g) => g.trim())
        .filter(Boolean)

for (const g of selectedGroups) {
  if (!knownGroups.includes(g)) {
    throw new Error(`unknown GROUP=${g}; expected one of: ${knownGroups.join(', ')}`)
  }
}

const groupPattern = selectedGroups.length ? `@(?:${selectedGroups.join('|')})\\b` : ''
const grep =
  tier === 'extended-only'
    ? new RegExp(groupPattern ? `(?=.*${groupPattern})(?=.*@extended\\b)` : '@extended\\b')
    : groupPattern
      ? new RegExp(groupPattern)
      : undefined
const grepInvert = tier === 'standard' ? /@extended\b/ : undefined

// The specs share one installation and change its settings and plugins, so
// they run one at a time. Every test carries one subsystem tag from
// scripts/test/groups.json; slower or extra-infrastructure specs also carry
// @extended (plus @services, @multi-worker, @canvas, @zitadel, @chaos, or @internet).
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
  grep,
  grepInvert,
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
