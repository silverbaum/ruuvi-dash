<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { ArrowLeftRight } from '@lucide/svelte'
  import { localDate, localTime } from '../data'
  import { stamp } from '../explore'

  type DiffPt = {
    t: number
    diff: number | null
    a?: number | null
    b?: number | null
    baselineDiff?: number | null
  }

  let {
    data,
    unit,
    start,
    end,
    onSwap,
  }: {
    data: {
      sensorA?: string
      labelA?: string
      sensorB?: string
      labelB?: string
      points?: DiffPt[]
      stats?: {
        meanDiff: number
        minDiff: number
        maxDiff: number
        sd: number
        overlapPct: number
        samples: number
      }
    }
    unit: string
    start: number
    end: number
    onSwap?: () => void
  } = $props()

  let swapped = $state(false)
  let hoverIdx = $state<number | null>(null)
  let points = $derived(data.points ?? [])
  let dur = $derived(Math.max(1, end - start))
  let sign = $derived(swapped ? -1 : 1)
  let labelA = $derived(swapped ? data.labelB : data.labelA)
  let labelB = $derived(swapped ? data.labelA : data.labelB)

  let bounds = $derived.by(() => {
    const vals: number[] = [0]
    for (const p of points) {
      if (p.diff != null) vals.push(p.diff * sign)
      if (p.baselineDiff != null) vals.push(p.baselineDiff * sign)
    }
    const lo = Math.min(...vals),
      hi = Math.max(...vals)
    const pad = Math.max((hi - lo) * 0.15, 0.3)
    return { min: lo - pad, max: hi + pad }
  })

  const xPct = (t: number) => Math.max(0, Math.min(100, ((t - start) / dur) * 100))
  const yPct = (v: number) => 100 - ((v - bounds.min) / Math.max(1e-6, bounds.max - bounds.min)) * 100
  let zeroY = $derived(yPct(0))

  function pathFor(key: 'diff' | 'baselineDiff') {
    let d = ''
    let open = false
    for (const p of points) {
      const v = p[key]
      if (v == null) {
        open = false
        continue
      }
      d += `${open ? 'L' : 'M'}${xPct(p.t).toFixed(2)} ${yPct(v * sign).toFixed(2)}`
      open = true
    }
    return d
  }

  function onMove(e: PointerEvent) {
    if (!points.length) return
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / Math.max(1, rect.width)))
    hoverIdx = Math.round(frac * (points.length - 1))
  }

  let hovered = $derived(hoverIdx != null ? points[hoverIdx] : null)
</script>

<div class="diff-wrap">
  <div class="diff-head">
    <div class="diff-meta">
      <strong>{labelA ?? 'A'} − {labelB ?? 'B'}</strong>
      {#if data.stats}
        <span>
          Mean {(data.stats.meanDiff * sign > 0 ? '+' : '') + (data.stats.meanDiff * sign).toFixed(2)}
          {unit}
        </span>
        <span>Overlap {data.stats.overlapPct}%</span>
      {/if}
    </div>
    <button
      type="button"
      class="secondary swap-btn"
      onclick={() => {
        swapped = !swapped
        onSwap?.()
      }}
    >
      <ArrowLeftRight size={14} />Swap A / B
    </button>
  </div>

  {#if !points.some((p) => p.diff != null)}
    <p class="viz-empty">No overlapping intervals between these two sensors.</p>
  {:else}
    <div
      class="diff-canvas"
      role="img"
      aria-label="Cross-sensor difference chart"
      onpointermove={onMove}
      onpointerdown={onMove}
      onpointerleave={() => (hoverIdx = null)}
    >
      {#each Array(5) as _, i}
        {@const frac = i / 4}
        {@const v = bounds.max - (bounds.max - bounds.min) * frac}
        <div class="gridline" style:top={frac * 100 + '%'}>
          <span>{(v > 0 ? '+' : '') + v.toFixed(1)}{i === 0 ? unit : ''}</span>
        </div>
      {/each}
      {#each Array(5) as _, i}
        {@const t = start + (dur * i) / 4}
        <span class="time-tick" class:first={i === 0} class:last={i === 4} style:left={i * 25 + '%'}>
          {dur > 86400 ? localDate(t) : localTime(t)}
        </span>
      {/each}
      <svg class="lines" viewBox="0 0 100 100" preserveAspectRatio="none" fill="none">
        <rect x="0" y="0" width="100" height={Math.max(0, zeroY)} fill="var(--danger)" opacity="0.06" />
        <rect
          x="0"
          y={zeroY}
          width="100"
          height={Math.max(0, 100 - zeroY)}
          fill="var(--s3)"
          opacity="0.06"
        />
        <line
          x1="0"
          x2="100"
          y1={zeroY}
          y2={zeroY}
          stroke="var(--muted)"
          stroke-width="1.2"
          vector-effect="non-scaling-stroke"
        />
        <path
          d={pathFor('baselineDiff')}
          stroke="var(--muted)"
          stroke-width="1.4"
          stroke-dasharray="4 4"
          opacity="0.65"
          vector-effect="non-scaling-stroke"
        />
        <path
          d={pathFor('diff')}
          stroke="var(--accent)"
          stroke-width="2"
          stroke-linecap="round"
          stroke-linejoin="round"
          vector-effect="non-scaling-stroke"
        />
      </svg>
      {#if hovered}
        {@const frac = xPct(hovered.t)}
        <div class="cursor" style:left={frac + '%'}></div>
        <div class="tooltip" class:flip={frac > 55} style:left={frac + '%'}>
          <strong>{stamp(hovered.t)}</strong>
          <div>
            Difference
            <b>
              {hovered.diff != null
                ? `${hovered.diff * sign > 0 ? '+' : ''}${(hovered.diff * sign).toFixed(2)} ${unit}`
                : '—'}
            </b>
          </div>
          {#if hovered.a != null && hovered.b != null}
            <div>{labelA} <b>{(swapped ? hovered.b : hovered.a).toFixed(1)} {unit}</b></div>
            <div>{labelB} <b>{(swapped ? hovered.a : hovered.b).toFixed(1)} {unit}</b></div>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .diff-wrap {
    display: grid;
    gap: 10px;
  }
  .diff-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .diff-meta {
    display: flex;
    gap: 10px;
    flex-wrap: wrap;
    color: var(--muted);
  }
  .diff-meta strong {
    color: var(--ink);
  }
  .swap-btn {
    min-height: 30px;
    padding: 0 10px;
    font-size: 12px;
  }
  .diff-canvas {
    position: relative;
    height: 190px;
    margin: 12px 12px 28px 52px;
    font-size: 11px;
    color: var(--muted);
    cursor: crosshair;
    touch-action: pan-y;
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
