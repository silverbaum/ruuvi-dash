import { test, expect } from '@playwright/test'

test('dashboard lifecycle against embedded server', async ({ page, request, context }, info) => {
  const errors: string[] = []
  page.on('pageerror', (err) => errors.push(err.message))
  let calls = 0
  page.on('request', (req) => {
    if (req.url().includes('/analyze')) calls++
  })
  await page.setViewportSize({ width: 1400, height: 940 })
  await page.goto('/')
  await expect(page.getByText('Live', { exact: true })).toBeVisible()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await expect(page.getByRole('button', { name: 'Copy gateway address' })).toContainText('/request')
  await page.screenshot({ path: info.outputPath('setup.png'), fullPage: true })
  await page.getByLabel('Collapse sidebar').click()
  await page.reload()
  await page.getByLabel('Expand sidebar').click()
  await page.getByText('View demo').click()
  await expect(page.locator('.card')).toHaveCount(4)
  const acceleration = page.getByRole('region', { name: 'Acceleration', exact: true })
  await expect(page.locator('.card').filter({ hasText: 'Acceleration' })).toHaveCount(0)
  await expect(acceleration.getByRole('listitem')).toHaveCount(4)
  await expect(acceleration.locator('.axis')).toHaveCount(12)
  await expect(page.locator('.spread')).toHaveCount(4)
  await expect(page.locator('.pin')).toHaveCount(4)
  await page.locator('tbody tr').first().hover()
  await expect(page.getByRole('tooltip')).toContainText('Max')
  await expect(page.getByRole('tooltip')).not.toContainText('Earlier period')
  await page.evaluate(() => document.fonts.ready)
  await page.mouse.move(0, 0)
  await page.screenshot({ path: info.outputPath('desktop.png'), fullPage: true })
  await page.getByLabel('Explore Living room').click()
  await expect(acceleration).toHaveCount(0)
  await expect(page.locator('tbody tr')).toHaveCount(1)
  await page.getByText('Show all').click()
  await expect(page.locator('tbody tr')).toHaveCount(4)
  await expect(page.locator('.lane')).toHaveCount(5)
  await expect(page.getByRole('group', { name: 'Dew point timeline' })).toBeVisible()
  await page.screenshot({ path: info.outputPath('explore.png'), fullPage: true })
  const log = page.getByRole('region', { name: 'Detected events' })
  await log.getByLabel('Filter events').selectOption('rotation')
  await log.getByRole('button', { name: /Turned.*Bedroom/ }).click()
  await expect(page.locator('.lane .cursor')).toHaveCount(5)
  const playback = page.getByRole('region', { name: 'Acceleration playback' })
  await expect(playback.getByLabel('Playback sensor')).toHaveValue('C4:32:18:00:AA:01')
  await page.getByText('Go to playback').click()
  await playback.getByRole('button', { name: '3D view' }).click()
  await expect(playback.locator('.viewer')).toBeVisible()
  const slider = playback.getByLabel('Historical frame')
  const after = await slider.inputValue()
  await playback.getByLabel('Previous frame').click()
  await expect(slider).toHaveValue(String(Number(after) - 1))
  await playback.getByLabel('Play history').click()
  await expect(slider).not.toHaveValue(String(Number(after) - 1))
  await playback.getByLabel('Pause playback').click()
  await playback.screenshot({ path: info.outputPath('playback.png') })
  await page.getByLabel('Compare periods').selectOption('previous')
  await expect(page.locator('.lane.lead .baseline')).toHaveCount(4)
  await expect(page.locator('.summary td small')).toHaveCount(12)
  const tip = page.getByRole('tooltip')
  await page.locator('tbody tr').nth(2).hover()
  await expect(tip).toContainText('Balcony')
  await expect(tip).toContainText('Earlier period')
  await expect(tip.locator('.when')).toHaveCount(4)
  await page.keyboard.press('Escape')
  await expect(tip).toHaveCount(0)
  await page.mouse.move(0, 0)
  await page.getByRole('button', { name: 'Highs and lows, Kitchen' }).focus()
  await expect(tip).toContainText('Kitchen')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByRole('button', { name: 'Highs and lows, Living room' }).click()
  await expect(tip).toContainText('Living room')
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390)
  await page.locator('h1').click()
  await expect(tip).toHaveCount(0)
  await page.evaluate(() => window.scrollTo(0, 0))
  await page.screenshot({ path: info.outputPath('explore-phone.png'), fullPage: true })
  await page.setViewportSize({ width: 1400, height: 940 })
  await page.getByLabel('Compare periods').selectOption('custom')
  await expect(page.getByLabel('Compare from')).toBeVisible()
  await page.getByLabel('Compare periods').selectOption('day')
  await expect(page.getByRole('button', { name: 'Custom time range' })).toBeVisible()
  await expect(page.locator('.lane.lead .baseline')).toHaveCount(4)
  await page.getByLabel('Compare periods').selectOption('week')
  await expect(page.getByLabel('Compare periods')).toHaveValue('week')
  await page.getByLabel('Compare periods').selectOption('off')
  await page.getByLabel('Metric').selectOption('humidity')
  await page.getByText('7d', { exact: true }).click()
  await expect(page.getByText('7d', { exact: true })).toHaveClass(/selected/)
  await page.locator('.legend').getByRole('button', { name: 'Bedroom', exact: true }).click()
  await expect(page.locator('.spread')).toHaveCount(3)
  await page.getByText('Show all').click()
  await page.locator('.plot').hover()
  await expect(page.locator('.tooltip')).toContainText('%')
  await page.getByLabel('Custom time range').click()
  await expect(page.getByLabel('From')).toBeVisible()
  await page.getByRole('link', { name: 'Overview' }).click()
  await page.getByLabel('Metric').selectOption('temperature')
  await page.getByText('24h', { exact: true }).click()
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390)
  await page.screenshot({ path: info.outputPath('phone.png'), fullPage: true })
  await page.getByLabel('Metric').selectOption('acceleration')
  await expect(page.getByText('24h', { exact: true })).toHaveClass(/selected/)
  await expect(page.locator('.end-point')).toHaveCount(4)
  await page.screenshot({ path: info.outputPath('acceleration.png'), fullPage: true })
  await page.getByLabel('Metric').selectOption('temperature')
  await page.getByLabel('Toggle color theme').click()
  await page.screenshot({ path: info.outputPath('light.png'), fullPage: true })
  await page.getByLabel('Toggle color theme').click()
  await page.getByText('Exit demo').click()
  await expect(page.getByText('Waiting for sensors')).toBeVisible()
  const now = Math.floor(Date.now() / 1000)
  const send = async (
    timestamp: number,
    temperature: number,
    axes: Partial<Record<'accelX' | 'accelY' | 'accelZ', number | null>> = {},
  ) => {
    const res = await request.post('/request', {
      data: {
        data: {
          gw_mac: 'GW',
          tags: { AA: { id: 'AA', temperature, humidity: 43.1, pressure: 101325, timestamp, ...axes } },
        },
      },
    })
    expect(res.status()).toBe(200)
  }
  await send(now - 180, 19.5)
  await expect(page.locator('.card')).toContainText('19.5')
  await expect(acceleration).toHaveCount(0)
  await context.setOffline(true)
  await expect(page.getByText('Connecting')).toBeVisible({ timeout: 8000 })
  await send(now - 60, 22.4, { accelX: 0, accelY: -0.6, accelZ: 0.8 })
  await context.setOffline(false)
  await expect(page.locator('.card')).toContainText('22.4', { timeout: 10000 })
  await expect(acceleration.locator('.total')).toContainText('1.000')
  await expect(acceleration.locator('.axis span')).toHaveText(['0.000', '-0.600', '0.800'])
  await acceleration.getByRole('button', { name: '3D view' }).click()
  await expect(acceleration.locator('.viewer')).toContainText('36.9°')
  await send(now - 130, 17, { accelX: -0.5, accelZ: null })
  await expect(page.locator('.card')).toContainText('Dew point')
  await page.getByLabel('Explore AA').click()
  await log.getByRole('button', { name: /Temperature drop/ }).click()
  await expect(page.locator('.selection')).toContainText('-2.5 °C')
  await playback.getByRole('button', { name: '3D view' }).click()
  await expect(playback.locator('.viewer')).toContainText('36.9°')
  await page.getByLabel('Metric').selectOption('dewPoint')
  await expect(page.locator('tbody tr')).toHaveCount(1)
  for (const [metric, mean, count] of [
    ['dewPoint', '', 3],
    ['acceleration', '1.000', 1],
    ['accelX', '-0.250', 2],
    ['accelY', '-0.600', 1],
    ['accelZ', '0.800', 1],
  ] as const) {
    const history = await request.get(
      `/api/history?metric=${metric}&start=${now - 86400}&end=${now + 60}&points=1`,
    )
    const buckets = (await history.json()).AA as { count: number }[]
    expect(buckets.reduce((sum, bucket) => sum + bucket.count, 0)).toBe(count)
    await page.getByLabel('Metric').selectOption(metric)
    await expect(page.locator('tbody tr td').nth(2)).toContainText(mean)
  }
  await page.getByRole('link', { name: 'Settings' }).click()
  await page.getByLabel('Password').fill('test ä☀')
  await page.getByRole('button', { name: 'Sign in' }).click()
  const tab = (name: string) => page.getByRole('tab', { name, exact: true }).click()
  const interval = page.getByLabel(/^Every \(seconds\)/)
  await expect(page.getByText('Save changes')).toHaveCount(0)
  await page.getByLabel('Name AA').fill('Office')
  await tab('Data')
  await expect(interval).toHaveValue('0')
  await interval.fill('60')
  await tab('Gateways')
  const gateways = page.locator('.gateways li')
  await expect(gateways).toHaveCount(1)
  await expect(gateways).not.toContainText('authorization')
  await page.getByLabel('Gateway MAC').fill('gw2')
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(gateways).toHaveCount(2)
  await page.getByLabel('Name gateway GW2').fill('Cabin')
  await page.getByText('Save changes').click()
  await expect(page.getByText('Saved', { exact: true })).toBeVisible()
  await expect(page.getByText('Save changes')).toHaveCount(0)
  await page.getByText('Saved', { exact: true }).click()
  expect(
    (
      await request.post('/request', {
        data: { data: { gw_mac: 'gw2', tags: {} } },
      })
    ).status(),
  ).toBe(200)
  expect(
    (
      await request.post('/request', {
        data: { data: { gw_mac: 'other', tags: {} } },
      })
    ).status(),
  ).toBe(403)
  await page.evaluate(() => window.scrollTo(0, 0))
  await page.screenshot({ path: info.outputPath('admin.png'), fullPage: true })
  await page.reload()
  await expect(page.getByLabel('Name AA')).toHaveValue('Office')
  for (const name of ['Energy', 'Gateways', 'AI', 'Data', 'Sensors']) {
    await tab(name)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390)
  }
  await tab('Data')
  await expect(interval).toHaveValue('60')
  await interval.fill('0')
  await tab('Gateways')
  await expect(gateways).toHaveCount(2)
  await expect(page.getByLabel('Name gateway GW2')).toHaveValue('Cabin')
  page.once('dialog', (dialog) => dialog.accept())
  await page.getByLabel('Remove gateway GW2').click()
  await page.getByText('Save changes').click()
  await expect(page.getByText('Saved', { exact: true })).toBeVisible()
  await expect(gateways).toHaveCount(1)
  expect(
    (
      await request.post('/request', {
        data: { data: { gw_mac: 'gw2', tags: {} } },
      })
    ).status(),
  ).toBe(403)
  await tab('Data')
  const download = page.waitForEvent('download')
  await page.getByText('Download backup').click()
  expect((await download).suggestedFilename()).toMatch(/\.db$/)
  await page.getByRole('link', { name: 'Overview' }).click()
  await expect(page.locator('.card')).toContainText('Office')
  await expect(page.locator('.card')).toContainText('22.4')
  await page.getByLabel('Toggle color theme').click()
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
  await expect(page.getByText('AI analysis')).toHaveCount(0)
  expect(calls).toBe(0)
  await page.getByRole('link', { name: 'Settings' }).click()
  await tab('AI')
  await expect(page.getByText(/Set OPENAI_API_KEY/)).toBeVisible()
  await tab('Data')
  await page.getByLabel('Older than (days)').fill('0')
  await page.getByRole('button', { name: 'Delete…' }).click()
  await expect(page.getByText(/^Delete 3 readings from before/)).toBeVisible()
  await expect(page.locator('.facts')).toContainText(/Readings\s*3/)
  await page.getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(page.getByText('3 readings deleted')).toBeVisible()
  await expect(page.locator('.facts')).toContainText(/Readings\s*0/)
  await page.getByLabel('Sign out').click()
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
  expect(errors).toEqual([])
})

test('temporary sensors in Overview, Explore and Settings', async ({ page, request }, info) => {
  const now = Math.floor(Date.now() / 1000)
  async function send(ages: Record<string, number>) {
    const tags = Object.fromEntries(
      Object.entries(ages).map(([id, age]) => [
        id,
        {
          id,
          timestamp: now - age,
          temperature: 22,
          humidity: 43,
          pressure: 101325,
          accelX: 0,
          accelY: 0,
          accelZ: 1,
        },
      ]),
    )
    const response = await request.post('/request', {
      headers: { Authorization: 'test-gateway' },
      data: { data: { gw_mac: 'GW', tags } },
    })
    expect(response.status()).toBe(200)
  }
  const day = 86400
  await send({ AA: 10, Porch: 3600, Travel: 2 * day, Shed: 10 * day })
  await page.goto('/')
  const cards = page.locator('.card')
  const explore = page.getByRole('link', { name: 'Explore' })
  const overview = page.getByRole('link', { name: 'Overview' })
  const settings = page.getByRole('link', { name: 'Settings' })
  await expect(cards).toHaveCount(3)
  await expect(page.getByRole('tab')).toHaveCount(0)
  await expect(page.locator('.card.offline')).toHaveCount(2)
  await expect(page.getByText('Active', { exact: true })).toHaveCount(0)
  await expect(page.locator('.acceleration li')).toHaveCount(3)
  await page.setViewportSize({ width: 320, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  await page.screenshot({ path: info.outputPath('offline.png'), fullPage: true })
  await page.getByLabel('Explore Travel').click()
  await page.getByText('7d', { exact: true }).click()
  await expect(page.locator('tbody tr')).toContainText('Travel')
  // Without a marker, the timeline starts with its buttons and keeps no empty row.
  await expect(page.locator('.timeline .selection')).toHaveCount(0)
  expect((await page.locator('.timeline .heading-row').boundingBox())!.height).toBeLessThan(45)
  await page.getByText('24h', { exact: true }).click()
  await expect(page.locator('.legend')).not.toContainText('Travel')
  await expect(page.locator('.legend')).not.toContainText('Shed')
  await page.getByText('30d', { exact: true }).click()
  await expect(page.locator('.legend')).toContainText('Shed')
  await page.getByText('Show all').click()
  await expect(page.locator('tbody tr')).toHaveCount(4)
  await settings.click()
  await page.getByLabel('Password').fill('test ä☀')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await page.getByRole('tab', { name: 'Gateways' }).click()
  await expect(page.getByText(/sends authorization/)).toBeVisible()
  await page.getByRole('tab', { name: 'Sensors' }).click()
  const items = page.locator('.sensor-item')
  const item = (mac: string) => page.locator(`.sensor-item[data-mac="${mac}"]`)
  await expect(items).toHaveCount(4)
  await expect(item('Shed').locator('time')).toHaveAttribute(
    'datetime',
    new Date((now - 10 * day) * 1000).toISOString(),
  )
  await page.getByLabel('Edit Shed').click()
  await expect(item('Shed')).toContainText('1 reading')
  await expect(page.getByText('Forget', { exact: true })).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  await page.setViewportSize({ width: 1400, height: 940 })
  await page.screenshot({ path: info.outputPath('inventory.png'), fullPage: true })
  const filter = page.getByLabel('Filter sensors')
  await filter.selectOption('Inactive')
  await expect(items).toHaveCount(1)
  await item('Shed').getByText('History').click()
  await expect(page.locator('tbody tr')).toContainText('Shed')
  await settings.click()
  await page.getByLabel('Visibility Shed').selectOption('always')
  await filter.selectOption('All')
  const travel = item('Travel')
  await travel.getByLabel('Name Travel').fill('Suitcase')
  await page.getByLabel('Visibility Porch').selectOption('hidden')
  await send({ Newcomer: 20, Travel: 3 * day })
  await expect(items).toHaveCount(5)
  await expect(travel.getByLabel('Name Travel')).toHaveValue('Suitcase')
  await expect(travel.locator('time')).toHaveAttribute(
    'datetime',
    new Date((now - 2 * day) * 1000).toISOString(),
  )
  await page.getByText('Save changes').click()
  await expect(page.getByText('Saved', { exact: true })).toBeVisible()
  await overview.click()
  await expect(cards).toHaveCount(4)
  await expect(page.getByLabel('Explore Shed')).toBeVisible()
  await expect(page.locator('.card.offline')).toHaveCount(2)
  await send({ Travel: 1, Porch: 1 })
  await expect(page.locator('.card.offline')).toHaveCount(1)
  await expect(cards).toHaveCount(4)
  await expect(page.getByLabel('Explore Suitcase')).toBeVisible()
  await expect(page.getByLabel('Explore Porch')).toHaveCount(0)
  await explore.click()
  await page.getByText('30d', { exact: true }).click()
  await expect(page.locator('.legend')).toContainText('Shed')
  await expect(page.locator('.legend')).not.toContainText('Porch')
  await settings.click()
  await filter.selectOption('Hidden')
  await expect(items).toHaveCount(1)
  await expect(item('Porch')).toBeVisible()
  await expect(items.locator('time')).toHaveAttribute(
    'datetime',
    new Date((now - 1) * 1000).toISOString(),
  )
})

test('change-based recording keeps the live value and saves threshold crossings', async ({
  page,
  request,
}) => {
  await page.goto('/')
  await page.getByRole('link', { name: 'Settings' }).click()
  await page.getByLabel('Password').fill('test ä☀')
  await page.getByRole('button', { name: 'Sign in' }).click()
  const tab = (name: string) => page.getByRole('tab', { name, exact: true }).click()
  await tab('Data')
  const recording = page.getByRole('region', { name: 'Recording', exact: true })
  const mode = recording.getByLabel('Save a reading')
  await mode.selectOption({ label: 'On change' })
  const maximum = recording.getByLabel('At least every (seconds)')
  await expect(maximum).toHaveValue('300')
  const thresholds = [
    ['Temperature', '0.1', '0.25'],
    ['Humidity', '0.5', '2'],
    ['Pressure', '0.05', '0.12'],
    ['Acceleration', '0.2', '0.3'],
  ]
  for (const [label, initial, value] of thresholds) {
    await expect(recording.getByLabel(label)).toHaveValue(initial)
    await recording.getByLabel(label).fill(value)
  }
  await maximum.fill('0')
  await tab('Gateways')
  await expect(recording).toBeHidden()
  await page.getByText('Save changes').click()
  await expect(recording).toBeVisible()
  expect(await maximum.evaluate((el) => el.matches(':invalid'))).toBe(true)
  await maximum.fill('120')
  await page.getByText('Save changes').click()
  await expect(page.getByText('Saved', { exact: true })).toBeVisible()
  await page.setViewportSize({ width: 320, height: 844 })
  await page.reload()
  await tab('Data')
  await expect(maximum).toHaveValue('120')
  for (const [label, , value] of thresholds) await expect(recording.getByLabel(label)).toHaveValue(value)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)

  const start = Math.floor(Date.now() / 1000) - 150
  for (const [seconds, temperature] of [
    [0, 20],
    [1, 20.15],
    [2, 20.25],
    [3, 20.3],
    [122, 20.35],
  ]) {
    const tag = {
      id: 'ChangeTest',
      timestamp: start + seconds,
      temperature,
      humidity: 50,
      pressure: 101325,
    }
    const result = await request.post('/request', {
      data: { data: { gw_mac: 'GW', tags: { ChangeTest: tag } } },
    })
    expect(result.status()).toBe(200)
    expect((await result.json()).data.ChangeTest.temperature).toBe(temperature)
  }
  await tab('Sensors')
  await page.getByLabel('Edit ChangeTest').click()
  await expect(page.locator('.sensor-item[data-mac="ChangeTest"]')).toContainText('3 readings')
  await tab('Data')
  await maximum.fill('')
  await mode.selectOption({ label: 'Fixed interval' })
  await expect(recording.getByLabel(/^Every/)).toHaveValue('0')
  await page.getByText('Save changes').click()
  await expect(page.getByText('Saved', { exact: true })).toBeVisible()
})

test('gateways get a strict single-site switcher across Overview and Settings', async ({
  page,
  request,
}, info) => {
  const now = Math.floor(Date.now() / 1000)
  async function send(gw_mac: string, ages: Record<string, number>) {
    const tags = Object.fromEntries(
      Object.entries(ages).map(([id, age]) => [
        id,
        { id, timestamp: now - age, temperature: 22, humidity: 43, pressure: 101325 },
      ]),
    )
    const response = await request.post('/request', { data: { data: { gw_mac, tags } } })
    expect(response.status()).toBe(200)
  }
  // Start without the sensors from earlier tests.
  await page.goto('/settings')
  await page.getByLabel('Password').fill('test ä☀')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('tab', { name: 'Sensors' })).toBeVisible()
  await page.evaluate(async (before) => {
    const { csrf } = await (await fetch('/api/overview')).json()
    const post = (path: string, body: object) =>
      fetch(path, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
        body: JSON.stringify(body),
      })
    const { settings } = await (await fetch('/api/admin')).json()
    await post('/api/admin/prune', { before, confirm: true })
    for (const { mac } of settings.sensors) await post('/api/admin/forget', { mac })
  }, now)
  await send('GW', { Hall: 10, Attic: 10, Old: 10 * 86400 })
  await page.goto('/')
  const cards = page.locator('.card')
  const siteSwitcher = page.getByRole('tablist', { name: 'Gateways' })
  const siteTab = (name: string | RegExp) => siteSwitcher.getByRole('tab', { name })
  const tab = (name: string) => page.getByRole('tab', { name, exact: true })
  const open = (name: string) => page.getByRole('link', { name }).click()
  const save = async () => {
    await page.getByText('Save changes').click()
    await expect(page.getByText('Saved', { exact: true })).toBeVisible()
  }
  await expect(cards).toHaveCount(2)
  await expect(siteSwitcher).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible()
  await open('Settings')
  await expect(page.locator('.sensor-item')).toHaveCount(3)
  await expect(page.locator('details.gateway')).toHaveCount(0)
  // The one toggle that shows or hides inactive sensors lives under global Data settings.
  await tab('Data').click()
  await page.getByLabel('Hide inactive sensors').uncheck()
  await tab('Gateways').click()
  await page.getByLabel('Name gateway GW').fill('Home')
  await page.getByLabel('Gateway MAC').fill('zz')
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  await save()
  await open('Overview')
  await expect(cards).toHaveCount(3)
  await expect(siteSwitcher).toHaveCount(0)

  // The second gateway appears with its first sensor; no mixed "All" tab exists.
  await send('zz', { Sauna: 5, Hall: 5 })
  await expect(siteSwitcher.getByRole('tab')).toHaveText(['Home', /^Gateway \d+$/])
  await expect(cards).toHaveCount(3)
  await siteTab(/^Gateway \d+$/).click()
  await expect(cards).toHaveCount(1)
  await expect(cards).toContainText('Sauna')
  await expect(page.locator('.legend')).toHaveText('Sauna')
  await page.keyboard.press('ArrowLeft')
  await expect(siteTab('Home')).toBeFocused()
  await expect(cards).toHaveCount(3)
  await page.setViewportSize({ width: 320, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  await page.screenshot({ path: info.outputPath('gateways.png'), fullPage: true })

  // Settings Sensors tab follows the top-level switcher with flat per-gateway sensor lists.
  await open('Settings')
  await expect(siteSwitcher).toBeVisible()
  await expect(page.locator('details.gateway')).toHaveCount(0)
  await expect(page.locator('.sensor-item')).toHaveCount(3)
  await expect(page.getByLabel('Name Hall')).toBeVisible()
  await expect(page.getByLabel('Name Sauna')).toHaveCount(0)
  // Reorder within Home and save before switching sites.
  await page.getByLabel('Edit Attic').click()
  await page.getByLabel('Move Attic down').click()
  await expect(page.locator('.sensor-item').nth(1)).toHaveAttribute('data-mac', 'Attic')
  await save()
  await siteTab(/^Gateway \d+$/).click()
  await expect(page.locator('.sensor-item')).toHaveCount(1)
  await expect(page.getByLabel('Name Sauna')).toBeVisible()
  await page.getByLabel('Edit Sauna').click()
  await expect(page.getByLabel('Move Sauna up')).toHaveCount(0)
  // Top-level switcher hides on global Settings tabs (Gateways, AI, Data).
  for (const globalTab of ['Gateways', 'AI', 'Data']) {
    await tab(globalTab).click()
    await expect(siteSwitcher).toHaveCount(0)
  }
  await tab('Gateways').click()
  await expect(page.getByLabel('Name gateway ZZ')).toHaveAttribute('placeholder', /^Gateway \d+$/)
  await page.getByLabel('Name gateway ZZ').fill('Cabin ' + 'by the lake '.repeat(6).trim())
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
  await save()
  await open('Overview')
  await expect(siteSwitcher.getByRole('tab')).toHaveText(['Home', /^Cabin by the lake/])
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320)
})
