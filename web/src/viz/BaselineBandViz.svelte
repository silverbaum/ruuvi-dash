<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { localDate, localTime } from '../data'

  type BandPoint = {
    t: number
    label: string
    focus: number | null
    median: number | null
    p25: number | null
    p75: number | null
    p10: number | null
    p90: number | null
    min: number | null
    max: number | null
    count: number
    excursion?: 'above' | 'below'
  }
  type IndLine = { label: string; points: (number | null)[] }

  let {
    data,
    unit,
    start,
    end,
  }: {
    data: {
      sensorLabel?: string
      mode?: 'percentile' | 'lines' | 'none'
      qualifyingPeriods?: number
      points?: BandPoint[]
      individualLines?: IndLine[]
    }
    unit: string
    start: number
    end: number
  } = $props()

  let hoverIdx = $state<number | null>(null)
  let points = $derived(data.points ?? [])
  let lines = $derived(data.individualLines ?? [])
  let dur = $derived(Math.max(1, end - start))

  let bounds = $derived.by(() => {
    const vals: number[] = []
    for (const p of points) {
      for (const v of [p.focus, p.median, p.p10, p.p90, p.min, p.max]) {
        if (v != null) vals.push(v)
      }
    }
    if (!vals.length) return { min: 0, max: 1 }
    const lo = Math.min(...vals),
      hi = Math.max(...vals)
    const pad = Math.max((hi - lo) * 0.14, 0.4)
    return { min: lo - pad, max: hi + pad }
  })

  const xAt = (i: number) => (points.length <= 1 ? 0 : (i / (points.length - 1)) * 100)
  const yAt = (v: number) => 100 - ((v - bounds.min) / Math.max(1e-6, bounds.max - bounds.min)) * 100

  function linePath(vals: (number | null)[]) {
    let d = ''
    let open = false
    for (let i = 0; i < vals.length; i++) {
      const v = vals[i]
      if (v == null) {
        open = false
        continue
      }
      d += `${open ? 'L' : 'M'}${xAt(i).toFixed(2)} ${yAt(v).toFixed(2)}`
      open = true
    }
    return d
  }

  function areaPath(loKey: 'p10' | 'p25' | 'min', hiKey: 'p90' | 'p75' | 'max') {
    const segments: BandPoint[][] = []
    let cur: BandPoint[] = []
    for (const p of points) {
      if (p[loKey] != null && p[hiKey] != null) cur.push(p)
      else if (cur.length) {
        segments.push(cur)
        cur = []
      }
    }
    if (cur.length) segments.push(cur)
    return segments
      .map((seg) => {
        const firstIdx = points.indexOf(seg[0])
        const top = seg
          .map(
            (p, k) =>
              `${k === 0 ? 'M' : 'L'}${xAt(firstIdx + k).toFixed(2)} ${yAt(p[hiKey]!).toFixed(2)}`,
          )
          .join('')
        const bot = seg
          .map(
            (p, k) =>
              `L${xAt(firstIdx + seg.length - 1 - k).toFixed(2)} ${yAt(seg[seg.length - 1 - k][loKey]!).toFixed(2)}`,
          )
          .join('')
        return top + bot + 'Z'
      })
      .join(' ')
  }

  function onMove(e: PointerEvent) {
    if (!points.length) return
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / Math.max(1, rect.width)))
    hoverIdx = Math.round(frac * (points.length - 1))
  }

  let hovered = $derived(hoverIdx != null ? points[hoverIdx] : null)
</script>

<div class="band-wrap">
  <div class="band-key">
    <span><i class="solid"></i>Selected period ({data.sensorLabel ?? 'Sensor'})</span>
    {#if data.mode === 'percentile'}
      <span><i class="dashed"></i>Historical median</span>
      <span><i class="swatch iqr"></i>25th–75th pct</span>
      <span><i class="swatch outer"></i>10th–90th pct</span>
    {:else if data.mode === 'lines'}
      <span><i class="dashed"></i>Historical median ({data.qualifyingPeriods} prior periods)</span>
      <span><i class="swatch outer"></i>Prior min–max</span>
    {:else}
      <span>No historical baseline available</span>
    {/if}
  </div>

  {#if !points.some((p) => p.focus != null)}
    <p class="viz-empty">No readings in the selected period.</p>
  {:else}
    <div
      class="band-canvas"
      role="img"
      aria-label="Historical baseline band chart"
      onpointermove={onMove}
      onpointerdown={onMove}
      onpointerleave={() => (hoverIdx = null)}
    >
      {#each Array(5) as _, i}
        {@const frac = i / 4}
        <div class="gridline" style:top={frac * 100 + '%'}>
          <span>{(bounds.max - (bounds.max - bounds.min) * frac).toFixed(1)}{i === 0 ? unit : ''}</span>
        </div>
      {/each}
      {#each Array(5) as _, i}
        {@const t = start + (dur * i) / 4}
        <span class="time-tick" class:first={i === 0} class:last={i === 4} style:left={i * 25 + '%'}>
          {dur > 86400 ? localDate(t) : localTime(t)}
        </span>
      {/each}
      <svg class="lines" viewBox="0 0 100 100" preserveAspectRatio="none" fill="none">
        {#if data.mode === 'percentile'}
          <path d={areaPath('p10', 'p90')} fill="var(--s0)" opacity="0.14" />
          <path d={areaPath('p25', 'p75')} fill="var(--s0)" opacity="0.24" />
        {:else if data.mode === 'lines'}
          <path d={areaPath('min', 'max')} fill="var(--s0)" opacity="0.12" />
          {#each lines as ln}
            <path
              d={linePath(ln.points)}
              stroke="var(--muted)"
              stroke-width="1"
              opacity="0.35"
              vector-effect="non-scaling-stroke"
            />
          {/each}
        {/if}
        {#if data.mode !== 'none'}
          <path
            d={linePath(points.map((p) => p.median))}
            stroke="var(--muted)"
            stroke-width="1.5"
            stroke-dasharray="4 4"
            vector-effect="non-scaling-stroke"
          />
        {/if}
        <path
          d={linePath(points.map((p) => p.focus))}
          stroke="var(--accent)"
          stroke-width="2.2"
          stroke-linecap="round"
          stroke-linejoin="round"
          vector-effect="non-scaling-stroke"
        />
      </svg>
      {#each points as p, i}
        {#if p.focus != null && p.excursion}
          <span
            class="excursion-dot"
            class:below={p.excursion === 'below'}
            style:left={xAt(i) + '%'}
            style:top={yAt(p.focus) + '%'}
            title={`Outside historical band (${p.excursion}): ${p.focus} ${unit}`}
          ></span>
        {/if}
      {/each}
      {#if hovered && hoverIdx != null}
        {@const frac = xAt(hoverIdx)}
        <div class="cursor" style:left={frac + '%'}></div>
        <div class="tooltip" class:flip={frac > 55} style:left={frac + '%'}>
          <strong>{hovered.label}</strong>
          <div>Current <b>{hovered.focus != null ? `${hovered.focus.toFixed(1)} ${unit}` : '—'}</b></div>
          {#if hovered.median != null}
            <div>Median <b>{hovered.median.toFixed(1)} {unit}</b></div>
          {/if}
          {#if data.mode === 'percentile' && hovered.p10 != null && hovered.p90 != null}
            <div>10–90% <b>{hovered.p10.toFixed(1)}–{hovered.p90.toFixed(1)} {unit}</b></div>
          {:else if hovered.min != null && hovered.max != null}
            <div>Prior range <b>{hovered.min.toFixed(1)}–{hovered.max.toFixed(1)} {unit}</b></div>
          {/if}
          {#if hovered.excursion}
            <div class="exc-tag">Outside band ({hovered.excursion})</div>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .band-wrap {
    display: grid;
    gap: 8px;
  }
  .band-key {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 16px;
    font-size: 12px;
    color: var(--muted);
  }
  .band-key span {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .band-key i {
    display: inline-block;
    width: 16px;
  }
  .solid {
    border-top: 2.5px solid var(--accent);
  }
  .dashed {
    border-top: 2px dashed var(--muted);
  }
  .swatch {
    height: 10px;
    border-radius: 2px;
    background: var(--s0);
  }
  .swatch.iqr {
    opacity: 0.35;
  }
  .swatch.outer {
    opacity: 0.18;
  }
  .band-canvas {
    position: relative;
    height: 200px;
    margin: 12px 12px 28px 48px;
    font-size: 11px;
    color: var(--muted);
    cursor: crosshair;
    touch-action: pan-y;
  }
  .excursion-dot {
    position: absolute;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--danger);
    border: 1.5px solid var(--paper);
    transform: translate(-50%, -50%);
    pointer-events: none;
  }
  .excursion-dot.below {
    background: var(--s3);
  }
  .exc-tag {
    color: var(--danger);
    font-weight: 550;
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
