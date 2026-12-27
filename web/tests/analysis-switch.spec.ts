// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { test, expect, type Page, type Request } from '@playwright/test'
import { preview as sampleReadings, nowSeconds, type Schema } from '../src/data.ts'
import { hold } from './hold.ts'
import { demoTracks } from '../src/explore.ts'

const now = nowSeconds()
const sample = sampleReadings(now - 86400, now, 'temperature')

async function setup(page: Page, csrf: string) {
  const overview: Schema['Overview'] = {
    sensors: sample.sensors.map((s, i) => ({ ...s, gateway: i < 2 ? 1 : 2 })),
    ai: true,
    enabled: true,
    stale: 600,
    inactive_days: 7,
    hide_inactive: true,
    gateways: [
      { id: 1, name: 'Home' },
      { id: 2, name: 'Cabin' },
    ],
    csrf,
    now,
  }
  await page.route('**/api/overview', (route) => route.fulfill({ json: overview }))
  await page.route('**/api/history?*', (route) => route.fulfill({ json: sample.series }))
  await page.route('**/api/explore?*', (route) =>
    route.fulfill({ json: demoTracks({ start: now - 86400, end: now }, now) }),
  )
  return overview
}

async function switchTo(page: Page, name: 'Home' | 'Cabin') {
  const tab = page.getByRole('tablist', { name: 'Gateways' }).getByRole('tab', { name, exact: true })
  await tab.click()
  await expect(tab).toHaveAttribute('aria-selected', 'true')
}

const fromGateway = (id: number) => (request: Request) =>
  new URL(request.url()).searchParams.get('gateway') === String(id)

function report(id: string, analysis: string): Schema['SavedReportDetail'] {
  return {
    id,
    createdAt: now,
    dataExpired: false,
    saved: false,
    analysis,
    quality: 'Complete',
    deviation: false,
    coverage: [],
    findings: [],
    timezone: 'UTC',
    asOf: now,
  }
}

function scopePreview(name: string): Schema['AnalysisPreview'] {
  return {
    scope: {
      start: now - 604800,
      end: now,
      windowKey: 'week',
      baselineMode: 'preset',
      timezone: 'UTC',
      objective: 'overview',
      asOf: now,
    },
    sensors: [{ id: 's1', mac: name, name, label: name, position: 0 }],
    coverage: [],
    evidenceCount: 1,
    payloadBytes: 100,
    durationSecs: 604800,
    model: 'test-model',
    effort: 'low',
    willSave: true,
    isAdmin: true,
    recordOnChange: false,
    aiAvailable: true,
  }
}

function reportList(site: 'home' | 'cabin'): Schema['SavedReportList'] {
  const items = [1, 2].map((n) => ({
    id: `${site}-${n}`,
    createdAt: now - n * 3600,
    focusStart: now - 86400,
    focusEnd: now,
    timezone: 'UTC',
    objective: 'overview',
    windowKey: 'day',
    model: 'test-model',
    reasoningEffort: 'low',
    analysis: `Saved ${site} report ${n}`,
    sensorCount: 2,
    noteworthyCount: 0,
    unusualCount: 0,
    positiveCount: 0,
    deviation: false,
  }))
  return { items, total: items.length, limit: 12, offset: 0 }
}

function comparison(site: 'home' | 'cabin'): Schema['ReportComparison'] {
  return {
    reportA: report(`${site}-1`, `Compared ${site} first`),
    reportB: report(`${site}-2`, `Compared ${site} second`),
    compatible: true,
    warnings: [],
    sharedSensors: [],
    findingDiffs: [],
  }
}

test('previews and analysis runs from a previous gateway are ignored', async ({ page }) => {
  await setup(page, 'csrf-token')
  const previews = await hold(page, '/api/analyze/preview')
  const runs = await hold(page, '/analyze')
  await page.goto('/analysis')

  const brief = page.getByRole('region', { name: 'Scope preview' })
  await page.getByRole('button', { name: 'Preview', exact: true }).click()
  const homePreview = await previews.take()
  expect(homePreview.request.postDataJSON().gateway).toBe(1)
  await switchTo(page, 'Cabin')
  await page.getByRole('button', { name: 'Preview', exact: true }).click()
  const cabinPreview = await previews.take()
  expect(cabinPreview.request.postDataJSON().gateway).toBe(2)
  await homePreview.reply(scopePreview('Home Yard'))
  await expect(brief).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Loading…' })).toBeDisabled()
  await cabinPreview.reply(scopePreview('Cabin Yard'))
  await expect(brief).toContainText('Cabin Yard')

  const analyze = page.getByRole('button', { name: 'Analyze', exact: true })
  await analyze.click()
  const cabinRun = await runs.take()
  await switchTo(page, 'Home')
  await analyze.click()
  const homeRun = await runs.take()
  await cabinRun.reply({ message: 'Cabin analysis failed', status: 'error' }, 500)
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Analyzing…' })).toBeDisabled()
  await homeRun.reply(report('home-run', 'Home analysis'))
  await expect(page.getByText('Home analysis')).toBeVisible()

  await analyze.click()
  const abandoned = await runs.take()
  await switchTo(page, 'Cabin')
  await switchTo(page, 'Home')
  await abandoned.reply(report('abandoned', 'Abandoned analysis'))
  await expect(page.getByText('No report open')).toBeVisible()
  await expect(analyze).toBeEnabled()
})

test('History still offers the original gateway after its last sensor moves', async ({ page }) => {
  const overview = await setup(page, 'csrf-token')
  overview.configuredGateways = overview.gateways
  overview.gateways = overview.gateways.filter((g) => g.id === 2)
  overview.sensors = overview.sensors.map((s) => ({ ...s, gateway: 2 }))
  const lists = await hold(page, '/api/analysis/reports')
  await page.goto('/')
  await expect(page.locator('.card')).toHaveCount(overview.sensors.length)
  await expect(page.getByRole('tablist', { name: 'Gateways' })).toHaveCount(0)
  await page.getByRole('link', { name: 'Analysis', exact: true }).click()
  await expect(page.getByRole('tab', { name: 'Cabin' })).toHaveAttribute('aria-selected', 'true')
  await switchTo(page, 'Home')
  await expect(page.getByRole('button', { name: 'Preview', exact: true })).toBeDisabled()
  await page.getByRole('tab', { name: 'History' }).click()
  await (await lists.take(fromGateway(1))).reply(reportList('home'))
  await expect(page.getByText('Saved home report 1')).toBeVisible()
})

test('saved reports and comparisons from a previous gateway are ignored', async ({ page }) => {
  await setup(page, 'csrf-token')
  const lists = await hold(page, '/api/analysis/reports')
  const cabinReport = await hold(page, '/api/analysis/reports/cabin-1')
  const comparisons = await hold(page, '/api/analysis/compare')
  const summaries = await hold(page, '/api/analysis/compare/analyze')
  page.on('dialog', (dialog) => dialog.accept())
  await page.goto('/analysis')

  const historyTab = page.getByRole('tab', { name: 'History' })
  await historyTab.click()
  await expect.poll(() => lists.pending.length).toBeGreaterThan(0)
  await switchTo(page, 'Cabin')
  await (await lists.take(fromGateway(2))).reply(reportList('cabin'))
  await expect(page.getByText('Saved cabin report 1')).toBeVisible()
  const lateLists = lists.pending.splice(0)
  expect(lateLists.length).toBeGreaterThan(0)
  for (const late of lateLists) await late.reply(reportList('home'))
  await expect(page.getByText('Saved cabin report 1')).toBeVisible()
  await expect(page.getByText('Saved home report 1')).toHaveCount(0)

  await page.getByRole('button', { name: 'Delete saved report' }).first().click()
  const deletion = await cabinReport.take((request) => request.method() === 'DELETE')
  await page.getByRole('button', { name: 'Open', exact: true }).first().click()
  const detail = await cabinReport.take((request) => request.method() === 'GET')
  await switchTo(page, 'Home')
  await (await lists.take(fromGateway(1))).reply(reportList('home'))
  await detail.reply(report('cabin-1', 'Private cabin detail'))
  await deletion.reply({ message: 'Delete failed', status: 'error' }, 500)
  await expect(historyTab).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByText('Saved home report 1')).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
  await page.getByRole('tab', { name: 'Report', exact: true }).click()
  await expect(page.getByText('No report open')).toBeVisible()

  const choose = async (site: 'home' | 'cabin') => {
    await page.getByLabel('First report').selectOption(`${site}-1`)
    await page.getByLabel('Second report').selectOption(`${site}-2`)
    return comparisons.take()
  }
  await page.getByRole('tab', { name: 'Compare' }).click()
  const homeComparison = await choose('home')
  await switchTo(page, 'Cabin')
  await (await lists.take(fromGateway(2))).reply(reportList('cabin'))
  const cabinComparison = await choose('cabin')
  await homeComparison.reply(comparison('home'))
  await expect(page.getByText('Compared home first')).toHaveCount(0)
  await expect(page.getByRole('status').filter({ hasText: 'Loading…' })).toBeVisible()
  await cabinComparison.reply(comparison('cabin'))
  await expect(page.getByText('Compared cabin first')).toBeVisible()

  const summarize = page.getByRole('button', { name: 'Summarize with AI' })
  await summarize.click()
  const cabinSummary = await summaries.take()
  await switchTo(page, 'Home')
  await (await lists.take(fromGateway(1))).reply(reportList('home'))
  await (await choose('home')).reply(comparison('home'))
  await expect(page.getByText('Compared home first')).toBeVisible()
  await cabinSummary.reply({ analysis: 'Cabin AI summary', quality: 'Complete', findings: [] })
  await expect(page.getByText('Cabin AI summary')).toHaveCount(0)
  await expect(summarize).toBeEnabled()
})

test('overview analysis ignores a previous gateway but survives navigation', async ({ page }) => {
  await setup(page, '')
  const runs = await hold(page, '/analyze')
  await page.goto('/')

  const disclosure = page.getByRole('button', { name: 'AI analysis' })
  const password = page.getByLabel('Password')
  const navigate = (name: string) => page.getByRole('link', { name, exact: true }).click()
  const analyze = async () => {
    await password.fill('secret')
    await page.getByRole('button', { name: 'Analyze', exact: true }).click()
    return runs.take()
  }

  await disclosure.click()
  const homeRun = await analyze()
  expect(fromGateway(1)(homeRun.request)).toBe(true)
  await switchTo(page, 'Cabin')
  await disclosure.click()
  await password.fill('typed for Cabin')
  await homeRun.reply(report('home', 'Late Home analysis'))
  await expect(page.getByText('Late Home analysis')).toHaveCount(0)
  await expect(password).toHaveValue('typed for Cabin')
  const cabinRun = await analyze()
  expect(fromGateway(2)(cabinRun.request)).toBe(true)
  await cabinRun.reply(report('cabin', 'Current Cabin analysis'))
  await expect(page.getByText('Current Cabin analysis')).toBeVisible()

  const unmountedRun = await analyze()
  await navigate('Explore')
  await switchTo(page, 'Home')
  await unmountedRun.reply(report('unmounted', 'Unmounted Cabin analysis'))
  await navigate('Overview')
  await disclosure.click()
  await expect(password).toBeVisible()
  await expect(page.getByText('Unmounted Cabin analysis')).toHaveCount(0)

  const sameGatewayRun = await analyze()
  await navigate('Explore')
  await expect(page.getByRole('heading', { name: 'Explore', exact: true })).toBeVisible()
  await sameGatewayRun.reply(report('same', 'Same gateway analysis'))
  await navigate('Overview')
  await expect(page.getByText('Same gateway analysis')).toBeVisible()
})

async function routeSavedReport(page: Page, detail: Schema['SavedReportDetail']) {
  await page.route(
    (url) => url.pathname === '/api/analysis/reports',
    (route) => route.fulfill({ json: reportList('home') }),
  )
  await page.route('**/api/analysis/reports/home-1', (route) => route.fulfill({ json: detail }))
}

async function openSavedReport(page: Page) {
  await page.getByRole('tab', { name: 'History' }).click()
  await page.getByRole('button', { name: 'Open', exact: true }).first().click()
}

for (const { left, remaining } of [
  { left: 'no sensors', remaining: 0 },
  { left: 'another sensor', remaining: 1 },
]) {
  test(`Explore shows a moved sensor from a report whose site has ${left}`, async ({ page }) => {
    const overview = await setup(page, 'csrf-token')
    overview.sensors = overview.sensors.map((s, i) => ({ ...s, gateway: i < remaining ? 1 : 2 }))
    if (!remaining) {
      overview.configuredGateways = overview.gateways
      overview.gateways = overview.gateways.filter((g) => g.id === 2)
    }
    const moved = overview.sensors[1]
    await routeSavedReport(page, {
      ...report('home-1', 'Report from before the move'),
      findings: [
        {
          title: 'Moved sensor cooled',
          importance: 'noteworthy',
          confidence: 'high',
          evidence: 'Cooled by 2 °C',
          explanation: null,
          recommendation: null,
          explore: { sensors: [moved.mac], metric: 'temperature', start: now - 86400, end: now },
        },
      ],
    })
    await page.goto('/analysis')
    await switchTo(page, 'Home')
    await openSavedReport(page)
    const opened = page.getByRole('region', { name: 'Analysis report' })
    await opened.getByRole('button', { name: 'Explore' }).click()

    const homeTab = page.getByRole('tab', { name: 'Home', exact: true })
    const legend = page.locator('.legend')
    await expect(page.getByRole('heading', { name: 'Explore', exact: true })).toBeVisible()
    await expect(legend.getByRole('button', { name: moved.name })).toHaveAttribute(
      'aria-pressed',
      'true',
    )
    await expect(legend.locator('button[aria-pressed]')).toHaveCount(remaining + 1)
    await expect(
      page
        .getByRole('group', { name: 'Event markers' })
        .getByRole('button', { name: new RegExp(moved.name) }),
    ).toHaveCount(1)
    await expect(page.locator('.finding-banner')).toContainText('Moved sensor cooled')
    await expect(homeTab).toHaveAttribute('aria-selected', 'true')

    await page.getByRole('button', { name: 'Back to analysis' }).click()
    await expect(opened).toContainText('Report from before the move')
    await expect(homeTab).toHaveAttribute('aria-selected', 'true')
  })
}

test('a pending analysis survives navigation without replacing a report opened later', async ({
  page,
}) => {
  await setup(page, 'csrf-token')
  await routeSavedReport(page, report('home-1', 'Opened saved report'))
  const runs = await hold(page, '/analyze')
  await page.goto('/analysis')
  const analyze = page.getByRole('button', { name: 'Analyze', exact: true })
  await analyze.click()
  const pending = await runs.take()

  await page.getByRole('link', { name: 'Overview', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Analysis', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Analyzing…' })).toBeDisabled()

  await openSavedReport(page)
  await expect(page.getByText('Opened saved report')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Analyzing…' })).toBeDisabled()
  await pending.reply(report('late', 'Late analysis'))
  await expect(analyze).toBeEnabled()
  await expect(page.getByText('Opened saved report')).toBeVisible()
  await expect(page.getByText('Late analysis')).toHaveCount(0)
})

test('an Overview report keeps its window label after navigation', async ({ page }) => {
  await setup(page, 'csrf-token')
  const runs = await hold(page, '/analyze')
  await page.goto('/')
  await page.getByRole('button', { name: 'AI analysis' }).click()
  await page.getByLabel('Analysis window').selectOption('day')
  await page.getByRole('button', { name: 'Analyze', exact: true }).click()
  const run = await runs.take()
  expect(new URL(run.request.url()).searchParams.get('window')).toBe('day')
  await run.reply({
    ...report('day', 'Daily analysis'),
    scope: { ...scopePreview('Home Yard').scope, start: now - 86400, windowKey: 'day' },
  })
  const result = page.getByRole('region', { name: 'Analysis report' })
  await expect(result).toContainText('Last day')
  await page.getByRole('link', { name: 'Explore', exact: true }).click()
  await expect(result).toHaveCount(0)
  await page.getByRole('link', { name: 'Overview', exact: true }).click()
  await expect(result).toContainText('Daily analysis')
  await expect(result).toContainText('Last day')
})

test('overview analysis ignores a response from before the session changed', async ({ page }) => {
  const overview = await setup(page, '')
  const runs = await hold(page, '/analyze')
  await page.route('**/api/events', (route) =>
    route.fulfill({ contentType: 'text/event-stream', body: 'retry: 200\ndata: refresh\n\n' }),
  )
  await page.goto('/')
  await page.getByRole('button', { name: 'AI analysis' }).click()
  await page.getByLabel('Password').fill('secret')
  await page.getByRole('button', { name: 'Analyze', exact: true }).click()
  const signedOutRun = await runs.take()

  overview.csrf = 'csrf-token'
  await expect(page.getByLabel('Password')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Analyze', exact: true })).toBeEnabled()
  await signedOutRun.reply(report('signed-out', 'Signed-out analysis'))
  await expect(page.getByText('Signed-out analysis')).toHaveCount(0)
})
