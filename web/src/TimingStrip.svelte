<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Clock, Flame, AlertTriangle } from '@lucide/svelte'
  import {
    formatCents,
    formatEur,
    formatKW,
    formatTempC,
    helsinkiDate,
    helsinkiRange,
    helsinkiTime,
    isHelsinkiMidnight,
    type EnergyPriceSlot,
    type EnergySnapshot,
  } from './energy'

  let { energy }: { energy: EnergySnapshot } = $props()

  const durations = [1, 2, 3, 4, 6] as const
  const wholeEur = (v: number) => `€${Math.round(Math.abs(v)).toLocaleString()}`
  const timingVerdict = (yearEur: number) =>
    Math.abs(yearEur) < 10
      ? 'about even'
      : `${wholeEur(yearEur)} a year ${yearEur > 0 ? 'extra' : 'saved'}`
  let selectedHours = $state<number>(3)
  let hoverIndex = $state<number | null>(null)
  let pinnedIndex = $state<number | null>(null)
  let activeIndex = $derived(hoverIndex ?? pinnedIndex)

  let slots = $derived(energy.prices ?? [])
  let timing = $derived(energy.timing)
  let selectedWindow = $derived(
    timing?.windows.find((w) => w.hours === selectedHours) ?? timing?.windows.at(-1) ?? null,
  )
  let hoveredSlot = $derived<EnergyPriceSlot | null>(
    activeIndex != null && activeIndex >= 0 && activeIndex < slots.length ? slots[activeIndex] : null,
  )

  let horizonHours = $derived(slots.length ? Math.round((slots.length * 15) / 60) : 0)

  // Y-axis bounds for the SVG bar strip (handles negative prices gracefully).
  let yBounds = $derived.by(() => {
    if (!slots.length) return { min: 0, max: 20 }
    const vals = slots.map((s) => s.allInC)
    const rawMin = Math.min(0, ...vals)
    const rawMax = Math.max(5, ...vals)
    const pad = Math.max(1, (rawMax - rawMin) * 0.1)
    return {
      min: rawMin < 0 ? Math.floor(rawMin - pad) : 0,
      max: Math.ceil(rawMax + pad),
    }
  })

  let plotWidth = $state(0)
  const minimumStep = window.matchMedia('(pointer: coarse)').matches ? 44 : 10
  let barStep = $derived(Math.max(minimumStep, (plotWidth - 8) / Math.max(1, slots.length)))
  let barWidth = $derived(barStep * 0.75)
  const plotHeight = 108
  const topPad = 8
  const bottomPad = 24
  let svgWidth = $derived(Math.round(slots.length * barStep + 8))
  let svgHeight = plotHeight + topPad + bottomPad

  function yFor(v: number): number {
    const span = Math.max(1, yBounds.max - yBounds.min)
    return topPad + ((yBounds.max - v) / span) * plotHeight
  }

  let zeroY = $derived(yFor(0))

  function barColor(tier: EnergyPriceSlot['tier']): string {
    if (tier === 'cheap') return 'var(--green)'
    if (tier === 'expensive') return 'var(--danger)'
    return 'var(--s3)'
  }

  function inCheapestWindow(slot: EnergyPriceSlot): boolean {
    return selectedWindow != null && slot.start >= selectedWindow.start && slot.end <= selectedWindow.end
  }

  let yTicks = $derived.by(() => {
    const span = yBounds.max - yBounds.min
    return [yBounds.max, yBounds.min + span * 0.5, yBounds.min].map((v) => ({
      value: Math.round(v),
      pct: ((yBounds.max - v) / Math.max(1, span)) * 100,
    }))
  })

  const nowLabelEnd = 32
  let midnightIndices = $derived(
    slots.reduce<number[]>((acc, sl, i) => {
      if (i > 0 && isHelsinkiMidnight(sl.start)) acc.push(i)
      return acc
    }, []),
  )

  let labelIndices = $derived(
    slots.reduce<number[]>((acc, sl, i) => {
      const hm = helsinkiTime(sl.start)
      const isMajor =
        i === 0 || (hm.endsWith(':00') && Number(hm.slice(0, 2)) % (barStep >= 30 ? 1 : 3) === 0)
      if (isMajor && (acc.length === 0 || (i - acc[acc.length - 1]) * barStep >= 50)) {
        acc.push(i)
      }
      return acc
    }, []),
  )
</script>

<section class="panel timing-strip" aria-label="Electricity price timing">
  <div class="strip-head">
    <div>
      <h2>Price timing</h2>
      <p>
        {#if slots.length}
          Next {horizonHours} h in Helsinki time
          {#if timing?.horizonAvgC != null}
            · avg {formatCents(timing.horizonAvgC)}
          {/if}
        {:else}
          Waiting for upcoming spot prices.
        {/if}
      </p>
    </div>
    <div class="tier-legend" aria-label="Price tiers">
      <span><i style:background="var(--green)"></i>Cheap</span>
      <span><i style:background="var(--s3)"></i>Normal</span>
      <span><i style:background="var(--danger)"></i>Expensive</span>
    </div>
  </div>

  {#if slots.length}
    <div class="strip-readout" aria-live="polite">
      {#if hoveredSlot}
        <strong>{helsinkiRange(hoveredSlot.start, hoveredSlot.end)}</strong>
        <span class="readout-price">
          {formatCents(hoveredSlot.allInC)}
          {energy.spotOnly ? 'spot' : 'all-in'}
        </span>
        <span class="readout-detail">
          spot {hoveredSlot.spotInclC.toFixed(1)} + margin {hoveredSlot.marginC.toFixed(2)} + transfer {hoveredSlot.transferC.toFixed(
            1,
          )} + tax {hoveredSlot.taxC.toFixed(2)} c
        </span>
        {#if hoveredSlot.estKW != null}
          <span class="readout-detail">
            · est. {formatKW(hoveredSlot.estKW)}
            {#if hoveredSlot.estCostEur != null}({formatEur(hoveredSlot.estCostEur)} / 15m){/if}
            {#if hoveredSlot.tempC != null}· {formatTempC(hoveredSlot.tempC)}{/if}
          </span>
        {/if}
      {:else}
        <span class="readout-hint">
          {minimumStep === 44 ? 'Swipe for later prices. Tap' : 'Hover or click'} a 15-minute bar for the price
          and estimated load.
        </span>
      {/if}
    </div>

    <div class="strip-viewport">
      <div class="y-axis" aria-hidden="true">
        {#each yTicks as tick}
          <span style:top={tick.pct + '%'}>{tick.value} c</span>
        {/each}
      </div>
      <div class="strip-scroll" bind:clientWidth={plotWidth}>
        <svg
          class="strip-svg"
          width={svgWidth}
          height={svgHeight}
          viewBox={`0 0 ${svgWidth} ${svgHeight}`}
          role="img"
          aria-label="Quarter-hour electricity prices"
          onmouseleave={() => (hoverIndex = null)}
        >
          <!-- Horizontal guide lines -->
          {#each [0, 0.5, 1] as frac}
            {@const gy = topPad + frac * plotHeight}
            <line x1="0" x2={svgWidth} y1={gy} y2={gy} stroke="var(--grid)" stroke-width="1" />
          {/each}

          <!-- Cheapest window highlight band -->
          {#if selectedWindow}
            {@const winStartIdx = slots.findIndex((s) => s.start === selectedWindow.start)}
            {@const winCount = selectedWindow.hours * 4}
            {#if winStartIdx >= 0}
              <rect
                x={winStartIdx * barStep + 2}
                y={topPad}
                width={winCount * barStep}
                height={plotHeight}
                fill="var(--green)"
                opacity="0.1"
                rx="3"
              />
            {/if}
          {/if}

          <!-- Bars -->
          {#each slots as sl, i (sl.start)}
            {@const x = i * barStep + 4}
            {@const vy = yFor(sl.allInC)}
            {@const topY = Math.min(vy, zeroY)}
            {@const h = Math.max(2, Math.abs(vy - zeroY))}
            {@const isSel = activeIndex === i}
            {@const isWin = inCheapestWindow(sl)}
            <g
              class="bar-hit"
              role="button"
              tabindex="0"
              aria-label={`${helsinkiRange(sl.start, sl.end)} ${formatCents(sl.allInC)}`}
              onmouseenter={() => (hoverIndex = i)}
              onfocus={() => (hoverIndex = i)}
              onblur={() => {
                if (hoverIndex === i) hoverIndex = null
              }}
              onclick={() => (pinnedIndex = pinnedIndex === i ? null : i)}
              onkeydown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault()
                  pinnedIndex = pinnedIndex === i ? null : i
                }
              }}
            >
              <rect x={x - 1} y={topPad} width={barStep} height={plotHeight} fill="transparent" />
              <rect
                {x}
                y={topY}
                width={barWidth}
                height={h}
                rx="1.5"
                fill={barColor(sl.tier)}
                opacity={isSel ? 1 : sl.tier === 'normal' ? 0.68 : 0.9}
                stroke={isSel ? 'var(--ink)' : isWin ? 'var(--green)' : 'none'}
                stroke-width={isSel ? 1.4 : isWin ? 0.8 : 0}
              />
            </g>
          {/each}

          <!-- Now marker -->
          <line
            x1="4"
            x2="4"
            y1={topPad - 3}
            y2={topPad + plotHeight}
            stroke="var(--accent)"
            stroke-width="1.6"
          />
          <text x="8" y={topPad + 8} fill="var(--accent)" font-size="10" font-weight="600">Now</text>

          <!-- Local midnight markers -->
          {#each midnightIndices as idx}
            {@const mx = idx * barStep + 3}
            <line
              x1={mx}
              x2={mx}
              y1={topPad}
              y2={topPad + plotHeight}
              stroke="var(--line)"
              stroke-width="1.2"
              stroke-dasharray="3 3"
            />
            <text
              x={mx + 4}
              y={topPad + (mx < nowLabelEnd ? 22 : 10)}
              fill="var(--muted)"
              font-size="10"
            >
              {helsinkiDate(slots[idx].start)}
            </text>
          {/each}

          <!-- Time axis ticks -->
          {#each labelIndices as idx}
            <text
              x={idx * barStep + 4}
              y={svgHeight - 6}
              fill="var(--muted)"
              font-size="10"
              text-anchor={idx === 0 ? 'start' : 'middle'}
            >
              {helsinkiTime(slots[idx].start)}
            </text>
          {/each}
        </svg>
      </div>
    </div>

    {#if timing?.flatDay}
      <p class="flat-note">
        {timing.flatMessage || 'Little to gain from shifting today'}
        {#if timing.p10C != null && timing.p90C != null}
          (spread {(timing.p90C - timing.p10C).toFixed(1)} c/kWh between 10th and 90th percentiles).
        {/if}
      </p>
    {/if}

    {#if timing}
      <div class="advice-grid">
        <div class="advice-block">
          <div class="advice-head">
            <h3><Clock size={15} />Cheapest window</h3>
            <div class="chips" role="group" aria-label="Window duration">
              {#each durations as h}
                <button
                  type="button"
                  class:selected={selectedWindow?.hours === h}
                  aria-pressed={selectedWindow?.hours === h}
                  disabled={!timing.windows.some((w) => w.hours === h)}
                  onclick={() => (selectedHours = h)}
                >
                  {h}h
                </button>
              {/each}
            </div>
          </div>
          {#if selectedWindow}
            <div class="window-summary">
              <strong>{helsinkiRange(selectedWindow.start, selectedWindow.end)}</strong>
              <span>{helsinkiDate(selectedWindow.start)}</span>
              <b>{formatCents(selectedWindow.avgC)}</b>
            </div>
            <p class="advice-sub">
              Running 6 kW here, such as a sauna heater, costs about {formatEur(
                selectedWindow.saving6kWEur,
              )}
              less than at the average price of the hours shown.
            </p>
          {:else}
            <p class="advice-sub">Not enough published prices for a window yet.</p>
          {/if}
          {#if energy.tips?.days}
            {@const tips = energy.tips}
            <details class="history">
              <summary>Your timing so far · {timingVerdict(tips.timingEuro)}</summary>
              <p>
                Over the past {tips.days} days, the hours you used electricity in cost {tips.timingEuro >=
                0
                  ? 'more'
                  : 'less'} than spreading the same use evenly through each day, about {wholeEur(
                  tips.timingEuro,
                )}
                a year at that rate.
              </p>
              <p>Moving a load to the cheapest hours of the day saves on average</p>
              <ul>
                <li>Sauna, 3 kWh in 1 hour <b>{formatEur(tips.saunaEuro)} per use</b></li>
                <li>Pre-heat, 15 kWh over 3 hours <b>{formatEur(tips.preheatEuro)} per use</b></li>
              </ul>
            </details>
          {/if}
        </div>

        <div class="advice-block">
          <div class="advice-head">
            <h3><Flame size={15} />Peaks to avoid</h3>
            {#if timing.coastingStatus === 'needs_calibration'}
              <span
                class="cal-note"
                title="Coasting needs the building's heat storage, which is fitted from meter data in Settings › Energy"
              >
                Coasting advice needs calibration
              </span>
            {:else if timing.coastingStatus === 'unverified'}
              <span
                class="cal-note"
                title="Coasting needs the building's heat storage to match metered cool-downs, which are checked when a model is fitted"
              >
                Coasting advice hidden
              </span>
            {/if}
          </div>
          {#if timing.tauWarning}
            <p class="tau-warn">
              <AlertTriangle size={13} />
              {timing.tauWarning}
            </p>
          {/if}
          {#if timing.peaks.length}
            <ul class="peaks-list">
              {#each timing.peaks.slice(0, 3) as peak (peak.start)}
                <li>
                  <div class="peak-row">
                    <strong>{helsinkiRange(peak.start, peak.end)}</strong>
                    <span>{helsinkiDate(peak.start)}</span>
                    <b>{formatCents(peak.avgC)}</b>
                    {#if peak.atStakeEur > 0.01}
                      <span class="stake">~{formatEur(peak.atStakeEur)} at stake</span>
                    {/if}
                  </div>
                  {#if peak.coast}
                    <p class="coast-msg">{peak.coast.message}</p>
                  {/if}
                </li>
              {/each}
            </ul>
          {:else}
            <p class="advice-sub">
              {timing.flatDay
                ? 'Prices stay flat across the visible horizon.'
                : 'No expensive peaks above the typical price in the visible horizon.'}
            </p>
          {/if}
        </div>
      </div>
    {/if}

    <p class="advisory-foot">Advisory only — no heating devices are controlled automatically.</p>
  {/if}
</section>

<style>
  .history {
    font-size: 13px;
  }
  .history summary {
    color: var(--accent);
    min-height: 44px;
    padding: 12px 0;
    cursor: pointer;
  }
  .history ul {
    list-style: none;
    padding: 0;
    margin: 6px 0;
  }
  .history li {
    display: flex;
    justify-content: space-between;
    gap: 6px;
    flex-wrap: wrap;
  }
  .history p + p {
    margin-top: 8px;
  }
  .timing-strip {
    padding: 18px 22px;
    margin-bottom: 18px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .strip-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 16px;
  }
  .strip-head p {
    font-size: 13px;
    margin-top: 3px;
  }
  .tier-legend {
    display: flex;
    align-items: center;
    gap: 14px;
    font-size: 12px;
    color: var(--muted);
  }
  .tier-legend span {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .tier-legend i {
    width: 9px;
    height: 9px;
    border-radius: 2px;
    display: inline-block;
  }
  .strip-readout {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 6px 12px;
    min-height: 24px;
    font-size: 13px;
    padding: 7px 10px;
    border-radius: 6px;
    background: var(--bg);
    border: 1px solid var(--grid);
  }
  .readout-price {
    font-weight: 620;
    color: var(--ink);
  }
  .readout-detail,
  .readout-hint {
    color: var(--muted);
    font-size: 12px;
  }
  .strip-viewport {
    position: relative;
    display: flex;
    align-items: stretch;
    min-width: 0;
  }
  .y-axis {
    position: sticky;
    left: 0;
    z-index: 1;
    width: 40px;
    flex: none;
    height: 108px;
    margin-top: 8px;
    background: var(--paper);
    border-right: 1px solid var(--grid);
    font-size: 11px;
    color: var(--muted);
  }
  .y-axis span {
    position: absolute;
    right: 6px;
    transform: translateY(-50%);
    white-space: nowrap;
  }
  .strip-scroll {
    overflow-x: auto;
    overflow-y: hidden;
    flex: 1;
    min-width: 0;
    -webkit-overflow-scrolling: touch;
  }
  .strip-svg {
    display: block;
  }
  .bar-hit {
    cursor: pointer;
    outline: none;
  }
  .flat-note {
    font-size: 13px;
    color: var(--muted);
    background: var(--raised);
    border-radius: 6px;
    padding: 8px 12px;
  }
  .advice-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
    padding-top: 6px;
    border-top: 1px solid var(--grid);
  }
  .advice-block {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .advice-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .advice-head h3 {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 14px;
  }
  .chips {
    display: inline-flex;
    background: var(--bg);
    border-radius: 6px;
    padding: 3px;
    gap: 2px;
  }
  .chips button {
    min-width: 44px;
    height: 44px;
    padding: 0 8px;
    border-radius: 4px;
    font-size: 12px;
    font-weight: 560;
    color: var(--muted);
  }
  .chips button.selected,
  .chips button:not(:disabled):hover {
    background: var(--tint);
    color: var(--accent);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent) 45%, transparent);
  }
  .window-summary {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 8px 12px;
    font-size: 15px;
  }
  .window-summary span {
    font-size: 13px;
    color: var(--muted);
  }
  .window-summary b {
    color: var(--green);
    font-weight: 640;
  }
  .advice-sub {
    font-size: 13px;
    color: var(--muted);
  }
  .cal-note {
    font-size: 12px;
    color: var(--faint);
  }
  .tau-warn {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--accent);
  }
  .peaks-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .peaks-list li {
    padding: 8px 10px;
    border-radius: 6px;
    background: var(--bg);
    border: 1px solid var(--grid);
  }
  .peak-row {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 6px 10px;
    font-size: 13px;
  }
  .peak-row span {
    color: var(--muted);
  }
  .peak-row b {
    color: var(--danger);
  }
  .stake {
    margin-left: auto;
    color: var(--ink) !important;
    font-weight: 540;
  }
  .coast-msg {
    margin-top: 4px;
    font-size: 12px;
    color: var(--muted);
  }
  .advisory-foot {
    font-size: 12px;
    color: var(--faint);
  }
  @media (max-width: 720px) {
    .timing-strip {
      padding: 15px;
    }
    .advice-grid {
      grid-template-columns: minmax(0, 1fr);
    }
    .chips button {
      min-height: 44px;
    }
  }
</style>
