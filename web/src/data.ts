import type { components, paths } from './api'
export type Schema = components['schemas']
export type Sensor = Schema['Sensor']
export type MotionSensor = Pick<Sensor, 'mac' | 'name' | 'position'> & {
  latest: Pick<Schema['Point'], 'time' | 'accelX' | 'accelY' | 'accelZ' | 'acceleration'> | null
}
export type Bucket = Schema['Bucket']
export type Series = paths['/api/history']['get']['responses'][200]['content']['application/json']
export type Metric = paths['/api/history']['get']['parameters']['query']['metric']
export const metricLabels: Record<Metric, string> = {
  temperature: 'Temperature',
  humidity: 'Humidity',
  dewPoint: 'Dew point',
  pressure: 'Pressure',
  acceleration: 'Acceleration',
  accelX: 'Acceleration X',
  accelY: 'Acceleration Y',
  accelZ: 'Acceleration Z',
}
export const units = {
  temperature: '°C',
  humidity: '%',
  dewPoint: '°C',
  pressure: 'kPa',
  acceleration: 'g',
  accelX: 'g',
  accelY: 'g',
  accelZ: 'g',
}
export const metrics = Object.keys(metricLabels) as Metric[]
export const palette = Array.from({ length: 8 }, (_, i) => 'var(--s' + i + ')')
export function label(s: Pick<Sensor, 'name' | 'mac'>) {
  return s.name || s.mac
}
export function localTime(t: number) {
  return new Date(t * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
}
export function localDate(t: number) {
  return new Date(t * 1000).toLocaleDateString([], { month: 'short', day: 'numeric' })
}
export function frameTime(t: number) {
  const seconds = String(Math.floor(t % 60)).padStart(2, '0')
  return localDate(t) + ' · ' + localTime(t) + ':' + seconds
}
type Lifecycle = Pick<Schema['Overview'], 'stale' | 'inactive_days'>
export function sensorStatus(time: number | undefined, now: number, config: Lifecycle) {
  if (time == null || now - time >= config.inactive_days * 86400) return 'Inactive'
  return now - time > config.stale ? 'Offline' : 'Online'
}
export function shownSensors(
  sensors: Sensor[],
  now: number,
  config: Lifecycle & Pick<Schema['Overview'], 'hide_inactive'>,
) {
  return sensors.filter(
    (s) =>
      !s.hidden &&
      (s.pinned || !config.hide_inactive || sensorStatus(s.latest?.time, now, config) !== 'Inactive'),
  )
}
export const gatewayName = (name: string | undefined, id: number) => name || 'Gateway ' + id
export function age(t: number, now: number) {
  const elapsed = Math.max(0, now - t)
  if (elapsed < 60) return 'Just now'
  if (elapsed < 3600) return Math.floor(elapsed / 60) + 'm ago'
  if (elapsed < 86400) return Math.floor(elapsed / 3600) + 'h ago'
  return Math.floor(elapsed / 86400) + 'd ago'
}
export function format(n: number, m: Metric) {
  return n.toFixed(units[m] === 'g' ? 3 : m === 'pressure' ? 2 : 1)
}
export const nowSeconds = () => Math.floor(Date.now() / 1000)
export function dashboardFetch(path: string, init: RequestInit) {
  return fetch(path, { ...init, mode: 'same-origin', redirect: 'error' })
}

export async function api<T>(path: string, body?: unknown, csrf = '', signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = {}
  if (csrf) headers['X-CSRF-Token'] = csrf
  const login = path === '/api/login'
  if (login) headers['X-Ruuvi-Login'] = '1'
  const form = body instanceof URLSearchParams
  if (body && !form) headers['Content-Type'] = 'application/json'
  const res = await dashboardFetch(path, {
    method: body ? 'POST' : 'GET',
    headers,
    body: form ? body : JSON.stringify(body),
    signal,
  }).catch((e) => {
    if (!login) throw e
    throw new Error(
      'Can’t reach Ruuvi Dash. Check your network and that the server is running, then try again.',
    )
  })
  if (!res.ok) {
    if (login && res.status >= 500)
      throw new Error(
        'Sign-in failed because of a server problem. Try again shortly; if it continues, check the server logs.',
      )
    // A password too long for the server (400) or a proxy (413).
    if (login && (res.status === 400 || res.status === 413))
      throw new Error('The sign-in request was rejected. Re-enter only your password and try again.')
    const err = await res.json().catch(() => ({}))
    // The server checks the origin before routing, so its message is not specific to sign-in.
    if (login && err.message === 'Cross-origin request denied')
      throw new Error(
        'Sign-in was blocked as cross-origin. Open the dashboard at its own address and update your browser. Behind a reverse proxy, it must preserve the Host header.',
      )
    const fallback = login
      ? 'Sign-in failed. Reload the page and try again.'
      : 'Unable to reach Ruuvi Dash'
    throw new Error(err.message || fallback)
  }
  return res.json().catch((e) => {
    if (!login) throw e
    throw new Error(
      'Sign-in got an unexpected reply. Check that this address opens Ruuvi Dash, then reload and try again.',
    )
  })
}
export function nearest(values: Bucket[], target: number, tolerance: number) {
  const item = values.reduce<Bucket | undefined>(
    (best, x) => (!best || Math.abs(x.time - target) < Math.abs(best.time - target) ? x : best),
    undefined,
  )
  return item && Math.abs(item.time - target) <= tolerance ? item : undefined
}
export function stats(values: Bucket[]) {
  if (!values.length) return null
  const count = values.reduce((n, v) => n + v.count, 0)
  const low = values.reduce((a, b) => (b.low < a.low ? b : a))
  const high = values.reduce((a, b) => (b.high > a.high ? b : a))
  return {
    low: low.low,
    lowTime: low.time,
    high: high.high,
    highTime: high.time,
    mean: values.reduce((n, v) => n + v.count * v.mean, 0) / count,
    count,
  }
}
export function spark(values: Bucket[]) {
  const ys = values.map((v) => v.temperature)
  if (ys.length < 2) return ''
  const low = Math.min(...ys),
    high = Math.max(...ys)
  return ys
    .map(
      (v, i) =>
        (i ? 'L' : 'M') +
        ((i * 260) / (ys.length - 1)).toFixed(2) +
        ' ' +
        (high === low ? 26 : 44 - (36 * (v - low)) / (high - low)).toFixed(2),
    )
    .join(' ')
}

export const turnAt = [35, 124, 80, 170]
export function preview(start: number, end: number, metric: Metric, anchor = end) {
  const series: Series = {}
  const sensors = ['Living room', 'Bedroom', 'Balcony', 'Kitchen'].map((name, i) => {
    const mac = 'C4:32:18:00:AA:0' + i
    const data = Array.from({ length: 193 }, (_, j) => {
      const time = Math.round(start + (j * (end - start)) / 192)
      const h = (time - anchor) / 3600
      const offset = i * 1.76
      const wave =
        Math.sin(h * 0.32 + offset) +
        0.4 * Math.cos(h * 0.89 + offset) +
        0.14 * Math.sin(h * 3.3 + i) +
        0.075 * Math.cos(h * 8.6 + offset)
      const tilt = i * 0.47 + 0.015 * wave + (j < turnAt[i] ? 0.9 : 0)
      const temperature =
        [22.6, 20.2, 15.5, 23.8][i] +
        wave * [1.1, 1.3, 2.1, 1.5][i] -
        (i === 2 && j >= 63 && j < 76 ? (2.7 * (76 - j)) / 13 : 0)
      const humidity =
        [43, 48, 62, 47][i] - wave * 3.6 + (i === 3 && j >= 152 && j < 168 ? (13 * (168 - j)) / 16 : 0)
      const gamma = Math.log(humidity / 100) + (17.62 * temperature) / (243.12 + temperature)
      const scale = (i === 0 && j === 48 ? 1.31 : 1) + 0.004 * Math.sin(h * 4 + offset) + 0.002 * wave
      const accelX = scale * Math.sin(tilt)
      const accelY = 0.04 * Math.cos(h + offset)
      const accelZ = scale * Math.cos(tilt)
      const point = {
        accelX,
        accelY,
        accelZ,
        acceleration: Math.hypot(accelX, accelY, accelZ),
        time,
        temperature,
        humidity,
        dewPoint: (243.12 * gamma) / (17.62 - gamma),
        pressure: 101.38 + wave * 0.22 + i * 0.035,
      }
      const mean = point[metric]
      const spread = units[metric] === 'g' ? 0.001 : 0.04
      return { ...point, count: 2, mean, low: mean - spread, high: mean + spread }
    })
    series[mac] = data
    return {
      mac,
      name,
      position: i,
      hidden: false,
      pinned: false,
      gateway: 0,
      latest: data.at(-1)!,
    }
  })
  return { sensors, series }
}
