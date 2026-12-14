<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { divergingColor, sequentialColor } from '../analysis'

  type HeatCell = {
    v: number
    raw: number
    coveredPct: number
    events?: number
    outsidePct?: number
    start: number
    end: number
  }

  let {
    data,
    unit,
    mode = 'value',
    onModeChange,
    onOpenExplore,
  }: {
    data: {
      sensorMac?: string
      sensorLabel?: string
      dates?: string[]
      cells?: (HeatCell | null)[][]
      min?: number
      max?: number
      diverging?: boolean
      overallMean?: number
      overallMedian?: number
      hasRange?: boolean
    }
    unit: string
    mode?: string
    onModeChange?: (m: string) => void
    onOpenExplore?: (opts: { sensors: string[]; start: number; end: number }) => void
  } = $props()

  let dates = $derived(data.dates ?? [])
  let cells = $derived(data.cells ?? [])
  let minVal = $derived(data.min ?? 0)
  let maxVal = $derived(data.max ?? 1)
  let maxAbs = $derived(Math.max(Math.abs(minVal), Math.abs(maxVal), 0.1))
  let hovered = $state<{ date: string; hour: number; cell: HeatCell | null } | null>(null)

  function bg(cell: HeatCell | null): string {
    if (!cell) return ''
    if (data.diverging) return divergingColor(cell.v, maxAbs)
    const span = maxVal - minVal
    const t = span > 1e-6 ? (cell.v - minVal) / span : 0.5
    return sequentialColor(t)
  }

  function formatCell(cell: HeatCell): string {
    if (mode === 'range_outside') return `${cell.v.toFixed(0)}% outside range`
    if (mode === 'events') return `${cell.v} event${cell.v === 1 ? '' : 's'}`
    if (data.diverging)
      return `${cell.v > 0 ? '+' : ''}${cell.v.toFixed(1)} ${unit} (avg ${cell.raw.toFixed(1)} ${unit})`
    return `${cell.v.toFixed(1)} ${unit}`
  }

  const modes = [
    { id: 'value', label: 'Absolute' },
    { id: 'mean_diff', label: 'vs Mean' },
    { id: 'median_diff', label: 'vs Median' },
    { id: 'range_outside', label: 'Outside range' },
    { id: 'events', label: 'Events' },
  ]
</script>

<div class="heat-wrap">
  <div class="heat-bar">
    <div class="heat-modes" role="group" aria-label="Heatmap display mode">
      {#each modes as m}
        {#if m.id !== 'range_outside' || data.hasRange}
          <button type="button" class:active={mode === m.id} onclick={() => onModeChange?.(m.id)}>
            {m.label}
          </button>
        {/if}
      {/each}
    </div>
    <div class="heat-readout">
      {#if hovered}
        <strong>{hovered.date} · {String(hovered.hour).padStart(2, '0')}:00</strong>
        {#if hovered.cell}
          <span>{formatCell(hovered.cell)} · {hovered.cell.coveredPct}% covered</span>
        {:else}
          <span>No supported readings</span>
        {/if}
      {:else}
        <span>Click any cell to open that day in Explore</span>
      {/if}
    </div>
  </div>

  {#if !dates.length}
    <p class="viz-empty">No daily heatmap data available for this range.</p>
  {:else}
    <div class="heat-scroll">
      <div class="heat-grid" style:--cols="24">
        <div class="heat-corner">Date</div>
        {#each Array(24) as _, h}
          <div class="heat-hour">{h % 3 === 0 ? String(h).padStart(2, '0') : ''}</div>
        {/each}
        {#each dates as date, r}
          <div class="heat-date">{date.slice(5)}</div>
          {#each Array(24) as _, h}
            {@const cell = cells[r]?.[h] ?? null}
            <button
              type="button"
              class="heat-cell"
              class:missing={!cell}
              style:background={bg(cell)}
              aria-label={cell
                ? `${date} ${String(h).padStart(2, '0')}:00 — ${formatCell(cell)}`
                : `${date} ${String(h).padStart(2, '0')}:00 — missing data`}
              onmouseenter={() => (hovered = { date, hour: h, cell })}
              onfocus={() => (hovered = { date, hour: h, cell })}
              onclick={() => {
                if (cell && data.sensorMac) {
                  onOpenExplore?.({
                    sensors: [data.sensorMac],
                    start: cell.start - h * 3600,
                    end: cell.start + (24 - h) * 3600,
                  })
                }
              }}
            ></button>
          {/each}
        {/each}
      </div>
    </div>
    <div class="heat-scale">
      <span>
        {minVal.toFixed(1)}{mode === 'range_outside' ? '%' : mode === 'events' ? '' : ' ' + unit}
      </span>
      <div class="scale-bar" class:diverging={data.diverging}></div>
      <span>
        {maxVal.toFixed(1)}{mode === 'range_outside' ? '%' : mode === 'events' ? '' : ' ' + unit}
      </span>
      <span class="missing-key"><i class="missing-box"></i>Missing</span>
    </div>
  {/if}
</div>

<style>
  .heat-wrap {
    display: grid;
    gap: 10px;
  }
  .heat-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px 12px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .heat-modes {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    background: var(--bg);
    padding: 3px;
    border-radius: 6px;
  }
  .heat-modes button {
    padding: 4px 9px;
    border-radius: 4px;
    font-size: 12px;
    color: var(--muted);
  }
  .heat-modes button.active {
    background: var(--tint);
    color: var(--accent);
  }
  .heat-readout {
    color: var(--muted);
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .heat-readout strong {
    color: var(--ink);
  }
  .heat-scroll {
    overflow-x: auto;
  }
  .heat-grid {
    display: grid;
    grid-template-columns: 52px repeat(24, minmax(14px, 1fr));
    gap: 2px;
    min-width: 400px;
    align-items: center;
  }
  .heat-corner,
  .heat-hour,
  .heat-date {
    font-size: 10px;
    color: var(--muted);
    text-align: center;
  }
  .heat-date {
    text-align: left;
    padding-right: 4px;
    white-space: nowrap;
  }
  .heat-cell {
    height: 18px;
    border-radius: 2px;
    border: 1px solid transparent;
  }
  .heat-cell:hover,
  .heat-cell:focus-visible {
    border-color: var(--ink);
    outline: none;
  }
  .heat-cell.missing,
  .missing-box {
    background: repeating-linear-gradient(
      -45deg,
      var(--bg),
      var(--bg) 3px,
      var(--grid) 3px,
      var(--grid) 5px
    );
  }
  .heat-scale {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 11px;
    color: var(--muted);
    flex-wrap: wrap;
  }
  .scale-bar {
    height: 8px;
    width: 120px;
    border-radius: 4px;
    background: linear-gradient(
      90deg,
      rgb(34 96 118),
      rgb(72 168 152),
      rgb(224 176 112),
      rgb(231 122 98)
    );
  }
  .scale-bar.diverging {
    background: linear-gradient(90deg, var(--s3), var(--raised), var(--danger));
  }
  .missing-key {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    margin-left: auto;
  }
  .missing-box {
    display: inline-block;
    width: 12px;
    height: 12px;
    border-radius: 2px;
    border: 1px solid var(--line);
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
