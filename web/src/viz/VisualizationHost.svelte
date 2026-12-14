<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { Maximize2, Minimize2, ExternalLink } from '@lucide/svelte'
  import { api, metricLabels, type Metric, type Schema } from '../data'
  import { browserTimezone, type VizType } from '../analysis'
  import TimeseriesViz from './TimeseriesViz.svelte'
  import BaselineBandViz from './BaselineBandViz.svelte'
  import DailyHeatmapViz from './DailyHeatmapViz.svelte'
  import DifferenceViz from './DifferenceViz.svelte'
  import ScatterViz from './ScatterViz.svelte'
  import CorrelationMatrixViz from './CorrelationMatrixViz.svelte'
  import TimeLagViz from './TimeLagViz.svelte'
  import EventTimelineViz from './EventTimelineViz.svelte'
  import RangeDistributionViz from './RangeDistributionViz.svelte'
  import OvernightCoolingViz from './OvernightCoolingViz.svelte'
  import CoverageViz from './CoverageViz.svelte'
  import PeriodComparisonViz from './PeriodComparisonViz.svelte'

  let {
    type,
    metric = 'temperature',
    secondaryMetric = '',
    sensors = [],
    start,
    end,
    compareMode = 'previous',
    compareStart = null,
    compareEnd = null,
    timezone = browserTimezone(),
    title = '',
    highlight = '',
    highlightStart = null,
    highlightEnd = null,
    reportId = '',
    onOpenExplore,
    onDrilldown,
  }: {
    type: VizType
    metric?: string
    secondaryMetric?: string
    sensors?: string[]
    start: number
    end: number
    compareMode?: string
    compareStart?: number | null
    compareEnd?: number | null
    timezone?: string
    title?: string
    highlight?: string
    highlightStart?: number | null
    highlightEnd?: number | null
    reportId?: string
    onOpenExplore?: (opts: {
      sensors: string[]
      metric: Metric
      start: number
      end: number
      marker?: number
    }) => void
    onDrilldown?: (next: { type: VizType; sensors: string[]; metric: string }) => void
  } = $props()

  let mode = $state('')
  let activeMetric = $state('')
  let expanded = $state(false)
  let loading = $state(false)
  let error = $state('')
  let response = $state<Schema['VisualizationResponse'] | null>(null)

  let effectiveMetric = $derived(activeMetric || metric || 'temperature')

  $effect(() => {
    const reqType = type
    const reqMetric = effectiveMetric
    const reqSecondary = secondaryMetric
    const reqMode = mode
    const reqSensors = sensors
    const reqStart = start
    const reqEnd = end
    const reqCompareMode = compareMode
    const reqCompareStart = compareStart
    const reqCompareEnd = compareEnd
    const reqTz = timezone
    const reqHighlight = highlight
    const reqHStart = highlightStart
    const reqHEnd = highlightEnd
    const reqReportId = reportId

    if (!reqStart || !reqEnd || reqEnd <= reqStart) return
    const controller = new AbortController()
    loading = true
    error = ''
    api<Schema['VisualizationResponse']>(
      '/api/analyze/visualization',
      {
        type: reqType,
        metric: reqMetric,
        secondaryMetric: reqSecondary || undefined,
        mode: reqMode || undefined,
        sensors: reqSensors,
        start: reqStart,
        end: reqEnd,
        compareMode: reqCompareMode,
        compareStart: reqCompareStart,
        compareEnd: reqCompareEnd,
        timezone: reqTz,
        highlight: reqHighlight || undefined,
        highlightStart: reqHStart,
        highlightEnd: reqHEnd,
        reportId: reqReportId || undefined,
      },
      '',
      controller.signal,
    )
      .then((res) => {
        if (!controller.signal.aborted) response = res
      })
      .catch((e) => {
        if (!controller.signal.aborted) error = (e as Error).message
      })
      .finally(() => {
        if (!controller.signal.aborted) loading = false
      })
    return () => controller.abort()
  })

  function openExplore(opts: { sensors: string[]; start: number; end: number; marker?: number }) {
    const m = (
      ['temperature', 'humidity', 'dewPoint', 'pressure', 'acceleration'].includes(effectiveMetric)
        ? effectiveMetric
        : 'temperature'
    ) as Metric
    onOpenExplore?.({ ...opts, metric: m })
  }
</script>

<div class="viz-card" class:expanded>
  <div class="viz-card-head">
    <div class="viz-title-wrap">
      <strong>{title || type.replaceAll('_', ' ')}</strong>
      <small>{metricLabels[effectiveMetric as Metric] ?? effectiveMetric}</small>
    </div>
    <div class="viz-actions">
      {#if onOpenExplore && !response?.expired}
        <button
          type="button"
          class="link"
          onclick={() =>
            openExplore({
              sensors: sensors.length ? sensors : (response?.sensors.map((s) => s.mac) ?? []),
              start,
              end,
            })}
        >
          <ExternalLink size={13} />Explore
        </button>
      {/if}
      <button
        type="button"
        class="icon"
        aria-label={expanded ? 'Collapse chart' : 'Expand chart'}
        onclick={() => (expanded = !expanded)}
      >
        {#if expanded}<Minimize2 size={15} />{:else}<Maximize2 size={15} />{/if}
      </button>
    </div>
  </div>

  {#if loading && !response}
    <p class="viz-status" role="status">Computing visualization locally…</p>
  {:else if error}
    <p class="viz-status error" role="alert">{error}</p>
  {:else if response?.expired}
    <p class="viz-status">
      Historical readings for this period are no longer retained. The report summary remains preserved.
    </p>
  {:else if response}
    <div class="viz-body">
      {#if response.type === 'timeseries'}
        <TimeseriesViz
          data={response.data as any}
          sensors={response.sensors}
          unit={response.unit}
          metric={response.metric}
          start={response.start}
          end={response.end}
          highlightStart={response.highlightStart}
          highlightEnd={response.highlightEnd}
          onOpenExplore={openExplore}
        />
      {:else if response.type === 'baseline_band'}
        <BaselineBandViz
          data={response.data as any}
          unit={response.unit}
          start={response.start}
          end={response.end}
        />
      {:else if response.type === 'daily_heatmap'}
        <DailyHeatmapViz
          data={response.data as any}
          unit={response.unit}
          mode={response.mode ?? 'value'}
          onModeChange={(m) => (mode = m)}
          onOpenExplore={openExplore}
        />
      {:else if response.type === 'difference'}
        <DifferenceViz
          data={response.data as any}
          unit={response.unit}
          start={response.start}
          end={response.end}
        />
      {:else if response.type === 'scatter'}
        <ScatterViz data={response.data as any} onOpenExplore={openExplore} />
      {:else if response.type === 'correlation_matrix'}
        <CorrelationMatrixViz
          data={response.data as any}
          mode={response.mode ?? 'level'}
          onModeChange={(m) => (mode = m)}
          onSelectPair={(a, b) =>
            onDrilldown?.({ type: 'difference', sensors: [a, b], metric: effectiveMetric })}
        />
      {:else if response.type === 'time_lag'}
        <TimeLagViz data={response.data as any} />
      {:else if response.type === 'event_timeline'}
        <EventTimelineViz
          data={response.data as any}
          start={response.start}
          end={response.end}
          mode={response.mode ?? 'sensor'}
          onModeChange={(m) => (mode = m)}
          onOpenExplore={openExplore}
        />
      {:else if response.type === 'range_distribution'}
        <RangeDistributionViz
          data={response.data as any}
          metric={effectiveMetric}
          onMetricChange={(m) => (activeMetric = m)}
        />
      {:else if response.type === 'overnight_cooling'}
        <OvernightCoolingViz
          data={response.data as any}
          mode={response.mode ?? 'absolute'}
          onModeChange={(m) => (mode = m)}
          onOpenExplore={openExplore}
        />
      {:else if response.type === 'coverage'}
        <CoverageViz
          data={response.data as any}
          start={response.start}
          end={response.end}
          onOpenExplore={openExplore}
        />
      {:else if response.type === 'period_comparison'}
        <PeriodComparisonViz data={response.data as any} unit={response.unit} />
      {/if}
    </div>
    {#if response.note}
      <p class="viz-note">{response.note}</p>
    {/if}
  {/if}
</div>

<style>
  .viz-card {
    background: var(--bg);
    border: 1px solid var(--grid);
    border-radius: 7px;
    padding: 12px 14px;
    display: grid;
    gap: 10px;
    min-width: 0;
  }
  .viz-card.expanded {
    padding: 16px 18px;
    border-color: var(--accent);
  }
  .viz-card.expanded :global(.viz-canvas),
  .viz-card.expanded :global(.band-canvas),
  .viz-card.expanded :global(.diff-canvas),
  .viz-card.expanded :global(.night-canvas),
  .viz-card.expanded :global(.scat-plot) {
    height: 290px;
  }
  .viz-card-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .viz-title-wrap {
    display: flex;
    align-items: baseline;
    gap: 10px;
    flex-wrap: wrap;
  }
  .viz-card-head strong {
    font-size: 14px;
    color: var(--ink);
  }
  .viz-card-head small {
    font-size: 12px;
    color: var(--muted);
  }
  .viz-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 12px;
  }
  .viz-actions .icon {
    width: 30px;
    height: 30px;
  }
  .viz-body {
    min-width: 0;
  }
  .viz-status,
  .viz-note {
    font-size: 12px;
    color: var(--muted);
  }
  .viz-status.error {
    color: var(--danger);
  }
</style>
