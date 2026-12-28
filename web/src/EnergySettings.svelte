<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte'
  import { AlertTriangle, Plus, Trash2 } from '@lucide/svelte'
  import { api, dashboardFetch, localDate, type Schema } from './data'

  let {
    overview,
    gatewayId = null,
    dirty = $bindable(false),
    scrollToTariff = $bindable(false),
    refresh,
    onNotice,
    onError,
  }: {
    overview: Schema['Overview']
    gatewayId?: number | null
    dirty?: boolean
    scrollToTariff?: boolean
    refresh: () => Promise<void>
    onNotice: (msg: string) => void
    onError: (msg: string) => void
  } = $props()

  type Config = Schema['EnergyConfig']

  // Settings remounts this component per site. Only pairing the first gateway gives an instance its ID later.
  let pinnedGateway: number | null = null
  const currentGateway = () => (pinnedGateway ??= gatewayId)
  let destroyed = false
  let previewRequest: AbortController | undefined
  onDestroy(() => {
    destroyed = true
    previewRequest?.abort()
  })

  let data = $state<Schema['AdminEnergy'] | null>(null)
  let cfg = $state<Config | null>(null)
  let pending = $state(0)
  let busy = $derived(pending > 0)

  // Meter import state
  let selectedFile = $state<File | null>(null)
  let preview = $state<Schema['MeterImportResult'] | null>(null)
  let fileInput = $state<HTMLInputElement | null>(null)

  // Model fit candidate state
  let fitResult = $state<Schema['ModelFitResult'] | null>(null)

  let tips = $state<Schema['EnergyTips'] | null>(null)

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
  $effect(() => {
    dirty = !!cfg && JSON.stringify(cfg) !== savedCfg
  })

  function gwUrl(path: string, extra?: Record<string, string>) {
    const qs = new URLSearchParams(extra)
    const gateway = currentGateway()
    if (gateway != null) qs.set('gateway', String(gateway))
    const q = qs.toString()
    return q ? `${path}?${q}` : path
  }

  const fmtC = (c: number | null) => (c == null ? '—' : `${Number(c).toFixed(1)} °C`)
  const perDegree = (kwh: number) =>
    `1 °C lower saves ${
      tips?.yearPrice != null
        ? '€' + Math.round((kwh * tips.yearPrice) / 100).toLocaleString()
        : (Math.round(kwh / 10) * 10).toLocaleString() + ' kWh'
    } a year`
  function modelText(m: Schema['EnergyModelSummary']) {
    if (m.kind === 'seed') return 'Not fitted to your home'
    const miss = m.forecastWeekly ?? m.weeklyCVRMSE
    return `${m.days} days${miss == null ? '' : ` · CV(RMSE) ${miss.toFixed(1)}% weekly`}`
  }

  let displayedReport = $derived(fitResult?.ok ? fitResult : (data?.activeReport ?? null))
  let flaggedPoints = $derived((displayedReport?.dailyPoints ?? []).filter((p) => p.flagged))

  async function fetchAdmin() {
    try {
      const res = await api<Schema['AdminEnergy']>(gwUrl('/api/admin/energy'))
      return destroyed ? null : res
    } catch (e) {
      if (destroyed) return null
      throw e
    }
  }

  let loadSeq = 0
  function keepEdits(saved: Config, next: Config): Config {
    const edits = Object.entries(cfg!).filter(
      ([key, value]) => JSON.stringify(value) !== JSON.stringify(saved[key as keyof Config]),
    )
    return { ...next, ...Object.fromEntries(edits) }
  }
  async function loadEnergy(preserveDraft = false) {
    if (destroyed) return
    const seq = ++loadSeq
    const [res, snap] = await Promise.all([
      fetchAdmin(),
      api<Schema['EnergySnapshot']>(gwUrl('/api/energy')).catch(() => null),
    ])
    if (!res || destroyed || seq !== loadSeq) return
    const next = structuredClone(res.config)
    const m = res.models.find((m) => m.active)
    if (!next.manual_targets && m?.learnedHigh != null && m.learnedLow != null) {
      next.occupied_temp_c = m.learnedHigh
      next.unoccupied_temp_c = m.learnedLow
    }
    data = res
    tips = snap?.tips ?? null
    const saved = JSON.stringify(next)
    cfg = preserveDraft && cfg ? keepEdits(JSON.parse(savedCfg), next) : next
    savedCfg = saved
  }

  export function discard() {
    if (savedCfg) {
      cfg = JSON.parse(savedCfg) as Config
    }
    dirty = false
  }

  const nameOf = (s: Schema['EnergySensor']) => (s.name || s.mac) + (s.hidden ? ' (hidden)' : '')
  const picked = (kind: string, exclude: (mac: string) => boolean = () => false) =>
    (data?.sensors ?? [])
      .filter((s) => !s.hidden && s.pick === kind && !exclude(s.mac))
      .map((s) => s.name || s.mac)
      .join(', ')
  let fmi = $derived(cfg?.forecast_source === 'fmi')
  let autoOutdoor = $derived(
    picked('outdoor', (mac) => Boolean(cfg?.indoor_sensors?.includes(mac))) || (fmi ? 'FMI' : ''),
  )
  let autoIndoor = $derived(picked('indoor', (mac) => mac === cfg?.outdoor_sensor))
  let unsure = $derived(
    cfg && (cfg.outdoor_sensor == null || cfg.indoor_sensors == null)
      ? data!.sensors.filter((s) => !s.hidden && !s.pick).map((s) => s.name || s.mac)
      : [],
  )
  function toggleIndoor(mac: string, on: boolean) {
    const rest = (cfg!.indoor_sensors ?? []).filter((m) => m !== mac)
    cfg!.indoor_sensors = (on ? [...rest, mac] : rest).sort()
  }

  // Names, automatic picks and forgotten sensors change from the Sensors tab, the price source from any site.
  export async function refreshSensors() {
    if (!data) return
    const res = await fetchAdmin()
    if (!res) return
    const known = new Set(res.sensors.map((s) => s.mac))
    data.sensors = res.sensors
    data.sensorsChanged = res.sensorsChanged
    data.config.outdoor_sensor = res.config.outdoor_sensor
    data.config.indoor_sensors = res.config.indoor_sensors
    data.config.price_source = res.config.price_source
    data.config.fixed_price_c = res.config.fixed_price_c
    if (cfg) {
      if (cfg.outdoor_sensor && !known.has(cfg.outdoor_sensor)) {
        cfg.outdoor_sensor = res.config.outdoor_sensor
      }
      if (cfg.indoor_sensors?.some((mac) => !known.has(mac))) {
        const remaining = cfg.indoor_sensors.filter((mac) => known.has(mac))
        cfg.indoor_sensors = remaining.length ? remaining : res.config.indoor_sensors
      }
    }
    if (savedCfg) {
      const saved = JSON.parse(savedCfg) as Config
      if (cfg?.price_source === saved.price_source) {
        cfg.price_source = res.config.price_source
        if (cfg.fixed_price_c === saved.fixed_price_c) cfg.fixed_price_c = res.config.fixed_price_c
      }
      saved.price_source = res.config.price_source
      saved.fixed_price_c = res.config.fixed_price_c
      saved.outdoor_sensor = res.config.outdoor_sensor
      saved.indoor_sensors = res.config.indoor_sensors
      savedCfg = JSON.stringify(saved)
    }
  }

  onMount(async () => {
    try {
      await loadEnergy()
    } catch (e) {
      onError((e as Error).message)
      return
    }
    if (destroyed || !scrollToTariff) return
    scrollToTariff = false
    await tick()
    document.getElementById('tariff')?.scrollIntoView({ block: 'center' })
  })

  // The work returns the notice to show when it succeeds.
  async function runWork(fn: () => Promise<string | undefined>) {
    onError('')
    onNotice('')
    pending++
    try {
      const notice = await fn()
      if (notice && !destroyed) onNotice(notice)
    } catch (e) {
      if (!destroyed) onError((e as Error).message)
    } finally {
      pending--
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
    const payload: Record<string, unknown> = { ...data.config, ...targets }
    delete payload.price_source
    await api(gwUrl('/api/admin/energy'), payload, overview.csrf)
    if (destroyed) return
    Object.assign(cfg, targets)
    Object.assign(data.config, targets)
    savedCfg = JSON.stringify({ ...JSON.parse(savedCfg), ...targets })
    await refresh()
    return 'Temperatures updated'
  }

  export async function saveConfig() {
    if (!cfg) return
    const saved = JSON.parse(savedCfg) as Config
    const payload: Record<string, unknown> = {
      ...cfg,
      latitude: optionalNum(cfg.latitude),
      longitude: optionalNum(cfg.longitude),
      transfer_night_c: optionalNum(cfg.transfer_night_c),
      max_heat_kw: optionalNum(cfg.max_heat_kw),
    }
    if (cfg.price_source === 'fixed') {
      if (cfg.price_source !== saved.price_source) payload.price_source = 'fixed'
      else delete payload.price_source
      if (cfg.price_source !== saved.price_source || cfg.fixed_price_c !== saved.fixed_price_c)
        payload.fixed_price_c = optionalNum(cfg.fixed_price_c)
      else delete payload.fixed_price_c
    } else {
      // Spot feeds are shared by area; an unchanged source must not undo a change made elsewhere.
      if (cfg.price_source === saved.price_source) delete payload.price_source
      else payload.price_source = cfg.price_source
      delete payload.fixed_price_c
    }
    await api(gwUrl('/api/admin/energy'), payload, overview.csrf)
    await loadEnergy()
  }

  async function uploadMeter(file: File, dryRun: boolean, signal?: AbortSignal) {
    const form = new FormData()
    form.append('file', file)
    const url = gwUrl('/api/admin/energy/import', dryRun ? { dry_run: '1' } : undefined)
    const res = await dashboardFetch(url, {
      method: 'POST',
      headers: { 'X-CSRF-Token': overview.csrf },
      body: form,
      signal,
    })
    if (!res.ok) {
      const err = await res.json().catch(() => ({}))
      throw new Error(err.message || 'Import failed')
    }
    return (await res.json()) as Schema['MeterImportResult']
  }

  async function previewMeter() {
    previewRequest?.abort()
    preview = null
    if (!selectedFile) return
    const { signal } = (previewRequest = new AbortController())
    try {
      const result = await uploadMeter(selectedFile, true, signal)
      if (!signal.aborted) preview = result
    } catch (e) {
      if (!signal.aborted) throw e
    }
    return undefined
  }

  async function importMeter() {
    const file = selectedFile
    if (!file) return
    const result = await uploadMeter(file, false)
    if (destroyed) return
    if (selectedFile === file) {
      preview = null
      selectedFile = null
      if (fileInput) fileInput.value = ''
    }
    await Promise.all([loadEnergy(true), refresh()])
    return `Imported ${Math.round(result.totalKWh).toLocaleString()} kWh`
  }

  async function runFit() {
    const res = await api<Schema['ModelFitResult']>(gwUrl('/api/admin/energy/fit'), {}, overview.csrf)
    if (destroyed) return
    fitResult = res
    await loadEnergy(true)
    return res.ok ? 'Model fitted. Select Use to switch to it.' : res.message
  }

  async function activateModel(id: number) {
    await api(gwUrl('/api/admin/energy/activate'), { id }, overview.csrf)
    if (destroyed) return
    fitResult = null
    await Promise.all([loadEnergy(true), refresh()])
    return 'Model in use'
  }

  function modelFacts(m: Schema['EnergyModelSummary']) {
    const facts: [string, string][] = [
      ['Base load', `${m.baseKW.toFixed(2)} kW`],
      ['Heat loss, UA', `${(m.uaKWPerK * 1000).toFixed(0)} W/K`],
    ]
    if (m.kneeC != null && m.uaColdKWPerK != null)
      facts.push([`UA below ${m.kneeC} °C`, `${(m.uaColdKWPerK * 1000).toFixed(0)} W/K`])
    if (m.capacityKWhPerK != null)
      facts.push(['Heat capacity, C', `${m.capacityKWhPerK.toFixed(1)} kWh/K`])
    if (m.tauHours != null) facts.push(['Time constant, τ', `${m.tauHours.toFixed(0)} h`])
    const measured = displayedReport?.tauCheck?.empiricalTauHours
    if (measured != null) facts.push(['τ from cool-downs', `${measured.toFixed(0)} h`])
    if (m.lagHours > 0) facts.push(['Outdoor lag', `${m.lagHours} h`])
    if (m.solarGainKWPerKWM2 > 0) facts.push(['Solar aperture', `${m.solarGainKWPerKWM2.toFixed(2)} m²`])
    if (m.occKW > 0) facts.push(['Occupancy load', `${m.occKW.toFixed(2)} kW`])
    return facts
  }

  // Errors on the held-out test days, daily and weekly.
  function modelErrors(m: Schema['EnergyModelSummary']) {
    const pct = (v: number | null | undefined, sign = '') =>
      v == null ? '—' : `${sign}${v.toFixed(1)}%`
    return [
      ['CV(RMSE), forecast', pct(m.forecastDaily), pct(m.forecastWeekly)],
      ['CV(RMSE), measured temps', pct(m.cvRMSE), pct(m.weeklyCVRMSE)],
      ['80% forecast error', pct(m.dailyBandPct, '±'), pct(m.weeklyBandPct, '±')],
    ].filter(([, day, week]) => day !== '—' || week !== '—')
  }

  function fitFacts(m: Schema['EnergyModelSummary']) {
    const facts: [string, string][] = []
    if (m.r2 != null) facts.push(['R²', m.r2.toFixed(2)])
    if (m.residualSDKWhDay != null)
      facts.push(['Residual SD, σ', `${m.residualSDKWhDay.toFixed(1)} kWh/d`])
    return facts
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
  {#each [data.priceFeedError, data.forecastError, data.observationError].filter(Boolean) as message}
    <div class="energy-alert" role="alert">
      <AlertTriangle size={15} />
      <span>{message}</span>
    </div>
  {/each}

  <section class="panel settings">
    <div class="fields">
      <label>
        Show energy on Overview<input type="checkbox" bind:checked={cfg.enabled} />
      </label>
      <label>
        Visible without signing in<input type="checkbox" bind:checked={cfg.public_visible} />
      </label>
    </div>
  </section>

  <section class="panel settings" data-group="sensors">
    <h2>Sensors</h2>
    <div class="fields">
      <label>
        Outdoor
        <select
          aria-label="Outdoor sensor"
          value={cfg.outdoor_sensor ?? 'auto'}
          onchange={(e) => {
            const v = e.currentTarget.value
            cfg!.outdoor_sensor = v === 'auto' ? null : v
            if (cfg!.indoor_sensors) toggleIndoor(v, false)
          }}
        >
          <option value="auto">Automatic{autoOutdoor ? ` (${autoOutdoor})` : ''}</option>
          <option value="">{fmi ? 'FMI' : 'None'}</option>
          {#each data.sensors as s (s.mac)}<option value={s.mac}>{nameOf(s)}</option>{/each}
        </select>
      </label>
      <label>
        Indoor
        <select
          aria-label="Indoor sensors"
          value={cfg.indoor_sensors ? 'choose' : 'auto'}
          onchange={(e) =>
            (cfg!.indoor_sensors =
              e.currentTarget.value === 'auto'
                ? null
                : data!.sensors
                    .filter((s) => s.pick === 'indoor' && s.mac !== cfg!.outdoor_sensor)
                    .map((s) => s.mac)
                    .sort())}
        >
          <option value="auto">Automatic{autoIndoor ? ` (${autoIndoor})` : ''}</option>
          <option value="choose">Choose…</option>
        </select>
      </label>
      {#if cfg.indoor_sensors}
        {#each data.sensors.filter((s) => s.mac !== cfg!.outdoor_sensor) as s (s.mac)}
          <label class="choice">
            {nameOf(s)}
            <input
              type="checkbox"
              checked={cfg.indoor_sensors.includes(s.mac)}
              onchange={(e) => toggleIndoor(s.mac, e.currentTarget.checked)}
            />
          </label>
        {/each}
      {/if}
    </div>
    {#if (cfg.outdoor_sensor == null && !autoOutdoor) || (cfg.indoor_sensors == null && !autoIndoor)}
      <p class="late">
        Couldn’t tell which sensors to use. Choose them here or give them clearer names.
      </p>
    {:else if unsure.length}
      <p>Not used, unclear: {unsure.join(', ')}</p>
    {/if}
  </section>

  <section class="panel settings" data-group="temperatures">
    <h2>Heating</h2>
    <div class="fields">
      <label>
        <span>
          When home (°C){#if tips?.homeKWh != null}<small>{perDegree(tips.homeKWh)}</small>{/if}
        </span>
        <input
          type="number"
          step="0.1"
          min="-10"
          max="40"
          required
          oninput={() => (cfg!.manual_targets = true)}
          bind:value={cfg.occupied_temp_c}
        />
      </label>
      <label>
        <span>
          When away (°C){#if tips?.awayKWh != null}<small>{perDegree(tips.awayKWh)}</small>{/if}
        </span>
        <input
          type="number"
          step="0.1"
          min="-10"
          max="40"
          required
          oninput={() => (cfg!.manual_targets = true)}
          bind:value={cfg.unoccupied_temp_c}
        />
      </label>
      {#if suggestion?.learnedHigh != null && suggestion?.learnedLow != null && (cfg.manual_targets || suggestion.id !== activeModel?.id)}
        <div class="suggestion">
          <span>
            Measured: {fmtC(suggestion.learnedHigh)} home, {fmtC(suggestion.learnedLow)} away
          </span>
          <button type="button" class="link" disabled={busy} onclick={() => runWork(applySuggestion)}>
            Use these
          </button>
        </div>
      {/if}
      <label>
        <span>Comfort minimum (°C)<small>Lowest indoor temperature while heating is paused</small></span>
        <input type="number" step="0.5" min="-20" max="40" required bind:value={cfg.comfort_floor} />
      </label>
      <label>
        <span>Absolute minimum (°C)<small>Protects pipes. Advice never goes below it.</small></span>
        <input type="number" step="0.5" min="-20" max="40" required bind:value={cfg.frost_floor} />
      </label>
      <label>
        <span>Heater power (kW)<small>The most your heaters can deliver</small></span>
        <input
          type="number"
          step="any"
          min="0.1"
          placeholder="Unknown"
          value={cfg.max_heat_kw ?? ''}
          oninput={(e) => (cfg!.max_heat_kw = optionalNum(e.currentTarget.value))}
        />
      </label>
    </div>
  </section>

  <section class="panel settings" data-group="stays">
    <h2>Stays</h2>
    <div class="fields">
      <label>
        Other days
        <select bind:value={cfg.forecast_occupancy}>
          <option value="auto">Follow the indoor sensor</option>
          <option value="occupied">Always home</option>
          <option value="unoccupied">Always away</option>
        </select>
      </label>
    </div>
    {#each cfg.planned_stays as stay, i}
      <div class="stay">
        <input aria-label="First day" type="date" required bind:value={stay.start} />
        <span>to</span>
        <input aria-label="Last day" type="date" required min={stay.start} bind:value={stay.end} />
        <button
          type="button"
          class="icon"
          aria-label={'Remove stay ' + (i + 1)}
          onclick={() => cfg!.planned_stays.splice(i, 1)}
        >
          <Trash2 size={17} />
        </button>
      </div>
    {/each}
    <button
      type="button"
      class="secondary"
      onclick={() => cfg!.planned_stays.push({ start: '', end: '' })}
    >
      <Plus size={16} />Add stay
    </button>
  </section>

  <section class="panel settings" data-group="price">
    <h2 id="tariff">Price</h2>
    <p>c/kWh, VAT included</p>
    <div class="fields">
      <label>
        Price source
        <select bind:value={cfg.price_source}>
          <option value="elering">Elering</option>
          <option value="porssisahko">porssisahko.net</option>
          <option value="fixed">Fixed price (this site)</option>
        </select>
      </label>
      {#if cfg.price_source === 'fixed'}
        <label>
          Fixed price
          <input
            type="number"
            step="any"
            min="0"
            max="1000"
            required
            value={cfg.fixed_price_c ?? ''}
            oninput={(e) => (cfg!.fixed_price_c = optionalNum(e.currentTarget.value))}
          />
        </label>
      {:else}
        <label>
          Margin<input type="number" step="any" min="0" required bind:value={cfg.margin_c} />
        </label>
        <label>
          Transfer 07–22<input
            type="number"
            step="any"
            min="0"
            required
            bind:value={cfg.transfer_day_c}
          />
        </label>
        <label>
          Transfer 22–07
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
          Electricity tax<input type="number" step="any" min="0" required bind:value={cfg.tax_c} />
        </label>
        <label>
          VAT (%)<input
            type="number"
            step="0.1"
            min="0"
            max="50"
            required
            bind:value={cfg.vat_percent}
          />
        </label>
      {/if}
    </div>
  </section>

  <section class="panel settings" data-group="weather">
    <h2>Weather</h2>
    <div class="fields">
      <label>
        <span>
          Forecast{#if cfg.forecast_source === 'fmi'}<small>Sends your coordinates to FMI</small>{/if}
        </span>
        <select bind:value={cfg.forecast_source}>
          <option value="">Off</option>
          <option value="fmi">FMI</option>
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
          FMI station ID
          <input
            type="number"
            step="1"
            min="1"
            placeholder={data.resolvedStation ? `Nearest (${data.resolvedStation})` : 'Nearest'}
            value={cfg.station_id ?? ''}
            oninput={(e) => (cfg!.station_id = optionalNum(e.currentTarget.value))}
          />
        </label>
      {/if}
    </div>
  </section>

  <section class="panel settings" data-group="meter">
    <h2>Meter data</h2>
    <p>CSV or XLSX, one row per hour or 15 minutes. The spot price is optional.</p>
    <pre aria-label="Example meter file">Alkuaika;Kulutus (kWh);Spot (c/kWh)
5.1.2026 0:00;3,21;12,5
5.1.2026 1:00;2,94;8,0</pre>
    <div class="line">
      <input
        type="file"
        aria-label="Meter file"
        bind:this={fileInput}
        accept=".csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
        onchange={(e) => {
          selectedFile = e.currentTarget.files?.[0] ?? null
          void runWork(previewMeter)
        }}
      />
      {#if preview}
        <button
          type="button"
          class="primary"
          disabled={busy || preview.duplicateFile}
          onclick={() => runWork(importMeter)}
        >
          Import
        </button>
      {/if}
    </div>
    {#if preview}
      <div class="facts preview-box">
        <span>
          Period<b>
            {new Date(preview.first * 1000).toLocaleDateString()} – {new Date(
              preview.last * 1000,
            ).toLocaleDateString()}
          </b>
        </span>
        <span>Total<b>{Math.round(preview.totalKWh).toLocaleString()} kWh</b></span>
        <span>Rows<b>{preview.rows.toLocaleString()}</b></span>
        <span>Gaps<b>{preview.gaps}</b></span>
        {#if preview.overlaps}<span>Overlaps<b>{preview.overlaps}</b></span>{/if}
        {#if preview.skippedBlank}<span>Blank<b>{preview.skippedBlank}</b></span>{/if}
      </div>
      {#if preview.duplicateFile}<p class="late">Already imported</p>{/if}
    {/if}
    {#if data.imports.length}
      <ul class="rows">
        {#each data.imports as imp (imp.id)}
          <li>
            <strong>{imp.filename}</strong>
            <span>
              {new Date(imp.first * 1000).toLocaleDateString()} – {new Date(
                imp.last * 1000,
              ).toLocaleDateString()}
            </span>
          </li>
        {/each}
      </ul>
      <div class="facts">
        <span>Total<b>{Math.round(data.meterStats.totalKWh).toLocaleString()} kWh</b></span>
        {#if cfg.price_source !== 'fixed'}
          {#if data.meterStats.weightedSpotC != null}
            <span>Your spot price<b>{data.meterStats.weightedSpotC.toFixed(1)} c/kWh</b></span>
          {/if}
          {#if data.meterStats.marketAvgSpotC != null}
            <span>Average spot price<b>{data.meterStats.marketAvgSpotC.toFixed(1)} c/kWh</b></span>
          {/if}
        {/if}
        {#if data.meterStats.kwhPerHDD != null}
          <span title="Per heating degree day">
            Per degree day<b>{data.meterStats.kwhPerHDD.toFixed(2)} kWh</b>
          </span>
        {/if}
      </div>
    {/if}
  </section>

  <section class="panel settings" data-group="model">
    <div class="line">
      <h2>Home model</h2>
      <button
        type="button"
        class="secondary"
        disabled={busy || data.meterStats.count === 0}
        onclick={() => runWork(runFit)}
      >
        Fit model
      </button>
    </div>
    <p>Learns your heating from meter data and temperatures</p>
    {#if data.sensorsChanged}<p class="late">The sensors have changed. Fit the model again.</p>{/if}
    {#if fitResult && !fitResult.ok}<p class="late" role="status">{fitResult.message}</p>{/if}
    {#if data.models.length}
      <ul class="rows">
        {#each data.models as m (m.id)}
          <li class="model-row">
            <strong>{m.kind === 'seed' ? 'Starting estimate' : localDate(m.created)}</strong>
            <span>{modelText(m)}</span>
            {#if m.active}<b>In use</b>{:else}
              <button
                type="button"
                class="link"
                disabled={busy}
                aria-label={'Use model ' + m.id}
                onclick={() => runWork(() => activateModel(m.id))}
              >
                Use
              </button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
    {#if displayedReport?.tauCheck?.warning}<p class="late">{displayedReport.tauCheck.warning}</p>{/if}
    {#if displayedReport?.candidate && scatterMeta}
      {@const errors = modelErrors(displayedReport.candidate)}
      <details class="eval-panel" open={!!fitResult?.ok}>
        <summary>Details</summary>
        <div class="facts">
          {#each modelFacts(displayedReport.candidate) as [name, value]}
            <span>{name}<b>{value}</b></span>
          {/each}
        </div>
        {#if errors.length}
          <h3>Error on test days</h3>
          <div class="table-wrap">
            <table>
              <thead><tr><th></th><th>Daily</th><th>Weekly</th></tr></thead>
              <tbody>
                {#each errors as [name, day, week]}
                  <tr><td>{name}</td><td>{day}</td><td>{week}</td></tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
        <h3>Fit on all days</h3>
        <div class="facts">
          {#each fitFacts(displayedReport.candidate) as [name, value]}
            <span>{name}<b>{value}</b></span>
          {/each}
        </div>
        <div class="eval-charts">
          <figure>
            <figcaption>Actual vs predicted, kWh/d</figcaption>
            <svg
              viewBox="0 0 280 180"
              class="eval-svg"
              role="img"
              aria-label="Actual versus predicted daily consumption"
            >
              <line x1="34" y1="154" x2="266" y2="154" stroke="var(--line)" />
              <line x1="34" y1="14" x2="34" y2="154" stroke="var(--line)" />
              <line x1="34" y1="154" x2="266" y2="14" stroke="var(--faint)" stroke-dasharray="4 4" />
              {#each scatterMeta.pts as pt}
                {@const cx = 34 + (pt.predictedKWh / scatterMeta.ceiling) * 232}
                {@const cy = 154 - (pt.actualKWh / scatterMeta.ceiling) * 140}
                <circle
                  {cx}
                  {cy}
                  r={pt.flagged ? 4 : 2.8}
                  fill={pt.flagged ? 'var(--danger)' : pt.holdout ? 'var(--accent)' : 'var(--s0)'}
                  opacity="0.88"
                >
                  <title>
                    {pt.date}: actual {pt.actualKWh.toFixed(1)} vs pred {pt.predictedKWh.toFixed(1)} kWh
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
            <figcaption>Residuals, kWh/d (dashed: ±3σ)</figcaption>
            <svg viewBox="0 0 280 180" class="eval-svg" role="img" aria-label="Daily model residuals">
              <line x1="34" y1="84" x2="266" y2="84" stroke="var(--line)" />
              <line x1="34" y1="14" x2="34" y2="154" stroke="var(--line)" />
              {#if displayedReport.candidate.residualSDKWhDay}
                {@const band =
                  ((3 * displayedReport.candidate.residualSDKWhDay) / scatterMeta.maxAbsRes) * 66}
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
                  stroke={pt.flagged ? 'var(--danger)' : pt.holdout ? 'var(--accent)' : 'var(--s3)'}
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
          <h3>Outliers, |z| &gt; 3</h3>
          <div class="table-wrap">
            <table>
              <thead>
                <tr><th>Date</th><th>Actual</th><th>Predicted</th><th>Residual</th><th>z</th></tr>
              </thead>
              <tbody>
                {#each flaggedPoints as pt (pt.date)}
                  <tr>
                    <td>{pt.date}</td>
                    <td>{pt.actualKWh.toFixed(1)} kWh</td>
                    <td>{pt.predictedKWh.toFixed(1)} kWh</td>
                    <td>{pt.residualKWh >= 0 ? '+' : ''}{pt.residualKWh.toFixed(1)} kWh</td>
                    <td>{pt.zScore.toFixed(1)}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </details>
    {/if}
  </section>
{/if}

<style>
  .settings {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
    justify-items: start;
  }
  .line {
    max-width: 100%;
  }
  input[type='file'] {
    width: 330px;
    max-width: 100%;
  }
  .fields,
  .rows,
  .eval-panel {
    width: 100%;
  }
  h2 {
    font-size: 16px;
  }
  h2 + p,
  .line + p {
    margin-top: -8px;
  }
  p {
    font-size: 13px;
  }
  pre {
    max-width: 100%;
    margin: 0;
    padding: 10px 12px;
    overflow-x: auto;
    background: var(--bg);
    border-radius: 6px;
    font:
      12px/1.6 ui-monospace,
      'SFMono-Regular',
      Menlo,
      monospace;
  }
  .late {
    color: var(--danger);
  }
  .suggestion,
  .line,
  .stay {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px 14px;
    font-size: 13px;
  }
  .suggestion {
    justify-content: space-between;
    padding: 0 0 12px;
    color: var(--muted);
  }
  .suggestion + label {
    border-top: 1px solid var(--grid);
  }
  .choice {
    padding-left: 16px;
  }
  .stay input {
    width: 160px;
  }
  .preview-box {
    padding: 12px 16px;
    background: var(--bg);
    border-radius: 6px;
  }
  .rows {
    max-width: 640px;
    list-style: none;
    margin: 0;
    padding: 0;
    font-size: 14px;
  }
  .rows li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 2px 16px;
    min-height: 42px;
    padding: 8px 0;
    border-top: 1px solid var(--grid);
    overflow-wrap: anywhere;
  }
  .rows .model-row {
    grid-template-columns: minmax(0, 1fr) minmax(0, 2fr) 3.6em;
  }
  .rows strong {
    font-weight: 540;
  }
  .rows span {
    color: var(--muted);
    font-size: 13px;
  }
  .rows b {
    color: var(--green);
    font-size: 13px;
    font-weight: 560;
    text-align: right;
  }
  .rows .link {
    min-height: 32px;
    justify-self: end;
  }
  .energy-alert {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    color: var(--danger);
    background: color-mix(in srgb, var(--danger) 12%, transparent);
    border-radius: 6px;
    padding: 9px 12px;
  }
  .eval-panel summary {
    width: fit-content;
    min-height: 40px;
    padding: 8px 0;
    color: var(--accent);
    font-size: 13px;
    cursor: pointer;
  }
  h3 {
    margin-top: 16px;
    font-size: 14px;
  }
  h3 + .facts {
    margin-top: 8px;
  }
  .eval-charts {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
    margin-top: 16px;
  }
  figure {
    margin: 0;
    min-width: 0;
  }
  figcaption {
    font-size: 12px;
    color: var(--muted);
    margin-bottom: 6px;
  }
  .eval-svg {
    width: 100%;
    height: auto;
    display: block;
    background: var(--bg);
    border-radius: 5px;
  }
  .table-wrap {
    overflow-x: auto;
  }
  table {
    width: 100%;
    max-width: 640px;
    border-collapse: collapse;
    font-size: 13px;
  }
  th,
  td {
    text-align: right;
    padding: 7px 0 7px 12px;
    border-bottom: 1px solid var(--grid);
    white-space: nowrap;
  }
  th {
    color: var(--muted);
    font-weight: 540;
  }
  th:first-child,
  td:first-child {
    text-align: left;
    padding-left: 0;
  }
  @media (max-width: 720px) {
    .eval-charts {
      grid-template-columns: minmax(0, 1fr);
    }
    .stay {
      width: 100%;
      flex-wrap: nowrap;
      gap: 6px;
    }
    .stay input {
      flex: 1;
      width: 0;
      padding-inline: 8px;
    }
    .rows .model-row {
      grid-template-columns: minmax(0, 1fr) auto;
    }
    .model-row span {
      grid-row: 2;
      grid-column: 1 / -1;
    }
    table {
      font-size: 12px;
    }
  }
</style>
