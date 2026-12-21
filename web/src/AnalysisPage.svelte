<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Sparkles, Eye, Trash2, Search, AlertTriangle, Check } from '@lucide/svelte'
  import {
    api,
    dashboardFetch,
    label,
    metricLabels,
    nowSeconds,
    palette,
    type Metric,
    type Schema,
    type Sensor,
  } from './data'
  import { dateInput, stamp } from './explore'
  import {
    analysisObjectives,
    browserTimezone,
    compareModes,
    formatDuration,
    generateRequestId,
    locationLabel,
    objectiveLabel,
    vizCatalog,
    windowOptions,
    type AnalyzeDraft,
    type ExploreDeepLink,
    type ObjectiveId,
    type VizType,
  } from './analysis'
  import AnalysisReport from './AnalysisReport.svelte'
  import VisualizationHost from './viz/VisualizationHost.svelte'

  let {
    overview,
    sensors,
    now,
    demo,
    draft = $bindable<AnalyzeDraft | null>(null),
    activeReport = $bindable<Schema['Insight'] | undefined>(undefined),
    activeReportExpired = $bindable(false),
    onViewExplore,
  }: {
    overview: Schema['Overview']
    sensors: Sensor[]
    now: number
    demo: boolean
    draft?: AnalyzeDraft | null
    activeReport?: Schema['Insight']
    activeReportExpired?: boolean
    onViewExplore: (target: ExploreDeepLink) => void
    onGoSettings?: () => void
  } = $props()

  const timezone = browserTimezone()
  let tab = $state<'report' | 'charts' | 'history' | 'compare'>('report')

  // Scope controls
  let windowKey = $state<'hour' | 'day' | 'week' | 'month' | 'custom'>('week')
  let customStart = $state(dateInput(nowSeconds() - 24 * 3600))
  let customEnd = $state(dateInput(nowSeconds()))
  let selectedSensors = $state<string[]>([])
  let selectedMetrics = $state<string[]>(['temperature', 'humidity', 'pressure', 'dewPoint'])
  let compareMode = $state('preset')
  let compareFrom = $state('')
  let compareTo = $state('')
  let objective = $state<ObjectiveId>('overview')
  let question = $state('')
  let autoSave = $state(true)
  let currentRequestId = $state(generateRequestId())

  let preview = $state<Schema['AnalysisPreview'] | null>(null)
  let previewLoading = $state(false)
  let previewError = $state('')
  let running = $state(false)
  let runError = $state('')

  // Local charts state
  let chartType = $state<VizType>('baseline_band')
  let chartMetric = $state<Metric>('temperature')
  let chartSecondary = $state<string>('humidity')
  let chartSensors = $state<string[]>([])

  $effect(() => {
    if (!draft) return
    tab = 'report'
    windowKey = draft.windowKey
    if (draft.windowKey === 'custom' && draft.start != null && draft.end != null) {
      customStart = dateInput(draft.start)
      customEnd = dateInput(draft.end)
    }
    selectedSensors = draft.sensors ? [...draft.sensors] : []
    if (draft.metrics?.length) selectedMetrics = [...draft.metrics]
    compareMode = draft.compareMode ?? (draft.windowKey === 'custom' ? 'previous' : 'preset')
    if (draft.compareStart != null && draft.compareEnd != null) {
      compareFrom = dateInput(draft.compareStart)
      compareTo = dateInput(draft.compareEnd)
    }
    if (draft.objective) objective = draft.objective
    question = draft.question ?? ''
    preview = null
    activeReport = undefined
    currentRequestId = generateRequestId()
    draft = null
    void loadPreview()
  })

  let resolvedBounds = $derived.by(() => {
    if (windowKey === 'custom') {
      const s = Math.floor(Date.parse(customStart) / 1000)
      const e = Math.floor(Date.parse(customEnd) / 1000)
      return { start: Number.isFinite(s) ? s : now - 86400, end: Number.isFinite(e) ? e : now }
    }
    const hrs = { hour: 1, day: 24, week: 168, month: 672 }[windowKey]
    return { start: now - hrs * 3600, end: now }
  })

  let activeObjective = $derived(
    analysisObjectives.find((o) => o.id === objective) ?? analysisObjectives[0],
  )

  function buildScopePayload() {
    const body: Record<string, unknown> = {
      timezone,
      objective,
      question: question.trim(),
      metrics: selectedMetrics,
      compareMode: windowKey === 'custom' && compareMode === 'preset' ? 'previous' : compareMode,
      save: autoSave,
      requestId: currentRequestId,
    }
    if (selectedSensors.length > 0) body.sensors = selectedSensors
    if (windowKey === 'custom') {
      body.start = resolvedBounds.start
      body.end = resolvedBounds.end
    } else {
      body.window = windowKey
    }
    if (compareMode === 'custom' && compareFrom && compareTo) {
      body.compareStart = Math.floor(Date.parse(compareFrom) / 1000)
      body.compareEnd = Math.floor(Date.parse(compareTo) / 1000)
    }
    return body
  }

  function toggleSensor(mac: string) {
    if (selectedSensors.length === 0) {
      selectedSensors = sensors.map((s) => s.mac).filter((m) => m !== mac)
    } else if (selectedSensors.includes(mac)) {
      if (selectedSensors.length > 1) {
        selectedSensors = selectedSensors.filter((m) => m !== mac)
      }
    } else {
      selectedSensors = [...selectedSensors, mac]
      if (selectedSensors.length === sensors.length) selectedSensors = []
    }
    preview = null
  }

  function toggleMetric(m: string) {
    if (selectedMetrics.includes(m)) {
      if (selectedMetrics.length > 1) selectedMetrics = selectedMetrics.filter((x) => x !== m)
    } else {
      selectedMetrics = [...selectedMetrics, m]
    }
    preview = null
  }

  async function loadPreview() {
    if (demo) return
    previewLoading = true
    previewError = ''
    try {
      preview = await api<Schema['AnalysisPreview']>(
        '/api/analyze/preview',
        buildScopePayload(),
        overview.csrf,
      )
      autoSave = preview.willSave
    } catch (e) {
      preview = null
      previewError = (e as Error).message
    } finally {
      previewLoading = false
    }
  }

  async function submitAnalysis(e: SubmitEvent) {
    e.preventDefault()
    if (running || demo) return
    running = true
    runError = ''
    try {
      const result = await api<Schema['Insight']>('/analyze', buildScopePayload(), overview.csrf)
      activeReport = result
      activeReportExpired = false
      currentRequestId = generateRequestId()
      if (result.saved) void loadHistory()
    } catch (e) {
      runError = (e as Error).message
    } finally {
      running = false
    }
  }

  function runAgainFrom(rep: Schema['Insight']) {
    draft = {
      windowKey: (rep.scope?.windowKey as AnalyzeDraft['windowKey']) || 'custom',
      start: rep.scope?.start,
      end: rep.scope?.end,
      sensors: rep.sensors?.map((s) => s.mac) ?? [],
      metrics: rep.scope?.metrics ?? ['temperature', 'humidity', 'pressure', 'dewPoint'],
      compareMode: rep.scope?.baselineMode ?? 'previous',
      compareStart: rep.scope?.baseline?.[0]?.start,
      compareEnd: rep.scope?.baseline?.[0]?.end,
      objective: (rep.scope?.objective as ObjectiveId) ?? 'overview',
      question: rep.scope?.question ?? '',
    }
  }

  // Saved history
  let historyList = $state<Schema['SavedReportList'] | null>(null)
  let historyLoading = $state(false)
  let historyError = $state('')
  let searchQ = $state('')
  let filterObjective = $state('')
  let filterImportance = $state('')
  let filterSensor = $state('')
  let pageOffset = $state(0)
  const pageLimit = 12

  async function loadHistory() {
    historyLoading = true
    historyError = ''
    try {
      const qs = new URLSearchParams({ limit: String(pageLimit), offset: String(pageOffset) })
      if (searchQ.trim()) qs.set('q', searchQ.trim())
      if (filterObjective) qs.set('objective', filterObjective)
      if (filterImportance) qs.set('importance', filterImportance)
      if (filterSensor) qs.set('sensor', filterSensor)
      historyList = await api<Schema['SavedReportList']>('/api/analysis/reports?' + qs)
    } catch (e) {
      historyError = (e as Error).message
    } finally {
      historyLoading = false
    }
  }

  async function openSavedReport(id: string) {
    historyError = ''
    try {
      const detail = await api<Schema['SavedReportDetail']>('/api/analysis/reports/' + id)
      activeReport = detail
      activeReportExpired = detail.dataExpired
      tab = 'report'
    } catch (e) {
      historyError = (e as Error).message
    }
  }

  async function deleteSavedReport(id: string) {
    if (!window.confirm('Delete this saved report permanently?')) return
    try {
      const res = await dashboardFetch('/api/analysis/reports/' + id, {
        method: 'DELETE',
        headers: { 'X-CSRF-Token': overview.csrf },
      })
      if (!res.ok) throw new Error('Unable to delete report')
      if (activeReport?.id === id) activeReport = undefined
      if (compareA === id) compareA = ''
      if (compareB === id) compareB = ''
      await loadHistory()
    } catch (e) {
      historyError = (e as Error).message
    }
  }

  // Compare two saved reports
  let compareA = $state('')
  let compareB = $state('')
  let comparison = $state<Schema['ReportComparison'] | null>(null)
  let compareLoading = $state(false)
  let compareError = $state('')
  let aiDiffLoading = $state(false)
  let aiDiffResult = $state<{ analysis: string; findings: Schema['Finding'][]; quality: string } | null>(
    null,
  )

  async function runLocalCompare() {
    if (!compareA || !compareB || compareA === compareB) return
    compareLoading = true
    compareError = ''
    aiDiffResult = null
    try {
      comparison = await api<Schema['ReportComparison']>(
        '/api/analysis/compare?' + new URLSearchParams({ a: compareA, b: compareB }),
      )
    } catch (e) {
      comparison = null
      compareError = (e as Error).message
    } finally {
      compareLoading = false
    }
  }

  async function runAIDiffAnalysis() {
    if (!compareA || !compareB || aiDiffLoading) return
    if (
      !window.confirm(
        'Send both validated report summaries to OpenAI to summarize differences? This uses one billable API request.',
      )
    ) {
      return
    }
    aiDiffLoading = true
    compareError = ''
    try {
      aiDiffResult = await api(
        '/api/analysis/compare/analyze',
        { a: compareA, b: compareB },
        overview.csrf,
      )
    } catch (e) {
      compareError = (e as Error).message
    } finally {
      aiDiffLoading = false
    }
  }

  $effect(() => {
    if ((tab === 'history' || tab === 'compare') && !historyList) {
      void loadHistory()
    }
  })

  let chartEffectiveSensors = $derived(
    chartSensors.length > 0
      ? chartSensors
      : selectedSensors.length > 0
        ? selectedSensors
        : sensors.map((s) => s.mac),
  )

  const shortWindow: Record<string, string> = {
    hour: '1h',
    day: '24h',
    week: '7d',
    month: '4w',
  }
</script>

<div class="heading analysis-head">
  <div>
    <h1>Analysis</h1>
    <div class="view-tabs" role="tablist" aria-label="Analysis views">
      <button role="tab" aria-selected={tab === 'report'} onclick={() => (tab = 'report')}>
        Report
      </button>
      <button role="tab" aria-selected={tab === 'charts'} onclick={() => (tab = 'charts')}>
        Charts
      </button>
      <button
        role="tab"
        aria-selected={tab === 'history'}
        onclick={() => {
          tab = 'history'
          void loadHistory()
        }}
      >
        History
      </button>
      <button
        role="tab"
        aria-selected={tab === 'compare'}
        onclick={() => {
          tab = 'compare'
          if (!historyList) void loadHistory()
        }}
      >
        Compare
      </button>
    </div>
  </div>
  <span class="zone-note">{timezone}</span>
</div>

{#if demo}
  <div class="notice">
    Analysis is disabled while viewing demo data. Exit demo mode to inspect real sensor readings.
  </div>
{/if}

{#if tab === 'report'}
  <div class="notebook">
    <form class="scope-rail" onsubmit={submitAnalysis}>
      <div class="rail-group">
        <span class="rail-label">Time range</span>
        <div class="segments">
          {#each windowOptions as opt}
            <button
              type="button"
              class:selected={windowKey === opt.key}
              aria-pressed={windowKey === opt.key}
              onclick={() => {
                windowKey = opt.key
                compareMode = 'preset'
                preview = null
              }}
            >
              {shortWindow[opt.key]}
            </button>
          {/each}
          <button
            type="button"
            class:selected={windowKey === 'custom'}
            aria-pressed={windowKey === 'custom'}
            onclick={() => {
              windowKey = 'custom'
              if (compareMode === 'preset') compareMode = 'previous'
              preview = null
            }}
          >
            Custom
          </button>
        </div>
        {#if windowKey === 'custom'}
          <div class="stack-tight">
            <label>
              Start<input
                type="datetime-local"
                bind:value={customStart}
                oninput={() => (preview = null)}
              />
            </label>
            <label>
              End<input type="datetime-local" bind:value={customEnd} oninput={() => (preview = null)} />
            </label>
          </div>
        {/if}
      </div>

      <div class="rail-group">
        <label>
          Baseline
          <select bind:value={compareMode} onchange={() => (preview = null)}>
            {#if windowKey !== 'custom'}
              <option value="preset">
                Default ({windowOptions.find((w) => w.key === windowKey)?.baseline})
              </option>
            {/if}
            {#each compareModes as cm}
              <option value={cm.value}>{cm.label}</option>
            {/each}
          </select>
        </label>
        {#if compareMode === 'custom'}
          <div class="stack-tight">
            <label>Baseline start<input type="datetime-local" bind:value={compareFrom} /></label>
            <label>Baseline end<input type="datetime-local" bind:value={compareTo} /></label>
          </div>
        {/if}
      </div>

      <div class="rail-group">
        <div class="rail-row">
          <span class="rail-label">Sensors</span>
          {#if selectedSensors.length > 0}
            <button
              type="button"
              class="link small-link"
              onclick={() => {
                selectedSensors = []
                preview = null
              }}
            >
              Select all
            </button>
          {/if}
        </div>
        <div class="sensor-list">
          {#each sensors as s}
            {@const checked = selectedSensors.length === 0 || selectedSensors.includes(s.mac)}
            <button
              type="button"
              class="sensor-row"
              class:selected={checked}
              aria-pressed={checked}
              onclick={() => toggleSensor(s.mac)}
            >
              <i style:background={palette[s.position % palette.length]}></i>
              <span class="sensor-name">{label(s)}</span>
              {#if checked}<Check size={14} class="sensor-check" />{/if}
            </button>
          {/each}
        </div>
      </div>

      <div class="rail-group">
        <span class="rail-label">Measurements</span>
        <div class="metric-row">
          {#each ['temperature', 'humidity', 'dewPoint', 'pressure', 'acceleration'] as m}
            <button
              type="button"
              class:selected={selectedMetrics.includes(m)}
              aria-pressed={selectedMetrics.includes(m)}
              onclick={() => toggleMetric(m)}
            >
              {metricLabels[m as Metric]}
            </button>
          {/each}
        </div>
      </div>

      <div class="rail-group">
        <label>
          Focus
          <select aria-label="Analysis focus" bind:value={objective} onchange={() => (preview = null)}>
            {#each analysisObjectives as obj}
              <option value={obj.id}>{obj.label}</option>
            {/each}
          </select>
        </label>
        <p class="rail-hint">{activeObjective.summary}</p>
      </div>

      <div class="rail-group">
        <label>
          <span>
            {objective === 'custom' ? 'Question (required)' : 'Optional question'}
            <small>{question.length}/1000</small>
          </span>
          <textarea
            rows="3"
            maxlength="1000"
            required={objective === 'custom'}
            placeholder="Which room loses heat fastest overnight?"
            bind:value={question}
            oninput={() => (preview = null)}></textarea>
        </label>
      </div>

      <label class="inline-check">
        <input type="checkbox" bind:checked={autoSave} />
        Save report to history
      </label>

      <div class="rail-actions">
        <button type="button" class="secondary" disabled={previewLoading || demo} onclick={loadPreview}>
          <Eye size={15} />{previewLoading ? 'Checking…' : 'Review scope'}
        </button>
        <button type="submit" class="primary" disabled={running || demo || !overview.ai}>
          <Sparkles size={15} />{running ? 'Analyzing…' : 'Analyze'}
        </button>
      </div>

      {#if !overview.ai}
        <p class="rail-hint">Set <code>OPENAI_API_KEY</code> on the server to run AI reports.</p>
      {:else}
        <p class="rail-hint">
          Analyze sends aggregated summaries and selected sensor context to OpenAI as one billable
          request. Checking scope and opening charts stay local.
        </p>
      {/if}

      {#if previewError}<p role="alert">{previewError}</p>{/if}
      {#if runError}<p role="alert">{runError}</p>{/if}
    </form>

    <div class="stage">
      {#if activeReport}
        <div class="stage-sheet">
          <AnalysisReport
            insight={activeReport}
            csrf={overview.csrf}
            dataExpired={activeReportExpired}
            returnTo="analysis"
            {onViewExplore}
            onRunAgain={runAgainFrom}
          />
        </div>
      {:else if preview}
        <section class="stage-sheet brief" aria-label="Scope review">
          <header class="brief-head">
            <h2>Scope review</h2>
            <span>
              {formatDuration(preview.durationSecs)} across {preview.sensors.length}
              {preview.sensors.length === 1 ? 'sensor' : 'sensors'}
            </span>
          </header>

          <dl class="brief-facts">
            <div>
              <dt>Summary payload</dt>
              <dd>
                {(preview.payloadBytes / 1024).toFixed(1)} KB ({preview.evidenceCount} evidence items)
              </dd>
            </div>
            <div>
              <dt>Model</dt>
              <dd>{preview.model} ({preview.effort} reasoning)</dd>
            </div>
            <div>
              <dt>History</dt>
              <dd>{preview.willSave ? 'Saves automatically' : 'Temporary result'}</dd>
            </div>
          </dl>

          {#if preview.missingSensors?.length}
            <p class="warn-line">
              <AlertTriangle size={14} /> No readings in focus period for {preview.missingSensors.join(
                ', ',
              )}.
            </p>
          {/if}

          <div class="brief-sensors">
            {#each preview.sensors as sr}
              {@const cov = preview.coverage.find((c) => c.sensor === sr.label)}
              <div class="brief-sensor">
                <div class="brief-sensor-top">
                  <strong>{sr.name || sr.mac}</strong>
                  {#if sr.locationType}<span class="loc-tag">{locationLabel(sr.locationType)}</span>{/if}
                  {#if cov}
                    <span class="cov-nums">Focus {cov.focus}%, baseline {cov.baseline}%</span>
                  {/if}
                </div>
                {#if cov}
                  <div class="cov-bar" aria-hidden="true">
                    <div style:width={cov.focus + '%'}></div>
                  </div>
                {/if}
                {#if sr.description}
                  <p class="brief-desc">{sr.description}</p>
                {/if}
              </div>
            {/each}
          </div>
        </section>
      {:else}
        <div class="stage-empty">
          <h2>Ready to inspect</h2>
          <p>
            Choose a time range, sensors, and focus on the left. Click <strong>Review scope</strong> to
            check coverage and sensor context locally, or click <strong>Analyze</strong> to run a report.
          </p>
          <p>
            Want to inspect raw patterns without calling OpenAI? Open the
            <button type="button" class="link inline" onclick={() => (tab = 'charts')}>Charts</button>
            tab to browse all 12 local views.
          </p>
        </div>
      {/if}
    </div>
  </div>
{:else if tab === 'charts'}
  <section class="charts-stage stack" aria-label="Local charts">
    <div class="charts-bar">
      <div class="charts-selects">
        <select aria-label="Chart type" bind:value={chartType}>
          <optgroup label="Trends and patterns">
            <option value="timeseries">Time series</option>
            <option value="baseline_band">Baseline band</option>
            <option value="daily_heatmap">Daily heatmap</option>
            <option value="overnight_cooling">Overnight cooling</option>
            <option value="period_comparison">Period comparison</option>
          </optgroup>
          <optgroup label="Sensor relationships">
            <option value="difference">Sensor difference</option>
            <option value="scatter">Scatter plot</option>
            <option value="correlation_matrix">Correlations</option>
            <option value="time_lag">Time lag</option>
          </optgroup>
          <optgroup label="Events and reliability">
            <option value="event_timeline">Event timeline</option>
            <option value="range_distribution">Expected ranges</option>
            <option value="coverage">Data coverage</option>
          </optgroup>
        </select>
        <select aria-label="Chart time range" bind:value={windowKey}>
          {#each windowOptions as opt}
            <option value={opt.key}>{opt.label}</option>
          {/each}
          <option value="custom">Custom range</option>
        </select>
        <select aria-label="Chart metric" bind:value={chartMetric}>
          {#each ['temperature', 'humidity', 'dewPoint', 'pressure', 'acceleration'] as m}
            <option value={m}>{metricLabels[m as Metric]}</option>
          {/each}
        </select>
        {#if chartType === 'scatter'}
          <select aria-label="Scatter vertical metric" bind:value={chartSecondary}>
            {#each ['temperature', 'humidity', 'dewPoint', 'pressure', 'acceleration'] as m}
              <option value={m}>Vertical: {metricLabels[m as Metric]}</option>
            {/each}
          </select>
        {/if}
      </div>
      <p class="charts-desc">{vizCatalog.find((v) => v.type === chartType)?.description}</p>
    </div>

    {#if sensors.length > 0 && !demo}
      <div class="chart-sensors">
        {#each sensors as s}
          {@const on = chartSensors.includes(s.mac)}
          <button
            type="button"
            class:selected={on}
            onclick={() => {
              chartSensors = on ? chartSensors.filter((m) => m !== s.mac) : [...chartSensors, s.mac]
            }}
          >
            <i style:background={palette[s.position % palette.length]}></i>{label(s)}
          </button>
        {/each}
        {#if chartSensors.length > 0}
          <button type="button" class="link small-link" onclick={() => (chartSensors = [])}>
            Use all sensors
          </button>
        {/if}
      </div>

      <VisualizationHost
        type={chartType}
        metric={chartMetric}
        secondaryMetric={chartType === 'scatter' ? chartSecondary : ''}
        sensors={chartEffectiveSensors}
        start={resolvedBounds.start}
        end={resolvedBounds.end}
        compareMode={windowKey === 'custom' && compareMode === 'preset' ? 'previous' : compareMode}
        compareStart={compareMode === 'custom' && compareFrom
          ? Math.floor(Date.parse(compareFrom) / 1000)
          : null}
        compareEnd={compareMode === 'custom' && compareTo
          ? Math.floor(Date.parse(compareTo) / 1000)
          : null}
        {timezone}
        title={vizCatalog.find((v) => v.type === chartType)?.label ?? ''}
        onOpenExplore={(opts) =>
          onViewExplore({
            title: vizCatalog.find((v) => v.type === chartType)?.label ?? 'Chart view',
            ...opts,
            returnTo: 'analysis',
          })}
        onDrilldown={(next) => {
          chartType = next.type
          chartSensors = next.sensors
          chartMetric = next.metric as Metric
        }}
      />
    {:else}
      <p>Collect live sensor readings to inspect local charts.</p>
    {/if}
  </section>
{:else if tab === 'history'}
  <section class="ledger-wrap stack" aria-label="Saved reports">
    <div class="filter-bar">
      <div class="search-box">
        <Search size={15} />
        <input
          type="search"
          placeholder="Search reports or questions"
          bind:value={searchQ}
          onkeydown={(e) => {
            if (e.key === 'Enter') {
              pageOffset = 0
              void loadHistory()
            }
          }}
        />
      </div>
      <select
        aria-label="Filter by focus"
        bind:value={filterObjective}
        onchange={() => {
          pageOffset = 0
          void loadHistory()
        }}
      >
        <option value="">All focuses</option>
        {#each analysisObjectives as o}<option value={o.id}>{o.label}</option>{/each}
      </select>
      <select
        aria-label="Filter by importance"
        bind:value={filterImportance}
        onchange={() => {
          pageOffset = 0
          void loadHistory()
        }}
      >
        <option value="">Any importance</option>
        <option value="unusual">Has unusual findings</option>
        <option value="noteworthy">Has noteworthy findings</option>
        <option value="positive">Has positive findings</option>
      </select>
      <select
        aria-label="Filter by sensor"
        bind:value={filterSensor}
        onchange={() => {
          pageOffset = 0
          void loadHistory()
        }}
      >
        <option value="">All sensors</option>
        {#each sensors as s}<option value={s.mac}>{label(s)}</option>{/each}
      </select>
      <button
        type="button"
        class="secondary"
        onclick={() => {
          pageOffset = 0
          void loadHistory()
        }}
      >
        Filter
      </button>
    </div>

    {#if historyError}<p role="alert">{historyError}</p>{/if}
    {#if historyLoading && !historyList}
      <p role="status">Loading saved reports…</p>
    {:else if !historyList?.items.length}
      <div class="stage-empty">
        <h2>No saved reports yet</h2>
        <p>Reports run while signed in appear here so you can reopen or compare them locally.</p>
      </div>
    {:else}
      <div class="ledger panel">
        {#each historyList.items as item (item.id)}
          <article class="ledger-row">
            <div class="ledger-meta">
              <strong>{new Date(item.createdAt * 1000).toLocaleString()}</strong>
              <span>{objectiveLabel(item.objective)}</span>
              <span>
                {stamp(item.focusStart)} to {stamp(item.focusEnd)} ({formatDuration(
                  item.focusEnd - item.focusStart,
                )})
              </span>
              <span>{item.sensorCount} {item.sensorCount === 1 ? 'sensor' : 'sensors'}</span>
              <span class="ledger-counts">
                {#if item.unusualCount > 0}<b class="unusual">{item.unusualCount} unusual</b>{/if}
                {#if item.noteworthyCount > 0}<b>{item.noteworthyCount} noteworthy</b>{/if}
                {#if item.positiveCount > 0}<b class="positive">{item.positiveCount} positive</b>{/if}
              </span>
            </div>
            <p class="ledger-lead">{item.analysis}</p>
            {#if item.question}<p class="ledger-q">Question: {item.question}</p>{/if}
            <div class="ledger-actions">
              <button type="button" class="secondary small-btn" onclick={() => openSavedReport(item.id)}>
                Open report
              </button>
              <button
                type="button"
                class="link"
                onclick={() => {
                  if (!compareA) compareA = item.id
                  else if (compareA !== item.id) compareB = item.id
                  tab = 'compare'
                  if (compareA && compareB && compareA !== compareB) void runLocalCompare()
                }}
              >
                Compare
              </button>
              <button
                type="button"
                class="icon"
                aria-label="Delete saved report"
                onclick={() => deleteSavedReport(item.id)}
              >
                <Trash2 size={15} />
              </button>
            </div>
          </article>
        {/each}
      </div>
      {#if historyList.total > pageLimit}
        <div class="pager">
          <button
            type="button"
            class="secondary"
            disabled={pageOffset === 0}
            onclick={() => {
              pageOffset = Math.max(0, pageOffset - pageLimit)
              void loadHistory()
            }}
          >
            Previous
          </button>
          <span>
            Showing {pageOffset + 1} to {Math.min(historyList.total, pageOffset + pageLimit)} of
            {historyList.total}
          </span>
          <button
            type="button"
            class="secondary"
            disabled={pageOffset + pageLimit >= historyList.total}
            onclick={() => {
              pageOffset += pageLimit
              void loadHistory()
            }}
          >
            Next
          </button>
        </div>
      {/if}
    {/if}
  </section>
{:else}
  <section class="compare-wrap stack" aria-label="Compare saved reports">
    <div class="panel compare-controls stack">
      <div class="two-cols">
        <label>
          First report
          <select bind:value={compareA}>
            <option value="">Choose earlier or reference report</option>
            {#each historyList?.items ?? [] as item}
              <option value={item.id}>
                {new Date(item.createdAt * 1000).toLocaleString()} ({objectiveLabel(item.objective)})
              </option>
            {/each}
          </select>
        </label>
        <label>
          Second report
          <select bind:value={compareB}>
            <option value="">Choose later or target report</option>
            {#each historyList?.items ?? [] as item}
              <option value={item.id}>
                {new Date(item.createdAt * 1000).toLocaleString()} ({objectiveLabel(item.objective)})
              </option>
            {/each}
          </select>
        </label>
      </div>
      <div class="row">
        <button
          type="button"
          class="primary"
          disabled={!compareA || !compareB || compareA === compareB || compareLoading}
          onclick={runLocalCompare}
        >
          {compareLoading ? 'Comparing…' : 'Compare locally'}
        </button>
        {#if comparison && overview.ai}
          <button type="button" class="secondary" disabled={aiDiffLoading} onclick={runAIDiffAnalysis}>
            <Sparkles size={14} />{aiDiffLoading ? 'Summarizing…' : 'Summarize differences with AI'}
          </button>
        {/if}
      </div>
      {#if compareError}<p role="alert">{compareError}</p>{/if}
    </div>

    {#if comparison}
      {#if comparison.warnings.length}
        <div class="warn-box">
          {#each comparison.warnings as w}
            <p><AlertTriangle size={14} /> {w}</p>
          {/each}
        </div>
      {/if}

      <div class="two-cols compare-summaries">
        <div class="panel summary-col">
          <h3>First report ({new Date(comparison.reportA.createdAt * 1000).toLocaleDateString()})</h3>
          <p>{comparison.reportA.analysis}</p>
        </div>
        <div class="panel summary-col">
          <h3>Second report ({new Date(comparison.reportB.createdAt * 1000).toLocaleDateString()})</h3>
          <p>{comparison.reportB.analysis}</p>
        </div>
      </div>

      {#if comparison.sharedSensors.length}
        <div class="panel cmp-scroll">
          <table class="cmp-table">
            <thead>
              <tr>
                <th>Sensor</th>
                <th>Temp (first)</th>
                <th>Temp (second)</th>
                <th>Temp change</th>
                <th>Humidity change</th>
                <th>Overnight change</th>
                <th>Events per day</th>
                <th>Coverage</th>
              </tr>
            </thead>
            <tbody>
              {#each comparison.sharedSensors as s}
                <tr>
                  <td><strong>{s.label}</strong></td>
                  <td>{s.tempMeanA != null ? `${s.tempMeanA.toFixed(1)} °C` : 'Unavailable'}</td>
                  <td>{s.tempMeanB != null ? `${s.tempMeanB.toFixed(1)} °C` : 'Unavailable'}</td>
                  <td>
                    {s.tempMeanDelta != null
                      ? `${s.tempMeanDelta > 0 ? '+' : ''}${s.tempMeanDelta.toFixed(2)} °C`
                      : 'Unavailable'}
                  </td>
                  <td>
                    {s.humMeanDelta != null
                      ? `${s.humMeanDelta > 0 ? '+' : ''}${s.humMeanDelta.toFixed(1)} pp`
                      : 'Unavailable'}
                  </td>
                  <td>
                    {s.overnightA != null && s.overnightB != null
                      ? `${s.overnightA.toFixed(1)} °C, then ${s.overnightB.toFixed(1)} °C`
                      : 'Unavailable'}
                  </td>
                  <td>{s.eventsPerDayA.toFixed(1)}, then {s.eventsPerDayB.toFixed(1)}</td>
                  <td>{s.coverageA}%, then {s.coverageB}%</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}

      {#if comparison.findingDiffs.length}
        <div class="panel diff-panel">
          <h3>Finding changes</h3>
          <ul>
            {#each comparison.findingDiffs as fd}
              <li>
                <span class="status-word">{fd.status.replaceAll('_', ' ')}</span>
                <strong>{fd.titleB || fd.titleA}</strong>
                {#if fd.titleA && fd.titleB && fd.titleA !== fd.titleB}
                  <small>Previously: {fd.titleA}</small>
                {/if}
              </li>
            {/each}
          </ul>
        </div>
      {/if}

      {#if aiDiffResult}
        <div class="panel ai-diff-box">
          <h3>AI difference summary</h3>
          <p class="diff-lead">{aiDiffResult.analysis}</p>
          {#each aiDiffResult.findings as f}
            <p><strong>{f.title}.</strong> {f.evidence}</p>
          {/each}
          <p><small>{aiDiffResult.quality}</small></p>
        </div>
      {/if}
    {/if}
  </section>
{/if}

<style>
  .analysis-head {
    align-items: flex-end;
    padding-bottom: 0;
  }
  .view-tabs {
    display: flex;
    gap: clamp(14px, 2vw, 26px);
    margin-top: 8px;
    flex-wrap: wrap;
  }
  .view-tabs button {
    min-height: 40px;
    padding: 0 2px 10px;
    font:
      560 15px 'Manrope Variable',
      sans-serif;
    letter-spacing: -0.02em;
    color: var(--muted);
    border-bottom: 2px solid transparent;
    margin-bottom: -1px;
  }
  .view-tabs button:hover {
    color: var(--ink);
  }
  .view-tabs button[aria-selected='true'] {
    color: var(--ink);
    border-color: var(--accent);
  }
  .zone-note {
    font-size: 12px;
    color: var(--muted);
    padding-bottom: 12px;
  }

  /* Two-column editorial notebook */
  .notebook {
    display: grid;
    grid-template-columns: 316px minmax(0, 1fr);
    gap: 28px;
    align-items: start;
  }
  .scope-rail {
    background: var(--paper);
    border: 1px solid var(--grid);
    border-radius: 8px;
    padding: 18px;
    display: grid;
    gap: 16px;
    position: sticky;
    top: 24px;
  }
  .rail-group {
    display: grid;
    gap: 8px;
  }
  .rail-group + .rail-group {
    padding-top: 14px;
    border-top: 1px solid var(--grid);
  }
  .rail-row {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .rail-label {
    font-size: 13px;
    font-weight: 560;
    color: var(--ink);
  }
  .small-link {
    font-size: 12px;
  }
  .scope-rail .segments {
    display: flex;
    flex-wrap: wrap;
  }
  .scope-rail .segments button {
    flex: 1 1 auto;
    min-width: 0;
    padding: 0 8px;
  }
  .stack-tight {
    display: grid;
    gap: 8px;
    margin-top: 4px;
  }
  .sensor-list {
    display: grid;
    gap: 4px;
  }
  .sensor-row {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 7px 10px;
    border-radius: 5px;
    font-size: 13px;
    text-align: left;
    color: var(--muted);
    background: transparent;
    border: 1px solid transparent;
  }
  .sensor-row:hover {
    background: var(--raised);
    color: var(--ink);
  }
  .sensor-row.selected {
    background: var(--bg);
    border-color: var(--grid);
    color: var(--ink);
  }
  .sensor-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sensor-row :global(.sensor-check) {
    color: var(--accent);
    flex: none;
  }
  .sensor-row i,
  .chart-sensors i {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex: none;
    display: inline-block;
  }
  .metric-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .metric-row button,
  .chart-sensors button:not(.link) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 5px 10px;
    border-radius: 5px;
    font-size: 12px;
    background: var(--bg);
    border: 1px solid var(--grid);
    color: var(--muted);
  }
  .metric-row button.selected,
  .chart-sensors button.selected {
    background: var(--tint);
    border-color: color-mix(in srgb, var(--accent) 50%, var(--grid));
    color: var(--ink);
  }
  .rail-hint {
    font-size: 12px;
    line-height: 1.5;
    color: var(--muted);
  }
  .scope-rail label small {
    float: right;
    color: var(--muted);
    font-weight: 400;
  }
  .inline-check {
    flex-direction: row;
    align-items: center;
    gap: 9px;
    cursor: pointer;
    font-size: 13px;
  }
  .inline-check input {
    width: 16px;
    height: 16px;
    min-height: 0;
    margin: 0;
    accent-color: var(--accent);
  }
  .rail-actions {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }
  .rail-actions button {
    width: 100%;
    font-size: 13px;
    padding: 0 10px;
  }

  /* Right editorial stage */
  .stage {
    min-width: 0;
  }
  .stage-sheet {
    background: var(--paper);
    border: 1px solid var(--grid);
    border-radius: 8px;
    padding: 24px 28px;
  }
  .stage-empty {
    padding: 36px 28px;
    border: 1px dashed var(--line);
    border-radius: 8px;
    display: grid;
    gap: 12px;
    max-width: 64ch;
  }
  .stage-empty p {
    line-height: 1.6;
  }
  .brief {
    display: grid;
    gap: 18px;
  }
  .brief-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 10px;
    flex-wrap: wrap;
    padding-bottom: 12px;
    border-bottom: 1px solid var(--grid);
  }
  .brief-head span {
    font-size: 13px;
    color: var(--muted);
  }
  .brief-facts {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 12px 20px;
    margin: 0;
  }
  .brief-facts dt {
    font-size: 12px;
    color: var(--muted);
  }
  .brief-facts dd {
    margin: 3px 0 0;
    font-size: 14px;
    color: var(--ink);
    font-weight: 520;
  }
  .brief-sensors {
    display: grid;
    gap: 14px;
    border-top: 1px solid var(--grid);
    padding-top: 16px;
  }
  .brief-sensor {
    display: grid;
    gap: 6px;
  }
  .brief-sensor-top {
    display: flex;
    align-items: baseline;
    gap: 8px 14px;
    flex-wrap: wrap;
    font-size: 13px;
  }
  .brief-sensor-top strong {
    color: var(--ink);
  }
  .loc-tag {
    font-size: 12px;
    color: var(--accent);
  }
  .cov-nums {
    margin-left: auto;
    font-size: 12px;
    color: var(--muted);
  }
  .cov-bar {
    height: 4px;
    background: var(--bg);
    border-radius: 2px;
    overflow: hidden;
  }
  .cov-bar div {
    height: 100%;
    background: var(--green);
  }
  .brief-desc {
    font-size: 12px;
    color: var(--muted);
    max-width: 64ch;
  }
  .warn-line,
  .warn-box {
    color: var(--danger);
    font-size: 13px;
  }
  .warn-line {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .warn-box {
    background: var(--paper);
    border: 1px solid color-mix(in srgb, var(--danger) 40%, var(--grid));
    border-radius: 6px;
    padding: 12px 14px;
    display: grid;
    gap: 4px;
  }

  /* Charts stage */
  .charts-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px 16px;
    flex-wrap: wrap;
  }
  .charts-desc {
    font-size: 13px;
    color: var(--muted);
  }
  .charts-selects {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .charts-selects select {
    min-height: 38px;
    padding: 6px 10px;
    font-size: 13px;
  }
  .chart-sensors {
    display: flex;
    flex-wrap: wrap;
    gap: 7px;
    align-items: center;
  }

  /* History ledger */
  .filter-bar {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
  }
  .search-box {
    position: relative;
    flex: 1 1 200px;
    display: flex;
    align-items: center;
  }
  .search-box :global(svg) {
    position: absolute;
    left: 11px;
    color: var(--muted);
    pointer-events: none;
  }
  .search-box input {
    width: 100%;
    padding-left: 34px;
  }
  .ledger {
    overflow: hidden;
  }
  .ledger-row {
    padding: 18px 22px;
    display: grid;
    gap: 8px;
  }
  .ledger-row + .ledger-row {
    border-top: 1px solid var(--grid);
  }
  .ledger-meta,
  .ledger-counts,
  .ledger-actions,
  .pager {
    display: flex;
    align-items: center;
    gap: 8px 16px;
    flex-wrap: wrap;
  }
  .ledger-meta {
    font-size: 12px;
    color: var(--muted);
  }
  .ledger-meta strong {
    color: var(--ink);
  }
  .ledger-counts {
    margin-left: auto;
  }
  .ledger-counts b {
    font-weight: 560;
  }
  .ledger-lead {
    color: var(--ink);
    font-size: 15px;
    max-width: 72ch;
    line-height: 1.5;
  }
  .ledger-q {
    font-size: 13px;
    color: var(--muted);
  }
  .ledger-actions .icon {
    margin-left: auto;
  }
  .unusual {
    color: var(--danger);
  }
  .positive {
    color: var(--green);
  }
  .small-btn {
    min-height: 32px;
    padding: 0 11px;
    font-size: 12px;
  }

  /* Compare */
  .compare-controls,
  .summary-col,
  .diff-panel,
  .ai-diff-box {
    padding: 20px 22px;
  }
  .two-cols {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 16px;
  }
  .summary-col,
  .diff-panel,
  .ai-diff-box {
    display: grid;
    gap: 8px;
  }
  .summary-col p,
  .ai-diff-box p {
    line-height: 1.55;
    max-width: 68ch;
  }
  .diff-lead {
    color: var(--ink);
    font-size: 16px;
  }
  .cmp-scroll {
    overflow-x: auto;
  }
  .cmp-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 13px;
    white-space: nowrap;
  }
  .cmp-table th,
  .cmp-table td {
    text-align: left;
    padding: 11px 14px;
    border-top: 1px solid var(--grid);
  }
  .cmp-table th {
    border-top: 0;
    color: var(--muted);
    font-weight: 540;
  }
  .diff-panel ul {
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .diff-panel li {
    display: flex;
    align-items: baseline;
    gap: 10px 16px;
    flex-wrap: wrap;
    padding: 9px 0;
    border-top: 1px solid var(--grid);
    font-size: 13px;
  }
  .diff-panel li:first-child {
    border-top: 0;
  }
  .status-word {
    color: var(--accent);
    min-width: 8.5em;
    font-weight: 560;
    text-transform: capitalize;
  }

  @media (max-width: 980px) {
    .notebook {
      grid-template-columns: minmax(0, 1fr);
      gap: 18px;
    }
    .scope-rail {
      position: static;
    }
  }
  @media (max-width: 720px) {
    .two-cols,
    .brief-facts {
      grid-template-columns: minmax(0, 1fr);
    }
    .stage-sheet,
    .ledger-row,
    .compare-controls,
    .summary-col,
    .diff-panel,
    .ai-diff-box {
      padding: 16px 14px;
    }
    .zone-note {
      display: none;
    }
  }
</style>
