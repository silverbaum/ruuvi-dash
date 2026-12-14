<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  type LagPt = { minutes: number; r: number | null; samples: number }
  type SeriesPt = { t: number; a: number | null; b: number | null }

  let {
    data,
  }: {
    data: {
      labelA?: string
      labelB?: string
      signConvention?: string
      lags?: LagPt[]
      bestLagMinutes?: number | null
      bestLagR?: number | null
      suppressed?: boolean
      series?: SeriesPt[]
    }
  } = $props()

  let lags = $derived(data.lags ?? [])
  let hovered = $state<LagPt | null>(null)
</script>

<div class="lag-wrap">
  <div class="lag-head">
    <strong>{data.labelA ?? 'Sensor A'} → {data.labelB ?? 'Sensor B'}</strong>
    {#if !data.suppressed && data.bestLagMinutes != null && data.bestLagR != null}
      <span class="badge-strong">
        Strongest supported delay: {data.bestLagMinutes > 0 ? '+' : ''}{data.bestLagMinutes} min (r = {data.bestLagR.toFixed(
          2,
        )})
      </span>
    {:else}
      <span class="badge-muted">No clear delay supported above lag 0</span>
    {/if}
  </div>

  {#if !lags.length}
    <p class="viz-empty">Insufficient aligned data to evaluate candidate delays.</p>
  {:else}
    <div class="lag-bars" role="img" aria-label="Cross-correlation across time delays">
      <div class="zero-line"></div>
      {#each lags as pt}
        {@const val = pt.r ?? 0}
        {@const pct = Math.min(48, Math.abs(val) * 48)}
        {@const isBest = !data.suppressed && pt.minutes === data.bestLagMinutes}
        <button
          type="button"
          class="lag-col"
          class:best={isBest}
          aria-label={`Lag ${pt.minutes} min: r = ${pt.r != null ? pt.r.toFixed(2) : 'unavailable'}`}
          onmouseenter={() => (hovered = pt)}
          onfocus={() => (hovered = pt)}
          onmouseleave={() => (hovered = null)}
        >
          {#if pt.r != null}
            <span
              class="bar"
              class:pos={val >= 0}
              class:neg={val < 0}
              style:height={pct + '%'}
              style:bottom={val >= 0 ? '50%' : 'auto'}
              style:top={val < 0 ? '50%' : 'auto'}
            ></span>
          {/if}
          {#if pt.minutes === 0}<span class="zero-tick">0</span>{/if}
        </button>
      {/each}
    </div>
    <div class="lag-footer">
      <span>{lags[0]?.minutes ?? 0} min</span>
      <span>
        {#if hovered}
          Lag {hovered.minutes > 0 ? '+' : ''}{hovered.minutes} min:
          <strong>{hovered.r != null ? `r = ${hovered.r.toFixed(2)}` : 'Unavailable'}</strong>
          ({hovered.samples} pairs)
        {:else}
          0 min (simultaneous)
        {/if}
      </span>
      <span>+{lags.at(-1)?.minutes ?? 0} min</span>
    </div>
  {/if}
</div>

<style>
  .lag-wrap {
    display: grid;
    gap: 10px;
  }
  .lag-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px 12px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .badge-strong {
    color: var(--accent);
    font-weight: 560;
  }
  .badge-muted {
    color: var(--muted);
  }
  .lag-bars {
    position: relative;
    display: flex;
    align-items: stretch;
    gap: 2px;
    height: 150px;
    padding: 8px 4px;
    background: var(--bg);
    border-radius: 6px;
    border: 1px solid var(--grid);
  }
  .zero-line {
    position: absolute;
    left: 0;
    right: 0;
    top: 50%;
    height: 1px;
    background: var(--line);
    pointer-events: none;
  }
  .lag-col {
    position: relative;
    flex: 1;
    height: 100%;
    border-radius: 3px;
  }
  .lag-col:hover {
    background: var(--raised);
  }
  .bar {
    position: absolute;
    left: 18%;
    right: 18%;
    border-radius: 2px;
    background: var(--s0);
  }
  .bar.neg {
    background: var(--danger);
  }
  .lag-col.best .bar {
    background: var(--accent);
  }
  .zero-tick {
    position: absolute;
    bottom: 2px;
    left: 50%;
    transform: translateX(-50%);
    font-size: 10px;
    color: var(--muted);
  }
  .lag-footer {
    display: flex;
    justify-content: space-between;
    font-size: 11px;
    color: var(--muted);
  }
  .lag-footer strong {
    color: var(--ink);
  }
  .viz-empty {
    font-size: 13px;
    color: var(--muted);
  }
</style>
