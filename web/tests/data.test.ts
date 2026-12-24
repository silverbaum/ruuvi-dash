import { test } from 'node:test'
import assert from 'node:assert/strict'
import { age, nearest, stats, spark, sensorStatus, sensorGroups, preview } from '../src/data.ts'
const a = { time: 1, temperature: 10, mean: 10, humidity: 20, pressure: 99, low: 3, high: 15, count: 3 }
const b = { ...a, time: 1000, temperature: 30, mean: 30, low: 30, high: 30, count: 1 }
test('bucket weights and extremes survive aggregation', () => {
  assert.deepEqual(stats([a, b]), {
    low: 3,
    lowTime: a.time,
    high: 30,
    highTime: b.time,
    mean: 15,
    count: 4,
  })
  assert.equal(stats([]), null)
})
test('tooltip lookup excludes gaps and selects the nearest sample', () => {
  assert.equal(nearest([a, b], 500, 5), undefined)
  assert.equal(nearest([a, b], 996, 5), b)
})
test('flat sparklines and stale sensors', () => {
  assert.ok(!spark([a, a]).includes('NaN'))
  assert.equal(age(1, 3602), '1h ago')
})

test('freshness boundaries use the last measurement and can be changed', () => {
  const limits = { stale: 600, inactive_hours: 24, archive_days: 7 }
  assert.equal(sensorStatus(0, 600, limits), 'Online')
  assert.equal(sensorStatus(0, 601, limits), 'Offline')
  assert.equal(sensorStatus(0, 86399, limits), 'Offline')
  assert.equal(sensorStatus(0, 86400, limits), 'Inactive')
  assert.equal(sensorStatus(0, 7 * 86400, limits), 'Archived')
  assert.equal(sensorStatus(0, 7 * 86400, { ...limits, archive_days: 8 }), 'Inactive')
  assert.equal(sensorStatus(undefined, 0, limits), 'Archived')
})

test('temporary tags return in place and hidden takes precedence over always show', () => {
  const limits = { stale: 600, inactive_hours: 24, archive_days: 7 }
  const { sensors } = preview(0, 86400, 'temperature')
  sensors[0].hidden = true
  sensors[0].pinned = true
  sensors[1].pinned = true
  sensors[2].latest.time = 8 * 86400
  const now = 10 * 86400
  const groups = () => sensorGroups(sensors, now, limits)
  assert.deepEqual(groups().recent, [sensors[1]])
  assert.deepEqual(groups().inactive, [sensors[2]])
  sensors[3].latest.time = now
  sensors[2].latest.time = now
  assert.deepEqual(groups().recent, sensors.slice(1))
  assert.deepEqual(groups().inactive, [])
})

test('dashboard requests stay on the same origin and reject redirects', async (t) => {
  const { dashboardFetch } = await import('../src/data.ts')
  const mock = t.mock.method(globalThis, 'fetch', async () => new Response())
  await dashboardFetch('/api/login', { method: 'POST' })
  assert.equal(mock.mock.calls[0].arguments[1]?.mode, 'same-origin')
  assert.equal(mock.mock.calls[0].arguments[1]?.redirect, 'error')
})
