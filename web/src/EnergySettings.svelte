<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { onMount } from 'svelte'
  import { Upload, CheckCircle2, Sliders, Save, AlertTriangle, Activity } from '@lucide/svelte'
  import { api, type Schema } from './data'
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

  // Model fit candidate state
  let fitResult = $state<Schema['ModelFitResult'] | null>(null)

  let activeModel = $derived(data?.models.find((m) => m.active) ?? null)
  let displayedReport = $derived(fitResult?.ok ? fitResult : (data?.activeReport ?? null))
  let flaggedPoints = $derived((displayedReport?.dailyPoints ?? []).filter((p) => p.flagged))

  async function loadEnergy() {
    const res = await api<Schema['AdminEnergy']>('/api/admin/energy')
    data = res
    cfg = { ...res.config }
  }

  onMount(() => {
    if (overview.csrf) {
      void loadEnergy().catch((e) => onError((e as Error).message))
    }
  })

  async function runWork(fn: () => Promise<void>) {
    onError('')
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
    const res = await fetch(url, {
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
    await Promise.all([loadEnergy(), refresh()])
    onNotice('Thermal model activated')
  }

  function formatModelSummary(m: Schema['EnergyModelSummary']): string {
    const parts = [
      `Base ${m.baseKW.toFixed(2)} kW`,
      `UA ${m.uaKWPerK.toFixed(3)} kW/K (${(m.uaKWPerK * 24).toFixed(2)} kWh/d/K)`,
    ]
    if (m.kneeC != null && m.uaColdKWPerK != null) {
      parts.push(`Cold <${m.kneeC}°C: ${m.uaColdKWPerK.toFixed(3)} kW/K`)
    }
    if (m.capacityKWhPerK != null && m.tauHours != null) {
      parts.push(`C ${m.capacityKWhPerK.toFixed(1)} kWh/K (τ ${m.tauHours.toFixed(1)} h)`)
    }
    if (m.lagHours > 0) parts.push(`Lag ${m.lagHours} h`)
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
      <div>
        <h2 id="energy-heading">Energy &amp; heating model</h2>
        <p>
          Spot prices, tariff breakdown, virtual burn rate, timing advice, and meter-calibrated thermal
          modelling. Assign one outdoor and at least one indoor sensor above.
        </p>
      </div>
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
          Show on public Overview (uncheck for signed-in admins only)
        </label>
      </div>

      <div class="energy-grid">
        <label>
          Price feed
          <select bind:value={cfg.price_source}>
            <option value="elering">Elering (primary, porssisahko fallback)</option>
            <option value="porssisahko">porssisahko.net (primary, Elering fallback)</option>
          </select>
        </label>
        <label>
          Weather forecast
          <select bind:value={cfg.forecast_source}>
            <option value="">None (flat-temperature assumption)</option>
            <option value="fmi">FMI open data (Harmonie)</option>
          </select>
        </label>
        <label>
          Latitude
          <input
            type="number"
            step="0.0001"
            min="-90"
            max="90"
            placeholder="60.17"
            value={cfg.latitude ?? ''}
            oninput={(e) => (cfg!.latitude = optionalNum(e.currentTarget.value))}
          />
        </label>
        <label>
          Longitude
          <input
            type="number"
            step="0.0001"
            min="-180"
            max="180"
            placeholder="24.94"
            value={cfg.longitude ?? ''}
            oninput={(e) => (cfg!.longitude = optionalNum(e.currentTarget.value))}
          />
        </label>
      </div>

      <h3>All-in tariff (VAT-inclusive, c/kWh)</h3>
      <div class="energy-grid">
        <label>
          VAT (%)
          <input type="number" step="0.1" min="0" max="50" required bind:value={cfg.vat_percent} />
        </label>
        <label>
          Retailer margin (c/kWh)
          <input type="number" step="0.01" min="0" required bind:value={cfg.margin_c} />
        </label>
        <label>
          Transfer day 07–22 (c/kWh)
          <input type="number" step="0.01" min="0" required bind:value={cfg.transfer_day_c} />
        </label>
        <label>
          Transfer night 22–07 (optional)
          <input
            type="number"
            step="0.01"
            min="0"
            placeholder="Same as day"
            value={cfg.transfer_night_c ?? ''}
            oninput={(e) => (cfg!.transfer_night_c = optionalNum(e.currentTarget.value))}
          />
        </label>
        <label>
          Electricity tax (c/kWh)
          <input type="number" step="0.0001" min="0" required bind:value={cfg.tax_c} />
        </label>
      </div>

      <h3>Coasting floors &amp; capacity</h3>
      <div class="energy-grid">
        <label>
          Comfort floor (°C)
          <input type="number" step="0.5" min="-20" max="40" required bind:value={cfg.comfort_floor} />
        </label>
        <label>
          Frost floor (°C)
          <input type="number" step="0.5" min="-20" max="40" required bind:value={cfg.frost_floor} />
        </label>
        <label>
          Max heating power kW (optional)
          <input
            type="number"
            step="0.5"
            min="0.1"
            placeholder="No cap"
            value={cfg.max_heat_kw ?? ''}
            oninput={(e) => (cfg!.max_heat_kw = optionalNum(e.currentTarget.value))}
          />
        </label>
      </div>

      <div class="row">
        <button type="submit" class="primary" disabled={busy}>
          <Save size={16} />Save energy settings
        </button>
      </div>
    </form>

    <div class="diagnostics">
      <span>
        Stored spot prices
        <b>{data.priceStats.count.toLocaleString()}</b>
      </span>
      <span>
        Price coverage
        <b>
          {data.priceStats.count
            ? `${helsinkiDate(data.priceStats.first)} – ${helsinkiDate(data.priceStats.last)}`
            : 'None'}
        </b>
      </span>
      <span>
        Forecast issued
        <b>{data.forecastIssued ? new Date(data.forecastIssued * 1000).toLocaleTimeString() : 'None'}</b>
      </span>
      <span>
        Meter hours
        <b>{data.meterStats.count.toLocaleString()}</b>
      </span>
    </div>

    <div class="sub-block">
      <h3>Meter data import (CSV / XLSX)</h3>
      <p>
        Upload Fingrid Datahub CSV, generic CSV, or XLSX meter exports (up to 5 MiB). Preview totals,
        resolution, gaps, and overlaps before committing.
      </p>
      <div class="import-row">
        <label class="file-label">
          Meter file (.csv or .xlsx)
          <input
            type="file"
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
              Total<b>{preview.totalKWh.toLocaleString(undefined, { maximumFractionDigits: 1 })} kWh</b>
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
            <b>{data.meterStats.totalKWh.toLocaleString(undefined, { maximumFractionDigits: 1 })} kWh</b>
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
                {imp.rows.toLocaleString()} rows · {new Date(imp.first * 1000).toLocaleDateString()} – {new Date(
                  imp.last * 1000,
                ).toLocaleDateString()}
              </span>
            </li>
          {/each}
        </ul>
      {/if}
    </div>

    <div class="sub-block">
      <div class="model-head">
        <div>
          <h3>Thermal building model</h3>
          <p>
            Calibration fits base load, heat loss (UA), thermal lag, optional cold knee, and thermal
            capacity (C) on daily joined meter and sensor data. Models are never switched automatically.
          </p>
        </div>
        <button
          type="button"
          class="secondary"
          disabled={busy || data.meterStats.count === 0}
          onclick={() => runWork(runFit)}
        >
          <Sliders size={16} />Fit model
        </button>
      </div>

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
                  {#if m.r2 != null}<span class="pill">R² {m.r2.toFixed(3)}</span>{/if}
                  {#if m.cvRMSE != null}
                    <span class="pill" class:green={m.cvRMSE < 15}>
                      CV(RMSE) {m.cvRMSE.toFixed(1)}%
                    </span>
                  {/if}
                  {#if m.residualSDKWhDay != null}
                    <span class="pill">±{(1.96 * m.residualSDKWhDay).toFixed(0)} kWh/d</span>
                  {/if}
                </div>
                <p class="model-params">{formatModelSummary(m)}</p>
              </div>
              {#if !m.active}
                <button
                  type="button"
                  class="primary"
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
        <div class="eval-panel">
          <div class="eval-head">
            <h4>
              <Activity size={15} />
              {fitResult?.ok && fitResult.candidate?.id !== activeModel?.id
                ? `Candidate #${displayedReport.candidate.id} evaluation`
                : 'Active model residuals & fit'}
            </h4>
            {#if displayedReport.tauCheck}
              <span class="tau-summary">
                {#if displayedReport.tauCheck.empiricalTauHours != null}
                  Cool-down check: τ ≈ {displayedReport.tauCheck.empiricalTauHours.toFixed(1)} h ({displayedReport
                    .tauCheck.episodes}
                  {displayedReport.tauCheck.episodes === 1 ? 'episode' : 'episodes'})
                {:else}
                  Cool-down check: no 3h+ steady episodes
                {/if}
              </span>
            {/if}
          </div>
          {#if displayedReport.tauCheck?.warning}
            <div class="energy-alert">
              <AlertTriangle size={15} />
              <span>{displayedReport.tauCheck.warning}</span>
            </div>
          {/if}

          <div class="eval-charts">
            <figure>
              <figcaption>Actual vs predicted daily kWh (dashed = holdout)</figcaption>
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
              <figcaption>Daily residuals (actual − predicted kWh, red = |z| &gt; 3)</figcaption>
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
            <div class="outliers">
              <h4>Flagged residual days (|z| &gt; 3)</h4>
              <div class="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>Date</th>
                      <th>Actual</th>
                      <th>Predicted</th>
                      <th>Residual</th>
                      <th>z</th>
                    </tr>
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
            </div>
          {/if}
        </div>
      {/if}
    </div>
  </section>
{/if}

<style>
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
  .sub-block {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding-top: 16px;
    border-top: 1px solid var(--grid);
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
  .eval-panel {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 14px;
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
  .eval-head h4,
  .outliers h4 {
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
    .eval-charts {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
