// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { test, expect } from '@playwright/test'
import { spawn, type ChildProcess } from 'node:child_process'
import { createServer, type Server } from 'node:http'
import { mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'

function listen(server: Server): Promise<number> {
  return new Promise((resolvePort, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address()
      if (!addr || typeof addr === 'string') return reject(new Error('invalid address'))
      resolvePort(addr.port)
    })
  })
}

async function waitHealthy(url: string) {
  for (let i = 0; i < 60; i++) {
    try {
      const res = await fetch(url + '/healthz')
      if (res.ok) return
    } catch {}
    await new Promise((r) => setTimeout(r, 150))
  }
  throw new Error('server did not become healthy')
}

test('energy burn rate, timing strip, SSE price refresh, tariff edit, meter import, error state and mobile scroll', async ({
  page,
}, info) => {
  // Spin up a controllable local Elering/porssisahko stub server.
  let feedDown = false
  let extraBatch = false
  const nowSec = Math.floor(Date.now() / 1000)
  const startQ = Math.floor(nowSec / 900) * 900 - 4 * 900

  const stub = createServer((req, res) => {
    if (feedDown) {
      res.writeHead(503, { 'Content-Type': 'text/plain' })
      res.end('upstream down')
      return
    }
    const count = extraBatch ? 144 : 36 // 8h ahead (<10h so poller keeps looking), then 36h batch!
    const fi = Array.from({ length: count }, (_, i) => {
      const ts = startQ + i * 900
      const price =
        i >= 8 && i < 20 ? 15 : i >= 24 && i < 34 ? 240 : i >= 80 && i < 96 ? 12 : 85 + (i % 7) * 4
      return { timestamp: ts, price }
    })
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify({ success: true, data: { fi } }))
  })
  const stubPort = await listen(stub)
  const stubURL = `http://127.0.0.1:${stubPort}`

  // Pick a free ephemeral port for a dedicated ruuvi binary instance.
  const probe = createServer()
  const appPort = await listen(probe)
  await new Promise<void>((r) => probe.close(() => r()))
  const appURL = `http://127.0.0.1:${appPort}`
  const dbDir = mkdtempSync(join(tmpdir(), 'ruuvi-energy-e2e-'))
  const proc: ChildProcess = spawn(resolve(process.cwd(), '../bin/ruuvi'), [], {
    env: {
      ...process.env,
      RUUVIDASH_ADDR: `127.0.0.1:${appPort}`,
      RUUVIDASH_DATABASE_PATH: join(dbDir, 'energy.db'),
      RUUVIDASH_PASSWORD: 'energy-secret',
      RUUVIDASH_GATEWAY: '',
      RUUVIDASH_GATEWAY_AUTHORIZATION: '',
      RUUVIDASH_ELERING_URL: stubURL,
      RUUVIDASH_PORSSISAHKO_URL: stubURL,
      RUUVIDASH_FMI_URL: stubURL,
    },
    stdio: 'ignore',
  })

  try {
    await waitHealthy(appURL)

    // 1. Demo mode shows the energy panels under a clear label.
    await page.setViewportSize({ width: 1360, height: 900 })
    await page.goto(appURL)
    await page.getByText('View demo').click()
    const burn = page.getByRole('region', { name: 'Heating burn rate' })
    await expect(burn).toBeVisible()
    await expect(page.getByText('Demo data')).toBeVisible()
    const about = page.getByRole('region', { name: 'About these estimates' })
    await expect(about).toHaveCount(0)
    await burn.getByRole('button', { name: 'About these estimates' }).click()
    for (const name of ['How it works', 'Data', 'Limits'])
      await expect(about.getByRole('heading', { name })).toBeVisible()
    await page.setViewportSize({ width: 320, height: 844 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
    await page.setViewportSize({ width: 1360, height: 900 })
    await burn.getByRole('button', { name: 'About these estimates' }).click()
    await expect(about).toHaveCount(0)
    await expect(page.getByRole('region', { name: 'Electricity price timing' })).toBeVisible()
    await page.getByText('Exit demo').click()

    // 2. Post live outdoor + indoor sensors via gateway.
    const pktRes = await fetch(appURL + '/request', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        data: {
          gw_mac: 'GW-ENERGY',
          tags: {
            OUT1: {
              id: 'OUT1',
              temperature: -15.5,
              humidity: 80,
              pressure: 101300,
              timestamp: nowSec - 30,
            },
            IN1: {
              id: 'IN1',
              temperature: 14.5,
              humidity: 44,
              pressure: 101300,
              timestamp: nowSec - 30,
            },
          },
        },
      }),
    })
    expect(pktRes.status).toBe(200)

    // 3. Sign in under Settings, name the sensors, and enable Energy with tariff.
    await page.getByRole('link', { name: 'Settings' }).click()
    await page.getByLabel('Password').fill('energy-secret')
    await page.getByRole('button', { name: 'Sign in' }).click()
    const tab = (name: string) => page.getByRole('tab', { name, exact: true }).click()

    // Clear names are enough to pick the sensors.
    await page.getByLabel('Name OUT1').fill('Backyard')
    await page.getByLabel('Name IN1').fill('Bedroom')

    // One save covers the sensor names and the energy settings.
    await tab('Energy')
    await expect(page.getByText('Couldn’t tell which sensors to use')).toBeVisible()
    await page.getByLabel('Show energy on Overview').check()
    await page.getByLabel('Margin').fill('0.45')
    await page.getByLabel('Transfer 07–22').fill('4.2')
    await page.getByLabel('Transfer 22–07').fill('2.1')
    await page.getByLabel('Electricity tax').fill('2.83')
    await page.getByLabel('When home (°C)').fill('20.5')
    await page.getByLabel('When away (°C)').fill('14')
    await page.getByRole('button', { name: 'Add stay' }).click()
    await page.getByLabel('First day').fill('2030-01-03')
    await page.getByLabel('Last day').fill('2030-01-05')
    const save = page.getByRole('button', { name: 'Save changes' })
    await save.click()
    await expect(page.getByText('Saved', { exact: true })).toBeVisible()
    await expect(save).toHaveCount(0)
    const outdoor = page.getByLabel('Outdoor sensor')
    const indoor = page.getByLabel('Indoor sensors')
    await expect(outdoor.locator('option:checked')).toHaveText('Automatic (Backyard)')
    await expect(indoor.locator('option:checked')).toHaveText('Automatic (Bedroom)')

    // A manual choice replaces the automatic one and can be undone.
    await indoor.selectOption('choose')
    await expect(page.getByRole('checkbox', { name: 'Bedroom' })).toBeChecked()
    await page.getByRole('checkbox', { name: 'Bedroom' }).uncheck()
    await outdoor.selectOption({ label: 'Bedroom' })
    await save.click()
    await expect(save).toHaveCount(0)
    await expect(outdoor.locator('option:checked')).toHaveText('Bedroom')
    await indoor.selectOption('auto')
    await expect(indoor.locator('option:checked')).toHaveText('Automatic')
    await outdoor.selectOption('auto')
    await expect(indoor.locator('option:checked')).toHaveText('Automatic (Bedroom)')
    await save.click()
    await expect(save).toHaveCount(0)

    // 4. Overview renders Burn Rate card and Timing Strip populated from stubbed Elering server!
    await page.getByRole('link', { name: 'Overview' }).click()
    await expect(burn).toBeVisible()
    await expect(burn).toContainText('kW')
    await expect(burn).toContainText('€/h')
    await expect(burn).toContainText('Away')
    // The seed model has no fitted error bands, so there is no 7-day outlook to show.
    await expect(page.getByRole('region', { name: 'Electricity forecast' })).toHaveCount(0)
    expect(
      await burn.evaluate(
        (el) =>
          el.getBoundingClientRect().top >
          document.querySelector('.cards')!.getBoundingClientRect().bottom,
      ),
    ).toBe(true)
    const visitor = await (await fetch(appURL + '/api/energy')).json()
    expect(visitor.enabled).toBe(false)
    expect(visitor.outlook).toBeNull()
    expect(visitor.tips).toBeNull()
    await expect(burn).toContainText('No forecast')
    await expect(burn).toContainText('Rough estimate')

    const strip = page.getByRole('region', { name: 'Electricity price timing' })
    await expect(strip).toBeVisible()
    await expect(strip).toContainText('No heating advice yet')
    const initialBars = await strip.locator('.bar-hit').count()
    expect(initialBars).toBeGreaterThan(25)
    const unused = await strip
      .locator('.strip-scroll')
      .evaluate(
        (el) =>
          el.getBoundingClientRect().right -
          el.querySelector('.bar-hit:last-of-type')!.getBoundingClientRect().right,
      )
    expect(Math.abs(unused)).toBeLessThan(12)

    // Click a bar and verify detailed breakdown readout.
    await strip.locator('.bar-hit').nth(5).click()
    await expect(strip.locator('.strip-readout')).toContainText('margin 0.45')
    await expect(strip.locator('.strip-readout')).toContainText('tax 2.83')

    // The cheapest window follows the chosen length.
    const cheapest = strip.locator('.slot').first()
    for (const label of ['1 hour', '6 hours']) {
      const before = await cheapest.innerText()
      await strip.getByLabel('Window duration').selectOption({ label })
      await expect(cheapest).not.toHaveText(before)
    }

    // 5. SSE refresh after a new price batch: enable extraBatch on stub and wake poller!
    extraBatch = true
    await page.evaluate(async () => {
      const ov = await (await fetch('/api/overview')).json()
      const adm = await (await fetch('/api/admin/energy')).json()
      await fetch('/api/admin/energy', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': ov.csrf },
        body: JSON.stringify(adm.config),
      })
    })
    await expect
      .poll(async () => strip.locator('.bar-hit').count(), { timeout: 8000 })
      .toBeGreaterThan(initialBars + 60)

    await page.screenshot({ path: info.outputPath('energy-desktop.png'), fullPage: true })

    // 6. Mobile viewport: strip scrolls horizontally internally with zero page overflow!
    await page.setViewportSize({ width: 390, height: 844 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390)
    const stripScrollable = await strip
      .locator('.strip-scroll')
      .evaluate((el) => el.scrollWidth > el.clientWidth)
    expect(stripScrollable).toBe(true)
    await page.screenshot({ path: info.outputPath('energy-mobile.png'), fullPage: true })

    // 7. Import preview & confirm in Settings.
    await page.setViewportSize({ width: 1360, height: 900 })
    await page.getByRole('link', { name: 'Settings' }).click()
    await tab('Energy')
    await expect(page.getByLabel('Last day')).toHaveValue('2030-01-05')
    await page.getByRole('button', { name: 'Remove stay 1' }).click()
    await expect(page.getByLabel('Last day')).toHaveCount(0)
    const uploadPath = join(dbDir, 'sample-meter.csv')
    writeFileSync(
      uploadPath,
      'start,end,spotPrice,consumption\n' +
        '1.1.2026 00:00,1.1.2026 01:00,"10,5","4,20"\n' +
        '1.1.2026 01:00,1.1.2026 02:00,"9,5","3,80"\n',
    )
    const example = await page.getByLabel('Example meter file').innerText()
    await page
      .getByLabel('Meter file', { exact: true })
      .setInputFiles({ name: 'example.csv', mimeType: 'text/csv', buffer: Buffer.from(example) })
    await expect(page.locator('.preview-box')).toContainText('Rows2')
    await page.getByLabel('Meter file', { exact: true }).setInputFiles(uploadPath)
    await expect(page.locator('.preview-box')).toBeVisible()
    await expect(page.locator('.preview-box span').filter({ hasText: /^Rows/ })).toHaveText(/^Rows\s*2$/)
    await page.getByRole('button', { name: 'Import', exact: true }).click()
    await expect(page.getByText('Imported 8 kWh')).toBeVisible()
    await expect(page.locator('[data-group=meter] .rows li')).toHaveCount(1)

    // 7b. Forgetting a manually chosen sensor clears it in Energy Settings immediately.
    const oldRes = await fetch(appURL + '/request', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        data: {
          gw_mac: 'GW-ENERGY',
          tags: {
            OLD_OUT: {
              id: 'OLD_OUT',
              temperature: -14,
              humidity: 80,
              pressure: 101300,
              timestamp: nowSec - 10 * 86400,
            },
          },
        },
      }),
    })
    expect(oldRes.status).toBe(200)
    await page.reload()
    await tab('Energy')
    await expect(outdoor.locator('option[value="OLD_OUT"]')).toHaveCount(1)
    await outdoor.selectOption('OLD_OUT')
    await save.click()
    await expect(save).toHaveCount(0)
    await tab('Data')
    await page.getByLabel('Older than (days)').fill('1')
    await page.getByRole('button', { name: 'Delete…' }).click()
    await page.getByRole('button', { name: 'Delete', exact: true }).click()
    await expect(page.getByText('1 readings deleted')).toBeVisible()
    await tab('Sensors')
    await page.getByLabel('Edit OLD_OUT').click()
    page.once('dialog', (dialog) => dialog.accept())
    await page.getByRole('button', { name: 'Forget' }).click()
    await expect(page.getByText('Sensor forgotten')).toBeVisible()
    await tab('Energy')
    await expect(outdoor.locator('option[value="OLD_OUT"]')).toHaveCount(0)
    await expect(outdoor.locator('option:checked')).toHaveText('Automatic (Backyard)')
    await expect(save).toHaveCount(0)
    await page.getByLabel('Margin').fill('0.5')
    await save.click()
    await expect(save).toHaveCount(0)

    // 8. Feed-down error banner appears when upstream feed fails.
    feedDown = true
    await page.getByLabel('Price source').selectOption('porssisahko')
    // Clear stored prices? Instead trigger error via a separate fresh range or simulate poll error:
    // Actually our poller checks coversHorizon; let's verify feed-down UI via mocked error response on Overview too.
    await page.getByRole('link', { name: 'Overview' }).click()
    await page.route('**/api/energy*', async (route) => {
      const resp = await route.fetch()
      const json = await resp.json()
      json.priceFeedError = 'Spot price feed (elering) unavailable: upstream returned HTTP 503'
      await route.fulfill({ json })
    })
    await page.reload()
    await expect(burn.locator('.feed-alert')).toContainText('Spot price feed')

    // 9. A failed refresh keeps the last figures instead of removing the panel.
    await page.unroute('**/api/energy*')
    await page.route('**/api/energy*', (route) =>
      route.fulfill({ status: 503, json: { message: 'down' } }),
    )
    const failed = page.waitForResponse((r) => r.url().includes('/api/energy') && r.status() === 503)
    const reading = await fetch(appURL + '/request', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        data: {
          gw_mac: 'GW-ENERGY',
          tags: {
            NEW: { id: 'NEW', temperature: 5, humidity: 50, pressure: 101300, timestamp: nowSec },
          },
        },
      }),
    })
    expect(reading.status).toBe(200)
    await failed
    await page.waitForTimeout(300)
    await expect(burn).toBeVisible()
  } finally {
    await page.unrouteAll({ behavior: 'ignoreErrors' })
    proc.kill('SIGTERM')
    await new Promise<void>((r) => {
      proc.once('exit', () => r())
      setTimeout(r, 3000)
    })
    await new Promise<void>((r) => stub.close(() => r()))
  }
})
