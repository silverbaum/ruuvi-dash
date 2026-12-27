// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { test, expect } from '@playwright/test'
import { spawn, type ChildProcess } from 'node:child_process'
import { createServer, type Server } from 'node:http'
import { mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { hold } from './hold.ts'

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

test('multi-gateway sites isolate sensors, energy, meter imports, analysis and UI switcher across views', async ({
  page,
}) => {
  const nowSec = Math.floor(Date.now() / 1000)
  const startQ = Math.floor(nowSec / 900) * 900 - 4 * 900

  const stub = createServer((_req, res) => {
    const fi = Array.from({ length: 96 }, (_, i) => ({
      timestamp: startQ + i * 900,
      price: 100, // 10.0 c/kWh excl VAT
    }))
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify({ success: true, data: { fi } }))
  })
  const stubPort = await listen(stub)
  const stubURL = `http://127.0.0.1:${stubPort}`

  const probe = createServer()
  const appPort = await listen(probe)
  await new Promise<void>((r) => probe.close(() => r()))
  const appURL = `http://127.0.0.1:${appPort}`
  const dbDir = mkdtempSync(join(tmpdir(), 'ruuvi-sites-e2e-'))
  const proc: ChildProcess = spawn(resolve(process.cwd(), '../bin/ruuvi'), [], {
    env: {
      ...process.env,
      RUUVIDASH_ADDR: `127.0.0.1:${appPort}`,
      RUUVIDASH_DATABASE_PATH: join(dbDir, 'sites.db'),
      RUUVIDASH_PASSWORD: 'sites-secret',
      RUUVIDASH_GATEWAY: '',
      RUUVIDASH_GATEWAY_AUTHORIZATION: '',
      RUUVIDASH_ELERING_URL: stubURL,
      RUUVIDASH_PORSSISAHKO_URL: stubURL,
      RUUVIDASH_FMI_URL: stubURL,
    },
    stdio: 'ignore',
  })

  async function postPacket(
    gw_mac: string,
    tags: Record<
      string,
      { id: string; temperature: number; humidity: number; pressure: number; timestamp: number }
    >,
  ) {
    const r = await fetch(appURL + '/request', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ data: { gw_mac, tags } }),
    })
    expect(r.status).toBe(200)
  }

  try {
    await waitHealthy(appURL)

    // 1. Single-gateway mode: pair GW-HOME and verify switcher is hidden everywhere.
    await postPacket('GW-HOME', {
      HOME_OUT: {
        id: 'HOME_OUT',
        temperature: -10,
        humidity: 80,
        pressure: 101300,
        timestamp: nowSec - 30,
      },
      HOME_IN: {
        id: 'HOME_IN',
        temperature: 21,
        humidity: 42,
        pressure: 101300,
        timestamp: nowSec - 30,
      },
    })

    await page.setViewportSize({ width: 1360, height: 900 })
    await page.goto(appURL)
    const siteSwitcher = page.getByRole('tablist', { name: 'Gateways' })
    const siteTab = (name: string) => siteSwitcher.getByRole('tab', { name, exact: true })
    const settingsTab = (name: string) =>
      page.getByRole('tablist', { name: 'Settings' }).getByRole('tab', { name, exact: true })
    const save = async () => {
      await page.getByRole('button', { name: 'Save changes' }).click()
      await expect(page.getByText('Saved', { exact: true })).toBeVisible()
    }

    await expect(siteSwitcher).toHaveCount(0)
    await expect(page.locator('.card')).toHaveCount(2)

    // Sign in and confirm single-gateway mode also hides switcher on Settings, Explore, and Analysis.
    await page.getByRole('link', { name: 'Settings' }).click()
    await page.getByLabel('Password').fill('sites-secret')
    await page.getByRole('button', { name: 'Sign in' }).click()
    await expect(settingsTab('Sensors')).toBeVisible()
    await expect(siteSwitcher).toHaveCount(0)

    await page.getByLabel('Name HOME_OUT').fill('Home Yard')
    await page.getByLabel('Name HOME_IN').fill('Home Living')
    await page.getByLabel('About this place').fill('Brick townhouse')

    // Add second gateway GW-CABIN and name both.
    await settingsTab('Gateways').click()
    await page.getByLabel('Name gateway GW-HOME').fill('Home')
    await page.getByLabel('Gateway MAC').fill('GW-CABIN')
    await page.getByRole('button', { name: 'Add', exact: true }).click()
    await page.getByLabel('Name gateway GW-CABIN').fill('Cabin')
    await save()

    // Post Cabin sensors.
    await postPacket('GW-CABIN', {
      CABIN_OUT: {
        id: 'CABIN_OUT',
        temperature: -20,
        humidity: 85,
        pressure: 101300,
        timestamp: nowSec - 30,
      },
      CABIN_IN: {
        id: 'CABIN_IN',
        temperature: 14,
        humidity: 48,
        pressure: 101300,
        timestamp: nowSec - 30,
      },
    })

    // 2. Settings Sensors tab: flat list per site + per-site About this place + unsaved-changes guard.
    await settingsTab('Sensors').click()
    await expect(siteSwitcher).toBeVisible()
    await expect(siteSwitcher.getByRole('tab')).toHaveText(['Home', 'Cabin'])
    await expect(page.locator('.sensor-item')).toHaveCount(2)
    await expect(page.getByLabel('Name HOME_OUT')).toHaveValue('Home Yard')
    await expect(page.getByLabel('About this place')).toHaveValue('Brick townhouse')

    // Make an unsaved edit on Home, cancel discard dialog -> stays on Home with edit intact.
    await page.getByLabel('About this place').fill('Temporary unsaved edit')
    page.once('dialog', (d) => d.dismiss())
    await siteTab('Cabin').click()
    await expect(siteTab('Home')).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByLabel('About this place')).toHaveValue('Temporary unsaved edit')

    // Confirm discard dialog -> discards edit and switches to Cabin!
    page.once('dialog', (d) => d.accept())
    await siteTab('Cabin').click()
    await expect(siteTab('Cabin')).toHaveAttribute('aria-selected', 'true')
    await expect(page.locator('.sensor-item')).toHaveCount(2)
    await expect(page.getByLabel('Name CABIN_OUT')).toBeVisible()
    await expect(page.getByLabel('Name HOME_OUT')).toHaveCount(0)
    await page.getByLabel('Name CABIN_OUT').fill('Cabin Yard')
    await page.getByLabel('Name CABIN_IN').fill('Cabin Living')
    await page.getByLabel('About this place').fill('Lakeside log cabin')
    await save()

    // Verify Home still has original saved "Brick townhouse".
    await siteTab('Home').click()
    await expect(page.getByLabel('About this place')).toHaveValue('Brick townhouse')

    // 3. Settings Energy tab: configure distinct tariffs and distinct meter CSVs per gateway.
    await settingsTab('Energy').click()
    await expect(siteSwitcher).toBeVisible()

    // Home energy config (margin 0.50, transfer day 3.00) + Home meter CSV.
    await page.getByLabel('Show energy on Overview').check()
    await page.getByLabel('Visible without signing in').check()
    await page.getByLabel('Margin').fill('0.5')
    await page.getByLabel('Transfer 07–22').fill('3')
    await save()
    const homeCSV = join(dbDir, 'home-meter.csv')
    writeFileSync(homeCSV, 'Alkuaika;Kulutus (kWh)\n5.1.2026 0:00;1.5\n5.1.2026 1:00;2.5\n')
    await page.getByLabel('Meter file', { exact: true }).setInputFiles(homeCSV)
    await expect(page.getByText('4 kWh', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Import', exact: true }).click()
    await expect(page.getByText('home-meter.csv')).toBeVisible()

    // Switch to Cabin on Energy tab: starts disabled, independent tariff (margin 2.50, transfer day 7.00) + Cabin meter CSV.
    await siteTab('Cabin').click()
    await expect(page.getByLabel('Show energy on Overview')).not.toBeChecked()
    await expect(page.getByText('home-meter.csv')).toHaveCount(0)
    await page.getByLabel('Show energy on Overview').check()
    await page.getByLabel('Visible without signing in').check()
    await page.getByLabel('Margin').fill('2.5')
    await page.getByLabel('Transfer 07–22').fill('7')
    await save()
    const cabinCSV = join(dbDir, 'cabin-meter.csv')
    writeFileSync(cabinCSV, 'Alkuaika;Kulutus (kWh)\n5.1.2026 0:00;5.0\n5.1.2026 1:00;5.0\n')
    await page.getByLabel('Meter file', { exact: true }).setInputFiles(cabinCSV)
    await expect(page.getByText('10 kWh', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Import', exact: true }).click()
    await expect(page.getByText('cabin-meter.csv')).toBeVisible()
    await expect(page.getByText('home-meter.csv')).toHaveCount(0)

    // Switch back to Home on Energy tab: confirm Home tariff and import are completely intact.
    await siteTab('Home').click()
    await expect(page.getByLabel('Margin')).toHaveValue('0.5')
    await expect(page.getByText('home-meter.csv')).toBeVisible()
    await expect(page.getByText('cabin-meter.csv')).toHaveCount(0)

    await test.step('Late fit and meter preview results stay on their original site', async () => {
      const fits = await hold(page, '/api/admin/energy/fit')
      const imports = await hold(page, '/api/admin/energy/import')
      const fit = page.getByRole('button', { name: 'Fit model' })
      await fit.click()
      const homeFit = await fits.take()
      await siteTab('Cabin').click()
      await expect(fit).toBeEnabled()
      await page.getByLabel('Meter file', { exact: true }).setInputFiles(cabinCSV)
      const cabinPreview = await imports.take()
      await homeFit.reply({ ok: false, message: 'Home model has too few readings' })
      await expect(page.getByText('Home model has too few readings')).toHaveCount(0)
      await expect(fit).toBeDisabled()
      await siteTab('Home').click()
      await expect(fit).toBeEnabled()
      await cabinPreview.reply({ first: nowSec - 3600, last: nowSec, rows: 1, totalKWh: 17, gaps: 0 })
      await expect(page.locator('.preview-box')).toHaveCount(0)
      await expect(page.getByLabel('Margin')).toHaveValue('0.5')
    })

    // 4. Global Settings tabs hide the top-level switcher; Gateways tab shows Active badge and warns before removing gateway with energy data.
    for (const globalTab of ['Gateways', 'AI', 'Data']) {
      await settingsTab(globalTab).click()
      await expect(siteSwitcher).toHaveCount(0)
    }
    await settingsTab('Gateways').click()
    await expect(page.locator('.gateways li')).toHaveCount(2)
    await expect(page.locator('.gateways .site-badge')).toHaveText('Active')
    let removeWarning = ''
    page.once('dialog', (d) => {
      removeWarning = d.message()
      d.dismiss()
    })
    await page.getByLabel('Remove gateway GW-CABIN').click()
    expect(removeWarning).toContain('energy settings, meter imports, and models')
    await expect(page.locator('.gateways li')).toHaveCount(2)

    // 5. Overview: switches sensors, cards, legend, and energy panel cleanly with zero cross-bleed.
    await page.getByRole('link', { name: 'Overview' }).click()
    await expect(siteSwitcher.getByRole('tab')).toHaveText(['Home', 'Cabin'])
    await expect(page.locator('.card')).toHaveCount(2)
    await expect(page.locator('.cards')).toContainText('Home Yard')
    await expect(page.locator('.cards')).not.toContainText('Cabin Yard')
    const burn = page.getByRole('region', { name: 'Heating burn rate' })
    await expect(burn).toBeVisible()
    await expect(burn).toContainText('−10.0 °C')
    await expect(burn).toContainText('21.0 °C')

    await siteTab('Cabin').click()
    await expect(page.locator('.card')).toHaveCount(2)
    await expect(page.locator('.cards')).toContainText('Cabin Yard')
    await expect(page.locator('.cards')).not.toContainText('Home Yard')
    await expect(burn).toBeVisible()
    await expect(burn).toContainText('−20.0 °C')
    await expect(burn).toContainText('14.0 °C')

    // 6. Explore: filters chart legend and sidebar directory strictly to the active site.
    await page.getByRole('link', { name: 'Explore' }).click()
    await expect(siteSwitcher).toBeVisible()
    await expect(page.locator('.legend')).toContainText('Cabin Yard')
    await expect(page.locator('.legend')).not.toContainText('Home Yard')
    await siteTab('Home').click()
    await expect(page.locator('.legend')).toContainText('Home Yard')
    await expect(page.locator('.legend')).not.toContainText('Cabin Yard')

    // 7. Analysis: scope sensor chips and Preview show ONLY the active site's sensors.
    await page.getByRole('link', { name: 'Analysis' }).click()
    await expect(siteSwitcher).toBeVisible()
    await page.getByRole('button', { name: 'Preview' }).click()
    const brief = page.getByRole('region', { name: 'Scope preview' })
    await expect(brief).toContainText('Home Yard')
    await expect(brief).not.toContainText('Cabin Yard')
    await siteTab('Cabin').click()
    await page.getByRole('button', { name: 'Preview' }).click()
    await expect(brief).toContainText('Cabin Yard')
    await expect(brief).not.toContainText('Home Yard')

    // 8. Mobile 320px zero horizontal overflow across all four views with top-level switcher active.
    await page.setViewportSize({ width: 320, height: 844 })
    for (const linkName of ['Overview', 'Explore', 'Analysis', 'Settings']) {
      await page.getByRole('link', { name: linkName }).click()
      await expect(page.locator('main')).toBeVisible()
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
    }
  } finally {
    proc.kill('SIGTERM')
    await new Promise<void>((r) => {
      proc.once('exit', () => r())
      setTimeout(r, 3000)
    })
    await new Promise<void>((r) => stub.close(() => r()))
  }
})
