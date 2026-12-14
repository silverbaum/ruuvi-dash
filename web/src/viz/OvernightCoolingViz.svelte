<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  type CurvePt = { offsetMin: number; abs: number | null; rel: number | null }
  type NightCurve = {
    date: string
    start: number
    end: number
    qualifying: boolean
    tempChange: number | null
    ratePerHour: number | null
    coveragePct: number
    points: CurvePt[]
  }
  type MedPt = {
    offsetMin: number
    absMed: number | null
    absP25: number | null
    absP75: number | null
    relMed: number | null
    relP25: number | null
    relP75: number | null
  }

  let {
    data,
    mode = 'absolute',
    onModeChange,
    onOpenExplore,
  }: {
    data: {
      sensorMac?: string
      sensorLabel?: string
      outdoorLabel?: string
      nights?: NightCurve[]
      median?: MedPt[]
      outdoorMedian?: CurvePt[]
      stats?: {
        qualifying: number
        total: number
        meanChange: number | null
        medianChange: number | null
        maxCooling: number | null
        meanRate: number | null
      }
    }
    mode?: string
    onModeChange?: (m: string) => void
    onOpenExplore?: (opts: { sensors: string[]; start: number; end: number }) => void
  } = $props()

  let onlyQualifying = $state(true)
  let selectedDate = $state('')

  let nights = $derived((data.nights ?? []).filter((n) => !onlyQualifying || n.qualifying))
  let latestNight = $derived(nights.at(-1) ?? null)
  let focusedNight = $derived(nights.find((n) => n.date === selectedDate) ?? latestNight)
  let median = $derived(data.median ?? [])
  let isRel = $derived(mode === 'relative')

  let bounds = $derived.by(() => {
    const vals: number[] = []
    if (isRel) vals.push(0)
    for (const n of nights) {
      for (const p of n.points) {
        const v = isRel ? p.rel : p.abs
        if (v != null) vals.push(v)
      }
    }
    for (const m of median) {
      const v = isRel ? m.relMed : m.absMed
      if (v != null) vals.push(v)
    }
    if (!vals.length) return { min: 0, max: 1 }
    const lo = Math.min(...vals),
      hi = Math.max(...vals)
    const pad = Math.max((hi - lo) * 0.14, 0.3)
    return { min: lo - pad, max: hi + pad }
  })

  const xAt = (offsetMin: number) => (offsetMin / 465) * 100
  const yAt = (v: number) => 100 - ((v - bounds.min) / Math.max(1e-6, bounds.max - bounds.min)) * 100

  function buildPath(pts: { offsetMin: number; v: number | null }[]) {
    let d = ''
    let open = false
    for (const p of pts) {
      if (p.v == null) {
        open = false
        continue
      }
      d += `${open ? 'L' : 'M'}${xAt(p.offsetMin).toFixed(2)} ${yAt(p.v).toFixed(2)}`
      open = true
    }
    return d
  }

  const timeTicks = ['22:00', '00:00', '02:00', '04:00', '06:00']
</script>

<div class="night-wrap">
  <div class="night-bar">
    <div class="night-modes">
      <button type="button" class:active={!isRel} onclick={() => onModeChange?.('absolute')}>
        Absolute (°C)
      </button>
      <button type="button" class:active={isRel} onclick={() => onModeChange?.('relative')}>
        Relative change (Δ°C)
      </button>
    </div>
    <label class="qual-chk">
      <input type="checkbox" bind:checked={onlyQualifying} />
      Qualifying nights only ({data.stats?.qualifying ?? 0}/{data.stats?.total ?? 0})
    </label>
  </div>

  {#if data.stats && data.stats.qualifying > 0}
    <div class="night-stats">
      <span>
        Mean change <b>
          {data.stats.meanChange != null
            ? `${data.stats.meanChange > 0 ? '+' : ''}${data.stats.meanChange.toFixed(2)} °C`
            : '—'}
        </b>
      </span>
      <span>
        Median <b>
          {data.stats.medianChange != null
            ? `${data.stats.medianChange > 0 ? '+' : ''}${data.stats.medianChange.toFixed(2)} °C`
            : '—'}
        </b>
      </span>
      <span>
        Avg rate <b>
          {data.stats.meanRate != null
            ? `${data.stats.meanRate > 0 ? '+' : ''}${data.stats.meanRate.toFixed(2)} °C/h`
            : '—'}
        </b>
      </span>
      {#if data.stats.maxCooling != null}
        <span>Strongest cooling <b>{data.stats.maxCooling.toFixed(2)} °C</b></span>
      {/if}
    </div>
  {/if}

  {#if !nights.length}
    <p class="viz-empty">No complete overnight periods (22:00–06:00) in this range.</p>
  {:else}
    <div class="night-canvas" role="img" aria-label="Overnight cooling curves">
      {#each Array(5) as _, i}
        {@const frac = i / 4}
        {@const v = bounds.max - (bounds.max - bounds.min) * frac}
        <div class="gridline" style:top={frac * 100 + '%'}>
          <span>{isRel && v > 0 ? '+' : ''}{v.toFixed(1)}{i === 0 ? '°C' : ''}</span>
        </div>
      {/each}
      {#each timeTicks as label, i}
        <span class="time-tick" class:first={i === 0} class:last={i === 4} style:left={i * 25 + '%'}>
          {label}
        </span>
      {/each}
      <svg class="lines" viewBox="0 0 100 100" preserveAspectRatio="none" fill="none">
        {#if isRel}
          <line
            x1="0"
            x2="100"
            y1={yAt(0)}
            y2={yAt(0)}
            stroke="var(--line)"
            stroke-width="1"
            vector-effect="non-scaling-stroke"
          />
        {/if}
        {#each nights as n}
          {@const isFocus = n.date === focusedNight?.date}
          {#if !isFocus}
            <path
              d={buildPath(n.points.map((p) => ({ offsetMin: p.offsetMin, v: isRel ? p.rel : p.abs })))}
              stroke="var(--muted)"
              stroke-width="1.1"
              opacity="0.3"
              vector-effect="non-scaling-stroke"
            />
          {/if}
        {/each}
        {#if median.length}
          <path
            d={buildPath(
              median.map((m) => ({ offsetMin: m.offsetMin, v: isRel ? m.relMed : m.absMed })),
            )}
            stroke="var(--s0)"
            stroke-width="2"
            stroke-dasharray="5 3"
            vector-effect="non-scaling-stroke"
          />
        {/if}
        {#if data.outdoorMedian?.length && isRel}
          <path
            d={buildPath(data.outdoorMedian.map((p) => ({ offsetMin: p.offsetMin, v: p.rel })))}
            stroke="var(--s3)"
            stroke-width="1.5"
            stroke-dasharray="2 3"
            vector-effect="non-scaling-stroke"
          />
        {/if}
        {#if focusedNight}
          <path
            d={buildPath(
              focusedNight.points.map((p) => ({ offsetMin: p.offsetMin, v: isRel ? p.rel : p.abs })),
            )}
            stroke="var(--accent)"
            stroke-width="2.4"
            stroke-linecap="round"
            vector-effect="non-scaling-stroke"
          />
        {/if}
      </svg>
    </div>
    <div class="night-chips">
      {#each nights as n}
        <button
          type="button"
          class:active={focusedNight?.date === n.date}
          onclick={() => (selectedDate = n.date)}
        >
          {n.date.slice(5)}
          {#if n.tempChange != null}
            <small>{n.tempChange > 0 ? '+' : ''}{n.tempChange.toFixed(1)}°</small>
          {/if}
        </button>
      {/each}
      {#if focusedNight && data.sensorMac}
        <button
          type="button"
          class="link open-night"
          onclick={() =>
            onOpenExplore?.({
              sensors: [data.sensorMac!],
              start: focusedNight!.start,
              end: focusedNight!.end,
            })}
        >
          Open {focusedNight.date} in Explore
        </button>
      {/if}
    </div>
  {/if}
</div>

<style>
  .night-wrap {
    display: grid;
    gap: 10px;
  }
  .night-bar,
  .night-stats {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px 14px;
    flex-wrap: wrap;
    font-size: 12px;
    color: var(--muted);
  }
  .night-stats {
    justify-content: flex-start;
  }
  .night-stats b {
    color: var(--ink);
    margin-left: 4px;
  }
  .night-modes {
    display: flex;
    gap: 4px;
    background: var(--bg);
    padding: 3px;
    border-radius: 6px;
  }
  .night-modes button {
    padding: 4px 10px;
    border-radius: 4px;
    font-size: 12px;
    color: var(--muted);
  }
  .night-modes button.active {
    background: var(--tint);
    color: var(--accent);
  }
  .qual-chk {
    flex-direction: row;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    cursor: pointer;
  }
  .qual-chk input {
    width: 14px;
    height: 14px;
    min-height: 0;
    margin: 0;
    accent-color: var(--accent);
  }
  .night-canvas {
    position: relative;
    height: 190px;
    margin: 12px 12px 28px 48px;
    font-size: 11px;
    color: var(--muted);
  }
  .night-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .night-chips button:not(.link) {
    padding: 4px 9px;
    font-size: 11px;
    border-radius: 4px;
    background: var(--bg);
    border: 1px solid var(--grid);
    color: var(--muted);
    display: inline-flex;
    gap: 5px;
  }
  .night-chips button.active {
    background: var(--tint);
    border-color: var(--accent);
    color: var(--accent);
  }
  .open-night {
    margin-left: auto;
    font-size: 12px;
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
