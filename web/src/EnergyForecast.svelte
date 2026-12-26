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
  const eurRange = (low: number, high: number) =>
    eur(low) === eur(high) ? eur(low) : `${eur(low)}–${eur(high)}`
  let weekEstimated = $derived(week?.days.some((d) => d.estimated) ?? false)
  const pct = (v: number) => (v / top) * 100 + '%'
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
        {#if week.weekDays === 6}<span class="muted">without today</span>{/if}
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
            <span class="none">{i === 0 ? 'Waiting for sensors' : 'No forecast'}</span>
          {/if}
        </div>
      {/each}
    </div>
    {#each [week.month, week.season] as estimate, i}
      {#if estimate}
        <div class="estimate">
          <span>
            {i === 0 ? 'This month' : 'Until ' + helsinkiDate(estimate.end - 1)}, average weather
          </span>
          <strong>{kwhRange(estimate.low, estimate.high)}</strong>
        </div>
      {/if}
    {/each}
    <p>
      Ranges are scenarios, not odds.
      {#if week.expectedC != null && weekEstimated}
        ~ uses an average price, {formatCents(week.expectedC)}.
      {/if}
    </p>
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
  p {
    font-size: 12px;
    color: var(--muted);
  }
  .estimate {
    font-size: 13px;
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
      gap: 12px;
    }
    .head strong {
      font-size: 22px;
    }
    .day {
      font-size: 14px;
    }
  }
</style>
