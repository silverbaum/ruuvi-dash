import { demoTracks } from '../src/explore.ts'
import { test, expect } from '@playwright/test'
import { preview, nowSeconds, type Schema } from '../src/data.ts'

test('analysis disclosure submits once, keeps the password out of headers and renders the result', async ({
  page,
}) => {
  const now = nowSeconds()
  const sample = preview(now - 86400, now, 'temperature')
  const data: Schema['Overview'] = {
    sensors: sample.sensors.map((s) => ({ ...s, gateway: 1 })),
    ai: true,
    enabled: true,
    stale: 600,
    inactive_days: 7,
    hide_inactive: true,
    gateways: [{ id: 1, name: 'Home' }],
    csrf: '',
    now,
  }
  let count = 0
  await page.route('**/api/overview', (route) => route.fulfill({ json: data }))
  await page.route('**/api/history?*', (route) => route.fulfill({ json: sample.series }))
  await page.route('**/analyze?*', (route) => {
    count++
    const timezone = new URL(route.request().url()).searchParams.get('timezone')
    return route.fulfill({
      json: {
        analysis: 'Humidity rose in the bedroom.',
        deviation: true,
        timezone,
        asOf: now,
        quality: 'Some baseline readings are missing.',
        coverage: [{ sensor: 'Bedroom', focus: 98.5, baseline: 62, longestGap: 54, fresh: false }],
        findings: [
          {
            title: 'Overnight rise',
            importance: 'unusual',
            confidence: 'high',
            evidence: 'Humidity rose by 12 percentage points.',
            explanation: 'Ventilation may have changed.',
            recommendation: 'Check the window.',
          },
          {
            title: 'Stable temperature',
            importance: 'positive',
            confidence: 'medium',
            evidence: 'Temperature stayed near 21 °C.',
            explanation: null,
            recommendation: null,
          },
        ],
      },
    })
  })
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto('/')
  const disclosure = page.getByRole('button', { name: 'AI analysis' })
  await expect(disclosure).toHaveAttribute('aria-expanded', 'false')
  await disclosure.click()
  const input = page.getByLabel('Password')
  await expect(input).toHaveCSS('font-size', '16px')
  expect((await input.boundingBox())!.height).toBeGreaterThanOrEqual(44)
  await page.getByLabel('Analysis window').selectOption('hour')
  await expect(page.getByText(/^Compared with .*hour/)).toBeVisible()
  await input.fill('ä☀')
  expect(count).toBe(0)
  const pending = page.waitForRequest('**/analyze?window=hour&timezone=*')
  await page.getByRole('button', { name: 'Analyze', exact: true }).click()
  const req = await pending
  expect(req.method()).toBe('POST')
  expect(req.headers()).not.toHaveProperty('password')
  expect(new URLSearchParams(req.postData()!).get('password')).toBe('ä☀')
  await expect(page.locator('.result')).toContainText('Humidity rose')
  expect(new URL(req.url()).searchParams.get('timezone')).toBe(
    await page.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone),
  )
  await expect(page.getByText('High confidence', { exact: false })).toBeVisible()
  await expect(page.getByText(/Check the window/)).toBeVisible()
  await expect(page.getByText(/Some baseline/)).toBeVisible()
  await page.getByText('Stable temperature').click()
  await expect(page.getByText(/Temperature stayed/)).toBeVisible()
  await expect(page.locator('.evidence').getByText('Try', { exact: true })).toHaveCount(1)
  await page.getByText('Data coverage').click()
  await expect(page.locator('.coverage li')).toContainText('Offline')
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(375)
  await page.setViewportSize({ width: 1280, height: 900 })
  await expect(page.getByText('98.5%')).toBeVisible()
  await page.getByLabel('Analysis window').selectOption('month')
  await expect(page.locator('.result')).toHaveCount(0)
  await expect(input).toHaveValue('')
  expect(count).toBe(1)
})

test('chart and cards handle missing samples, stale sensors and long labels', async ({ page }) => {
  const now = nowSeconds()
  const sample = preview(now - 86400, now, 'pressure')
  sample.sensors[0].name = 'North-facing bedroom over the old garage'
  sample.sensors[0].latest.time = now - 7200
  Object.assign(sample.sensors[0].latest, { accelX: 0, accelY: null, accelZ: -1.25, acceleration: null })
  const data: Schema['Overview'] = {
    sensors: sample.sensors.map((s) => ({ ...s, gateway: 1 })),
    ai: false,
    enabled: false,
    stale: 600,
    inactive_days: 7,
    hide_inactive: true,
    gateways: [{ id: 1, name: 'Home' }],
    csrf: '',
    now,
  }
  await page.route('**/api/overview', (route) => route.fulfill({ json: data }))
  await page.route('**/api/history?*', (route) =>
    route.fulfill({ json: route.request().url().includes('metric=pressure') ? sample.series : {} }),
  )
  await page.goto('/')
  await expect(page.locator('.card').getByText('2h ago')).toBeVisible()
  await expect(page.locator('.acceleration .late')).toHaveText('2h ago')
  const first = page.locator('.acceleration li').first()
  await expect(first.locator('.axis span')).toHaveText(['0.000', '—', '-1.250'])
  await expect(first.locator('.total b')).toHaveText('—')
  await expect(page.locator('.card.offline')).toHaveCount(1)
  await expect(page.getByText('No readings', { exact: true })).toBeVisible()
  await page.getByLabel('Metric').selectOption('pressure')
  await expect(page.locator('.lines path')).toHaveCount(4)
  async function checkWidths() {
    for (const width of [320, 390, 768, 1400]) {
      await page.setViewportSize({ width, height: 900 })
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    }
  }
  await checkWidths()
  await page.route('**/api/explore?*', (route) =>
    route.fulfill({ json: demoTracks({ start: now - 86400, end: now }, now) }),
  )
  await page.getByLabel('Open in Explore').click()
  await expect(page.locator('tbody tr')).toHaveCount(4)
  await checkWidths()
  await page.getByLabel('Custom time range').click()
  await page.getByLabel('From').fill('')
  await expect(page.getByRole('alert')).toBeVisible()
  await page.getByLabel('Custom time range').click()
  await expect(page.getByRole('alert')).toHaveCount(0)
})

test('3D view loads on demand and supports orbit, reset, sensor changes and live readings', async ({
  page,
}, info) => {
  const now = nowSeconds()
  const sample = preview(now - 86400, now, 'temperature')
  Object.assign(sample.sensors[0].latest, { accelX: 0, accelY: 0, accelZ: 1, acceleration: 1 })
  Object.assign(sample.sensors[1].latest, { accelX: 0, accelY: null, accelZ: 1, acceleration: null })
  const data: Schema['Overview'] = {
    sensors: sample.sensors.map((s) => ({ ...s, gateway: 1 })),
    ai: false,
    enabled: false,
    stale: 600,
    inactive_days: 7,
    hide_inactive: true,
    gateways: [{ id: 1, name: 'Home' }],
    csrf: '',
    now,
  }
  await page.route('**/api/overview', (route) => route.fulfill({ json: data }))
  await page.route('**/api/history?*', (route) => route.fulfill({ json: sample.series }))
  const chunks: string[] = []
  page.on('request', (req) => {
    if (req.url().includes('/Orientation-')) chunks.push(req.url())
  })
  await page.goto('/')
  const toggle = page.getByRole('button', { name: '3D view' })
  await expect(toggle).toBeVisible()
  expect(chunks).toHaveLength(0)
  await toggle.click()
  const viewer = page.locator('.viewer')
  const orbit = page.getByRole('slider', { name: 'Rotate 3D view' })
  await expect(orbit).toBeVisible()
  expect(chunks.filter((url) => url.endsWith('.js'))).toHaveLength(1)
  await expect(viewer).toContainText('0.0°')
  await page.evaluate(() => document.fonts.ready)
  await viewer.screenshot({ path: info.outputPath('flat.png') })
  const select = page.getByLabel('3D sensor')
  await select.selectOption({ label: 'Balcony' })
  await viewer.screenshot({ path: info.outputPath('tilt.png') })
  const initial = await orbit.getAttribute('aria-valuetext')
  await orbit.press('ArrowRight')
  await expect(orbit).not.toHaveAttribute('aria-valuetext', initial!)
  await page.getByLabel('Reset camera').click()
  await expect(orbit).toHaveAttribute('aria-valuetext', initial!)
  await orbit.scrollIntoViewIfNeeded()
  const box = (await orbit.boundingBox())!
  await page.mouse.move(box.x + 80, box.y + 60)
  await page.mouse.down()
  await page.mouse.move(box.x + 195, box.y + 95, { steps: 5 })
  await page.mouse.up()
  await expect(orbit).not.toHaveAttribute('aria-valuetext', initial!)
  await page.getByLabel('Reset camera').click()
  await page.getByRole('button', { name: 'Vector', exact: true }).click()
  await expect(viewer).toContainText('Includes gravity')
  await viewer.screenshot({ path: info.outputPath('vector.png') })
  await page.getByRole('button', { name: 'Tilt', exact: true }).click()
  for (const width of [320, 390, 768, 1024]) {
    await page.setViewportSize({ width, height: 900 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    if (width === 390) await viewer.screenshot({ path: info.outputPath('mobile.png') })
  }
  await select.selectOption({ label: 'Bedroom' })
  await expect(viewer).toContainText('All three axes')
  await expect(orbit).toHaveCount(0)
  await select.selectOption({ label: 'Living room' })
  Object.assign(sample.sensors[0].latest, { accelZ: -1 })
  await page.evaluate(() => window.dispatchEvent(new Event('online')))
  await expect(viewer).toContainText('180.0°')
  await page.getByLabel('Toggle color theme').click()
  await viewer.screenshot({ path: info.outputPath('inverted.png') })
  Object.assign(sample.sensors[0].latest, { accelZ: 2, acceleration: 2 })
  await page.evaluate(() => window.dispatchEvent(new Event('online')))
  await expect(viewer).toContainText('2.000 g')
  await expect(page.getByRole('button', { name: 'Tilt', exact: true })).toBeDisabled()
  await expect(viewer).toContainText('No tilt this far from 1 g')
  await toggle.click()
  await expect(viewer).toHaveCount(0)
})

test('clearing a timeline marker preserves acceleration playback', async ({ page }, info) => {
  const now = nowSeconds()
  const sample = preview(now - 86400, now, 'temperature')
  const data: Schema['Overview'] = {
    sensors: sample.sensors.map((s) => ({ ...s, gateway: 1 })),
    ai: false,
    enabled: false,
    stale: 600,
    inactive_days: 7,
    hide_inactive: true,
    gateways: [{ id: 1, name: 'Home' }],
    csrf: '',
    now,
  }
  await page.route('**/api/overview', (route) => route.fulfill({ json: data }))
  await page.route('**/api/explore?*', (route) =>
    route.fulfill({ json: demoTracks({ start: now - 86400, end: now }, now) }),
  )
  await page.goto('/explore')
  const player = page.getByRole('region', { name: 'Acceleration playback' })
  const slider = player.getByLabel('Historical frame')
  const latest = player.getByRole('button', { name: 'Latest' })
  const clear = page.getByRole('button', { name: 'Clear marker' })
  const markers = page.locator('.lane .cursor')
  const event = page
    .getByRole('region', { name: 'Detected events' })
    .getByRole('button', { name: /Turned.*Bedroom/ })
  await expect(latest).toBeDisabled()
  await player.getByRole('button', { name: '3D view' }).click()
  await event.click()
  await expect(player.getByLabel('Playback sensor')).toHaveValue(sample.sensors[1].mac)
  await expect(markers).toHaveCount(5)
  await expect(slider).toHaveValue('124')
  const time = await player.locator('.player-title strong').innerText()
  const pose = await player.locator('.numbers').innerText()
  await clear.click()
  await expect(markers).toHaveCount(0)
  await expect(event).toHaveAttribute('aria-pressed', 'false')
  await expect(slider).toHaveValue('124')
  await expect(player.locator('.player-title strong')).toHaveText(time)
  expect(await player.locator('.numbers').innerText()).toBe(pose)
  await page.setViewportSize({ width: 390, height: 844 })
  await player.locator('.player').screenshot({ path: info.outputPath('controls.png') })
  await player.getByLabel('Previous frame').click()
  await clear.click()
  await expect(slider).toHaveValue('123')
  await page.locator('.lane.lead .surface').click()
  await expect(slider).toHaveValue('96')
  await player.getByLabel('Play history').click()
  await clear.click()
  const during = await slider.inputValue()
  await expect(slider).not.toHaveValue(during)
  await expect(markers).toHaveCount(0)
  await latest.click()
  await expect(slider).toHaveValue('192')
  await expect(latest).toBeDisabled()
  await expect(player.getByLabel('Play history')).toBeVisible()
})

test('demo playback keeps its pose, controls and time stable through motion and refresh', async ({
  page,
}) => {
  const now = 1797175468
  await page.clock.install({ time: new Date((now - 60) * 1000) })
  await page.clock.pauseAt(new Date(now * 1000))
  await page.route('**/api/overview', (route) =>
    route.fulfill({
      json: { sensors: [], now, stale: 600, inactive_days: 7, hide_inactive: true, gateways: [] },
    }),
  )
  await page.goto('/explore')
  await page.getByText('View demo').click()
  const player = page.getByRole('region', { name: 'Acceleration playback' })
  await player.getByRole('button', { name: '3D view' }).click()
  const tilt = player.getByRole('button', { name: 'Tilt', exact: true })
  await expect(tilt).toBeVisible()
  await page.evaluate(() => document.fonts.ready)
  const slider = player.getByLabel('Historical frame')
  const seek = (index: number) =>
    slider.evaluate((node: HTMLInputElement, value) => {
      node.valueAsNumber = value
      node.dispatchEvent(new Event('input', { bubbles: true }))
    }, index)
  const geometry = () =>
    player.evaluate((region) => {
      const box = (selector: string) => region.querySelector(selector)!.getBoundingClientRect()
      return [
        box('.player-title strong').x,
        box('.player-title button').x,
        box('.viewer').top - box('.player').top,
        box('.viewer').height,
        box('.values span + span').x,
      ]
    })
  const stamp = player.locator('.player-title strong')
  const latest = await stamp.innerText()
  await player.getByLabel('Playback speed').selectOption({ label: '10 fps' })
  await seek(0)
  const initial = await geometry()
  await seek(34)
  const face = player.locator('svg g[transform^="matrix"]')
  const tilted = await face.getAttribute('transform')
  await player.getByLabel('Play history').click()
  await page.clock.runFor(150)
  await expect(slider).toHaveValue('35')
  await expect(player.locator('.numbers')).toContainText('1.6°')
  const intermediate = await face.getAttribute('transform')
  expect(intermediate).not.toBe(tilted)
  await seek(35)
  expect(await face.getAttribute('transform')).not.toBe(intermediate)
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const flat = await face.getAttribute('transform')
  await seek(34)
  await player.getByLabel('Play history').click()
  await page.clock.runFor(100)
  expect(await face.getAttribute('transform')).toBe(flat)
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await seek(47)
  const reliable = await face.getAttribute('transform')
  await player.getByLabel('Play history').click()
  await page.clock.runFor(100)
  await expect(slider).toHaveValue('48')
  await expect(tilt).toHaveAttribute('aria-pressed', 'true')
  expect(await face.getAttribute('transform')).toBe(reliable)
  await expect(player.getByText(/Last known pose/)).toBeVisible()
  await expect(player.locator('.numbers')).toContainText('1.309 g')
  await expect(player.locator('.numbers')).toContainText('—')
  expect(await geometry()).toEqual(initial)
  await page.clock.runFor(100)
  await expect(player.locator('.numbers')).toContainText('1.3°')
  await seek(111)
  const next = await stamp.innerText()
  await seek(110)
  await page.clock.runFor(14500)
  await player.getByLabel('Play history').click()
  const before = await stamp.innerText()
  await page.clock.runFor(60)
  await expect(slider).toHaveValue('110')
  expect(await stamp.innerText()).toBe(before)
  expect(await geometry()).toEqual(initial)
  await page.clock.runFor(50)
  await expect(slider).toHaveValue('111')
  expect(await stamp.innerText()).toBe(next)
  await player.getByText('Latest', { exact: true }).click()
  await expect(slider).toHaveValue('192')
  await expect(stamp).not.toHaveText(latest)
  for (const width of [320, 390]) {
    await page.setViewportSize({ width, height: 844 })
    const mobile = await geometry()
    await seek(0)
    expect(await geometry()).toEqual(mobile)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    await seek(192)
  }
})

test('insecure pages never offer password entry', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(window, 'isSecureContext', { value: false }))
  await page.route('**/api/overview', async (route) => {
    const response = await route.fetch()
    await route.fulfill({ json: { ...(await response.json()), ai: true } })
  })
  await page.goto('/settings')
  await expect(page.getByText(/Open Settings over HTTPS/)).toBeVisible()
  await expect(page.locator('input[type=password]')).toHaveCount(0)
  await page.getByRole('link', { name: 'Overview' }).click()
  await page.getByRole('button', { name: 'AI analysis' }).click()
  await expect(page.getByText(/Open the dashboard over HTTPS/)).toBeVisible()
  await expect(page.locator('input[type=password]')).toHaveCount(0)
})

for (const [scenario, message] of [
  ['503', /server problem/i],
  ['connection reset', /check your network/i],
  ['no session', /allow cookies.*reload/i],
] as const) {
  test(`sign-in explains an overview response with ${scenario}`, async ({ page }) => {
    await page.goto('/settings')
    const password = page.getByLabel('Password')
    await password.fill('test ä☀')
    await page.route('**/api/overview', async (route) => {
      if (scenario === '503') return route.fulfill({ status: 503 })
      if (scenario === 'connection reset') return route.abort('connectionreset')
      const response = await route.fetch()
      await route.fulfill({ json: { ...(await response.json()), csrf: '' } })
    })
    const login = page.waitForResponse('**/api/login')
    await page.getByRole('button', { name: 'Sign in' }).click()
    expect((await login).ok()).toBe(true)
    const status = page.locator('.toast [role=status]')
    await expect(status).toHaveText(message)
    if (scenario !== 'no session') {
      await expect(status).not.toContainText(/cookies/i)
      await page.unroute('**/api/overview')
      await password.fill('test ä☀')
      await page.getByRole('button', { name: 'Sign in' }).click()
      await expect(page.getByLabel('Sign out')).toBeVisible()
    }
  })
}

test('logout clears overview analysis across tabs and back navigation', async ({ page, context }) => {
  await context.route('**/api/overview', async (route) => {
    const response = await route.fetch()
    await route.fulfill({ json: { ...(await response.json()), ai: true } })
  })
  await context.route('**/analyze?*', (route) =>
    route.fulfill({
      json: {
        analysis: 'Private analysis result',
        quality: 'Complete',
        coverage: [],
        findings: [],
        asOf: nowSeconds(),
        timezone: 'UTC',
      },
    }),
  )
  await page.goto('/settings')
  await page.getByLabel('Password').fill('test ä☀')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByLabel('Sign out')).toBeVisible()
  const second = await context.newPage()
  for (const tab of [page, second]) {
    await tab.goto('/')
    await tab.getByRole('button', { name: 'AI analysis' }).click()
    await tab.getByRole('button', { name: 'Analyze', exact: true }).click()
    await expect(tab.getByText('Private analysis result')).toBeVisible()
  }
  await page.getByRole('link', { name: 'Settings' }).click()
  await page.getByLabel('Sign out').click()
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
  await expect(second.getByText('Private analysis result')).toHaveCount(0)
  await page.goBack()
  for (const tab of [page, second]) {
    await tab.getByRole('button', { name: 'AI analysis' }).click()
    await expect(tab.getByLabel('Password')).toBeVisible()
    await expect(tab.getByText('Private analysis result')).toHaveCount(0)
  }
})
