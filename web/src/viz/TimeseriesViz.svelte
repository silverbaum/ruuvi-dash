<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { palette, localDate, localTime } from '../data'
  import { stamp } from '../explore'

  type TsPoint = { t: number; v: number; lo: number; hi: number; gap?: boolean }
  type TsSeries = { mac: string; label: string; points: TsPoint[]; baseline?: TsPoint[] }
  type TsEvent = { mac: string; kind: string; start: number; time: number; amount: number }
  type SensorMeta = {
    mac: string
    label: string
    position: number
    tempMin?: number | null
    tempMax?: number | null
    humidityMin?: number | null
    humidityMax?: number | null
  }

  let {
    data,
    sensors,
    unit,
    metric,
    start,
    end,
    highlightStart = null,
    highlightEnd = null,
    onOpenExplore,
  }: {
    data: { series?: TsSeries[]; events?: TsEvent[] }
    sensors: SensorMeta[]
    unit: string
    metric: string
    start: number
    end: number
    highlightStart?: number | null
    highlightEnd?: number | null
    onOpenExplore?: (opts: { sensors: string[]; start: number; end: number; marker?: number }) => void
  } = $props()

  let hidden = $state<string[]>([])
  let hoverT = $state<number | null>(null)
  let showBaseline = $state(true)

  let series = $derived(data.series ?? [])
  let visible = $derived(series.filter((s) => !hidden.includes(s.mac)))
  let events = $derived((data.events ?? []).filter((e) => !hidden.includes(e.mac)))
  let posMap = $derived(new Map(sensors.map((s) => [s.mac, s.position])))
  let colorOf = (mac: string) => palette[(posMap.get(mac) ?? 0) % palette.length]
  let dur = $derived(Math.max(1, end - start))

  let bounds = $derived.by(() => {
    const vals: number[] = []
    for (const s of visible) {
      for (const p of s.points) vals.push(p.lo, p.hi)
      if (showBaseline && s.baseline) for (const p of s.baseline) vals.push(p.v)
    }
    if (!vals.length) return { min: 0, max: 1 }
    let lo = Math.min(...vals),
      hi = Math.max(...vals)
    const pad = Math.max((hi - lo) * 0.12, 0.4)
    return { min: lo - pad, max: hi + pad }
  })

  const xPct = (t: number) => Math.max(0, Math.min(100, ((t - start) / dur) * 100))
  const yPct = (v: number) => 100 - ((v - bounds.min) / Math.max(1e-6, bounds.max - bounds.min)) * 100

  function buildPath(pts: TsPoint[]) {
    let d = ''
    for (let i = 0; i < pts.length; i++) {
      const p = pts[i]
      const cmd = i === 0 || p.gap ? 'M' : 'L'
      d += `${cmd}${xPct(p.t).toFixed(2)} ${yPct(p.v).toFixed(2)}`
    }
    return d
  }

  function nearestVal(pts: TsPoint[], t: number): TsPoint | undefined {
    let best: TsPoint | undefined
    let bestDist = Infinity
    for (const p of pts) {
      const dist = Math.abs(p.t - t)
      if (dist < bestDist) {
        bestDist = dist
        best = p
      }
    }
    return best && bestDist <= Math.max(300, dur * 0.04) ? best : undefined
  }

  function toggle(mac: string) {
    hidden = hidden.includes(mac) ? hidden.filter((m) => m !== mac) : [...hidden, mac]
  }

  function onMove(e: PointerEvent) {
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / Math.max(1, rect.width)))
    hoverT = Math.round(start + frac * dur)
  }

  let hasBaseline = $derived(series.some((s) => s.baseline && s.baseline.length > 0))
  let rangeBand = $derived.by(() => {
    if (visible.length !== 1) return null
    const sm = sensors.find((s) => s.mac === visible[0].mac)
    if (!sm) return null
    const lo = metric === 'temperature' ? sm.tempMin : metric === 'humidity' ? sm.humidityMin : null
    const hi = metric === 'temperature' ? sm.tempMax : metric === 'humidity' ? sm.humidityMax : null
    if (lo == null && hi == null) return null
    return { lo: lo ?? null, hi: hi ?? null }
  })
</script>

<div class="viz-wrap">
  <div class="viz-toolbar">
    <div class="viz-legend">
      {#each series as s}
        <button
          type="button"
          class:muted={hidden.includes(s.mac)}
          aria-pressed={!hidden.includes(s.mac)}
          onclick={() => toggle(s.mac)}
        >
          <i style:background={colorOf(s.mac)}></i>{s.label}
        </button>
      {/each}
    </div>
    {#if hasBaseline}
      <label class="viz-toggle">
        <input type="checkbox" bind:checked={showBaseline} />
        Comparison overlay
      </label>
    {/if}
  </div>
  {#if !visible.some((s) => s.points.length)}
    <p class="viz-empty">No readings in this interval.</p>
  {:else}
    <div
      class="viz-canvas"
      role="img"
      aria-label="Time series chart"
      onpointermove={onMove}
      onpointerdown={onMove}
      onpointerleave={() => (hoverT = null)}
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
      {#if highlightStart != null && highlightEnd != null && highlightEnd > highlightStart}
        <div
          class="viz-highlight"
          style:left={xPct(highlightStart) + '%'}
          style:width={Math.max(1, xPct(highlightEnd) - xPct(highlightStart)) + '%'}
        ></div>
      {/if}
      <svg class="lines" viewBox="0 0 100 100" preserveAspectRatio="none" fill="none">
        {#if rangeBand}
          {#if rangeBand.hi != null}
            <line
              x1="0"
              x2="100"
              y1={yPct(rangeBand.hi)}
              y2={yPct(rangeBand.hi)}
              stroke="var(--danger)"
              stroke-dasharray="3 3"
              opacity="0.6"
              vector-effect="non-scaling-stroke"
            />
          {/if}
          {#if rangeBand.lo != null}
            <line
              x1="0"
              x2="100"
              y1={yPct(rangeBand.lo)}
              y2={yPct(rangeBand.lo)}
              stroke="var(--s3)"
              stroke-dasharray="3 3"
              opacity="0.6"
              vector-effect="non-scaling-stroke"
            />
          {/if}
        {/if}
        {#if showBaseline}
          {#each visible as s}
            {#if s.baseline?.length}
              <path
                d={buildPath(s.baseline)}
                stroke={colorOf(s.mac)}
                stroke-width="1.4"
                stroke-dasharray="4 4"
                opacity="0.55"
                vector-effect="non-scaling-stroke"
              />
            {/if}
          {/each}
        {/if}
        {#each visible as s}
          <path
            d={buildPath(s.points)}
            stroke={colorOf(s.mac)}
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
            vector-effect="non-scaling-stroke"
          />
        {/each}
      </svg>
      {#each events.slice(0, 30) as ev}
        <button
          type="button"
          class="ev-pin"
          style:left={xPct(ev.time) + '%'}
          title={`${ev.kind} at ${stamp(ev.time)} (${ev.amount})`}
          aria-label={`${ev.kind} event at ${stamp(ev.time)}`}
          onclick={(e) => {
            e.stopPropagation()
            onOpenExplore?.({ sensors: [ev.mac], start, end, marker: ev.time })
          }}
        ></button>
      {/each}
      {#if hoverT != null}
        {@const frac = xPct(hoverT)}
        <div class="cursor" style:left={frac + '%'}></div>
        <div class="tooltip" class:flip={frac > 55} style:left={frac + '%'}>
          <strong>{stamp(hoverT)}</strong>
          {#each visible as s}
            {@const pt = nearestVal(s.points, hoverT)}
            {#if pt}
              <div>
                <i style:background={colorOf(s.mac)}></i>{s.label}
                <b>{pt.v.toFixed(1)} {unit}</b>
              </div>
            {/if}
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .viz-wrap {
    display: grid;
    gap: 10px;
  }
  .viz-toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .viz-legend {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 14px;
  }
  .viz-legend button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--ink);
  }
  .viz-legend button.muted {
    opacity: 0.45;
    text-decoration: line-through;
  }
  .viz-legend i {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    display: inline-block;
  }
  .viz-toggle {
    flex-direction: row;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--muted);
    cursor: pointer;
  }
  .viz-toggle input {
    width: 14px;
    height: 14px;
    min-height: 0;
    margin: 0;
    accent-color: var(--accent);
  }
  .viz-canvas {
    position: relative;
    height: 190px;
    margin: 12px 12px 28px 48px;
    font-size: 11px;
    color: var(--muted);
    cursor: crosshair;
    touch-action: pan-y;
  }
  .viz-highlight {
    position: absolute;
    top: 0;
    bottom: 0;
    background: color-mix(in srgb, var(--accent) 16%, transparent);
    border-inline: 1px dashed color-mix(in srgb, var(--accent) 55%, transparent);
    pointer-events: none;
  }
  .ev-pin {
    position: absolute;
    top: -6px;
    width: 9px;
    height: 9px;
    transform: translateX(-50%) rotate(45deg);
    background: var(--accent);
    border: 1px solid var(--paper);
    border-radius: 2px;
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
    padding: 18px 0;
  }
</style>
