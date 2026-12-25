import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  age,
  frameTime,
  gatewayName,
  nearest,
  stats,
  spark,
  sensorStatus,
  shownSensors,
  preview,
} from '../src/data.ts'
const a = { time: 1, temperature: 10, mean: 10, humidity: 20, pressure: 99, low: 3, high: 15, count: 3 }
const b = { ...a, time: 1000, temperature: 30, mean: 30, low: 30, high: 30, count: 1 }
test('bucket weights and extremes survive aggregation', () => {
  const tie = { ...b, time: 2000, low: 3, high: 30 }
  assert.deepEqual(stats([a, b, tie]), {
    low: 3,
    lowTime: a.time,
    high: 30,
    highTime: b.time,
    mean: 18,
    count: 5,
  })
  assert.equal(stats([]), null)
})
test('gatewayName and frameTime format labels cleanly', () => {
  assert.equal(gatewayName('Cabin', 2), 'Cabin')
  assert.equal(gatewayName('', 2), 'Gateway 2')
  assert.equal(gatewayName(undefined, 1), 'Gateway 1')
  assert.match(frameTime(1700000045), / · \d{2}:\d{2}:05$/)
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
  const limits = { stale: 600, inactive_days: 7, hide_inactive: true }
  assert.equal(sensorStatus(0, 600, limits), 'Online')
  assert.equal(sensorStatus(0, 601, limits), 'Offline')
  assert.equal(sensorStatus(0, 7 * 86400 - 1, limits), 'Offline')
  assert.equal(sensorStatus(0, 7 * 86400, limits), 'Inactive')
  assert.equal(sensorStatus(0, 7 * 86400, { ...limits, inactive_days: 8 }), 'Offline')
  assert.equal(sensorStatus(undefined, 0, limits), 'Inactive')
})

test('temporary tags return in place and hidden takes precedence over always show', () => {
  const limits = { stale: 600, inactive_days: 7, hide_inactive: true }
  const { sensors } = preview(0, 86400, 'temperature')
  sensors[0].hidden = true
  sensors[0].pinned = true
  sensors[1].pinned = true
  sensors[2].latest.time = 2 * 86400
  const now = 10 * 86400
  const shown = (hide_inactive = true) => shownSensors(sensors, now, { ...limits, hide_inactive })
  assert.deepEqual(shown(), [sensors[1]])
  assert.deepEqual(shown(false), sensors.slice(1))
  sensors[3].latest.time = now
  sensors[2].latest.time = now
  assert.deepEqual(shown(), sensors.slice(1))
})

test('dashboard requests stay on the same origin and reject redirects', async (t) => {
  const { dashboardFetch } = await import('../src/data.ts')
  const mock = t.mock.method(globalThis, 'fetch', async () => new Response())
  await dashboardFetch('/api/login', { method: 'POST' })
  assert.equal(mock.mock.calls[0].arguments[1]?.mode, 'same-origin')
  assert.equal(mock.mock.calls[0].arguments[1]?.redirect, 'error')
})
