// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { test as base, expect, type Page } from '@playwright/test'
import { spawn } from 'node:child_process'
import { createServer, type Server } from 'node:http'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { hold } from './hold.ts'

const password = 'lifecycle-secret'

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

type App = { url: string; postReading: (gateway: string, sensor: string) => Promise<void> }

const test = base.extend<{ app: App }>({
  app: async ({}, use) => {
    const stub = createServer((_req, res) => {
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ success: true, data: { fi: [] } }))
    })
    const stubURL = `http://127.0.0.1:${await listen(stub)}`
    const probe = createServer()
    const port = await listen(probe)
    await new Promise<void>((done) => probe.close(() => done()))
    const url = `http://127.0.0.1:${port}`
    const proc = spawn(resolve(process.cwd(), '../bin/ruuvi'), [], {
      env: {
        ...process.env,
        RUUVIDASH_ADDR: `127.0.0.1:${port}`,
        RUUVIDASH_DATABASE_PATH: join(mkdtempSync(join(tmpdir(), 'ruuvi-lifecycle-e2e-')), 'db.sqlite'),
        RUUVIDASH_PASSWORD: password,
        RUUVIDASH_GATEWAY: '',
        RUUVIDASH_GATEWAY_AUTHORIZATION: '',
        RUUVIDASH_RECORD_INTERVAL_SECONDS: '0',
        RUUVIDASH_ELERING_URL: stubURL,
        RUUVIDASH_PORSSISAHKO_URL: stubURL,
        RUUVIDASH_FMI_URL: stubURL,
        OPENAI_API_KEY: '',
      },
      stdio: 'ignore',
    })

    async function postReading(gateway: string, sensor: string) {
      const res = await fetch(url + '/request', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          data: {
            gw_mac: gateway,
            tags: {
              [sensor]: { id: sensor, temperature: 20, humidity: 45, pressure: 101300, timestamp: null },
            },
          },
        }),
      })
      expect(res.status).toBe(200)
    }

    try {
      await expect
        .poll(() =>
          fetch(url + '/healthz').then(
            (res) => res.ok,
            () => false,
          ),
        )
        .toBe(true)
      await use({ url, postReading })
    } finally {
      if (proc.exitCode === null) {
        const exited = new Promise((done) => proc.once('exit', done))
        proc.kill('SIGTERM')
        await exited
      }
      await new Promise<void>((done) => stub.close(() => done()))
    }
  },
})

function settings(page: Page) {
  const siteSwitcher = page.getByRole('tablist', { name: 'Gateways' })
  const saveButton = page.getByRole('button', { name: 'Save changes' })
  return {
    tab: (name: string) =>
      page.getByRole('tablist', { name: 'Settings' }).getByRole('tab', { name, exact: true }),
    siteSwitcher,
    siteTab: (name: string) => siteSwitcher.getByRole('tab', { name, exact: true }),
    place: page.getByLabel('About this place'),
    margin: page.getByLabel('Margin'),
    priceSource: page.getByLabel('Price source'),
    meterFile: page.getByLabel('Meter file', { exact: true }),
    gateways: page.locator('.gateways li'),
    saveButton,
    async save() {
      await saveButton.click()
      await expect(page.getByText('Saved', { exact: true })).toBeVisible()
      await expect(saveButton).toHaveCount(0)
    },
    async addGateway(mac: string) {
      await page.getByLabel('Gateway MAC').fill(mac)
      await page.getByRole('button', { name: 'Add', exact: true }).click()
    },
  }
}

async function signIn(page: Page, app: App) {
  await page.goto(app.url + '/settings')
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
}

function meterCSV(name: string) {
  const text = 'Alkuaika;Kulutus (kWh)\n5.1.2026 0:00;1.5\n5.1.2026 1:00;2.5\n'
  return { name, mimeType: 'text/csv', buffer: Buffer.from(text) }
}

test('adding and removing gateways keeps site and energy settings on the right gateway', async ({
  page,
  browser,
  app,
}) => {
  const { tab, siteSwitcher, siteTab, place, margin, gateways, saveButton, save, addGateway } =
    settings(page)
  await signIn(page, app)

  await place.fill('Old mill')
  await save()
  await tab('Energy').click()
  await margin.fill('0.7')
  await tab('Gateways').click()
  await addGateway('GW-A')
  await expect(gateways).toHaveCount(1)
  await save()
  await tab('Sensors').click()
  await expect(place).toHaveValue('Old mill')
  await tab('Energy').click()
  await expect(margin).toHaveValue('0.7')

  await tab('Gateways').click()
  await page.getByLabel('Name gateway GW-A').fill('Mill')
  await addGateway('GW-B')
  await page.getByLabel('Name gateway GW-B').fill('Cabin')
  await save()
  await app.postReading('GW-A', 'SENSOR-A')
  await app.postReading('GW-B', 'SENSOR-B')
  await tab('Energy').click()
  await siteTab('Cabin').click()
  await expect(margin).toHaveValue('0')
  await margin.fill('2.5')
  let resumeSave!: () => void
  const saving = new Promise<void>((done) => (resumeSave = done))
  const energyPath = (url: URL) => url.pathname === '/api/admin/energy'
  await page.route(energyPath, async (route) => {
    if (route.request().method() === 'POST') await saving
    await route.continue()
  })
  const posted = page.waitForRequest((req) => req.method() === 'POST' && energyPath(new URL(req.url())))
  const saved = save()
  await posted
  await expect(siteTab('Mill')).toBeDisabled()
  resumeSave()
  await saved
  await page.unroute(energyPath)
  await siteTab('Mill').click()
  await expect(margin).toHaveValue('0.7')

  const visitor = await browser.newPage({ viewport: { width: 390, height: 844 } })
  await visitor.goto(app.url)
  const publicTabs = visitor.getByRole('tablist', { name: 'Gateways' })
  const cards = visitor.locator('.cards')
  await expect(publicTabs.getByRole('tab')).toHaveText(['Mill', 'Cabin'])
  await expect(cards).toContainText('SENSOR-A')

  await margin.fill('9')
  await tab('Gateways').click()
  let warning = ''
  page.once('dialog', (dialog) => {
    warning = dialog.message()
    void dialog.dismiss()
  })
  await page.getByLabel('Remove gateway GW-A').click()
  for (const lost of [
    'permanently deletes',
    'sensors and their readings',
    'analysis reports',
    'meter readings',
    'energy settings',
    'meter imports',
    'models',
  ]) {
    expect(warning).toContain(lost)
  }
  await expect(gateways).toHaveCount(2)

  page.once('dialog', (dialog) => void dialog.accept())
  await page.getByLabel('Remove gateway GW-A').click()
  await expect(gateways).toHaveCount(1)

  const readings = page.locator('.data-tools .facts span').filter({ hasText: 'Readings' }).locator('b')
  await expect(readings).toHaveText('2')
  await app.postReading('GW-B', 'SENSOR-C')
  await expect(readings).toHaveText('3')
  await expect(gateways).toHaveCount(1)
  await expect(page.getByLabel('Name gateway GW-B')).toHaveValue('Cabin')
  await expect(saveButton).toBeVisible()
  await tab('Sensors').click()
  await expect(siteTab('Mill')).toHaveAttribute('aria-selected', 'true')
  await expect(place).toHaveValue('Old mill')
  await expect(page.getByLabel('Name SENSOR-A')).toBeVisible()
  await expect(page.getByLabel('Name SENSOR-B')).toHaveCount(0)
  await tab('Energy').click()
  await expect(margin).toHaveValue('9')

  const energyWrites: string[] = []
  page.on('request', (req) => {
    if (req.method() === 'POST' && energyPath(new URL(req.url()))) energyWrites.push(req.url())
  })
  await save()
  expect(energyWrites).toEqual([])
  await expect(publicTabs).toHaveCount(0)
  await expect(cards).toContainText('SENSOR-B')
  await expect(cards).not.toContainText('SENSOR-A')
  await expect(visitor.locator('.card')).toHaveCount(2)
  await expect(siteSwitcher).toHaveCount(0)
  await expect(margin).toHaveValue('2.5')
  await tab('Sensors').click()
  await expect(place).toHaveValue('')
  await expect(page.getByLabel('Name SENSOR-B')).toBeVisible()
  await expect(page.getByLabel('Name SENSOR-A')).toHaveCount(0)
  await tab('Gateways').click()
  await expect(page.getByLabel('Name gateway GW-B')).toHaveValue('Cabin')
  await page.reload()
  await tab('Energy').click()
  await expect(margin).toHaveValue('2.5')

  await tab('Gateways').click()
  await addGateway('GW-A')
  await page.getByLabel('Name gateway GW-A').fill('New site')
  await save()
  await tab('Sensors').click()
  await siteTab('New site').click()
  await expect(place).toHaveValue('')
  await expect(page.getByLabel('Name SENSOR-A')).toHaveCount(0)
  await tab('Energy').click()
  await expect(margin).toHaveValue('0')
  await expect(publicTabs).toHaveCount(0)
  await app.postReading('GW-A', 'SENSOR-A')
  await publicTabs.getByRole('tab', { name: 'New site' }).click()
  await expect(cards).toContainText('SENSOR-A')
  await expect(cards).not.toContainText('SENSOR-B')
  await visitor.close()
})

test('pairing the first gateway keeps unsaved energy edits', async ({ page, app }) => {
  const { tab, margin, gateways, saveButton, save } = settings(page)
  await signIn(page, app)
  await tab('Energy').click()
  await margin.fill('1.5')
  await expect(saveButton).toBeVisible()
  await expect(gateways).toHaveCount(0)

  await app.postReading('GW-A', 'SENSOR-A')
  await expect(gateways).toHaveCount(1)
  // The sensor list loads from the new gateway only after pairing has settled.
  await expect(page.getByLabel('Outdoor sensor').locator('option[value="SENSOR-A"]')).toHaveCount(1)
  await expect(margin).toHaveValue('1.5')
  await expect(saveButton).toBeVisible()

  await save()
  await page.reload()
  await tab('Energy').click()
  await expect(margin).toHaveValue('1.5')
})

test('a stale settings tab cannot delete a gateway that replaced its own', async ({
  page,
  browser,
  app,
}) => {
  await app.postReading('GW-A', 'SENSOR-A')
  const { tab, place, gateways, saveButton } = settings(page)
  await signIn(page, app)
  await place.fill('Unsaved note')

  const otherPage = await browser.newPage()
  const other = settings(otherPage)
  await signIn(otherPage, app)
  await other.tab('Gateways').click()
  otherPage.on('dialog', (dialog) => void dialog.accept())
  await otherPage.getByLabel('Remove gateway GW-A').click()
  await other.addGateway('GW-B')
  await other.save()
  await otherPage.close()

  const notice = page.getByText('Gateways changed. Reload settings before saving.')
  await expect(notice).toBeVisible()
  await expect(place).toHaveValue('Unsaved note')

  await page.locator('.toast').click()
  await expect(notice).toHaveCount(0)
  const response = page.waitForResponse(
    (res) => new URL(res.url()).pathname === '/api/admin/settings' && res.request().method() === 'POST',
  )
  await saveButton.click()
  expect((await response).status()).toBe(409)
  await expect(notice).toBeVisible()
  await expect(place).toHaveValue('Unsaved note')

  await page.reload()
  await expect(place).toHaveValue('')
  await tab('Gateways').click()
  await expect(gateways).toHaveCount(1)
  await expect(page.getByLabel('Name gateway GW-B')).toBeVisible()
})

test('unsaved energy edits survive a meter import and a model fit', async ({ page, app }) => {
  await app.postReading('GW-A', 'SENSOR-A')
  const { tab, margin, meterFile, saveButton, save } = settings(page)
  await signIn(page, app)
  await tab('Energy').click()
  await margin.fill('1.5')

  await meterFile.setInputFiles(meterCSV('meter.csv'))
  await page.getByRole('button', { name: 'Import', exact: true }).click()
  await expect(page.locator('.toast')).toContainText('Imported 4 kWh')
  await expect(page.locator('[data-group=meter] .rows li')).toContainText('meter.csv')
  await expect(margin).toHaveValue('1.5')
  await expect(saveButton).toBeVisible()

  await page.getByRole('button', { name: 'Fit model' }).click()
  await expect(page.locator('.toast')).toContainText(/Choose an outdoor sensor|Insufficient data/)
  await expect(margin).toHaveValue('1.5')
  await expect(saveButton).toBeVisible()

  await save()
  await page.reload()
  await tab('Energy').click()
  await expect(margin).toHaveValue('1.5')
})

test('saving another setting from a stale tab keeps the shared price source', async ({
  page,
  browser,
  app,
}) => {
  const { tab, siteTab, margin, priceSource, save, addGateway } = settings(page)
  await signIn(page, app)
  await tab('Gateways').click()
  await addGateway('GW-A')
  await page.getByLabel('Name gateway GW-A').fill('Mill')
  await addGateway('GW-B')
  await page.getByLabel('Name gateway GW-B').fill('Cabin')
  await save()

  const stalePage = await browser.newPage()
  const stale = settings(stalePage)
  await signIn(stalePage, app)
  await stale.tab('Energy').click()
  await stale.siteTab('Cabin').click()
  await expect(stale.siteTab('Cabin')).toHaveAttribute('aria-selected', 'true')
  await expect(stale.priceSource).toHaveValue('elering')

  await tab('Energy').click()
  await siteTab('Mill').click()
  await priceSource.selectOption('porssisahko')
  await save()
  await siteTab('Cabin').click()
  await expect(priceSource).toHaveValue('porssisahko')

  await expect(stale.priceSource).toHaveValue('elering')
  await stale.margin.fill('2')
  await stale.save()
  await expect(stale.priceSource).toHaveValue('porssisahko')
  await stalePage.close()

  await page.reload()
  await tab('Energy').click()
  for (const [site, savedMargin] of [
    ['Mill', '0'],
    ['Cabin', '2'],
  ]) {
    await siteTab(site).click()
    await expect(margin).toHaveValue(savedMargin)
    await expect(priceSource).toHaveValue('porssisahko')
  }
})

test('fixed price contract needs no spot feed and only shows the fixed price', async ({
  page,
  browser,
  app,
}) => {
  await app.postReading('GW-A', 'SENSOR-A')
  const { tab, priceSource, save } = settings(page)
  await signIn(page, app)
  await tab('Energy').click()
  await expect(priceSource).toHaveValue('elering')
  await priceSource.selectOption('fixed')
  await expect(page.getByLabel('Margin')).toHaveCount(0)
  await expect(page.getByLabel('Transfer 07–22')).toHaveCount(0)
  await page.getByLabel('Fixed price', { exact: true }).fill('9.5')
  await page.getByLabel('Show energy on Overview').check()
  await page.getByLabel('Visible without signing in').check()
  await save()
  await page.reload()
  await tab('Energy').click()
  await expect(priceSource).toHaveValue('fixed')
  await expect(page.getByLabel('Fixed price', { exact: true })).toHaveValue('9.5')

  const visitor = await browser.newPage({ viewport: { width: 390, height: 844 } })
  await visitor.goto(app.url)
  await expect(visitor.getByRole('heading', { name: 'Fixed price' })).toBeVisible()
  await expect(visitor.getByText('9.5 c/kWh').first()).toBeVisible()
  await expect(visitor.getByText('Fixed contract')).toBeVisible()
  await visitor.close()

  await priceSource.selectOption('elering')
  await expect(page.getByLabel('Margin')).toBeVisible()
  await expect(page.getByLabel('Fixed price', { exact: true })).toHaveCount(0)
})

test('a stale fixed-price tab does not revert a newer source change', async ({ page, browser, app }) => {
  await app.postReading('GW-A', 'SENSOR-A')
  const { tab, priceSource, save } = settings(page)
  await signIn(page, app)
  await tab('Energy').click()
  await priceSource.selectOption('fixed')
  await page.getByLabel('Fixed price', { exact: true }).fill('9.5')
  await save()

  const stalePage = await browser.newPage()
  const stale = settings(stalePage)
  await signIn(stalePage, app)
  await stale.tab('Energy').click()
  await expect(stale.priceSource).toHaveValue('fixed')
  await expect(stalePage.getByLabel('Fixed price', { exact: true })).toHaveValue('9.5')

  await priceSource.selectOption('elering')
  await save()
  await expect(priceSource).toHaveValue('elering')

  await stalePage.getByLabel('Comfort minimum').fill('11')
  await stale.save()
  await stalePage.reload()
  await stale.tab('Energy').click()
  await expect(stale.priceSource).toHaveValue('elering')
  await expect(stalePage.getByLabel('Fixed price', { exact: true })).toHaveCount(0)
  await stalePage.close()
})

test('a slow meter preview does not replace the preview of a newer file', async ({ page, app }) => {
  const { tab, meterFile } = settings(page)
  await signIn(page, app)
  await tab('Energy').click()
  const previews = await hold(page, '/api/admin/energy/import')
  const result = (totalKWh: number) => ({
    first: 1767564000,
    last: 1767571200,
    rows: 2,
    totalKWh,
    gaps: 0,
  })

  await meterFile.setInputFiles(meterCSV('slow-a.csv'))
  const slow = await previews.take()
  await meterFile.setInputFiles(meterCSV('fast-b.csv'))
  const fast = await previews.take()
  const box = page.locator('.preview-box')
  await fast.reply(result(22))
  await expect(box).toContainText('22 kWh')
  await slow.reply(result(11))
  await expect(box).toContainText('22 kWh')
  await expect(page.getByRole('button', { name: 'Import', exact: true })).toBeEnabled()
})
