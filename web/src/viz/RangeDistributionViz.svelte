<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  type RangeRow = {
    mac: string
    label: string
    configured: boolean
    min: number | null
    max: number | null
    belowPct: number
    withinPct: number
    abovePct: number
    uncoveredPct: number
    pctOutsideCovered: number
    excursions: number
    longestExcursionMin: number
    baselineOutsidePct?: number | null
  }

  let {
    data,
    metric = 'temperature',
    onMetricChange,
  }: {
    data: { metric?: string; rows?: RangeRow[]; configuredCount?: number }
    metric?: string
    onMetricChange?: (m: string) => void
  } = $props()

  let rows = $derived(data.rows ?? [])
  let unit = $derived(metric === 'humidity' ? '%' : '°C')

  function limitText(r: RangeRow): string {
    if (r.min != null && r.max != null) return `${r.min}–${r.max} ${unit}`
    if (r.min != null) return `≥ ${r.min} ${unit}`
    if (r.max != null) return `≤ ${r.max} ${unit}`
    return 'Not configured'
  }
</script>

<div class="rng-wrap">
  <div class="rng-bar">
    <div class="rng-modes">
      <button
        type="button"
        class:active={metric !== 'humidity'}
        onclick={() => onMetricChange?.('temperature')}
      >
        Temperature
      </button>
      <button
        type="button"
        class:active={metric === 'humidity'}
        onclick={() => onMetricChange?.('humidity')}
      >
        Humidity
      </button>
    </div>
    <div class="rng-key">
      <span><i style:background="var(--s3)"></i>Below</span>
      <span><i style:background="var(--green)"></i>Within</span>
      <span><i style:background="var(--danger)"></i>Above</span>
      <span><i style:background="var(--grid)"></i>No data</span>
    </div>
  </div>

  {#if !(data.configuredCount ?? 0)}
    <p class="viz-empty">
      No expected {metric} limits configured. Set bounds under Settings → Analysis context.
    </p>
  {:else}
    <div class="rng-list">
      {#each rows.filter((r) => r.configured) as r}
        <div class="rng-row">
          <div class="rng-top">
            <strong>{r.label}</strong>
            <span class="limit">Limit: {limitText(r)}</span>
            <span class="summary">
              {r.pctOutsideCovered}% outside covered ({r.excursions} excursion{r.excursions === 1
                ? ''
                : 's'})
              {#if r.baselineOutsidePct != null}
                · Prior: {r.baselineOutsidePct}%
              {/if}
            </span>
          </div>
          <div
            class="stack-bar"
            role="img"
            aria-label={`${r.label}: ${r.withinPct}% within range, ${r.abovePct}% above, ${r.belowPct}% below, ${r.uncoveredPct}% missing`}
          >
            {#if r.belowPct > 0}
              <div
                class="seg below"
                style:width={r.belowPct + '%'}
                title={`Below: ${r.belowPct}%`}
              ></div>
            {/if}
            {#if r.withinPct > 0}
              <div
                class="seg within"
                style:width={r.withinPct + '%'}
                title={`Within: ${r.withinPct}%`}
              ></div>
            {/if}
            {#if r.abovePct > 0}
              <div
                class="seg above"
                style:width={r.abovePct + '%'}
                title={`Above: ${r.abovePct}%`}
              ></div>
            {/if}
            {#if r.uncoveredPct > 0}
              <div
                class="seg missing"
                style:width={r.uncoveredPct + '%'}
                title={`Insufficient data: ${r.uncoveredPct}%`}
              ></div>
            {/if}
          </div>
          <div class="rng-nums">
            <span>Below {r.belowPct}%</span>
            <span>Within {r.withinPct}%</span>
            <span>Above {r.abovePct}%</span>
            <span>No data {r.uncoveredPct}%</span>
            {#if r.longestExcursionMin > 0}<span>
                Longest excursion {r.longestExcursionMin} min
              </span>{/if}
          </div>
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .rng-wrap {
    display: grid;
    gap: 12px;
  }
  .rng-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .rng-modes {
    display: flex;
    gap: 4px;
    background: var(--bg);
    padding: 3px;
    border-radius: 6px;
  }
  .rng-modes button {
    padding: 4px 10px;
    border-radius: 4px;
    font-size: 12px;
    color: var(--muted);
  }
  .rng-modes button.active {
    background: var(--tint);
    color: var(--accent);
  }
  .rng-key {
    display: flex;
    gap: 12px;
    flex-wrap: wrap;
    color: var(--muted);
  }
  .rng-key span {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }
  .rng-key i {
    width: 10px;
    height: 10px;
    border-radius: 2px;
    display: inline-block;
  }
  .rng-list {
    display: grid;
    gap: 12px;
  }
  .rng-row {
    display: grid;
    gap: 6px;
  }
  .rng-top {
    display: flex;
    gap: 8px 14px;
    flex-wrap: wrap;
    align-items: baseline;
    font-size: 12px;
  }
  .rng-top strong {
    color: var(--ink);
  }
  .limit {
    color: var(--accent);
  }
  .summary {
    color: var(--muted);
    margin-left: auto;
  }
  .stack-bar {
    display: flex;
    height: 16px;
    border-radius: 4px;
    overflow: hidden;
    background: var(--bg);
    border: 1px solid var(--grid);
  }
  .seg.below {
    background: var(--s3);
  }
  .seg.within {
    background: var(--green);
  }
  .seg.above {
    background: var(--danger);
  }
  .seg.missing {
    background: var(--grid);
  }
  .rng-nums {
    display: flex;
    gap: 6px 14px;
    flex-wrap: wrap;
    font-size: 11px;
    color: var(--muted);
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
