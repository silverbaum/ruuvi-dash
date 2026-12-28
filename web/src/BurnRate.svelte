<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Zap, AlertTriangle, Info } from '@lucide/svelte'
  import EnergyInfo from './EnergyInfo.svelte'
  import {
    formatCents,
    formatEurPerHour,
    formatFactor,
    formatKW,
    formatTempC,
    type EnergySnapshot,
  } from './energy'

  let { energy }: { energy: EnergySnapshot } = $props()

  let explain = $state(false)
  let burn = $derived(energy.burn)
  let rough = $derived(
    !energy.demo && (burn?.uncalibrated || !energy.model || energy.model.kind === 'seed'),
  )
  let occupancy = $derived(
    !burn?.occupancyMode || burn.occupancySource === 'default'
      ? ''
      : burn.occupancyMode === 'occupied'
        ? 'Home'
        : 'Away',
  )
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
        Power now
      </span>
      {#if burn?.status === 'ready' && burn.nowKW != null}
        <strong class="burn-kw">~{formatKW(burn.nowKW)}</strong>
        {#if burn.nowEurPerHour != null}
          <span class="burn-rate-eur">{formatEurPerHour(burn.nowEurPerHour)}</span>
        {/if}
      {:else}
        <span class="burn-unavailable">{burn?.message || 'No estimate'}</span>
      {/if}
    </div>
    <div class="burn-side">
      {#if rough}<span class="badge">Rough estimate</span>{/if}
      <button
        type="button"
        class="icon"
        aria-label="About these estimates"
        title="About these estimates"
        aria-expanded={explain}
        aria-controls={explain ? 'energy-info' : undefined}
        onclick={() => (explain = !explain)}
      >
        <Info size={18} />
      </button>
    </div>
  </div>

  <div class="burn-context">
    {#if burn?.outdoorTemp != null}
      <span title={burn.outdoorName || undefined}>
        Outdoor <b>{formatTempC(burn.outdoorTemp)}</b>
      </span>
    {/if}
    {#if burn?.indoorTemp != null}
      <span>
        Indoor <b>{formatTempC(burn.indoorTemp)}</b>
      </span>
    {/if}
    {#if burn?.priceNowC != null}
      <span>
        {energy.priceSource === 'fixed' ? 'Fixed price' : energy.spotOnly ? 'Spot price' : 'Price'}
        <b>{formatCents(burn.priceNowC)}</b>
      </span>
    {/if}
    {#if occupancy}<span>{occupancy}</span>{/if}
    {#if burn?.status === 'ready' && burn.comparison}
      <span
        title="Weather {formatFactor(burn.comparison.weatherFactor)}, price {formatFactor(
          burn.comparison.priceFactor,
        )}"
      >
        Today <b>{formatFactor(burn.comparison.totalFactor)}</b> typical cost
      </span>
    {/if}
    {#if burn?.status === 'ready' && burn.forecastMode === 'persistence'}
      <span title="Assumes the temperature stays the same">No forecast</span>
    {/if}
    {#if burn?.usesHiddenSensor}
      <span>Uses a hidden sensor</span>
    {/if}
  </div>
  {#if energy.forecastError}<p class="note">{energy.forecastError}</p>{/if}
  {#if explain}<EnergyInfo />{/if}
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
    gap: 10px 16px;
  }
  .burn-side {
    display: flex;
    align-items: center;
    flex: none;
    gap: 8px;
    margin: -8px -8px -8px 0;
  }
  .icon[aria-expanded='true'] {
    color: var(--accent);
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
