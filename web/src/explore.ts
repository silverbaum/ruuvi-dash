// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT
import {
  api,
  metrics,
  preview,
  turnAt,
  localDate,
  localTime,
  type Schema,
  type Metric,
  type Sensor,
} from './data.ts'
export type Tracks = Record<string, Schema['Timeline']>
export type Period = { start: number; end: number }
export type Incident = Schema['Event'] & { sensor: Sensor }
export const eventLabels = {
  cooling: 'Temperature drop',
  humidity: 'Humidity rise',
  motion: 'Movement',
  rotation: 'Turned',
  gap: 'No readings',
}
export const eventColors = {
  cooling: 'var(--s3)',
  humidity: 'var(--s0)',
  motion: 'var(--s2)',
  rotation: 'var(--s1)',
  gap: 'var(--s4)',
}
export const stamp = (t: number) => localDate(t) + ' · ' + localTime(t)
export const dateInput = (t: number) =>
  new Date(t * 1000 - new Date(t * 1000).getTimezoneOffset() * 60000).toISOString().slice(0, 16)
export function valid(range: Period) {
  const n = range.end - range.start
  return range.start >= 0 && n > 0 && n <= 366 * 86400
}
export function calendarStart(end: number, week: boolean, previous = false) {
  const d = new Date(end * 1000)
  d.setHours(0, 0, 0, 0)
  if (week) d.setDate(d.getDate() - ((d.getDay() + 6) % 7))
  if (previous) d.setDate(d.getDate() - (week ? 7 : 1))
  return d.getTime() / 1000
}
export function describe(e: Incident) {
  const elapsed = e.time - e.start
  const duration =
    elapsed < 60
      ? elapsed + ' s'
      : elapsed < 3600
        ? Math.round(elapsed / 60) + ' min'
        : (elapsed / 3600).toFixed(1) + ' h'
  switch (e.kind) {
    case 'cooling':
      return e.amount.toFixed(1) + ' °C in ' + duration
    case 'humidity':
      return '+' + e.amount.toFixed(1) + ' % in ' + duration
    case 'rotation':
      return Math.round(e.amount) + '°'
    case 'motion':
      return e.amount.toFixed(3) + ' g'
    case 'gap':
      return 'for ' + duration
  }
}
export function getTrack(tracks: Tracks, s: Sensor): Schema['Timeline'] | undefined {
  return Object.hasOwn(tracks, s.mac) ? tracks[s.mac] : undefined
}
export function loadTracks(period: Period, demo: boolean, anchor: number, signal: AbortSignal) {
  if (demo) return Promise.resolve(demoTracks(period, anchor))
  return api<Tracks>('/api/explore?start=' + period.start + '&end=' + period.end, undefined, '', signal)
}
export function demoTracks(period: Period, anchor: number) {
  const result: Tracks = {}
  const { series } = preview(period.start, period.end, 'temperature', anchor)
  for (const [i, [mac, points]] of Object.entries(series).entries()) {
    const samples = points as (Schema['Bucket'] & Schema['Point'])[]
    const stats: Schema['Timeline']['stats'] = {}
    const events: Schema['Event'][] = []
    const event = (index: number, kind: Schema['Event']['kind'], amount: number, from = index - 1) => {
      events.push({ time: samples[index].time, start: samples[from].time, kind, amount })
    }
    if (i === 2) event(63, 'cooling', samples[63].temperature - samples[62].temperature)
    event(turnAt[i], 'rotation', 51.6)
    if (i === 0) event(48, 'motion', samples[48].acceleration!, 48)
    if (i === 3) event(152, 'humidity', samples[152].humidity - samples[151].humidity)
    if (i === 2) {
      event(107, 'gap', samples[107].time - samples[93].time, 93)
      samples.splice(94, 13)
    }
    for (const metric of metrics) {
      const vs = samples.map((p) => p[metric]!)
      const mean = vs.reduce((a, b) => a + b, 0) / vs.length
      const low = Math.min(...vs)
      const high = Math.max(...vs)
      stats[metric] = {
        count: vs.length,
        low,
        lowTime: samples[vs.indexOf(low)].time,
        high,
        highTime: samples[vs.indexOf(high)].time,
        mean,
        sd: Math.sqrt(vs.reduce((sum, v) => sum + (v - mean) ** 2, 0) / vs.length),
      }
    }
    const frames = samples.map((p) => ({
      time: p.time,
      accelX: p.accelX!,
      accelY: p.accelY!,
      accelZ: p.accelZ!,
    }))
    result[mac] = { samples, stats, events, frames, omitted: 0 }
  }
  return result
}
export function domain(values: Pick<Schema['Distribution'], 'low' | 'high'>[], metric: Metric) {
  const lo = Math.min(...values.map((v) => v.low)),
    hi = Math.max(...values.map((v) => v.high))
  if (!values.length) return { min: 0, max: 1 }
  const padding = Math.max(
    (hi - lo) * 0.12,
    metric.startsWith('accel') ? 0.0025 : metric === 'pressure' ? 0.05 : 0.5,
  )
  const step = Math.pow(10, Math.floor(Math.log10((hi - lo + 2 * padding) / 5)))
  const gap = Math.ceil((hi - lo + 2 * padding) / 5 / step) * step
  const min = Math.floor((lo - padding) / step) * step
  return { min, max: min + Math.max(gap, Math.ceil((hi - min) / 5 / step) * step) * 5 }
}
