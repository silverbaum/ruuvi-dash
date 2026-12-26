<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { onDestroy } from 'svelte'
  import { Sparkles } from '@lucide/svelte'
  import { label, type Metric, type Sensor } from './data'
  import {
    dateInput,
    describe,
    domain,
    eventLabels,
    eventColors,
    getTrack,
    loadTracks,
    stamp,
    valid,
    type Incident,
    type Period,
    type Tracks,
  } from './explore'
  import type { AnalyzeDraft } from './analysis'
  import EventLog from './EventLog.svelte'
  import TimelinePlot from './TimelinePlot.svelte'
  import Summary from './Summary.svelte'
  import Playback from './Playback.svelte'

  let {
    active,
    available = $bindable(),
    metric,
    period,
    reference,
    demo,
    rangeKey,
    initialMarker = null,
    canAnalyze = false,
    onAnalyzeRange,
  }: {
    active: Sensor[]
    available: Set<string>
    metric: Metric
    period: Period
    reference: Period | null
    demo: boolean
    rangeKey: string
    initialMarker?: number | null
    canAnalyze?: boolean
    onAnalyzeRange?: (draft: AnalyzeDraft) => void
  } = $props()
  let tracks = $state.raw<Tracks>({})
  let prior = $state.raw<Tracks>({})
  let error = $state('')
  let loading = $state(false)
  let filter = $state('')
  let hover = $state<number | null>(null)
  let playbackTime = $state<number | null>(null)
  let markerVisible = $state(false)
  let pinned = $derived(markerVisible ? playbackTime : null)
  let hasPlayback = $derived(active.some((s) => getTrack(tracks, s)?.frames.length))
  let picked = $state.raw<Incident | null>(null)
  let cursor = $derived(
    hover ?? (pinned != null && pinned >= period.start && pinned <= period.end ? pinned : null),
  )
  let events = $derived(
    active
      .flatMap((sensor) =>
        (getTrack(tracks, sensor)?.events ?? [])
          .filter((e) => !filter || e.kind === filter)
          .map((e) => ({ ...e, sensor })),
      )
      .sort((a, b) => b.time - a.time),
  )
  let selected = $derived(
    events.find(
      (e) => e.sensor.mac === picked?.sensor.mac && e.kind === picked.kind && e.time === picked.time,
    ) ?? null,
  )
  let omitted = $derived(active.reduce((sum, s) => sum + (getTrack(tracks, s)?.omitted ?? 0), 0))
  let lanes = $derived(
    [
      ...new Set<Metric>([metric, 'temperature', 'humidity', 'dewPoint', 'pressure', 'acceleration']),
    ].filter(
      (m) =>
        m === metric ||
        active.some((s) => getTrack(tracks, s)?.stats[m] || getTrack(prior, s)?.stats[m]),
    ),
  )
  let summary = (s: Sensor) => getTrack(tracks, s)?.stats[metric]
  let previous = (s: Sensor) => getTrack(prior, s)?.stats[metric]
  let stats = $derived(
    active.flatMap((s) => {
      const v = summary(s)
      return v ? [v] : []
    }),
  )
  let bounds = $derived(domain(stats, metric))
  let hasBaseline = $derived(active.some((s) => getTrack(prior, s)?.stats[metric]))
  let folded = $state(false)
  let selecting = $state(false)
  let rangeSelection = $state<Period | null>(null)
  let selFromInput = $state('')
  let selToInput = $state('')
  let previousKey = ''
  let lastAppliedMarker = $state<number | null>(null)
  let playbackPanel = $state<HTMLDivElement>()
  let timelinePanel = $state<HTMLDivElement>()

  $effect(() => {
    if (
      initialMarker != null &&
      initialMarker !== lastAppliedMarker &&
      initialMarker >= period.start &&
      initialMarker <= period.end
    ) {
      lastAppliedMarker = initialMarker
      markerVisible = true
      playbackTime = initialMarker
    }
  })

  function syncSelectionInputs(sel: Period | null) {
    rangeSelection = sel
    if (sel) {
      selFromInput = dateInput(sel.start)
      selToInput = dateInput(sel.end)
    } else {
      selFromInput = ''
      selToInput = ''
    }
  }

  function handleSelectDrag(a: number, b: number) {
    if (a === b) {
      // Touch / click two-endpoint fallback: if an existing single anchor exists, form range.
      if (rangeSelection && rangeSelection.start === rangeSelection.end) {
        syncSelectionInputs({
          start: Math.min(rangeSelection.start, a),
          end: Math.max(rangeSelection.start, a),
        })
      } else {
        syncSelectionInputs({ start: a, end: a })
      }
      return
    }
    syncSelectionInputs({ start: Math.min(a, b), end: Math.max(a, b) })
  }

  function submitRangeToAnalysis() {
    if (!onAnalyzeRange || demo) return
    const target = rangeSelection && rangeSelection.end > rangeSelection.start ? rangeSelection : period
    onAnalyzeRange({
      windowKey: 'custom',
      start: Math.floor(target.start),
      end: Math.floor(target.end),
      sensors: active.map((s) => s.mac),
      metrics: [...new Set(['temperature', 'humidity', 'pressure', 'dewPoint', metric])],
      compareMode: reference ? 'custom' : 'previous',
      compareStart: reference ? Math.floor(reference.start) : undefined,
      compareEnd: reference ? Math.floor(reference.end) : undefined,
    })
  }
  function clearMarker() {
    hover = null
    markerVisible = false
    picked = null
  }
  function movePlayback(time: number | null) {
    playbackTime = time
    if (time == null) markerVisible = false
    picked = null
  }
  function pin(time: number) {
    markerVisible = true
    movePlayback(time)
  }
  function choose(e: Incident) {
    pin(e.time)
    picked = e
    if (timelinePanel && timelinePanel.getBoundingClientRect().top < 0)
      timelinePanel.scrollIntoView({ block: 'start' })
  }
  // Keep the current scan running across live updates. Collapse any pending
  // refreshes into the newest one, but cancel immediately when the user changes range.
  let running: AbortController | undefined
  let pending = false
  onDestroy(() => running?.abort())
  async function refresh(current: Period, baseline: Period | null, isDemo: boolean) {
    if (running) {
      pending = true
      return
    }
    const controller = new AbortController()
    running = controller
    const { signal } = controller
    error = ''
    loading = true
    try {
      const [a, b] = await Promise.all([
        loadTracks(current, isDemo, current.end, signal),
        baseline ? loadTracks(baseline, isDemo, current.end, signal) : Promise.resolve({}),
      ])
      if (!signal.aborted) {
        tracks = a
        prior = b
        const seen = new Set<string>()
        for (const periodTracks of [a, b] as Tracks[]) {
          for (const [mac, track] of Object.entries(periodTracks)) {
            if (track.samples.length) seen.add(mac)
          }
        }
        available = seen
      }
    } catch (e) {
      if (!signal.aborted) error = (e as Error).message
    } finally {
      if (!signal.aborted) {
        running = undefined
        loading = false
        if (pending) {
          pending = false
          void refresh(period, reference, demo)
        }
      }
    }
  }
  $effect(() => {
    if (previousKey !== rangeKey) {
      previousKey = rangeKey
      running?.abort()
      running = undefined
      pending = false
      available = new Set()
      tracks = {}
      prior = {}
      clearMarker()
      playbackTime = null
    }
    if (!valid(period) || (reference && !valid(reference))) {
      error = 'Choose a valid range of up to 366 days.'
      return
    }
    void refresh(period, reference, demo)
  })
  const percent = (t: number) => (100 * (t - period.start)) / (period.end - period.start)
</script>

{#if error}
  <p class="notice error" role="alert">{error}</p>
{:else if loading && !Object.keys(tracks).length}
  <p role="status">Loading…</p>
{:else if !active.length}
  <p>
    {available.size ? 'Select a sensor' : 'No readings in this range'}
  </p>
{:else}
  <div class="workspace">
    <div class="panel timeline" bind:this={timelinePanel}>
      <div class="heading-row">
        {#if cursor != null || reference}
          <div class="selection">
            {#if cursor != null}
              <strong>{stamp(cursor)}</strong>
              {#if selected && hover == null}<span>
                  {label(selected.sensor)} · {eventLabels[selected.kind]} · {describe(selected)}
                </span>{/if}
              {#if pinned != null && (selected ? getTrack(tracks, selected.sensor)?.frames.length : hasPlayback)}
                <button class="link" onclick={() => playbackPanel?.scrollIntoView({ block: 'start' })}>
                  Go to playback
                </button>
              {/if}
              {#if pinned != null}<button class="link" onclick={clearMarker}>Clear marker</button>{/if}
            {:else if reference && hasBaseline}
              <span class="earlier">{stamp(reference.start)} – {stamp(reference.end)}</span>
            {:else if reference}<span>No readings to compare with</span>
            {/if}
          </div>
        {/if}
        <div class="timeline-actions">
          {#if onAnalyzeRange && canAnalyze}
            <button
              type="button"
              class="secondary range-btn"
              class:active={selecting}
              disabled={demo}
              title={demo ? 'Not available for demo data' : undefined}
              aria-pressed={selecting}
              onclick={() => {
                selecting = !selecting
                if (selecting && !rangeSelection) {
                  syncSelectionInputs({ start: period.start, end: period.end })
                }
              }}
            >
              <Sparkles size={14} />{selecting ? 'Cancel' : 'Analyze range'}
            </button>
          {/if}
          <button class="link" aria-expanded={!folded} onclick={() => (folded = !folded)}>
            {folded ? 'All charts' : 'One chart'}
          </button>
        </div>
      </div>
      {#if selecting && onAnalyzeRange && !demo}
        <div class="range-bar" role="region" aria-label="Analyze range selection">
          <p>Drag across a chart or enter times.</p>
          <div class="range-inputs">
            <label>
              From
              <input
                type="datetime-local"
                bind:value={selFromInput}
                onchange={() => {
                  const s = Math.floor(Date.parse(selFromInput) / 1000)
                  const e = Math.floor(Date.parse(selToInput) / 1000)
                  if (Number.isFinite(s) && Number.isFinite(e) && e > s) {
                    rangeSelection = { start: s, end: e }
                  }
                }}
              />
            </label>
            <label>
              To
              <input
                type="datetime-local"
                bind:value={selToInput}
                onchange={() => {
                  const s = Math.floor(Date.parse(selFromInput) / 1000)
                  const e = Math.floor(Date.parse(selToInput) / 1000)
                  if (Number.isFinite(s) && Number.isFinite(e) && e > s) {
                    rangeSelection = { start: s, end: e }
                  }
                }}
              />
            </label>
          </div>
          <div class="range-actions">
            <button
              type="button"
              class="link"
              onclick={() => syncSelectionInputs({ start: period.start, end: period.end })}
            >
              Everything shown
            </button>
            {#if selected}
              <button
                type="button"
                class="link"
                onclick={() =>
                  syncSelectionInputs({
                    start: Math.max(period.start, selected!.start - 1800),
                    end: Math.min(period.end, selected!.time + 3600),
                  })}
              >
                Selected event
              </button>
            {/if}
            <button type="button" class="link" onclick={() => syncSelectionInputs(null)}>Clear</button>
            <button
              type="button"
              class="primary review-btn"
              disabled={!rangeSelection || rangeSelection.end <= rangeSelection.start}
              onclick={submitRangeToAnalysis}
            >
              Continue
            </button>
          </div>
        </div>
      {/if}
      <div class="markers" role="group" aria-label="Event markers">
        {#each events as e}
          <button
            style:left={percent(e.time) + '%'}
            style:--tone={eventColors[e.kind]}
            aria-label={eventLabels[e.kind] + ' · ' + label(e.sensor) + ' · ' + stamp(e.time)}
            title={label(e.sensor) + ' · ' + eventLabels[e.kind] + ' · ' + describe(e)}
            aria-pressed={e === selected}
            onclick={() => choose(e)}
          ></button>
        {/each}
      </div>
      {#each folded ? [metric] : lanes as m, i (m)}
        <TimelinePlot
          metric={m}
          {active}
          {period}
          {reference}
          {tracks}
          {prior}
          {cursor}
          {hover}
          inspect={(t) => (hover = t)}
          {pin}
          primary={i === 0}
          {selecting}
          selection={selecting ? rangeSelection : null}
          onSelectDrag={handleSelectDrag}
        />
      {/each}
    </div>
    <EventLog {events} bind:filter {selected} {choose} {omitted} />
  </div>
  {#if stats.length}
    <Summary {active} {metric} {bounds} {summary} {previous} />
  {/if}
  <div bind:this={playbackPanel}>
    {#key rangeKey}
      <Playback {active} {tracks} {selected} {playbackTime} {pin} {movePlayback} />
    {/key}
  </div>
{/if}

<style>
  .workspace {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(270px, 28%);
    gap: 16px;
    margin-top: 16px;
  }
  .timeline {
    padding: 18px 20px;
    min-width: 0;
  }
  .heading-row,
  .selection {
    display: flex;
    flex-wrap: wrap;
    gap: 7px 12px;
    align-items: center;
    font-size: 12px;
  }
  .heading-row {
    justify-content: space-between;
  }
  .timeline-actions {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    margin-left: auto;
    min-height: 32px;
  }
  .range-btn {
    min-height: 32px;
    padding: 0 11px;
    font-size: 12px;
  }
  .range-btn.active {
    background: var(--tint);
    border-color: var(--accent);
    color: var(--accent);
  }
  .range-bar {
    margin-top: 10px;
    padding: 12px 14px;
    background: var(--bg);
    border: 1px solid var(--line);
    border-radius: 6px;
    display: grid;
    gap: 10px;
  }
  .range-bar p {
    margin: 0;
  }
  .range-inputs {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px;
  }
  .range-actions {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .review-btn {
    margin-left: auto;
    min-height: 34px;
    padding: 0 13px;
    font-size: 12px;
  }
  @media (max-width: 600px) {
    .range-inputs {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  p {
    margin-top: 10px;
    font-size: 12px;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
  .selection strong {
    color: var(--accent);
  }
  .selection {
    min-height: 32px;
    flex: 1 1 220px;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
  .earlier::before {
    content: '';
    display: inline-block;
    width: 20px;
    vertical-align: middle;
    border-top: 2px dashed var(--ink);
    margin-right: 8px;
  }
  .markers {
    position: relative;
    height: 28px;
    margin: 6px 16px 3px 52px;
    background: linear-gradient(var(--line), var(--line)) center/100% 1px no-repeat;
  }
  .markers button {
    position: absolute;
    height: 100%;
    width: 17px;
    transform: translateX(-50%);
  }
  .markers button::after {
    content: '';
    display: block;
    margin: auto;
    width: 9px;
    height: 9px;
    background: var(--tone);
    border-radius: 3px;
    transform: rotate(45deg);
    box-shadow: 0 0 0 2px var(--paper);
  }
  .markers button:hover,
  .markers button[aria-pressed='true'] {
    z-index: 1;
  }
  .markers button:hover::after,
  .markers button[aria-pressed='true']::after {
    outline: 2px solid var(--ink);
    outline-offset: 2px;
  }
  @media (max-width: 1020px) {
    .workspace {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @media (max-width: 720px) {
    .timeline {
      padding: 15px 12px;
    }
    .timeline-actions {
      order: -1;
      flex: 1 1 100%;
      justify-content: space-between;
    }
    .markers {
      margin-inline: 44px 10px;
    }
  }
</style>
