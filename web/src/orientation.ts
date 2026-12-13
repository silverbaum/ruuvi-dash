// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

export type Vec = [number, number, number]
export const degree = Math.PI / 180

// Minimal rotation taking the measured direction to world up. At exactly
// upside-down, any horizontal rotation axis works, so choose the Y axis.
function tagAxes(x: number, y: number, z: number) {
  const horizontal = Math.hypot(x, y)
  const u = horizontal ? x / horizontal : 1
  const v = horizontal ? y / horizontal : 0
  const cross = (z - 1) * u * v
  return {
    x: [1 + (z - 1) * u * u, cross, x] as Vec,
    y: [cross, 1 + (z - 1) * v * v, y] as Vec,
    z: [-x, -y, z] as Vec,
  }
}

export type Pose = ReturnType<typeof tagAxes>

export function interpolatePose(from: Pose, to: Pose, t: number): Pose {
  if (t <= 0) return from
  if (t >= 1) return to
  const [x, y, z] = to.z.map((value, i) => from.z[i] * (1 - t) + value * t)
  const length = Math.hypot(x, y, z)
  if (length < 0.001) return to
  return tagAxes(-x / length, -y / length, z / length)
}

export function measurement(x: number | null, y: number | null, z: number | null) {
  if (x == null || y == null || z == null) return null
  const magnitude = Math.hypot(x, y, z)
  // Use a near-1 g reading as a plausibility check, never as proof of rest.
  const plausible = magnitude >= 0.85 && magnitude <= 1.15
  return {
    vector: [x, y, z] as Vec,
    magnitude,
    tilt: plausible ? Math.atan2(Math.hypot(x, y), z) / degree : null,
    axes: plausible ? tagAxes(x / magnitude, y / magnitude, z / magnitude) : null,
  }
}

// Orthographic camera. Screen Y points down, depth increases toward the viewer.
export function camera(azimuth: number, elevation: number) {
  const ca = Math.cos(azimuth * degree),
    sa = Math.sin(azimuth * degree)
  const ce = Math.cos(elevation * degree),
    se = Math.sin(elevation * degree)
  return ([x, y, z]: Vec, scale = 1): Vec => {
    const forward = x * sa - y * ca
    return [scale * (x * ca + y * sa), scale * (forward * se - z * ce), scale * (forward * ce + z * se)]
  }
}
