// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { camera, measurement } from '../src/orientation.ts'

test('tilt and face normal follow the measured direction at rest', () => {
  assert.equal(measurement(0, 0, 1)?.tilt, 0)
  assert.equal(measurement(0, 0, -1)?.tilt, 180)
  assert.equal(measurement(-1, 0, 0)?.tilt, 90)
  const sample = measurement(0.36, -0.48, 0.8)!
  assert.ok(Math.abs(sample.tilt! - 36.869898) < 0.00001)
  assert.deepEqual(sample.axes?.z, [-0.36, 0.48, 0.8])
})

test('incomplete and implausible readings do not yield a pose', () => {
  assert.equal(measurement(0, null, 0), null)
  for (const z of [0, 0.3, 1.9, -3]) {
    const sample = measurement(0, 0, z)!
    assert.equal(sample.tilt, null)
    assert.equal(sample.axes, null)
    assert.deepEqual(sample.vector, [0, 0, z])
  }
})

test('camera rotates the scene without changing vector length', () => {
  const front = camera(0, 0)
  assert.deepEqual(front([1, 0, 0]), [1, 0, 0])
  assert.deepEqual(front([0, 0, 1]), [0, -1, 0])
  for (const angle of [0, 35, 135, 180, 270, 350]) {
    const v = camera(angle, angle / 5)([3, -4, 0], 2)
    assert.ok(Math.abs(Math.hypot(...v) - 10) < 1e-10)
  }
})

test('the tag frame stays orthonormal and maps local acceleration to world up', () => {
  for (const [x, y, z] of [
    [0, 0, -1],
    [0.36, -0.48, 0.8],
    [-0.8, 0, -0.6],
    [0, 1, 0],
  ]) {
    const axes = measurement(x, y, z)!.axes!
    for (const axis of Object.values(axes)) assert.ok(Math.abs(Math.hypot(...axis) - 1) < 1e-10)
    for (let i = 0; i < 3; i++) {
      const up = axes.x[i] * x + axes.y[i] * y + axes.z[i] * z
      assert.ok(Math.abs(up - (i === 2 ? 1 : 0)) < 1e-10)
      const j = (i + 1) % 3,
        k = (i + 2) % 3
      assert.ok(Math.abs(axes.x[j] * axes.y[k] - axes.x[k] * axes.y[j] - axes.z[i]) < 1e-10)
    }
  }
})
