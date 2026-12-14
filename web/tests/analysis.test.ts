// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  correlationColor,
  divergingColor,
  formatDuration,
  locationLabel,
  objectiveLabel,
  sequentialColor,
  vizCatalog,
} from '../src/analysis.ts'

describe('analysis helpers', () => {
  it('formats durations cleanly across units', () => {
    assert.equal(formatDuration(0), '0 s')
    assert.equal(formatDuration(45), '45 s')
    assert.equal(formatDuration(180), '3 min')
    assert.equal(formatDuration(5400), '1.5 h')
    assert.equal(formatDuration(172800), '2 d')
  })

  it('maps location presets and objectives', () => {
    assert.equal(locationLabel('living_room'), 'Living room')
    assert.equal(locationLabel(''), '')
    assert.equal(locationLabel('custom_loft'), 'custom_loft')
    assert.equal(objectiveLabel('heating'), 'Heating and insulation')
    assert.equal(objectiveLabel(undefined), 'General overview')
  })

  it('produces safe colors for extreme and missing values', () => {
    assert.match(sequentialColor(0), /^rgb\(/)
    assert.match(sequentialColor(1), /^rgb\(/)
    assert.match(sequentialColor(Number.NaN), /^rgb\(/)
    assert.equal(divergingColor(0, 5), 'var(--raised)')
    assert.equal(divergingColor(2, 0), 'var(--raised)')
    assert.match(divergingColor(4, 5), /var\(--danger\)/)
    assert.match(divergingColor(-4, 5), /var\(--s3\)/)
    assert.equal(correlationColor(null), 'var(--bg)')
    assert.match(correlationColor(0.85), /var\(--s0\)/)
    assert.match(correlationColor(-0.75), /var\(--danger\)/)
  })

  it('registers all 12 visualization types', () => {
    assert.equal(vizCatalog.length, 12)
  })
})
