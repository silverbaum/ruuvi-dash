<!-- SPDX-FileCopyrightText: 2025 Topias Silfverhuth
     SPDX-License-Identifier: MIT -->
<script lang="ts">
  import { onDestroy } from 'svelte'
  import { label, metricLabels, format, units, type Metric, type Sensor } from './data'
  import {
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
    rangeDescription,
    demo,
    stale,
    rangeKey,
  }: {
    active: Sensor[]
    available: Set<string>
    metric: Metric
    period: Period
    reference: Period | null
    rangeDescription: string
    demo: boolean
    stale: number
    rangeKey: string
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
  let stats = $derived(
    active.flatMap((s) => {
      const v = summary(s)
      return v ? [v] : []
    }),
  )
  let bounds = $derived(domain(stats, metric))
  let hasBaseline = $derived(active.some((s) => getTrack(prior, s)?.stats[metric]))
  let folded = $state(false)
  let previousKey = ''
  let playbackPanel = $state<HTMLDivElement>()
  let timelinePanel = $state<HTMLDivElement>()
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
  function delta(now: number, then: number) {
    const diff = Number(format(now - then, metric))
    return (diff > 0 ? '+' : '') + format(diff, metric)
  }
  const fields = ['mean', 'low', 'high', 'sd'] as const
</script>

{#if error}
  <p class="notice error" role="alert">{error}</p>
{:else if loading && !Object.keys(tracks).length}
  <p role="status">Loading history…</p>
{:else if !active.length}
  <p>
    {available.size
      ? 'Select a sensor to compare'
      : 'No readings in this range. Try a longer or earlier period.'}
  </p>
{:else}
  <div class="workspace">
    <div class="panel timeline" bind:this={timelinePanel}>
      <div class="heading-row">
        <h2>Timeline</h2>
        <button class="link" aria-expanded={!folded} onclick={() => (folded = !folded)}>
          {folded ? 'Show linked charts' : 'Single chart'}
        </button>
      </div>
      {#if reference}
        <div class="key">
          <span>{stamp(period.start)} – {stamp(period.end)}</span><span>
            {stamp(reference.start)} – {stamp(reference.end)}
          </span>
        </div>
        {#if !hasBaseline}<p>
            No matching comparison readings for {metricLabels[metric].toLowerCase()}.
          </p>{/if}
      {/if}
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
        {:else if hasPlayback}Select a point or event to see the nearest acceleration frame.
        {:else}Select an event or a point on any chart to inspect that time.{/if}
      </div>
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
        />
      {/each}
    </div>
    <EventLog {events} bind:filter {selected} {choose} {omitted} gap={stale || 600} />
  </div>
  {#if stats.length}
    <Summary {active} {metric} {rangeDescription} {bounds} {summary} explore />
  {/if}
  {#if reference && hasBaseline}
    <section aria-label="Period comparison" class="comparison">
      <h2>Period comparison</h2>
      <p>{metricLabels[metric]} in {units[metric]} · Current / comparison · change from comparison</p>
      <div class="panel">
        {#each active as s}
          {@const a = summary(s)}
          {@const b = getTrack(prior, s)?.stats[metric]}
          <div class="pair">
            <strong>{label(s)}</strong>
            {#each fields as key, i}
              <div>
                <small>{['Average', 'Minimum', 'Maximum', 'Std. deviation'][i]}</small>
                <div>{a ? format(a[key], metric) : '—'} / {b ? format(b[key], metric) : '—'}</div>
                {#if a && b}<span>{delta(a[key], b[key])}</span>{/if}
              </div>
            {/each}
          </div>
        {/each}
      </div>
    </section>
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
  .selection,
  .key {
    display: flex;
    flex-wrap: wrap;
    gap: 7px 12px;
    align-items: center;
    font-size: 12px;
  }
  .heading-row {
    justify-content: space-between;
  }
  .selection,
  .key,
  p {
    margin-top: 10px;
    font-size: 12px;
    color: var(--muted);
    overflow-wrap: anywhere;
  }
  .selection strong {
    color: var(--accent);
  }
  .key span::before {
    content: '';
    display: inline-block;
    width: 20px;
    vertical-align: middle;
    border-top: 2px solid var(--ink);
    margin-right: 6px;
  }
  .key span + span::before {
    border-top-style: dashed;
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
  .comparison {
    margin-top: 24px;
  }
  .comparison p {
    margin: 4px 0 12px;
  }
  .pair {
    display: grid;
    grid-template-columns: 1fr repeat(4, 1fr);
    align-items: center;
    gap: 10px;
    font-size: 13px;
    padding: 14px 18px;
    overflow-wrap: anywhere;
  }
  .pair + .pair {
    border-top: 1px solid var(--grid);
  }
  .pair small {
    color: var(--muted);
    font-size: 12px;
  }
  .pair span {
    color: var(--accent);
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
    .markers {
      margin-inline: 44px 10px;
    }
    .pair {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    .pair strong {
      grid-column: span 2;
    }
  }
</style>
