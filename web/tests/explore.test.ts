// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { calendarStart, valid, demoTracks } from '../src/explore.ts'
test('calendar comparisons start at local midnight and Monday', () => {
  const date = new Date(2026, 11, 13, 16, 30).getTime() / 1000
  for (const [week, prior, day] of [
    [false, false, 13],
    [false, true, 12],
    [true, false, 7],
    [true, true, 30],
  ] as const) {
    const start = new Date(calendarStart(date, week, prior) * 1000)
    assert.equal(start.getDate(), day)
    assert.equal(start.getHours(), 0)
  }
  assert.ok(!valid({ start: 0, end: NaN }))
  assert.ok(!valid({ start: 7, end: 7 }))
  assert.ok(!valid({ start: 0, end: 367 * 86400 }))
})
test('demo events have corresponding playback samples and a distinct comparison', () => {
  const [current] = Object.values(demoTracks({ start: 86400, end: 172800 }, 172800))
  const [before] = Object.values(demoTracks({ start: 0, end: 86399 }, 172800))
  assert.notEqual(current.stats.temperature.mean, before.stats.temperature.mean)
  assert.ok(current.events.some((e) => e.kind === 'rotation'))
  for (const event of current.events) assert.ok(current.frames.some((f) => f.time === event.time))
})
