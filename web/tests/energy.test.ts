// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  classifyPriceTier,
  demoEnergy,
  formatCents,
  formatEur,
  formatEurPerHour,
  formatFactor,
  formatKW,
  formatKWh,
  formatTempC,
  helsinkiRange,
  helsinkiTime,
  isFlatSpread,
  isHelsinkiMidnight,
  percentile,
} from '../src/energy.ts'

test('energy number and currency formatters handle positive and negative values', () => {
  assert.equal(formatCents(12.34), '12.3 c/kWh')
  assert.equal(formatCents(-0.45, 2), '-0.45 c/kWh')
  assert.equal(formatEur(12.4), '€12.40')
  assert.equal(formatEur(-1.5), '−€1.50')
  assert.equal(formatEurPerHour(0.583), '0.58 €/h')
  assert.equal(formatKW(3.14), '3.1 kW')
  assert.equal(formatKWh(71.4), '71 kWh')
  assert.equal(formatFactor(1.94), '1.9×')
  assert.equal(formatTempC(-16.2), '−16.2 °C')
  assert.equal(formatTempC(14.1), '14.1 °C')
})

test('Helsinki local-time labels handle spring-forward and fall-back DST clock changes', () => {
  // Spring forward 2026-03-29: 00:00Z is 02:00 EET, 01:00Z jumps directly to 04:00 EEST
  const mar29_00Z = Date.UTC(2026, 2, 29, 0, 0, 0) / 1000
  const mar29_01Z = Date.UTC(2026, 2, 29, 1, 0, 0) / 1000
  assert.equal(helsinkiTime(mar29_00Z), '02:00')
  assert.equal(helsinkiTime(mar29_01Z), '04:00')
  assert.equal(helsinkiRange(mar29_00Z, mar29_01Z), '02:00–04:00')

  // Fall back 2026-10-25: 00:00Z is 03:00 EEST, 01:00Z is 03:00 EET, 02:00Z is 04:00 EET
  const oct25_00Z = Date.UTC(2026, 9, 25, 0, 0, 0) / 1000
  const oct25_01Z = Date.UTC(2026, 9, 25, 1, 0, 0) / 1000
  const oct25_02Z = Date.UTC(2026, 9, 25, 2, 0, 0) / 1000
  assert.equal(helsinkiTime(oct25_00Z), '03:00')
  assert.equal(helsinkiTime(oct25_01Z), '03:00')
  assert.equal(helsinkiTime(oct25_02Z), '04:00')

  // Local midnight in EEST (UTC+3) is 21:00Z; in EET (UTC+2) is 22:00Z
  assert.equal(isHelsinkiMidnight(Date.UTC(2026, 9, 24, 21, 0, 0) / 1000), true)
  assert.equal(isHelsinkiMidnight(Date.UTC(2026, 9, 25, 22, 0, 0) / 1000), true)
  assert.equal(isHelsinkiMidnight(Date.UTC(2026, 9, 25, 21, 0, 0) / 1000), false)
})

test('price tier classification and flat-day guard match backend rules', () => {
  const vals = [4, 5, 6, 8, 10, 12, 16, 20, 24]
  assert.equal(percentile(vals, 50), 10)
  assert.equal(isFlatSpread(vals), false)
  assert.equal(isFlatSpread([10.0, 10.4, 10.8, 11.1]), true)

  assert.equal(classifyPriceTier(4, 6, 16, 10, false), 'cheap')
  assert.equal(classifyPriceTier(20, 6, 16, 10, false), 'expensive')
  assert.equal(classifyPriceTier(10, 6, 16, 10, false), 'normal')
  // Flat day forces every slot to normal regardless of quartiles
  assert.equal(classifyPriceTier(4, 6, 16, 10, true), 'normal')
  assert.equal(classifyPriceTier(20, 6, 16, 10, true), 'normal')
})

test('demoEnergy produces clearly labelled demo snapshot with 32h horizon and windows', () => {
  const snap = demoEnergy(Date.UTC(2026, 11, 14, 10, 0, 0) / 1000)
  assert.equal(snap.demo, true)
  assert.equal(snap.enabled, true)
  assert.equal(snap.prices.length, 128)
  assert.equal(snap.timing?.windows.length, 5)
  assert.ok(snap.burn && snap.burn.status === 'ready' && snap.burn.nowKW! > 0)
})
