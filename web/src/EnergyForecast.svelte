<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { formatCents, helsinkiDate, type EnergySnapshot } from './energy'
  let { energy }: { energy: EnergySnapshot } = $props()
  let week = $derived(energy.outlook)
  let top = $derived(Math.max(1, ...(week?.days.map((d) => d.high ?? 0) ?? [])))

  const round = (v: number, step: number) => (Math.round(v / step) * step).toLocaleString()
  const step = (v: number) => (v >= 5000 ? 100 : v >= 500 ? 10 : 5)
  const kwhRange = (low: number, high: number) =>
    `${round(low, step(high))}–${round(high, step(high))} kWh`
  const eur = (v: number) => `${v < 0 ? '−' : ''}€${Math.abs(Math.round(v)).toLocaleString()}`
  const eurRange = (low: number, high: number) => `${eur(low)}–${eur(high)}`
  let weekEstimated = $derived(week?.days.some((d) => d.estimated) ?? false)
  const pct = (v: number) => (v / top) * 100 + '%'
  const winters = (years: number) =>
    years === 1 ? 'one year of station records' : `${years} years of station records`
</script>

{#if week}
  <section aria-label="Electricity forecast" class="week">
    <div class="head">
      <h2>Next 7 days</h2>
      {#if week.weekLow != null && week.weekHigh != null}
        <strong>{kwhRange(week.weekLow, week.weekHigh)}</strong>
        {#if week.weekEuroLow != null && week.weekEuroHigh != null}
          <b>{weekEstimated ? '~' : ''}{eurRange(week.weekEuroLow, week.weekEuroHigh)}</b>
        {/if}
        {#if week.weekDays === 6}<span class="muted">excl. today</span>{/if}
      {:else}
        <span class="muted">Week total needs a forecast for every day</span>
      {/if}
    </div>
    <div class="days">
      {#each week.days as d, i (d.start)}
        <div class="day">
          <span>{i === 0 ? 'Today' : helsinkiDate(d.start)}</span>
          {#if d.measured && d.kWh != null}
            <span class="measured">Metered</span>
            <strong>{Math.round(d.kWh).toLocaleString()} kWh</strong>
            <span>
              {d.euro == null ? '—' : `${d.estimated ? '~' : ''}${eur(d.euro)}`}
            </span>
          {:else if d.kWh != null && d.low != null && d.high != null}
            <div class="scale" aria-hidden="true">
              <div class="range" style:left={pct(d.low)} style:width={pct(d.high - d.low)}></div>
              <div class="mid" style:left={pct(d.kWh)}></div>
            </div>
            <strong>{kwhRange(d.low, d.high)}</strong>
            <span>
              {d.euroLow == null || d.euroHigh == null
                ? '—'
                : (d.estimated ? '~' : '') + eurRange(d.euroLow, d.euroHigh)}
            </span>
          {:else}
            <span class="none">{i === 0 ? 'Waiting for live sensors' : 'No weather forecast yet'}</span>
          {/if}
        </div>
      {/each}
    </div>
    <div class="notes">
      <p>
        Ranges are scenarios, not measured odds: the model’s typical miss on past days plus a weather
        forecast that gets less certain each day ahead.
      </p>
      {#if week.expectedC != null && week.days.some((d) => d.estimated)}
        <p>
          ~ Prices not yet published use {formatCents(week.expectedC)} ({week.priceBasis}). Prices often
          rise in cold spells, so actual costs can be higher.
        </p>
      {/if}
      {#if week.month || week.season}
        <details>
          <summary>Longer-range estimates (uncertain)</summary>
          <p>
            A modelled scenario, not a forecast: what this month and the rest of the heating season would
            use if each date’s weather matched its average over {winters(
              Math.min(week.month?.years ?? 99, week.season?.years ?? 99),
            )} and your planned stays hold. Winters differ a lot, so the range is wide on purpose.
          </p>
          {#each [week.month, week.season] as estimate, i}
            {#if estimate}
              <div class="estimate">
                <span>{i === 0 ? 'This month' : 'Today through ' + helsinkiDate(estimate.end - 1)}</span>
                <strong>{kwhRange(estimate.low, estimate.high)}</strong>
              </div>
            {/if}
          {/each}
        </details>
      {/if}
    </div>
  </section>
{/if}

<style>
  .week {
    min-width: 0;
    padding: 15px;
    border-top: 1px solid var(--grid);
    display: grid;
    gap: 12px;
  }
  .head,
  .estimate {
    display: flex;
    align-items: baseline;
    gap: 4px 12px;
    flex-wrap: wrap;
  }
  .head h2 {
    margin-right: auto;
    font-size: 15px;
  }
  .head strong {
    font:
      700 20px 'Manrope Variable',
      sans-serif;
    letter-spacing: -0.03em;
  }
  .head b {
    color: var(--accent);
    font-size: 15px;
  }
  .muted {
    color: var(--muted);
    font-size: 13px;
  }
  .days {
    display: grid;
    gap: 6px;
  }
  .day {
    display: grid;
    grid-template-columns: 4em minmax(40px, 1fr) 7.5em 5.5em;
    gap: 8px;
    align-items: center;
    font-size: 13px;
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .day > span:first-child {
    text-align: left;
    color: var(--muted);
  }
  .day strong {
    font-weight: 600;
  }
  .measured {
    color: var(--muted);
    text-align: left;
  }
  .none {
    grid-column: 2 / -1;
    text-align: left;
    color: var(--faint);
  }
  .scale {
    position: relative;
    height: 8px;
    background: var(--grid);
    border-radius: 2px;
  }
  .range {
    position: absolute;
    top: 0;
    bottom: 0;
    border-radius: 2px;
    background: color-mix(in srgb, var(--s0) 45%, transparent);
  }
  .mid {
    position: absolute;
    top: -2px;
    bottom: -2px;
    width: 2px;
    margin-left: -1px;
    background: var(--s0);
  }
  .notes p {
    font-size: 12px;
    color: var(--muted);
  }
  .notes p + p {
    margin-top: 5px;
  }
  summary {
    color: var(--accent);
    padding: 12px 0;
    cursor: pointer;
    min-height: 44px;
    font-size: 13px;
  }
  .estimate {
    margin-top: 10px;
    font-size: 14px;
  }
  .estimate span {
    margin-right: auto;
    color: var(--muted);
  }
  @media (max-width: 420px) {
    .day {
      grid-template-columns: 3.6em minmax(24px, 1fr) 7em 4.6em;
      gap: 6px;
      font-size: 12px;
    }
  }
  @media (min-width: 940px) {
    .week {
      padding: 16px 22px 10px;
      grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr);
      gap: 12px 32px;
    }
    .head,
    .days {
      grid-column: 1;
    }
    .notes {
      grid-column: 2;
      grid-row: 1 / span 2;
    }
    .head strong {
      font-size: 22px;
    }
    .day {
      font-size: 14px;
    }
  }
</style>
