<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Zap, AlertTriangle, CloudOff } from '@lucide/svelte'
  import { age } from './data'
  import {
    formatCents,
    formatEurPerHour,
    formatFactor,
    formatKW,
    formatTempC,
    helsinkiDate,
    type EnergySnapshot,
  } from './energy'

  let { energy, now }: { energy: EnergySnapshot; now: number } = $props()

  let burn = $derived(energy.burn)
  let model = $derived(energy.model)

  let modelBadge = $derived.by(() => {
    if (energy.demo) return 'Demo · simulated model'
    if (burn?.measured) return 'Measured · meter data'
    if (!model || model.kind === 'seed') return 'Estimate · seed model (uncalibrated)'
    return `Estimate · fitted ${helsinkiDate(model.created)}`
  })
  let occupancyLabel = $derived.by(() => {
    if (!burn?.occupancyMode || burn.occupancySource === 'default') return ''
    const mode = burn.occupancyMode === 'occupied' ? 'Occupied' : 'Unoccupied'
    if (burn.occupancySource === 'manual') return `${mode} (manual forecast)`
    if (burn.occupancySource === 'sensor') return `${mode} (indoor sensor)`
    return mode
  })
</script>

<section class="burn-rate" aria-label="Heating burn rate">
  {#if energy.priceFeedError}
    <div class="feed-alert" role="alert">
      <AlertTriangle size={15} />
      <span>{energy.priceFeedError}</span>
    </div>
  {/if}

  <div class="burn-top">
    <div class="burn-primary">
      <span class="burn-title">
        <Zap size={17} />
        Heating now
      </span>
      {#if burn?.status === 'ready' && burn.nowKW != null}
        <strong class="burn-kw">~{formatKW(burn.nowKW)}</strong>
        {#if burn.nowEurPerHour != null}
          <span class="burn-rate-eur">{formatEurPerHour(burn.nowEurPerHour)}</span>
        {/if}
      {:else}
        <span class="burn-unavailable">{burn?.message || 'No live heating estimate available'}</span>
      {/if}
    </div>
    <div class="burn-badges">
      {#if energy.demo}
        <span class="badge demo">Demo</span>
      {/if}
      <span
        class="badge"
        class:measured={burn?.measured}
        class:uncal={burn?.uncalibrated && !energy.demo}
      >
        {modelBadge}
      </span>
    </div>
  </div>

  <div class="burn-context">
    {#if burn?.outdoorTemp != null}
      <span>
        Outdoor <b>{formatTempC(burn.outdoorTemp)}</b>
        {#if burn.outdoorName}
          ({burn.outdoorName}{#if burn.outdoorAge != null}, {age(now - burn.outdoorAge, now)}{/if})
        {/if}
      </span>
    {/if}
    {#if burn?.indoorTemp != null}
      <span>
        Indoor <b>{formatTempC(burn.indoorTemp)}</b>
        {#if burn.indoorCount > 1}
          (avg of {burn.indoorCount})
        {/if}
      </span>
    {/if}
    {#if burn?.priceNowC != null}
      <span>
        Price now <b>{formatCents(burn.priceNowC)}</b>
        {energy.spotOnly ? 'spot' : 'all-in'}
      </span>
    {/if}
    {#if occupancyLabel}
      <span>
        Today <b>{occupancyLabel}</b>
      </span>
    {/if}
    {#if burn?.status === 'ready' && burn.comparison}
      <span
        title="Weather {formatFactor(burn.comparison.weatherFactor)}, price {formatFactor(
          burn.comparison.priceFactor,
        )}"
      >
        Today <b>{formatFactor(burn.comparison.totalFactor)}</b> a typical day’s cost
      </span>
    {/if}
    {#if burn?.status === 'ready' && burn.forecastMode === 'persistence'}
      <span class="assumption">
        <CloudOff size={13} />
        Flat-temperature assumption
      </span>
    {/if}
    {#if burn?.usesHiddenSensor}
      <span class="assumption">Admin view (uses hidden role sensor)</span>
    {/if}
  </div>
  {#if energy.forecastError}<p class="note">{energy.forecastError}</p>{/if}
</section>

<style>
  .note {
    font-size: 13px;
  }

  .burn-rate {
    padding: 18px 22px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .feed-alert {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    color: var(--danger);
    background: color-mix(in srgb, var(--danger) 12%, transparent);
    border: 1px solid color-mix(in srgb, var(--danger) 35%, transparent);
    border-radius: 6px;
    padding: 8px 12px;
  }
  .burn-top {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 10px 16px;
  }
  .burn-primary {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 8px 14px;
  }
  .burn-title {
    display: inline-flex;
    align-items: baseline;
    gap: 6px;
    font-weight: 580;
    color: var(--muted);
    font-size: 14px;
  }
  .burn-title :global(svg) {
    align-self: center;
    color: var(--accent);
  }
  .burn-kw {
    font-family: 'Manrope Variable', sans-serif;
    font-size: 26px;
    font-weight: 700;
    letter-spacing: -0.03em;
    color: var(--ink);
  }
  .burn-rate-eur {
    font-family: 'Manrope Variable', sans-serif;
    font-size: 19px;
    font-weight: 600;
    color: var(--accent);
  }
  .burn-unavailable {
    color: var(--muted);
    font-size: 14px;
    font-weight: 500;
  }
  .burn-badges {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
  .badge {
    display: inline-flex;
    align-items: center;
    padding: 3px 9px;
    border-radius: 5px;
    font-size: 12px;
    font-weight: 540;
    background: var(--raised);
    border: 1px solid var(--grid);
    color: var(--muted);
  }
  .badge.demo {
    background: var(--tint);
    border-color: color-mix(in srgb, var(--accent) 45%, transparent);
    color: var(--accent);
    font-weight: 620;
  }
  .badge.measured {
    background: color-mix(in srgb, var(--green) 14%, transparent);
    border-color: color-mix(in srgb, var(--green) 40%, transparent);
    color: var(--green);
  }
  .badge.uncal {
    color: var(--faint);
  }
  .burn-context {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 18px;
    font-size: 13px;
    color: var(--muted);
  }
  .burn-context b {
    color: var(--ink);
    font-weight: 560;
  }
  .assumption {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--faint);
    font-size: 12px;
  }
  @media (max-width: 720px) {
    .burn-rate {
      padding: 15px;
      gap: 10px;
    }
    .burn-kw {
      font-size: 22px;
    }
    .burn-rate-eur {
      font-size: 16px;
    }
  }
</style>
