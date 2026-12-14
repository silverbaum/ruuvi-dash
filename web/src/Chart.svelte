<script lang="ts">
  import Summary from './Summary.svelte'
  import Explore from './Explore.svelte'
  import { calendarStart, dateInput, domain } from './explore'
  import type { AnalyzeDraft, ExploreDeepLink } from './analysis'

  import {
    Thermometer,
    Droplets,
    Gauge,
    Move3d,
    ChevronDown,
    Expand,
    CalendarDays,
    ChartNoAxesCombined,
  } from '@lucide/svelte'
  import {
    api,
    format,
    label,
    localTime,
    localDate,
    metrics,
    metricLabels,
    nearest,
    preview,
    stats,
    units,
    palette,
    type Series,
    type Sensor,
    type Metric,
  } from './data'
  let {
    sensors,
    available = $bindable(),
    inactive,
    sparks,
    stale,
    explore,
    demo,
    end,
    focus,
    expand,
    deepLink = null,
    canAnalyze = false,
    onAnalyzeRange,
  }: {
    sensors: Sensor[]
    available: Set<string>
    inactive: boolean
    stale: number
    sparks: Series
    explore: boolean
    demo: boolean
    end: number
    focus: string
    expand: () => void
    deepLink?: ExploreDeepLink | null
    canAnalyze?: boolean
    onAnalyzeRange?: (draft: AnalyzeDraft) => void
  } = $props()
  let hours = $state(24)
  let metric = $state<Metric>('temperature')
  let muted = $state<string[]>([])
  let lastFocus = ''
  let series = $state<Series>({})
  let hover = $state<number | null>(null)
  let width = $state(900)
  let loading = $state(true)
  let previousQuery = ''
  let error = $state('')
  let custom = $state(false)
  $effect(() => {
    if (!explore) {
      custom = false
      comparison = 'off'
    }
  })
  let comparison = $state('off')
  let compareFrom = $state('')
  let compareTo = $state('')
  let calendar = $derived(comparison === 'day' || comparison === 'week')
  let baseline = $derived.by(() => {
    if (comparison === 'off') return null
    if (comparison === 'custom')
      return { start: Date.parse(compareFrom) / 1000, end: Date.parse(compareTo) / 1000 }
    if (calendar) {
      const last = new Date(end * 1000)
      last.setDate(last.getDate() - (comparison === 'week' ? 7 : 1))
      return { start: calendarStart(end, comparison === 'week', true), end: last.getTime() / 1000 }
    }
    return { start: start - duration - 1, end: start - 1 }
  })
  let from = $state('')
  let to = $state('')
  let start = $derived(
    calendar
      ? calendarStart(end, comparison === 'week')
      : custom
        ? Date.parse(from) / 1000
        : end - hours * 3600,
  )
  let finish = $derived(custom ? Date.parse(to) / 1000 : end)
  let duration = $derived(finish - start)
  let displayed = $derived(explore ? sensors.filter((s) => available.has(s.mac)) : sensors)
  let active = $derived(displayed.filter((s) => !muted.includes(s.mac)))
  let wasInactive = false
  let previousHours = 24
  $effect(() => {
    if (wasInactive === inactive) return
    wasInactive = inactive
    if (inactive) {
      previousHours = hours
      hours = sensors.some((s) => s.latest && end - s.latest.time >= 7 * 86400) ? 720 : 168
    } else if (!explore) {
      hours = previousHours
    }
    muted = []
  })
  const ranges = [1, 6, 24, 168, 720]
  let rangeDescription = $derived.by(() => {
    if (calendar) return comparison === 'week' ? 'Week to date' : 'Today'
    if (custom)
      return (
        localDate(start) + ' ' + localTime(start) + ' – ' + localDate(finish) + ' ' + localTime(finish)
      )
    if (hours === 1) return 'Last hour'
    return hours <= 24 ? 'Last ' + hours + ' hours' : 'Last ' + hours / 24 + ' days'
  })
  const rangeName = (h: number) => (h <= 24 ? h + 'h' : h / 24 + 'd')
  let lastDeepLink: ExploreDeepLink | null = null
  $effect(() => {
    if (explore && deepLink && deepLink !== lastDeepLink) {
      lastDeepLink = deepLink
      metric = deepLink.metric || 'temperature'
      muted = deepLink.sensors.length
        ? sensors.filter((s) => !deepLink.sensors.includes(s.mac)).map((s) => s.mac)
        : []
      custom = true
      from = dateInput(deepLink.start)
      to = dateInput(deepLink.end)
      if (deepLink.compareStart != null && deepLink.compareEnd != null) {
        comparison = 'custom'
        compareFrom = dateInput(deepLink.compareStart)
        compareTo = dateInput(deepLink.compareEnd)
      } else {
        comparison = 'off'
      }
    } else if (!deepLink) {
      lastDeepLink = null
    }
  })
  $effect(() => {
    if (focus !== lastFocus) {
      muted = focus ? sensors.filter((s) => s.mac !== focus).map((s) => s.mac) : []
      const last = sensors.find((s) => s.mac === focus)?.latest?.time
      if (last != null && (last < start || last > finish || end - last >= 86400)) {
        comparison = 'off'
        custom = true
        from = dateInput(Math.max(0, last - 86400))
        to = dateInput(last + 60)
      }
      lastFocus = focus
    }
  })
  $effect(() => {
    if (explore) {
      series = {}
      error = ''
      previousQuery = ''
      return
    }
    const controller = new AbortController()
    const signal = controller.signal
    const query = [demo, metric, hours, custom, from, to].join(':')
    if (query !== previousQuery) {
      previousQuery = query
      series = {}
      hover = null
    }
    const isDemo = demo
    const range = { start, end: finish, metric }
    error = ''
    if (!Number.isFinite(duration) || duration <= 0 || duration > 366 * 86400) {
      error = 'Choose a valid range of up to 366 days.'
      loading = false
      return
    }
    if (!isDemo && !custom && hours === 24 && metric === 'temperature') {
      series = sparks
      loading = false
      return
    }
    if (isDemo) {
      series = preview(start, finish, metric).series
      loading = false
      return
    }
    if (!sensors.length) return
    loading = true
    api<Series>(
      '/api/history?' +
        new URLSearchParams({
          start: String(range.start),
          end: String(range.end),
          metric: range.metric,
        }),
      undefined,
      '',
      signal,
    )
      .then((result) => {
        if (!signal.aborted) series = result
      })
      .catch((e) => {
        if (!signal.aborted) error = e.message
      })
      .finally(() => {
        if (!signal.aborted) loading = false
      })
    return () => controller.abort()
  })
  const points = (s: Sensor) => (Object.hasOwn(series, s.mac) ? series[s.mac] : [])
  let all = $derived(active.flatMap(points))
  let bounds = $derived(
    domain(
      active.flatMap((s) => {
        const st = stats(points(s))
        return st ? [st] : []
      }),
      metric,
    ),
  )
  const x = (t: number) => (100 * (t - start)) / duration
  const y = (v: number) => 100 - ((v - bounds.min) / (bounds.max - bounds.min)) * 100
  const tick = (v: number) => Number(format(v, metric))
  let ticks = $derived(width < 520 ? 4 : 8)
  let target = $derived(start + (duration * (hover ?? 0)) / 100)
  function toggle(mac: string) {
    muted = muted.includes(mac) ? muted.filter((m) => m !== mac) : [...muted, mac]
  }
  function move(e: PointerEvent) {
    const box = (e.currentTarget as HTMLElement).getBoundingClientRect()
    hover = Math.max(0, Math.min(100, ((e.clientX - box.left) / box.width) * 100))
  }
  function trace(s: Sensor) {
    const data = points(s)
    return data
      .map((p, i) => (i ? 'L' : 'M') + x(p.time).toFixed(3) + ' ' + y(p.mean).toFixed(3))
      .join(' ')
  }
  function closePoint(s: Sensor) {
    const data = points(s)
    const gaps = data
      .slice(1)
      .map((p, i) => p.time - data[i].time)
      .sort((a, b) => a - b)
    const tol = Math.max((duration * 14) / width, (gaps[Math.floor(gaps.length / 2)] || 0) * 1.5)
    return nearest(data, target, tol)
  }
</script>

<section class="chart panel" class:expanded={explore}>
  <div class="chart-controls">
    <div class="metric">
      {#if metric === 'temperature'}<Thermometer
          size={19}
        />{:else if metric === 'humidity' || metric === 'dewPoint'}<Droplets
          size={19}
        />{:else if metric === 'pressure'}<Gauge size={19} />{:else}<Move3d size={19} />{/if}
      <select aria-label="Metric" bind:value={metric}>
        {#each metrics as m}<option value={m}>{metricLabels[m]}</option>{/each}
      </select>
      <ChevronDown size={16} />
    </div>
    <div class="range-controls">
      <div class="segments">
        {#each ranges as h}<button
            class:selected={!custom && !calendar && hours === h}
            aria-pressed={!custom && !calendar && hours === h}
            onclick={() => {
              if (calendar) comparison = 'previous'
              hours = h
              custom = false
            }}
          >
            {rangeName(h)}
          </button>{/each}
        {#if explore}<button
            class:selected={custom}
            aria-label="Custom time range"
            onclick={() => {
              if (!custom) {
                from = dateInput(start)
                to = dateInput(finish)
              }
              if (calendar) comparison = 'previous'
              custom = !custom
            }}
          >
            <CalendarDays size={16} />
          </button>{/if}
      </div>
      {#if !explore}<button class="icon" aria-label="Open in Explore" onclick={expand}>
          <Expand size={18} />
        </button>{/if}
    </div>
  </div>
  {#if custom && explore}
    <div class="dates">
      <label>From<input type="datetime-local" bind:value={from} /></label><label>
        To<input type="datetime-local" bind:value={to} />
      </label>
    </div>
  {/if}
  {#if explore}
    <div class="compare">
      <label>
        Compare
        <select
          aria-label="Compare periods"
          bind:value={comparison}
          onchange={(e) => {
            const mode = e.currentTarget.value
            if (mode === 'day' || mode === 'week') custom = false
            if (mode === 'custom' && !compareFrom) {
              compareFrom = dateInput(start - duration)
              compareTo = dateInput(start)
            }
          }}
        >
          <option value="off">Off</option>
          <option value="previous">Previous period</option>
          <option value="day">Today vs yesterday</option>
          <option value="week">This week vs last week</option>
          <option value="custom">Custom period</option>
        </select>
      </label>
      {#if comparison === 'custom'}
        <label>Compare from<input type="datetime-local" bind:value={compareFrom} /></label>
        <label>Compare to<input type="datetime-local" bind:value={compareTo} /></label>
      {/if}
    </div>
  {/if}
  <div class="legend">
    {#each displayed as s}
      <button
        aria-pressed={!muted.includes(s.mac)}
        class:muted={muted.includes(s.mac)}
        onclick={() => toggle(s.mac)}
      >
        <i style:background={palette[s.position % palette.length]}></i>{label(s)}
      </button>
    {/each}
    {#if active.length < displayed.length}<button class="link" onclick={() => (muted = [])}>
        Show all
      </button>{/if}
  </div>
  {#if !explore}
    {#if error}<p role="alert">{error}</p>
    {:else if !all.length}<div class="no-chart">
        <ChartNoAxesCombined size={28} />{loading
          ? 'Loading readings…'
          : active.length
            ? 'No readings in this range'
            : 'Select a sensor to compare'}
      </div>
    {:else}
      <div
        class="plot"
        class:accel={units[metric] === 'g'}
        bind:clientWidth={width}
        role="group"
        aria-label={metricLabels[metric] + ' in ' + units[metric]}
        onpointermove={move}
        onpointerleave={() => (hover = null)}
        onpointerdown={move}
      >
        {#each Array(6) as _, i}
          <div class="gridline" style:top={i * 20 + '%'}>
            <span>
              {tick(bounds.max - ((bounds.max - bounds.min) * i) / 5)}{i === 0 ? units[metric] : ''}
            </span>
          </div>
        {/each}
        {#each Array(ticks + 1) as _, i}
          {@const t = start + (duration * i) / ticks}
          <span
            class="time-tick"
            class:first={i === 0}
            class:last={i === ticks}
            style:left={(i / ticks) * 100 + '%'}
          >
            {duration > 86400 ? localDate(t) : localTime(t)}
          </span>
        {/each}
        <svg class="lines" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          {#each active as s}
            <path
              d={trace(s)}
              stroke={palette[s.position % palette.length]}
              stroke-width="2"
              stroke-linecap="round"
              stroke-linejoin="round"
              fill="none"
              vector-effect="non-scaling-stroke"
            />
          {/each}
        </svg>
        {#each active as s}
          {@const p = points(s).at(-1)}
          {#if p}<span
              class="end-point"
              style:left={x(p.time) + '%'}
              style:top={y(p.mean) + '%'}
              style:background={palette[s.position % palette.length]}
            ></span>{/if}
        {/each}
        {#if hover !== null}
          <div class="cursor" style:left={hover + '%'}></div>
          <div class="tooltip" style:left={hover + '%'} class:flip={hover > 50}>
            <strong>{localDate(target)} · {localTime(target)}</strong>
            {#each active as s}
              {@const p = closePoint(s)}
              {#if p}<div>
                  <i style:background={palette[s.position % palette.length]}></i>{label(s)}
                  <b>{format(p.mean, metric)} {units[metric]}</b>
                </div>{/if}
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  {/if}
</section>
{#if explore}
  <Explore
    bind:available
    {active}
    {metric}
    {demo}
    {stale}
    {rangeDescription}
    period={{ start, end: finish }}
    reference={baseline}
    rangeKey={[hours, from, to, custom, comparison, compareFrom, compareTo, demo].join(':')}
    initialMarker={deepLink?.marker ?? null}
    {canAnalyze}
    {onAnalyzeRange}
  />
{:else if all.length && !error}
  <Summary {active} {metric} {bounds} {rangeDescription} summary={(s) => stats(points(s))} />
{/if}

<style>
  .compare,
  .compare label {
    flex-direction: row;
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    color: var(--muted);
  }
  .compare {
    margin-top: 14px;
  }
  .compare input,
  .compare select {
    color: var(--ink);
    min-height: 36px;
    padding: 6px 9px;
    max-width: 100%;
  }
  @media (max-width: 720px) {
    .compare label {
      width: 100%;
      justify-content: space-between;
    }
    .compare select,
    .compare input {
      font-size: 16px;
      min-height: 44px;
    }
  }

  .plot.accel {
    margin-left: 60px;
  }
</style>
