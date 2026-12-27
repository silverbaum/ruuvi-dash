<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import {
    formatCents,
    formatEur,
    formatKW,
    formatTempC,
    helsinkiDate,
    helsinkiRange,
    helsinkiTime,
    isHelsinkiMidnight,
    type CoastAdvice,
    type EnergyPriceSlot,
    type EnergySnapshot,
  } from './energy'

  let { energy }: { energy: EnergySnapshot } = $props()

  const wholeEur = (v: number) => `€${Math.round(Math.abs(v)).toLocaleString()}`
  const helsinki = Intl.DateTimeFormat().resolvedOptions().timeZone === 'Europe/Helsinki'
  function coastText(c: CoastAdvice) {
    if (c.savingEur == null) return ''
    const saves = `saves ${formatEur(c.savingEur)}`
    if (c.mode === 'coast' && c.endIndoorC != null)
      return `Heating off: ends at ${formatTempC(c.endIndoorC)}, ${saves}`
    if (c.mode === 'partial' && c.tCoastHours != null)
      return `Heating off for ${c.tCoastHours.toFixed(1)} h: ${saves}`
    if (c.mode === 'preheat' && c.preheatStart != null && c.preheatEnd != null)
      return `Pre-heat ${helsinkiRange(c.preheatStart, c.preheatEnd)}: ${saves}`
    return ''
  }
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
    <h2>
      {energy.priceSource === 'fixed'
        ? 'Fixed price'
        : energy.spotOnly
          ? 'Spot price'
          : 'Electricity price'}
    </h2>
    <div class="tier-legend" aria-label="Price tiers">
      <span><i style:background="var(--green)"></i>Cheap</span>
      <span><i style:background="var(--s3)"></i>Normal</span>
      <span><i style:background="var(--danger)"></i>Expensive</span>
    </div>
  </div>

  {#if slots.length}
    {@const source = (hoveredSlot ?? slots[0]).source}
    <div class="strip-readout" aria-live="polite">
      {#if hoveredSlot}
        <strong>{helsinkiRange(hoveredSlot.start, hoveredSlot.end)}</strong>
        <b>{formatCents(hoveredSlot.allInC)}</b>
        {#if !energy.spotOnly && energy.priceSource !== 'fixed'}
          <span>
            spot {hoveredSlot.spotInclC.toFixed(1)} · margin {hoveredSlot.marginC.toFixed(2)} · transfer {hoveredSlot.transferC.toFixed(
              1,
            )} · tax {hoveredSlot.taxC.toFixed(2)}
          </span>
        {/if}
        {#if hoveredSlot.estKW != null}
          <span>
            ~{formatKW(hoveredSlot.estKW)}{#if hoveredSlot.tempC != null}
              &nbsp;at {formatTempC(hoveredSlot.tempC)}{/if}
          </span>
        {/if}
      {:else}
        <strong>Now</strong>
        <b>{formatCents(slots[0].allInC)}</b>
        {#if timing?.horizonAvgC != null}<span>average {timing.horizonAvgC.toFixed(1)}</span>{/if}
        {#if !helsinki}<span>Helsinki time</span>{/if}
      {/if}
      {#if source === 'elering' || source === 'porssisahko'}
        <span>{source === 'elering' ? 'Elering' : 'porssisahko.net'}</span>
      {:else if source === 'fixed'}
        <span>Fixed contract</span>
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

    {#if timing}
      <div class="advice-grid">
        <div class="advice-block">
          <div class="advice-head">
            <h3>Cheapest</h3>
            {#if timing.windows.length}
              <select
                aria-label="Window duration"
                value={selectedWindow?.hours}
                onchange={(e) => (selectedHours = Number(e.currentTarget.value))}
              >
                {#each timing.windows as w}
                  <option value={w.hours}>{w.hours} hour{w.hours === 1 ? '' : 's'}</option>
                {/each}
              </select>
            {/if}
          </div>
          {#if selectedWindow}
            <div class="slot">
              <strong>{helsinkiRange(selectedWindow.start, selectedWindow.end)}</strong>
              <span>{helsinkiDate(selectedWindow.start)}</span>
              <b class="low">{formatCents(selectedWindow.avgC)}</b>
              <span class="end" title="Compared with the average price">
                6 kW saves {formatEur(selectedWindow.saving6kWEur)}
              </span>
            </div>
          {:else}
            <p>Not enough prices yet</p>
          {/if}
          {#if energy.tips?.days}
            {@const year = energy.tips.timingEuro}
            <p title="Compared with using the same amount evenly through each day">
              Your timing {Math.abs(year) < 10
                ? 'makes little difference'
                : `${year > 0 ? 'costs' : 'saves'} ${wholeEur(year)} a year`}
            </p>
          {/if}
        </div>

        <div class="advice-block">
          <div class="advice-head">
            <h3>Expensive</h3>
            {#if timing.coastingStatus === 'needs_calibration'}
              <small>No heating advice yet</small>
            {:else if timing.coastingStatus === 'unverified'}
              <small title="The model doesn’t match your home’s measured cool-downs">
                No heating advice
              </small>
            {/if}
          </div>
          {#each timing.peaks.slice(0, 3) as peak (peak.start)}
            {@const coast = peak.coast ? coastText(peak.coast) : ''}
            <div class="slot">
              <strong>{helsinkiRange(peak.start, peak.end)}</strong>
              <span>{helsinkiDate(peak.start)}</span>
              <b class="high">{formatCents(peak.avgC)}</b>
              {#if peak.atStakeEur > 0.01}
                <span class="end">~{formatEur(peak.atStakeEur)} extra</span>
              {/if}
              {#if coast}<p>{coast}</p>{/if}
            </div>
          {:else}
            <p>{timing.flatDay ? 'Prices are flat' : 'No peaks'}</p>
          {/each}
        </div>
      </div>
    {/if}
  {:else}
    <p>Waiting for prices</p>
  {/if}
</section>

<style>
  .timing-strip {
    padding: 18px 22px;
    margin-bottom: 18px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .strip-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 16px;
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
    gap: 4px 12px;
    min-height: 24px;
    font-size: 14px;
  }
  .strip-readout span,
  p,
  small {
    color: var(--muted);
    font-size: 13px;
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
  .advice-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px 36px;
    padding-top: 14px;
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
  .advice-head {
    min-height: 36px;
  }
  h3 {
    font-size: 14px;
  }
  .advice-head select {
    min-height: 34px;
    padding-block: 4px;
    font-size: 13px;
  }
  .slot {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 2px 12px;
    font-size: 14px;
  }
  .slot + .slot {
    padding-top: 8px;
    border-top: 1px solid var(--grid);
  }
  .slot span {
    font-size: 13px;
    color: var(--muted);
  }
  .slot .end {
    margin-left: auto;
  }
  .slot p {
    width: 100%;
  }
  .low {
    color: var(--green);
  }
  .high {
    color: var(--danger);
  }
  @media (max-width: 720px) {
    .timing-strip {
      padding: 15px;
    }
    .advice-grid {
      grid-template-columns: minmax(0, 1fr);
    }
    .advice-head select {
      min-height: 44px;
      font-size: 16px;
    }
  }
</style>
