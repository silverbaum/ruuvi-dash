<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { onMount, tick } from 'svelte'
  import { Upload, CheckCircle2, Sliders, Save, AlertTriangle, Activity } from '@lucide/svelte'
  import { api, dashboardFetch, type Schema } from './data'
  import { helsinkiDate } from './energy'

  let {
    overview,
    refresh,
    onNotice,
    onError,
  }: {
    overview: Schema['Overview']
    refresh: () => Promise<void>
    onNotice: (msg: string) => void
    onError: (msg: string) => void
  } = $props()

  let data = $state<Schema['AdminEnergy'] | null>(null)
  let cfg = $state<Schema['EnergyConfig'] | null>(null)
  let busy = $state(false)

  // Meter import state
  let selectedFile = $state<File | null>(null)
  let preview = $state<Schema['MeterImportResult'] | null>(null)
  let fileInput = $state<HTMLInputElement | null>(null)

  // Model fit candidate state
  let fitResult = $state<Schema['ModelFitResult'] | null>(null)

  let tips = $state<Schema['EnergyTips'] | null>(null)
  const formatKWhRound = (v: number) => `${(Math.round(v / 10) * 10).toLocaleString()} kWh`
  const formatEurRound = (v: number) => `€${Math.round(v).toLocaleString()}`

  let activeModel = $derived(data?.models.find((m) => m.active) ?? null)
  let suggestion = $derived(
    data?.models.find(
      (m) =>
        m.kind === 'fit' &&
        m.learnedLow != null &&
        m.learnedHigh != null &&
        m.id === fitResult?.candidate?.id,
    ) ?? activeModel,
  )
  let savedCfg = $state('')
  let dirty = $derived(!!cfg && JSON.stringify(cfg) !== savedCfg)
  let priceOpen = $state(false)

  const fmtC = (c: number | null) => (c == null ? '—' : `${Number(c).toFixed(1)} °C`)
  const deg = (c: number) => `${Number(c).toFixed(1)}°`
  const perDegree = (kwh: number) =>
    `1 °C lower saves about ${formatKWhRound(kwh)}${
      tips?.yearPrice != null ? ` (${formatEurRound((kwh * tips.yearPrice) / 100)})` : ''
    } a year`
  const shortDate = (d: string) =>
    new Date(d + 'T12:00').toLocaleDateString(undefined, { day: 'numeric', month: 'short' })

  const reading = (v: number | null | undefined) => (v == null ? NaN : Number(v))
  let scale = $derived.by(() => {
    if (!cfg) return null
    const pins = [
      { key: 'away', label: 'away', c: reading(cfg.unoccupied_temp_c) },
      { key: 'there', label: 'there', c: reading(cfg.occupied_temp_c) },
    ]
    const floors = [
      { key: 'frost', label: 'Frost', c: reading(cfg.frost_floor) },
      { key: 'comfort', label: 'Comfort', c: reading(cfg.comfort_floor) },
    ]
    const learned = [suggestion?.learnedLow, suggestion?.learnedHigh].filter(
      (c): c is number => c != null && !pins.some((p) => Math.abs(p.c - c) < 0.05),
    )
    const all = [...pins, ...floors].map((m) => m.c).concat(learned)
    if (!all.every(Number.isFinite)) return null
    const lo = Math.floor(Math.min(...all)) - 2
    const hi = Math.ceil(Math.max(...all)) + 2
    const at = (c: number) => ((c - lo) / (hi - lo)) * 100
    const ticks = Array.from({ length: hi - lo + 1 }, (_, i) => lo + i)
    const close = Math.abs(at(pins[0].c) - at(pins[1].c)) < 22
    return { pins, floors, learned, ticks, at, close }
  })

  let staysSummary = $derived.by(() => {
    if (!cfg) return ''
    const today = new Date().toLocaleDateString('sv', { timeZone: 'Europe/Helsinki' })
    const next = cfg.planned_stays
      .filter((s) => s.start && s.end && s.end >= today)
      .sort((a, b) => a.start.localeCompare(b.start))[0]
    const between = {
      auto: 'otherwise read from the indoor sensor',
      occupied: 'otherwise assumed there',
      unoccupied: 'otherwise assumed away',
    }[cfg.forecast_occupancy]
    const first = next ? `Next ${shortDate(next.start)} – ${shortDate(next.end)}` : 'No stays planned'
    return `${first}, ${between}`
  })

  let priceSummary = $derived.by(() => {
    if (!cfg) return ''
    if (!cfg.margin_c && !cfg.transfer_day_c && !cfg.transfer_night_c && !cfg.tax_c) {
      return `Spot price plus ${cfg.vat_percent}% VAT only. Add your contract’s charges`
    }
    const transfer =
      cfg.transfer_night_c != null && cfg.transfer_night_c !== cfg.transfer_day_c
        ? `${cfg.transfer_day_c}/${cfg.transfer_night_c}`
        : `${cfg.transfer_day_c}`
    return `Spot + margin ${cfg.margin_c}, transfer ${transfer}, tax ${cfg.tax_c} c/kWh, VAT ${cfg.vat_percent}%`
  })

  let weatherSummary = $derived.by(() => {
    if (!cfg || !data) return ''
    if (cfg.forecast_source !== 'fmi') return 'Off. The week ahead assumes today’s temperature'
    const issued = data.forecastIssued
      ? `issued ${new Date(data.forecastIssued * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`
      : 'not fetched yet'
    return `FMI, ${issued}${data.resolvedStation ? `, station ${data.resolvedStation}` : ''}`
  })

  let modelSummary = $derived.by(() => {
    if (!activeModel) return 'No model yet'
    if (activeModel.kind === 'seed') return 'Generic starting model. Fit one to this building'
    const err =
      activeModel.forecastWeekly != null
        ? `, weekly forecast error ${activeModel.forecastWeekly.toFixed(0)}%`
        : ''
    return `Fitted on ${activeModel.days} days${err}`
  })

  let displayedReport = $derived(fitResult?.ok ? fitResult : (data?.activeReport ?? null))
  let flaggedPoints = $derived((displayedReport?.dailyPoints ?? []).filter((p) => p.flagged))

  async function loadEnergy() {
    const [res, snap] = await Promise.all([
      api<Schema['AdminEnergy']>('/api/admin/energy'),
      api<Schema['EnergySnapshot']>('/api/energy').catch(() => null),
    ])
    data = res
    tips = snap?.tips ?? null
    cfg = { ...res.config, planned_stays: res.config.planned_stays.map((stay) => ({ ...stay })) }
    const m = res.models.find((m) => m.active)
    if (!cfg.manual_targets && m?.learnedHigh != null && m.learnedLow != null) {
      cfg.occupied_temp_c = m.learnedHigh
      cfg.unoccupied_temp_c = m.learnedLow
    }
    savedCfg = JSON.stringify(cfg)
  }

  onMount(() => {
    if (overview.csrf) {
      void loadEnergy()
        .then(async () => {
          if (location.hash === '#tariff') {
            priceOpen = true
            await tick()
            document.getElementById('tariff')?.scrollIntoView({ block: 'center' })
          }
        })
        .catch((e) => onError((e as Error).message))
    }
  })

  async function runWork(fn: () => Promise<void>) {
    onError('')
    onNotice('')
    busy = true
    try {
      await fn()
    } catch (e) {
      onError((e as Error).message)
    } finally {
      busy = false
    }
  }

  function optionalNum(v: unknown): number | null {
    if (v === '' || v === null || v === undefined) return null
    const n = Number(v)
    return Number.isFinite(n) ? n : null
  }

  async function applySuggestion() {
    if (!data || !cfg || suggestion?.learnedHigh == null || suggestion.learnedLow == null) return
    const targets = {
      occupied_temp_c: suggestion.learnedHigh,
      unoccupied_temp_c: suggestion.learnedLow,
      manual_targets: suggestion.id !== activeModel?.id,
    }
    await api('/api/admin/energy', { ...data.config, ...targets }, overview.csrf)
    Object.assign(cfg, targets)
    Object.assign(data.config, targets)
    savedCfg = JSON.stringify({ ...JSON.parse(savedCfg), ...targets })
    await refresh()
    onNotice('Suggested temperatures applied')
  }

  async function saveConfig() {
    if (!cfg) return
    const payload: Schema['EnergyConfig'] = {
      ...cfg,
      latitude: optionalNum(cfg.latitude),
      longitude: optionalNum(cfg.longitude),
      transfer_night_c: optionalNum(cfg.transfer_night_c),
      max_heat_kw: optionalNum(cfg.max_heat_kw),
    }
    await api('/api/admin/energy', payload, overview.csrf)
    await Promise.all([loadEnergy(), refresh()])
    onNotice('Energy settings saved')
  }

  async function uploadMeter(dryRun: boolean) {
    if (!selectedFile) return
    const form = new FormData()
    form.append('file', selectedFile)
    const url = '/api/admin/energy/import' + (dryRun ? '?dry_run=1' : '')
    const res = await dashboardFetch(url, {
      method: 'POST',
      headers: { 'X-CSRF-Token': overview.csrf },
      body: form,
    })
    if (!res.ok) {
      const err = await res.json().catch(() => ({}))
      throw new Error(err.message || 'Import failed')
    }
    const result = (await res.json()) as Schema['MeterImportResult']
    if (dryRun) {
      preview = result
    } else {
      preview = null
      selectedFile = null
      if (fileInput) fileInput.value = ''
      await Promise.all([loadEnergy(), refresh()])
      onNotice(
        `Imported ${result.rows.toLocaleString()} meter readings (${result.totalKWh.toFixed(1)} kWh)`,
      )
    }
  }

  async function runFit() {
    const res = await api<Schema['ModelFitResult']>('/api/admin/energy/fit', {}, overview.csrf)
    fitResult = res
    await loadEnergy()
    if (res.ok) {
      onNotice('Candidate model fitted — review metrics before activating')
    } else {
      onNotice(res.message)
    }
  }

  async function activateModel(id: number) {
    await api('/api/admin/energy/activate', { id }, overview.csrf)
    fitResult = null
    await Promise.all([loadEnergy(), refresh()])
    onNotice('Thermal model activated')
  }

  function formatModelSummary(m: Schema['EnergyModelSummary']): string {
    const parts = [
      `Base load ${m.baseKW.toFixed(2)} kW`,
      `Heat loss ${m.uaKWPerK.toFixed(3)} kW/°C (${(m.uaKWPerK * 24).toFixed(1)} kWh a day per °C)`,
    ]
    if (m.kneeC != null && m.uaColdKWPerK != null) {
      parts.push(`Below ${m.kneeC} °C: ${m.uaColdKWPerK.toFixed(3)} kW/°C`)
    }
    if (m.solarGainKWPerKWM2 > 0) {
      parts.push(`Sun gain ${m.solarGainKWPerKWM2.toFixed(2)} kW per kW/m²`)
    }
    if (m.occKW > 0) {
      parts.push(`Occupied +${m.occKW.toFixed(2)} kW`)
    }
    if (m.capacityKWhPerK != null && m.tauHours != null) {
      parts.push(
        `Heat storage ${m.capacityKWhPerK.toFixed(1)} kWh/°C · cool-down time ${m.tauHours.toFixed(0)} h`,
      )
    }
    if (m.lagHours > 0) parts.push(`Response lag ${m.lagHours} h`)
    if (m.dailyBandPct != null && m.weeklyBandPct != null) {
      parts.push(
        `Forecast range ±${m.dailyBandPct.toFixed(0)}% a day, ±${m.weeklyBandPct.toFixed(0)}% a week`,
      )
    }
    return parts.join(' · ')
  }

  // SVG scatter & residual coordinates
  let scatterMeta = $derived.by(() => {
    const pts = displayedReport?.dailyPoints ?? []
    if (!pts.length) return null
    const maxVal = Math.max(10, ...pts.map((p) => Math.max(p.actualKWh, p.predictedKWh)))
    const ceiling = Math.ceil(maxVal / 10) * 10
    const maxAbsRes = Math.max(
      5,
      ...pts.map((p) => Math.abs(p.residualKWh)),
      (displayedReport?.candidate?.residualSDKWhDay ?? 0) * 3.2,
    )
    return { pts, ceiling, maxAbsRes }
  })
</script>

{#if cfg && data}
  <section class="panel settings stack energy-section" aria-labelledby="energy-heading">
    <div class="energy-head">
      <h2 id="energy-heading">Energy &amp; heating model</h2>
      <p>
        Heating costs, price timing and a week’s forecast for this building. Open a group to change it.
      </p>
    </div>

    {#if data.priceFeedError}
      <div class="energy-alert" role="alert">
        <AlertTriangle size={15} />
        <span>{data.priceFeedError}</span>
      </div>
    {/if}
    {#if data.forecastError}
      <div class="energy-alert" role="alert">
        <AlertTriangle size={15} />
        <span>{data.forecastError}</span>
      </div>
    {/if}

    <form
      class="stack"
      oninvalidcapture={(e) => {
        const group = (e.target as HTMLElement).closest('details')
        if (group) group.open = true
      }}
      onsubmit={(e) => {
        e.preventDefault()
        void runWork(saveConfig)
      }}
    >
      <div class="toggle-row">
        <label class="inline-check">
          <input type="checkbox" bind:checked={cfg.enabled} />
          Enable energy burn rate and timing strip
        </label>
        <label class="inline-check">
          <input type="checkbox" bind:checked={cfg.public_visible} />
          Show to signed-out visitors
        </label>
      </div>

      <div class="groups">
        <details class="group" data-group="temperatures">
          <summary>
            <span class="g-title">Temperatures</span>
            <span class="g-sum">
              {fmtC(cfg.occupied_temp_c)} while there, {fmtC(cfg.unoccupied_temp_c)} while away
            </span>
          </summary>
          <div class="g-body">
            {#if scale}
              <div class="scale" aria-hidden="true">
                <div class="scale-pins">
                  {#each scale.pins as pin (pin.key)}
                    <span class="pin {pin.key}" class:apart={scale.close} style:--x="{scale.at(pin.c)}%">
                      <b>{deg(pin.c)}</b>{pin.label}
                    </span>
                  {/each}
                </div>
                <div class="scale-track">
                  {#each scale.learned as c, i (i)}
                    <span class="learned" style:--x="{scale.at(c)}%"></span>
                  {/each}
                  {#each scale.pins as pin (pin.key)}
                    <span class="dot {pin.key}" style:--x="{scale.at(pin.c)}%"></span>
                  {/each}
                </div>
                <div class="scale-ticks">
                  {#each scale.ticks as t (t)}
                    <span class:major={t % 5 === 0} style:--x="{scale.at(t)}%">
                      {#if t % 5 === 0}{t}°{/if}
                    </span>
                  {/each}
                </div>
                <div class="scale-floors">
                  {#each scale.floors as f (f.key)}
                    <span class="floor {f.key}" style:--x="{scale.at(f.c)}%">
                      {f.label}
                      {deg(f.c)}
                    </span>
                  {/each}
                </div>
              </div>
            {/if}

            <div class="targets">
              <label class="target there">
                While there (°C)
                <input
                  type="number"
                  step="0.1"
                  min="-10"
                  max="40"
                  required
                  oninput={() => (cfg!.manual_targets = true)}
                  bind:value={cfg.occupied_temp_c}
                />
                {#if tips?.homeKWh != null}
                  <span class="saving">{perDegree(tips.homeKWh)}</span>
                {/if}
              </label>
              <label class="target away">
                While away (°C)
                <input
                  type="number"
                  step="0.1"
                  min="-10"
                  max="40"
                  required
                  oninput={() => (cfg!.manual_targets = true)}
                  bind:value={cfg.unoccupied_temp_c}
                />
                {#if tips?.awayKWh != null}
                  <span class="saving">{perDegree(tips.awayKWh)}</span>
                {/if}
              </label>
            </div>
            {#if suggestion?.learnedHigh != null && suggestion?.learnedLow != null}
              {#if cfg.manual_targets || suggestion.id !== activeModel?.id}
                <div class="learned-row">
                  <p>
                    Your cold-day readings suggest {fmtC(suggestion.learnedHigh)} while there and
                    {fmtC(suggestion.learnedLow)} while away.
                  </p>
                  <button
                    type="button"
                    class="secondary"
                    disabled={busy}
                    onclick={() => runWork(applySuggestion)}
                  >
                    Use suggested targets
                  </button>
                </div>
              {:else}
                <p class="field-hint">
                  Learned from your cold-day indoor readings. Type a temperature to set your own.
                </p>
              {/if}
            {:else}
              <p class="field-hint">
                Fit a building model with indoor readings from cold days to learn both temperatures.
              </p>
            {/if}

            <h3 class="g-sub">Coasting through price peaks</h3>
            <p class="field-hint">
              When prices peak, the timing advice may suggest pausing heating and letting the building’s
              stored heat carry it. These limits keep that safe.
            </p>
            <div class="energy-grid noted">
              <label>
                Comfort floor (°C)
                <input
                  type="number"
                  step="0.5"
                  min="-20"
                  max="40"
                  required
                  bind:value={cfg.comfort_floor}
                />
                <span class="field-note">Lowest indoor temperature while heating pauses.</span>
              </label>
              <label>
                Frost floor (°C)
                <input
                  type="number"
                  step="0.5"
                  min="-20"
                  max="40"
                  required
                  bind:value={cfg.frost_floor}
                />
                <span class="field-note">Protects pipes. No advice ever goes below it.</span>
              </label>
              <label>
                Heater power (kW)
                <input
                  type="number"
                  step="any"
                  min="0.1"
                  placeholder="Unknown"
                  value={cfg.max_heat_kw ?? ''}
                  oninput={(e) => (cfg!.max_heat_kw = optionalNum(e.currentTarget.value))}
                />
                <span class="field-note">
                  The most your heaters deliver. Needed for pre-heat advice.
                </span>
              </label>
            </div>
            <details class="glossary">
              <summary>How heater power is used</summary>
              <p>
                Forecasts never exceed it: on very cold days the shortfall is carried forward and bought
                back once demand drops, as the building cools and then catches up. Model fitting leaves
                out days when the meter reached it. Pre-heat advice needs it to check the heaters can
                store the heat in time.
              </p>
            </details>
          </div>
        </details>

        <details class="group" data-group="stays">
          <summary>
            <span class="g-title">Stays</span>
            <span class="g-sum">{staysSummary}</span>
          </summary>
          <div class="g-body">
            <p class="field-hint">
              Include the first and last day you’ll be there. Forecasts heat to your “while there”
              temperature on these days; today uses the live indoor temperature.
            </p>
            {#each cfg.planned_stays as stay, i}
              <div class="stay">
                <label>First day<input type="date" required bind:value={stay.start} /></label>
                <label>
                  Last day<input type="date" required min={stay.start} bind:value={stay.end} />
                </label>
                <button
                  type="button"
                  class="link"
                  aria-label={'Remove stay ' + (i + 1)}
                  onclick={() => cfg!.planned_stays.splice(i, 1)}
                >
                  Remove
                </button>
              </div>
            {/each}
            <div class="stay-actions">
              <button
                type="button"
                class="secondary"
                onclick={() => cfg!.planned_stays.push({ start: '', end: '' })}
              >
                Add stay
              </button>
              <label>
                Between stays
                <select bind:value={cfg.forecast_occupancy}>
                  <option value="auto">Read the indoor sensor, forecast as away</option>
                  <option value="occupied">Always there</option>
                  <option value="unoccupied">Always away</option>
                </select>
              </label>
            </div>
          </div>
        </details>

        <details class="group" data-group="price" bind:open={priceOpen}>
          <summary>
            <span class="g-title" id="tariff">Electricity price</span>
            <span class="g-sum">{priceSummary}</span>
          </summary>
          <div class="g-body">
            <p class="field-hint">
              Spot prices come from the feed for every 15 minutes. Add what your contract charges on top,
              in c/kWh including VAT, so € figures match your bill.
            </p>
            <div class="energy-grid">
              <label>
                Retailer margin (c/kWh)
                <input type="number" step="any" min="0" required bind:value={cfg.margin_c} />
              </label>
              <label>
                Transfer day 07–22 (c/kWh)
                <input type="number" step="any" min="0" required bind:value={cfg.transfer_day_c} />
              </label>
              <label>
                Transfer night 22–07 (optional)
                <input
                  type="number"
                  step="any"
                  min="0"
                  placeholder="Same as day"
                  value={cfg.transfer_night_c ?? ''}
                  oninput={(e) => (cfg!.transfer_night_c = optionalNum(e.currentTarget.value))}
                />
              </label>
              <label>
                Electricity tax (c/kWh)
                <input type="number" step="any" min="0" required bind:value={cfg.tax_c} />
              </label>
              <label>
                VAT (%)
                <input type="number" step="0.1" min="0" max="50" required bind:value={cfg.vat_percent} />
              </label>
              <label>
                Price feed
                <select bind:value={cfg.price_source}>
                  <option value="elering">Elering first</option>
                  <option value="porssisahko">porssisahko.net first</option>
                </select>
              </label>
            </div>
            <p class="field-hint">
              {#if data.priceStats.count}
                {data.priceStats.count.toLocaleString()} spot prices stored, {helsinkiDate(
                  data.priceStats.first,
                )} – {helsinkiDate(data.priceStats.last)}.
              {:else}
                No spot prices stored yet.
              {/if}
            </p>
          </div>
        </details>

        <details class="group" data-group="weather">
          <summary>
            <span class="g-title">Weather forecast</span>
            <span class="g-sum">{weatherSummary}</span>
          </summary>
          <div class="g-body">
            <div class="energy-grid">
              <label>
                Weather forecast
                <select bind:value={cfg.forecast_source}>
                  <option value="">None (flat temperature)</option>
                  <option value="fmi">FMI weather</option>
                </select>
              </label>
              <label>
                Latitude
                <input
                  type="number"
                  step="any"
                  min="-90"
                  max="90"
                  value={cfg.latitude ?? ''}
                  oninput={(e) => (cfg!.latitude = optionalNum(e.currentTarget.value))}
                />
              </label>
              <label>
                Longitude
                <input
                  type="number"
                  step="any"
                  min="-180"
                  max="180"
                  value={cfg.longitude ?? ''}
                  oninput={(e) => (cfg!.longitude = optionalNum(e.currentTarget.value))}
                />
              </label>
              {#if cfg.forecast_source === 'fmi'}
                <label>
                  FMI station ID (optional)
                  <input
                    type="number"
                    step="1"
                    min="1"
                    placeholder="Nearest station"
                    value={cfg.station_id ?? ''}
                    oninput={(e) => (cfg!.station_id = optionalNum(e.currentTarget.value))}
                  />
                </label>
              {/if}
            </div>
            <p class="field-hint">
              {#if cfg.forecast_source === 'fmi'}
                The Finnish Meteorological Institute receives these coordinates for forecasts. Station
                temperatures fill gaps in outdoor readings and meter history.
              {:else}
                Without a forecast, the week ahead assumes today’s outdoor temperature. Coordinates also
                set how much sunlight the model expects.
              {/if}
            </p>
            {#if data.observationError}<p class="energy-alert" role="alert">
                {data.observationError}
              </p>{/if}
          </div>
        </details>
      </div>

      <div class="save-bar" class:dirty>
        <button type="submit" class="primary" disabled={busy}>
          <Save size={16} />Save energy settings
        </button>
        {#if dirty}<span>Unsaved changes</span>{/if}
      </div>
    </form>

    <div class="groups">
      <details class="group" data-group="meter" open={data.imports.length === 0}>
        <summary>
          <span class="g-title">Meter data</span>
          <span class="g-sum">
            {#if data.imports.length > 0}
              {data.imports.length}
              {data.imports.length === 1 ? 'file' : 'files'}, {Math.round(
                data.meterStats.hours,
              ).toLocaleString()} hours
            {:else}
              None yet. Import your meter history to learn this building
            {/if}
          </span>
        </summary>
        <div class="g-body">
          <p>
            Upload Fingrid Datahub CSV, generic CSV, or XLSX meter exports (up to 5 MiB). Preview totals,
            resolution, gaps, and overlaps before committing.
          </p>
          <details class="glossary">
            <summary>Accepted file format</summary>
            <p>
              One row per 15-minute or hourly interval. The header row must be within the first 25 rows;
              column order doesn’t matter and names are matched without regard to case.
            </p>
            <dl>
              <dt>Start time <span class="req">required</span></dt>
              <dd>
                Header such as <code>Start</code>, <code>Start time</code>, <code>Alkuaika</code>,
                <code>Aika</code>, <code>Time</code>, <code>Timestamp</code>, <code>Date</code> or
                <code>Pvm</code>. Values like <code>2026-01-05T00:00:00Z</code> or
                <code>2026-01-05 00:00+02:00</code> are exact. Without an offset,
                <code>2026-01-05 00:00</code> or <code>5.1.2026 0:00</code> is read as Finnish local time.
                The repeated October hour must appear twice, in order.
              </dd>
              <dt>Consumption <span class="req">required</span></dt>
              <dd>
                kWh in the interval. Header containing <code>kWh</code>, <code>Consumption</code>,
                <code>Kulutus</code> or <code>Määrä</code>, or named <code>Energy</code>,
                <code>Quantity</code>, <code>Value</code> or <code>Amount</code>. Decimal comma or point.
                Blank rows are skipped; negative values are rejected.
              </dd>
              <dt>End time</dt>
              <dd>
                Optional, e.g. <code>End</code> or <code>Loppuaika</code>. Otherwise the interval length
                is inferred from the start times.
              </dd>
              <dt>Spot price</dt>
              <dd>
                Optional, in c/kWh including VAT. Header containing <code>Spot</code>, or named
                <code>Price</code> or <code>Hinta</code>. Used only for hours the price feed doesn’t
                cover.
              </dd>
              <dt>File</dt>
              <dd>
                CSV separated by semicolons, commas or tabs, or the first sheet of an XLSX workbook
                (Excel date cells work). Up to 5 MiB; duplicate start times are rejected.
              </dd>
            </dl>
            <p class="example-label">Example</p>
            <pre>Alkuaika;Kulutus (kWh);Spot (c/kWh)
5.1.2026 0:00;3,21;12,5
5.1.2026 1:00;2,94;8,0</pre>
          </details>
          <div class="import-row">
            <label class="file-label">
              Meter file (.csv or .xlsx)
              <input
                type="file"
                bind:this={fileInput}
                accept=".csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
                onchange={(e) => {
                  selectedFile = e.currentTarget.files?.[0] ?? null
                  preview = null
                }}
              />
            </label>
            <button
              type="button"
              class="secondary"
              disabled={busy || !selectedFile}
              onclick={() => runWork(() => uploadMeter(true))}
            >
              <Upload size={16} />Preview import
            </button>
          </div>

          {#if preview}
            <div class="preview-box">
              <div class="preview-head">
                <strong>{preview.filename}</strong>
                <span class="pill">{preview.format.toUpperCase()}</span>
                <span class="pill">{preview.resolutionSec === 900 ? '15 min' : '60 min'}</span>
                {#if preview.duplicateFile}
                  <span class="pill danger">Duplicate file</span>
                {/if}
              </div>
              <div class="diagnostics">
                <span>Rows<b>{preview.rows.toLocaleString()}</b></span>
                <span>
                  Total<b>
                    {preview.totalKWh.toLocaleString(undefined, { maximumFractionDigits: 1 })} kWh
                  </b>
                </span>
                <span>
                  Range
                  <b>
                    {new Date(preview.first * 1000).toLocaleDateString()} – {new Date(
                      preview.last * 1000,
                    ).toLocaleDateString()}
                  </b>
                </span>
                <span>Gaps<b>{preview.gaps}</b></span>
                <span>Overlaps<b>{preview.overlaps}</b></span>
                {#if preview.skippedBlank > 0}
                  <span>Blank rows skipped<b>{preview.skippedBlank}</b></span>
                {/if}
                {#if preview.captureRatio != null}
                  <span>Capture ratio<b>{preview.captureRatio.toFixed(2)}×</b></span>
                {/if}
              </div>
              <div class="row">
                <button
                  type="button"
                  class="primary"
                  disabled={busy || preview.duplicateFile}
                  onclick={() => runWork(() => uploadMeter(false))}
                >
                  <CheckCircle2 size={16} />Confirm import
                </button>
                <button type="button" class="secondary" onclick={() => (preview = null)}>Cancel</button>
              </div>
            </div>
          {/if}

          {#if data.meterStats.count > 0}
            <div class="diagnostics">
              <span>
                Imported total
                <b>
                  {data.meterStats.totalKWh.toLocaleString(undefined, { maximumFractionDigits: 1 })} kWh
                </b>
              </span>
              {#if data.meterStats.kwhPerHDD != null}
                <span>
                  kWh / heating degree day
                  <b>{data.meterStats.kwhPerHDD.toFixed(2)}</b>
                </span>
              {/if}
              {#if data.meterStats.weightedSpotC != null}
                <span>
                  Weighted spot
                  <b>{data.meterStats.weightedSpotC.toFixed(2)} c/kWh</b>
                </span>
              {/if}
              {#if data.meterStats.captureRatio != null}
                <span>
                  Spot capture ratio
                  <b>{data.meterStats.captureRatio.toFixed(2)}×</b>
                </span>
              {/if}
            </div>
          {/if}

          {#if data.imports.length > 0}
            <ul class="imports-list">
              {#each data.imports as imp (imp.id)}
                <li>
                  <strong>{imp.filename}</strong>
                  <span>
                    {imp.rows.toLocaleString()} rows · {new Date(imp.first * 1000).toLocaleDateString()} –
                    {new Date(imp.last * 1000).toLocaleDateString()}
                  </span>
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      </details>

      <details class="group" data-group="model" open={!activeModel || activeModel.kind === 'seed'}>
        <summary>
          <span class="g-title">Building model</span>
          <span class="g-sum">{modelSummary}</span>
        </summary>
        <div class="g-body">
          <div class="model-head">
            <p>
              Learns how this building uses electricity from your meter data and indoor and outdoor
              temperatures, day by day. A fitted model is only used after you activate it.
            </p>
            <button
              type="button"
              class="secondary"
              disabled={busy || data.meterStats.count === 0}
              onclick={() => runWork(runFit)}
            >
              <Sliders size={16} />Fit model
            </button>
          </div>

          <details class="glossary">
            <summary>What do these numbers mean?</summary>
            <p>
              The model estimates power as base load + heat loss − sun gain, plus the energy needed to
              warm the building up. Heat loss is UA × (indoor − outdoor temperature).
            </p>
            <dl>
              <dt>Base load</dt>
              <dd>
                Power used regardless of weather: fridge, ventilation, standby devices, water heating at
                rest.
              </dd>
              <dt>Heat loss (UA)</dt>
              <dd>
                How much heating power the building loses per degree of difference between inside and
                outside, in kW per °C. ×24 gives kWh a day per °C. A lower value means a better-insulated
                building.
              </dd>
              <dt>Cold knee</dt>
              <dd>
                An optional steeper heat loss below a set outdoor temperature, for example when a heat
                pump loses efficiency in hard frost. Only kept if it clearly improves predictions.
              </dd>
              <dt>Sun gain</dt>
              <dd>
                Heating the sun does for free, estimated from how much sunlight reaches your latitude on
                each day of the year. It explains why less heating is needed per degree in spring and
                summer than in the dark months.
              </dd>
              <dt>Occupied load</dt>
              <dd>
                Extra power when someone is there beyond the warmer indoor temperature, e.g. sauna or hot
                water.
              </dd>
              <dt>Heat storage (C)</dt>
              <dd>
                Energy needed to warm the whole building, structures and furniture included, by 1 °C, in
                kWh per °C. A building with more stored heat cools down more slowly when heating stops.
              </dd>
              <dt>Cool-down time (τ, tau)</dt>
              <dd>
                How fast the building cools with heating off: τ = C ÷ UA, in hours. After τ hours without
                heat, about 63% of the gap between indoor and outdoor temperature has closed. A larger τ
                allows longer coasting.
              </dd>
              <dt>Cool-down check</dt>
              <dd>
                A second estimate from indoor temperature drops lasting at least three hours in cold
                weather. We subtract metered heating and sunlight from heat loss to find the energy
                released by the building. If it disagrees with the model by more than 40%, coasting
                advice is hidden because the model's τ cannot be trusted yet.
              </dd>
              <dt>Response lag</dt>
              <dd>
                How many hours it takes for an outdoor temperature change to show up in heating demand,
                because walls absorb and release heat slowly.
              </dd>
              <dt>Weekly and daily error</dt>
              <dd>
                We compare totals with the meter on the last fifth of days, held back from training and
                selection. CV(RMSE) divides the root mean square error by average use. A 20% weekly error
                means a typical miss of about a fifth of an average week.
              </dd>
              <dt>Forecast error</dt>
              <dd>
                Uses observed outdoor temperatures as a perfect weather forecast, plus sunlight and
                target temperatures. On cold days with indoor data, we simulate a planned stay using only
                whether the daily mean was above the midpoint of the two targets. Other days assume an
                empty home. Weather misses and changes of plan can increase error.
              </dd>
              <dt>Explaining past use</dt>
              <dd>
                Uses measured indoor temperatures and the energy stored or released as the building
                warmed or cooled. Without indoor readings, the model uses the unoccupied target. Both
                error figures use the same test days.
              </dd>
              <dt>Learned targets and stays</dt>
              <dd>
                On days averaging below 5 °C outdoors, we look for two common indoor temperatures. The
                cooler group suggests the away target and the warmer one the occupied target. Summer sun
                can warm an empty home. Stays use local dates, including both endpoints.
              </dd>
              <dt>FMI station ID</dt>
              <dd>
                The station’s numeric identifier selects a specific observation site. Otherwise we choose
                the nearest reporting station. For missing outdoor readings, the fit adjusts station data
                by the average sensor difference at that hour of day.
              </dd>
              <dt>Next 7 days</dt>
              <dd>
                Includes today. Each day adds up quarter-hour estimates from the FMI weather forecast in
                local time. Days without a forecast stay empty rather than guessing. Costs marked ~ fill
                unpublished prices with the past 30 days’ average price, weighted by your metered use
                once at least a week of it is priced, otherwise by the model’s estimated use, otherwise
                the plain average of at least a week of prices, and failing all of those the current
                price. Prices tend to rise in cold spells, so actual costs can be higher. A day already
                covered by meter data shows the metered total without a range, and only the forecast days
                widen the week’s range.
              </dd>
              <dt>Forecast range</dt>
              <dd>
                A scenario range, not a measured probability. It combines the model’s own error, the
                share of the forecast it missed by on 8 in 10 test days or seven-day totals, with a
                weather forecast miss that grows from about ±2.5 °C tomorrow to ±6 °C six days ahead,
                from FMI’s published next-day accuracy and measured errors of weather models further
                ahead. The model’s error was measured with the weather that actually happened, and nobody
                has checked how often the combined range holds. Weather misses are added up across the
                week because a forecast that is too mild usually stays too mild. Price uncertainty is not
                included. Without a fitted model there is no range and no 7-day estimate.
              </dd>
              <dt>Longer-range estimates</dt>
              <dd>
                We average station temperatures by calendar date over the years in which the station
                reported most of that day, so with one year of records this simply replays that winter.
                The range adds the weekly model error to an assumed ±20% for a colder or milder winter.
                It is a modelled scenario, not a forecast.
              </dd>
              <dt>Lower targets by 1 °C</dt>
              <dd>
                We replay the last year’s weather at each target and again one degree cooler, counting
                only heating saved. Indoor readings on cold days tell away from occupied hours, so hours
                without one are left out, and the split is only shown when at least 9 in 10 hours of the
                year have one. Euro figures use the last 12 months’ average price weighted by your
                electricity use, including configured charges, and appear once meter data covers at least
                330 of those days.
              </dd>
              <dt>Your timing so far</dt>
              <dd>
                What the hours you used electricity in cost, compared with using the same amount evenly
                through each day, at your all-in prices including transfer and tax, scaled to a year from
                the days seen. Within €10 a year counts as about even. We use complete priced days in the
                past year, and show nothing until there are at least 14.
              </dd>
              <dt>Sauna and pre-heat examples</dt>
              <dd>
                Average savings for moving 3 kWh to the cheapest hour or 15 kWh to the cheapest three
                hours, compared with your average price that day. We skip the move when it would cost
                more. The pre-heat example ignores the extra heat lost while warmer; live pre-heat advice
                includes it.
              </dd>
              <dt>Capture ratio</dt>
              <dd>
                Your consumption-weighted spot price divided by the plain average spot price over the
                same hours. Below 1 means you used more electricity when it was cheap.
              </dd>
              <dt>kWh per heating degree day</dt>
              <dd>
                Metered use divided by degree days: how far outdoors was below indoors, in °C × days,
                over the hours with an outdoor reading (17 °C stands in for indoors without indoor
                readings). It compares heating need across periods with different weather.
              </dd>
              <dt>R²</dt>
              <dd>
                Share of the day-to-day variation in consumption the model explains, from 0 to 1, across
                all fitted days. 0.9 means 90% is explained by temperatures, sun and occupancy.
              </dd>

              <dt>Residual and flagged days</dt>
              <dd>
                A residual is actual minus predicted consumption for a day. Days more than three typical
                errors away (|z| &gt; 3) are flagged: guests, a sauna evening, a wood stove or a fault
                the model cannot see.
              </dd>
              <dt>Holdout</dt>
              <dd>
                The most recent days kept aside for testing. The charts show the final fit on all days.
                Only the error scores use predictions made before that final fit.
              </dd>
            </dl>
          </details>

          {#if fitResult && !fitResult.ok}
            <div class="energy-alert" role="status">
              <AlertTriangle size={15} />
              <span>{fitResult.message}</span>
            </div>
          {/if}

          {#if data.models.length > 0}
            <div class="models-list">
              {#each data.models as m (m.id)}
                <div class="model-row" class:active={m.active}>
                  <div class="model-info">
                    <div class="model-title">
                      <strong>{m.kind === 'seed' ? 'Seed model' : `Fitted model #${m.id}`}</strong>
                      {#if m.active}<span class="pill green">Active</span>{/if}
                      {#if m.days}<span>{m.days} days</span>{/if}
                    </div>
                    {#if m.forecastDaily != null}
                      <div class="errors">
                        <span>Error</span><span>Weekly</span><span>Daily</span>
                        <strong>Forecast</strong><strong>
                          {m.forecastWeekly != null ? m.forecastWeekly.toFixed(1) + '%' : '—'}
                        </strong><strong>{m.forecastDaily.toFixed(1)}%</strong>
                        <span>Explaining</span><span>
                          {m.weeklyCVRMSE != null ? m.weeklyCVRMSE.toFixed(1) + '%' : '—'}
                        </span><span>{m.cvRMSE != null ? m.cvRMSE.toFixed(1) + '%' : '—'}</span>
                      </div>
                      <p class="model-params">
                        Forecast assumes exact outdoor temperatures and known stays on cold days.
                      </p>
                    {/if}
                    <details class="glossary">
                      <summary>Building model details</summary>
                      {#if m.r2 != null}<p>R² {m.r2.toFixed(2)} across all fitted days</p>{/if}

                      <p class="model-params">{formatModelSummary(m)}</p>
                    </details>
                  </div>
                  {#if !m.active}
                    <button
                      type="button"
                      class={m.id === fitResult?.candidate?.id ? 'primary' : 'secondary'}
                      disabled={busy}
                      onclick={() => runWork(() => activateModel(m.id))}
                    >
                      Activate
                    </button>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}

          {#if displayedReport?.candidate && scatterMeta}
            <details class="eval-panel" open={!!fitResult?.ok}>
              <summary class="eval-head">
                <h4>
                  <Activity size={15} />
                  {fitResult?.ok && fitResult.candidate?.id !== activeModel?.id
                    ? `Candidate #${displayedReport.candidate.id} evaluation`
                    : 'Active model residuals & fit'}
                </h4>
                {#if displayedReport.tauCheck}
                  <span class="tau-summary">
                    {#if displayedReport.tauCheck.empiricalTauHours != null}
                      Cool-down check ≈ {displayedReport.tauCheck.empiricalTauHours.toFixed(1)} h ({displayedReport
                        .tauCheck.episodes}
                      {displayedReport.tauCheck.episodes === 1 ? 'episode' : 'episodes'})
                    {:else}
                      Waiting for metered cool-downs
                    {/if}
                  </span>
                {/if}
              </summary>
              <div class="fold-body">
                {#if displayedReport.tauCheck?.warning}
                  <div class="energy-alert">
                    <AlertTriangle size={15} />
                    <span>{displayedReport.tauCheck.warning}</span>
                  </div>
                {/if}

                <div class="eval-charts">
                  <figure>
                    <figcaption>
                      Daily use vs prediction in kWh · dashed line means a perfect match
                    </figcaption>
                    <svg
                      viewBox="0 0 280 180"
                      class="eval-svg"
                      role="img"
                      aria-label="Actual versus predicted daily consumption"
                    >
                      <line x1="34" y1="154" x2="266" y2="154" stroke="var(--line)" />
                      <line x1="34" y1="14" x2="34" y2="154" stroke="var(--line)" />
                      <line
                        x1="34"
                        y1="154"
                        x2="266"
                        y2="14"
                        stroke="var(--faint)"
                        stroke-dasharray="4 4"
                      />
                      {#each scatterMeta.pts as pt}
                        {@const cx = 34 + (pt.predictedKWh / scatterMeta.ceiling) * 232}
                        {@const cy = 154 - (pt.actualKWh / scatterMeta.ceiling) * 140}
                        <circle
                          {cx}
                          {cy}
                          r={pt.flagged ? 4 : 2.8}
                          fill={pt.flagged
                            ? 'var(--danger)'
                            : pt.holdout
                              ? 'var(--accent)'
                              : 'var(--s0)'}
                          opacity="0.88"
                        >
                          <title>
                            {pt.date}: actual {pt.actualKWh.toFixed(1)} vs pred {pt.predictedKWh.toFixed(
                              1,
                            )} kWh
                          </title>
                        </circle>
                      {/each}
                      <text x="34" y="170" font-size="10" fill="var(--muted)">0</text>
                      <text x="266" y="170" font-size="10" fill="var(--muted)" text-anchor="end">
                        {scatterMeta.ceiling} kWh
                      </text>
                      <text x="28" y="18" font-size="10" fill="var(--muted)" text-anchor="end">
                        {scatterMeta.ceiling}
                      </text>
                    </svg>
                  </figure>

                  <figure>
                    <figcaption>Daily difference in kWh · red marks unusual days</figcaption>
                    <svg
                      viewBox="0 0 280 180"
                      class="eval-svg"
                      role="img"
                      aria-label="Daily model residuals"
                    >
                      <line x1="34" y1="84" x2="266" y2="84" stroke="var(--line)" />
                      <line x1="34" y1="14" x2="34" y2="154" stroke="var(--line)" />
                      {#if displayedReport.candidate.residualSDKWhDay}
                        {@const band =
                          ((3 * displayedReport.candidate.residualSDKWhDay) / scatterMeta.maxAbsRes) *
                          66}
                        <line
                          x1="34"
                          x2="266"
                          y1={84 - band}
                          y2={84 - band}
                          stroke="var(--danger)"
                          stroke-dasharray="3 3"
                          opacity="0.55"
                        />
                        <line
                          x1="34"
                          x2="266"
                          y1={84 + band}
                          y2={84 + band}
                          stroke="var(--danger)"
                          stroke-dasharray="3 3"
                          opacity="0.55"
                        />
                      {/if}
                      {#each scatterMeta.pts as pt, idx}
                        {@const x = 34 + (idx / Math.max(1, scatterMeta.pts.length - 1)) * 232}
                        {@const y = 84 - (pt.residualKWh / scatterMeta.maxAbsRes) * 66}
                        <line
                          x1={x}
                          x2={x}
                          y1="84"
                          y2={y}
                          stroke={pt.flagged
                            ? 'var(--danger)'
                            : pt.holdout
                              ? 'var(--accent)'
                              : 'var(--s3)'}
                          stroke-width="2"
                        >
                          <title>
                            {pt.date}: {pt.residualKWh >= 0 ? '+' : ''}{pt.residualKWh.toFixed(1)} kWh (z={pt.zScore.toFixed(
                              1,
                            )})
                          </title>
                        </line>
                      {/each}
                      <text x="28" y="20" font-size="10" fill="var(--muted)" text-anchor="end">
                        +{Math.round(scatterMeta.maxAbsRes)}
                      </text>
                      <text x="28" y="88" font-size="10" fill="var(--muted)" text-anchor="end">0</text>
                      <text x="28" y="152" font-size="10" fill="var(--muted)" text-anchor="end">
                        -{Math.round(scatterMeta.maxAbsRes)}
                      </text>
                    </svg>
                  </figure>
                </div>

                {#if flaggedPoints.length > 0}
                  <details class="outliers glossary">
                    <summary>Unusual days ({flaggedPoints.length})</summary>
                    <div class="table-wrap">
                      <table>
                        <thead>
                          <tr>
                            <th>Date</th>
                            <th>Actual</th>
                            <th>Predicted</th>
                            <th>Difference</th>
                            <th>Typical errors</th>
                          </tr>
                        </thead>
                        <tbody>
                          {#each flaggedPoints as pt (pt.date)}
                            <tr>
                              <td>{pt.date}</td>
                              <td data-label="Actual">{pt.actualKWh.toFixed(1)} kWh</td>
                              <td data-label="Predicted">{pt.predictedKWh.toFixed(1)} kWh</td>
                              <td data-label="Difference">
                                {pt.residualKWh >= 0 ? '+' : ''}{pt.residualKWh.toFixed(1)} kWh
                              </td>
                              <td data-label="Typical errors">{pt.zScore.toFixed(1)}</td>
                            </tr>
                          {/each}
                        </tbody>
                      </table>
                    </div>
                  </details>
                {/if}
              </div>
            </details>
          {/if}
        </div>
      </details>
    </div>
  </section>
{/if}

<style>
  .energy-section button,
  .energy-section input:not([type='checkbox']),
  .energy-section select,
  .inline-check {
    min-height: 44px;
  }
  .energy-section input,
  .energy-section select {
    min-width: 0;
    max-width: 100%;
  }
  .energy-head p {
    max-width: 62ch;
  }
  .groups {
    border: 1px solid var(--grid);
    border-radius: 8px;
    background: var(--bg);
  }
  .group + .group {
    border-top: 1px solid var(--grid);
  }
  .group > summary {
    display: grid;
    grid-template-columns: minmax(9rem, 12rem) minmax(0, 1fr) auto;
    align-items: baseline;
    gap: 2px 16px;
    padding: 14px 16px;
    min-height: 52px;
    cursor: pointer;
    list-style: none;
    border-radius: 8px;
  }
  .group > summary::-webkit-details-marker {
    display: none;
  }
  .group > summary::after {
    content: '';
    width: 7px;
    height: 7px;
    border-right: 1.5px solid var(--muted);
    border-bottom: 1.5px solid var(--muted);
    transform: translateY(-3px) rotate(45deg);
    transition: transform 0.15s;
    align-self: center;
  }
  .group[open] > summary::after {
    transform: translateY(2px) rotate(-135deg);
  }
  .group > summary:hover .g-title,
  .group[open] > summary .g-title {
    color: var(--accent);
  }
  .group > summary:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .g-title {
    font-weight: 600;
    color: var(--ink);
  }
  .g-sum {
    font-size: 13px;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
  .g-body {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 4px 16px 20px;
  }
  .g-sub {
    margin: 8px 0 -6px;
    font-size: 14px;
  }
  .energy-grid.noted {
    align-items: start;
  }
  .field-note {
    font-size: 12px;
    font-weight: 400;
    color: var(--muted);
  }
  .targets {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr));
    gap: 12px 18px;
  }
  .target {
    padding-left: 12px;
    border-left: 3px solid var(--there);
  }
  .target.away {
    border-left-color: var(--away);
  }
  .target input {
    font-size: 18px;
    font-variant-numeric: tabular-nums;
  }
  .saving {
    font-size: 13px;
    font-weight: 400;
    color: var(--ink);
  }
  .learned-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 8px 14px;
    font-size: 13px;
  }
  .energy-section {
    --there: var(--accent);
    --away: var(--s3);
  }
  .scale {
    display: grid;
    gap: 6px;
    padding: 4px 2em 0;
    font-size: 12px;
    color: var(--muted);
    font-variant-numeric: tabular-nums;
  }
  .scale-pins,
  .scale-track,
  .scale-ticks,
  .scale-floors {
    position: relative;
  }
  .scale-pins,
  .scale-floors {
    height: 2.6em;
  }
  .scale-pins > span,
  .scale-floors > span,
  .scale-ticks > span,
  .scale-track > span {
    position: absolute;
    left: var(--x);
    translate: -50% 0;
    white-space: nowrap;
    transition: left 0.2s ease-out;
  }
  .pin {
    bottom: 0;
    display: grid;
    justify-items: center;
    line-height: 1.25;
  }
  .pin.apart.away {
    translate: calc(-100% + 0.6em) 0;
    justify-items: end;
  }
  .pin.apart.there {
    translate: -0.6em 0;
    justify-items: start;
  }
  .pin b {
    font-size: 15px;
    color: var(--there);
  }
  .pin.away b {
    color: var(--away);
  }
  .scale-track {
    height: 6px;
    border-radius: 3px;
    background: linear-gradient(
      to right,
      color-mix(in srgb, var(--away) 55%, transparent),
      color-mix(in srgb, var(--there) 55%, transparent)
    );
  }
  .scale-track > span {
    top: 50%;
    border-radius: 50%;
    translate: -50% -50%;
  }
  .dot {
    width: 14px;
    height: 14px;
    background: var(--there);
    border: 2px solid var(--bg);
  }
  .dot.away {
    background: var(--away);
  }
  .learned {
    width: 12px;
    height: 12px;
    border: 1.5px dashed var(--ink);
  }
  .scale-ticks {
    height: 1.5em;
    border-top: 0;
  }
  .scale-ticks > span {
    top: 0;
    padding-top: 6px;
    font-size: 11px;
    color: var(--faint);
  }
  .scale-ticks > span::before {
    content: '';
    position: absolute;
    top: 0;
    left: 50%;
    width: 1px;
    height: 4px;
    background: var(--line);
  }
  .scale-ticks > span.major::before {
    height: 6px;
    background: var(--faint);
  }
  .floor {
    top: 0;
  }
  .floor {
    display: grid;
    justify-items: center;
    line-height: 1.2;
  }
  .floor::before {
    content: '▴';
    color: var(--faint);
  }
  .stay {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 8px 14px;
  }
  .stay label {
    min-width: 0;
    flex: 1 1 130px;
    max-width: 220px;
  }
  .stay-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    justify-content: space-between;
    gap: 12px 18px;
  }
  .stay-actions label {
    flex: 0 1 340px;
  }
  .save-bar {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 10px 0;
    background: var(--paper);
    font-size: 13px;
    color: var(--muted);
  }
  .save-bar.dirty {
    position: sticky;
    bottom: 0;
    z-index: 1;
  }
  .save-bar.dirty span::before {
    content: '';
    display: inline-block;
    width: 8px;
    height: 8px;
    margin-right: 8px;
    border-radius: 50%;
    background: var(--accent);
  }
  @media (max-width: 640px) {
    .group > summary {
      grid-template-columns: minmax(0, 1fr) auto;
    }
    .g-sum {
      grid-row: 2;
    }
    .group > summary::after {
      grid-row: 1 / 3;
      grid-column: 2;
    }
    .g-body {
      padding: 4px 12px 18px;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .scale span,
    .group > summary::after {
      transition: none;
    }
  }
  .errors {
    display: grid;
    grid-template-columns: 1fr auto auto;
    gap: 5px 16px;
    text-align: right;
    max-width: 360px;
    margin-top: 6px;
    color: var(--muted);
  }
  .errors strong {
    color: var(--ink);
  }
  .errors :nth-child(3n + 1) {
    text-align: left;
  }
  .model-info {
    flex: 1 1 270px;
  }
  .imports-list li {
    overflow-wrap: anywhere;
  }

  .energy-section {
    margin-top: 18px;
  }
  .toggle-row {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .inline-check {
    display: flex;
    flex-direction: row;
    align-items: center;
    gap: 10px;
    font-weight: 500;
  }
  .inline-check input {
    flex: none;
    min-height: 18px;
    width: 18px;
    height: 18px;
    margin: 0;
  }
  .energy-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(185px, 100%), 1fr));
    gap: 12px 18px;
    align-items: end;
  }
  .field-hint {
    font-size: 12px;
    color: var(--muted);
    margin: -4px 0 4px;
  }
  .glossary {
    font-size: 12px;
    color: var(--muted);
  }
  .glossary summary {
    color: var(--accent);
    cursor: pointer;
    min-height: 44px;
    display: flex;
    align-items: center;
  }
  .glossary p {
    margin: 0 0 8px;
  }
  .glossary dl {
    display: grid;
    grid-template-columns: minmax(0, 11rem) minmax(0, 1fr);
    gap: 6px 14px;
    margin: 0;
  }
  .glossary dt {
    color: var(--ink);
    font-weight: 600;
  }
  .glossary dd {
    margin: 0;
  }
  .glossary code,
  .glossary pre {
    font-family: ui-monospace, 'SFMono-Regular', Menlo, monospace;
    font-size: 11.5px;
    color: var(--ink);
  }
  .glossary code {
    white-space: nowrap;
  }
  .glossary pre {
    margin: 0 0 8px;
    padding: 8px 10px;
    overflow-x: auto;
    background: var(--raised);
    border: 1px solid var(--grid);
    border-radius: 6px;
  }
  .glossary .example-label {
    margin-top: 10px;
    color: var(--ink);
    font-weight: 600;
  }
  .req {
    font-weight: 400;
    color: var(--muted);
  }
  @media (max-width: 560px) {
    .glossary dl {
      grid-template-columns: 1fr;
      gap: 2px;
    }
    .glossary dd {
      margin-bottom: 6px;
    }
  }
  .energy-alert {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    color: var(--danger);
    background: color-mix(in srgb, var(--danger) 12%, transparent);
    border: 1px solid color-mix(in srgb, var(--danger) 35%, transparent);
    border-radius: 6px;
    padding: 9px 12px;
  }
  .import-row {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 12px;
  }
  .file-label {
    flex: 1;
    min-width: min(220px, 100%);
  }
  .preview-box {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 14px;
    border-radius: 6px;
    background: var(--raised);
    border: 1px solid var(--line);
  }
  .preview-head {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pill {
    display: inline-flex;
    align-items: center;
    padding: 2px 8px;
    border-radius: 4px;
    font-size: 12px;
    background: var(--bg);
    border: 1px solid var(--grid);
    color: var(--muted);
  }
  .pill.green {
    color: var(--green);
    border-color: color-mix(in srgb, var(--green) 45%, transparent);
  }
  .pill.danger {
    color: var(--danger);
    border-color: color-mix(in srgb, var(--danger) 45%, transparent);
  }
  .imports-list,
  .models-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .imports-list li,
  .model-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 14px;
    padding: 10px 12px;
    border-radius: 6px;
    background: var(--bg);
    border: 1px solid var(--grid);
    font-size: 13px;
  }
  .model-row.active {
    border-color: color-mix(in srgb, var(--green) 45%, transparent);
  }
  .model-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
  }
  .model-info {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .model-title {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .model-params {
    font-size: 12px;
    color: var(--muted);
  }
  .eval-panel > summary {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 12px;
    min-height: 44px;
    cursor: pointer;
    list-style: none;
  }
  .eval-panel > summary::-webkit-details-marker {
    display: none;
  }
  .eval-panel > summary::after {
    content: '▸';
    order: -1;
    color: var(--accent);
    transition: transform 0.15s;
  }
  .eval-panel[open] > summary::after {
    transform: rotate(90deg);
  }
  .eval-panel[open] {
    padding-bottom: 14px;
  }
  .fold-body {
    display: flex;
    flex-direction: column;
    gap: 12px;
    margin-top: 10px;
  }
  .eval-panel {
    display: block;
    padding: 6px 14px;
    border-radius: 6px;
    background: var(--bg);
    border: 1px solid var(--grid);
  }
  .eval-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .eval-head h4 {
    margin: 0;
    font-size: 14px;
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .tau-summary {
    font-size: 12px;
    color: var(--muted);
  }
  .eval-charts {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
  }
  .eval-charts figure {
    margin: 0;
    min-width: 0;
  }
  .eval-charts figcaption {
    font-size: 12px;
    color: var(--muted);
    margin-bottom: 6px;
  }
  .eval-svg {
    width: 100%;
    height: auto;
    display: block;
    background: var(--paper);
    border: 1px solid var(--grid);
    border-radius: 5px;
  }
  .table-wrap {
    overflow-x: auto;
    max-width: 100%;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 12px;
    margin-top: 6px;
  }
  th,
  td {
    text-align: left;
    padding: 6px 8px;
    border-bottom: 1px solid var(--grid);
    white-space: nowrap;
  }
  th {
    color: var(--muted);
    font-weight: 560;
  }
  @media (max-width: 720px) {
    thead {
      display: none;
    }
    tr {
      display: grid;
      padding: 8px 0;
      border-top: 1px solid var(--grid);
    }
    td {
      display: flex;
      justify-content: space-between;
      border: 0;
      padding: 2px 0;
    }
    td:first-child {
      font-weight: 600;
      color: var(--ink);
    }
    td[data-label]::before {
      content: attr(data-label);
      color: var(--muted);
    }
    .eval-charts {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
