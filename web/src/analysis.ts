// SPDX-FileCopyrightText: 2025 Topias Silfverhuth
// SPDX-License-Identifier: MIT

import type { Metric, Schema } from './data'

export type LocationPreset = { value: string; label: string }

export const locationPresets: LocationPreset[] = [
  { value: '', label: 'Unspecified' },
  { value: 'indoor', label: 'Indoor' },
  { value: 'outdoor', label: 'Outdoor' },
  { value: 'bedroom', label: 'Bedroom' },
  { value: 'living_room', label: 'Living room' },
  { value: 'kitchen', label: 'Kitchen' },
  { value: 'bathroom', label: 'Bathroom' },
  { value: 'sauna', label: 'Sauna' },
  { value: 'refrigerator', label: 'Refrigerator' },
  { value: 'freezer', label: 'Freezer' },
  { value: 'garage', label: 'Garage' },
  { value: 'basement', label: 'Basement' },
  { value: 'storage_building', label: 'Storage building' },
  { value: 'balcony', label: 'Balcony' },
  { value: 'greenhouse', label: 'Greenhouse' },
  { value: 'mobile', label: 'Mobile' },
  { value: 'other', label: 'Other' },
]

export function locationLabel(value: string | undefined): string {
  if (!value) return ''
  return locationPresets.find((p) => p.value === value)?.label ?? value
}

export type ObjectiveId =
  'overview' | 'anomalies' | 'indoor_climate' | 'heating' | 'sensor_health' | 'custom'

export const analysisObjectives: { id: ObjectiveId; label: string }[] = [
  { id: 'overview', label: 'Overview' },
  { id: 'anomalies', label: 'Anomalies' },
  { id: 'indoor_climate', label: 'Indoor climate' },
  { id: 'heating', label: 'Heating' },
  { id: 'sensor_health', label: 'Sensor health' },
  { id: 'custom', label: 'Question' },
]

export function objectiveLabel(id: string | undefined): string {
  return analysisObjectives.find((o) => o.id === id)?.label ?? id ?? 'Overview'
}

export type VizType = Schema['VisualizationSpec']['type']

export const vizCatalog: { type: VizType; label: string }[] = [
  { type: 'timeseries', label: 'Time series' },
  { type: 'baseline_band', label: 'Normal range' },
  { type: 'daily_heatmap', label: 'Daily heatmap' },
  { type: 'overnight_cooling', label: 'Overnight cooling' },
  { type: 'difference', label: 'Sensor difference' },
  { type: 'scatter', label: 'Scatter plot' },
  { type: 'correlation_matrix', label: 'Correlations' },
  { type: 'time_lag', label: 'Time lag' },
  { type: 'event_timeline', label: 'Event timeline' },
  { type: 'range_distribution', label: 'Expected ranges' },
  { type: 'coverage', label: 'Data coverage' },
  { type: 'period_comparison', label: 'Period comparison' },
]

export const recurrenceLabels: Record<string, string> = {
  new: 'New',
  recurring: 'Recurring',
  improving: 'Improving',
  no_longer_observed: 'Gone',
  insufficient_evidence: 'Unclear',
}

export const compareModes = [
  { value: 'previous', label: 'Previous period' },
  { value: 'same_days', label: 'Previous 3 days' },
  { value: 'previous_week', label: 'Last week' },
  { value: 'custom', label: 'Other dates' },
  { value: 'none', label: 'Nothing' },
] as const

export const windowOptions = [
  { key: 'hour', label: 'Last hour', baseline: 'the same hour on the previous 3 days' },
  { key: 'day', label: 'Last day', baseline: 'the previous 6 days' },
  { key: 'week', label: 'Last week', baseline: 'the previous 3 weeks' },
  { key: 'month', label: 'Last 4 weeks', baseline: 'the previous 4 weeks' },
] as const

export type ExploreDeepLink = {
  title: string
  sensors: string[]
  metric: Metric
  start: number
  end: number
  compareStart?: number | null
  compareEnd?: number | null
  marker?: number | null
  occurrences?: number
  returnTo: 'overview' | 'analysis'
}

export type AnalyzeDraft = {
  windowKey: 'hour' | 'day' | 'week' | 'month' | 'custom'
  start?: number
  end?: number
  sensors?: string[]
  metrics?: string[]
  compareMode?: string
  compareStart?: number
  compareEnd?: number
  objective?: ObjectiveId
  question?: string
}

export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds))
  if (s < 60) return `${s} s`
  if (s < 3600) return `${Math.round(s / 60)} min`
  if (s < 86400) return `${+(s / 3600).toFixed(1)} h`
  return `${+(s / 86400).toFixed(1)} d`
}

export function sequentialColor(t: number): string {
  const clamped = Math.max(0, Math.min(1, Number.isFinite(t) ? t : 0.5))
  // Teal-to-amber-to-coral perceptual ramp harmonious with dark and light themes
  const stops = [
    [34, 96, 118],
    [72, 168, 152],
    [224, 176, 112],
    [231, 122, 98],
  ]
  const pos = clamped * (stops.length - 1)
  const i = Math.min(stops.length - 2, Math.floor(pos))
  const f = pos - i
  const a = stops[i]
  const b = stops[i + 1]
  const r = Math.round(a[0] + (b[0] - a[0]) * f)
  const g = Math.round(a[1] + (b[1] - a[1]) * f)
  const bl = Math.round(a[2] + (b[2] - a[2]) * f)
  return `rgb(${r} ${g} ${bl})`
}

export function divergingColor(v: number, maxAbs: number): string {
  if (!Number.isFinite(v) || maxAbs <= 0) return 'var(--raised)'
  const norm = Math.max(-1, Math.min(1, v / maxAbs))
  if (Math.abs(norm) < 0.05) return 'var(--raised)'
  const alpha = Math.round(18 + Math.abs(norm) * 72)
  return norm > 0
    ? `color-mix(in srgb, var(--danger) ${alpha}%, var(--raised))`
    : `color-mix(in srgb, var(--s3) ${alpha}%, var(--raised))`
}

export function correlationColor(r: number | null): string {
  if (r == null || !Number.isFinite(r)) return 'var(--bg)'
  const alpha = Math.round(12 + Math.min(1, Math.abs(r)) * 78)
  return r >= 0
    ? `color-mix(in srgb, var(--s0) ${alpha}%, var(--raised))`
    : `color-mix(in srgb, var(--danger) ${alpha}%, var(--raised))`
}

export function browserTimezone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
}

export function generateRequestId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID().replace(/-/g, '').slice(0, 24)
  }
  return Date.now().toString(36) + Math.random().toString(36).slice(2, 12)
}
