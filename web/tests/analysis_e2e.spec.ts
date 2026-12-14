// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { test, expect } from '@playwright/test'
import { preview, nowSeconds, type Schema } from '../src/data.ts'
import { demoTracks } from '../src/explore.ts'

test('Phase 2 & 3 interactive analysis, visualizations, Explore navigation, and history trigger only explicit AI calls', async ({
  page,
}) => {
  const now = nowSeconds()
  const sample = preview(now - 86400, now, 'temperature')
  const overview: Schema['Overview'] = {
    sensors: sample.sensors,
    ai: true,
    enabled: true,
    stale: 600,
    inactive_hours: 24,
    archive_days: 7,
    csrf: 'csrf-token',
    now,
  }
  const savedReport: Schema['SavedReportDetail'] = {
    id: 'rep-1',
    createdAt: now - 300,
    dataExpired: false,
    saved: true,
    analysis: 'Bedroom cooled faster overnight than the living room.',
    quality: 'Full coverage across selected sensors.',
    deviation: true,
    timezone: 'Europe/Helsinki',
    asOf: now - 300,
    model: 'gpt-5.6-luna',
    reasoningEffort: 'low',
    scope: {
      start: now - 86400,
      end: now,
      windowKey: 'custom',
      sensors: [sample.sensors[0].mac, sample.sensors[1].mac],
      metrics: ['temperature', 'humidity'],
      baselineMode: 'previous',
      baseline: [{ start: now - 2 * 86400, end: now - 86400, bucket: 1800, period: 1 }],
      timezone: 'Europe/Helsinki',
      objective: 'heating',
      question: 'Which room cools faster overnight?',
      asOf: now - 300,
    },
    sensors: [
      {
        id: 's1',
        mac: sample.sensors[0].mac,
        name: 'Living room',
        label: 'Living room',
        position: 0,
        locationType: 'living_room',
      },
      {
        id: 's2',
        mac: sample.sensors[1].mac,
        name: 'Bedroom',
        label: 'Bedroom',
        position: 1,
        locationType: 'bedroom',
      },
    ],
    coverage: [
      { sensor: 'Living room', focus: 99.1, baseline: 98.0, longestGap: 120, fresh: true },
      { sensor: 'Bedroom', focus: 98.4, baseline: 97.2, longestGap: 180, fresh: true },
    ],
    findings: [
      {
        title: 'Faster overnight cooling in Bedroom',
        category: 'overnight_cooling',
        direction: 'decrease',
        importance: 'noteworthy',
        confidence: 'high',
        evidence: 'Bedroom cooled by 2.1 °C overnight versus 0.6 °C in Living room.',
        explanation: 'Ventilation or heating setback may differ between rooms.',
        recommendation: 'Check bedroom radiator schedule.',
        evidenceIds: ['e1'],
        recurrence: { status: 'recurring', streak: 3, note: 'Observed in 3 consecutive reports' },
        explore: {
          sensors: [sample.sensors[1].mac, sample.sensors[0].mac],
          metric: 'temperature',
          start: now - 86400,
          end: now,
          marker: now - 21600,
          occurrences: 3,
        },
        visualization: {
          type: 'overnight_cooling',
          metric: 'temperature',
          sensors: [sample.sensors[1].mac],
          evidenceIds: ['e1'],
          title: 'Bedroom overnight cooling curves',
          highlight: 'overnight',
        },
      },
    ],
  }

  let analyzeCalls = 0
  let previewCalls = 0
  let vizCalls = 0

  await page.route('**/api/overview', (route) => route.fulfill({ json: overview }))
  await page.route('**/api/history?*', (route) => route.fulfill({ json: sample.series }))
  await page.route('**/api/explore?*', (route) =>
    route.fulfill({ json: demoTracks({ start: now - 86400, end: now }, now) }),
  )
  await page.route('**/api/analyze/preview', (route) => {
    previewCalls++
    return route.fulfill({
      json: {
        scope: savedReport.scope,
        sensors: savedReport.sensors,
        coverage: savedReport.coverage,
        missingSensors: [],
        evidenceCount: 6,
        payloadBytes: 4200,
        durationSecs: 86400,
        model: 'gpt-5.6-luna',
        effort: 'low',
        willSave: true,
        isAdmin: true,
        recordOnChange: false,
        aiAvailable: true,
      },
    })
  })
  await page.route('**/api/analyze/visualization', async (route) => {
    vizCalls++
    const body = JSON.parse(route.request().postData() || '{}')
    return route.fulfill({
      json: {
        type: body.type,
        metric: body.metric || 'temperature',
        unit: '°C',
        timezone: 'Europe/Helsinki',
        start: now - 86400,
        end: now,
        sensors: savedReport.sensors,
        expired: false,
        note: 'Calculated locally from SQLite.',
        data:
          body.type === 'overnight_cooling'
            ? {
                sensorMac: sample.sensors[1].mac,
                sensorLabel: 'Bedroom',
                nights: [
                  {
                    date: '2026-12-12',
                    start: now - 28800,
                    end: now,
                    qualifying: true,
                    tempChange: -2.1,
                    ratePerHour: -0.26,
                    coveragePct: 98.4,
                    points: [
                      { offsetMin: 0, abs: 21.5, rel: 0 },
                      { offsetMin: 240, abs: 20.1, rel: -1.4 },
                      { offsetMin: 465, abs: 19.4, rel: -2.1 },
                    ],
                  },
                ],
                median: [
                  { offsetMin: 0, absMed: 21.5, relMed: 0 },
                  { offsetMin: 465, absMed: 19.4, relMed: -2.1 },
                ],
                stats: {
                  qualifying: 1,
                  total: 1,
                  meanChange: -2.1,
                  medianChange: -2.1,
                  maxCooling: -2.1,
                  meanRate: -0.26,
                },
              }
            : {
                sensorLabel: 'Bedroom',
                mode: 'lines',
                qualifyingPeriods: 2,
                points: [
                  {
                    t: now - 86400,
                    label: 'Start',
                    focus: 21.0,
                    median: 20.5,
                    min: 20.0,
                    max: 21.0,
                    count: 2,
                  },
                  {
                    t: now,
                    label: 'End',
                    focus: 19.4,
                    median: 20.4,
                    min: 20.0,
                    max: 20.8,
                    count: 2,
                    excursion: 'below',
                  },
                ],
                individualLines: [],
              },
      },
    })
  })
  await page.route('**/analyze', (route) => {
    analyzeCalls++
    return route.fulfill({ json: savedReport })
  })
  await page.route('**/api/analysis/reports?*', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: 'rep-1',
            createdAt: now - 300,
            focusStart: now - 86400,
            focusEnd: now,
            timezone: 'Europe/Helsinki',
            objective: 'heating',
            question: 'Which room cools faster overnight?',
            windowKey: 'custom',
            model: 'gpt-5.6-luna',
            reasoningEffort: 'low',
            analysis: savedReport.analysis,
            sensorCount: 2,
            sensors: ['Living room', 'Bedroom'],
            noteworthyCount: 1,
            unusualCount: 0,
            positiveCount: 0,
            deviation: true,
          },
          {
            id: 'rep-0',
            createdAt: now - 7 * 86400,
            focusStart: now - 8 * 86400,
            focusEnd: now - 7 * 86400,
            timezone: 'Europe/Helsinki',
            objective: 'heating',
            windowKey: 'week',
            model: 'gpt-5.6-luna',
            reasoningEffort: 'low',
            analysis: 'Earlier weekly baseline report.',
            sensorCount: 2,
            sensors: ['Living room', 'Bedroom'],
            noteworthyCount: 1,
            unusualCount: 0,
            positiveCount: 0,
            deviation: false,
          },
        ],
        total: 2,
        limit: 12,
        offset: 0,
      },
    }),
  )
  await page.route('**/api/analysis/reports/rep-1', (route) => route.fulfill({ json: savedReport }))
  await page.route('**/api/analysis/compare?*', (route) =>
    route.fulfill({
      json: {
        reportA: { ...savedReport, id: 'rep-0', analysis: 'Earlier weekly baseline report.' },
        reportB: savedReport,
        compatible: true,
        warnings: [],
        sharedSensors: [
          {
            mac: sample.sensors[1].mac,
            label: 'Bedroom',
            tempMeanA: 20.8,
            tempMeanB: 20.1,
            tempMeanDelta: -0.7,
            humMeanA: 48.0,
            humMeanB: 51.0,
            humMeanDelta: 3.0,
            overnightA: -1.4,
            overnightB: -2.1,
            eventsPerDayA: 0.5,
            eventsPerDayB: 1.0,
            eventsPerDayDelta: 0.5,
            coverageA: 99.0,
            coverageB: 98.4,
            coverageDelta: -0.6,
          },
        ],
        findingDiffs: [
          {
            category: 'overnight_cooling',
            sensor: 'Bedroom',
            status: 'persistent',
            titleA: 'Overnight cooling',
            titleB: 'Faster overnight cooling in Bedroom',
          },
        ],
      },
    }),
  )

  // 1. Start in Explore -> select range -> send to Analysis Studio -> ZERO AI requests!
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto('/explore')
  await page.getByRole('button', { name: 'Analyze range' }).click()
  await expect(page.getByRole('region', { name: 'Analyze range selection' })).toBeVisible()
  await page.getByRole('button', { name: 'Review & analyze' }).click()

  await expect(page.getByRole('heading', { name: 'Analysis', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Scope review' })).toBeVisible()
  expect(previewCalls).toBeGreaterThanOrEqual(1)
  expect(analyzeCalls).toBe(0)

  // 2. Select objective, ask a question, and explicitly submit -> exactly ONE AI request!
  await page.getByLabel('Analysis focus').selectOption('heating')
  await page.getByRole('button', { name: 'Analyze', exact: true }).click()
  await expect(page.getByText('Faster overnight cooling in Bedroom')).toBeVisible()
  await expect(page.getByText(/Recurring.*3 reports/)).toBeVisible()
  expect(analyzeCalls).toBe(1)

  // 3. Expand inline finding visualization (local, 0 extra AI requests!).
  await page.getByRole('button', { name: 'Show chart' }).click()
  await expect(page.getByText('Bedroom overnight cooling curves')).toBeVisible()
  expect(vizCalls).toBeGreaterThanOrEqual(1)
  expect(analyzeCalls).toBe(1)

  // 4. View in Explore -> Back to analysis restores report without triggering another AI request!
  await page.getByRole('button', { name: /View in Explore/ }).click()
  await expect(page.getByText(/Investigating finding:/)).toBeVisible()
  await page.getByRole('button', { name: 'Back to analysis' }).click()
  await expect(page.getByText('Faster overnight cooling in Bedroom')).toBeVisible()
  expect(analyzeCalls).toBe(1)

  // 5. Charts, History & Compare tabs make zero AI requests.
  await page.getByRole('tab', { name: 'Charts' }).click()
  await expect(page.getByRole('region', { name: 'Local charts' })).toBeVisible()
  await page.getByRole('tab', { name: 'History' }).click()
  await expect(page.getByText('Earlier weekly baseline report.')).toBeVisible()
  await page.getByRole('tab', { name: 'Compare' }).click()
  await page.getByLabel('First report').selectOption('rep-0')
  await page.getByLabel('Second report').selectOption('rep-1')
  await page.getByRole('button', { name: 'Compare locally' }).click()
  await expect(page.getByText('Finding changes')).toBeVisible()
  expect(analyzeCalls).toBe(1)

  // 6. Responsive widths check (320px, 390px, 768px) with zero horizontal overflow.
  await page.getByRole('tab', { name: 'Report' }).click()
  for (const width of [320, 390, 768]) {
    await page.setViewportSize({ width, height: 844 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
  }
})

test('Analysis page and nav link are hidden from logged-out visitors', async ({ page }) => {
  const now = nowSeconds()
  const sample = preview(now - 86400, now, 'temperature')
  const overview: Schema['Overview'] = {
    sensors: sample.sensors,
    ai: true,
    enabled: true,
    stale: 600,
    inactive_hours: 24,
    archive_days: 7,
    csrf: '',
    now,
  }
  await page.route('**/api/overview', (route) => route.fulfill({ json: overview }))
  await page.route('**/api/history?*', (route) => route.fulfill({ json: sample.series }))
  await page.route('**/api/explore?*', (route) =>
    route.fulfill({ json: demoTracks({ start: now - 86400, end: now }, now) }),
  )

  await page.goto('/')
  await expect(
    page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Analysis' }),
  ).toHaveCount(0)

  await page.goto('/explore')
  await expect(page.getByRole('button', { name: 'Analyze range' })).toHaveCount(0)

  await page.goto('/analysis')
  await expect(page.getByRole('heading', { name: 'Sign in required' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Sign in under Settings' })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'Charts' })).toHaveCount(0)
})

test('Settings analysis context editor stays collapsed by default and saves sensor metadata', async ({
  page,
}) => {
  const now = nowSeconds()
  const sample = preview(now - 86400, now, 'temperature')
  let savedPayload: { sensors?: Schema['SensorConfig'][] } = {}
  const overview: Schema['Overview'] = {
    sensors: sample.sensors.slice(0, 1),
    ai: true,
    enabled: true,
    stale: 600,
    inactive_hours: 24,
    archive_days: 7,
    csrf: 'csrf-token',
    now,
  }
  const mac = sample.sensors[0].mac
  const adminData: Schema['Admin'] = {
    samples: 120,
    oldest: now - 86400,
    bytes: 65536,
    reportCount: 2,
    gatewayAuthRequired: false,
    gateways: [{ mac: 'GW', lastPost: now - 10, lastAuthorization: false }],
    activity: [{ mac, first: now - 86400, last: now - 10, samples: 120 }],
    settings: {
      gateways: ['GW'],
      retention: 365,
      record_interval_seconds: 0,
      record_on_change: false,
      max_interval_seconds: 300,
      temperature_change: 0.1,
      humidity_change: 0.5,
      pressure_change: 0.05,
      acceleration_change: 0.2,
      stale: 600,
      inactive_hours: 24,
      archive_days: 7,
      site: 'Test home',
      model: 'gpt-5.6-luna',
      effort: 'low',
      auto_save_analyses: true,
      analysis_retention: 180,
      sensors: [
        {
          mac,
          name: 'Bedroom',
          position: 0,
          hidden: false,
          pinned: false,
          location_type: '',
          description: '',
          temp_min: null,
          temp_max: null,
          humidity_min: null,
          humidity_max: null,
          movement_expected: null,
        },
      ],
    },
  }

  await page.route('**/api/overview', (route) => route.fulfill({ json: overview }))
  await page.route('**/api/admin', (route) => route.fulfill({ json: adminData }))
  await page.route('**/api/admin/settings', async (route) => {
    savedPayload = JSON.parse(route.request().postData() || '{}')
    return route.fulfill({ json: { ok: true } })
  })

  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/settings')
  const editBtn = page.getByRole('button', { name: 'Edit analysis context for ' + mac })
  await expect(editBtn).toBeVisible()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await editBtn.click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toBeVisible()
  await dialog.getByLabel('Location type ' + mac).selectOption('bedroom')
  await dialog.getByLabel('Movement expected ' + mac).selectOption('false')
  await dialog.getByLabel('Description ' + mac).fill('Upstairs north-facing bedroom.')
  await dialog.getByLabel('Minimum expected temperature ' + mac).fill('18')
  await dialog.getByLabel('Maximum expected temperature ' + mac).fill('23')
  await dialog.getByLabel('Maximum expected humidity ' + mac).fill('60')
  await dialog.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.getByText(/Bedroom, 18 to 23 °C/)).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390)
  await page.getByRole('button', { name: 'Save changes' }).click()
  await expect(page.getByText('Settings saved')).toBeVisible()
  const savedSensor = savedPayload.sensors![0]
  expect(savedSensor.location_type).toBe('bedroom')
  expect(savedSensor.description).toBe('Upstairs north-facing bedroom.')
  expect(savedSensor.temp_min).toBe(18)
  expect(savedSensor.temp_max).toBe(23)
  expect(savedSensor.humidity_min).toBeNull()
  expect(savedSensor.humidity_max).toBe(60)
  expect(savedSensor.movement_expected).toBe(false)
})
