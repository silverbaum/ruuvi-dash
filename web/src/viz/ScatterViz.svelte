<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { stamp } from '../explore'

  type ScatterPt = { t: number; x: number; y: number; hour: number }

  let {
    data,
    onOpenExplore,
  }: {
    data: {
      sensorA?: string
      labelA?: string
      sensorB?: string
      labelB?: string
      metricX?: string
      unitX?: string
      metricY?: string
      unitY?: string
      points?: ScatterPt[]
      correlation?: number | null
      rSquared?: number | null
      slope?: number | null
      intercept?: number | null
      hasTrend?: boolean
      sampleCount?: number
      overlapPct?: number
    }
    onOpenExplore?: (opts: { sensors: string[]; start: number; end: number; marker?: number }) => void
  } = $props()

  let points = $derived(data.points ?? [])
  let hovered = $state<ScatterPt | null>(null)
  let showTrend = $state(true)

  let bounds = $derived.by(() => {
    if (!points.length) return { xMin: 0, xMax: 1, yMin: 0, yMax: 1 }
    const xs = points.map((p) => p.x)
    const ys = points.map((p) => p.y)
    const xLo = Math.min(...xs),
      xHi = Math.max(...xs)
    const yLo = Math.min(...ys),
      yHi = Math.max(...ys)
    const xPad = Math.max((xHi - xLo) * 0.1, 0.3)
    const yPad = Math.max((yHi - yLo) * 0.1, 0.3)
    return { xMin: xLo - xPad, xMax: xHi + xPad, yMin: yLo - yPad, yMax: yHi + yPad }
  })

  const sx = (v: number) => ((v - bounds.xMin) / Math.max(1e-6, bounds.xMax - bounds.xMin)) * 100
  const sy = (v: number) => 100 - ((v - bounds.yMin) / Math.max(1e-6, bounds.yMax - bounds.yMin)) * 100

  function hourColor(h: number): string {
    if (h < 6 || h >= 22) return 'var(--s3)' // Night
    if (h < 12) return 'var(--s0)' // Morning
    if (h < 18) return 'var(--accent)' // Afternoon
    return 'var(--s4)' // Evening
  }
</script>

<div class="scat-wrap">
  <div class="scat-stats">
    <span><strong>r</strong> {data.correlation != null ? data.correlation.toFixed(2) : '—'}</span>
    {#if data.rSquared != null}<span><strong>R²</strong> {data.rSquared.toFixed(2)}</span>{/if}
    <span><strong>n</strong> {data.sampleCount ?? 0} intervals</span>
    <span><strong>Overlap</strong> {data.overlapPct ?? 0}%</span>
    {#if data.hasTrend}
      <label class="trend-chk"><input type="checkbox" bind:checked={showTrend} />Trend line</label>
    {/if}
  </div>

  {#if !points.length}
    <p class="viz-empty">No overlapping intervals available for scatter plot.</p>
  {:else}
    <div class="scat-plot" role="img" aria-label="Scatter plot">
      {#each Array(5) as _, i}
        {@const frac = i / 4}
        <div class="gridline" style:top={frac * 100 + '%'}>
          <span>{(bounds.yMax - (bounds.yMax - bounds.yMin) * frac).toFixed(1)}</span>
        </div>
      {/each}
      {#each Array(5) as _, i}
        {@const frac = i / 4}
        <span class="time-tick" class:first={i === 0} class:last={i === 4} style:left={frac * 100 + '%'}>
          {(bounds.xMin + (bounds.xMax - bounds.xMin) * frac).toFixed(1)}
        </span>
      {/each}
      <svg class="lines" viewBox="0 0 100 100" preserveAspectRatio="none">
        {#if showTrend && data.hasTrend && data.slope != null && data.intercept != null}
          {@const y1 = data.slope * bounds.xMin + data.intercept}
          {@const y2 = data.slope * bounds.xMax + data.intercept}
          <line
            x1="0"
            x2="100"
            y1={sy(y1)}
            y2={sy(y2)}
            stroke="var(--ink)"
            stroke-width="1.5"
            stroke-dasharray="4 3"
            opacity="0.7"
            vector-effect="non-scaling-stroke"
          />
        {/if}
      </svg>
      {#each points as pt}
        <button
          type="button"
          class="dot-pt"
          style:left={sx(pt.x) + '%'}
          style:top={sy(pt.y) + '%'}
          style:background={hourColor(pt.hour)}
          aria-label={`${stamp(pt.t)}: ${pt.x} ${data.unitX}, ${pt.y} ${data.unitY}`}
          onmouseenter={() => (hovered = pt)}
          onfocus={() => (hovered = pt)}
          onmouseleave={() => (hovered = null)}
          onclick={() => {
            if (data.sensorA && data.sensorB) {
              const s = [...new Set([data.sensorA, data.sensorB])]
              onOpenExplore?.({ sensors: s, start: pt.t - 3600, end: pt.t + 3600, marker: pt.t })
            }
          }}
        ></button>
      {/each}
      {#if hovered}
        <div class="tooltip" class:flip={sx(hovered.x) > 55} style:left={sx(hovered.x) + '%'}>
          <strong>{stamp(hovered.t)}</strong>
          <div>{data.labelA} ({data.metricX}) <b>{hovered.x} {data.unitX}</b></div>
          <div>{data.labelB} ({data.metricY}) <b>{hovered.y} {data.unitY}</b></div>
        </div>
      {/if}
    </div>
    <div class="scat-axes">
      <span>X: {data.labelA} · {data.metricX} ({data.unitX})</span>
      <span>Y: {data.labelB} · {data.metricY} ({data.unitY})</span>
      <span class="tod-key">
        <i style:background="var(--s3)"></i>Night
        <i style:background="var(--s0)"></i>Morning
        <i style:background="var(--accent)"></i>Afternoon
        <i style:background="var(--s4)"></i>Evening
      </span>
    </div>
  {/if}
</div>

<style>
  .scat-wrap {
    display: grid;
    gap: 8px;
  }
  .scat-stats,
  .scat-axes {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 14px;
    font-size: 12px;
    color: var(--muted);
    align-items: center;
  }
  .scat-stats strong {
    color: var(--ink);
    margin-right: 4px;
  }
  .trend-chk {
    flex-direction: row;
    align-items: center;
    gap: 6px;
    margin-left: auto;
    font-size: 12px;
    cursor: pointer;
  }
  .trend-chk input {
    width: 14px;
    height: 14px;
    min-height: 0;
    margin: 0;
    accent-color: var(--accent);
  }
  .scat-plot {
    position: relative;
    height: 210px;
    margin: 12px 16px 28px 46px;
    font-size: 11px;
    color: var(--muted);
  }
  .dot-pt {
    position: absolute;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    opacity: 0.78;
    transform: translate(-50%, -50%);
    border: 1px solid var(--paper);
  }
  .dot-pt:hover,
  .dot-pt:focus-visible {
    width: 11px;
    height: 11px;
    opacity: 1;
    z-index: 2;
    outline: none;
  }
  .tod-key {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-left: auto;
  }
  .tod-key i {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    display: inline-block;
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
