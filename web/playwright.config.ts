import { defineConfig } from '@playwright/test'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const port = process.env.TEST_PORT || '18745'
const baseURL = 'http://127.0.0.1:' + port
export default defineConfig({
  testDir: 'tests',
  testMatch: '**/*.spec.ts',
  workers: 1,
  timeout: 30000,
  use: {
    baseURL,
    trace: 'retain-on-failure',
    launchOptions: { executablePath: process.env.CHROMIUM_PATH },
  },
  webServer: {
    command: '../bin/ruuvi',
    url: baseURL + '/healthz',
    env: {
      RUUVIDASH_ADDR: '127.0.0.1:' + port,
      RUUVIDASH_DATABASE_PATH: join(mkdtempSync(join(tmpdir(), 'ruuvi-e2e-')), 'db.sqlite'),
      RUUVIDASH_GATEWAY: '',
      RUUVIDASH_GATEWAY_AUTHORIZATION: '',
      RUUVIDASH_ACCEL_UNIT: 'g',
      RUUVIDASH_RECORD_INTERVAL_SECONDS: '0',
      RUUVIDASH_PASSWORD: 'test ä☀',
      OPENAI_API_KEY: '',
    },
    gracefulShutdown: { signal: 'SIGTERM', timeout: 3000 },
  },
})
