<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { ChevronDown, Compass, BarChart3, BookmarkCheck, RotateCcw, Save } from '@lucide/svelte'
  import { api, type Metric, type Schema } from './data'
  import {
    categoryLabels,
    formatDuration,
    objectiveLabel,
    recurrenceLabels,
    type ExploreDeepLink,
    type VizType,
  } from './analysis'
  import VisualizationHost from './viz/VisualizationHost.svelte'

  let {
    insight,
    periodLabel = '',
    csrf = '',
    dataExpired = false,
    returnTo = 'analysis',
    onViewExplore,
    onRunAgain,
    onSaved,
  }: {
    insight: Schema['Insight']
    periodLabel?: string
    csrf?: string
    dataExpired?: boolean
    returnTo?: 'overview' | 'analysis'
    onViewExplore?: (target: ExploreDeepLink) => void
    onRunAgain?: (insight: Schema['Insight']) => void
    onSaved?: (id: string) => void
  } = $props()

  // Keep at most two finding charts expanded simultaneously.
  let openCharts = $state<number[]>([])
  let saving = $state(false)
  let saveMsg = $state('')
  let chartOverrides = $state<Record<number, { type: VizType; sensors: string[]; metric: string }>>({})

  function toggleChart(index: number) {
    if (openCharts.includes(index)) {
      openCharts = openCharts.filter((i) => i !== index)
    } else {
      openCharts = [...openCharts.slice(-1), index]
    }
  }

  function openFindingInExplore(f: Schema['Finding']) {
    if (!f.explore || !onViewExplore) return
    onViewExplore({
      title: f.title,
      sensors: f.explore.sensors,
      metric: (f.explore.metric as Metric) || 'temperature',
      start: f.explore.start,
      end: f.explore.end,
      compareStart: f.explore.compareStart ?? null,
      compareEnd: f.explore.compareEnd ?? null,
      marker: f.explore.marker ?? null,
      occurrences: f.explore.occurrences,
      returnTo,
    })
  }

  async function saveLocally() {
    if (!csrf || saving) return
    saving = true
    saveMsg = ''
    try {
      const res = await api<{ id: string; saved: boolean }>(
        '/api/analysis/reports',
        { report: insight, snapshot: {} },
        csrf,
      )
      insight.id = res.id
      insight.saved = true
      insight.saveError = undefined
      saveMsg = 'Saved to history'
      onSaved?.(res.id)
    } catch (e) {
      saveMsg = (e as Error).message
    } finally {
      saving = false
    }
  }

  let scopeStart = $derived(insight.scope?.start ?? insight.asOf - 86400)
  let scopeEnd = $derived(insight.scope?.end ?? insight.asOf)
  let evidenceById = $derived(new Map((insight.evidence ?? []).map((e) => [e.id, e])))

  function highlightBounds(f: Schema['Finding']): { start: number | null; end: number | null } {
    const ids = f.visualization?.evidenceIds ?? f.evidenceIds ?? []
    for (const id of ids) {
      const ev = evidenceById.get(id)
      if (ev && ev.end > ev.start && (ev.start > scopeStart || ev.end < scopeEnd)) {
        return { start: ev.start, end: ev.end }
      }
    }
    return { start: null, end: null }
  }
</script>

<section class="result" aria-live="polite" aria-label="Analysis report">
  <header class="report-head">
    <div class="report-meta">
      <strong>{periodLabel || objectiveLabel(insight.scope?.objective)}</strong>
      <span>{new Date(insight.asOf * 1000).toLocaleString()}</span>
      <span>{insight.timezone}</span>
      {#if insight.model}
        <span>{insight.model}</span>
      {/if}
    </div>
    <div class="report-tools">
      {#if insight.saved}
        <span class="saved-state"><BookmarkCheck size={14} />Saved</span>
      {:else if csrf}
        <button type="button" class="link" disabled={saving} onclick={saveLocally}>
          <Save size={14} />{saving ? 'Saving…' : 'Save report'}
        </button>
      {/if}
      {#if onRunAgain}
        <button type="button" class="link" onclick={() => onRunAgain?.(insight)}>
          <RotateCcw size={14} />Run again
        </button>
      {/if}
    </div>
  </header>

  {#if insight.saveError}
    <p class="save-warn" role="alert">{insight.saveError}</p>
  {/if}
  {#if saveMsg}
    <p class="save-note">{saveMsg}</p>
  {/if}
  {#if dataExpired}
    <p class="expired-note">
      Readings for this period have expired. The written report stays available, but charts and Explore
      links are disabled.
    </p>
  {/if}
  {#if insight.scope?.question}
    <p class="question-quote">Question: {insight.scope.question}</p>
  {/if}

  <p class="lead">{insight.analysis}</p>

  <div class="findings-list">
    {#each insight.findings as finding, index}
      {@const chartOpen = openCharts.includes(index)}
      {@const override = chartOverrides[index]}
      {@const vizSpec = finding.visualization}
      {@const hl = highlightBounds(finding)}
      <details open={index === 0}>
        <summary>
          <span
            class="importance"
            class:unusual={finding.importance === 'unusual'}
            class:positive={finding.importance === 'positive'}
          >
            {finding.importance}
          </span>
          <span class="finding-title">
            <strong>{finding.title}</strong>
            {#if finding.recurrence && finding.recurrence.status !== 'new'}
              <small
                class="rec-inline"
                class:improving={finding.recurrence.status === 'improving'}
                class:recurring={finding.recurrence.status === 'recurring'}
                title={finding.recurrence.note}
              >
                {recurrenceLabels[finding.recurrence.status] ?? finding.recurrence.status}
                {#if finding.recurrence.streak && finding.recurrence.streak > 1}
                  ({finding.recurrence.streak} reports)
                {/if}
              </small>
            {/if}
          </span>
          <ChevronDown size={16} />
        </summary>
        <div class="evidence">
          <p class="evidence-main">{finding.evidence}</p>
          {#if finding.explanation}
            <p><strong>Possible explanation.</strong> {finding.explanation}</p>
          {/if}
          {#if finding.recommendation}
            <p><strong>Suggested check.</strong> {finding.recommendation}</p>
          {/if}
          {#if finding.recurrence?.note}
            <p class="rec-note">{finding.recurrence.note}</p>
          {/if}
          <div class="finding-foot">
            <span class="confidence">
              {finding.confidence} confidence in this observation
              {#if finding.category && categoryLabels[finding.category]}
                ({categoryLabels[finding.category].toLowerCase()})
              {/if}
            </span>
            <div class="finding-actions">
              {#if finding.explore && onViewExplore}
                <button
                  type="button"
                  class="secondary small-btn"
                  disabled={dataExpired}
                  title={dataExpired
                    ? 'Readings for this period have expired'
                    : finding.explore.occurrences && finding.explore.occurrences > 1
                      ? `Representative interval across ${finding.explore.occurrences} occurrences`
                      : 'Open supporting measurements in Explore'}
                  onclick={() => openFindingInExplore(finding)}
                >
                  <Compass size={14} />View in Explore
                  {#if finding.explore.occurrences && finding.explore.occurrences > 1}
                    <small>({finding.explore.occurrences})</small>
                  {/if}
                </button>
              {/if}
              {#if vizSpec && !dataExpired}
                <button
                  type="button"
                  class="secondary small-btn"
                  aria-expanded={chartOpen}
                  onclick={() => toggleChart(index)}
                >
                  <BarChart3 size={14} />{chartOpen ? 'Hide chart' : 'Show chart'}
                </button>
              {/if}
            </div>
          </div>
          {#if chartOpen && vizSpec && !dataExpired}
            <div class="inline-viz">
              <VisualizationHost
                type={override?.type ?? vizSpec.type}
                metric={override?.metric ?? vizSpec.metric}
                secondaryMetric={vizSpec.secondaryMetric ?? ''}
                sensors={override?.sensors ?? vizSpec.sensors}
                start={scopeStart}
                end={scopeEnd}
                compareMode={insight.scope?.baselineMode ?? 'previous'}
                compareStart={insight.scope?.baseline?.[0]?.start ?? null}
                compareEnd={insight.scope?.baseline?.[0]?.end ?? null}
                timezone={insight.timezone}
                title={vizSpec.title}
                highlight={vizSpec.highlight ?? ''}
                highlightStart={hl.start}
                highlightEnd={hl.end}
                reportId={insight.id ?? ''}
                onOpenExplore={onViewExplore
                  ? (opts) =>
                      onViewExplore({
                        title: finding.title,
                        ...opts,
                        returnTo,
                      })
                  : undefined}
                onDrilldown={(next) => {
                  chartOverrides = { ...chartOverrides, [index]: next }
                }}
              />
            </div>
          {/if}
        </div>
      </details>
    {/each}
  </div>

  {#if insight.resolvedFindings?.length}
    <details class="resolved">
      <summary>
        <strong>Changes since the previous report ({insight.resolvedFindings.length})</strong>
        <ChevronDown size={16} />
      </summary>
      <ul>
        {#each insight.resolvedFindings as rf}
          <li>
            <strong>{rf.title}</strong>
            <span class="rec-inline" class:improving={rf.status === 'no_longer_observed'}>
              {recurrenceLabels[rf.status] ?? rf.status}
            </span>
            <span>{rf.note}</span>
          </li>
        {/each}
      </ul>
    </details>
  {/if}

  <details class="coverage">
    <summary><strong>Data coverage</strong><ChevronDown size={16} /></summary>
    <p>
      Percentages show how much time the readings represent. Each reading counts until the next one or
      the freshness limit.
    </p>
    <ul>
      {#each insight.coverage as sensor}
        <li>
          <strong>{sensor.sensor}</strong>
          {#if !sensor.fresh}<span class="unusual">Stale at analysis time</span>{/if}
          <span>Selected period {sensor.focus}%</span>
          <span>Baseline {sensor.baseline}%</span>
          <span>Longest gap {formatDuration(sensor.longestGap)}</span>
        </li>
      {/each}
    </ul>
  </details>
  <p class="quality-line">{insight.quality}</p>
</section>

<style>
  .result {
    overflow-wrap: anywhere;
  }
  .report-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 10px 18px;
    flex-wrap: wrap;
    padding-bottom: 12px;
    border-bottom: 1px solid var(--grid);
  }
  .report-meta,
  .report-tools,
  summary,
  li {
    display: flex;
    align-items: center;
    gap: 6px 14px;
    flex-wrap: wrap;
  }
  .report-meta,
  .report-tools,
  .confidence,
  li {
    color: var(--muted);
    font-size: 13px;
  }
  .report-meta strong {
    color: var(--ink);
  }
  .saved-state {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--green);
    font-weight: 520;
  }
  .save-warn,
  .expired-note {
    margin-top: 10px;
    font-size: 13px;
    color: var(--danger);
    max-width: 68ch;
  }
  .save-note,
  .question-quote,
  .rec-note {
    margin-top: 8px;
    font-size: 13px;
    color: var(--muted);
    max-width: 68ch;
  }
  .question-quote {
    color: var(--ink);
    border-left: 2px solid var(--accent);
    padding-left: 12px;
    margin-top: 14px;
  }
  .lead {
    margin: 16px 0 22px;
    font-family: 'Manrope Variable', sans-serif;
    font-size: 19px;
    font-weight: 540;
    line-height: 1.45;
    letter-spacing: -0.015em;
    color: var(--ink);
    max-width: 62ch;
  }
  details {
    border-top: 1px solid var(--grid);
  }
  summary {
    cursor: pointer;
    list-style: none;
    padding: 14px 0;
  }
  summary::-webkit-details-marker {
    display: none;
  }
  .finding-title {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: baseline;
    gap: 6px 12px;
    flex-wrap: wrap;
  }
  .finding-title strong {
    color: var(--ink);
    font-weight: 600;
  }
  .rec-inline {
    font-size: 12px;
    font-weight: 520;
    color: var(--muted);
  }
  .rec-inline.recurring {
    color: var(--accent);
  }
  .rec-inline.improving {
    color: var(--green);
  }
  summary :global(svg) {
    color: var(--muted);
  }
  details[open] summary :global(svg) {
    transform: rotate(180deg);
  }
  .importance,
  .confidence {
    display: inline-block;
  }
  .importance::first-letter,
  .confidence::first-letter {
    text-transform: uppercase;
  }
  .importance {
    font-size: 13px;
    color: var(--accent);
    min-width: 7.2em;
    font-weight: 600;
  }
  .unusual {
    color: var(--danger);
  }
  .positive {
    color: var(--green);
  }
  .evidence {
    display: grid;
    gap: 10px;
    padding: 0 0 18px calc(7.2em + 14px);
    max-width: 76ch;
  }
  .evidence-main {
    color: var(--ink);
    line-height: 1.6;
  }
  .evidence p {
    line-height: 1.55;
  }
  .evidence strong {
    color: var(--ink);
    font-weight: 580;
  }
  .finding-foot {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px 16px;
    flex-wrap: wrap;
    margin-top: 4px;
  }
  .finding-actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .small-btn {
    min-height: 32px;
    padding: 0 11px;
    font-size: 12px;
  }
  .inline-viz {
    margin-top: 6px;
    max-width: 100%;
  }
  ul {
    padding: 0;
    list-style: none;
    margin: 8px 0 12px;
  }
  li {
    padding: 8px 0;
    border-top: 1px solid color-mix(in srgb, var(--grid) 65%, transparent);
  }
  li:first-child {
    border-top: 0;
  }
  li strong {
    color: var(--ink);
    margin-right: auto;
  }
  .quality-line {
    margin-top: 14px;
    padding-top: 12px;
    border-top: 1px solid var(--grid);
    font-size: 13px;
    max-width: 68ch;
  }
  @media (max-width: 720px) {
    .lead {
      font-size: 17px;
    }
    .importance {
      width: 100%;
    }
    .evidence {
      padding-left: 0;
    }
    li strong {
      width: 100%;
    }
  }
</style>
